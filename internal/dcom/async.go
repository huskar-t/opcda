package dcom

import (
	"context"
	"encoding/binary"
	"errors"
	"time"
)

var asyncIOIID = [16]byte{0x71, 0x3a, 0xc1, 0x39, 0x1e, 0x01, 0xd0, 0x11, 0x96, 0x75, 0, 0x20, 0xaf, 0xd8, 0xad, 0xb3}

func (c opcCall) withCallbackPoint(ctx context.Context, ref serverReference, sink *callbackExporter, subscribed func() error) (err error) {
	var container, point serverReference
	var cookie uint32
	var advised bool
	defer func() {
		clean, cancel := context.WithTimeout(context.Background(), 6*time.Second)
		defer cancel()
		if advised {
			b, e := c.invoke(clean, point.IPID, connectionPointIID, 6, u32s(cookie), "Unadvise")
			if e == nil && len(b) != 12 {
				e = errors.New("invalid Unadvise response")
			}
			err = errors.Join(err, e)
		}
		for _, r := range []serverReference{point, container} {
			if r.PublicRefs != 0 {
				err = errors.Join(err, remRelease(clean, c.address, r, c.credentials))
			}
		}
	}()
	container, err = c.queryInterface(ctx, ref, connectionContainerIID)
	if err != nil {
		return err
	}
	b, err := c.invoke(ctx, container.IPID, connectionContainerIID, 4, sink.iid[:], "FindConnectionPoint")
	if err != nil {
		return err
	}
	point, err = decodeInterfaceResponse(b, 8, container, connectionPointIID)
	if err != nil {
		return err
	}
	refData := sink.marshalRef()
	if len(refData) == 0 {
		return errors.New("callback object is unavailable")
	}
	args := append(u32s(0x20000, uint32(len(refData)), uint32(len(refData))), refData...)
	b, err = c.invoke(ctx, point.IPID, connectionPointIID, 5, args, "Advise")
	if err != nil {
		return err
	}
	if len(b) != 16 {
		return errors.New("invalid Advise response")
	}
	cookie, advised = binary.LittleEndian.Uint32(b[8:]), true
	return subscribed()
}

type asyncGroup struct {
	c   opcCall
	ref serverReference
}

func (c opcCall) withAsyncGroup(ctx context.Context, group serverReference, use func(asyncGroup) error) (err error) {
	ref, err := c.queryInterface(ctx, group, asyncIOIID)
	if err != nil {
		return err
	}
	if ref.PublicRefs != 0 {
		defer func() {
			cleanup, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			err = errors.Join(err, remRelease(cleanup, c.address, ref, c.credentials))
		}()
	}
	return use(asyncGroup{c, ref})
}

func (g asyncGroup) read(ctx context.Context, transaction uint32, handles []uint32) (uint32, []uint32, error) {
	if len(handles) == 0 || len(handles) > maxReadItems {
		return 0, nil, errors.New("invalid asynchronous read batch size")
	}
	b, err := g.call(ctx, 3, asyncReadArgs(transaction, handles), "AsyncRead")
	if err != nil {
		return 0, nil, err
	}
	return decodeAsyncBatch(b, len(handles))
}

func asyncReadArgs(transaction uint32, handles []uint32) []byte {
	b := u32s(uint32(len(handles)), uint32(len(handles)))
	b = append(b, u32s(handles...)...)
	return binary.LittleEndian.AppendUint32(b, transaction)
}

func (g asyncGroup) write(ctx context.Context, transaction uint32, handles []uint32, values []interface{}) (uint32, []uint32, error) {
	if len(handles) == 0 || len(handles) > maxReadItems || len(values) != len(handles) {
		return 0, nil, errors.New("invalid asynchronous write batch size")
	}
	v, err := encodeWriteValues(values)
	if err != nil {
		return 0, nil, err
	}
	args := binary.LittleEndian.AppendUint32(pad(writeArgs(handles, v), 4), transaction)
	b, err := g.call(ctx, 4, args, "AsyncWrite")
	if err != nil {
		return 0, nil, err
	}
	return decodeAsyncBatch(b, len(handles))
}

func (g asyncGroup) refresh(ctx context.Context, transaction, source uint32) (uint32, error) {
	if source != ReadCache && source != ReadDevice {
		return 0, errors.New("invalid asynchronous refresh source")
	}
	b, err := g.call(ctx, 5, u32s(source, transaction), "Refresh2")
	if err != nil {
		return 0, err
	}
	if len(b) != 16 {
		return 0, errors.New("invalid Refresh2 response")
	}
	return binary.LittleEndian.Uint32(b[8:]), nil
}

func (g asyncGroup) cancel(ctx context.Context, cancelID uint32) error {
	b, err := g.call(ctx, 6, u32s(cancelID), "Cancel2")
	if err == nil && len(b) != 12 {
		err = errors.New("invalid Cancel2 response")
	}
	return err
}

func (g asyncGroup) call(ctx context.Context, op uint16, b []byte, method string) ([]byte, error) {
	return g.c.invoke(ctx, g.ref.IPID, asyncIOIID, op, b, method)
}

func decodeAsyncBatch(b []byte, n int) (uint32, []uint32, error) {
	if len(b) < 12 {
		return 0, nil, errors.New("truncated asynchronous response")
	}
	out, err := decodeItemErrors(b[4:], n)
	if err != nil {
		return 0, nil, err
	}
	return binary.LittleEndian.Uint32(b[8:]), out, nil
}
