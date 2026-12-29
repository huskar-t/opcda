package com

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"syscall"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	modOle32                    = windows.NewLazySystemDLL("ole32.dll")
	procCoCreateInstanceEx      = modOle32.NewProc("CoCreateInstanceEx")
	procCoInitializeSecurity    = modOle32.NewProc("CoInitializeSecurity")
	modOleaut32                 = windows.NewLazySystemDLL("oleaut32.dll")
	procVariantClear            = modOleaut32.NewProc("VariantClear")
	procVariantTimeToSystemTime = modOleaut32.NewProc("VariantTimeToSystemTime")
	procSystemTimeToVariantTime = modOleaut32.NewProc("SystemTimeToVariantTime")
	procSafeArrayGetVarType     = modOleaut32.NewProc("SafeArrayGetVartype")
	procSafeArrayGetLBound      = modOleaut32.NewProc("SafeArrayGetLBound")
	procSafeArrayGetUBound      = modOleaut32.NewProc("SafeArrayGetUBound")
	procSafeArrayGetElement     = modOleaut32.NewProc("SafeArrayGetElement")
	procSysAllocStringLen       = modOleaut32.NewProc("SysAllocStringLen")
	procSafeArrayCreateVector   = modOleaut32.NewProc("SafeArrayCreateVector")
	procSafeArrayPutElement     = modOleaut32.NewProc("SafeArrayPutElement")
	procSysFreeString           = modOleaut32.NewProc("SysFreeString")
	procSysStringLen            = modOleaut32.NewProc("SysStringLen")
)

// COM calls can reenter Go and grow the goroutine stack while native code
// holds an output address. Return a heap allocation with a stable address.
//
//go:noinline
func newCOMOutput[T any]() *T {
	return new(T)
}

func CoTaskMemFree(pv unsafe.Pointer) {
	if pv == nil {
		return
	}
	windows.CoTaskMemFree(pv)
}

type CLSCTX uint32

const (
	CLSCTX_LOCAL_SERVER  CLSCTX = 0x4
	CLSCTX_REMOTE_SERVER CLSCTX = 0x10
)

type COAUTHIDENTITY struct {
	User           *uint16
	UserLength     uint32
	Domain         *uint16
	DomainLength   uint32
	Password       *uint16
	PasswordLength uint32
	Flags          uint32
}

type COAUTHINFO struct {
	DwAuthnSvc           uint32
	DwAuthzSvc           uint32
	PwszServerPrincName  *uint16
	DwAuthnLevel         uint32
	DwImpersonationLevel uint32
	PAuthIdentityData    *COAUTHIDENTITY
	DwCapabilities       uint32
}

type COSERVERINFO struct {
	DwReserved1 uint32
	PwszName    *uint16
	PAuthInfo   *COAUTHINFO
	DwReserved2 uint32
}

type MULTI_QI struct {
	PIID *windows.GUID
	PItf *IUnknown
	Hr   int32 // long
}

// COM returns a 32-bit HRESULT. The high bits of a 64-bit return
// register can contain a sign extension and must not affect errors.Is.
// Preserve S_FALSE for callers that distinguish it from S_OK.
func hresultError(raw uintptr) error {
	if code := uint32(raw); code != 0 {
		return syscall.Errno(code)
	}
	return nil
}

func CoCreateInstanceEx(Clsid *windows.GUID, punkOuter *IUnknown, dwClsCtx CLSCTX, pServerInfo *COSERVERINFO, dwCount uint32, pResults *MULTI_QI) (ret error) {
	r0, _, _ := syscall.SyscallN(procCoCreateInstanceEx.Addr(), uintptr(unsafe.Pointer(Clsid)), uintptr(unsafe.Pointer(punkOuter)), uintptr(dwClsCtx), uintptr(unsafe.Pointer(pServerInfo)), uintptr(dwCount), uintptr(unsafe.Pointer(pResults)))
	return hresultError(r0)
}

func VariantClear(pvarg *VARIANT) (err error) {
	r0, _, _ := syscall.SyscallN(procVariantClear.Addr(), uintptr(unsafe.Pointer(pvarg)))
	if r0 != 0 {
		err = hresultError(r0)
	}
	return
}

