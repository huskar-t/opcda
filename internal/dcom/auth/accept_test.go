package auth

import "testing"

func TestAcceptNTLMv2VerifiesIdentityAndBothDirections(t *testing.T) {
	creds := Credentials{"LAB", "Simulator", "test-only"}
	hello := Negotiate()
	challenge, err := NewChallenge(hello, creds.Domain)
	if err != nil {
		t.Fatal(err)
	}
	msg, client, err := Authenticate(hello, challenge, creds)
	if err != nil {
		t.Fatal(err)
	}
	bad := creds
	bad.Password += "bad"
	if _, err := Accept(hello, challenge, msg, bad); err == nil {
		t.Fatal("accepted wrong password")
	}
	server, err := Accept(hello, challenge, msg, creds)
	if err != nil {
		t.Fatal(err)
	}
	p := []byte("signed payload")
	tag, err := client.Sign(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := server.Verify(p, tag[:]); err != nil {
		t.Fatal(err)
	}
	tag, err = server.Sign(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := client.Verify(p, tag[:]); err != nil {
		t.Fatal(err)
	}
}
