package dcom

import (
	"context"
	"encoding/binary"
	"errors"
	"unicode/utf16"

	"github.com/huskar-t/opcda/internal/dcom/auth"
)

var propertiesIID = [16]byte{0x72, 0x3a, 0xc1, 0x39, 0x1e, 0x01, 0xd0, 0x11, 0x96, 0x75, 0x00, 0x20, 0xaf, 0xd8, 0xad, 0xb3}

const (
	maxProperties = 256
	typeMismatch  = 0x80020005
)

type Property struct {
	ID          uint32
	Description string
	Type        uint16
}

type PropertyValue struct {
	ID      uint32
	Value   interface{}
	HRESULT uint32
}

type PropertyItemID struct {
	ID      uint32
	ItemID  string
	HRESULT uint32
}

func (c opcCall) withInterface(ctx context.Context, iid [16]byte, use func(serverReference) error) (err error) {
	ref, err := c.queryInterface(ctx, c.root, iid)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, c.releaseReference(ref)) }()
	return use(ref)
}

// withActivation releases only the activation reference that it acquired.
func withActivation[T any](ctx context.Context, address string, clsid [16]byte, creds auth.Credentials, use func(opcCall) (T, error)) (out T, err error) {
	c, err := openOPC(ctx, address, clsid, creds)
	if err != nil {
		return out, err
	}
	defer func() { err = errors.Join(err, c.releaseReference(c.root)) }()
	return use(c)
}

func QueryAvailableProperties(ctx context.Context, address string, clsid [16]byte, credentials auth.Credentials, item string) (out []Property, err error) {
	if err := validateItems([]string{item}); err != nil {
		return nil, err
	}
	return withActivation(ctx, address, clsid, credentials, func(c opcCall) ([]Property, error) {
		return c.queryAvailableProperties(ctx, item)
	})
}

func (c opcCall) queryAvailableProperties(ctx context.Context, item string) (out []Property, err error) {
	err = c.withInterface(ctx, propertiesIID, func(ref serverReference) error {
		b, e := c.invoke(ctx, ref.IPID, propertiesIID, 3, appendString(nil, item), "QueryAvailableProperties")
		if e != nil {
			return e
		}
		out, e = decodeAvailableProperties(b)
		return e
	})
	return out, err
}

func GetItemProperties(ctx context.Context, address string, clsid [16]byte, credentials auth.Credentials, item string, ids []uint32) (out []PropertyValue, err error) {
	if err := validatePropertyRequest(item, ids); err != nil {
		return nil, err
	}
	return withActivation(ctx, address, clsid, credentials, func(c opcCall) ([]PropertyValue, error) {
		return c.getItemProperties(ctx, item, ids)
	})
}

func (c opcCall) getItemProperties(ctx context.Context, item string, ids []uint32) (out []PropertyValue, err error) {
	err = c.withInterface(ctx, propertiesIID, func(ref serverReference) error {
		b, e := c.invoke(ctx, ref.IPID, propertiesIID, 4, propertyArgs(item, ids), "GetItemProperties")
		if e != nil {
			return e
		}
		out, e = decodePropertyValues(b, ids)
		return e
	})
	return out, err
}

func LookupItemIDs(ctx context.Context, address string, clsid [16]byte, credentials auth.Credentials, item string, ids []uint32) (out []PropertyItemID, err error) {
	if err := validatePropertyRequest(item, ids); err != nil {
		return nil, err
	}
	return withActivation(ctx, address, clsid, credentials, func(c opcCall) ([]PropertyItemID, error) {
		return c.lookupItemIDs(ctx, item, ids)
	})
}

func (c opcCall) lookupItemIDs(ctx context.Context, item string, ids []uint32) (out []PropertyItemID, err error) {
	err = c.withInterface(ctx, propertiesIID, func(ref serverReference) error {
		b, e := c.invoke(ctx, ref.IPID, propertiesIID, 5, propertyArgs(item, ids), "LookupItemIDs")
		if e != nil {
			return e
		}
		out, e = decodePropertyItemIDs(b, ids)
		return e
	})
	return out, err
}

func validatePropertyRequest(item string, ids []uint32) error {
	if len(ids) == 0 || len(ids) > maxProperties {
		return errors.New("invalid number of property IDs")
	}
	return validateItems([]string{item})
}

func propertyArgs(item string, ids []uint32) []byte {
	b := pad(appendString(nil, item), 4)
	b = append(b, u32s(uint32(len(ids)), uint32(len(ids)))...)
	return append(b, u32s(ids...)...)
}

