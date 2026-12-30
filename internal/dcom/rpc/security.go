package rpc

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"

	"github.com/huskar-t/opcda/internal/dcom/auth"
)

const (
	ptAuth3         = 16
	headerSignFlag  = 4
	ntlmAuth        = 10
	packetIntegrity = 5
	securityID      = 1
	trailerLen      = 8
	signatureLen    = 16
)

type packet []byte

func (p packet) authLen() int { return int(binary.LittleEndian.Uint16(p[10:])) }

func readPacket(r io.Reader, callID uint32, limit int) (packet, error) {
	var header [headerSize]byte
	if _, err := io.ReadFull(r, header[:]); err != nil {
		return nil, err
	}
	if header[0] != 5 || header[1] != 0 || !bytes.Equal(header[4:8], []byte{0x10, 0, 0, 0}) {
		return nil, errors.New("unsupported RPC version or data representation")
	}
	if binary.LittleEndian.Uint32(header[12:]) != callID {
		return nil, errors.New("unexpected RPC call ID")
	}
	length := int(binary.LittleEndian.Uint16(header[8:]))
	if length < headerSize || length > limit {
		return nil, fmt.Errorf("RPC fragment length %d exceeds negotiated bounds", length)
	}
	p := make(packet, length)
	copy(p, header[:])
	if _, err := io.ReadFull(r, p[headerSize:]); err != nil {
		return nil, err
	}
	return p, nil
}

func buildPDU(typ, flags byte, callID uint32, body []byte) packet {
	p := make(packet, headerSize+len(body))
	p[0], p[2], p[3], p[4] = 5, typ, flags, 0x10
	binary.LittleEndian.PutUint16(p[8:], uint16(len(p)))
	binary.LittleEndian.PutUint32(p[12:], callID)
	copy(p[headerSize:], body)
	return p
}

func writePacket(w io.Writer, p packet) error {
	n, err := w.Write(p)
	if err == nil && n != len(p) {
		return io.ErrShortWrite
	}
	return err
}

func buildAuthPDU(typ, flags byte, callID uint32, body []byte, padding int, token []byte) packet {
	b := make([]byte, len(body)+padding+trailerLen+len(token))
	copy(b, body)
	start := len(body) + padding
	b[start], b[start+1], b[start+2] = ntlmAuth, packetIntegrity, byte(padding)
	binary.LittleEndian.PutUint32(b[start+4:], securityID)
	copy(b[start+trailerLen:], token)
	p := buildPDU(typ, flags, callID, b)
	binary.LittleEndian.PutUint16(p[10:], uint16(len(token)))
	return p
}

type securityTrailer struct {
	body, padded, token []byte
}

func (p packet) authTrailer(prefix int) (securityTrailer, error) {
	n := p.authLen()
	start := len(p) - n - trailerLen
	if n == 0 || start < headerSize+prefix || start%4 != 0 {
		return securityTrailer{}, errors.New("invalid RPC authentication trailer offset")
	}
	tr := p[start : start+trailerLen]
	if tr[0] != ntlmAuth || tr[1] != packetIntegrity || binary.LittleEndian.Uint32(tr[4:]) != securityID {
		return securityTrailer{}, errors.New("unexpected RPC authentication type, level or context")
	}
	padding := int(tr[2])
	if padding > 15 || start-padding < headerSize+prefix {
		return securityTrailer{}, errors.New("invalid RPC authentication padding")
	}
	return securityTrailer{body: p[headerSize : start-padding], padded: p[headerSize+prefix : start], token: p[start+trailerLen:]}, nil
}

func (p packet) protectedData(headerSigning bool, tr securityTrailer) []byte {
	if headerSigning {
		return p[:len(p)-p.authLen()]
	}
	return tr.padded
}

