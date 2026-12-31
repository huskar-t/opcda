package dcom

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"github.com/huskar-t/opcda/internal/dcom/rpc"
	"io"
	"net"
	"reflect"
	"strings"
	"testing"
	"time"
)

// Wire fixtures derived independently from C706 §12.6 and MS-DCOM
// §2.2.19.2 and §3.1.2.5.1.6. These are synthetic, not Windows captures.
const bindRequest = "05 00 0b 03 10 00 00 00 48 00 00 00 01 00 00 00" +
	" b8 10 b8 10 00 00 00 00 01 00 00 00 00 00 01 00" +
	" c4 fe fc 99 60 52 1b 10 bb cb 00 aa 00 21 34 7a 00 00 00 00" +
	" 04 5d 88 8a eb 1c c9 11 9f e8 08 00 2b 10 48 60 02 00 00 00"
const bindAck = "05 00 0c 03 10 00 00 00 3c 00 00 00 01 00 00 00" +
	" b8 10 b8 10 34 12 00 00 04 00 31 33 35 00 00 00 01 00 00 00" +
	" 00 00 00 00 04 5d 88 8a eb 1c c9 11 9f e8 08 00 2b 10 48 60 02 00 00 00"
const aliveRequest = "05 00 00 03 10 00 00 00 18 00 00 00 02 00 00 00" +
						" 00 00 00 00 00 00 05 00"
const aliveStub = "05 00 07 00 00 00 02 00" + // COMVERSION and non-null pointer
	" 0f 00 00 00 0f 00 07 00" + // Conformant count, entries, security offset
	" 07 00 6c 00 61 00 62 00 00 00 00 00 00 00" + // TCP binding and terminator/padding
	" 0a 00 ff ff 00 00 09 00 ff ff 73 00 00 00 00 00" + // Security bindings and terminator
	" ab ab 78 56 34 12 00 00 00 00" // NDR padding, pReserved (ignored), status

func fixture(s string) []byte {
	b, err := hex.DecodeString(strings.ReplaceAll(s, " ", ""))
	if err != nil {
		panic(err)
	}
	return b
}

func response(flags byte, callID, hint uint32, stub []byte) []byte {
	out := fixture("05 00 02 00 10 00 00 00 00 00 00 00 00 00 00 00 00 00 00 00 00 00 00 00")
	out[3] = flags
	binary.LittleEndian.PutUint16(out[8:], uint16(len(out)+len(stub)))
	binary.LittleEndian.PutUint32(out[12:], callID)
	binary.LittleEndian.PutUint32(out[16:], hint)
	return append(out, stub...)
}

func scriptedPeer(t *testing.T, exchange func(net.Conn) error) string {
	t.Helper()
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		c, err := l.Accept()
		if err == nil {
			defer c.Close()
			if err = c.SetDeadline(time.Now().Add(3 * time.Second)); err == nil {
				err = exchange(c)
			}
		}
		done <- err
	}()
	t.Cleanup(func() {
		l.Close()
		if err := <-done; err != nil {
			t.Error(err)
		}
	})
	return l.Addr().String()
}

func expectPDU(c net.Conn, expected string) error {
	want := fixture(expected)
	got := make([]byte, len(want))
	if _, err := io.ReadFull(c, got); err != nil {
		return err
	}
	if !bytes.Equal(want, got) {
		return fmt.Errorf("PDU = %x, want %x", got, want)
	}
	return nil
}

func acceptProbe(c net.Conn) error {
	if err := expectPDU(c, bindRequest); err != nil {
		return err
	}
	if _, err := c.Write(fixture(bindAck)); err != nil {
		return err
	}
	return expectPDU(c, aliveRequest)
}

