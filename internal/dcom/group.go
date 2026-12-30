package dcom

import (
	"context"
	"encoding/binary"
	"errors"
	"math"
	"strings"
	"time"
)

var groupStateIID = [16]byte{0x50, 0x3a, 0xc1, 0x39, 0x1e, 0x01, 0xd0, 0x11, 0x96, 0x75, 0, 0x20, 0xaf, 0xd8, 0xad, 0xb3}

type groupOptions struct {
	name                       string
	active                     bool
	updateRate, client, locale uint32
	bias                       *int32
	deadband                   *float32
}

type groupState struct {
	name                               string
	active                             bool
	updateRate, locale, client, handle uint32
	bias                               int32
	deadband                           float32
}

// remoteGroup owns the group and the references acquired to use it. The caller
// closes it once after completing its operations and subscriptions.
type remoteGroup struct {
	c                           opcCall
	handle, revisedRate         uint32
	refs                        []serverReference
	stateRef, itemsRef, syncRef serverReference
}

func (c opcCall) createGroup(ctx context.Context, options groupOptions) (group *remoteGroup, err error) {
	if len(options.name) > 512 || strings.ContainsRune(options.name, 0) {
		return nil, errors.New("invalid OPC group name")
	}
	b, err := c.invoke(ctx, c.root.IPID, opcServerIID, 3, groupArgs(options, groupStateIID), "AddGroup")
	if err != nil {
		return nil, err
	}
	if len(b) < 24 {
		return nil, errors.New("truncated AddGroup response")
	}
	le := binary.LittleEndian
	g := &remoteGroup{c: c, handle: le.Uint32(b[8:]), revisedRate: le.Uint32(b[12:])}
	defer func() {
		if err != nil {
			err = errors.Join(err, g.close())
		}
	}()
	g.stateRef, err = decodeInterfaceResponse(b, 16, c.root, groupStateIID)
	if err != nil {
		return nil, err
	}
	g.refs = append(g.refs, g.stateRef)
	for _, target := range []struct {
		iid [16]byte
		ref *serverReference
	}{{itemMgtIID, &g.itemsRef}, {syncIOIID, &g.syncRef}} {
		*target.ref, err = c.queryInterface(ctx, g.stateRef, target.iid)
		if err != nil {
			return nil, err
		}
		g.refs = append(g.refs, *target.ref)
	}
	return g, nil
}

func (g *remoteGroup) close() error {
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	return errors.Join(g.remove(ctx), g.releaseInterfaces())
}

func (g *remoteGroup) remove(ctx context.Context) error {
	b, err := g.c.invoke(ctx, g.c.root.IPID, opcServerIID, 7, u32s(g.handle, 1), "RemoveGroup")
	if err == nil && len(b) != 12 {
		err = errors.New("invalid RemoveGroup response")
	}
	return err
}

func (g *remoteGroup) releaseInterfaces() (err error) {
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	for i := len(g.refs) - 1; i >= 0; i-- {
		err = errors.Join(err, g.c.release(ctx, g.refs[i]))
	}
	return err
}

func (c opcCall) release(ctx context.Context, ref serverReference) error {
	if ref.PublicRefs == 0 {
		return nil
	}
	return remRelease(ctx, c.address, ref, c.credentials)
}

func (c opcCall) releaseReference(ref serverReference) error {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	return c.release(ctx, ref)
}

func groupArgs(o groupOptions, iid [16]byte) []byte {
	b := pad(appendString(nil, o.name), 4)
	b = append(b, u32s(boolDWORD(o.active), o.updateRate, o.client)...)
	var bias, deadband *uint32
	if o.bias != nil {
		v := uint32(*o.bias)
		bias = &v
	}
	if o.deadband != nil {
		v := math.Float32bits(*o.deadband)
		deadband = &v
	}
	b = appendUniqueDWORD(b, bias)
	b = appendUniqueDWORD(b, deadband)
	b = binary.LittleEndian.AppendUint32(b, o.locale)
	return append(b, iid[:]...)
}

func boolDWORD(b bool) uint32 {
	if b {
		return 1
	}
	return 0
}

func appendUniqueDWORD(b []byte, p *uint32) []byte {
	if p == nil {
		return binary.LittleEndian.AppendUint32(b, 0)
	}
	return append(b, u32s(0x20000, *p)...)
}

func (g *remoteGroup) state(ctx context.Context) (groupState, error) {
	var s groupState
	b, err := g.c.invoke(ctx, g.stateRef.IPID, groupStateIID, 3, nil, "GetGroupState")
	if err != nil {
		return s, err
	}
	le := binary.LittleEndian
	if len(b) < 28 || le.Uint32(b[16:]) == 0 {
		return s, errors.New("invalid GetGroupState response")
	}
	name, end, err := decodeString(b, 20)
	if err != nil || len(b)-end != 24 {
		return s, errors.New("invalid GetGroupState response")
	}
	s.name, s.updateRate, s.active = name, le.Uint32(b[8:]), le.Uint32(b[12:]) != 0
	s.bias = int32(le.Uint32(b[end:]))
	s.deadband = math.Float32frombits(le.Uint32(b[end+4:]))
	s.locale, s.client, s.handle = le.Uint32(b[end+8:]), le.Uint32(b[end+12:]), le.Uint32(b[end+16:])
	return s, nil
}

