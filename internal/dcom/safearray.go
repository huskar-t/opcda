package dcom

import (
	"encoding/binary"
	"errors"
	"reflect"
	"time"
)

// MS-OAUT SAFEARRAYUNION stores scalar elements by width. The element
// VARTYPE still determines the Go type and, for DATE, value conversion.
type arrayElement struct {
	typ        reflect.Type
	width, arm uint32
}

var arrayElements = map[uint16]arrayElement{
	2:  {reflect.TypeOf(int16(0)), 2, 2},
	3:  {reflect.TypeOf(int32(0)), 4, 3},
	4:  {reflect.TypeOf(float32(0)), 4, 3},
	5:  {reflect.TypeOf(float64(0)), 8, 20},
	7:  {reflect.TypeOf(time.Time{}), 8, 20},
	8:  {reflect.TypeOf(""), 4, 8},
	11: {reflect.TypeOf(false), 2, 2},
	16: {reflect.TypeOf(int8(0)), 1, 16},
	17: {reflect.TypeOf(uint8(0)), 1, 16},
	18: {reflect.TypeOf(uint16(0)), 2, 2},
	19: {reflect.TypeOf(uint32(0)), 4, 3},
	20: {reflect.TypeOf(int64(0)), 8, 20},
	21: {reflect.TypeOf(uint64(0)), 8, 20},
	22: {reflect.TypeOf(int(0)), 4, 3},
	23: {reflect.TypeOf(uint(0)), 4, 3},
}

const maxArrayElements = 4096

func decodeSafeArray(b []byte, vt uint16, units uint32) (interface{}, int, bool, error) {
	bad := errors.New("invalid wire SAFEARRAY")
	le := binary.LittleEndian
	if len(b) < 28 {
		return nil, 0, false, bad
	}
	if le.Uint32(b[24:]) == 0 {
		if units != 4 {
			return nil, 0, false, bad
		}
		return nil, 28, false, nil
	}
	if len(b) < 56 {
		return nil, 0, false, bad
	}
	dims := le.Uint16(b[32:])
	if dims == 0 || uint32(dims) != le.Uint32(b[28:]) {
		return nil, 0, false, bad
	}
	element, ok := arrayElements[vt]
	if !ok || dims != 1 {
		return skipVariant(b, units)
	}
	flags := le.Uint16(b[34:])
	count := le.Uint32(b[48:])
	if len(b) < 68 || le.Uint32(b[36:]) != element.width || le.Uint32(b[44:]) != element.arm ||
		(flags&0x80 != 0 && le.Uint16(b[42:]) != vt) ||
		le.Uint32(b[52:]) == 0 || count != le.Uint32(b[56:]) || count != le.Uint32(b[64:]) {
		return nil, 0, false, bad
	}
	if count > maxArrayElements {
		return skipVariant(b, units)
	}
	i := 68
	if vt != 8 {
		i = alignOffset(i, int(element.width))
	}
	if i > len(b) || uint64(count)*uint64(element.width) > uint64(len(b)-i) {
		return nil, 0, false, bad
	}
	values := reflect.MakeSlice(reflect.SliceOf(element.typ), int(count), int(count))
	var conversionFailed bool
	if vt == 8 {
		markers := b[i : i+4*int(count)]
		i += len(markers)
		for j := 0; j < int(count); j++ {
			if le.Uint32(markers[j*4:]) == 0 {
				continue
			}
			i = alignOffset(i, 4)
			if i > len(b) {
				return nil, 0, false, bad
			}
			value, n, ok, err := decodeBSTR(b[i:])
			if err != nil {
				return nil, 0, false, err
			}
			conversionFailed = conversionFailed || !ok
			values.Index(j).SetString(value)
			i += n
		}
	} else {
		for j := 0; j < int(count); j++ {
			end := i + int(element.width)
			value, ok := scalarValue(vt, b[i:end])
			conversionFailed = conversionFailed || !ok
			if ok {
				values.Index(j).Set(reflect.ValueOf(value))
			}
			i = end
		}
	}
	if uint32(alignOffset(i, 8)/8) != units {
		return nil, 0, false, bad
	}
	if conversionFailed {
		return nil, i, false, nil
	}
	return values.Interface(), i, true, nil
}

func encodeSafeArray(values reflect.Value) ([]byte, error) {
	var vt uint16
	var element arrayElement
	for v, e := range arrayElements {
		if values.Type().Elem() == e.typ {
			vt, element = v, e
			break
		}
	}
	n := values.Len()
	if vt == 0 || n == 0 || n > maxArrayElements {
		return nil, errors.New("unsupported SAFEARRAY element type or length")
	}
	le := binary.LittleEndian
	b := make([]byte, 24)
	le.PutUint16(b[8:], vt|0x2000)
	le.PutUint32(b[16:], 0x2000)
	le.PutUint32(b[20:], 0x20000)
	flags := uint32(0x80)
	if vt == 8 {
		flags |= 0x100
	}
	b = append(b, u32s(1, 1, 1|flags<<16, element.width, uint32(vt)<<16,
		element.arm, uint32(n), 0x20004, uint32(n), 0, uint32(n))...)
	if vt == 8 {
		for j := 0; j < n; j++ {
			b = le.AppendUint32(b, 0x20008+4*uint32(j))
		}
	} else {
		b = pad(b, int(element.width))
	}
	for j := 0; j < n; j++ {
		e, err := encodeVariant(values.Index(j).Interface())
		if err != nil {
			return nil, err
		}
		switch {
		case vt == 8:
			b = append(pad(b, 4), e[24:]...)
		case element.width == 8:
			b = append(b, e[24:]...)
		default:
			b = append(b, e[20:]...)
		}
		if len(b) > 3500 {
			return nil, errors.New("SAFEARRAY exceeds the unfragmented write limit")
		}
	}
	le.PutUint32(b, uint32(alignOffset(len(b), 8)/8))
	return b, nil
}
