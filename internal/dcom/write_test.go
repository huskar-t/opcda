package dcom

import (
	"bytes"
	"reflect"
	"testing"
	"time"
)

func TestEncodeWriteVariants(t *testing.T) {
	number, _ := encodeVariant(int32(11))
	boolean, _ := encodeVariant(true)
	args := writeArgs([]uint32{42, 43}, [][]byte{number, boolean})
	want := fixture("02000000020000002a0000002b00000002000000" +
		"000002000400020000000000" +
		"03000000000000000300000000000000030000000b000000" +
		"03000000000000000b000000000000000b000000ffff")
	if !bytes.Equal(args, want) {
		t.Fatalf("Write = %x, want %x", args, want)
	}
}

func TestWireVariantValues(t *testing.T) {
	for _, v := range []interface{}{
		nil, true, false, int8(-7), uint8(244), int16(-257), uint16(65535),
		int32(-7234), uint32(4567), int64(-44444444444), uint64(44444444444),
		int(-4142), uint(4142), float32(0.25), float64(-5.5), "a\x00🌍", "",
		time.Date(1899, 12, 29, 18, 7, 2, 345000000, time.UTC),
	} {
		b, err := encodeVariant(v)
		if err != nil {
			t.Fatal(err)
		}
		out, n, ok, err := decodeVariant(b)
		if err != nil || !ok || n != len(b) || !reflect.DeepEqual(out, v) {
			t.Errorf("round trip %T(%v) = (%T(%v), %d, %t, %v)", v, v, out, out, n, ok, err)
		}
	}
}

func TestDecodeWriteErrors(t *testing.T) {
	b := fixture("0000000000000000000002000200000000000000060004c001000000")
	out, err := decodeItemErrors(b, 2)
	if err != nil || len(out) != 2 || out[0] != 0 || out[1] != 0xc0040006 {
		t.Fatalf("Write = %x, %v", out, err)
	}
	if _, err := decodeItemErrors(b, 3); err == nil {
		t.Fatal("accepted a mismatched error array")
	}
}
