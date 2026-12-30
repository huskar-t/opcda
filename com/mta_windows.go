package com

import (
	"errors"
	"fmt"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	procCoIncrementMTAUsage = modOle32.NewProc("CoIncrementMTAUsage")
	procCoDecrementMTAUsage = modOle32.NewProc("CoDecrementMTAUsage")
	procCreateThread        = windows.NewLazySystemDLL("kernel32.dll").NewProc("CreateThread")
)

func retainMTA() (func(), error) {
	if procCoIncrementMTAUsage.Find() != nil || procCoDecrementMTAUsage.Find() != nil {
		return retainLegacyMTA()
	}

	var cookie uintptr
	result, _, _ := procCoIncrementMTAUsage.Call(uintptr(unsafe.Pointer(&cookie)))
	if err := hresultError(result); err != nil {
		return nil, fmt.Errorf("call CoIncrementMTAUsage: %w", err)
	}
	return func() { procCoDecrementMTAUsage.Call(cookie) }, nil
}

type legacyMTARequest struct {
	ready chan error
	stop  chan struct{}
}

// Windows versions without the usage-cookie API need a live MTA member.
// A Windows-created thread owns that membership for the library.
var legacyMTARequests = make(chan legacyMTARequest, 1)

var legacyMTAThread = syscall.NewCallback(func(_ uintptr) uintptr {
	request := <-legacyMTARequests
	err := windows.CoInitializeEx(0, windows.COINIT_MULTITHREADED)
	if err != nil && !errors.Is(err, syscall.Errno(1)) {
		request.ready <- fmt.Errorf("call CoInitializeEx: %w", err)
		return 0
	}
	request.ready <- nil
	<-request.stop
	windows.CoUninitialize()
	return 0
})

func retainLegacyMTA() (func(), error) {
	request := legacyMTARequest{ready: make(chan error), stop: make(chan struct{})}
	legacyMTARequests <- request
	thread, _, err := procCreateThread.Call(0, 0, legacyMTAThread, 0, 0, 0)
	if thread == 0 {
		<-legacyMTARequests
		return nil, fmt.Errorf("create COM initialization thread: %w", err)
	}
	handle := windows.Handle(thread)
	finish := func() {
		windows.WaitForSingleObject(handle, windows.INFINITE)
		windows.CloseHandle(handle)
	}
	if err := <-request.ready; err != nil {
		finish()
		return nil, err
	}
	return func() {
		close(request.stop)
		finish()
	}, nil
}
