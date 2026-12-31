package dcom

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/huskar-t/opcda/internal/dcom/auth"
	"github.com/huskar-t/opcda/internal/dcom/rpc"
)

const (
	ReadCache    uint32 = 1
	ReadDevice   uint32 = 2
	maxReadItems        = 64
)

var (
	itemMgtIID = [16]byte{0x54, 0x3a, 0xc1, 0x39, 0x1e, 0x01, 0xd0, 0x11, 0x96, 0x75, 0, 0x20, 0xaf, 0xd8, 0xad, 0xb3}
	syncIOIID  = [16]byte{0x52, 0x3a, 0xc1, 0x39, 0x1e, 0x01, 0xd0, 0x11, 0x96, 0x75, 0, 0x20, 0xaf, 0xd8, 0xad, 0xb3}
)

// ReadResult keeps the input order, including errors at either OPC stage.
type ReadResult struct {
	Item         string      `json:"item"`
	Value        interface{} `json:"value"`
	Quality      uint16      `json:"quality"`
	Timestamp    *time.Time  `json:"timestamp,omitempty"`
	AddHRESULT   uint32      `json:"add_hresult"`
	ReadHRESULT  uint32      `json:"read_hresult"`
	ClientHandle uint32      `json:"-"`
}

type opcCall struct {
	address     string
	root        serverReference
	credentials auth.Credentials
}

func openOPC(ctx context.Context, address string, clsid [16]byte, credentials auth.Credentials) (opcCall, error) {
	return openObject(ctx, address, clsid, opcServerIID, credentials)
}

func openObject(ctx context.Context, address string, clsid, iid [16]byte, credentials auth.Credentials) (opcCall, error) {
	resolver, err := Probe(ctx, address)
	if err != nil {
		return opcCall{}, err
	}
	ref, err := activateServer(ctx, address, resolver.Version, clsid, iid, credentials)
	if err != nil {
		return opcCall{}, err
	}
	endpoint, err := exporterAddress(address, ref.Bindings)
	if err != nil {
		return opcCall{}, err
	}
	if ref.AuthnHint > 5 {
		return opcCall{}, fmt.Errorf("object exporter requires unsupported RPC authentication level %d", ref.AuthnHint)
	}
	return opcCall{endpoint, ref, credentials}, nil
}

func (c opcCall) invoke(ctx context.Context, ipid, iid [16]byte, op uint16, params []byte, method string) ([]byte, error) {
	b, err := callObject(ctx, c.address, rpc.Syntax{UUID: iid}, c.root.Version, ipid, op, params, c.credentials)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", method, err)
	}
	if len(b) < 12 || binary.LittleEndian.Uint32(b[4:]) != 0 {
		return nil, fmt.Errorf("invalid %s ORPC response", method)
	}
	if hr := binary.LittleEndian.Uint32(b[len(b)-4:]); int32(hr) < 0 {
		return nil, &ActivationError{method + " HRESULT", hr}
	}
	return b, nil
}

// ReadItems activates a server and reads one batch from a temporary group.
// Its independently bounded cleanup runs even if the caller cancels the read.
func ReadItems(ctx context.Context, address string, clsid [16]byte, credentials auth.Credentials, source uint32, items []string) (out []ReadResult, err error) {
	if source != ReadDevice && source != ReadCache {
		return nil, errors.New("invalid OPC read source")
	}
	if err := validateItems(items); err != nil {
		return nil, err
	}
	c, err := openOPC(ctx, address, clsid, credentials)
	if err != nil {
		return nil, err
	}
	return c.readItems(ctx, source, items)
}

func validateItems(items []string) error {
	if len(items) == 0 || len(items) > maxReadItems {
		return errors.New("invalid OPC batch size")
	}
	for _, item := range items {
		if item == "" || len(item) > 256 || strings.ContainsRune(item, 0) {
			return errors.New("invalid OPC item ID")
		}
	}
	return nil
}

