package com

import (
	"syscall"
	"testing"
	"time"
	"unsafe"

	"github.com/stretchr/testify/require"
)

func TestVariantDistinguishesUnsupportedScalarsFromEmpty(t *testing.T) {
	for _, vt := range []VT{VT_EMPTY, VT_NULL} {
		v := VARIANT{VT: vt}
		value, err := v.ValueWithError()
		require.NoError(t, err)
		require.Nil(t, value)
		require.Nil(t, v.Value())
	}
	for _, vt := range []VT{VT_CY, VT_DECIMAL, VT_BYREF | VT_I4} {
		v := VARIANT{VT: vt}
		value, err := v.ValueWithError()
		require.Error(t, err, "VARTYPE %#x", vt)
		require.Nil(t, value)
		require.Nil(t, v.Value(), "Value preserves its legacy behavior")
	}
}

func TestVariantDatesUseUTC(t *testing.T) {
	input := time.Date(2026, time.January, 1, 3, 4, 5, 0, time.FixedZone("UTC+8", 8*60*60))
	want := time.Date(2025, time.December, 31, 19, 4, 5, 0, time.UTC)

	t.Run("encoder", func(t *testing.T) {
		raw, err := TimeToVariantDate(input)
		require.NoError(t, err)
		decoded, err := GetVariantDate(raw)
		require.NoError(t, err)
		require.Equal(t, want, decoded)
	})

	for _, tc := range []struct {
		name  string
		input interface{}
		want  interface{}
	}{
		{"scalar", input, want},
		{"array", []time.Time{input, want}, []time.Time{want, want}},
		{"minimum year", time.Date(99, time.December, 31, 23, 0, 0, 0, time.FixedZone("UTC-2", -2*60*60)), time.Date(100, time.January, 1, 1, 0, 0, 0, time.UTC)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wrapper, err := NewVariant(tc.input)
			require.NoError(t, err)
			defer wrapper.Clear()
			decoded, err := wrapper.Variant.ValueWithError()
			require.NoError(t, err)
			require.Equal(t, tc.want, decoded)
		})
	}
}

func TestSyncReadPreservesBatchOnConversionFailure(t *testing.T) {
	states, statuses := allocateReadResults[TagOPCITEMSTATE](t)
	*states = [4]TagOPCITEMSTATE{
		{HClient: 1, WQuality: 192, VDataValue: VARIANT{VT: VT_I4, Val: 42}},
		{VDataValue: multidimensionalVariant(t)},
		{},
		{HClient: 4, WQuality: 192, VDataValue: VARIANT{VT: VT_I4, Val: 17}},
	}
	vt := &IOPCSyncIOVtbl{Read: syscall.NewCallback(func(_, _, _, _, valuesOut, errorsOut uintptr) uintptr {
		*(**[4]TagOPCITEMSTATE)(unsafe.Pointer(valuesOut)) = states
		*(**[4]int32)(unsafe.Pointer(errorsOut)) = statuses
		return 1 // S_FALSE
	})}
	syncIO := &IOPCSyncIO{IUnknown: &IUnknown{LpVtbl: (*[1024]uintptr)(unsafe.Pointer(vt))}}
	values, results, err := syncIO.Read(1, []uint32{1, 2, 3, 4})
	require.NoError(t, err)
	require.Len(t, values, 4)
	require.Equal(t, int32(42), values[0].Value)
	require.Equal(t, uint16(192), values[0].Quality)
	require.Nil(t, values[1])
	require.Nil(t, values[2])
	require.Equal(t, int32(17), values[3].Value)
	require.Equal(t, int32(4), values[3].ClientHandle)
	require.Equal(t, []int32{0, -2147352571, -2147024809, 1}, results)
}

func TestSyncReadRejectsMissingResults(t *testing.T) {
	vt := &IOPCSyncIOVtbl{Read: syscall.NewCallback(func(_, _, _, _, _, _ uintptr) uintptr {
		return S_OK
	})}
	syncIO := &IOPCSyncIO{IUnknown: &IUnknown{LpVtbl: (*[1024]uintptr)(unsafe.Pointer(vt))}}
	values, statuses, err := syncIO.Read(1, []uint32{1})
	require.Error(t, err)
	require.Nil(t, values)
	require.Nil(t, statuses)
}

func TestGetItemPropertiesPreservesBatchOnConversionFailure(t *testing.T) {
	values, statuses := allocateReadResults[VARIANT](t)
	*values = [4]VARIANT{{VT: VT_I4, Val: 42}, multidimensionalVariant(t), {}, {VT: VT_I4, Val: 17}}
	vt := &IOPCItemPropertiesVtbl{GetItemProperties: syscall.NewCallback(func(_, _, _, _, valuesOut, errorsOut uintptr) uintptr {
		*(**[4]VARIANT)(unsafe.Pointer(valuesOut)) = values
		*(**[4]int32)(unsafe.Pointer(errorsOut)) = statuses
		return 1 // S_FALSE
	})}
	properties := &IOPCItemProperties{IUnknown: &IUnknown{LpVtbl: (*[1024]uintptr)(unsafe.Pointer(vt))}}
	data, results, err := properties.GetItemProperties("tag", []uint32{1, 2, 3, 4})
	require.NoError(t, err)
	require.Equal(t, []interface{}{int32(42), nil, nil, int32(17)}, data)
	require.Equal(t, []int32{0, -2147352571, -2147024809, 1}, results)
}

func allocateReadResults[T any](t *testing.T) (*[4]T, *[4]int32) {
	t.Helper()
	alloc := modOle32.NewProc("CoTaskMemAlloc")
	values, _, _ := alloc.Call(unsafe.Sizeof([4]T{}))
	require.NotZero(t, values)
	status, _, _ := alloc.Call(unsafe.Sizeof([4]int32{}))
	if status == 0 {
		CoTaskMemFree(unsafe.Pointer(values))
		t.Fatal("allocate item statuses")
	}
	statuses := (*[4]int32)(unsafe.Pointer(status))
	*statuses = [4]int32{0, 0, -2147024809, 1} // E_INVALIDARG for the third item.
	return (*[4]T)(unsafe.Pointer(values)), statuses
}

func multidimensionalVariant(t *testing.T) VARIANT {
	t.Helper()
	bounds := [...]SafeArrayBound{{Elements: 1}, {Elements: 1}}
	create := modOleaut32.NewProc("SafeArrayCreate")
	array, _, _ := create.Call(uintptr(VT_I4), 2, uintptr(unsafe.Pointer(&bounds[0])))
	require.NotZero(t, array)
	return VARIANT{VT: VT_ARRAY | VT_I4, Val: int64(array)}
}
