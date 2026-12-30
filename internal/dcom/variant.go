package dcom

import (
	"encoding/binary"
	"errors"
	"math"
	"reflect"
	"time"
	"unicode/utf16"
)

func alignOffset(off, alignment int) int { return (off + alignment - 1) &^ (alignment - 1) }

// decodeVariant reads the MS-OAUT user-marshaled form at an eight-byte
// boundary. The caller aligns the next field independently.
func decodeVariant(b []byte) (value interface{}, consumed int, convertible bool, err error) {
	bad := errors.New("invalid wire VARIANT")
	if len(b) < 20 {
		return nil, 0, false, bad
	}
	le := binary.LittleEndian
	units := le.Uint32(b)
	vt := le.Uint16(b[8:])
	disc := uint32(vt)
	if vt&0x2000 != 0 {
		disc &= 0x6000
	}
	if le.Uint32(b[16:]) != disc || units < 3 || uint64(units)*8 > uint64(len(b))+7 {
		return nil, 0, false, bad
	}
	if vt&0x6000 == 0x2000 {
		return decodeSafeArray(b, vt&^0x2000, units)
	}
	n, start := 0, 20
	switch vt {
	case 0, 1: // VT_EMPTY, VT_NULL
	case 16, 17:
		n = 1
	case 2, 11, 18:
		n = 2
	case 3, 4, 10, 19, 22, 23:
		n = 4
	case 5, 6, 7, 20, 21:
		start, n = 24, 8
	case 14:
		n = 16
	case 8: // VT_BSTR
		if len(b) < 24 {
			return nil, 0, false, bad
		}
		value, n, ok, err := decodeBSTR(b[24:])
		end := 24 + n
		if err != nil || uint32(alignOffset(end, 8)/8) != units {
			return nil, 0, false, bad
		}
		return value, end, ok, nil
	default:
		return skipVariant(b, units)
	}

	end := start + n
	if end > len(b) || uint32(alignOffset(end, 8)/8) != units {
		return nil, 0, false, bad
	}
	value, ok := scalarValue(vt, b[start:end])
	return value, end, ok, nil
}

func skipVariant(b []byte, units uint32) (interface{}, int, bool, error) {
	// Rounded lengths locate the next variant, which always starts on
	// an eight-byte boundary. Only the final variant may omit padding.
	end := uint64(units) * 8
	if end > uint64(len(b)) {
		end = uint64(len(b))
	}
	return nil, int(end), false, nil
}

func decodeBSTR(b []byte) (string, int, bool, error) {
	bad := errors.New("invalid wire BSTR")
	le := binary.LittleEndian
	if len(b) < 12 {
		return "", 0, false, bad
	}
	count, bytes, actual := le.Uint32(b), le.Uint32(b[4:]), le.Uint32(b[8:])
	if count != actual || uint64(count)*2 > uint64(len(b)-12) ||
		(bytes == 0xffffffff && count != 0) ||
		(bytes != 0xffffffff && (uint64(bytes)+1)/2 != uint64(count)) {
		return "", 0, false, bad
	}
	end := 12 + 2*int(count)
	if bytes != 0xffffffff && bytes%2 != 0 {
		return "", end, false, nil
	}
	u := make([]uint16, count)
	for i := range u {
		u[i] = le.Uint16(b[12+2*i:])
	}
	return string(utf16.Decode(u)), end, true, nil
}

func scalarValue(vt uint16, d []byte) (value interface{}, ok bool) {
	le := binary.LittleEndian
	switch vt {
	case 0, 1:
	case 2:
		value = int16(le.Uint16(d))
	case 3:
		value = int32(le.Uint32(d))
	case 4:
		value = math.Float32frombits(le.Uint32(d))
	case 5:
		value = math.Float64frombits(le.Uint64(d))
	case 7:
		return automationDate(math.Float64frombits(le.Uint64(d)))
	case 11:
		value = le.Uint16(d) != 0
	case 16:
		value = int8(d[0])
	case 17:
		value = d[0]
	case 18:
		value = le.Uint16(d)
	case 19:
		value = le.Uint32(d)
	case 20:
		value = int64(le.Uint64(d))
	case 21:
		value = le.Uint64(d)
	case 22:
		value = int(int32(le.Uint32(d)))
	case 23:
		value = uint(le.Uint32(d))
	default:
		return nil, false
	}
	return value, true
}

