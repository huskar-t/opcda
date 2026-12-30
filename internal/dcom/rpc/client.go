// Package rpc implements the connection-oriented DCE/RPC transport primitives
// used by the pure Go DCOM client.
package rpc

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
)

const (
	headerSize     = 16
	defaultFrag    = 4280
	maxStub        = 1 << 20
	maxFragments   = 1024
	ptRequest      = 0
	ptResponse     = 2
	ptFault        = 3
	ptBind         = 11
	ptBindAck      = 12
	ptBindNak      = 13
	firstFrag      = 1
	lastFrag       = 2
	didNotExecute  = 0x20
	presentationID = 0
)

// Syntax identifies an RPC interface. UUID uses the NDR little-endian wire order.
type Syntax struct {
	UUID    [16]byte
	Version uint32
}

var ndr32 = [20]byte{0x04, 0x5d, 0x88, 0x8a, 0xeb, 0x1c, 0xc9, 0x11, 0x9f, 0xe8, 0x08, 0x00, 0x2b, 0x10, 0x48, 0x60, 2, 0, 0, 0}

type FaultError struct {
	Code uint32
}

func (e *FaultError) Error() string {
	return fmt.Sprintf("RPC fault 0x%08x", e.Code)
}

type BindError struct {
	// Result is the presentation result in bind_ack. It is zero for bind_nak.
	Result uint16
	Reason uint16
}

func (e *BindError) Error() string {
	if e.Result == 0 {
		return fmt.Sprintf("RPC bind_nak (reason %d)", e.Reason)
	}
	return fmt.Sprintf("RPC bind context rejected (result %d, reason %d)", e.Result, e.Reason)
}

// CallWithoutAuth opens, binds and makes one unauthenticated native RPC call.
// This is for methods that explicitly require no RPC security, such as
// ServerAlive2. It never retries or follows a returned address.
func CallWithoutAuth(ctx context.Context, address string, syntax Syntax, opnum uint16, stub []byte) ([]byte, error) {
	return withConnection(ctx, address, func(conn net.Conn) ([]byte, error) {
		return bindAndCall(conn, syntax, opnum, stub)
	})
}

func withConnection(ctx context.Context, address string, call func(net.Conn) ([]byte, error)) ([]byte, error) {
	var d net.Dialer
	conn, err := d.DialContext(ctx, "tcp", address)
	if err != nil {
		return nil, fmt.Errorf("RPC dial: %w", err)
	}
	defer conn.Close()
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-ctx.Done():
			conn.Close()
		case <-done:
		}
	}()

	result, err := call(conn)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return result, err
}

func bindBody(syntax Syntax) []byte {
	bind := make([]byte, 56)
	binary.LittleEndian.PutUint16(bind, defaultFrag)
	binary.LittleEndian.PutUint16(bind[2:], defaultFrag)
	bind[8] = 1  // One presentation context.
	bind[14] = 1 // One transfer syntax in that context.
	copy(bind[16:], syntax.UUID[:])
	binary.LittleEndian.PutUint32(bind[32:], syntax.Version)
	copy(bind[36:], ndr32[:])
	return bind
}

func bindAndCall(conn net.Conn, syntax Syntax, opnum uint16, stub []byte) ([]byte, error) {
	if err := writePDU(conn, ptBind, 1, bindBody(syntax)); err != nil {
		return nil, fmt.Errorf("RPC bind write: %w", err)
	}
	ack, err := readPDU(conn, 1, defaultFrag)
	if err != nil {
		return nil, fmt.Errorf("RPC bind response: %w", err)
	}
	tx, rx, err := bindLimits(ack)
	if err != nil {
		return nil, fmt.Errorf("RPC bind: %w", err)
	}

	if len(stub) > tx-headerSize-8 {
		return nil, errors.New("RPC request requires fragmentation")
	}
	request := make([]byte, 8+len(stub))
	binary.LittleEndian.PutUint32(request, uint32(len(stub)))
	binary.LittleEndian.PutUint16(request[6:], opnum)
	copy(request[8:], stub)
	if err := writePDU(conn, ptRequest, 2, request); err != nil {
		return nil, fmt.Errorf("RPC request write: %w", err)
	}
	result, err := readResponse(conn, 2, rx)
	if err != nil {
		return nil, fmt.Errorf("RPC response: %w", err)
	}
	return result, nil
}

