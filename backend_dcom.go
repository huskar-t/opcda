package opcda

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"syscall"
	"time"

	"github.com/huskar-t/opcda/com"
	"github.com/huskar-t/opcda/internal/dcom"
	"github.com/huskar-t/opcda/internal/dcom/auth"
	"golang.org/x/sys/windows"
)

type pureBackend struct {
	node, address string
	credentials   auth.Credentials
	callbacks     *dcom.CallbackHost
}

func pureCallContext() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), 15*time.Second)
}

func (b *pureBackend) checkNode(node string) error {
	if node != b.node {
		return fmt.Errorf("pure Go backend configured for %q, got %q", b.node, node)
	}
	return nil
}

func (b *pureBackend) connect(progID, node string) (*OPCServer, error) {
	if err := b.checkNode(node); err != nil {
		return nil, err
	}
	ctx, cancel := pureCallContext()
	defer cancel()
	var id [16]byte
	if guid, err := windows.GUIDFromString(progID); err == nil {
		binary.LittleEndian.PutUint32(id[:], guid.Data1)
		binary.LittleEndian.PutUint16(id[4:], guid.Data2)
		binary.LittleEndian.PutUint16(id[6:], guid.Data3)
		copy(id[8:], guid.Data4[:])
	} else {
		var v2Err error
		id, v2Err = dcom.ResolveProgID(ctx, b.address, b.credentials, 2, progID)
		if v2Err != nil {
			var v1Err error
			id, v1Err = dcom.ResolveProgID(ctx, b.address, b.credentials, 1, progID)
			if v1Err != nil {
				return nil, errors.Join(pureError(v2Err), pureError(v1Err))
			}
		}
	}
	session, err := dcom.OpenSession(ctx, b.address, id, b.credentials)
	if err != nil {
		return nil, pureError(err)
	}
	s := &OPCServer{Name: progID, Node: node, pure: session, iCommon: pureCommon{session}, iItemProperty: pureProperties{session}, callbacks: b.callbacks}
	s.groups = NewOPCGroups(s)
	return s, nil
}

func wireGUID(id [16]byte) windows.GUID {
	return windows.GUID{Data1: binary.LittleEndian.Uint32(id[:]), Data2: binary.LittleEndian.Uint16(id[4:]), Data3: binary.LittleEndian.Uint16(id[6:]), Data4: [8]byte(id[8:])}
}

func (b *pureBackend) resolve(progID, node string, version int) (*[16]byte, error) {
	if err := b.checkNode(node); err != nil {
		return nil, err
	}
	ctx, cancel := pureCallContext()
	defer cancel()
	id, err := dcom.ResolveProgID(ctx, b.address, b.credentials, version, progID)
	return &id, pureError(err)
}

func (b *pureBackend) discover(node string, version int) ([]*ServerInfo, error) {
	if err := b.checkNode(node); err != nil {
		return nil, err
	}
	ctx, cancel := pureCallContext()
	defer cancel()
	found, err := dcom.ListServers(ctx, b.address, b.credentials, version)
	if err != nil {
		return nil, pureError(err)
	}
	out := make([]*ServerInfo, len(found))
	for i, info := range found {
		id := wireGUID(info.CLSID)
		out[i] = &ServerInfo{ProgID: info.ProgID, ClsStr: id.String(), VerIndProgID: info.VersionIndependent, ClsID: &id}
	}
	return out, nil
}

type pureHRESULT struct {
	error
	code uint32
}

func (e pureHRESULT) Unwrap() []error { return []error{e.error, syscall.Errno(e.code)} }

func pureError(err error) error {
	var code *dcom.ActivationError
	if errors.As(err, &code) {
		return pureHRESULT{err, code.Code}
	}
	return err
}

func (s *OPCServer) status() (*com.ServerStatus, error) {
	if s.pure == nil {
		return s.iServer.GetStatus()
	}
	ctx, cancel := pureCallContext()
	defer cancel()
	st, err := s.pure.Status(ctx)
	if err != nil {
		return nil, pureError(err)
	}
	return &com.ServerStatus{StartTime: st.StartTime, CurrentTime: st.CurrentTime, LastUpdateTime: st.LastUpdateTime,
		ServerState: com.OPCServerState(st.State), GroupCount: st.GroupCount, BandWidth: st.Bandwidth,
		MajorVersion: st.Major, MinorVersion: st.Minor, BuildNumber: st.Build, VendorInfo: st.Vendor}, nil
}

type pureCommon struct{ s *dcom.Session }

