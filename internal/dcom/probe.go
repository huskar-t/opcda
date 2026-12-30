// Package dcom contains the experimental pure Go DCOM client.
package dcom

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"unicode/utf16"

	"github.com/huskar-t/opcda/internal/dcom/rpc"
)

type Version struct {
	Major uint16 `json:"major"`
	Minor uint16 `json:"minor"`
}

type StringBinding struct {
	TowerID uint16 `json:"tower_id"`
	Address string `json:"address"`
}

type SecurityBinding struct {
	AuthnSvc  uint16 `json:"authn_service"`
	Principal string `json:"principal,omitempty"`
}

type ResolverInfo struct {
	Version  Version           `json:"com_version"`
	Bindings []StringBinding   `json:"bindings"`
	Security []SecurityBinding `json:"security_bindings"`
}

type StatusError struct {
	Code uint32
}

func (e *StatusError) Error() string {
	return fmt.Sprintf("ServerAlive2 status 0x%08x", e.Code)
}

var objectExporter = rpc.Syntax{
	UUID: [16]byte{0xc4, 0xfe, 0xfc, 0x99, 0x60, 0x52, 0x1b, 0x10, 0xbb, 0xcb, 0x00, 0xaa, 0x00, 0x21, 0x34, 0x7a},
}

// Probe calls IObjectExporter::ServerAlive2 at address (host:port). It does
// not activate an object. The returned versions and bindings are unauthenticated
// diagnostics. Probe contacts only the caller's address and sends no credentials.
// Use a context deadline to bound the exchange.
func Probe(ctx context.Context, address string) (ResolverInfo, error) {
	stub, err := rpc.CallWithoutAuth(ctx, address, objectExporter, 5, nil)
	if err != nil {
		return ResolverInfo{}, fmt.Errorf("ServerAlive2: %w", err)
	}
	return decodeServerAlive2(stub)
}

// MS-DCOM §3.1.2.5.1.6. The top-level out parameters, including the referent
// of the unique DUALSTRINGARRAY pointer, precede the method status.
func decodeServerAlive2(b []byte) (ResolverInfo, error) {
	if len(b) < 16 {
		return ResolverInfo{}, errors.New("ServerAlive2 response is truncated")
	}
	info := ResolverInfo{
		Version: Version{binary.LittleEndian.Uint16(b), binary.LittleEndian.Uint16(b[2:])},
	}
	tail := 8
	present := binary.LittleEndian.Uint32(b[4:]) != 0
	var words []byte
	var security int
	if present {
		count := binary.LittleEndian.Uint32(b[8:])
		n := binary.LittleEndian.Uint16(b[12:])
		offset := binary.LittleEndian.Uint16(b[14:])
		if count != uint32(n) || offset == 0 || offset >= n {
			return ResolverInfo{}, errors.New("ServerAlive2 response has invalid DUALSTRINGARRAY counts")
		}
		end := 16 + int(n)*2
		tail = (end + 3) &^ 3
		if tail+8 != len(b) {
			return ResolverInfo{}, errors.New("ServerAlive2 response has invalid DUALSTRINGARRAY length")
		}
		words = b[16:end]
		security = int(offset) * 2
	}
	if tail+8 != len(b) {
		return ResolverInfo{}, errors.New("ServerAlive2 response has invalid length")
	}
	// pReserved is ignored per MS-DCOM. NDR padding carries no semantic value.
	if status := binary.LittleEndian.Uint32(b[tail+4:]); status != 0 {
		return ResolverInfo{}, &StatusError{Code: status}
	}
	if !present {
		return ResolverInfo{}, errors.New("successful ServerAlive2 response has null bindings")
	}
	var err error
	info.Bindings, err = parseStringBindings(words[:security])
	if err == nil {
		info.Security, err = parseSecurityBindings(words[security:])
	}
	if err != nil {
		return ResolverInfo{}, fmt.Errorf("ServerAlive2 bindings: %w", err)
	}
	return info, nil
}

func parseStringBindings(b []byte) ([]StringBinding, error) {
	out := make([]StringBinding, 0)
	for len(b) >= 2 {
		tower := binary.LittleEndian.Uint16(b)
		if tower == 0 {
			return out, checkTerminators(b)
		}
		addr, rest, err := decodeTerminatedUTF16(b[2:])
		if err != nil {
			return nil, err
		}
		out = append(out, StringBinding{TowerID: tower, Address: addr})
		b = rest
	}
	return nil, errors.New("missing string bindings terminator")
}

func parseSecurityBindings(b []byte) ([]SecurityBinding, error) {
	out := make([]SecurityBinding, 0)
	for len(b) >= 2 {
		svc := binary.LittleEndian.Uint16(b)
		if svc == 0 {
			return out, checkTerminators(b)
		}
		if len(b) < 4 {
			return nil, errors.New("truncated security binding")
		}
		// Ignore the reserved word per MS-DCOM §2.2.19.4.
		spn, rest, err := decodeTerminatedUTF16(b[4:])
		if err != nil {
			return nil, err
		}
		out = append(out, SecurityBinding{AuthnSvc: svc, Principal: spn})
		b = rest
	}
	return nil, errors.New("missing security bindings terminator")
}

func decodeTerminatedUTF16(b []byte) (string, []byte, error) {
	var units []uint16
	for i := 0; i+1 < len(b); i += 2 {
		unit := binary.LittleEndian.Uint16(b[i:])
		if unit == 0 {
			return string(utf16.Decode(units)), b[i+2:], nil
		}
		units = append(units, unit)
	}
	return "", nil, errors.New("unterminated UTF-16 binding")
}

// An empty binding can precede the array terminator. Accept additional zero
// words, but never skip over nonzero data after a terminator.
func checkTerminators(b []byte) error {
	for _, v := range b {
		if v != 0 {
			return errors.New("unexpected data after binding terminator")
		}
	}
	return nil
}
