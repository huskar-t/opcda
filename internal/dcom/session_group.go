package dcom

import (
	"context"
	"errors"
	"math"
	"sync"
)

type GroupOptions struct {
	Name         string
	Active       bool
	UpdateRate   uint32
	ClientHandle uint32
	Locale       uint32
	TimeBias     *int32
	Deadband     *float32
}

type GroupState struct {
	Name         string
	Active       bool
	UpdateRate   uint32
	ClientHandle uint32
	ServerHandle uint32
	Locale       uint32
	TimeBias     int32
	Deadband     float32
}

type ItemDefinition struct {
	ID            string
	AccessPath    string
	Active        bool
	ClientHandle  uint32
	RequestedType uint16
}

type ItemResult struct {
	ServerHandle  uint32
	HRESULT       uint32
	AccessRights  uint32
	CanonicalType uint16
	Blob          []byte
}

// Group owns the references returned by AddGroup and RemQueryInterface.
type Group struct {
	mu      sync.RWMutex
	session *Session
	remote  *remoteGroup
	async   asyncGroup
	removed bool
}

func (s *Session) AddGroup(ctx context.Context, o GroupOptions) (*Group, uint32, uint32, error) {
	type added struct {
		group        *Group
		handle, rate uint32
	}
	out, err := useSession(s, func() (added, error) {
		g, err := s.c.createGroup(ctx, groupOptions{
			name: o.Name, active: o.Active, updateRate: o.UpdateRate,
			client: o.ClientHandle, locale: o.Locale, bias: o.TimeBias, deadband: o.Deadband,
		})
		if err != nil {
			return added{}, err
		}
		ref, err := s.c.queryInterface(ctx, g.stateRef, asyncIOIID)
		if err != nil {
			return added{}, errors.Join(err, g.close())
		}
		g.refs = append(g.refs, ref)
		return added{&Group{session: s, remote: g, async: asyncGroup{s.c, ref}}, g.handle, g.revisedRate}, nil
	})
	return out.group, out.handle, out.rate, err
}

func useGroup[T any](g *Group, use func(*remoteGroup) (T, error)) (T, error) {
	g.mu.RLock()
	defer g.mu.RUnlock()
	if g.remote == nil || g.removed {
		var zero T
		return zero, errors.New("OPC group is closed")
	}
	return useSession(g.session, func() (T, error) { return use(g.remote) })
}

// Remove leaves the group usable if the server rejects RemoveGroup.
func (g *Group) Remove(ctx context.Context) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.removed {
		return nil
	}
	if g.remote == nil {
		return errors.New("OPC group is closed")
	}
	_, err := useSession(g.session, func() (struct{}, error) {
		return struct{}{}, g.remote.remove(ctx)
	})
	if err == nil {
		g.removed = true
	}
	return err
}

func (g *Group) Close() error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.remote == nil {
		return nil
	}
	r := g.remote
	g.remote = nil
	g.async = asyncGroup{}
	_, err := useSession(g.session, func() (struct{}, error) {
		if !g.removed {
			return struct{}{}, r.close()
		}
		return struct{}{}, r.releaseInterfaces()
	})
	return err
}

func (g *Group) State(ctx context.Context) (GroupState, error) {
	return useGroup(g, func(r *remoteGroup) (GroupState, error) {
		s, err := r.state(ctx)
		return GroupState{s.name, s.active, s.updateRate, s.client, s.handle, s.locale, s.bias, s.deadband}, err
	})
}

func (g *Group) SetState(ctx context.Context, rate *uint32, active, bias *int32, deadband *float32, locale, client *uint32) (uint32, error) {
	var a, b, d *uint32
	if active != nil {
		v := boolDWORD(*active != 0)
		a = &v
	}
	if bias != nil {
		v := uint32(*bias)
		b = &v
	}
	if deadband != nil {
		v := math.Float32bits(*deadband)
		d = &v
	}
	return useGroup(g, func(r *remoteGroup) (uint32, error) {
		return r.editState(ctx, rate, a, b, d, locale, client)
	})
}

func (g *Group) SetName(ctx context.Context, name string) error {
	_, err := useGroup(g, func(r *remoteGroup) (struct{}, error) { return struct{}{}, r.rename(ctx, name) })
	return err
}

