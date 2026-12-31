package dcom

import "testing"

func TestDecodeEnumStringNext(t *testing.T) {
	b := fixture("00000000000000002000000000000000020000000000020004000200" +
		"02000000000000000200000041000000" +
		"0300000000000000030000004200430000000000" +
		"0200000001000000")
	out, err := decodeEnumStringNext(b, 32)
	if err != nil || len(out) != 2 || out[0] != "A" || out[1] != "BC" {
		t.Fatalf("Next = %q, %v", out, err)
	}
	if _, err := decodeEnumStringNext(b, 33); err == nil {
		t.Fatal("accepted mismatched conformant count")
	}
}
