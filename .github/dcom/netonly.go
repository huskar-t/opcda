// Run the test binary with the container's local token and a disposable
// runner account for outbound DCOM. No interactive desktop is required.
package main

import (
	"fmt"
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	password, err := os.ReadFile("C:\\dcom\\credential")
	if err != nil {
		return err
	}
	env, err := windows.GetEnvironmentStrings()
	if err != nil {
		return err
	}
	defer windows.FreeEnvironmentStrings(env)

	var si windows.StartupInfo
	si.Cb = uint32(unsafe.Sizeof(si))
	var pi windows.ProcessInformation
	const netCredentialsOnly = 2
	create := windows.NewLazySystemDLL("advapi32.dll").NewProc("CreateProcessWithLogonW")
	cmd := os.Args[3] + " -test.v -test.timeout 8m"
	if os.Getenv("OPCDA_TEST_AUTH") == "none" {
		cmd += " -test.run ^TestRemoteDCOM$"
	}
	result, _, err := create.Call(
		uintptr(unsafe.Pointer(windows.StringToUTF16Ptr(os.Args[1]))),
		uintptr(unsafe.Pointer(windows.StringToUTF16Ptr(os.Args[2]))),
		uintptr(unsafe.Pointer(windows.StringToUTF16Ptr(string(password)))),
		netCredentialsOnly, 0, uintptr(unsafe.Pointer(windows.StringToUTF16Ptr(cmd))),
		windows.CREATE_UNICODE_ENVIRONMENT|windows.CREATE_NO_WINDOW, uintptr(unsafe.Pointer(env)), 0,
		uintptr(unsafe.Pointer(&si)), uintptr(unsafe.Pointer(&pi)))
	if result == 0 {
		return fmt.Errorf("CreateProcessWithLogonW: %w", err)
	}
	defer windows.CloseHandle(pi.Process)
	defer windows.CloseHandle(pi.Thread)
	if _, err := windows.WaitForSingleObject(pi.Process, windows.INFINITE); err != nil {
		return err
	}
	var code uint32
	if err := windows.GetExitCodeProcess(pi.Process, &code); err != nil {
		return err
	}
	if code != 0 {
		return fmt.Errorf("test process exited with 0x%08x", code)
	}
	return nil
}
