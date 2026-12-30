package dcom

import (
	"bytes"
	"testing"
)

func TestAsyncReadWireArguments(t *testing.T) {
	b := asyncReadArgs(42, []uint32{70, 0})
	want := fixture("020000000200000046000000000000002a000000")
	if !bytes.Equal(b, want) {
		t.Fatalf("AsyncRead request = %x, want %x", b, want)
	}
}

func TestAsyncReadBatchRetainsPartialResult(t *testing.T) {
	b := fixture("00000000000000002a000000000002000200000000000000010004c001000000")
	id, status, err := decodeAsyncBatch(b, 2)
	if err != nil || id != 42 || len(status) != 2 || status[0] != 0 || status[1] != 0xc0040001 {
		t.Fatalf("AsyncRead reply = %d %x %v", id, status, err)
	}
}
