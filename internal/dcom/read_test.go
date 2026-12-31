package dcom

import (
	"bytes"
	"testing"
)

func TestAddItemsRequestDefersStringsUntilAfterFixedArray(t *testing.T) {
	got := itemDefinitionArgs(defaultItemDefinitions([]string{"A", "B"}))
	want := fixture("02 00 00 00 02 00 00 00" +
		" 00 00 02 00 04 00 02 00 01 00 00 00 01 00 00 00 00 00 00 00 00 00 00 00 00 00 00 00" +
		" 08 00 02 00 0c 00 02 00 01 00 00 00 02 00 00 00 00 00 00 00 00 00 00 00 00 00 00 00" +
		" 01 00 00 00 00 00 00 00 01 00 00 00 00 00 00 00" +
		" 02 00 00 00 00 00 00 00 02 00 00 00 41 00 00 00" +
		" 01 00 00 00 00 00 00 00 01 00 00 00 00 00 00 00" +
		" 02 00 00 00 00 00 00 00 02 00 00 00 42 00 00 00")
	if !bytes.Equal(got, want) {
		t.Fatalf("AddItems = %x, want %x", got, want)
	}
}

func TestDecodeAddItemsKeepsSuccessfulSlot(t *testing.T) {
	b := fixture("00 00 00 00 00 00 00 00 00 00 02 00 02 00 00 00" +
		" 2a 00 00 00 03 00 00 00 03 00 00 00 00 00 00 00 00 00 00 00" +
		" 00 00 00 00 00 00 00 00 00 00 00 00 00 00 00 00 00 00 00 00" +
		" 04 00 02 00 02 00 00 00 00 00 00 00 08 00 04 c0 01 00 00 00")
	got, err := decodeAddItems(b, 2)
	if err != nil || len(got) != 2 || got[0].handle != 42 || got[0].code != 0 || got[1].code != 0xc0040008 {
		t.Fatalf("items = %+v, %v", got, err)
	}
}

func TestDeviceReadRequestIncludesZeroHandle(t *testing.T) {
	got := readArgs(2, []uint32{42, 0})
	want := fixture("02 00 00 00 02 00 00 00 02 00 00 00 2a 00 00 00 00 00 00 00")
	if !bytes.Equal(got, want) {
		t.Fatalf("Read = %x, want %x", got, want)
	}
}

func TestDecodeReadWindowsMixedScalars(t *testing.T) {
	// The reserved words and padding may be nonzero in Windows responses.
	b := fixture("00000000000000000000020003000000" +
		"010000002074cfde3198dd01c000000055736572" +
		"030000002074cfde3198dd01c000000055736572" +
		"040000000c88ded43198dd01c0000000557365720bf00000" +
		"03000000000000000300e50229e1b87703000000122d0000" +
		"03000000000000000b000000000000000b000000ffff0000" +
		"030000000000000004000000000000000400000000000000" +
		"04000200030000000000000000000000060004c001000000")
	out, err := decodeRead(b, 3)
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 3 || out[0].Value != int32(11538) || out[0].Quality != 192 || out[0].Timestamp == nil ||
		out[1].Value != true || out[1].ReadHRESULT != 0 ||
		out[2].Value != nil || out[2].ReadHRESULT != 0xc0040006 {
		t.Fatalf("Read = %+v", out)
	}
	for i := 0; i < len(b); i++ {
		if _, err := decodeRead(b[:i], 3); err == nil {
			t.Fatalf("accepted truncated response of %d bytes", i)
		}
	}
}

func TestDecodeReadUnsupportedScalarKeepsSuccessfulSlot(t *testing.T) {
	b := fixture("00000000000000000000020002000000" +
		"010000000100000000000000c000000055736572" +
		"020000000100000000000000c000000055736572" +
		"0400000000000000060000000000000006000000000000002a00000000000000" +
		"03000000000000000300000000000000030000002a000000" +
		"0400020002000000000000000000000000000000")
	out, err := decodeRead(b, 2)
	if err != nil {
		t.Fatal(err)
	}
	if out[0].Value != nil || out[0].ReadHRESULT != 0x80020005 || out[1].Value != int32(42) {
		t.Fatalf("Read = %+v", out)
	}
}

func TestDecodePropertyValuesPartial(t *testing.T) {
	b := fixture("000000000000000000000200020000000000020004000200" +
		"030000000000000002000000000000000200000003000000" +
		"0300000000000000000000000000000000000000" +
		"040002000200000000000000030204c001000000")
	out, err := decodePropertyValues(b, []uint32{1, 0xffffffff})
	if err != nil || len(out) != 2 || out[0].Value != int16(3) || out[0].HRESULT != 0 ||
		out[1].Value != nil || out[1].HRESULT != 0xc0040203 {
		t.Fatalf("properties = %+v, %v", out, err)
	}
}