func (c opcCall) readItems(ctx context.Context, source uint32, items []string) (out []ReadResult, err error) {
	err = c.withItems(ctx, items, func(syncRef serverReference, added []registeredItem) error {
		out = make([]ReadResult, len(items))
		var positions []int
		var handles []uint32
		for i, item := range items {
			out[i] = ReadResult{Item: item, AddHRESULT: added[i].code}
			if int32(added[i].code) >= 0 {
				positions = append(positions, i)
				handles = append(handles, added[i].handle)
			}
		}
		if len(handles) == 0 {
			return nil
		}
		values, err := c.read(ctx, syncRef, source, handles)
		if err != nil {
			return err
		}
		for i, value := range values {
			j := positions[i]
			value.Item, value.AddHRESULT = out[j].Item, out[j].AddHRESULT
			out[j] = value
		}
		return nil
	})
	return out, err
}

func (c opcCall) read(ctx context.Context, syncRef serverReference, source uint32, handles []uint32) ([]ReadResult, error) {
	b, err := c.invoke(ctx, syncRef.IPID, syncIOIID, 3, readArgs(source, handles), "Read")
	if err != nil {
		return nil, err
	}
	return decodeRead(b, len(handles))
}

func (c opcCall) withItems(ctx context.Context, items []string, use func(serverReference, []registeredItem) error) error {
	return c.withRegisteredGroup(ctx, items, func(_ serverReference, syncRef serverReference, added []registeredItem) error {
		return use(syncRef, added)
	})
}

func (c opcCall) withRegisteredGroup(ctx context.Context, items []string, use func(serverReference, serverReference, []registeredItem) error) (err error) {
	defer func() {
		clean, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		err = errors.Join(err, c.release(clean, c.root))
	}()
	g, err := c.createGroup(ctx, groupOptions{active: true, updateRate: 100, client: 1})
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, g.close()) }()
	added, err := g.defineItems(ctx, defaultItemDefinitions(items), false, false)
	if err != nil {
		return err
	}
	return use(g.stateRef, g.syncRef, added)
}

func pad(b []byte, alignment int) []byte {
	return append(b, make([]byte, (-len(b))&(alignment-1))...)
}

func u32s(values ...uint32) []byte {
	b := make([]byte, 0, len(values)*4)
	for _, n := range values {
		b = binary.LittleEndian.AppendUint32(b, n)
	}
	return b
}

func appendString(b []byte, s string) []byte {
	u := utf16.Encode([]rune(s))
	b = pad(b, 4)
	b = append(b, u32s(uint32(len(u)+1), 0, uint32(len(u)+1))...)
	for _, v := range u {
		b = binary.LittleEndian.AppendUint16(b, v)
	}
	return append(b, 0, 0)
}

func defaultItemDefinitions(items []string) []itemDefinition {
	defs := make([]itemDefinition, len(items))
	for i, item := range items {
		defs[i] = itemDefinition{id: item, active: true, client: uint32(i + 1)}
	}
	return defs
}

func readArgs(source uint32, handles []uint32) []byte {
	b := u32s(source, uint32(len(handles)), uint32(len(handles)))
	return append(b, u32s(handles...)...)
}

func decodeObjectReference(b []byte, root serverReference, iid [16]byte) (serverReference, error) {
	if len(b) < 68 || binary.LittleEndian.Uint32(b) != 0x574f454d || binary.LittleEndian.Uint32(b[4:]) != 1 ||
		[16]byte(b[8:24]) != iid || binary.LittleEndian.Uint64(b[32:]) != root.OXID || 68+2*int(binary.LittleEndian.Uint16(b[64:])) != len(b) {
		return serverReference{}, errors.New("unexpected OPC object reference")
	}
	root.PublicRefs = binary.LittleEndian.Uint32(b[28:])
	root.OID = binary.LittleEndian.Uint64(b[40:])
	copy(root.IPID[:], b[48:64])
	if root.IPID == [16]byte{} {
		return serverReference{}, errors.New("missing OPC object IPID")
	}
	return root, nil
}

func (c opcCall) queryInterface(ctx context.Context, ref serverReference, iid [16]byte) (serverReference, error) {
	args := append([]byte(nil), ref.IPID[:]...)
	args = append(args, u32s(1, 1, 1)...)
	args = append(args, iid[:]...)
	b, err := c.invoke(ctx, ref.RemUnknownIPID, remUnknownSyntax.UUID, 3, args, "RemQueryInterface")
	if err != nil {
		return serverReference{}, err
	}
	return decodeQueryInterface(b, ref)
}