func (c pureCommon) GetLocaleID() (uint32, error) {
	ctx, cancel := pureCallContext()
	defer cancel()
	n, err := c.s.Locale(ctx)
	return n, pureError(err)
}
func (c pureCommon) SetLocaleID(n uint32) error {
	ctx, cancel := pureCallContext()
	defer cancel()
	return pureError(c.s.SetLocale(ctx, n))
}
func (c pureCommon) QueryAvailableLocaleIDs() ([]uint32, error) {
	ctx, cancel := pureCallContext()
	defer cancel()
	v, err := c.s.Locales(ctx)
	return v, pureError(err)
}
func (c pureCommon) GetErrorString(n uint32) (string, error) {
	ctx, cancel := pureCallContext()
	defer cancel()
	v, err := c.s.ErrorString(ctx, n)
	return v, pureError(err)
}
func (c pureCommon) SetClientName(name string) error {
	ctx, cancel := pureCallContext()
	defer cancel()
	return pureError(c.s.SetClientName(ctx, name))
}

type pureProperties struct{ s *dcom.Session }

func (p pureProperties) QueryAvailableProperties(item string) ([]uint32, []string, []uint16, error) {
	ctx, cancel := pureCallContext()
	defer cancel()
	values, err := p.s.QueryAvailableProperties(ctx, item)
	if err != nil {
		return nil, nil, nil, pureError(err)
	}
	ids, names, types := make([]uint32, len(values)), make([]string, len(values)), make([]uint16, len(values))
	for i, v := range values {
		ids[i], names[i], types[i] = v.ID, v.Description, v.Type
	}
	return ids, names, types, nil
}
func (p pureProperties) GetItemProperties(item string, ids []uint32) ([]interface{}, []int32, error) {
	ctx, cancel := pureCallContext()
	defer cancel()
	in, err := p.s.GetItemProperties(ctx, item, ids)
	if err != nil {
		return nil, nil, pureError(err)
	}
	values, codes := make([]interface{}, len(in)), make([]int32, len(in))
	for i, v := range in {
		values[i], codes[i] = v.Value, int32(v.HRESULT)
	}
	return values, codes, nil
}
func (p pureProperties) LookupItemIDs(item string, ids []uint32) ([]string, []int32, error) {
	ctx, cancel := pureCallContext()
	defer cancel()
	in, err := p.s.LookupItemIDs(ctx, item, ids)
	if err != nil {
		return nil, nil, pureError(err)
	}
	values, codes := make([]string, len(in)), make([]int32, len(in))
	for i, v := range in {
		values[i], codes[i] = v.ItemID, int32(v.HRESULT)
	}
	return values, codes, nil
}

type pureBrowser struct{ b *dcom.Browser }

func (b pureBrowser) QueryOrganization() (com.OPCNAMESPACETYPE, error) {
	ctx, cancel := pureCallContext()
	defer cancel()
	n, err := b.b.Organization(ctx)
	return com.OPCNAMESPACETYPE(n), pureError(err)
}
func (b pureBrowser) ChangeBrowsePosition(direction com.OPCBROWSEDIRECTION, name string) error {
	ctx, cancel := pureCallContext()
	defer cancel()
	return pureError(b.b.Move(ctx, uint32(direction), name))
}
func (b pureBrowser) BrowseOPCItemIDs(kind com.OPCBROWSETYPE, filter string, vt uint16, rights uint32) ([]string, error) {
	ctx, cancel := pureCallContext()
	defer cancel()
	v, err := b.b.Names(ctx, uint32(kind), filter, vt, rights)
	return v, pureError(err)
}
func (b pureBrowser) GetItemID(name string) (string, error) {
	ctx, cancel := pureCallContext()
	defer cancel()
	v, err := b.b.ItemID(ctx, name)
	return v, pureError(err)
}
func (b pureBrowser) Release() uint32 { _ = b.b.Close(); return 0 }

type pureGroupState struct{ g *dcom.Group }

func (gs *OPCGroups) addPure(name string, client uint32) (*OPCGroup, error) {
	ctx, cancel := pureCallContext()
	defer cancel()
	g, handle, rate, err := gs.parent.pure.AddGroup(ctx, dcom.GroupOptions{
		Name: name, ClientHandle: client, Active: gs.defaultActive, UpdateRate: gs.defaultGroupUpdateRate,
		TimeBias: &gs.defaultGroupTimeBias, Deadband: &gs.defaultDeadband, Locale: gs.defaultLocaleID,
	})
	if err != nil {
		return nil, pureError(err)
	}
	group := &OPCGroup{pure: g, parent: gs, groupStateMgt: pureGroupState{g}, iCommon: gs.iCommon,
		clientGroupHandle: client, serverGroupHandle: handle, groupName: name, revisedUpdateRate: rate}
	group.items = newOPCItems(group, pureItems{g}, gs.iCommon)
	return group, nil
}

