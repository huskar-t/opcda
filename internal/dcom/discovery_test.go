package dcom

import "testing"

func TestDecodeGUIDPage(t *testing.T) {
	b := fixture("0000000000000000080000000000000001000000" +
		"f22c58f8fb88d011b85000c0f0104305" +
		"0100000001000000")
	out, err := decodeGUIDPage(b, 8)
	if err != nil || len(out) != 1 || out[0] != matrikonCLSID {
		t.Fatalf("Next = %x, %v", out, err)
	}
	if _, err := decodeGUIDPage(b[:len(b)-4], 8); err == nil {
		t.Fatal("accepted truncated GUID page")
	}
}
