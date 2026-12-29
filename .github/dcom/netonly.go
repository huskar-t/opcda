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
	if len(os.Args) < 4 {
		return fmt.Errorf("usage: opcda-netonly user domain executable [args...]")
	}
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
	cmd := windows.ComposeCommandLine(os.Args[3:])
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
	timeout := uint32(60_000)
	if os.Getenv("OPCDA_TEST_LOG") != "" {
		timeout = 250_000
	}
	resultCode, err := windows.WaitForSingleObject(pi.Process, timeout)
	if err != nil {
		return err
	}
	if resultCode == uint32(windows.WAIT_TIMEOUT) {
		if err := windows.TerminateProcess(pi.Process, 1); err != nil {
			return fmt.Errorf("terminate timed-out %s: %w", os.Args[3], err)
		}
		return fmt.Errorf("%s timed out after %d seconds", os.Args[3], timeout/1000)
	}
	if resultCode != windows.WAIT_OBJECT_0 {
		return fmt.Errorf("unexpected process wait result 0x%08x", resultCode)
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