func safeArrayGetVarType(safeArray *SafeArray) (varType uint16, err error) {
	r0, _, _ := syscall.SyscallN(procSafeArrayGetVarType.Addr(), uintptr(unsafe.Pointer(safeArray)), uintptr(unsafe.Pointer(&varType)))
	if r0 != 0 {
		err = hresultError(r0)
	}
	return
}

func safeArrayGetLBound(safeArray *SafeArray, dimension uint32) (lowerBound int32, err error) {
	r0, _, _ := syscall.SyscallN(
		procSafeArrayGetLBound.Addr(),
		uintptr(unsafe.Pointer(safeArray)),
		uintptr(dimension),
		uintptr(unsafe.Pointer(&lowerBound)),
	)
	if r0 != 0 {
		err = hresultError(r0)
	}
	return
}

func safeArrayGetUBound(safeArray *SafeArray, dimension uint32) (upperBound int32, err error) {
	r0, _, _ := syscall.SyscallN(
		procSafeArrayGetUBound.Addr(),
		uintptr(unsafe.Pointer(safeArray)),
		uintptr(dimension),
		uintptr(unsafe.Pointer(&upperBound)),
	)
	if r0 != 0 {
		err = hresultError(r0)
	}
	return
}

func safeArrayGetElement(safeArray *SafeArray, index int32, pv unsafe.Pointer) (err error) {
	r0, _, _ := syscall.SyscallN(
		procSafeArrayGetElement.Addr(),
		uintptr(unsafe.Pointer(safeArray)),
		uintptr(unsafe.Pointer(&index)),
		uintptr(pv))
	if int32(r0) < 0 {
		err = hresultError(r0)
	}
	return
}

func SysAllocStringLen(v string) *uint16 {
	u := utf16.Encode([]rune(v))
	var src *uint16
	if len(u) > 0 {
		src = &u[0]
	}
	ptr, _, _ := procSysAllocStringLen.Call(uintptr(unsafe.Pointer(src)), uintptr(len(u)))
	return (*uint16)(unsafe.Pointer(ptr))
}

func bstrString(v *uint16) string {
	if v == nil {
		return ""
	}
	n, _, _ := procSysStringLen.Call(uintptr(unsafe.Pointer(v)))
	return string(utf16.Decode(unsafe.Slice(v, uint32(n))))
}

func safeArrayCreateVector(variantType VT, lowerBound int32, length uint32) (*SafeArray, error) {
	ptr, _, _ := syscall.SyscallN(procSafeArrayCreateVector.Addr(), uintptr(variantType), uintptr(lowerBound), uintptr(length))
	if ptr == 0 {
		return nil, fmt.Errorf("allocate SAFEARRAY of type %#x and length %d", variantType, length)
	}
	return (*SafeArray)(unsafe.Pointer(ptr)), nil
}

func putArrayElement(array *SafeArray, index int32, element unsafe.Pointer) error {
	r0, _, _ := syscall.SyscallN(
		procSafeArrayPutElement.Addr(),
		uintptr(unsafe.Pointer(array)),
		uintptr(unsafe.Pointer(&index)),
		uintptr(element),
	)
	return hresultError(r0)
}

func SysFreeString(v *uint16) error {
	procSysFreeString.Call(uintptr(unsafe.Pointer(v)))
	return nil
}

func MakeCOMObjectEx(hostname string, serverLocation CLSCTX, requestedClass *windows.GUID, requestedInterface *windows.GUID) (*IUnknown, error) {
	reqInterface := MULTI_QI{
		PIID: requestedInterface,
		PItf: nil,
		Hr:   0,
	}
	var serverInfoPtr *COSERVERINFO = nil
	if serverLocation != CLSCTX_LOCAL_SERVER {
		serverInfoPtr = &COSERVERINFO{
			PwszName: windows.StringToUTF16Ptr(hostname),
		}
	}
	err := CoCreateInstanceEx(requestedClass, nil, serverLocation, serverInfoPtr, 1, &reqInterface)
	if err != nil {
		return nil, err
	}
	if reqInterface.Hr != 0 {
		return nil, syscall.Errno(uint32(reqInterface.Hr))
	}
	return reqInterface.PItf, nil
}

