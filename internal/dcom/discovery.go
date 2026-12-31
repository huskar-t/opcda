package dcom

import (
	"context"
	"encoding/binary"
	"errors"
	"time"

	"github.com/huskar-t/opcda/internal/dcom/auth"
)

var (
	opcEnumCLSID = [16]byte{0x51, 0x6d, 0x48, 0x13, 0x21, 0x48, 0xd2, 0x11, 0xa4, 0x94, 0x3c, 0xb3, 6, 0xc1, 0, 0}
	serverListV1 = [16]byte{0x50, 0x6d, 0x48, 0x13, 0x21, 0x48, 0xd2, 0x11, 0xa4, 0x94, 0x3c, 0xb3, 6, 0xc1, 0, 0}
	serverListV2 = [16]byte{0x6c, 0xb5, 0xd0, 0x9d, 0x9e, 0xad, 0xee, 0x43, 0x83, 5, 0x48, 0x7f, 0x31, 0x88, 0xbf, 0x7a}
	enumGUIDV1   = [16]byte{0, 0xe0, 2, 0, 0, 0, 0, 0, 0xc0, 0, 0, 0, 0, 0, 0, 0x46}
	enumGUIDV2   = [16]byte{0xc8, 0x82, 0xc3, 0x55, 0xc7, 0x21, 0x88, 0x4e, 0x96, 0xc1, 0xbe, 0xcf, 0xb1, 0xe3, 0xf4, 0x83}
	da10Category = [16]byte{0x30, 0xf4, 0xd5, 0x63, 0xe4, 0xcf, 0xd1, 0x11, 0xb2, 0xc8, 0, 0x60, 8, 0x3b, 0xa1, 0xfb}
	da20Category = [16]byte{0x32, 0xf4, 0xd5, 0x63, 0xe4, 0xcf, 0xd1, 0x11, 0xb2, 0xc8, 0, 0x60, 8, 0x3b, 0xa1, 0xfb}
)

type ServerInfo struct {
	CLSID              [16]byte
	ProgID             string
	Description        string
	VersionIndependent string
}

type discoveryVersion struct {
	list, enumerator, category [16]byte
	detailCount                int
}

func discoveryFor(version int) (discoveryVersion, error) {
	switch version {
	case 1:
		return discoveryVersion{serverListV1, enumGUIDV1, da10Category, 2}, nil
	case 2:
		return discoveryVersion{serverListV2, enumGUIDV2, da20Category, 3}, nil
	default:
		return discoveryVersion{}, errors.New("invalid OPCEnum version")
	}
}

func ListServers(ctx context.Context, address string, credentials auth.Credentials, version int) ([]ServerInfo, error) {
	v, err := discoveryFor(version)
	if err != nil {
		return nil, err
	}
	c, err := openObject(ctx, address, opcEnumCLSID, v.list, credentials)
	if err != nil {
		return nil, err
	}
	return c.listServers(ctx, v)
}

func (c opcCall) listServers(ctx context.Context, v discoveryVersion) (out []ServerInfo, err error) {
	var enum serverReference
	defer func() {
		clean, cancel := context.WithTimeout(context.Background(), 6*time.Second)
		defer cancel()
		for _, ref := range []serverReference{enum, c.root} {
			if ref.PublicRefs != 0 {
				err = errors.Join(err, remRelease(clean, c.address, ref, c.credentials))
			}
		}
	}()
	args := append(u32s(1, 1), v.category[:]...)
	args = append(args, u32s(0, 0)...)
	b, err := c.invoke(ctx, c.root.IPID, v.list, 3, args, "EnumClassesOfCategories")
	if err != nil {
		return nil, err
	}
	enum, err = decodeInterfaceResponse(b, 8, c.root, v.enumerator)
	if err != nil {
		return nil, err
	}
	const page = 16
	for len(out) < 1024 {
		b, err := c.invoke(ctx, enum.IPID, v.enumerator, 3, u32s(page), "IEnumGUID::Next")
		if err != nil {
			return out, err
		}
		ids, err := decodeGUIDPage(b, page)
		if err != nil {
			return out, err
		}
		for _, id := range ids {
			b, err := c.invoke(ctx, c.root.IPID, v.list, 4, id[:], "GetClassDetails")
			if err != nil {
				return out, err
			}
			info, err := decodeClassDetails(b, id, v.detailCount)
			if err != nil {
				return out, err
			}
			out = append(out, info)
		}
		if len(ids) < page {
			return out, nil
		}
	}
	return out, errors.New("OPCEnum class limit reached")
}

func ResolveProgID(ctx context.Context, address string, credentials auth.Credentials, version int, progID string) ([16]byte, error) {
	if err := validateItems([]string{progID}); err != nil {
		return [16]byte{}, err
	}
	v, err := discoveryFor(version)
	if err != nil {
		return [16]byte{}, err
	}
	c, err := openObject(ctx, address, opcEnumCLSID, v.list, credentials)
	if err != nil {
		return [16]byte{}, err
	}
	return c.resolveProgID(ctx, v, progID)
}

func (c opcCall) resolveProgID(ctx context.Context, v discoveryVersion, progID string) (id [16]byte, err error) {
	if c.root.PublicRefs != 0 {
		defer func() {
			clean, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			err = errors.Join(err, remRelease(clean, c.address, c.root, c.credentials))
		}()
	}
	b, err := c.invoke(ctx, c.root.IPID, v.list, 5, appendString(nil, progID), "CLSIDFromProgID")
	if err != nil {
		return id, err
	}
	if len(b) != 28 {
		return id, errors.New("invalid CLSIDFromProgID response")
	}
	copy(id[:], b[8:24])
	if id == [16]byte{} {
		return id, errors.New("OPCEnum returned an empty CLSID")
	}
	return id, nil
}

func decodeGUIDPage(b []byte, requested uint32) ([][16]byte, error) {
	le := binary.LittleEndian
	bad := errors.New("invalid IEnumGUID::Next response")
	if len(b) < 28 || le.Uint32(b[8:]) != requested || le.Uint32(b[12:]) != 0 {
		return nil, bad
	}
	n := le.Uint32(b[16:])
	if n > requested || n > uint32((len(b)-28)/16) || int(n)*16+28 != len(b) || le.Uint32(b[len(b)-8:]) != n {
		return nil, bad
	}
	out := make([][16]byte, n)
	for i := range out {
		copy(out[i][:], b[20+16*i:])
	}
	return out, nil
}

func decodeClassDetails(b []byte, id [16]byte, n int) (ServerInfo, error) {
	info := ServerInfo{CLSID: id}
	text := []*string{&info.ProgID, &info.Description, &info.VersionIndependent}
	i := 8
	for _, item := range text[:n] {
		if len(b)-i < 8 {
			return ServerInfo{}, errors.New("invalid GetClassDetails response")
		}
		present := binary.LittleEndian.Uint32(b[i:]) != 0
		i += 4
		if present {
			var err error
			*item, i, err = decodeString(b[:len(b)-4], i)
			if err != nil {
				return ServerInfo{}, err
			}
		}
	}
	if i != len(b)-4 || info.ProgID == "" {
		return ServerInfo{}, errors.New("invalid GetClassDetails strings")
	}
	return info, nil
}