func decodeQueryInterface(b []byte, group serverReference) (serverReference, error) {
	if len(b) != 68 || binary.LittleEndian.Uint32(b[8:]) == 0 || binary.LittleEndian.Uint32(b[12:]) != 1 {
		return serverReference{}, errors.New("invalid RemQueryInterface response")
	}
	if hr := binary.LittleEndian.Uint32(b[16:]); hr != 0 {
		return serverReference{}, &ActivationError{"RemQueryInterface item HRESULT", hr}
	}
	// REMQIRESULT embeds STDOBJREF, aligned to its hyper fields.
	if binary.LittleEndian.Uint64(b[32:]) != group.OXID || binary.LittleEndian.Uint64(b[40:]) != group.OID {
		return serverReference{}, errors.New("unexpected RemQueryInterface object")
	}
	group.PublicRefs = binary.LittleEndian.Uint32(b[28:])
	copy(group.IPID[:], b[48:64])
	if group.IPID == [16]byte{} {
		return serverReference{}, errors.New("missing interface IPID")
	}
	return group, nil
}

type registeredItem struct {
	handle, code, rights uint32
	nativeType           uint16
	blob                 []byte
}

func decodeAddItems(b []byte, n int) ([]registeredItem, error) {
	bad := errors.New("invalid AddItems response")
	if n < 1 || n > maxReadItems || len(b) < 16+n*20+12+n*4 || binary.LittleEndian.Uint32(b[8:]) == 0 ||
		binary.LittleEndian.Uint32(b[12:]) != uint32(n) {
		return nil, bad
	}
	out := make([]registeredItem, n)
	i := 16 + n*20
	for j := range out {
		row := b[16+j*20:]
		out[j].handle = binary.LittleEndian.Uint32(row)
		out[j].nativeType = binary.LittleEndian.Uint16(row[4:])
		out[j].rights = binary.LittleEndian.Uint32(row[8:])
		size := binary.LittleEndian.Uint32(row[12:])
		if binary.LittleEndian.Uint32(row[16:]) == 0 {
			if size != 0 {
				return nil, bad
			}
			continue
		}
		if len(b)-i < 4 || binary.LittleEndian.Uint32(b[i:]) != size || size > uint32(len(b)-i-4) {
			return nil, bad
		}
		out[j].blob = append([]byte(nil), b[i+4:i+4+int(size)]...)
		i = (i + 4 + int(size) + 3) &^ 3
	}
	if len(b)-i != 12+n*4 || binary.LittleEndian.Uint32(b[i:]) == 0 || binary.LittleEndian.Uint32(b[i+4:]) != uint32(n) {
		return nil, bad
	}
	for j := range out {
		out[j].code = binary.LittleEndian.Uint32(b[i+8+j*4:])
	}
	return out, nil
}

func decodeRead(b []byte, n int) ([]ReadResult, error) {
	bad := errors.New("invalid Read response")
	if n < 1 || n > maxReadItems || len(b) < 16+n*20+12+n*4 ||
		binary.LittleEndian.Uint32(b[8:]) == 0 || binary.LittleEndian.Uint32(b[12:]) != uint32(n) {
		return nil, bad
	}
	tail := len(b) - (12 + n*4)
	if tail%4 != 0 || binary.LittleEndian.Uint32(b[tail:]) == 0 ||
		binary.LittleEndian.Uint32(b[tail+4:]) != uint32(n) {
		return nil, bad
	}
	out := make([]ReadResult, n)
	off := 16 + n*20
	for i := range out {
		row := b[16+20*i:]
		off = alignOffset(off, 8)
		if off > tail {
			return nil, bad
		}
		value, consumed, convertible, err := decodeVariant(b[off:tail])
		if err != nil {
			return nil, fmt.Errorf("Read item %d: %w", i, err)
		}
		off += consumed
		code := binary.LittleEndian.Uint32(b[tail+8+4*i:])
		out[i].ReadHRESULT = code
		if int32(code) < 0 {
			continue
		}
		out[i].ClientHandle = binary.LittleEndian.Uint32(row)
		out[i].Quality = binary.LittleEndian.Uint16(row[12:])
		if ft := binary.LittleEndian.Uint64(row[4:]); ft != 0 {
			ts := filetime(ft)
			out[i].Timestamp = &ts
		}
		if convertible {
			out[i].Value = value
		} else {
			out[i].ReadHRESULT = typeMismatch
		}
	}
	if alignOffset(off, 4) != tail {
		return nil, bad
	}
	return out, nil
}
