package com

import (
	"errors"
	"syscall"
	"testing"
)

func TestHRESULTWidth(t *testing.T) {
	// Simulate the return register on both 32-bit and 64-bit clients.
	denied := int32(-2147024891) // E_ACCESSDENIED
	for _, raw := range []uintptr{0x80070005, uintptr(denied)} {
		if err := hresultError(raw); !errors.Is(err, syscall.Errno(0x80070005)) {
			t.Fatalf("HRESULT %#x did not match E_ACCESSDENIED: %v", raw, err)
		}
	}
	if hresultError(0) != nil || !errors.Is(hresultError(1), syscall.Errno(1)) {
		t.Fatal("expected distinct S_OK and S_FALSE results")
	}
}
