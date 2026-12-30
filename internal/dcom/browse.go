package dcom

import (
	"context"
	"encoding/binary"
	"errors"
	"strings"

	"github.com/huskar-t/opcda/internal/dcom/auth"
)

var (
	browseIID     = [16]byte{0x4f, 0x3a, 0xc1, 0x39, 0x1e, 0x01, 0xd0, 0x11, 0x96, 0x75, 0x00, 0x20, 0xaf, 0xd8, 0xad, 0xb3}
	enumStringIID = [16]byte{1, 1, 0, 0, 0, 0, 0, 0, 0xc0, 0, 0, 0, 0, 0, 0, 0x46}
)

type BrowseEntry struct {
	Name   string
	ItemID string
}

const (
	BrowseBranch uint32 = 1
	BrowseLeaf   uint32 = 2
	BrowseFlat   uint32 = 3
)

func Browse(ctx context.Context, address string, clsid [16]byte, credentials auth.Credentials, path []string, kind uint32, filter string, vt uint16, rights uint32) (uint32, []BrowseEntry, error) {
	if len(path) > 32 || kind < BrowseBranch || kind > BrowseFlat || rights > 3 ||
		len(filter) > 256 || strings.ContainsRune(filter, 0) {
		return 0, nil, errors.New("invalid browse arguments")
	}
	if len(path) > 0 {
		if err := validateItems(path); err != nil {
			return 0, nil, err
		}
	}
	type result struct {
		organization uint32
		entries      []BrowseEntry
	}
	out, err := withActivation(ctx, address, clsid, credentials, func(c opcCall) (result, error) {
		organization, entries, err := c.browse(ctx, path, kind, filter, vt, rights)
		return result{organization, entries}, err
	})
	return out.organization, out.entries, err
}

type browserObject struct {
	c   opcCall
	ref serverReference
}

func (o browserObject) call(ctx context.Context, op uint16, params []byte, method string) ([]byte, error) {
	return o.c.invoke(ctx, o.ref.IPID, browseIID, op, params, method)
}

func (o browserObject) organization(ctx context.Context) (uint32, error) {
	b, err := o.call(ctx, 3, nil, "QueryOrganization")
	if err != nil {
		return 0, err
	}
	if len(b) != 16 {
		return 0, errors.New("invalid QueryOrganization response")
	}
	n := binary.LittleEndian.Uint32(b[8:])
	if n != 1 && n != 2 {
		return 0, errors.New("unknown OPC namespace organization")
	}
	return n, nil
}

func (o browserObject) move(ctx context.Context, direction uint32, name string) error {
	if strings.ContainsRune(name, 0) {
		return errors.New("invalid OPC branch name")
	}
	b, err := o.call(ctx, 4, appendString(u32s(direction), name), "ChangeBrowsePosition")
	if err == nil && len(b) != 12 {
		err = errors.New("invalid ChangeBrowsePosition response")
	}
	return err
}

func (o browserObject) itemID(ctx context.Context, name string) (string, error) {
	if strings.ContainsRune(name, 0) {
		return "", errors.New("invalid OPC browse item name")
	}
	b, err := o.call(ctx, 6, appendString(nil, name), "GetItemID")
	if err != nil {
		return "", err
	}
	if len(b) < 16 || binary.LittleEndian.Uint32(b[8:]) == 0 {
		return "", errors.New("missing GetItemID string")
	}
	id, end, err := decodeString(b[:len(b)-4], 12)
	if err != nil || end != len(b)-4 {
		return "", errors.New("invalid GetItemID string")
	}
	return id, nil
}

func (o browserObject) names(ctx context.Context, kind uint32, filter string, vt uint16, rights uint32) (out []string, err error) {
	if strings.ContainsRune(filter, 0) {
		return nil, errors.New("invalid OPC browse filter")
	}
	args := pad(appendString(u32s(kind), filter), 2)
	args = binary.LittleEndian.AppendUint16(args, vt)
	args = binary.LittleEndian.AppendUint32(pad(args, 4), rights)
	b, err := o.call(ctx, 5, args, "BrowseOPCItemIDs")
	if err != nil {
		return nil, err
	}
	if len(b) == 16 && binary.LittleEndian.Uint32(b[8:]) == 0 && binary.LittleEndian.Uint32(b[12:]) == 1 {
		return nil, nil
	}
	enum, err := decodeInterfaceResponse(b, 8, o.ref, enumStringIID)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, o.c.releaseReference(enum)) }()
	const page = 32
	for len(out) < 4096 {
		b, err := o.c.invoke(ctx, enum.IPID, enumStringIID, 3, u32s(page), "IEnumString::Next")
		if err != nil {
			return nil, err
		}
		names, err := decodeEnumStringNext(b, page)
		if err != nil {
			return nil, err
		}
		out = append(out, names...)
		if len(names) < page {
			return out, nil
		}
	}
	return nil, errors.New("OPC browse entry limit reached")
}

func (c opcCall) browse(ctx context.Context, path []string, kind uint32, filter string, vt uint16, rights uint32) (organization uint32, entries []BrowseEntry, err error) {
	err = c.withInterface(ctx, browseIID, func(ref serverReference) error {
		o := browserObject{c, ref}
		var err error
		organization, err = o.organization(ctx)
		if err != nil {
			return err
		}
		for _, part := range path {
			if err := o.move(ctx, 2, part); err != nil {
				return err
			}
		}
		names, err := o.names(ctx, kind, filter, vt, rights)
		if err != nil {
			return err
		}
		for _, name := range names {
			entry := BrowseEntry{Name: name}
			switch kind {
			case BrowseLeaf:
				entry.ItemID, err = o.itemID(ctx, name)
				if err != nil {
					return err
				}
			case BrowseFlat:
				entry.ItemID = name
			}
			entries = append(entries, entry)
		}
		return nil
	})
	return organization, entries, err
}

func decodeEnumStringNext(b []byte, requested uint32) ([]string, error) {
	bad := errors.New("invalid IEnumString::Next response")
	le := binary.LittleEndian
	if len(b) < 28 || le.Uint32(b[8:]) != requested || le.Uint32(b[12:]) != 0 {
		return nil, bad
	}
	count := le.Uint32(b[16:])
	tail := len(b) - 8
	if count > requested || count > uint32((tail-20)/4) || le.Uint32(b[tail:]) != count {
		return nil, bad
	}
	n := int(count)
	i := 20 + n*4
	names := make([]string, n)
	for j := range names {
		if le.Uint32(b[20+4*j:]) == 0 {
			return nil, bad
		}
		var err error
		names[j], i, err = decodeString(b[:tail], i)
		if err != nil {
			return nil, err
		}
	}
	if i != tail {
		return nil, bad
	}
	return names, nil
}

func decodeInterfaceResponse(b []byte, off int, parent serverReference, iid [16]byte) (serverReference, error) {
	le := binary.LittleEndian
	if len(b)-off < 16 || le.Uint32(b[off:]) == 0 {
		return serverReference{}, errors.New("missing marshaled object reference")
	}
	n := le.Uint32(b[off+4:])
	if n != le.Uint32(b[off+8:]) || n > uint32(len(b)-off-16) ||
		alignOffset(off+12+int(n), 4) != len(b)-4 {
		return serverReference{}, errors.New("invalid marshaled object reference length")
	}
	return decodeObjectReference(b[off+12:off+12+int(n)], parent, iid)
}
