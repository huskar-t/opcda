package com

import (
	"fmt"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var IID_IOPCSyncIO = windows.GUID{
	Data1: 0x39c13a52,
	Data2: 0x011e,
	Data3: 0x11d0,
	Data4: [8]byte{0x96, 0x75, 0x00, 0x20, 0xaf, 0xd8, 0xad, 0xb3},
}

type IOPCSyncIOVtbl struct {
	IUnknownVtbl
	Read  uintptr
	Write uintptr
}

type IOPCSyncIO struct {
	*IUnknown
}

func (sl *IOPCSyncIO) Vtbl() *IOPCSyncIOVtbl {
	return (*IOPCSyncIOVtbl)(unsafe.Pointer(sl.IUnknown.LpVtbl))
}

type OPCDATASOURCE int32

type TagOPCITEMSTATE struct {
	HClient    uint32
	FTimestamp windows.Filetime
	WQuality   uint16
	WReserved  uint16
	VDataValue VARIANT
}

type ItemState struct {
	Value        interface{}
	Quality      uint16
	Timestamp    time.Time
	ClientHandle int32
}

// Read reports value conversion failures as DISP_E_TYPEMISMATCH for the
// affected items.
func (sl *IOPCSyncIO) Read(source OPCDATASOURCE, serverHandles []uint32) ([]*ItemState, []int32, error) {
	if len(serverHandles) == 0 {
		return nil, nil, syscall.Errno(windows.E_INVALIDARG)
	}
	pErrors := newCOMOutput[unsafe.Pointer]()
	pValues := newCOMOutput[unsafe.Pointer]()
	count := len(serverHandles)
	r0, _, _ := syscall.SyscallN(
		sl.Vtbl().Read,
		uintptr(unsafe.Pointer(sl.IUnknown)),
		uintptr(source),
		uintptr(count),
		uintptr(unsafe.Pointer(&serverHandles[0])),
		uintptr(unsafe.Pointer(pValues)),
		uintptr(unsafe.Pointer(pErrors)),
	)
	if int32(r0) < 0 {
		return nil, nil, syscall.Errno(r0)
	}
	defer CoTaskMemFree(*pErrors)
	defer CoTaskMemFree(*pValues)
	if *pValues == nil {
		return nil, nil, fmt.Errorf("Read returned no item states")
	}
	states := unsafe.Slice((*TagOPCITEMSTATE)(*pValues), count)
	defer func() {
		for i := range states {
			_ = states[i].VDataValue.Clear()
		}
	}()
	if *pErrors == nil {
		return nil, nil, fmt.Errorf("Read returned no item statuses")
	}
	errors := make([]int32, count)
	returnValues := make([]*ItemState, count)
	statuses := unsafe.Slice((*int32)(*pErrors), count)
	for i, status := range statuses {
		errors[i] = status
		if status < 0 {
			continue
		}
		state := &states[i]
		value, err := state.VDataValue.ValueWithError()
		if err != nil {
			errors[i] = dispETypeMismatch
			continue
		}
		returnValues[i] = &ItemState{
			Value:        value,
			Quality:      state.WQuality,
			Timestamp:    time.Unix(0, state.FTimestamp.Nanoseconds()),
			ClientHandle: int32(state.HClient),
		}
	}
	return returnValues, errors, nil
}

func (sl *IOPCSyncIO) Write(serverHandles []uint32, values []VARIANT) ([]int32, error) {
	if len(serverHandles) == 0 || len(serverHandles) != len(values) {
		return nil, syscall.Errno(windows.E_INVALIDARG)
	}
	var pErrors unsafe.Pointer
	count := len(serverHandles)
	r0, _, _ := syscall.SyscallN(
		sl.Vtbl().Write,
		uintptr(unsafe.Pointer(sl.IUnknown)),
		uintptr(count),
		uintptr(unsafe.Pointer(&serverHandles[0])),
		uintptr(unsafe.Pointer(&values[0])),
		uintptr(unsafe.Pointer(&pErrors)),
	)
	if int32(r0) < 0 {
		return nil, syscall.Errno(r0)
	}
	defer func() {
		CoTaskMemFree(pErrors)
	}()
	errors := make([]int32, count)
	for i := 0; i < count; i++ {
		errNo := *(*int32)(unsafe.Pointer(uintptr(pErrors) + uintptr(i)*4))
		errors[i] = int32(errNo)
	}
	return errors, nil
}
