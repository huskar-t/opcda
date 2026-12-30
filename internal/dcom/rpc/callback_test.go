package rpc

import (
	"context"
	"net"
	"os"
	"testing"
	"time"
)

func TestLoopbackCallbackAssociation(t *testing.T) {
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	syntax := Syntax{UUID: [16]byte{42}}
	go func() {
		c, err := l.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		_ = ServeLoopbackCallback(&callbackDeadlineConn{Conn: c}, nil, func(s Syntax) bool { return s == syntax }, func(s Syntax) bool { return s == syntax }, func(s Syntax, object [16]byte, op uint16, b []byte, authenticated bool) ([]byte, uint32) {
			if s != syntax || object != [16]byte{} || op != 5 || string(b) != "request" {
				return nil, 0x1c010002
			}
			return []byte("response"), 0
		})
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	out, err := CallWithoutAuth(ctx, l.Addr().String(), syntax, 5, []byte("request"))
	if err != nil || string(out) != "response" {
		t.Fatalf("response = %q, %v", out, err)
	}
}

func TestCallbackRequestFragmentOrder(t *testing.T) {
	for _, badCall := range []bool{false, true} {
		name := "in order"
		if badCall {
			name = "interleaved"
		}
		t.Run(name, func(t *testing.T) {
			l, err := net.Listen("tcp4", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer l.Close()
			syntax := Syntax{UUID: [16]byte{42}}
			end := make(chan error, 1)
			go func() {
				c, err := l.Accept()
				if err != nil {
					end <- err
					return
				}
				defer c.Close()
				end <- ServeLoopbackCallback(c, nil, func(s Syntax) bool { return s == syntax }, func(s Syntax) bool { return s == syntax }, func(s Syntax, object [16]byte, op uint16, b []byte, authenticated bool) ([]byte, uint32) {
					if s != syntax || object != [16]byte{19} || op != 3 || string(b) != "fragmented" {
						return nil, 0x1c010002
					}
					return []byte("ok"), 0
				})
			}()
			c, err := net.DialTimeout("tcp4", l.Addr().String(), time.Second)
			if err != nil {
				t.Fatal(err)
			}
			defer c.Close()
			c.SetDeadline(time.Now().Add(2 * time.Second))
			if err := writePDU(c, ptBind, 1, bindBody(syntax)); err != nil {
				t.Fatal(err)
			}
			if ack, err := readPDU(c, 1, defaultFrag); err != nil || ack.typ != ptBindAck {
				t.Fatalf("bind = %+v, %v", ack, err)
			}
			first := []byte{10, 0, 0, 0, 0, 0, 3, 0}
			obj := [16]byte{19}
			first = append(first, obj[:]...)
			first = append(first, "frag"...)
			if err := writePacket(c, buildPDU(ptRequest, firstFrag|objectUUID, 2, first)); err != nil {
				t.Fatal(err)
			}
			call := uint32(2)
			if badCall {
				call = 3
			}
			last := append([]byte{6, 0, 0, 0, 0, 0, 3, 0}, "mented"...)
			if err := writePacket(c, buildPDU(ptRequest, lastFrag, call, last)); err != nil {
				t.Fatal(err)
			}
			if badCall {
				select {
				case err := <-end:
					if err == nil || err.Error() != "invalid RPC callback fragment sequence" {
						t.Fatalf("unexpected fragment error: %v", err)
					}
				case <-time.After(time.Second):
					t.Fatal("interleaved fragments accepted")
				}
				return
			}
			p, err := readPDU(c, call, defaultFrag)
			if err != nil || p.typ != ptResponse || len(p.body) != 10 || string(p.body[8:]) != "ok" {
				t.Fatalf("response = %+v, %v", p, err)
			}
		})
	}
}

// A read can block past a previously armed write deadline. The wrapper
// simulates that passage of time without making the test sleep.
type callbackDeadlineConn struct {
	net.Conn
	expired bool
}

func (c *callbackDeadlineConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	if n > 0 {
		c.expired = true
	}
	return n, err
}

func (c *callbackDeadlineConn) SetWriteDeadline(t time.Time) error {
	c.expired = false
	return c.Conn.SetWriteDeadline(t)
}

func (c *callbackDeadlineConn) Write(p []byte) (int, error) {
	if c.expired {
		return 0, os.ErrDeadlineExceeded
	}
	return c.Conn.Write(p)
}
