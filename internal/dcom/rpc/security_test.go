package rpc

import (
	"bytes"
	"encoding/hex"
	"testing"
)

func rpcHex(s string) []byte {
	b, err := hex.DecodeString(s)
	if err != nil {
		panic(err)
	}
	return b
}

func TestAuth3WireFormat(t *testing.T) {
	want := rpcHex("05001003100000001f00030001000000000000000a05000001000000aabbcc")
	p := buildAuthPDU(ptAuth3, 3, 1, make([]byte, 4), 0, []byte{0xaa, 0xbb, 0xcc})
	if !bytes.Equal(p, want) {
		t.Fatalf("AUTH3 = %x, want %x", p, want)
	}
}

func TestAuthTrailerSeparatesStubAndPadding(t *testing.T) {
	packet := rpcHex("050002031000000033000300020000000300000000000000aabbcc000000000000000000000000000a050d0001000000aabbcc")
	p, err := readPacket(bytes.NewReader(packet), 2, 4280)
	if err != nil {
		t.Fatal(err)
	}
	tr, err := p.authTrailer(8)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(tr.body[8:], []byte{0xaa, 0xbb, 0xcc}) || len(tr.padded) != 16 || !bytes.Equal(tr.token, []byte{0xaa, 0xbb, 0xcc}) {
		t.Fatalf("incorrect protected response layout")
	}
}

func TestAuthTrailerRejectsWrongContext(t *testing.T) {
	packet := rpcHex("05001003100000001f00030001000000000000000a05000002000000aabbcc")
	p, err := readPacket(bytes.NewReader(packet), 1, len(packet))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.authTrailer(4); err == nil {
		t.Fatal("accepted unrelated RPC security context")
	}
}
