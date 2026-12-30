package auth

import (
	"bytes"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rc4"
	"encoding/binary"
	"errors"
	"strings"
	"time"
	"unicode/utf16"
)

var errInvalidReverseAuth = errors.New("incoming NTLMv2 credentials or integrity proof rejected")

// NewChallenge creates a fresh NTLMv2 integrity challenge for a configured peer.
func NewChallenge(negotiate []byte, domain string) ([]byte, error) {
	if len(negotiate) < 32 || len(negotiate) > maxTokenLen || !isMessage(negotiate, 1) || domain == "" || len(domain) > 256 {
		return nil, errInvalidReverseAuth
	}
	le := binary.LittleEndian
	flags := le.Uint32(negotiate[12:]) & (offeredFlags | 1<<20) // NTLM identify-level negotiation.
	if flags&requiredFlags != requiredFlags {
		return nil, errInvalidReverseAuth
	}
	b := make([]byte, 48)
	copy(b, "NTLMSSP\x00")
	b[8] = 2
	le.PutUint32(b[20:], flags|targetInfo|1<<17) // NTLM target is a server.
	if _, err := rand.Read(b[24:32]); err != nil {
		return nil, err
	}
	name := utf16Bytes(domain)
	av := appendAV(nil, 1, name)
	av = appendAV(av, 2, name)
	now := time.Now()
	av = appendAV(av, 7, le.AppendUint64(nil, uint64(now.Unix()+11644473600)*10000000+uint64(now.Nanosecond()/100)))
	av = append(av, 0, 0, 0, 0)
	b = appendPayload(b, 12, name)
	return appendPayload(b, 40, av), nil
}

// Accept verifies the single configured peer and requires an NTLMv2 proof and MIC.
func Accept(negotiate, challenge, msg []byte, expected Credentials) (*Session, error) {
	bad := errInvalidReverseAuth
	if expected.User == "" || expected.Password == "" || len(expected.Password) > 1024 ||
		len(negotiate) < 32 || !isMessage(negotiate, 1) || len(challenge) < 48 || !isMessage(challenge, 2) ||
		len(msg) < 80 || len(msg) > maxTokenLen || !isMessage(msg, 3) {
		return nil, bad
	}
	le := binary.LittleEndian
	flags := le.Uint32(msg[60:])
	mask := uint32(requiredFlags | keyExchange | sign128 | sign56)
	if flags&mask != le.Uint32(challenge[20:])&mask || flags&requiredFlags != requiredFlags {
		return nil, bad
	}
	// Windows includes a VERSION slot when it negotiated the flag. Some
	// senders reserve the same eight bytes even when VERSION is absent.
	micEnd := 80
	if flags&versionFlag != 0 {
		micEnd = 88
	}
	first := len(msg)
	for _, desc := range []int{12, 20, 28, 36, 44, 52} {
		if le.Uint16(msg[desc:]) != 0 {
			off := le.Uint32(msg[desc+4:])
			if uint64(off) < uint64(first) {
				first = int(off)
			}
		}
	}
	if micEnd == 80 && first == 88 && bytes.Equal(msg[64:72], make([]byte, 8)) {
		micEnd = 88
	}
	if len(msg) < micEnd || first < micEnd {
		return nil, bad
	}
	d, errD := payload(msg, 28, micEnd)
	u, errU := payload(msg, 36, micEnd)
	nt, errNT := payload(msg, 20, micEnd)
	encrypted, errKey := payload(msg, 52, micEnd)
	if errD != nil || errU != nil || errNT != nil || errKey != nil || len(u) == 0 || len(nt) < 48 ||
		len(d)%2 != 0 || len(u)%2 != 0 {
		return nil, bad
	}
	domain, user := ntlmText(d), ntlmText(u)
	if !strings.EqualFold(user, expected.User) || !strings.EqualFold(domain, expected.Domain) {
		return nil, bad
	}
	info, err := payload(challenge, 40, 48)
	if err != nil {
		return nil, bad
	}
	av, err := parseAVPairs(info)
	temp := nt[16:]
	if err != nil || !av.hasTimestamp || le.Uint64(temp[8:]) != av.timestamp ||
		!bytes.Equal(temp[:8], []byte{1, 1, 0, 0, 0, 0, 0, 0}) ||
		!bytes.Equal(temp[24:28], []byte{0, 0, 0, 0}) || !bytes.Equal(temp[len(temp)-4:], []byte{0, 0, 0, 0}) {
		return nil, bad
	}
	clientAV, err := parseAVPairs(temp[28 : len(temp)-4])
	if err != nil || clientAV.flagsOffset < 0 || le.Uint32(temp[28+clientAV.flagsOffset:])&2 == 0 {
		return nil, bad
	}
	hash := md4sum(utf16Bytes(expected.Password))
	key := mac(hash[:], utf16Bytes(strings.ToUpper(user)+domain))
	proof := mac(key[:], challenge[24:32], temp)
	if !hmac.Equal(proof[:], nt[:16]) {
		return nil, bad
	}
	base := mac(key[:], proof[:])
	exported := base
	if flags&keyExchange != 0 {
		if len(encrypted) != 16 {
			return nil, bad
		}
		c, _ := rc4.NewCipher(base[:])
		c.XORKeyStream(exported[:], encrypted)
	} else if len(encrypted) != 0 {
		return nil, bad
	}
	zeroed := append([]byte(nil), msg...)
	copy(zeroed[micEnd-16:micEnd], make([]byte, 16))
	mic := mac(exported[:], negotiate, challenge, zeroed)
	if !hmac.Equal(mic[:], msg[micEnd-16:micEnd]) {
		return nil, bad
	}
	session := newSession(exported, flags)
	session.send, session.recv = session.recv, session.send
	return session, nil
}

func ntlmText(b []byte) string {
	u := make([]uint16, len(b)/2)
	for i := range u {
		u[i] = binary.LittleEndian.Uint16(b[2*i:])
	}
	return string(utf16.Decode(u))
}
