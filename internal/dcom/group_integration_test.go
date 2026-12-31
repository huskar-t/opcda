package dcom

import (
	"context"
	"math"
	"reflect"
	"testing"
	"time"
)

func runMatrikonGroup(t *testing.T, open func(context.Context, [16]byte, [16]byte) (opcCall, error)) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	c, err := open(ctx, matrikonCLSID, opcServerIID)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if err := c.release(ctx, c.root); err != nil {
			t.Error(err)
		}
	}()
	bias, deadband := int32(15), float32(2.5)
	g, err := c.createGroup(ctx, groupOptions{name: "PureGoGroup", active: true, updateRate: 200, client: 8, locale: 1033, bias: &bias, deadband: &deadband})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := g.close(); err != nil {
			t.Error(err)
		}
	}()
	s, err := g.state(ctx)
	want := groupState{name: "PureGoGroup", active: true, updateRate: g.revisedRate, client: 8, locale: 1033, handle: g.handle, bias: bias, deadband: deadband}
	if err != nil || s != want {
		t.Fatalf("GetState = %+v, %v, want %+v", s, err, want)
	}
	if err := g.rename(ctx, "PureGoRenamedGroup"); err != nil {
		t.Fatal(err)
	}
	rate, inactive, newBias, newDeadband, client := uint32(300), uint32(0), int32(-30), math.Float32bits(1.25), uint32(9)
	b := uint32(newBias)
	revised, err := g.editState(ctx, &rate, &inactive, &b, &newDeadband, nil, &client)
	if err != nil {
		t.Fatal(err)
	}
	want = groupState{name: "PureGoRenamedGroup", active: false, updateRate: revised, client: 9, locale: 1033, handle: g.handle, bias: newBias, deadband: 1.25}
	s, err = g.state(ctx)
	if err != nil || s != want {
		t.Fatalf("GetState after changes = %+v, %v, want %+v", s, err, want)
	}
	defs := []itemDefinition{{id: ".SyncInt4", active: true, client: 31}, {id: "x.x", active: true, client: 32}}
	for _, validate := range []bool{true, false} {
		items, err := g.defineItems(ctx, defs, validate, false)
		if err != nil || len(items) != 2 || items[0].code != 0 || items[0].rights != 3 || items[0].nativeType != 3 || items[1].code != 0xc0040008 {
			t.Fatalf("DefineItems validate=%t = %+v, %v", validate, items, err)
		}
		if validate {
			continue
		}
		handles := []uint32{items[0].handle, 0}
		check := func(method string, codes []uint32, err error) {
			t.Helper()
			if err != nil || !reflect.DeepEqual(codes, []uint32{0, 0xc0040001}) {
				t.Fatalf("%s = %x, %v", method, codes, err)
			}
		}
		codes, err := g.setActive(ctx, handles, false)
		check("SetActiveState", codes, err)
		codes, err = g.setClientHandles(ctx, handles, []uint32{37, 38})
		check("SetClientHandles", codes, err)
		codes, err = g.setDataTypes(ctx, handles, []uint16{5, 5})
		check("SetDatatypes", codes, err)
		result, err := c.read(ctx, g.syncRef, ReadDevice, handles)
		if err != nil || len(result) != 2 || result[0].ClientHandle != 37 || result[0].ReadHRESULT != 0 || result[1].ReadHRESULT != 0xc0040001 {
			t.Fatalf("Read after item changes = %+v, %v", result, err)
		}
		if _, ok := result[0].Value.(float64); !ok {
			t.Fatalf("Read after SetDatatypes = %T", result[0].Value)
		}
		codes, err = g.removeItems(ctx, handles)
		check("RemoveItems", codes, err)
		result, err = c.read(ctx, g.syncRef, ReadDevice, handles[:1])
		if err != nil || len(result) != 1 || result[0].ReadHRESULT != 0xc0040001 {
			t.Fatalf("Read after RemoveItems = %+v, %v", result, err)
		}
	}
}
