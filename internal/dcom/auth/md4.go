package auth

import (
	"encoding/binary"
	"math/bits"
)

// md4sum implements RFC 1320 for the NTLM password one-way function.
func md4sum(data []byte) [16]byte {
	n := uint64(len(data))
	state := [4]uint32{0x67452301, 0xefcdab89, 0x98badcfe, 0x10325476}
	for len(data) >= 64 {
		md4Block(&state, data[:64])
		data = data[64:]
	}
	var tail [128]byte
	copy(tail[:], data)
	tail[len(data)] = 0x80
	end := 64
	if len(data) >= 56 {
		end = 128
	}
	binary.LittleEndian.PutUint64(tail[end-8:], n*8)
	for i := 0; i < end; i += 64 {
		md4Block(&state, tail[i:i+64])
	}
	var result [16]byte
	for i, v := range state {
		binary.LittleEndian.PutUint32(result[4*i:], v)
	}
	return result
}

func md4Block(state *[4]uint32, data []byte) {
	var x [16]uint32
	for i := range x {
		x[i] = binary.LittleEndian.Uint32(data[4*i:])
	}
	a, b, c, d := state[0], state[1], state[2], state[3]
	for i := 0; i < 16; i++ {
		a, b, c, d = d, bits.RotateLeft32(a+((b&c)|(^b&d))+x[i], [...]int{3, 7, 11, 19}[i%4]), b, c
	}
	for i := 0; i < 16; i++ {
		a, b, c, d = d, bits.RotateLeft32(a+((b&c)|(b&d)|(c&d))+x[(i%4)*4+i/4]+0x5a827999, [...]int{3, 5, 9, 13}[i%4]), b, c
	}
	order := [...]int{0, 8, 4, 12, 2, 10, 6, 14, 1, 9, 5, 13, 3, 11, 7, 15}
	for i, j := range order {
		a, b, c, d = d, bits.RotateLeft32(a+(b^c^d)+x[j]+0x6ed9eba1, [...]int{3, 9, 11, 15}[i%4]), b, c
	}
	state[0] += a
	state[1] += b
	state[2] += c
	state[3] += d
}