func (g pureGroupState) GetState() (uint32, bool, string, int32, float32, uint32, uint32, uint32, error) {
	ctx, cancel := pureCallContext()
	defer cancel()
	s, err := g.g.State(ctx)
	return s.UpdateRate, s.Active, s.Name, s.TimeBias, s.Deadband, s.Locale, s.ClientHandle, s.ServerHandle, pureError(err)
}
func (g pureGroupState) SetState(rate *uint32, active, bias *int32, deadband *float32, locale, client *uint32) (uint32, error) {
	ctx, cancel := pureCallContext()
	defer cancel()
	n, err := g.g.SetState(ctx, rate, active, bias, deadband, locale, client)
	return n, pureError(err)
}
func (g pureGroupState) SetName(name string) error {
	ctx, cancel := pureCallContext()
	defer cancel()
	return pureError(g.g.SetName(ctx, name))
}

type pureItems struct{ g *dcom.Group }

func (p pureItems) define(items []com.TagOPCITEMDEF, validate, blob bool) ([]com.TagOPCITEMRESULTStruct, []int32, error) {
	ctx, cancel := pureCallContext()
	defer cancel()
	in := make([]dcom.ItemDefinition, len(items))
	for i, item := range items {
		in[i] = dcom.ItemDefinition{ID: windows.UTF16PtrToString(item.SzItemID), AccessPath: windows.UTF16PtrToString(item.SzAccessPath),
			Active: item.BActive != 0, ClientHandle: item.HClient, RequestedType: item.VtRequested}
	}
	out, err := p.g.DefineItems(ctx, in, validate, blob)
	if err != nil {
		return nil, nil, pureError(err)
	}
	results, codes := make([]com.TagOPCITEMRESULTStruct, len(out)), make([]int32, len(out))
	for i, v := range out {
		results[i] = com.TagOPCITEMRESULTStruct{Server: v.ServerHandle, NativeType: v.CanonicalType, AccessRights: v.AccessRights, Blob: v.Blob}
		codes[i] = int32(v.HRESULT)
	}
	return results, codes, nil
}
func (p pureItems) AddItems(items []com.TagOPCITEMDEF) ([]com.TagOPCITEMRESULTStruct, []int32, error) {
	return p.define(items, false, false)
}
func (p pureItems) ValidateItems(items []com.TagOPCITEMDEF, blob bool) ([]com.TagOPCITEMRESULTStruct, []int32, error) {
	return p.define(items, true, blob)
}
func (p pureItems) RemoveItems(handles []uint32) ([]int32, error) {
	ctx, cancel := pureCallContext()
	defer cancel()
	return signedCodes(p.g.RemoveItems(ctx, handles))
}
func (p pureItems) SetActiveState(handles []uint32, active bool) ([]int32, error) {
	ctx, cancel := pureCallContext()
	defer cancel()
	return signedCodes(p.g.SetActive(ctx, handles, active))
}
func (p pureItems) SetClientHandles(handles, clients []uint32) ([]int32, error) {
	ctx, cancel := pureCallContext()
	defer cancel()
	return signedCodes(p.g.SetClientHandles(ctx, handles, clients))
}
func (p pureItems) SetDatatypes(handles []uint32, types []com.VT) ([]int32, error) {
	ctx, cancel := pureCallContext()
	defer cancel()
	in := make([]uint16, len(types))
	for i, v := range types {
		in[i] = uint16(v)
	}
	return signedCodes(p.g.SetDataTypes(ctx, handles, in))
}
func (p pureItems) Release() uint32 { return 0 }

func signedCodes(codes []uint32, err error) ([]int32, error) {
	if err != nil {
		return nil, pureError(err)
	}
	out := make([]int32, len(codes))
	for i, v := range codes {
		out[i] = int32(v)
	}
	return out, nil
}

func (g *OPCGroup) read(source com.OPCDATASOURCE, handles []uint32) ([]*com.ItemState, []int32, error) {
	if g.pure == nil {
		return g.syncIO.Read(source, handles)
	}
	ctx, cancel := pureCallContext()
	defer cancel()
	results, err := g.pure.Read(ctx, uint32(source), handles)
	if err != nil {
		return nil, nil, pureError(err)
	}
	values, codes := make([]*com.ItemState, len(results)), make([]int32, len(results))
	for i, v := range results {
		codes[i] = int32(v.ReadHRESULT)
		if codes[i] < 0 {
			continue
		}
		values[i] = &com.ItemState{Value: v.Value, Quality: v.Quality, ClientHandle: int32(v.ClientHandle)}
		if v.Timestamp != nil {
			values[i].Timestamp = *v.Timestamp
		}
	}
	return values, codes, nil
}

func (g *OPCGroup) pureItemErrors(codes []uint32) []error {
	if codes == nil {
		return nil
	}
	out := make([]error, len(codes))
	for i, v := range codes {
		if int32(v) < 0 {
			out[i] = g.getError(int32(v))
		}
	}
	return out
}
