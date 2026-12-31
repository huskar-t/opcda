// Package auth implements the NTLMv2 client operations needed by DCOM.
package auth

import (
	"bytes"
	"crypto/hmac"
	"crypto/md5"
	"crypto/rand"
	"crypto/rc4"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"strings"
	"time"
	"unicode/utf16"
)

const (
	unicodeFlag   uint32 = 1 << 0
	requestTarget uint32 = 1 << 2
	sign          uint32 = 1 << 4
	ntlm          uint32 = 1 << 9
	alwaysSign    uint32 = 1 << 15
	extended      uint32 = 1 << 19
	targetInfo    uint32 = 1 << 23
	versionFlag   uint32 = 1 << 25
	sign128       uint32 = 1 << 29
	keyExchange   uint32 = 1 << 30
	sign56        uint32 = 1 << 31
	requiredFlags        = unicodeFlag | sign | ntlm | extended
	offeredFlags         = requiredFlags | requestTarget | alwaysSign | sign128 | keyExchange | sign56
	maxTokenLen          = 1 << 14
)

var errInvalidChallenge = errors.New("invalid NTLM challenge")

type Credentials struct {
	Domain   string
	User     string
	Password string
}

func Negotiate() []byte {
	b := make([]byte, 32)
	copy(b, "NTLMSSP\x00")
	b[8] = 1
	binary.LittleEndian.PutUint32(b[12:], offeredFlags)
	return b
}

func Authenticate(negotiate, challenge []byte, c Credentials) ([]byte, *Session, error) {
	now := time.Now()
	return authenticate(negotiate, challenge, c, uint64(now.Unix()+11644473600)*10000000+uint64(now.Nanosecond()/100), rand.Reader, true)
}

func authenticate(negotiate, challenge []byte, c Credentials, clientTimestamp uint64, random io.Reader, includeBindings bool) ([]byte, *Session, error) {
	if c.User == "" || c.Password == "" || len(c.Domain) > 256 || len(c.User) > 256 || len(c.Password) > 1024 {
		return nil, nil, errors.New("invalid NTLM credential fields")
	}
	if len(negotiate) != 32 || !isMessage(negotiate, 1) ||
		len(challenge) < 48 || len(challenge) > maxTokenLen || !isMessage(challenge, 2) {
		return nil, nil, errInvalidChallenge
	}
	flags := binary.LittleEndian.Uint32(challenge[20:])
	negotiated := flags & offeredFlags & binary.LittleEndian.Uint32(negotiate[12:])
	if negotiated&requiredFlags != requiredFlags || flags&targetInfo == 0 {
		return nil, nil, errors.New("NTLM peer did not negotiate NTLMv2 signing with target information")
	}
	minimum := 48
	if flags&versionFlag != 0 {
		minimum = 56
	}
	info, err := payload(challenge, 40, minimum)
	if err != nil {
		return nil, nil, err
	}
	avs, err := parseAVPairs(info)
	if err != nil {
		return nil, nil, err
	}
	stamp := avs.timestamp
	if !avs.hasTimestamp {
		stamp = clientTimestamp
	}

	var nonce [8]byte
	if _, err := io.ReadFull(random, nonce[:]); err != nil {
		return nil, nil, fmt.Errorf("NTLM client challenge: %w", err)
	}

	info = append([]byte(nil), info[:len(info)-4]...)
	if avs.hasTimestamp {
		if avs.flagsOffset >= 0 {
			f := binary.LittleEndian.Uint32(info[avs.flagsOffset:])
			binary.LittleEndian.PutUint32(info[avs.flagsOffset:], f|2)
		} else {
			info = appendAV(info, 6, []byte{2, 0, 0, 0})
		}
	}
	if includeBindings {
		if !avs.hasChannel {
			info = appendAV(info, 10, make([]byte, 16))
		}
		if !avs.hasTarget {
			info = appendAV(info, 9, nil)
		}
	}
	info = append(info, 0, 0, 0, 0)
	temp := make([]byte, 28, 32+len(info))
	temp[0], temp[1] = 1, 1
	binary.LittleEndian.PutUint64(temp[8:], stamp)
	copy(temp[16:], nonce[:])
	temp = append(temp, info...)
	temp = append(temp, 0, 0, 0, 0)

	ntHash := md4sum(utf16Bytes(c.Password))
	key := mac(ntHash[:], utf16Bytes(strings.ToUpper(c.User)+c.Domain))
	proof := mac(key[:], challenge[24:32], temp)
	base := mac(key[:], proof[:])
	lm := make([]byte, 24)
	if !avs.hasTimestamp {
		h := mac(key[:], challenge[24:32], nonce[:])
		copy(lm, h[:])
		copy(lm[16:], nonce[:])
	}
	exported := base
	var encrypted []byte
	if negotiated&keyExchange != 0 {
		if _, err := io.ReadFull(random, exported[:]); err != nil {
			return nil, nil, fmt.Errorf("NTLM session key: %w", err)
		}
		cipher, _ := rc4.NewCipher(base[:])
		encrypted = make([]byte, 16)
		cipher.XORKeyStream(encrypted, exported[:])
	}
	messageLen := 72
	if avs.hasTimestamp {
		messageLen += 16
	}
	msg := make([]byte, messageLen)
	copy(msg, "NTLMSSP\x00")
	msg[8] = 3
	binary.LittleEndian.PutUint32(msg[60:], negotiated)
	msg = appendPayload(msg, 28, utf16Bytes(c.Domain))
	msg = appendPayload(msg, 36, utf16Bytes(c.User))
	msg = appendPayload(msg, 44, nil)
	msg = appendPayload(msg, 12, lm)
	msg = appendPayload(msg, 20, append(proof[:], temp...))
	msg = appendPayload(msg, 52, encrypted)
	if avs.hasTimestamp {
		mic := mac(exported[:], negotiate, challenge, msg)
		copy(msg[72:88], mic[:])
	}
	return msg, newSession(exported, negotiated), nil
}

