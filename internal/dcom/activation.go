package dcom

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"

	"github.com/huskar-t/opcda/internal/dcom/auth"
	"github.com/huskar-t/opcda/internal/dcom/rpc"
)

var (
	activationSyntax = rpc.Syntax{UUID: [16]byte{0xb8, 0x4a, 0x9f, 0x4d, 0x1c, 0x7d, 0xcf, 0x11, 0x86, 0x1e, 0, 0x20, 0xaf, 0x6e, 0x7c, 0x57}}
	opcServerIID     = [16]byte{0x4d, 0x3a, 0xc1, 0x39, 0x1e, 0x01, 0xd0, 0x11, 0x96, 0x75, 0x00, 0x20, 0xaf, 0xd8, 0xad, 0xb3}
)

type ActivationError struct {
	Stage string
	Code  uint32
}

func (e *ActivationError) Error() string {
	return fmt.Sprintf("RemoteActivation %s 0x%08x", e.Stage, e.Code)
}

type serverReference struct {
	Version              Version
	Bindings             []StringBinding
	AuthnHint            uint32
	OXID, OID            uint64
	IPID, RemUnknownIPID [16]byte
	PublicRefs           uint32
}

// activateServer requests IOPCServer from the configured resolver. Its returned
// bindings are never dialed implicitly. The owner must release PublicRefs.
func activateServer(ctx context.Context, address string, version Version, clsid, iid [16]byte, credentials auth.Credentials) (serverReference, error) {
	if version.Major != 5 || version.Minor < 7 {
		return serverReference{}, fmt.Errorf("unsupported DCOM version %d.%d", version.Major, version.Minor)
	}
	var cid [16]byte
	if _, err := rand.Read(cid[:]); err != nil {
		return serverReference{}, err
	}
	cid[7] = cid[7]&0x0f | 0x40 // UUID v4 in NDR byte order.
	cid[8] = cid[8]&0x3f | 0x80
	stub, err := rpc.CallWithIntegrity(ctx, address, activationSyntax, [16]byte{}, 0, activationStub(Version{5, 7}, cid, clsid, iid), credentials)
	if err != nil {
		return serverReference{}, fmt.Errorf("RemoteActivation: %w", err)
	}
	return decodeActivation(stub, iid)
}

func orpcThis(v Version, cid [16]byte) []byte {
	out := make([]byte, 32)
	binary.LittleEndian.PutUint16(out, v.Major)
	binary.LittleEndian.PutUint16(out[2:], v.Minor)
	copy(out[12:], cid[:])
	return out
}

// MS-DCOM §3.1.2.5.2.3.1. This is a native RPC interface with an explicit
// ORPCTHIS parameter, so there is no object UUID in the RPC header.
func activationStub(v Version, cid, clsid, iid [16]byte) []byte {
	out := append(orpcThis(v, cid), clsid[:]...)
	for _, n := range []uint32{0, 0, 2, 0, 1, 0x20000, 1} {
		out = binary.LittleEndian.AppendUint32(out, n)
	}
	out = append(out, iid[:]...)
	out = binary.LittleEndian.AppendUint16(out, 1)
	out = append(out, 0, 0)
	out = binary.LittleEndian.AppendUint32(out, 1)
	return binary.LittleEndian.AppendUint16(out, 7) // ncacn_ip_tcp
}

func decodeActivation(b []byte, iid [16]byte) (serverReference, error) {
	bad := errors.New("invalid RemoteActivation response")
	if len(b) < 52 {
		return serverReference{}, bad
	}
	if code := binary.LittleEndian.Uint32(b[len(b)-4:]); code != 0 {
		return serverReference{}, &ActivationError{"RPC status", code}
	}
	if binary.LittleEndian.Uint32(b[4:]) != 0 {
		return serverReference{}, errors.New("unexpected RemoteActivation ORPC extensions")
	}
	out := serverReference{OXID: binary.LittleEndian.Uint64(b[8:])}
	i := 20
	if binary.LittleEndian.Uint32(b[16:]) != 0 {
		if len(b)-i < 8 {
			return serverReference{}, bad
		}
		count := binary.LittleEndian.Uint32(b[i:])
		n := int(binary.LittleEndian.Uint16(b[i+4:]))
		offset := int(binary.LittleEndian.Uint16(b[i+6:]))
		if count != uint32(n) || offset == 0 || offset >= n || len(b)-i-8 < 2*n {
			return serverReference{}, bad
		}
		var err error
		out.Bindings, err = parseStringBindings(b[i+8 : i+8+2*offset])
		if err == nil {
			_, err = parseSecurityBindings(b[i+8+2*offset : i+8+2*n])
		}
		if err != nil {
			return serverReference{}, fmt.Errorf("RemoteActivation exporter bindings: %w", err)
		}
		i = (i + 8 + 2*n + 3) &^ 3
	}
	if len(b)-i < 44 {
		return serverReference{}, bad
	}
	copy(out.RemUnknownIPID[:], b[i:i+16])
	out.AuthnHint = binary.LittleEndian.Uint32(b[i+16:])
	out.Version = Version{binary.LittleEndian.Uint16(b[i+20:]), binary.LittleEndian.Uint16(b[i+22:])}
	if code := binary.LittleEndian.Uint32(b[i+24:]); code != 0 {
		return serverReference{}, &ActivationError{"HRESULT", code}
	}
	if binary.LittleEndian.Uint32(b[i+28:]) != 1 {
		return serverReference{}, bad
	}
	i += 32
	if binary.LittleEndian.Uint32(b[i:]) == 0 {
		if len(b)-i == 16 && binary.LittleEndian.Uint32(b[i+4:]) == 1 {
			if code := binary.LittleEndian.Uint32(b[i+8:]); code != 0 {
				return serverReference{}, &ActivationError{"interface HRESULT", code}
			}
		}
		return serverReference{}, bad
	}
	if len(b)-i < 12 {
		return serverReference{}, bad
	}
	count := binary.LittleEndian.Uint32(b[i+4:])
	if count != binary.LittleEndian.Uint32(b[i+8:]) || count < 68 || count > uint32(len(b)-i-12) {
		return serverReference{}, bad
	}
	ref := b[i+12 : i+12+int(count)]
	i = (i + 12 + int(count) + 3) &^ 3
	if len(b)-i != 12 || binary.LittleEndian.Uint32(b[i:]) != 1 {
		return serverReference{}, bad
	}
	if code := binary.LittleEndian.Uint32(b[i+4:]); code != 0 {
		return serverReference{}, &ActivationError{"interface HRESULT", code}
	}
	if binary.LittleEndian.Uint32(ref) != 0x574f454d || binary.LittleEndian.Uint32(ref[4:]) != 1 ||
		[16]byte(ref[8:24]) != iid || binary.LittleEndian.Uint64(ref[32:]) != out.OXID {
		return serverReference{}, errors.New("unexpected RemoteActivation OBJREF")
	}
	n := int(binary.LittleEndian.Uint16(ref[64:]))
	off := int(binary.LittleEndian.Uint16(ref[66:]))
	if 68+2*n != len(ref) || off > n {
		return serverReference{}, errors.New("invalid RemoteActivation OBJREF bindings")
	}
	out.PublicRefs = binary.LittleEndian.Uint32(ref[28:])
	out.OID = binary.LittleEndian.Uint64(ref[40:])
	copy(out.IPID[:], ref[48:64])
	if out.IPID == [16]byte{} || out.RemUnknownIPID == [16]byte{} || len(out.Bindings) == 0 {
		return serverReference{}, bad
	}
	return out, nil
}
