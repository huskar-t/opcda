package dcom

import (
	"crypto/rand"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/netip"
	"strconv"
	"sync"
	"time"
	"unicode/utf16"

	"github.com/huskar-t/opcda/internal/dcom/auth"
	"github.com/huskar-t/opcda/internal/dcom/rpc"
)

var (
	connectionContainerIID = [16]byte{0x84, 0xb2, 0x96, 0xb1, 0xb4, 0xba, 0x1a, 0x10, 0xb6, 0x9c, 0, 0xaa, 0, 0x34, 0x1d, 7}
	connectionPointIID     = [16]byte{0x86, 0xb2, 0x96, 0xb1, 0xb4, 0xba, 0x1a, 0x10, 0xb6, 0x9c, 0, 0xaa, 0, 0x34, 0x1d, 7}
	shutdownIID            = [16]byte{0xe1, 0xfd, 0x1d, 0xf3, 0xb6, 7, 0xd2, 0x11, 0xb2, 0xd8, 0, 0x60, 8, 0x3b, 0xa1, 0xfb}
	dataCallbackIID        = [16]byte{0x70, 0x3a, 0xc1, 0x39, 0x1e, 0x01, 0xd0, 0x11, 0x96, 0x75, 0, 0x20, 0xaf, 0xd8, 0xad, 0xb3}
	remUnknown2            = rpc.Syntax{UUID: [16]byte{0x43, 1, 0, 0, 0, 0, 0, 0, 0xc0, 0, 0, 0, 0, 0, 0, 0x46}}
	unknownIID             = [16]byte{0, 0, 0, 0, 0, 0, 0, 0, 0xc0, 0, 0, 0, 0, 0, 0, 0x46}
)

const (
	onDataChange        uint16 = 3
	onReadComplete      uint16 = 4
	onWriteComplete     uint16 = 5
	onCancelComplete    uint16 = 6
	rpcInvalidStub      uint32 = 0x1c000006
	rpcUnknownInterface uint32 = 0x1c010003
	rpcInvalidOperation uint32 = 0x1c010002
)

type callbackValue struct {
	Handle    uint32
	Value     interface{}
	Quality   uint16
	Timestamp time.Time
	HRESULT   uint32
}

type callbackEvent struct {
	Operation                                      uint16
	Transaction, Group, MasterQuality, MasterError uint32
	Items                                          []callbackValue
	Reason                                         string
}

type callbackHost struct {
	credentials                    auth.Credentials
	oxid                           uint64
	remote                         [16]byte
	l                              net.Listener
	resolverBinding, objectBinding []byte
	mu                             sync.Mutex
	connections                    map[net.Conn]struct{}
	objects                        map[[16]byte]*callbackExporter
	closed                         bool
	wg                             sync.WaitGroup
	failures                       chan error
}

type callbackRefs struct {
	public, private uint32
}

func (r *callbackRefs) add(public, private uint32) bool {
	if public > ^uint32(0)-r.public || private > ^uint32(0)-r.private {
		return false
	}
	r.public += public
	r.private += private
	return true
}

func (r *callbackRefs) release(public, private uint32) {
	if public > r.public {
		public = r.public
	}
	if private > r.private {
		private = r.private
	}
	r.public -= public
	r.private -= private
}

func (r *callbackRefs) live() bool { return r.public != 0 || r.private != 0 }

type callbackExporter struct {
	host                  *callbackHost
	oid                   uint64
	sink, unknown         [16]byte
	sinkRefs, unknownRefs callbackRefs
	iid                   [16]byte
	done                  chan struct{}
	events                chan callbackEvent
	failures              chan error
}

