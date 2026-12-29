package com

import (
	"fmt"
	"math"
	"time"
	"unsafe"
)

func (v *VARIANT) Clear() error {
	return VariantClear(v)
}

func (v *VARIANT) IsArray() bool {
	return v.VT&VT_ARRAY == VT_ARRAY
}

// Value converts the VARIANT to a Go value. It panics on an invalid array or
// date and returns nil for an unsupported scalar. Use ValueWithError to handle
// conversion failures.
func (v *VARIANT) Value() interface{} {
	value, err := v.ValueWithError()
	if err != nil {
		if _, unsupported := err.(unsupportedVariantTypeError); unsupported {
			return nil
		}
		panic(err)
	}
	return value
}

// ValueWithError converts the VARIANT to a Go value without taking ownership
// of the native value.
func (v *VARIANT) ValueWithError() (interface{}, error) {
	if v.IsArray() {
		if v.VT&VT_BYREF != 0 {
			return nil, fmt.Errorf("by-reference SAFEARRAY is unsupported")
		}
		safeArray := (*SafeArray)(unsafe.Pointer(uintptr(v.Val)))
		return safeArray.ToValueArray()
	}
	switch v.VT {
	case VT_EMPTY, VT_NULL:
		return nil, nil
	case VT_I1:
		return int8(v.Val), nil
	case VT_UI1:
		return uint8(v.Val), nil
	case VT_I2:
		return int16(v.Val), nil
	case VT_UI2:
		return uint16(v.Val), nil
	case VT_I4:
		return int32(v.Val), nil
	case VT_UI4:
		return uint32(v.Val), nil
	case VT_I8:
		return v.Val, nil
	case VT_UI8:
		return uint64(v.Val), nil
	case VT_INT:
		return int(int32(v.Val)), nil
	case VT_UINT:
		return uint(uint32(v.Val)), nil
	case VT_R4:
		return math.Float32frombits(uint32(v.Val)), nil
	case VT_R8:
		return math.Float64frombits(uint64(v.Val)), nil
	case VT_BSTR:
		return bstrString(*(**uint16)(unsafe.Pointer(&v.Val))), nil
	case VT_DATE:
		return GetVariantDate(uint64(v.Val))
	case VT_BOOL:
		return (v.Val & 0xffff) != 0, nil
	default:
		return nil, unsupportedVariantTypeError(v.VT)
	}
}

type unsupportedVariantTypeError VT

func (e unsupportedVariantTypeError) Error() string {
	return fmt.Sprintf("unsupported VARIANT type %#x", uint16(e))
}

type VariantWrapper struct {
	Variant *VARIANT
}

func NewVariant(value interface{}) (*VariantWrapper, error) {
	v := new(VARIANT)
	if err := setVariant(v, value); err != nil {
		return nil, err
	}
	return &VariantWrapper{Variant: v}, nil
}

// SetValue replaces this wrapper's owned VARIANT. On conversion failure the
// previous value is retained.
func (vw *VariantWrapper) SetValue(value interface{}) error {
	v := VARIANT{}
	if err := setVariant(&v, value); err != nil {
		return err
	}
	if err := vw.Clear(); err != nil {
		_ = v.Clear()
		return err
	}
	if vw.Variant == nil {
		vw.Variant = new(VARIANT)
	}
	*vw.Variant = v
	return nil
}

