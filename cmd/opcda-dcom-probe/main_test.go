package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"io"
	"testing"
)

func TestProbeCommandValidatesArgs(t *testing.T) {
	for _, args := range [][]string{
		nil,
		{"-host", " 	"},
		{"-host", "127.0.0.1:135"},
		{"-host", "127.0.0.1", "-port", "65536"},
		{"-host", "127.0.0.1", "-port", "0"},
		{"-host", "127.0.0.1", "-timeout", "0s"},
		{"-host", "127.0.0.1", "extra"},
		{"-host", "127.0.0.1", "-item", "Random.Int4"},
	} {
		var stdout bytes.Buffer
		if err := run(context.Background(), args, &stdout, io.Discard); err == nil || stdout.Len() != 0 {
			t.Errorf("run(%q) = stdout %q, error %v, want no output and an error", args, &stdout, err)
		}
	}
}

func TestProbeCommandHelp(t *testing.T) {
	var help bytes.Buffer
	if err := run(context.Background(), []string{"-help"}, io.Discard, &help); !errors.Is(err, flag.ErrHelp) {
		t.Fatalf("error = %v, want flag.ErrHelp", err)
	}
	for _, name := range []string{"-host", "-port", "-timeout", "-item"} {
		if !bytes.Contains(help.Bytes(), []byte(name)) {
			t.Errorf("help is missing %s: %s", name, &help)
		}
	}
}

func TestProbeCommandDoesNotEmitSuccessOnDialError(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var stdout bytes.Buffer
	err := run(ctx, []string{"-host", "::1"}, &stdout, io.Discard)
	if !errors.Is(err, context.Canceled) || stdout.Len() != 0 {
		t.Fatalf("stdout = %q, error = %v, want empty stdout and context.Canceled", &stdout, err)
	}
}

func TestStatusCheckRequiresAllCredentialFields(t *testing.T) {
	for _, args := range [][]string{
		{"-clsid", "f8582cf2-88fb-11d0-b850-00c0f0104305"},
		{"-user", "opc"},
		{"-clsid", "not-a-clsid", "-user", "opc", "-domain", "lab", "-password-file", "missing"},
	} {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		var out bytes.Buffer
		err := run(ctx, append([]string{"-host", "localhost"}, args...), &out, io.Discard)
		if err == nil || errors.Is(err, context.Canceled) || out.Len() != 0 {
			t.Fatalf("run(%q) = %q, %v; want argument error with empty output", args, &out, err)
		}
	}
}

func TestParseCLSIDUsesNDRLittleEndianGUID(t *testing.T) {
	want := [16]byte{0xf2, 0x2c, 0x58, 0xf8, 0xfb, 0x88, 0xd0, 0x11, 0xb8, 0x50, 0, 0xc0, 0xf0, 0x10, 0x43, 0x05}
	got, err := parseCLSID("{F8582CF2-88FB-11D0-B850-00C0F0104305}")
	if err != nil || got != want {
		t.Fatalf("parsed CLSID = %x, %v; want %x", got, err, want)
	}
	for _, value := range []string{"00000000-0000-0000-0000-000000000000", "f8582cf288fb-11d0-b850-00c0f0104305", "f8582cf2-88fb-11d0-b850-00c0f0104305}"} {
		if _, err := parseCLSID(value); err == nil {
			t.Fatalf("accepted CLSID %q", value)
		}
	}
}