func newLabCallbackHost(bind string, advertise netip.Addr, port uint16, credentials auth.Credentials) (*callbackHost, error) {
	if !advertise.Is4() || advertise.IsUnspecified() || advertise.IsMulticast() || port == 0 {
		return nil, errors.New("callback lab requires an advertised IPv4 endpoint")
	}
	host, _, err := net.SplitHostPort(bind)
	if err != nil || host != "127.0.0.1" {
		return nil, errors.New("callback lab listener must bind to 127.0.0.1")
	}
	var ids [24]byte
	if _, err := rand.Read(ids[:]); err != nil {
		return nil, err
	}
	l, err := net.Listen("tcp4", bind)
	if err != nil {
		return nil, err
	}
	h := &callbackHost{
		l: l, credentials: credentials, oxid: binary.LittleEndian.Uint64(ids[:]), remote: [16]byte(ids[8:]),
		connections: make(map[net.Conn]struct{}), objects: make(map[[16]byte]*callbackExporter),
		resolverBinding: callbackBinding(advertise.String()), objectBinding: callbackBinding(advertise.String() + "[" + strconv.Itoa(int(port)) + "]"),
		failures: make(chan error, 8),
	}
	h.wg.Add(1)
	go h.accept()
	return h, nil
}

func (h *callbackHost) export(iid [16]byte) (*callbackExporter, error) {
	if iid != dataCallbackIID && iid != shutdownIID {
		return nil, errors.New("unsupported OPC callback IID")
	}
	var ids [40]byte
	if _, err := rand.Read(ids[:]); err != nil {
		return nil, err
	}
	e := &callbackExporter{
		host: h, iid: iid, oid: binary.LittleEndian.Uint64(ids[:]),
		sink: [16]byte(ids[8:24]), unknown: [16]byte(ids[24:]),
		done: make(chan struct{}), events: make(chan callbackEvent, 64), failures: make(chan error, 4),
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed || len(h.objects) >= 128 {
		return nil, errors.New("callback host is closed or has reached its object limit")
	}
	h.objects[e.sink], h.objects[e.unknown] = e, e
	return e, nil
}

func callbackBinding(address string) []byte {
	le := binary.LittleEndian
	name := utf16.Encode([]rune(address))
	offset := uint16(len(name) + 3)
	b := le.AppendUint16(nil, offset+4)
	b = le.AppendUint16(b, offset)
	b = le.AppendUint16(b, 7)
	for _, w := range name {
		b = le.AppendUint16(b, w)
	}
	return append(b, 0, 0, 0, 0, 10, 0, 0xff, 0xff, 0, 0, 0, 0)
}

func (h *callbackHost) accept() {
	defer h.wg.Done()
	for {
		c, err := h.l.Accept()
		if err != nil {
			return
		}
		h.mu.Lock()
		if h.closed || len(h.connections) >= 8 {
			if !h.closed {
				reportCallbackFailure(h.failures, errors.New("callback host connection limit reached"))
			}
			h.mu.Unlock()
			c.Close()
			continue
		}
		h.connections[c] = struct{}{}
		h.wg.Add(1)
		h.mu.Unlock()
		go func() {
			defer h.wg.Done()
			defer c.Close()
			defer func() { h.mu.Lock(); delete(h.connections, c); h.mu.Unlock() }()
			err := rpc.ServeLoopbackCallback(c, &h.credentials, func(s rpc.Syntax) bool { return s == objectExporter }, callbackSupports, h.dispatch)
			var timeout net.Error
			if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, net.ErrClosed) && !(errors.As(err, &timeout) && timeout.Timeout()) {
				reportCallbackFailure(h.failures, err)
			}
		}()
	}
}

func reportCallbackFailure(out chan<- error, err error) {
	select {
	case out <- err:
	default:
	}
}

func (h *callbackHost) close() {
	h.mu.Lock()
	if !h.closed {
		h.closed = true
		h.l.Close()
		for c := range h.connections {
			c.Close()
		}
		for _, e := range h.objects {
			e.removeLocked()
		}
	}
	h.mu.Unlock()
	h.wg.Wait()
}

func (e *callbackExporter) close() {
	e.host.mu.Lock()
	defer e.host.mu.Unlock()
	e.removeLocked()
}

func (e *callbackExporter) removeLocked() {
	if _, ok := e.host.objects[e.sink]; ok {
		delete(e.host.objects, e.sink)
		delete(e.host.objects, e.unknown)
		close(e.done)
	}
}

