package dcom

import (
	"encoding/binary"
	"net/netip"
	"testing"

	"github.com/huskar-t/opcda/internal/dcom/auth"
	"github.com/huskar-t/opcda/internal/dcom/rpc"
)

func TestMatrikonDataChangeStub(t *testing.T) {
	// Windows NDR32 callback after verification trailer removal.
	b := fixture("0000000001000000000000000000000001000000010000000100000001000000557365724f0050000300000000000000030000003500000003000000b87c000001000000c000000001000000e00405ac3d98dd010100000000000000")
	stub := append(make([]byte, 32), b...)
	ev, err := decodeCallback(onDataChange, stub)
	if err != nil || ev.Group != 1 || len(ev.Items) != 1 || ev.Items[0].Value != int32(31928) ||
		ev.Items[0].Handle != 1 || ev.Items[0].Quality != 192 || ev.Items[0].HRESULT != 0 || ev.Items[0].Timestamp.IsZero() {
		t.Fatalf("OnDataChange = %+v, %v", ev, err)
	}
	for i := 0; i < len(stub); i++ {
		if _, err := decodeCallback(onDataChange, stub[:i]); err == nil {
			t.Fatalf("accepted truncated callback with %d bytes", i)
		}
	}
}

func TestCallbackAuthenticationAndObjectLifetime(t *testing.T) {
	h, err := newLabCallbackHost("127.0.0.1:0", netip.MustParseAddr("127.0.0.1"), 4140, auth.Credentials{})
	if err != nil {
		t.Fatal(err)
	}
	defer h.close()
	e, err := h.export(dataCallbackIID)
	if err != nil {
		t.Fatal(err)
	}
	if len(e.marshalRef()) == 0 {
		t.Fatal("empty OBJREF")
	}
	orpc := make([]byte, 32)
	orpc[0] = 5
	call := func(ipid [16]byte, op uint16, auth bool, params []byte) ([]byte, uint32) {
		return h.dispatch(remUnknown2, ipid, op, append(append([]byte(nil), orpc...), params...), auth)
	}
	query := append(append(append([]byte(nil), e.unknown[:]...), u32s(5, 1, 1)...), dataCallbackIID[:]...)
	if _, fault := call(h.remote, 3, false, query); fault == 0 {
		t.Fatal("unauthenticated RemQueryInterface dispatched")
	}
	if _, fault := call(h.remote, 3, true, query); fault != 0 || e.sinkRefs.public != 5 {
		t.Fatalf("RemQueryInterface fault = %x, references = %v", fault, e.sinkRefs)
	}
	refRequest := func(id [16]byte, pub, private uint32) []byte {
		return append(append(u32s(1, 1), id[:]...), u32s(pub, private)...)
	}
	if b, f := call(h.remote, 4, true, refRequest(e.sink, 1, 2)); f != 0 || len(b) != 20 || e.sinkRefs != (callbackRefs{6, 2}) {
		t.Fatalf("RemAddRef = %x, %x, refs = %v", b, f, e.sinkRefs)
	}
	if b, f := call(h.remote, 4, true, refRequest([16]byte{1}, 1, 0)); f != 0 || len(b) != 20 || binary.LittleEndian.Uint32(b[12:]) != 0x800401fb {
		t.Fatalf("unknown IPID = %x, %x", b, f)
	}
	if _, f := call(h.remote, 5, true, refRequest(e.sink, 10, 2)); f != 0 || e.sinkRefs.live() {
		t.Fatalf("RemRelease fault = %x, refs = %v", f, e.sinkRefs)
	}
	if _, f := h.dispatch(rpc.Syntax{UUID: dataCallbackIID}, e.sink, onCancelComplete, append(orpc, u32s(1, 1)...), true); f == 0 {
		t.Fatal("accepted callback with released IPID")
	}
	e.close()
	if b := e.marshalRef(); len(b) != 0 {
		t.Fatal("closed object still exports an OBJREF")
	}
}
