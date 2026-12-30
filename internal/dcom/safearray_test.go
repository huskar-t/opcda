package dcom

import (
	"reflect"
	"testing"
)

func TestWindowsStringArray(t *testing.T) {
	b := fixture("0c0000000000000008200000000000000020000081ef2a01" +
		"01000000010000000100800104000000000008000800000001000000488e2901" +
		"01000000000000000100000001000000050000000a0000000500000054006f006400610079000000")
	got, _, ok, err := decodeVariant(b)
	if err != nil || !ok || !reflect.DeepEqual(got, []string{"Today"}) {
		t.Fatalf("decode = %#v, %v, %v", got, ok, err)
	}
	for i := 0; i < len(b)-2; i++ {
		if _, _, _, err := decodeVariant(b[:i]); err == nil {
			t.Fatalf("accepted truncated SAFEARRAY at offset %d", i)
		}
	}
}

func TestWireArrays(t *testing.T) {
	for _, value := range []interface{}{[]int8{-4, 8}, []float64{42.3, 3.14159}, []bool{true, false}, []string{"ab", "🌍", ""}, []int{1, 2, 3}} {
		b, err := encodeVariant(value)
		if err != nil {
			t.Fatalf("encode %T: %v", value, err)
		}
		out, n, ok, err := decodeVariant(b)
		if err != nil || !ok || n != len(b) || !reflect.DeepEqual(out, value) {
			t.Errorf("decode %T = %#v, %d, %v, %v", value, out, n, ok, err)
		}
	}
}