func callbackSupports(s rpc.Syntax) bool {
	return s.Version == 0 && (s == objectExporter || s == remUnknownSyntax || s == remUnknown2 ||
		s.UUID == dataCallbackIID || s.UUID == shutdownIID)
}

func (e *callbackExporter) marshalRef() []byte {
	e.host.mu.Lock()
	defer e.host.mu.Unlock()
	if e.host.objects[e.unknown] != e || !e.unknownRefs.add(1, 0) {
		return nil
	}
	return e.marshalInterface(unknownIID, e.unknown)
}

func (e *callbackExporter) marshalInterface(iid, ipid [16]byte) []byte {
	b := u32s(0x574f454d, 1)
	b = append(b, iid[:]...)
	b = e.stdRef(b, ipid, 1)
	return append(b, e.host.resolverBinding...)
}

func (e *callbackExporter) stdRef(b []byte, ipid [16]byte, refs uint32) []byte {
	le := binary.LittleEndian
	b = le.AppendUint32(b, 0x1000) // SORF_NOPING
	b = le.AppendUint32(b, refs)
	b = le.AppendUint64(b, e.host.oxid)
	b = le.AppendUint64(b, e.oid)
	return append(b, ipid[:]...)
}

func (h *callbackHost) dispatch(s rpc.Syntax, object [16]byte, op uint16, b []byte, authenticated bool) ([]byte, uint32) {
	if s == objectExporter && object == [16]byte{} {
		return h.resolve(op, b, authenticated)
	}
	if !authenticated {
		return nil, rpcUnknownInterface
	}
	if len(b) < 32 || binary.LittleEndian.Uint16(b) != 5 || binary.LittleEndian.Uint32(b[28:]) != 0 {
		return nil, rpcInvalidStub
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if (s == remUnknownSyntax || s == remUnknown2) && object == h.remote {
		return h.remoteUnknown(op, b[32:])
	}
	e := h.objects[object]
	if e == nil || s.UUID != e.iid || object != e.sink || !e.sinkRefs.live() {
		return nil, rpcUnknownInterface
	}

	var v callbackEvent
	var err error
	if e.iid == shutdownIID {
		if op != 3 {
			return nil, rpcInvalidOperation
		}
		v.Reason, err = decodeShutdown(b[32:])
		v.Operation = op
	} else {
		v, err = decodeCallback(op, b)
	}
	if err != nil {
		reportCallbackFailure(e.failures, err)
		return nil, rpcInvalidStub
	}
	select {
	case <-e.done:
		return u32s(0, 0, 0x80010108), 0
	case e.events <- v:
		return u32s(0, 0, 0), 0
	default:
		reportCallbackFailure(e.failures, errors.New("callback queue overflow"))
		return u32s(0, 0, 0x8007000e), 0
	}
}

func (h *callbackHost) resolve(op uint16, b []byte, authenticated bool) ([]byte, uint32) {
	le := binary.LittleEndian
	switch op {
	case 4, 0:
		if !authenticated || !hasCallbackTransport(b, h.oxid) {
			return nil, rpcInvalidStub
		}
		words := le.Uint16(h.objectBinding)
		out := u32s(0x20000, uint32(words))
		out = pad(append(out, h.objectBinding...), 4)
		out = append(out, h.remote[:]...)
		out = le.AppendUint32(out, 5) // RPC_C_AUTHN_LEVEL_PKT_INTEGRITY
		if op == 4 {
			out = le.AppendUint16(out, 5)
			out = le.AppendUint16(out, 7)
		}
		return le.AppendUint32(out, 0), 0
	case 3: // ServerAlive
		if len(b) != 0 {
			return nil, rpcInvalidStub
		}
		return u32s(0), 0
	case 5: // ServerAlive2
		if len(b) != 0 {
			return nil, rpcInvalidStub
		}
		out := u32s(7<<16|5, 0x20000, uint32(le.Uint16(h.resolverBinding)))
		out = pad(append(out, h.resolverBinding...), 4)
		return append(out, u32s(0, 0)...), 0
	default:
		return nil, rpcInvalidOperation
	}
}

func hasCallbackTransport(b []byte, oxid uint64) bool {
	le := binary.LittleEndian
	if len(b) < 18 || le.Uint64(b) != oxid {
		return false
	}
	n := int(le.Uint16(b[8:]))
	end := 16 + 2*n
	if n < 1 || n > 16 || le.Uint32(b[12:]) != uint32(n) ||
		(len(b) != end && len(b) != alignOffset(end, 4)) {
		return false
	}
	for i := 0; i < n; i++ {
		if le.Uint16(b[16+i*2:]) == 7 { // ncacn_ip_tcp
			return true
		}
	}
	return false
}

func (e *callbackExporter) refs(ipid [16]byte) *callbackRefs {
	if ipid == e.sink {
		return &e.sinkRefs
	}
	return &e.unknownRefs
}

func (h *callbackHost) remoteUnknown(op uint16, b []byte) ([]byte, uint32) {
	le := binary.LittleEndian
	switch op {
	case 3:
		if len(b) < 28 {
			return nil, rpcInvalidStub
		}
		ripid := [16]byte(b[:16])
		e := h.objects[ripid]
		if e == nil || !e.refs(ripid).live() {
			return u32s(0, 0, 0, 0x80010114), 0 // RPC_E_INVALID_OBJECT
		}
		n, refs := int(le.Uint16(b[20:])), le.Uint32(b[16:])
		if n < 1 || n > 16 || le.Uint32(b[24:]) != uint32(n) || len(b) != 28+16*n {
			return nil, rpcInvalidStub
		}
		out := u32s(0, 0, 0x20000, uint32(n))
		var partial uint32
		for i := 0; i < n; i++ {
			id := [16]byte(b[28+16*i : 44+16*i])
			var ipid [16]byte
			switch id {
			case e.iid:
				ipid = e.sink
			case unknownIID:
				ipid = e.unknown
			default:
				partial = 1
				out = append(out, u32s(0x80004002, 0)...)
				out = append(out, make([]byte, 40)...)
				continue
			}
			if !e.refs(ipid).add(refs, 0) {
				partial = 1
				out = append(out, u32s(0x8007000e, 0)...)
				out = append(out, make([]byte, 40)...)
				continue
			}
			out = append(out, u32s(0, 0)...)
			out = e.stdRef(out, ipid, refs)
		}
		return le.AppendUint32(out, partial), 0
	case 6:
		if len(b) < 24 {
			return nil, rpcInvalidStub
		}
		ripid := [16]byte(b[:16])
		e := h.objects[ripid]
		if e == nil || !e.refs(ripid).live() {
			return nil, rpcUnknownInterface
		}
		n := int(le.Uint16(b[16:]))
		if n < 1 || n > 16 || le.Uint32(b[20:]) != uint32(n) || len(b) != 24+16*n {
			return nil, rpcInvalidStub
		}
		out := u32s(0, 0, uint32(n))
		var markers, data []byte
		var partial uint32
		for i := 0; i < n; i++ {
			iid := [16]byte(b[24+16*i : 40+16*i])
			var ipid [16]byte
			switch iid {
			case unknownIID:
				ipid = e.unknown
			case e.iid:
				ipid = e.sink
			default:
				out = le.AppendUint32(out, 0x80004002)
				markers = le.AppendUint32(markers, 0)
				partial = 1
				continue
			}
			if !e.refs(ipid).add(1, 0) {
				out = le.AppendUint32(out, 0x8007000e)
				markers = le.AppendUint32(markers, 0)
				partial = 1
				continue
			}
			out = le.AppendUint32(out, 0)
			markers = le.AppendUint32(markers, 0x20000+4*uint32(i))
			ref := e.marshalInterface(iid, ipid)
			data = append(pad(data, 4), u32s(uint32(len(ref)), uint32(len(ref)))...)
			data = append(data, ref...)
		}
		out = append(le.AppendUint32(out, uint32(n)), markers...)
		out = pad(append(out, data...), 4)
		return le.AppendUint32(out, partial), 0

	case 4, 5:
		if len(b) < 8 {
			return nil, rpcInvalidStub
		}
		n := int(le.Uint16(b))
		if n < 1 || n > 16 || le.Uint32(b[4:]) != uint32(n) || len(b) != 8+24*n {
			return nil, rpcInvalidStub
		}
		result := u32s(0, 0, uint32(n))
		for i := 0; i < n; i++ {
			row := b[8+24*i : 32+24*i]
			id := [16]byte(row[:16])
			e := h.objects[id]
			public, private := le.Uint32(row[16:]), le.Uint32(row[20:])
			if op == 5 {
				if e != nil {
					e.refs(id).release(public, private)
				}
				continue
			}
			var code uint32
			switch {
			case e == nil || !e.refs(id).live():
				code = 0x800401fb // CO_E_OBJNOTREG
			case !e.refs(id).add(public, private):
				code = 0x8007000e // E_OUTOFMEMORY
			}
			result = le.AppendUint32(result, code)
		}
		if op == 4 {
			return le.AppendUint32(result, 0), 0
		}
		return u32s(0, 0, 0), 0
	default:
		return nil, rpcInvalidOperation
	}
}

func decodeShutdown(b []byte) (string, error) {
	reason, end, err := decodeString(b, 0)
	if err != nil || end != alignOffset(len(b), 4) {
		return "", errors.New("invalid OPC shutdown reason")
	}
	return reason, nil
}

func decodeCallback(op uint16, stub []byte) (callbackEvent, error) {
	bad := errors.New("invalid OPC data callback arguments")
	var out callbackEvent
	le := binary.LittleEndian
	if len(stub) < 40 {
		return out, bad
	}
	out.Operation = op
	out.Transaction = le.Uint32(stub[32:])
	out.Group = le.Uint32(stub[36:])
	i := 40
	if op == onCancelComplete {
		if len(stub) != i {
			return out, bad
		}
		return out, nil
	}
	withValues := op == onDataChange || op == onReadComplete
	if !withValues && op != onWriteComplete {
		return out, bad
	}
	if withValues {
		if len(stub)-i < 4 {
			return out, bad
		}
		out.MasterQuality = le.Uint32(stub[i:])
		i += 4
	}
	if len(stub)-i < 8 {
		return out, bad
	}
	out.MasterError = le.Uint32(stub[i:])
	count := le.Uint32(stub[i+4:])
	if count > maxReadItems {
		return out, bad
	}
	n := int(count)
	i += 8
	array := func(width int) ([]byte, bool) {
		i = alignOffset(i, 4)
		if len(stub)-i < 4+width*n || le.Uint32(stub[i:]) != count {
			return nil, false
		}
		i += 4
		b := stub[i : i+width*n]
		i += len(b)
		return b, true
	}
	handles, ok := array(4)
	if !ok {
		return out, bad
	}
	out.Items = make([]callbackValue, n)
	for j := range out.Items {
		out.Items[j].Handle = le.Uint32(handles[4*j:])
	}
	var converted []bool
	if withValues {
		markers, ok := array(4)
		if !ok {
			return out, bad
		}
		converted = make([]bool, n)
		for j := range out.Items {
			i = alignOffset(i, 8)
			if i > len(stub) || le.Uint32(markers[j*4:]) == 0 {
				return out, bad
			}
			value, length, ok, err := decodeVariant(stub[i:])
			if err != nil {
				return out, err
			}
			out.Items[j].Value, converted[j] = value, ok
			i += length
		}
		qualities, ok := array(2)
		if !ok {
			return out, bad
		}
		timestamps, ok := array(8)
		if !ok {
			return out, bad
		}
		for j := range out.Items {
			out.Items[j].Quality = le.Uint16(qualities[2*j:])
			if ft := le.Uint64(timestamps[8*j:]); ft != 0 {
				out.Items[j].Timestamp = filetime(ft)
			}
		}
	}
	codes, ok := array(4)
	if !ok || i != len(stub) {
		return out, bad
	}
	for j := range out.Items {
		item := &out.Items[j]
		item.HRESULT = le.Uint32(codes[4*j:])
		if int32(item.HRESULT) < 0 {
			item.Value = nil
		} else if withValues && !converted[j] {
			item.HRESULT = typeMismatch
		}
	}
	return out, nil
}
