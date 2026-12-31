package dcom

import (
	"bytes"
	"errors"
	"testing"
)

func TestRemoteActivationStub(t *testing.T) {
	clsid := [16]byte{0xf4, 0x2c, 0x58, 0xf8, 0xfb, 0x88, 0xd0, 0x11, 0xb8, 0x50, 0, 0xc0, 0xf0, 0x10, 0x43, 0x05}
	want := fixture("05 00 07 00 00 00 00 00 00 00 00 00 01 00 00 00 00 00 00 00 00 00 00 00 00 00 00 00 00 00 00 00" +
		" f4 2c 58 f8 fb 88 d0 11 b8 50 00 c0 f0 10 43 05" +
		" 00 00 00 00 00 00 00 00 02 00 00 00 00 00 00 00 01 00 00 00" +
		" 00 00 02 00 01 00 00 00 4d 3a c1 39 1e 01 d0 11 96 75 00 20 af d8 ad b3 01 00 00 00 01 00 00 00 07 00")
	if got := activationStub(Version{5, 7}, [16]byte{1}, clsid, opcServerIID); !bytes.Equal(got, want) {
		t.Fatalf("activation stub = %x, want %x", got, want)
	}
}

func TestRemoteActivationPreservesOverallHRESULT(t *testing.T) {
	b := make([]byte, 68)
	copy(b[44:], fixture("54 01 04 80 01 00 00 00 00 00 00 00 01 00 00 00 00 00 00 00 00 00 00 00"))
	_, err := decodeActivation(b, opcServerIID)
	var status *ActivationError
	if !errors.As(err, &status) || status.Stage != "HRESULT" || status.Code != 0x80040154 {
		t.Fatalf("error = %v, want activation HRESULT REGDB_E_CLASSNOTREG", err)
	}
}

func TestRemoteActivationRejectsTruncatedReference(t *testing.T) {
	for i := 0; i < 48; i++ {
		if _, err := decodeActivation(make([]byte, i), opcServerIID); err == nil {
			t.Fatalf("accepted %d-byte response", i)
		}
	}
}

func FuzzDecodeActivation(f *testing.F) {
	f.Add(make([]byte, 0))
	f.Add(make([]byte, 68))
	f.Fuzz(func(t *testing.T, b []byte) {
		_, _ = decodeActivation(b, opcServerIID)
	})
}