func (g *Group) DefineItems(ctx context.Context, defs []ItemDefinition, validate, updateBlob bool) ([]ItemResult, error) {
	return useGroup(g, func(r *remoteGroup) ([]ItemResult, error) {
		in := make([]itemDefinition, len(defs))
		for i, d := range defs {
			in[i] = itemDefinition{d.ID, d.AccessPath, d.Active, d.ClientHandle, d.RequestedType}
		}
		items, err := r.defineItems(ctx, in, validate, updateBlob)
		if err != nil {
			return nil, err
		}
		out := make([]ItemResult, len(items))
		for i, item := range items {
			out[i] = ItemResult{item.handle, item.code, item.rights, item.nativeType, item.blob}
		}
		return out, nil
	})
}

func (g *Group) RemoveItems(ctx context.Context, handles []uint32) ([]uint32, error) {
	return useGroup(g, func(r *remoteGroup) ([]uint32, error) { return r.removeItems(ctx, handles) })
}

func (g *Group) SetActive(ctx context.Context, handles []uint32, active bool) ([]uint32, error) {
	return useGroup(g, func(r *remoteGroup) ([]uint32, error) { return r.setActive(ctx, handles, active) })
}

func (g *Group) SetClientHandles(ctx context.Context, handles, clients []uint32) ([]uint32, error) {
	return useGroup(g, func(r *remoteGroup) ([]uint32, error) { return r.setClientHandles(ctx, handles, clients) })
}

func (g *Group) SetDataTypes(ctx context.Context, handles []uint32, types []uint16) ([]uint32, error) {
	return useGroup(g, func(r *remoteGroup) ([]uint32, error) { return r.setDataTypes(ctx, handles, types) })
}

func (g *Group) Read(ctx context.Context, source uint32, handles []uint32) ([]ReadResult, error) {
	return useGroup(g, func(r *remoteGroup) ([]ReadResult, error) {
		if len(handles) == 0 || len(handles) > maxReadItems {
			return nil, errors.New("invalid OPC read batch size")
		}
		return r.c.read(ctx, r.syncRef, source, handles)
	})
}

func (g *Group) Write(ctx context.Context, handles []uint32, values []interface{}) ([]uint32, error) {
	return useGroup(g, func(r *remoteGroup) ([]uint32, error) {
		if len(handles) == 0 || len(handles) > maxReadItems || len(handles) != len(values) {
			return nil, errors.New("invalid OPC write batch size")
		}
		encoded, err := encodeWriteValues(values)
		if err != nil {
			return nil, err
		}
		b, err := r.c.invoke(ctx, r.syncRef.IPID, syncIOIID, 4, writeArgs(handles, encoded), "Write")
		if err != nil {
			return nil, err
		}
		return decodeItemErrors(b, len(handles))
	})
}

type asyncResult struct {
	id    uint32
	codes []uint32
}

func (g *Group) AsyncRead(ctx context.Context, transaction uint32, handles []uint32) (uint32, []uint32, error) {
	out, err := useGroup(g, func(*remoteGroup) (asyncResult, error) {
		id, codes, err := g.async.read(ctx, transaction, handles)
		return asyncResult{id, codes}, err
	})
	return out.id, out.codes, err
}

func (g *Group) AsyncWrite(ctx context.Context, transaction uint32, handles []uint32, values []interface{}) (uint32, []uint32, error) {
	out, err := useGroup(g, func(*remoteGroup) (asyncResult, error) {
		id, codes, err := g.async.write(ctx, transaction, handles, values)
		return asyncResult{id, codes}, err
	})
	return out.id, out.codes, err
}

func (g *Group) AsyncRefresh(ctx context.Context, transaction, source uint32) (uint32, error) {
	return useGroup(g, func(*remoteGroup) (uint32, error) { return g.async.refresh(ctx, transaction, source) })
}

func (g *Group) AsyncCancel(ctx context.Context, id uint32) error {
	_, err := useGroup(g, func(*remoteGroup) (struct{}, error) { return struct{}{}, g.async.cancel(ctx, id) })
	return err
}