func isMessage(b []byte, typ uint32) bool {
	return len(b) >= 12 && string(b[:8]) == "NTLMSSP\x00" && binary.LittleEndian.Uint32(b[8:12]) == typ
}

func utf16Bytes(s string) []byte {
	u := utf16.Encode([]rune(s))
	b := make([]byte, len(u)*2)
	for i, c := range u {
		binary.LittleEndian.PutUint16(b[i*2:], c)
	}
	return b
}

func payload(b []byte, desc, minimum int) ([]byte, error) {
	if desc < 0 || desc+8 > len(b) {
		return nil, errInvalidChallenge
	}
	n := uint32(binary.LittleEndian.Uint16(b[desc:]))
	off := binary.LittleEndian.Uint32(b[desc+4:])
	if n == 0 {
		return nil, nil
	}
	if off < uint32(minimum) || off > uint32(len(b)) || n > uint32(len(b))-off {
		return nil, errInvalidChallenge
	}
	return b[off : off+n], nil
}

func appendPayload(b []byte, desc int, data []byte) []byte {
	n := uint16(len(data))
	binary.LittleEndian.PutUint16(b[desc:], n)
	binary.LittleEndian.PutUint16(b[desc+2:], n)
	binary.LittleEndian.PutUint32(b[desc+4:], uint32(len(b)))
	return append(b, data...)
}

type avPairs struct {
	timestamp                           uint64
	flagsOffset                         int
	hasTimestamp, hasChannel, hasTarget bool
}

func parseAVPairs(b []byte) (avPairs, error) {
	out := avPairs{flagsOffset: -1}
	var seen [11]bool
	for i := 0; len(b)-i >= 4; {
		id, size := binary.LittleEndian.Uint16(b[i:]), int(binary.LittleEndian.Uint16(b[i+2:]))
		i += 4
		if size > len(b)-i {
			break
		}
		if int(id) < len(seen) {
			if seen[id] {
				break
			}
			seen[id] = true
		}
		switch id {
		case 0:
			if size == 0 && i == len(b) && seen[1] && seen[2] {
				return out, nil
			}
			return avPairs{}, errInvalidChallenge
		case 1, 2:
			if size < 2 || size%2 != 0 {
				return avPairs{}, errInvalidChallenge
			}
		case 6:
			if size != 4 {
				return avPairs{}, errInvalidChallenge
			}
			out.flagsOffset = i
		case 7:
			if size != 8 {
				return avPairs{}, errInvalidChallenge
			}
			out.timestamp, out.hasTimestamp = binary.LittleEndian.Uint64(b[i:]), true
		case 9:
			out.hasTarget = true
		case 10:
			if size != 16 || !bytes.Equal(b[i:i+size], make([]byte, 16)) {
				return avPairs{}, errors.New("NTLM channel binding requires an outer secure channel")
			}
			out.hasChannel = true
		}
		i += size
	}
	return avPairs{}, errInvalidChallenge
}

func appendAV(b []byte, id uint16, value []byte) []byte {
	b = binary.LittleEndian.AppendUint16(b, id)
	b = binary.LittleEndian.AppendUint16(b, uint16(len(value)))
	return append(b, value...)
}

func mac(key []byte, parts ...[]byte) [16]byte {
	h := hmac.New(md5.New, key)
	for _, p := range parts {
		h.Write(p)
	}
	var out [16]byte
	h.Sum(out[:0])
	return out
}

type direction struct {
	signKey [16]byte
	cipher  *rc4.Cipher
	seq     uint64
}

func newDirection(key [16]byte, flags uint32, name string) direction {
	signKey := md5.Sum(append(key[:], "session key to "+name+" signing key magic constant\x00"...))
	d := direction{signKey: signKey}
	if flags&keyExchange != 0 {
		n := 5
		if flags&sign128 != 0 {
			n = 16
		} else if flags&sign56 != 0 {
			n = 7
		}
		sealKey := md5.Sum(append(append([]byte(nil), key[:n]...), "session key to "+name+" sealing key magic constant\x00"...))
		d.cipher, _ = rc4.NewCipher(sealKey[:])
	}
	return d
}

func (d *direction) signature(data []byte) ([16]byte, error) {
	var sig [16]byte
	if d.seq > math.MaxUint32 {
		return sig, errors.New("NTLM signature sequence exhausted")
	}
	binary.LittleEndian.PutUint32(sig[:4], 1)
	binary.LittleEndian.PutUint32(sig[12:], uint32(d.seq))
	tag := mac(d.signKey[:], sig[12:], data)
	copy(sig[4:12], tag[:8])
	if d.cipher != nil {
		d.cipher.XORKeyStream(sig[4:12], sig[4:12])
	}
	d.seq++
	return sig, nil
}

// Session holds the independent message protection state for each direction.
// Use it serially and discard it after any failed verification.
type Session struct {
	send, recv direction
}

func newSession(key [16]byte, flags uint32) *Session {
	return &Session{send: newDirection(key, flags, "client-to-server"), recv: newDirection(key, flags, "server-to-client")}
}

func (s *Session) Sign(p []byte) ([16]byte, error) { return s.send.signature(p) }

func (s *Session) Verify(p, signature []byte) error {
	want, err := s.recv.signature(p)
	if err != nil {
		return err
	}
	if !hmac.Equal(signature, want[:]) {
		return errors.New("NTLM message signature verification failed")
	}
	return nil
}
