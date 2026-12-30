package dcom

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/huskar-t/opcda/internal/dcom/auth"
	"github.com/huskar-t/opcda/internal/dcom/rpc"
)

var remUnknownSyntax = rpc.Syntax{UUID: [16]byte{0x31, 0x01, 0, 0, 0, 0, 0, 0, 0xc0, 0, 0, 0, 0, 0, 0, 0x46}}

// ServerStatus contains the decoded OPCSERVERSTATUS fields.
type ServerStatus struct {
	StartTime      time.Time `json:"-"`
	CurrentTime    time.Time `json:"-"`
	LastUpdateTime time.Time `json:"-"`
	Bandwidth      uint32    `json:"-"`
	Vendor         string    `json:"vendor"`
	State          uint32    `json:"state"`
	GroupCount     uint32    `json:"group_count"`
	Major          uint16    `json:"major"`
	Minor          uint16    `json:"minor"`
	Build          uint16    `json:"build"`
}

// CheckServer activates IOPCServer, reads its status and releases the
// activation reference. It never writes OPC data or automatically retries.
func CheckServer(ctx context.Context, address string, clsid [16]byte, credentials auth.Credentials) (status ServerStatus, err error) {
	c, err := openOPC(ctx, address, clsid, credentials)
	if err != nil {
		return ServerStatus{}, err
	}
	return c.serverStatus(ctx)
}

func (c opcCall) serverStatus(ctx context.Context) (status ServerStatus, err error) {
	defer func() { err = errors.Join(err, c.releaseReference(c.root)) }()
	return c.getStatus(ctx)
}

func (c opcCall) getStatus(ctx context.Context) (ServerStatus, error) {
	b, err := c.invoke(ctx, c.root.IPID, opcServerIID, 6, nil, "IOPCServer::GetStatus")
	if err != nil {
		return ServerStatus{}, err
	}
	return decodeServerStatus(b)
}

func exporterAddress(resolver string, bindings []StringBinding) (string, error) {
	host, _, err := net.SplitHostPort(resolver)
	if err != nil || host == "" {
		return "", errors.New("invalid resolver address")
	}
	var port int
	for _, binding := range bindings {
		if binding.TowerID != 7 {
			continue
		}
		value := binding.Address
		open := strings.LastIndexByte(value, '[')
		if open <= 0 || !strings.HasSuffix(value, "]") {
			continue
		}
		n, err := strconv.ParseUint(value[open+1:len(value)-1], 10, 16)
		if err != nil || n == 0 {
			return "", errors.New("invalid TCP object exporter port")
		}
		if port != 0 && port != int(n) {
			return "", errors.New("ambiguous TCP object exporter port")
		}
		port = int(n)
	}
	if port == 0 {
		return "", errors.New("activation returned no TCP object exporter port")
	}
	return net.JoinHostPort(host, strconv.Itoa(port)), nil
}

func callObject(ctx context.Context, endpoint string, syntax rpc.Syntax, version Version, ipid [16]byte, opnum uint16, args []byte, credentials auth.Credentials) ([]byte, error) {
	if version.Major != 5 {
		return nil, fmt.Errorf("unsupported exporter COM version %d.%d", version.Major, version.Minor)
	}
	if version.Minor > 7 {
		version.Minor = 7
	}
	var cid [16]byte
	if _, err := rand.Read(cid[:]); err != nil {
		return nil, err
	}
	cid[7] = cid[7]&0xf | 0x40
	cid[8] = cid[8]&0x3f | 0x80
	return rpc.CallWithIntegrity(ctx, endpoint, syntax, ipid, opnum, append(orpcThis(version, cid), args...), credentials)
}

func remRelease(ctx context.Context, endpoint string, ref serverReference, credentials auth.Credentials) error {
	args := []byte{1, 0, 0, 0, 1, 0, 0, 0}
	args = append(args, ref.IPID[:]...)
	args = binary.LittleEndian.AppendUint32(args, ref.PublicRefs)
	args = binary.LittleEndian.AppendUint32(args, 0)
	b, err := callObject(ctx, endpoint, remUnknownSyntax, ref.Version, ref.RemUnknownIPID, 5, args, credentials)
	if err != nil {
		return fmt.Errorf("IRemUnknown::RemRelease: %w", err)
	}
	if len(b) != 12 || binary.LittleEndian.Uint32(b[4:]) != 0 {
		return errors.New("invalid RemRelease response")
	}
	if code := binary.LittleEndian.Uint32(b[8:]); code != 0 {
		return &ActivationError{"RemRelease HRESULT", code}
	}
	return nil
}

func decodeServerStatus(b []byte) (ServerStatus, error) {
	bad := errors.New("invalid GetStatus response")
	if len(b) < 16 || binary.LittleEndian.Uint32(b[4:]) != 0 {
		return ServerStatus{}, bad
	}
	if code := binary.LittleEndian.Uint32(b[len(b)-4:]); int32(code) < 0 {
		return ServerStatus{}, &ActivationError{"GetStatus HRESULT", code}
	}
	if len(b) < 60 || binary.LittleEndian.Uint32(b[8:]) == 0 {
		return ServerStatus{}, bad
	}
	out := ServerStatus{
		StartTime:      filetime(binary.LittleEndian.Uint64(b[12:])),
		CurrentTime:    filetime(binary.LittleEndian.Uint64(b[20:])),
		LastUpdateTime: filetime(binary.LittleEndian.Uint64(b[28:])),
		Bandwidth:      binary.LittleEndian.Uint32(b[44:]),
		State:          binary.LittleEndian.Uint32(b[36:]), GroupCount: binary.LittleEndian.Uint32(b[40:]),
		Major: binary.LittleEndian.Uint16(b[48:]), Minor: binary.LittleEndian.Uint16(b[50:]), Build: binary.LittleEndian.Uint16(b[52:]),
	}
	if binary.LittleEndian.Uint32(b[56:]) == 0 {
		if len(b) != 64 {
			return ServerStatus{}, bad
		}
		return out, nil
	}
	if len(b) < 76 {
		return ServerStatus{}, bad
	}
	count := binary.LittleEndian.Uint32(b[60:])
	off := binary.LittleEndian.Uint32(b[64:])
	n := binary.LittleEndian.Uint32(b[68:])
	if n == 0 || off != 0 || n != count || n > uint32((len(b)-76)/2) {
		return ServerStatus{}, bad
	}
	end := 72 + 2*int(n)
	if (end+3)&^3 != len(b)-4 || binary.LittleEndian.Uint16(b[end-2:]) != 0 {
		return ServerStatus{}, bad
	}
	u := make([]uint16, n-1)
	for i := range u {
		u[i] = binary.LittleEndian.Uint16(b[72+2*i:])
		if u[i] == 0 {
			return ServerStatus{}, bad
		}
	}
	out.Vendor = string(utf16.Decode(u))
	return out, nil
}

func filetime(ticks uint64) time.Time {
	return time.Unix(int64(ticks/10_000_000)-11_644_473_600, int64(ticks%10_000_000)*100).UTC()
}
