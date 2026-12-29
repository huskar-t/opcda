package com

import (
	"runtime"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"github.com/stretchr/testify/require"
	"golang.org/x/sys/windows"
)

func TestInitializeOnAlreadyInitializedThread(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	require.NoError(t, windows.CoInitializeEx(0, windows.COINIT_MULTITHREADED))
	defer windows.CoUninitialize()
	require.NoError(t, Initialize())
	defer Uninitialize()
	require.NoError(t, Initialize())
	defer Uninitialize()
	config := DefaultInitConfig()
	config.AuthLevel = RPC_C_AUTHN_LEVEL_NONE
	require.ErrorIs(t, InitializeWithConfig(config), syscall.Errno(0x80010119))
}

func TestSafeArrayNonzeroLowerBound(t *testing.T) {
	for _, lower := range []int32{1, -3} {
		array, err := safeArrayCreateVector(VT_I4, lower, 2)
		require.NoError(t, err)
		require.NotNil(t, array)
		variant := &VARIANT{VT: VT_ARRAY | VT_I4, Val: int64(uintptr(unsafe.Pointer(array)))}
		defer variant.Clear()
		a, b := int32(12), int32(-5)
		require.NoError(t, putArrayElement(array, lower, unsafe.Pointer(&a)))
		require.NoError(t, putArrayElement(array, lower+1, unsafe.Pointer(&b)))
		result, err := array.ToValueArray()
		require.NoError(t, err)
		require.Equal(t, []int32{12, -5}, result)
	}
}

func TestSafeArrayRejectsMultipleDimensions(t *testing.T) {
	create := modOleaut32.NewProc("SafeArrayCreate")
	bounds := [...]SafeArrayBound{{Elements: 1}, {Elements: 1}}
	ptr, _, _ := create.Call(uintptr(VT_I4), 2, uintptr(unsafe.Pointer(&bounds[0])))
	require.NotZero(t, ptr)
	variant := &VARIANT{VT: VT_ARRAY | VT_I4, Val: int64(ptr)}
	defer variant.Clear()
	array := (*SafeArray)(unsafe.Pointer(ptr))
	_, err := array.ToValueArray()
	require.ErrorContains(t, err, "dimensions")
}

func TestVariantDateArrayRejectsInvalidDate(t *testing.T) {
	require.NotPanics(t, func() {
		variant, err := NewVariant([]time.Time{time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC)})
		if variant != nil {
			defer variant.Clear()
		}
		require.Error(t, err)
	})
}

func TestSetStateAcceptsRevisedUpdateRate(t *testing.T) {
	vt := &IOPCGroupStateMgtVtbl{SetState: syscall.NewCallback(func(_, requested, actual, _, _, _, _ uintptr) uintptr {
		if requested == 0 || *(*uint32)(unsafe.Pointer(requested)) != 25 {
			return 0x80070057
		}
		*(*uint32)(unsafe.Pointer(actual)) = 100
		return 0x0004000D
	})}
	group := &IOPCGroupStateMgt{IUnknown: &IUnknown{LpVtbl: (*[1024]uintptr)(unsafe.Pointer(vt))}}
	requested := uint32(25)
	rate, err := group.SetState(&requested, nil, nil, nil, nil, nil)
	require.NoError(t, err)
	require.EqualValues(t, 100, rate)
}

func TestWriteCOMRejectsInvalidBatches(t *testing.T) {
	syncIO, asyncIO := new(IOPCSyncIO), new(IOPCAsyncIO2)
	for _, handles := range [][]uint32{nil, {1, 2}} {
		require.NotPanics(t, func() {
			_, err := syncIO.Write(handles, nil)
			require.Error(t, err)
			_, _, err = asyncIO.Write(handles, nil, 1)
			require.Error(t, err)
		})
	}
}

func TestGetItemPropertiesPreservesPartialResults(t *testing.T) {
	const invalidProperty = uint32(0xc0040203)
	alloc := modOle32.NewProc("CoTaskMemAlloc")
	vt := &IOPCItemPropertiesVtbl{GetItemProperties: syscall.NewCallback(func(_, _, count, ids, valuesOut, errorsOut uintptr) uintptr {
		if count != 2 || *(*[2]uint32)(unsafe.Pointer(ids)) != [2]uint32{1, 9999} {
			return 0x80070057
		}
		values, _, _ := alloc.Call(2 * unsafe.Sizeof(VARIANT{}))
		status, _, _ := alloc.Call(2 * unsafe.Sizeof(int32(0)))
		if values == 0 || status == 0 {
			CoTaskMemFree(unsafe.Pointer(values))
			CoTaskMemFree(unsafe.Pointer(status))
			return 0x8007000e
		}
		*(*[2]VARIANT)(unsafe.Pointer(values)) = [2]VARIANT{{VT: VT_I4, Val: 42}, {}}
		*(*[2]uint32)(unsafe.Pointer(status)) = [2]uint32{0, invalidProperty}
		*(*uintptr)(unsafe.Pointer(valuesOut)) = values
		*(*uintptr)(unsafe.Pointer(errorsOut)) = status
		return 1 // S_FALSE
	})}
	properties := &IOPCItemProperties{IUnknown: &IUnknown{LpVtbl: (*[1024]uintptr)(unsafe.Pointer(vt))}}
	values, results, err := properties.GetItemProperties("tag", []uint32{1, 9999})
	require.NoError(t, err)
	require.Equal(t, []interface{}{int32(42), nil}, values)
	require.Len(t, results, 2)
	require.Zero(t, results[0])
	require.Equal(t, invalidProperty, uint32(results[1]))
}

func TestVariantStringArrayOwnsItsElements(t *testing.T) {
	wrapper, err := NewVariant([]string{"", "hello\x00world", "caf\u00e9 \U0001f680"})
	require.NoError(t, err)
	// VARIANT owns the copies in the array. A standalone VARIANT should be
	// sufficient to dispose of the array without retaining the wrapper.
	defer wrapper.Clear()
	require.Equal(t, []string{"", "hello\x00world", "caf\u00e9 \U0001f680"}, wrapper.Variant.Value())
}
func TestItemResultCopiesAndReleasesBlob(t *testing.T) {
	alloc := modOle32.NewProc("CoTaskMemAlloc")
	ptr, _, _ := alloc.Call(3)
	require.NotZero(t, ptr)
	blob := (*[3]byte)(unsafe.Pointer(ptr))
	*blob = [3]byte{1, 2, 3}
	result := TagOPCITEMRESULT{HServer: 7, DwBlobSize: 3, PBlob: &blob[0]}
	copied := result.cloneAndFreeBlob()
	require.Equal(t, uint32(7), copied.Server)
	require.Equal(t, []byte{1, 2, 3}, copied.Blob)
	require.Nil(t, result.PBlob)
	require.Zero(t, result.DwBlobSize)
}

func TestSafeArrayNativeIntRetainsSign(t *testing.T) {
	wrapper, err := NewVariant([]int{-7, 42})
	require.NoError(t, err)
	defer wrapper.Clear()
	require.Equal(t, []int{-7, 42}, wrapper.Variant.Value())
}