type pdu struct {
	typ   byte
	flags byte
	body  []byte
}

func readPDU(r io.Reader, callID uint32, limit int) (pdu, error) {
	packet, err := readPacket(r, callID, limit)
	if err != nil {
		return pdu{}, err
	}
	if packet.authLen() != 0 {
		return pdu{}, errors.New("unexpected RPC authentication trailer")
	}
	return pdu{typ: packet[2], flags: packet[3], body: packet[headerSize:]}, nil
}

func writePDU(w io.Writer, typ byte, callID uint32, body []byte) error {
	return writePacket(w, buildPDU(typ, firstFrag|lastFrag, callID, body))
}

func bindLimits(p pdu) (tx, rx int, err error) {
	b := p.body
	if p.flags != firstFrag|lastFrag {
		return 0, 0, errors.New("invalid RPC bind response flags")
	}
	if p.typ == ptBindNak && len(b) >= 2 {
		return 0, 0, &BindError{Reason: binary.LittleEndian.Uint16(b)}
	}
	if p.typ != ptBindAck || len(b) < 10 {
		return 0, 0, errors.New("invalid RPC bind acknowledgement")
	}
	rx = int(binary.LittleEndian.Uint16(b))
	tx = int(binary.LittleEndian.Uint16(b[2:]))
	if tx < headerSize+8 || rx < headerSize+8 {
		return 0, 0, errors.New("invalid RPC fragment maxima")
	}
	if tx > defaultFrag {
		tx = defaultFrag
	}
	if rx > defaultFrag {
		rx = defaultFrag
	}
	addressEnd := 10 + int(binary.LittleEndian.Uint16(b[8:]))
	// The variable-length secondary address precedes an aligned result list.
	results := (addressEnd + 3) &^ 3
	if results+4+24 != len(b) || (addressEnd > 10 && b[addressEnd-1] != 0) || b[results] != 1 {
		return 0, 0, errors.New("invalid RPC bind result list")
	}
	result := binary.LittleEndian.Uint16(b[results+4:])
	if result != 0 {
		return 0, 0, &BindError{Result: result, Reason: binary.LittleEndian.Uint16(b[results+6:])}
	}
	if !bytes.Equal(b[results+8:], ndr32[:]) {
		return 0, 0, errors.New("RPC peer did not accept NDR32")
	}
	return tx, rx, nil
}

func readResponse(r io.Reader, callID uint32, limit int) ([]byte, error) {
	return assembleResponse(func() (pdu, error) { return readPDU(r, callID, limit) })
}

func assembleResponse(next func() (pdu, error)) ([]byte, error) {
	var stub []byte
	var required int
	for n := 0; n < maxFragments; n++ {
		p, err := next()
		if err != nil {
			return nil, err
		}
		if len(p.body) < 8 || binary.LittleEndian.Uint16(p.body[4:]) != presentationID {
			return nil, errors.New("invalid RPC response presentation context")
		}
		flags := p.flags
		if p.typ == ptFault && n == 0 && flags&^didNotExecute == firstFrag|lastFrag && len(p.body) >= 16 {
			return nil, &FaultError{Code: binary.LittleEndian.Uint32(p.body[8:])}
		}
		if p.typ != ptResponse || flags&^(firstFrag|lastFrag) != 0 || (n == 0) != (flags&firstFrag != 0) {
			return nil, errors.New("invalid RPC response fragment sequence")
		}
		hint := binary.LittleEndian.Uint32(p.body)
		if hint > uint32(maxStub-len(stub)) || len(p.body)-8 > maxStub-len(stub) {
			return nil, errors.New("RPC response exceeds stub size limit")
		}
		// Zero is allowed, otherwise the hint is the remaining stub size.
		if minimum := len(stub) + int(hint); minimum > required {
			required = minimum
		}
		stub = append(stub, p.body[8:]...)
		if flags&lastFrag != 0 {
			if len(stub) < required {
				return nil, errors.New("RPC response is shorter than its allocation hint")
			}
			return stub, nil
		}
	}
	return nil, errors.New("RPC response has too many fragments")
}