// editState uses the SetState argument order. A nil field leaves the server's
// current value unchanged.
func (g *remoteGroup) editState(ctx context.Context, rate, active, bias, deadband, locale, client *uint32) (uint32, error) {
	var args []byte
	for _, field := range []*uint32{rate, active, bias, deadband, locale, client} {
		args = appendUniqueDWORD(args, field)
	}
	b, err := g.c.invoke(ctx, g.stateRef.IPID, groupStateIID, 4, args, "SetGroupState")
	if err != nil {
		return 0, err
	}
	if len(b) != 16 {
		return 0, errors.New("invalid SetGroupState response")
	}
	return binary.LittleEndian.Uint32(b[8:]), nil
}

func (g *remoteGroup) rename(ctx context.Context, name string) error {
	if len(name) > 512 || strings.ContainsRune(name, 0) {
		return errors.New("invalid OPC group name")
	}
	b, err := g.c.invoke(ctx, g.stateRef.IPID, groupStateIID, 5, pad(appendString(nil, name), 4), "SetGroupName")
	if err == nil && len(b) != 12 {
		err = errors.New("invalid SetGroupName response")
	}
	return err
}

type itemDefinition struct {
	id, path      string
	active        bool
	client        uint32
	requestedType uint16
}

func itemDefinitionArgs(defs []itemDefinition) []byte {
	b := u32s(uint32(len(defs)), uint32(len(defs)))
	for i, d := range defs {
		p := uint32(0x20000 + i*8)
		b = append(b, u32s(p, p+4, boolDWORD(d.active), d.client, 0, 0, uint32(d.requestedType))...)
	}
	for _, d := range defs {
		b = appendString(b, d.path)
		b = appendString(b, d.id)
	}
	return b
}

func (g *remoteGroup) defineItems(ctx context.Context, defs []itemDefinition, validateOnly, updateBlob bool) ([]registeredItem, error) {
	items := make([]string, len(defs))
	for i, d := range defs {
		if len(d.path) > 512 || strings.ContainsRune(d.path, 0) {
			return nil, errors.New("invalid OPC access path")
		}
		items[i] = d.id
	}
	if err := validateItems(items); err != nil {
		return nil, err
	}
	args := itemDefinitionArgs(defs)
	var op uint16 = 3
	method := "AddItems"
	if validateOnly {
		op, method = 4, "ValidateItems"
		args = binary.LittleEndian.AppendUint32(pad(args, 4), boolDWORD(updateBlob))
	}
	b, err := g.c.invoke(ctx, g.itemsRef.IPID, itemMgtIID, op, args, method)
	if err != nil {
		return nil, err
	}
	return decodeAddItems(b, len(defs))
}

func (g *remoteGroup) changeItems(ctx context.Context, op uint16, method string, handles []uint32, extra []byte) ([]uint32, error) {
	if len(handles) == 0 || len(handles) > maxReadItems {
		return nil, errors.New("invalid OPC item batch size")
	}
	n := uint32(len(handles))
	args := append(u32s(n, n), u32s(handles...)...)
	b, err := g.c.invoke(ctx, g.itemsRef.IPID, itemMgtIID, op, append(args, extra...), method)
	if err != nil {
		return nil, err
	}
	return decodeItemErrors(b, len(handles))
}

func (g *remoteGroup) removeItems(ctx context.Context, handles []uint32) ([]uint32, error) {
	return g.changeItems(ctx, 5, "RemoveItems", handles, nil)
}

func (g *remoteGroup) setActive(ctx context.Context, handles []uint32, active bool) ([]uint32, error) {
	return g.changeItems(ctx, 6, "SetActiveState", handles, u32s(boolDWORD(active)))
}

func (g *remoteGroup) setClientHandles(ctx context.Context, handles, clients []uint32) ([]uint32, error) {
	if len(handles) != len(clients) {
		return nil, errors.New("client handle count does not match item count")
	}
	return g.changeItems(ctx, 7, "SetClientHandles", handles, append(u32s(uint32(len(clients))), u32s(clients...)...))
}

func (g *remoteGroup) setDataTypes(ctx context.Context, handles []uint32, types []uint16) ([]uint32, error) {
	if len(handles) != len(types) {
		return nil, errors.New("data type count does not match item count")
	}
	extra := u32s(uint32(len(types)))
	for _, vt := range types {
		extra = binary.LittleEndian.AppendUint16(extra, vt)
	}
	return g.changeItems(ctx, 8, "SetDatatypes", handles, extra)
}