func automationDate(raw float64) (time.Time, bool) {
	if !(raw > -657435 && raw < 2958466) {
		return time.Time{}, false
	}
	const msPerDay = 86_400_000
	millis := int64(math.Round(raw * msPerDay))
	if millis < 0 {
		millis -= 2 * (millis % msPerDay)
	}
	date := time.UnixMilli(millis - 2_209_161_600_000).UTC()
	return date, date.Year() >= 100 && date.Year() <= 9999
}

func encodeVariant(value interface{}) ([]byte, error) {
	le := binary.LittleEndian
	b := make([]byte, 20)
	var vt uint16
	switch v := value.(type) {
	case nil:
	case bool:
		vt = 11
		var n uint16
		if v {
			n = 0xffff
		}
		b = le.AppendUint16(b, n)
	case int8:
		vt = 16
		b = append(b, byte(v))
	case uint8:
		vt = 17
		b = append(b, v)
	case int16:
		vt = 2
		b = le.AppendUint16(b, uint16(v))
	case uint16:
		vt = 18
		b = le.AppendUint16(b, v)
	case int32:
		vt = 3
		b = le.AppendUint32(b, uint32(v))
	case uint32:
		vt = 19
		b = le.AppendUint32(b, v)
	case int:
		if int64(v) < math.MinInt32 || int64(v) > math.MaxInt32 {
			return nil, errors.New("int exceeds VT_INT range")
		}
		vt = 22
		b = le.AppendUint32(b, uint32(v))
	case uint:
		if uint64(v) > math.MaxUint32 {
			return nil, errors.New("uint exceeds VT_UINT range")
		}
		vt = 23
		b = le.AppendUint32(b, uint32(v))
	case float32:
		vt = 4
		b = le.AppendUint32(b, math.Float32bits(v))
	case float64:
		vt = 5
		b = le.AppendUint64(pad(b, 8), math.Float64bits(v))
	case int64:
		vt = 20
		b = le.AppendUint64(pad(b, 8), uint64(v))
	case uint64:
		vt = 21
		b = le.AppendUint64(pad(b, 8), v)
	case string:
		if len(v) > 2048 {
			return nil, errors.New("BSTR is too large")
		}
		vt = 8
		u := utf16.Encode([]rune(v))
		n := uint32(len(u))
		b = append(b, u32s(0x20000, n, n*2, n)...)
		for _, x := range u {
			b = le.AppendUint16(b, x)
		}
	case time.Time:
		v = v.UTC()
		if v.Year() < 100 || v.Year() > 9999 {
			return nil, errors.New("time is outside the VT_DATE range")
		}
		const msPerDay = 86_400_000
		millis := v.UnixMilli() + 2_209_161_600_000
		if fraction := millis % msPerDay; millis < 0 && fraction != 0 {
			millis -= 2 * (msPerDay + fraction)
		}
		vt = 7
		b = le.AppendUint64(pad(b, 8), math.Float64bits(float64(millis)/msPerDay))
	default:
		rv := reflect.ValueOf(value)
		if rv.Kind() == reflect.Slice {
			return encodeSafeArray(rv)
		}
		return nil, errors.New("unsupported VARIANT value")
	}
	le.PutUint32(b, uint32(alignOffset(len(b), 8)/8))
	le.PutUint16(b[8:], vt)
	le.PutUint32(b[16:], uint32(vt))
	return b, nil
}