func decodeAvailableProperties(b []byte) ([]Property, error) {
	bad := errors.New("invalid QueryAvailableProperties response")
	le := binary.LittleEndian
	if len(b) < 16 || le.Uint32(b[8:]) > maxProperties {
		return nil, bad
	}
	n := int(le.Uint32(b[8:]))
	if n == 0 && len(b) == 28 && le.Uint32(b[12:]) == 0 && le.Uint32(b[16:]) == 0 && le.Uint32(b[20:]) == 0 {
		return []Property{}, nil
	}
	if len(b) < 36+n*10 || le.Uint32(b[12:]) == 0 || le.Uint32(b[16:]) != uint32(n) {
		return nil, bad
	}
	i := 20 + n*4
	text, i, err := decodeStringArray(b[:len(b)-4], i, n)
	if err != nil {
		return nil, err
	}
	if len(b)-i < 12 || le.Uint32(b[i:]) == 0 || le.Uint32(b[i+4:]) != uint32(n) ||
		alignOffset(i+8+n*2, 4) != len(b)-4 {
		return nil, bad
	}
	out := make([]Property, n)
	for j := range out {
		out[j] = Property{le.Uint32(b[20+4*j:]), text[j], le.Uint16(b[i+8+2*j:])}
	}
	return out, nil
}

func propertyResponseTail(b []byte, n int) (int, error) {
	if n < 1 || n > maxProperties || len(b) < 16+4*n+12+4*n || len(b)%4 != 0 {
		return 0, errors.New("invalid property response length")
	}
	tail := len(b) - 12 - 4*n
	le := binary.LittleEndian
	if le.Uint32(b[8:]) == 0 || le.Uint32(b[12:]) != uint32(n) ||
		le.Uint32(b[tail:]) == 0 || le.Uint32(b[tail+4:]) != uint32(n) {
		return 0, errors.New("invalid property response array")
	}
	return tail, nil
}

func decodePropertyValues(b []byte, ids []uint32) ([]PropertyValue, error) {
	tail, err := propertyResponseTail(b, len(ids))
	if err != nil {
		return nil, err
	}
	out := make([]PropertyValue, len(ids))
	i := 16 + len(ids)*4
	for j, id := range ids {
		i = alignOffset(i, 8)
		if i > tail {
			return nil, errors.New("truncated property value")
		}
		value, n, ok, err := decodeVariant(b[i:tail])
		if err != nil {
			return nil, err
		}
		i += n
		out[j] = PropertyValue{ID: id, HRESULT: binary.LittleEndian.Uint32(b[tail+8+4*j:])}
		if int32(out[j].HRESULT) >= 0 {
			if ok {
				out[j].Value = value
			} else {
				out[j].HRESULT = typeMismatch
			}
		}
	}
	if alignOffset(i, 4) != tail {
		return nil, errors.New("unexpected data after property values")
	}
	return out, nil
}

func decodePropertyItemIDs(b []byte, ids []uint32) ([]PropertyItemID, error) {
	tail, err := propertyResponseTail(b, len(ids))
	if err != nil {
		return nil, err
	}
	text, i, err := decodeStringArray(b[:tail], 8, len(ids))
	if err != nil || i != tail {
		return nil, errors.New("invalid LookupItemIDs strings")
	}
	out := make([]PropertyItemID, len(ids))
	for j, id := range ids {
		code := binary.LittleEndian.Uint32(b[tail+8+4*j:])
		out[j] = PropertyItemID{ID: id, HRESULT: code}
		if int32(code) >= 0 {
			out[j].ItemID = text[j]
		}
	}
	return out, nil
}

func decodeStringArray(b []byte, i, n int) ([]string, int, error) {
	bad := errors.New("invalid NDR string array")
	le := binary.LittleEndian
	if n < 0 || n > maxProperties || len(b)-i < 8+n*4 ||
		le.Uint32(b[i:]) == 0 || le.Uint32(b[i+4:]) != uint32(n) {
		return nil, 0, bad
	}
	markers := b[i+8 : i+8+n*4]
	i += 8 + n*4
	out := make([]string, n)
	for j := range out {
		if le.Uint32(markers[j*4:]) == 0 {
			continue
		}
		var err error
		out[j], i, err = decodeString(b, i)
		if err != nil {
			return nil, 0, err
		}
	}
	return out, i, nil
}

func decodeString(b []byte, i int) (string, int, error) {
	bad := errors.New("invalid NDR string")
	i = alignOffset(i, 4)
	le := binary.LittleEndian
	if len(b)-i < 12 {
		return "", 0, bad
	}
	n := le.Uint32(b[i+8:])
	if n == 0 || n > uint32((len(b)-i-12)/2) || le.Uint32(b[i+4:]) != 0 || n != le.Uint32(b[i:]) {
		return "", 0, bad
	}
	u := make([]uint16, n-1)
	i += 12
	for j := range u {
		u[j] = le.Uint16(b[i+2*j:])
		if u[j] == 0 {
			return "", 0, bad
		}
	}
	end := i + 2*int(n)
	if le.Uint16(b[end-2:]) != 0 {
		return "", 0, bad
	}
	return string(utf16.Decode(u)), alignOffset(end, 4), nil
}
