package rpc

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/huskar-t/opcda/internal/dcom/auth"
)

var callbackGroups uint32

type callbackRequest struct {
	call        uint32
	context, op uint16
	object      [16]byte
	fragments   int
	stub        []byte
}

const (
	ptAlterContext     = 14
	ptAlterContextResp = 15
	objectUUID         = 0x80
)

// ServeLoopbackCallback serves the disposable-VM transport. Both ends must
// be loopback addresses and the caller must isolate any forwarding to it.
// When credentials are supplied, each call must have verified NTLMv2 integrity.
func ServeLoopbackCallback(conn net.Conn, credentials *auth.Credentials, public func(Syntax) bool, supports func(Syntax) bool, dispatch func(Syntax, [16]byte, uint16, []byte, bool) ([]byte, uint32)) error {
	for _, a := range []net.Addr{conn.LocalAddr(), conn.RemoteAddr()} {
		tcp, ok := a.(*net.TCPAddr)
		if !ok || !tcp.IP.IsLoopback() {
			return errors.New("callback lab transport requires loopback")
		}
	}
	le := binary.LittleEndian
	contexts := make(map[uint16]Syntax)
	var association uint32
	var negotiate, challenge []byte
	var session *auth.Session
	var authContext uint32
	var headers bool
	var authCall uint32
	var secured bool
	var pending *callbackRequest
	writeResponse := func(p packet) error {
		// Arm the deadline after reading and processing the request. An
		// authenticated association can sit idle indefinitely between calls.
		if err := conn.SetWriteDeadline(time.Now().Add(15 * time.Second)); err != nil {
			return err
		}
		return writePacket(conn, p)
	}
	for {
		// Give handshakes a read deadline. Authenticated DCOM peers
		// may keep an association idle between subscriptions.
		var deadline time.Time
		if session == nil {
			deadline = time.Now().Add(15 * time.Second)
		}
		if err := conn.SetReadDeadline(deadline); err != nil {
			return err
		}
		p, call, err := readIncoming(conn)
		if err != nil {
			if challenge != nil {
				return fmt.Errorf("callback handshake ended before AUTH3: %w", err)
			}
			return err
		}
		if pending != nil && p[2] != ptRequest {
			return errors.New("interleaved RPC callback fragments")
		}
		b := p[headerSize:]
		var trailer securityTrailer
		if p.authLen() != 0 {
			start := len(p) - p.authLen() - trailerLen
			if credentials == nil || start < headerSize || start%4 != 0 {
				return errors.New("unexpected incoming RPC authentication")
			}
			t := p[start:]
			padding := int(t[2])
			if t[0] != ntlmAuth || t[1] != packetIntegrity || padding > 15 || start-padding < headerSize {
				return fmt.Errorf("unsupported incoming RPC authentication type %d level %d", t[0], t[1])
			}
			id := le.Uint32(t[4:])
			if p[2] == ptBind && association == 0 {
				authContext = id
				secured = true
			} else if id != authContext {
				return errors.New("unexpected incoming RPC authentication context")
			}
			b = p[headerSize : start-padding]
			trailer = securityTrailer{body: b, token: t[trailerLen:]}
		} else if secured && !(p[2] == ptAlterContext && session != nil && headers) {
			return errors.New("incoming callback requires NTLMv2 integrity")
		}
		switch p[2] {
		case ptBind, ptAlterContext:
			if challenge != nil || p[3]&(firstFrag|lastFrag) != firstFrag|lastFrag || (p[2] == ptBind) != (association == 0) {
				return errors.New("invalid callback bind flags")
			}
			ack, err := callbackBind(b, contexts, func(s Syntax) bool { return supports(s) && (secured || public(s)) })
			if err != nil {
				return err
			}
			if association == 0 {
				association = atomic.AddUint32(&callbackGroups, 1)
			}
			le.PutUint32(ack[4:], association)
			if p[2] == ptBind {
				address := append([]byte(strconv.Itoa(conn.LocalAddr().(*net.TCPAddr).Port)), 0)
				body := le.AppendUint16(append([]byte(nil), ack[:8]...), uint16(len(address)))
				body = append(body, address...)
				for len(body)%4 != 0 {
					body = append(body, 0)
				}
				ack = append(body, ack[12:]...)
			}
			typ := byte(ptBindAck)
			if p[2] == ptAlterContext {
				typ = ptAlterContextResp
			}
			if secured && p.authLen() != 0 {
				ackFlags := byte(firstFrag | lastFrag)
				var token []byte
				if typ == ptBindAck {
					headers = p[3]&headerSignFlag != 0
					if headers {
						ackFlags |= headerSignFlag
					}
					authCall = call
					negotiate = append([]byte(nil), trailer.token...)
					challenge, err = auth.NewChallenge(negotiate, "OPC-GO-LAB")
					if err != nil {
						return err
					}
					token = challenge
				} else {
					if session == nil || len(trailer.token) != signatureLen {
						return errors.New("unsupported authenticated alter-context request")
					}
					trailer.padded = p[headerSize : len(p)-p.authLen()-trailerLen]
					if err := session.Verify(p.protectedData(headers, trailer), trailer.token); err != nil {
						return err
					}
					reply, err := protectCallbackResponse(session, headers, authContext, typ, call, ack, 0)
					if err != nil {
						return err
					}
					if err := writeResponse(reply); err != nil {
						return err
					}
					continue
				}
				ackPacket := callbackAuthPDU(typ, ackFlags, call, ack, (-len(ack))&3, token, authContext)
				if err := writeResponse(ackPacket); err != nil {
					return err
				}
			} else if err := writeResponse(buildPDU(typ, firstFrag|lastFrag, call, ack)); err != nil {
				return err
			}
		case ptAuth3:
			if credentials == nil || challenge == nil || session != nil || call != authCall || len(b) != 4 {
				return errors.New("unexpected callback RPC AUTH3")
			}
			session, err = auth.Accept(negotiate, challenge, trailer.token, *credentials)
			if err != nil {
				return err
			}
			negotiate, challenge = nil, nil
		case ptRequest:
			if len(b) < 8 || association == 0 || p[3]&^byte(objectUUID|firstFrag|lastFrag) != 0 {
				return errors.New("invalid callback request")
			}
			id := le.Uint16(b[4:])
			syntax, valid := contexts[id]
			op := le.Uint16(b[6:])
			var obj [16]byte
			stub := b[8:]
			if p[3]&objectUUID != 0 {
				if len(stub) < 16 {
					return errors.New("truncated callback object UUID")
				}
				copy(obj[:], stub)
				stub = stub[16:]
			}
			if secured {
				if session == nil || len(trailer.token) != signatureLen {
					return errors.New("unauthenticated callback request")
				}
				prefix := len(b) - len(stub)
				trailer.padded = p[headerSize+prefix : len(p)-p.authLen()-trailerLen]
				if err := session.Verify(p.protectedData(headers, trailer), trailer.token); err != nil {
					return err
				}
			}
			if p[3]&firstFrag != 0 {
				if pending != nil {
					return errors.New("interleaved RPC callback requests")
				}
				pending = &callbackRequest{call: call, context: id, op: op, object: obj}
			} else if pending == nil || pending.call != call || pending.context != id || pending.op != op ||
				(p[3]&objectUUID != 0 && obj != pending.object) {
				return errors.New("invalid RPC callback fragment sequence")
			}
			pending.fragments++
			if pending.fragments > maxFragments || le.Uint32(b) > maxStub || len(stub) > maxStub-len(pending.stub) {
				return errors.New("RPC callback exceeds request limits")
			}
			pending.stub = append(pending.stub, stub...)
			if p[3]&lastFrag == 0 {
				continue
			}
			stub, obj = pending.stub, pending.object
			pending = nil
			if secured {
				stub, err = stripVerificationTrailer(stub, syntax, p, id, op, headers)
				if err != nil {
					return err
				}
			}
			var reply []byte
			fault := uint32(0x1c00001c) // nca_s_fault_context_mismatch
			if valid && (secured || public(syntax)) {
				reply, fault = dispatch(syntax, obj, op, stub, session != nil)
			}
			if len(reply) > defaultFrag-headerSize-8 {
				return errors.New("callback RPC reply exceeds fragment limit")
			}
			out := make([]byte, 8, 8+len(reply))
			le.PutUint16(out[4:], id)
			typ := byte(ptResponse)
			if fault != 0 {
				typ = ptFault
				out = le.AppendUint32(out, fault)
				out = le.AppendUint32(out, 0)
			} else {
				le.PutUint32(out, uint32(len(reply)))
				out = append(out, reply...)
			}
			if session != nil {
				p, err := protectCallbackResponse(session, headers, authContext, typ, call, out, 8)
				if err != nil {
					return err
				}
				if err := writeResponse(p); err != nil {
					return err
				}
			} else if err := writeResponse(buildPDU(typ, firstFrag|lastFrag, call, out)); err != nil {
				return err
			}
		default:
			return errors.New("unsupported callback RPC packet")
		}
	}
}

