package rpc

import (
	"bytes"
	"encoding/binary"
	"errors"
)

var verificationMagic = []byte{0x8a, 0xe3, 0x13, 0x71, 0x02, 0xf4, 0x36, 0x71}

func stripVerificationTrailer(stub []byte, syntax Syntax, p packet, contextID, op uint16, headers bool) ([]byte, error) {
	le := binary.LittleEndian
	bad := errors.New("invalid signed RPC verification trailer")
	// MS-RPCE 2.2.2.13. Search near the tail for the aligned marker
	// after verifying the packet signature.
	for i := (len(stub) - 12) &^ 3; i >= 0 && len(stub)-i <= 256; i -= 4 {
		if !bytes.Equal(stub[i:i+8], verificationMagic) {
			continue
		}
		b := stub[i+8:]
		var seen uint8
		for len(b) >= 4 {
			cmd, n := le.Uint16(b), int(le.Uint16(b[2:]))
			if n%4 != 0 || n > len(b)-4 {
				return nil, bad
			}
			data := b[4 : 4+n]
			kind := cmd & 0x3fff
			if kind >= 1 && kind <= 3 {
				bit := uint8(1 << kind)
				if seen&bit != 0 {
					return nil, bad
				}
				seen |= bit
			}
			switch kind {
			case 1:
				if n != 4 {
					return nil, bad
				}
			case 2:
				if n != 40 || !bytes.Equal(data[:16], syntax.UUID[:]) ||
					le.Uint32(data[16:]) != syntax.Version || !bytes.Equal(data[20:], ndr32[:]) {
					return nil, bad
				}
			case 3:
				if n != 16 || data[0] != p[2] || !bytes.Equal(data[4:8], p[4:8]) || !bytes.Equal(data[8:12], p[12:16]) ||
					le.Uint16(data[12:]) != contextID || le.Uint16(data[14:]) != op {
					return nil, bad
				}
			default:
				if cmd&0x8000 != 0 {
					return nil, bad
				}
			}
			b = b[4+n:]
			if cmd&0x4000 != 0 {
				if len(b) != 0 || (!headers && seen&(1<<3) == 0) {
					return nil, bad
				}
				return stub[:i], nil
			}
		}
		return nil, bad
	}
	if !headers {
		return nil, bad
	}
	return stub, nil
}
