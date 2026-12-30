package rpc

import (
	"bytes"
	"encoding/binary"
	"testing"
)

func TestStripVerificationTrailer(t *testing.T) {
	syntax := Syntax{UUID: [16]byte{42}, Version: 1}
	p := buildPDU(ptRequest, 3, 18, nil)
	le := binary.LittleEndian
	contextBody := append([]byte(nil), syntax.UUID[:]...)
	contextBody = le.AppendUint32(contextBody, syntax.Version)
	contextBody = append(contextBody, ndr32[:]...)
	headerBody := []byte{ptRequest, 0, 0, 0, 0x10, 0, 0, 0}
	headerBody = le.AppendUint32(headerBody, 18)
	headerBody = le.AppendUint16(headerBody, 5)
	headerBody = le.AppendUint16(headerBody, 3)
	command := func(code uint16, data []byte) []byte {
		b := le.AppendUint16(nil, code)
		return append(le.AppendUint16(b, uint16(len(data))), data...)
	}
	samples := []struct {
		name        string
		headers     bool
		first, last []byte
		fail        bool
	}{
		{"context", true, nil, command(0x4002, contextBody), false},
		{"context and header", false, command(2, contextBody), command(0x4003, headerBody), false},
		{"missing header", false, nil, command(0x4002, contextBody), true},
		{"wrong context", true, nil, command(0x4002, append([]byte{0}, contextBody[1:]...)), true},
		{"short command", true, nil, command(0x4002, contextBody[:36]), true},
		{"unaligned command", true, nil, command(0x4002, contextBody[:39]), true},
		{"no end", true, nil, command(2, contextBody), true},
		{"required unknown command", true, nil, command(0xc010, nil), true},
		{"duplicate context", true, command(2, contextBody), command(0x4002, contextBody), true},
		{"wrong call ID", false, nil, command(0x4003, append(append([]byte(nil), headerBody[:8]...), 19, 0, 0, 0, 5, 0, 3, 0)), true},
	}
	args := []byte{1, 2, 3, 4}
	for _, tc := range samples {
		t.Run(tc.name, func(t *testing.T) {
			stub := append(append(append(append([]byte(nil), args...), verificationMagic...), tc.first...), tc.last...)
			result, err := stripVerificationTrailer(stub, syntax, p, 5, 3, tc.headers)
			if tc.fail {
				if err == nil {
					t.Fatal("accepted malformed verification trailer")
				}
			} else if err != nil || !bytes.Equal(result, args) {
				t.Fatalf("stripped stub = %x, %v", result, err)
			}
		})
	}
}
