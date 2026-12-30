package dcom

import (
	"errors"
	"testing"
)

func TestDecodeStatus(t *testing.T) {
	stub := fixture("00 00 00 00 00 00 00 00 00 00 02 00" +
		" 00 00 00 00 00 00 00 00 01 00 00 00 00 00 00 00 02 00 00 00 00 00 00 00" +
		" 01 00 00 00 07 00 00 00 ff ff ff ff 03 00 02 00 12 00 00 00 04 00 02 00" +
		" 04 00 00 00 00 00 00 00 04 00 00 00 4c 00 61 00 62 00 00 00 00 00 00 00")
	got, err := decodeServerStatus(stub)
	if err != nil || got.Vendor != "Lab" || got.State != 1 || got.GroupCount != 7 || got.Major != 3 || got.Minor != 2 || got.Build != 18 {
		t.Fatalf("GetStatus = %+v, %v", got, err)
	}
	// The strings are conformant varying arrays. The actual count includes NUL.
	stub[68] = 5
	if _, err := decodeServerStatus(stub); err == nil {
		t.Fatal("accepted inconsistent vendor string length")
	}
}

func TestDecodeStatusPreservesHRESULT(t *testing.T) {
	_, err := decodeServerStatus(fixture("00 00 00 00 00 00 00 00 00 00 00 00 05 00 07 80"))
	var code *ActivationError
	if !errors.As(err, &code) || code.Code != 0x80070005 {
		t.Fatalf("error = %v, want E_ACCESSDENIED", err)
	}
}

func TestExporterAddressPinsConfiguredHost(t *testing.T) {
	info := []StringBinding{{7, "unexpected.example[49670]"}, {7, "192.0.2.5[49670]"}}
	addr, err := exporterAddress("127.0.0.1:4135", info)
	if err != nil || addr != "127.0.0.1:49670" {
		t.Fatalf("exporter address = %q, %v", addr, err)
	}
	info[1].Address = "192.0.2.5[49671]"
	if _, err := exporterAddress("127.0.0.1:4135", info); err == nil {
		t.Fatal("accepted ambiguous exporter ports")
	}
}