// CallWithIntegrity opens a fresh NTLMv2 RPC association and makes one call.
// A nonzero object selects an ORPC object UUID. The caller supplies any ORPC
// stub parameters. Only authenticated responses can return stub data.
func CallWithIntegrity(ctx context.Context, address string, syntax Syntax, object [16]byte, opnum uint16, stub []byte, credentials auth.Credentials) ([]byte, error) {
	return withConnection(ctx, address, func(conn net.Conn) ([]byte, error) {
		session, headers, tx, rx, err := bindWithIntegrity(conn, syntax, credentials)
		if err != nil {
			return nil, fmt.Errorf("RPC authenticated bind: %w", err)
		}
		prefix := 8
		flags := byte(firstFrag | lastFrag)
		if object != [16]byte{} {
			prefix += 16
			flags |= 0x80 // PFC_OBJECT_UUID
		}
		padding := (-len(stub)) & 15
		if len(stub) > tx-headerSize-prefix-padding-trailerLen-signatureLen {
			return nil, errors.New("RPC protected request requires fragmentation")
		}
		request := make([]byte, prefix+len(stub))
		binary.LittleEndian.PutUint32(request, uint32(len(stub)))
		binary.LittleEndian.PutUint16(request[6:], opnum)
		if prefix > 8 {
			copy(request[8:prefix], object[:])
		}
		copy(request[prefix:], stub)
		p := buildAuthPDU(ptRequest, flags, 2, request, padding, make([]byte, signatureLen))
		signStart := headerSize + prefix
		signEnd := len(p) - trailerLen - signatureLen
		if headers {
			signStart, signEnd = 0, len(p)-signatureLen
		}
		tag, err := session.Sign(p[signStart:signEnd])
		if err != nil {
			return nil, err
		}
		copy(p[len(p)-signatureLen:], tag[:])
		if err := writePacket(conn, p); err != nil {
			return nil, fmt.Errorf("RPC protected request write: %w", err)
		}
		result, err := assembleResponse(func() (pdu, error) {
			return readProtectedResponse(conn, rx, session, headers)
		})
		if err != nil {
			return nil, fmt.Errorf("RPC protected response: %w", err)
		}
		return result, nil
	})
}

func bindWithIntegrity(conn net.Conn, syntax Syntax, credentials auth.Credentials) (*auth.Session, bool, int, int, error) {
	hello := auth.Negotiate()
	if err := writePacket(conn, buildAuthPDU(ptBind, firstFrag|lastFrag|headerSignFlag, 1, bindBody(syntax), 0, hello)); err != nil {
		return nil, false, 0, 0, err
	}
	ack, err := readPacket(conn, 1, defaultFrag)
	if err != nil {
		return nil, false, 0, 0, err
	}
	flags := ack[3]
	if ack[2] == ptBindNak && ack.authLen() == 0 {
		_, _, err := bindLimits(pdu{typ: ptBindNak, flags: flags, body: ack[headerSize:]})
		return nil, false, 0, 0, err
	}
	tr, err := ack.authTrailer(10)
	if err != nil {
		return nil, false, 0, 0, err
	}
	tx, rx, err := bindLimits(pdu{typ: ack[2], flags: flags &^ headerSignFlag, body: tr.body})
	if err != nil {
		return nil, false, 0, 0, err
	}
	token, session, err := auth.Authenticate(hello, tr.token, credentials)
	if err != nil {
		return nil, false, 0, 0, err
	}
	finish := buildAuthPDU(ptAuth3, firstFrag|lastFrag, 1, make([]byte, 4), 0, token)
	if len(finish) > tx {
		return nil, false, 0, 0, errors.New("RPC AUTH3 exceeds negotiated fragment limit")
	}
	if err := writePacket(conn, finish); err != nil {
		return nil, false, 0, 0, err
	}
	return session, flags&headerSignFlag != 0, tx, rx, nil
}

func readProtectedResponse(r io.Reader, limit int, session *auth.Session, headers bool) (pdu, error) {
	p, err := readPacket(r, 2, limit)
	if err != nil {
		return pdu{}, err
	}
	if p[2] == ptFault {
		// RPC can report failures before the peer accepts the security context.
		// Never surface an unsigned fault as an authenticated application result.
		if p.authLen() == 0 && len(p) >= headerSize+16 {
			code := binary.LittleEndian.Uint32(p[headerSize+8:])
			return pdu{}, fmt.Errorf("unauthenticated RPC fault 0x%08x", code)
		}
		return pdu{}, errors.New("unexpected fault on authenticated RPC")
	}
	if p[2] != ptResponse || p.authLen() != signatureLen {
		return pdu{}, errors.New("RPC response lacks an integrity signature")
	}
	tr, err := p.authTrailer(8)
	if err != nil {
		return pdu{}, err
	}
	if err := session.Verify(p.protectedData(headers, tr), tr.token); err != nil {
		return pdu{}, err
	}
	return pdu{typ: p[2], flags: p[3], body: tr.body}, nil
}