func callbackAuthPDU(typ, flags byte, call uint32, body []byte, padding int, token []byte, securityContext uint32) packet {
	p := buildAuthPDU(typ, flags, call, body, padding, token)
	binary.LittleEndian.PutUint32(p[len(p)-len(token)-4:], securityContext)
	return p
}

func protectCallbackResponse(session *auth.Session, headers bool, securityContext uint32, typ byte, call uint32, body []byte, prefix int) (packet, error) {
	padding := (-(len(body) - prefix)) & 15
	p := callbackAuthPDU(typ, firstFrag|lastFrag, call, body, padding, make([]byte, signatureLen), securityContext)
	end := len(p) - signatureLen - trailerLen
	data := p[headerSize+prefix : end]
	if headers {
		data = p[:len(p)-signatureLen]
	}
	tag, err := session.Sign(data)
	if err != nil {
		return nil, err
	}
	copy(p[len(p)-signatureLen:], tag[:])
	return p, nil
}

func readIncoming(r io.Reader) (packet, uint32, error) {
	var h [headerSize]byte
	if _, err := io.ReadFull(r, h[:]); err != nil {
		return nil, 0, err
	}
	return func() (packet, uint32, error) {
		call := binary.LittleEndian.Uint32(h[12:])
		p, err := readPacket(io.MultiReader(bytes.NewReader(h[:]), r), call, defaultFrag)
		return p, call, err
	}()
}