func TestProbeReceivesFragmentedServerAlive2(t *testing.T) {
	stub := fixture(aliveStub)
	addr := scriptedPeer(t, func(c net.Conn) error {
		if err := acceptProbe(c); err != nil {
			return err
		}
		for _, frag := range [][]byte{
			response(1, 2, uint32(len(stub)), stub[:21]),
			response(2, 2, uint32(len(stub)-21), stub[21:]),
		} {
			if _, err := c.Write(frag[:9]); err != nil {
				return err
			}
			if _, err := c.Write(frag[9:]); err != nil {
				return err
			}
		}
		return nil
	})
	got, err := Probe(context.Background(), addr)
	if err != nil {
		t.Fatal(err)
	}
	want := ResolverInfo{
		Version:  Version{Major: 5, Minor: 7},
		Bindings: []StringBinding{{TowerID: 7, Address: "lab"}},
		Security: []SecurityBinding{{AuthnSvc: 10}, {AuthnSvc: 9, Principal: "s"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("result = %+v, want %+v", got, want)
	}
}

func TestProbeReportsResolverStatus(t *testing.T) {
	addr := scriptedPeer(t, func(c net.Conn) error {
		if err := acceptProbe(c); err != nil {
			return err
		}
		// Error response with null bindings and Win32 status 5.
		_, err := c.Write(response(3, 2, 16, fixture("00 00 00 00 00 00 00 00 00 00 00 00 05 00 00 00")))
		return err
	})
	_, err := Probe(context.Background(), addr)
	var status *StatusError
	if !errors.As(err, &status) || status.Code != 5 {
		t.Fatalf("error = %v, want ServerAlive2 status 5", err)
	}
}

func TestProbeCancellationInterruptsRead(t *testing.T) {
	waiting := make(chan struct{})
	addr := scriptedPeer(t, func(c net.Conn) error {
		if err := acceptProbe(c); err != nil {
			return err
		}
		close(waiting)
		_, err := c.Read(make([]byte, 1))
		if !errors.Is(err, io.EOF) {
			return fmt.Errorf("peer read after cancellation = %v, want EOF", err)
		}
		return nil
	})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	result := make(chan error, 1)
	go func() {
		_, err := Probe(ctx, addr)
		result <- err
	}()
	select {
	case <-waiting:
		cancel()
	case <-ctx.Done():
		t.Fatal("did not reach response read")
	}
	if err := <-result; !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
}

func TestDecodeServerAlive2RejectsMalformedBindings(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func([]byte) []byte
	}{
		{"wrong conformant length", func(b []byte) []byte { b[8]++; return b }},
		{"oversized conformant length", func(b []byte) []byte { b[11] = 255; return b }},
		{"offset inside address", func(b []byte) []byte { b[14] = 3; return b }},
		{"missing string terminator", func(b []byte) []byte { b[24], b[26], b[28] = 1, 1, 1; return b }},
		{"missing security terminator", func(b []byte) []byte { b[44] = 1; return b }},
		{"null on success", func(b []byte) []byte { copy(b[4:], make([]byte, 4)); return b[:16] }},
		{"truncated status", func(b []byte) []byte { return b[:len(b)-1] }},
		{"extra trailing data", func(b []byte) []byte { return append(b, 0) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got, err := decodeServerAlive2(tc.edit(fixture(aliveStub))); err == nil {
				t.Fatalf("decoded malformed response as %+v", got)
			}
		})
	}
}

func FuzzDecodeServerAlive2(f *testing.F) {
	f.Add(fixture(aliveStub))
	f.Add([]byte{})
	f.Fuzz(func(t *testing.T, b []byte) {
		_, _ = decodeServerAlive2(b)
	})
}

func TestProbeRejectsInvalidRPC(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func([]byte)
		want   string
	}{
		{"unexpected call", func(p []byte) { p[12] = 3 }, "unexpected RPC call ID"},
		{"unexpected context", func(p []byte) { p[20] = 1 }, "presentation context"},
		{"unexpected auth", func(p []byte) { p[10] = 1 }, "authentication trailer"},
		{"missing first flag", func(p []byte) { p[3] = 2 }, "fragment sequence"},
		{"short length", func(p []byte) { p[8], p[9] = 15, 0 }, "fragment length"},
		{"oversized length", func(p []byte) { p[8], p[9] = 0, 32 }, "fragment length"},
		{"oversized hint", func(p []byte) { p[19] = 1 }, "stub size limit"},
		{"hint exceeds stub", func(p []byte) { p[16]++ }, "allocation hint"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			addr := scriptedPeer(t, func(c net.Conn) error {
				if err := acceptProbe(c); err != nil {
					return err
				}
				stub := fixture(aliveStub)
				p := response(3, 2, uint32(len(stub)), stub)
				tc.change(p)
				_, err := c.Write(p)
				return err
			})
			_, err := Probe(context.Background(), addr)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want %s", err, tc.want)
			}
		})
	}
}

func TestProbeDistinguishesRPCFault(t *testing.T) {
	addr := scriptedPeer(t, func(c net.Conn) error {
		if err := acceptProbe(c); err != nil {
			return err
		}
		// nca_s_op_rng_error, marked as not executed.
		_, err := c.Write(fixture("05 00 03 23 10 00 00 00 20 00 00 00 02 00 00 00" +
			" 00 00 00 00 00 00 00 00 02 00 01 1c 00 00 00 00"))
		return err
	})
	_, err := Probe(context.Background(), addr)
	var fault *rpc.FaultError
	if !errors.As(err, &fault) || fault.Code != 0x1c010002 {
		t.Fatalf("error = %v, want RPC fault 0x1c010002", err)
	}
}

func TestProbeDoesNotCallRejectedBinding(t *testing.T) {
	addr := scriptedPeer(t, func(c net.Conn) error {
		if err := expectPDU(c, bindRequest); err != nil {
			return err
		}
		ack := fixture(bindAck)
		ack[36], ack[38] = 2, 1 // Provider rejection, abstract syntax unsupported.
		clearSyntax := make([]byte, 20)
		copy(ack[40:], clearSyntax)
		if _, err := c.Write(ack); err != nil {
			return err
		}
		if _, err := c.Read(make([]byte, 1)); !errors.Is(err, io.EOF) {
			return fmt.Errorf("peer read after rejection = %v, want EOF", err)
		}
		return nil
	})
	_, err := Probe(context.Background(), addr)
	var bind *rpc.BindError
	if !errors.As(err, &bind) || bind.Result != 2 || bind.Reason != 1 {
		t.Fatalf("error = %v, want provider rejection reason 1", err)
	}
}
