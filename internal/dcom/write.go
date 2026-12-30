package dcom

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"

	"github.com/huskar-t/opcda/internal/dcom/auth"
)

// WriteResult reports registration and write status for one input position.
type WriteResult struct {
	Item         string
	AddHRESULT   uint32
	WriteHRESULT uint32
}

// WriteItems registers a batch in a temporary group and writes the supplied
// values once. An error after transmission does not imply the write was undone.
func WriteItems(ctx context.Context, address string, clsid [16]byte, credentials auth.Credentials, items []string, values []interface{}) ([]WriteResult, error) {
	if err := validateItems(items); err != nil {
		return nil, err
	}
	if len(items) != len(values) {
		return nil, errors.New("write requires one value per item")
	}
	encoded, err := encodeWriteValues(values)
	if err != nil {
		return nil, err
	}
	c, err := openOPC(ctx, address, clsid, credentials)
	if err != nil {
		return nil, err
	}
	return c.writeItems(ctx, items, encoded)
}

func encodeWriteValues(values []interface{}) ([][]byte, error) {
	encoded := make([][]byte, len(values))
	var size int
	for i, value := range values {
		b, err := encodeVariant(value)
		if err != nil {
			return nil, fmt.Errorf("write value %d: %w", i, err)
		}
		size += 8 + len(b) + 7
		encoded[i] = b
	}
	if size > 3500 {
		return nil, errors.New("write batch is too large for an unfragmented RPC request")
	}
	return encoded, nil
}

func (c opcCall) writeItems(ctx context.Context, items []string, values [][]byte) (out []WriteResult, err error) {
	err = c.withItems(ctx, items, func(ref serverReference, added []registeredItem) error {
		out = make([]WriteResult, len(items))
		var positions []int
		var handles []uint32
		var encoded [][]byte
		for i, item := range items {
			out[i] = WriteResult{Item: item, AddHRESULT: added[i].code}
			if int32(added[i].code) >= 0 {
				positions = append(positions, i)
				handles = append(handles, added[i].handle)
				encoded = append(encoded, values[i])
			}
		}
		if len(handles) == 0 {
			return nil
		}
		b, err := c.invoke(ctx, ref.IPID, syncIOIID, 4, writeArgs(handles, encoded), "Write")
		if err != nil {
			return err
		}
		result, err := decodeItemErrors(b, len(handles))
		if err != nil {
			return err
		}
		for i, code := range result {
			out[positions[i]].WriteHRESULT = code
		}
		return nil
	})
	return out, err
}

func writeArgs(handles []uint32, values [][]byte) []byte {
	count := uint32(len(handles))
	b := u32s(count, count)
	b = append(b, u32s(handles...)...)
	b = binary.LittleEndian.AppendUint32(b, count)
	for i := range values {
		b = binary.LittleEndian.AppendUint32(b, 0x20000+4*uint32(i))
	}
	for _, value := range values {
		b = append(pad(b, 8), value...)
	}
	return b
}

func decodeItemErrors(b []byte, n int) ([]uint32, error) {
	if n < 1 || n > maxReadItems || len(b) != 20+n*4 ||
		binary.LittleEndian.Uint32(b[8:]) == 0 ||
		binary.LittleEndian.Uint32(b[12:]) != uint32(n) {
		return nil, errors.New("invalid item HRESULT array")
	}
	out := make([]uint32, n)
	for i := range out {
		out[i] = binary.LittleEndian.Uint32(b[16+i*4:])
	}
	return out, nil
}
