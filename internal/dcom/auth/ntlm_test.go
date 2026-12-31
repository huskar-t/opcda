package auth

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"testing"
)

func hexBytes(s string) []byte {
	b, err := hex.DecodeString(s)
	if err != nil {
		panic(err)
	}
	return b
}

func TestNTLMv2PublishedVector(t *testing.T) {
	// MS-NLMP §4.2.4.
	challenge := hexBytes("4e544c4d53535000020000000c000c003800000033828ae20123456789abcdef00000000000000002400240044000000060070170000000f53006500720076006500720002000c0044006f006d00610069006e0001000c0053006500720076006500720000000000")
	entropy := bytes.NewReader(append(bytes.Repeat([]byte{0xaa}, 8), bytes.Repeat([]byte{0x55}, 16)...))
	msg, _, err := authenticate(Negotiate(), challenge, Credentials{"Domain", "User", "Password"}, 0, entropy, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		desc int
		want string
	}{
		{12, "86c35097ac9cec102554764a57cccc19aaaaaaaaaaaaaaaa"},
		{20, "68cd0ab851e51c96aabc927bebef6a1c01010000000000000000000000000000aaaaaaaaaaaaaaaa0000000002000c0044006f006d00610069006e0001000c005300650072007600650072000000000000000000"},
		{52, "c5dad2544fc9799094ce1ce90bc9d03e"},
	} {
		got, err := payload(msg, tc.desc, 64)
		if err != nil || !bytes.Equal(got, hexBytes(tc.want)) {
			t.Errorf("descriptor %d = %x, %v", tc.desc, got, err)
		}
	}
}

func TestMD4KnownAnswers(t *testing.T) {
	for _, tc := range []struct{ input, digest string }{
		{"", "31d6cfe0d16ae931b73c59d7e0c089c0"},
		{"a", "bde52cb31de33e46245e05fbdbd6fb24"},
		{"ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789", "043f8582f241db351ce627e153e7f0e4"},
	} {
		got := md4sum([]byte(tc.input))
		if hex.EncodeToString(got[:]) != tc.digest {
			t.Errorf("MD4(%q) = %x", tc.input, got)
		}
	}
}

func TestDirectionalSignatures(t *testing.T) {
	// Independently generated with Python hashlib and hmac from MS-NLMP §3.4.4.2.
	s := newSession([16]byte{1, 2, 3, 4}, sign128)
	msg := []byte("RPC stub")
	signature, err := s.Sign(msg)
	if err != nil || hex.EncodeToString(signature[:]) != "0100000035b62305fe8e403900000000" {
		t.Errorf("first client signature = %x, %v", signature, err)
	}
	signature, err = s.Sign(msg)
	if err != nil || hex.EncodeToString(signature[:]) != "01000000ec98874fcb96251d01000000" {
		t.Errorf("second client signature = %x, %v", signature, err)
	}
	server := hexBytes("01000000ab280ac74c1722da00000000")
	if err := s.Verify(msg, server); err != nil {
		t.Fatal(err)
	}
	if err := s.Verify(msg, server); err == nil {
		t.Fatal("accepted replayed signature")
	}
}

func TestTimestampUsesMICAndSuppressesLMResponse(t *testing.T) {
	info := hexBytes("01000200530002000200440007000800010203040506070800000000")
	c := make([]byte, 48)
	copy(c, "NTLMSSP\x00")
	c[8] = 2
	binary.LittleEndian.PutUint32(c[20:], requiredFlags|targetInfo)
	copy(c[24:], hexBytes("0123456789abcdef"))
	c = appendPayload(c, 40, info)
	msg, _, err := authenticate(Negotiate(), c, Credentials{"Domain", "User", "Password"}, 1, bytes.NewReader(make([]byte, 8)), true)
	if err != nil {
		t.Fatal(err)
	}
	lm, _ := payload(msg, 12, 88)
	nt, _ := payload(msg, 20, 88)
	if !bytes.Equal(lm, make([]byte, 24)) || !bytes.Equal(nt[24:32], info[16:24]) || bytes.Equal(msg[72:88], make([]byte, 16)) {
		t.Fatal("missing server timestamp, zero LM response, or MIC")
	}
}

func TestRejectsChallengeWithoutIntegrity(t *testing.T) {
	c := make([]byte, 48)
	copy(c, "NTLMSSP\x00")
	c[8] = 2
	binary.LittleEndian.PutUint32(c[20:], requiredFlags&^sign)
	if _, _, err := Authenticate(Negotiate(), c, Credentials{"Domain", "User", "Password"}); err == nil {
		t.Fatal("accepted challenge without signing")
	}
}

func TestChallengeTargetInfoBounds(t *testing.T) {
	for _, s := range []string{
		"0100ffff530000000000",
		"010002005300020002004400070007000102030405060700000000",
		"01000200530002000200440001000200530000000000",
		"010002005300020002004400000000000100",
	} {
		if _, err := parseAVPairs(hexBytes(s)); err == nil {
			t.Fatalf("accepted malformed target information %s", s)
		}
	}
}

func TestServerSignatureRejectsModifiedData(t *testing.T) {
	s := newSession([16]byte{1, 2, 3, 4}, sign128)
	original := newSession([16]byte{1, 2, 3, 4}, sign128)
	want, err := original.recv.signature([]byte("response"))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Verify([]byte("responSe"), want[:]); err == nil {
		t.Fatal("accepted modified response")
	}
}
