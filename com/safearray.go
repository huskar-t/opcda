package com

import (
	"fmt"
	"math"
	"unsafe"
)

type SafeArray struct {
	Dimensions   uint16
	FeaturesFlag uint16
	ElementsSize uint32
	LocksAmount  uint32
	Data         uint32
	Bounds       [16]byte
}

type SafeArrayBound struct {
	Elements   uint32
	LowerBound int32
}

// ToValueArray converts a one-dimensional SAFEARRAY to a Go slice.
// Elements are returned starting at the array's lower bound.
func (s *SafeArray) ToValueArray() (interface{}, error) {
	if s == nil {
		return nil, fmt.Errorf("nil SAFEARRAY")
	}
	if s.Dimensions != 1 {
		return nil, fmt.Errorf("unsupported SAFEARRAY dimensions: %d", s.Dimensions)
	}
	lower, upper, err := s.bounds(1)
	if err != nil {
		return nil, err
	}
	n, err := arrayLength(lower, upper)
	if err != nil {
		return nil, err
	}
	vt, err := safeArrayGetVarType(s)
	if err != nil {
		return nil, err
	}

	switch VT(vt) {
	case VT_BOOL:
		return readArray(s, lower, n, func(v int16) (bool, error) { return v != 0, nil })
	case VT_I1:
		return readArray(s, lower, n, identity[int8])
	case VT_I2:
		return readArray(s, lower, n, identity[int16])
	case VT_I4:
		return readArray(s, lower, n, identity[int32])
	case VT_I8:
		return readArray(s, lower, n, identity[int64])
	case VT_UI1:
		return readArray(s, lower, n, identity[uint8])
	case VT_UI2:
		return readArray(s, lower, n, identity[uint16])
	case VT_UI4:
		return readArray(s, lower, n, identity[uint32])
	case VT_UI8:
		return readArray(s, lower, n, identity[uint64])
	case VT_INT:
		return readArray(s, lower, n, func(v int32) (int, error) { return int(v), nil })
	case VT_UINT:
		return readArray(s, lower, n, func(v uint32) (uint, error) { return uint(v), nil })
	case VT_R4:
		return readArray(s, lower, n, identity[float32])
	case VT_R8:
		return readArray(s, lower, n, identity[float64])
	case VT_BSTR:
		return readArray(s, lower, n, func(v *uint16) (string, error) {
			defer SysFreeString(v)
			return bstrString(v), nil
		})
	case VT_DATE:
		return readArray(s, lower, n, GetVariantDate)
	default:
		return nil, fmt.Errorf("unknown SAFEARRAY value type %x", vt)
	}
}

func identity[T any](value T) (T, error) { return value, nil }

func readArray[N, T any](s *SafeArray, lower, n int32, convert func(N) (T, error)) ([]T, error) {
	values := make([]T, n)
	for i := range values {
		var native N
		if err := safeArrayGetElement(s, lower+int32(i), unsafe.Pointer(&native)); err != nil {
			return nil, fmt.Errorf("read SAFEARRAY element %d: %w", i, err)
		}
		value, err := convert(native)
		if err != nil {
			return nil, fmt.Errorf("convert SAFEARRAY element %d: %w", i, err)
		}
		values[i] = value
	}
	return values, nil
}

func (s *SafeArray) bounds(index uint32) (lower, upper int32, err error) {
	lower, err = safeArrayGetLBound(s, index)
	if err != nil {
		return
	}
	upper, err = safeArrayGetUBound(s, index)
	return
}

func arrayLength(lower, upper int32) (int32, error) {
	n := int64(upper) - int64(lower) + 1
	if n < 0 || n > math.MaxInt32 {
		return 0, fmt.Errorf("unsupported SAFEARRAY bounds %d to %d", lower, upper)
	}
	return int32(n), nil
}

func (s *SafeArray) TotalElements(index uint32) (int32, error) {
	if s == nil {
		return 0, fmt.Errorf("nil SAFEARRAY")
	}
	if index < 1 {
		index = 1
	}
	lower, upper, err := s.bounds(index)
	if err != nil {
		return 0, err
	}
	return arrayLength(lower, upper)
}