func callbackBind(b []byte, contexts map[uint16]Syntax, supports func(Syntax) bool) ([]byte, error) {
	le := binary.LittleEndian
	bad := errors.New("invalid callback presentation contexts")
	if len(b) < 12 || b[8] == 0 || b[8] > 16 || le.Uint16(b) < 128 || le.Uint16(b[2:]) < 128 {
		return nil, bad
	}
	n := int(b[8])
	ack := make([]byte, 16, 16+24*n)
	le.PutUint16(ack, defaultFrag)
	le.PutUint16(ack[2:], defaultFrag)
	le.PutUint32(ack[4:], 1)
	ack[12] = b[8]
	b = b[12:]
	for i := 0; i < n; i++ {
		if len(b) < 24 || b[2] == 0 || int(b[2]) > (len(b)-24)/20 {
			return nil, bad
		}
		id := le.Uint16(b)
		s := Syntax{UUID: [16]byte(b[4:20]), Version: le.Uint32(b[20:24])}
		transferCount := int(b[2])
		b = b[24:]
		reply := make([]byte, 24)
		if supports(s) {
			for j := 0; j < transferCount; j++ {
				if bytes.Equal(b[20*j:20*(j+1)], ndr32[:]) {
					if previous, exists := contexts[id]; (exists && previous != s) || len(contexts) >= 64 {
						return nil, bad
					}
					contexts[id] = s
					copy(reply[4:], ndr32[:])
					break
				}
			}
			if reply[4] == 0 {
				le.PutUint16(reply, 2)
				le.PutUint16(reply[2:], 2)
			}
		} else {
			le.PutUint16(reply, 2)
			le.PutUint16(reply[2:], 1)
		}
		b = b[20*transferCount:]
		ack = append(ack, reply...)
	}
	if len(b) != 0 {
		return nil, bad
	}
	return ack, nil
}