func setVariant(v *VARIANT, value interface{}) error {
	switch x := value.(type) {
	case int8:
		v.VT, v.Val = VT_I1, int64(x)
	case uint8:
		v.VT, v.Val = VT_UI1, int64(x)
	case int16:
		v.VT, v.Val = VT_I2, int64(x)
	case uint16:
		v.VT, v.Val = VT_UI2, int64(x)
	case int32:
		v.VT, v.Val = VT_I4, int64(x)
	case uint32:
		v.VT, v.Val = VT_UI4, int64(x)
	case int64:
		v.VT, v.Val = VT_I8, x
	case uint64:
		v.VT, v.Val = VT_UI8, int64(x)
	case int:
		n, err := toInt32(x)
		if err != nil {
			return err
		}
		v.VT, v.Val = VT_INT, int64(n)
	case uint:
		n, err := toUint32(x)
		if err != nil {
			return err
		}
		v.VT, v.Val = VT_UINT, int64(n)
	case float32:
		v.VT, v.Val = VT_R4, int64(math.Float32bits(x))
	case float64:
		v.VT, v.Val = VT_R8, int64(math.Float64bits(x))
	case string:
		ptr := SysAllocStringLen(x)
		if ptr == nil {
			return fmt.Errorf("allocate BSTR")
		}
		v.VT, v.Val = VT_BSTR, int64(uintptr(unsafe.Pointer(ptr)))
	case time.Time:
		n, err := toVariantDate(x)
		if err != nil {
			return err
		}
		v.VT, v.Val = VT_DATE, int64(n)
	case bool:
		n, _ := toVariantBool(x)
		v.VT, v.Val = VT_BOOL, int64(n)
	case []int8:
		return writeArray(v, VT_I1, x, identity[int8])
	case []uint8:
		return writeArray(v, VT_UI1, x, identity[uint8])
	case []int16:
		return writeArray(v, VT_I2, x, identity[int16])
	case []uint16:
		return writeArray(v, VT_UI2, x, identity[uint16])
	case []int32:
		return writeArray(v, VT_I4, x, identity[int32])
	case []uint32:
		return writeArray(v, VT_UI4, x, identity[uint32])
	case []int64:
		return writeArray(v, VT_I8, x, identity[int64])
	case []uint64:
		return writeArray(v, VT_UI8, x, identity[uint64])
	case []int:
		return writeArray(v, VT_INT, x, toInt32)
	case []uint:
		return writeArray(v, VT_UINT, x, toUint32)
	case []float32:
		return writeArray(v, VT_R4, x, identity[float32])
	case []float64:
		return writeArray(v, VT_R8, x, identity[float64])
	case []time.Time:
		return writeArray(v, VT_DATE, x, toVariantDate)
	case []bool:
		return writeArray(v, VT_BOOL, x, toVariantBool)
	case []string:
		return buildArray(v, VT_BSTR, x, putArrayString)
	default:
		return fmt.Errorf("unsupported type: %T", x)
	}
	return nil
}

func toInt32(value int) (int32, error) {
	if int(int32(value)) != value {
		return 0, fmt.Errorf("%d is outside the range of a COM INT", value)
	}
	return int32(value), nil
}

func toUint32(value uint) (uint32, error) {
	if uint(uint32(value)) != value {
		return 0, fmt.Errorf("%d is outside the range of a COM UINT", value)
	}
	return uint32(value), nil
}

func toVariantDate(value time.Time) (uint64, error) {
	value = value.UTC()
	if year := value.Year(); year < 100 || year > 9999 {
		return 0, fmt.Errorf("year %d is outside the range of a COM DATE", year)
	}
	return TimeToVariantDate(value)
}

func toVariantBool(value bool) (int16, error) {
	if value {
		return -1, nil
	}
	return 0, nil
}

func writeArray[T, N any](v *VARIANT, vt VT, values []T, convert func(T) (N, error)) error {
	return buildArray(v, vt, values, func(array *SafeArray, i int32, value T) error {
		native, err := convert(value)
		if err != nil {
			return err
		}
		return putArrayElement(array, i, unsafe.Pointer(&native))
	})
}

func putArrayString(array *SafeArray, i int32, value string) error {
	ptr := SysAllocStringLen(value)
	if ptr == nil {
		return fmt.Errorf("allocate BSTR")
	}
	defer SysFreeString(ptr) // SafeArrayPutElement makes its own copy.
	return putArrayElement(array, i, unsafe.Pointer(ptr))
}

func buildArray[T any](v *VARIANT, vt VT, values []T, put func(*SafeArray, int32, T) error) error {
	if uint64(len(values)) > math.MaxInt32 {
		return fmt.Errorf("too many SAFEARRAY elements: %d", len(values))
	}
	array, err := safeArrayCreateVector(vt, 0, uint32(len(values)))
	if err != nil {
		return err
	}
	candidate := VARIANT{VT: VT_ARRAY | vt, Val: int64(uintptr(unsafe.Pointer(array)))}
	for i, value := range values {
		if err := put(array, int32(i), value); err != nil {
			_ = candidate.Clear()
			return fmt.Errorf("write SAFEARRAY element %d: %w", i, err)
		}
	}
	*v = candidate
	return nil
}

func (vw *VariantWrapper) Clear() error {
	if vw.Variant == nil {
		return nil
	}
	return vw.Variant.Clear()
}
