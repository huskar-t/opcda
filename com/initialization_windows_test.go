package com

import (
	"fmt"
	"syscall"
	"testing"
	"unsafe"

	"github.com/stretchr/testify/require"
	"golang.org/x/sys/windows"
)

func TestCOMInitializationAcrossThreads(t *testing.T) {
	const notInitialized = syscall.Errno(0x800401f0)
	var owner uint32
	var first, second error
	runOnWindowsThread(t, func() {
		owner = windows.GetCurrentThreadId()
		first, second = Initialize(), Initialize()
	})
	require.NoError(t, first)
	require.NoError(t, second)
	otherConfig := DefaultInitConfig()
	otherConfig.AuthLevel = RPC_C_AUTHN_LEVEL_NONE
	require.ErrorIs(t, InitializeWithConfig(otherConfig), syscall.Errno(0x80010119))
	// The initializing thread has exited. These are fresh OS threads, without
	// thread-local COM initialization.
	for _, remaining := range []int{2, 1, 0} {
		var threadID uint32
		var apartment int32
		var err error
		runOnWindowsThread(t, func() {
			threadID = windows.GetCurrentThreadId()
			if remaining < 2 {
				Uninitialize()
			}
			apartment, err = currentCOMApartment()
		})
		if remaining == 2 {
			require.NotEqual(t, owner, threadID)
		}
		if remaining > 0 {
			require.NoError(t, err, "COM must remain available with %d active initializations", remaining)
			require.EqualValues(t, 1, apartment) // APTTYPE_MTA
		} else {
			require.ErrorIs(t, err, notInitialized)
		}
	}
}

func TestLegacyMTAOnAnotherThread(t *testing.T) {
	want := syscall.Errno(0x800401f0) // CO_E_NOTINITIALIZED
	release, err := retainLegacyMTA()
	require.NoError(t, err)

	var apartment int32
	runOnWindowsThread(t, func() { apartment, err = currentCOMApartment() })
	release()
	require.NoError(t, err)
	require.EqualValues(t, 1, apartment) // APTTYPE_MTA

	runOnWindowsThread(t, func() { _, err = currentCOMApartment() })
	require.ErrorIs(t, err, want)
}

func currentCOMApartment() (int32, error) {
	proc := modOle32.NewProc("CoGetApartmentType")
	var apartment, qualifier int32
	result, _, _ := proc.Call(uintptr(unsafe.Pointer(&apartment)), uintptr(unsafe.Pointer(&qualifier)))
	return apartment, hresultError(result)
}

func runOnWindowsThread(t *testing.T, operation func()) {
	t.Helper()
	start := syscall.NewCallback(func(_ uintptr) uintptr {
		operation()
		return 0
	})
	thread, _, err := procCreateThread.Call(0, 0, start, 0, 0, 0)
	if thread == 0 {
		t.Fatal(fmt.Errorf("create test thread: %w", err))
	}
	t.Cleanup(func() { windows.CloseHandle(windows.Handle(thread)) })
	result, err := windows.WaitForSingleObject(windows.Handle(thread), 10000)
	require.NoError(t, err)
	require.EqualValues(t, windows.WAIT_OBJECT_0, result)
}