func IsLocal(host string) bool {
	if host == "" || host == "localhost" || host == "127.0.0.1" {
		return true
	}
	name, err := windows.ComputerName()
	if err != nil {
		return false
	}
	return strings.ToLower(name) == strings.ToLower(host)
}

// Initialize initialize COM with COINIT_MULTITHREADED
func Initialize() error {
	config := DefaultInitConfig()
	return InitializeWithConfig(config)
}

type InitConfig struct {
	AuthLevel    uint32
	ImpLevel     uint32
	Capabilities uint32
}

func DefaultInitConfig() *InitConfig {
	return &InitConfig{
		AuthLevel:    RPC_C_AUTHN_LEVEL_PKT_INTEGRITY,
		ImpLevel:     RPC_C_IMP_LEVEL_IMPERSONATE,
		Capabilities: EOAC_NONE,
	}
}

var initializedSecurity struct {
	sync.Mutex
	config InitConfig
	known  bool
}

// InitializeWithConfig initializes COM on the calling OS thread and sets
// process-wide security. Lock the goroutine to its OS thread before calling
// this function and balance every successful call with Uninitialize there.
func InitializeWithConfig(config *InitConfig) error {
	if config == nil {
		return errors.New("COM initialization configuration is nil")
	}
	cfg := *config
	err := windows.CoInitializeEx(0, windows.COINIT_MULTITHREADED)
	// S_FALSE is a successful initialization that still needs balancing.
	if err != nil && !errors.Is(err, syscall.Errno(1)) {
		return fmt.Errorf("call CoInitializeEx: %w", err)
	}
	if err := initializeSecurity(cfg); err != nil {
		Uninitialize()
		return fmt.Errorf("call CoInitializeSecurity: %w", err)
	}
	return nil
}

func initializeSecurity(config InitConfig) error {
	initializedSecurity.Lock()
	defer initializedSecurity.Unlock()
	const rpcETooLate = syscall.Errno(0x80010119)
	if initializedSecurity.known && initializedSecurity.config != config {
		return fmt.Errorf("COM security was already initialized with different settings: %w", rpcETooLate)
	}
	err := CoInitializeSecurity(config.AuthLevel, config.ImpLevel, config.Capabilities)
	if err == nil {
		initializedSecurity.config = config
		initializedSecurity.known = true
		return nil
	}
	// Reuse only settings that this library successfully set. Preserve the
	// error when another component configured COM.
	if errors.Is(err, rpcETooLate) && initializedSecurity.known {
		return nil
	}
	return err
}

// Uninitialize uninitialize COM
func Uninitialize() {
	windows.CoUninitialize()
}

func IsEqualGUID(guid1 *windows.GUID, guid2 *windows.GUID) bool {
	return guid1.Data1 == guid2.Data1 &&
		guid1.Data2 == guid2.Data2 &&
		guid1.Data3 == guid2.Data3 &&
		guid1.Data4[0] == guid2.Data4[0] &&
		guid1.Data4[1] == guid2.Data4[1] &&
		guid1.Data4[2] == guid2.Data4[2] &&
		guid1.Data4[3] == guid2.Data4[3] &&
		guid1.Data4[4] == guid2.Data4[4] &&
		guid1.Data4[5] == guid2.Data4[5] &&
		guid1.Data4[6] == guid2.Data4[6] &&
		guid1.Data4[7] == guid2.Data4[7]
}

func CoInitializeSecurity(authnLevel, impLevel, capabilities uint32) (err error) {
	cAuthSvc := int32(-1)
	r0, _, _ := procCoInitializeSecurity.Call(
		uintptr(0),
		uintptr(cAuthSvc),
		uintptr(0),
		uintptr(0),
		uintptr(authnLevel),
		uintptr(impLevel),
		uintptr(0),
		uintptr(capabilities),
		uintptr(0))
	return hresultError(r0)
}
