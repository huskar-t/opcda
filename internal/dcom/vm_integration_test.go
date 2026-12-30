package dcom

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/huskar-t/opcda/internal/dcom/auth"
)

// TestMatrikonDCOM requires a disposable simulator configured with the
// repository's aliases. The test writes to simulator items.
func TestMatrikonDCOM(t *testing.T) {
	address := os.Getenv("OPCDA_PURE_DCOM_ADDR")
	if address == "" {
		t.Skip("set OPCDA_PURE_DCOM_ADDR to test a disposable Matrikon instance")
	}
	domain := os.Getenv("OPCDA_PURE_DCOM_DOMAIN")
	user := os.Getenv("OPCDA_PURE_DCOM_USER")
	file := os.Getenv("OPCDA_PURE_DCOM_PASSWORD_FILE")
	if domain == "" || user == "" || file == "" {
		t.Fatal("set OPCDA_PURE_DCOM_DOMAIN, OPCDA_PURE_DCOM_USER, and OPCDA_PURE_DCOM_PASSWORD_FILE")
	}
	f, err := os.Open(file)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, 1027))
	if err != nil {
		t.Fatal(err)
	}
	pass := strings.TrimSuffix(strings.TrimSuffix(string(b), "\n"), "\r")
	if pass == "" || len(pass) > 1024 || strings.ContainsAny(pass, "\r\n") {
		t.Fatal("invalid simulator credential file")
	}
	credentials := auth.Credentials{Domain: domain, User: user, Password: pass}
	open := func(ctx context.Context, clsid, iid [16]byte) (opcCall, error) {
		return openObject(ctx, address, clsid, iid, credentials)
	}
	runMatrikonTests(t, open)
	t.Run("PersistentGroup", func(t *testing.T) { runMatrikonGroup(t, open) })

	if bind := os.Getenv("OPCDA_PURE_DCOM_CALLBACK_BIND"); bind != "" {
		ip, err := netip.ParseAddr(os.Getenv("OPCDA_PURE_DCOM_CALLBACK_IPV4"))
		port, portErr := strconv.ParseUint(os.Getenv("OPCDA_PURE_DCOM_CALLBACK_PORT"), 10, 16)
		if err != nil || portErr != nil {
			t.Fatal("set the callback IPv4 address and TCP port advertised to the simulator")
		}
		host, err := newLabCallbackHost(bind, ip, uint16(port), credentials)
		if err != nil {
			t.Fatal(err)
		}
		defer host.close()
		for i := 1; i <= 2; i++ {
			t.Run(fmt.Sprintf("Callbacks%d", i), func(t *testing.T) {
				runMatrikonCallbacks(t, open, func() (*callbackExporter, error) { return host.export(dataCallbackIID) })
			})
		}
		if signals := os.Getenv("OPCDA_PURE_DCOM_RESTART_SIGNALS"); signals != "" {
			t.Run("Shutdown", func(t *testing.T) {
				request, complete := filepath.Join(signals, "restart-request"), filepath.Join(signals, "restart-complete")
				trigger := func(context.Context) error {
					if _, err := os.Stat(complete); !errors.Is(err, os.ErrNotExist) {
						return errors.New("restart signal directory must be fresh")
					}
					f, err := os.OpenFile(request, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
					if err != nil {
						return err
					}
					return f.Close()
				}
				wait := func(ctx context.Context) error {
					ticker := time.NewTicker(100 * time.Millisecond)
					defer ticker.Stop()
					for {
						if _, err := os.Stat(complete); !errors.Is(err, os.ErrNotExist) {
							return err
						}
						select {
						case <-ticker.C:
						case <-ctx.Done():
							return ctx.Err()
						}
					}
				}
				runMatrikonShutdown(t, open, host, trigger, wait)
			})
		}
	}
}

var matrikonCLSID = [16]byte{0xf2, 0x2c, 0x58, 0xf8, 0xfb, 0x88, 0xd0, 0x11, 0xb8, 0x50, 0, 0xc0, 0xf0, 0x10, 0x43, 5}

func runMatrikonTests(t *testing.T, open func(context.Context, [16]byte, [16]byte) (opcCall, error)) {
	connect := func(ctx context.Context) (opcCall, error) {
		return open(ctx, matrikonCLSID, opcServerIID)
	}

	run := func(name string, fn func(*testing.T, context.Context, opcCall)) {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			c, err := connect(ctx)
			if err != nil {
				t.Fatal(err)
			}
			fn(t, ctx, c)
		})
	}
	run("Status", func(t *testing.T, ctx context.Context, c opcCall) {
		status, err := c.serverStatus(ctx)
		if err != nil || status.State != 1 || status.Vendor == "" || status.Major == 0 {
			t.Fatalf("GetStatus = %+v, %v", status, err)
		}
		t.Logf("Version %d.%d.%d", status.Major, status.Minor, status.Build)
	})
	run("ReadMixedResults", func(t *testing.T, ctx context.Context, c opcCall) {
		items := []string{"Random.Int4", "x.x", "Write Only.Int4", "Bucket Brigade.Boolean", "Bucket Brigade.Real4"}
		out, err := c.readItems(ctx, ReadDevice, items)
		if err != nil || len(out) != len(items) {
			t.Fatalf("Read = %+v, %v", out, err)
		}
		for i, name := range items {
			if out[i].Item != name {
				t.Fatalf("Read item %d = %q, want %q", i, out[i].Item, name)
			}
		}
		if out[1].AddHRESULT != 0xc0040008 || out[2].AddHRESULT != 0 || out[2].ReadHRESULT != 0xc0040006 {
			t.Fatalf("expected invalid item ID and a read access failure: %+v", out)
		}
		requireGoodRead(t, out[0])
		requireGoodRead(t, out[3])
		requireGoodRead(t, out[4])
		if _, ok := out[0].Value.(int32); !ok {
			t.Fatalf("integer value has type %T", out[0].Value)
		}
		if _, ok := out[3].Value.(bool); !ok {
			t.Fatalf("boolean value has type %T", out[3].Value)
		}
		if _, ok := out[4].Value.(float32); !ok {
			t.Fatalf("float value has type %T", out[4].Value)
		}
	})
	run("ReadInvalidAndRepeatedHandles", func(t *testing.T, ctx context.Context, c opcCall) {
		err := c.withItems(ctx, []string{".SyncInt4"}, func(ref serverReference, items []registeredItem) error {
			if len(items) != 1 || items[0].code != 0 || items[0].handle == 0 {
				t.Errorf("invalid registration: %+v", items)
				return nil
			}
			h := items[0].handle
			out, err := c.read(ctx, ref, ReadDevice, []uint32{h, 0, h})
			if err != nil {
				return err
			}
			if len(out) != 3 || out[1].ReadHRESULT != 0xc0040001 {
				t.Errorf("expected invalid handle HRESULT: %+v", out)
				return nil
			}
			if out[0].ReadHRESULT != 0 || out[2].ReadHRESULT != 0 || out[0].Value != out[2].Value {
				t.Errorf("expected both valid values: %+v", out)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	})
	run("WriteMixedResults", func(t *testing.T, ctx context.Context, c opcCall) {
		items := []string{".SyncInt4", "x.x", "Write Error.Int4", "Bucket Brigade.String"}
		const value = "OPC \u6a21\u62df\u5668 \U0001f30d"
		encoded, err := encodeWriteValues([]interface{}{int32(11), int32(42), int32(11), value})
		if err != nil {
			t.Fatal(err)
		}
		out, err := c.writeItems(ctx, items, encoded)
		if err != nil || len(out) != len(items) {
			t.Fatalf("Write = %+v, %v", out, err)
		}
		if out[0].AddHRESULT != 0 || out[0].WriteHRESULT != 0 || out[1].AddHRESULT != 0xc0040008 ||
			out[2].AddHRESULT != 0 || int32(out[2].WriteHRESULT) >= 0 ||
			out[3].AddHRESULT != 0 || out[3].WriteHRESULT != 0 {
			t.Fatalf("unexpected write status: %+v", out)
		}
		check, err := connect(ctx)
		if err != nil {
			t.Fatal(err)
		}
		read, err := check.readItems(ctx, ReadDevice, []string{items[0], items[3]})
		if err != nil || len(read) != 2 || read[0].Value != int32(11) || read[1].Value != value {
			t.Fatalf("Read after Write = %+v, %v", read, err)
		}
		requireGoodRead(t, read[0])
		requireGoodRead(t, read[1])
	})
	run("Properties", func(t *testing.T, ctx context.Context, c opcCall) {
		defer func() {
			if err := c.releaseReference(c.root); err != nil {
				t.Error(err)
			}
		}()
		info, err := c.queryAvailableProperties(ctx, ".PropInt4")
		if err != nil || len(info) < 6 || info[0].ID != 1 || info[0].Type != 2 || info[0].Description == "" {
			t.Fatalf("QueryAvailableProperties = %+v, %v", info, err)
		}
		out, err := c.getItemProperties(ctx, ".PropInt4", []uint32{1, 0xffffffff, 4})
		if err != nil || len(out) != 3 || out[0].Value != int16(3) || out[0].HRESULT != 0 ||
			out[1].Value != nil || out[1].HRESULT != 0xc0040203 || out[2].HRESULT != 0 {
			t.Fatalf("GetItemProperties = %+v, %v", out, err)
		}
		if _, ok := out[2].Value.(time.Time); !ok {
			t.Fatalf("DATE has type %T", out[2].Value)
		}

		info, err = c.queryAvailableProperties(ctx, "Bucket Brigade.Boolean")
		if err != nil || len(info) != 14 {
			t.Fatalf("QueryAvailableProperties = %+v, %v", info, err)
		}
		mapped, err := c.lookupItemIDs(ctx, "Bucket Brigade.Boolean", []uint32{info[0].ID, info[9].ID, info[13].ID})
		if err != nil || len(mapped) != 3 || mapped[0].HRESULT != 0xc0040203 ||
			mapped[1].HRESULT != 0 || mapped[1].ItemID != "Triangle Waves.Boolean" ||
			mapped[2].HRESULT != 0 || mapped[2].ItemID != "Bucket Brigade.Boolean" {
			t.Fatalf("LookupItemIDs = %+v, %v", mapped, err)
		}
	})
	run("Browser", func(t *testing.T, ctx context.Context, c opcCall) {
		defer func() {
			if err := c.releaseReference(c.root); err != nil {
				t.Error(err)
			}
		}()
		org, entries, err := c.browse(ctx, []string{"Simulation Items", "Bucket Brigade"}, BrowseLeaf, "", 0, 0)
		if err != nil || org != 1 || len(entries) != 14 {
			t.Fatalf("Browse = %d, %+v, %v", org, entries, err)
		}
		for _, entry := range entries {
			if entry.ItemID != "Bucket Brigade."+entry.Name {
				t.Errorf("unexpected browse entry: %+v", entry)
			}
		}
	})
	run("SyncVariantRoundTrip", func(t *testing.T, ctx context.Context, c opcCall) {
		date := time.Date(2026, 1, 1, 3, 4, 5, 123000000, time.FixedZone("UTC+8", 8*60*60))
		items := []string{
			"Bucket Brigade.ArrayOfReal8", "Bucket Brigade.ArrayOfString", "Bucket Brigade.Boolean",
			"Bucket Brigade.Int1", "Bucket Brigade.Int2", "Bucket Brigade.Int4", "Bucket Brigade.Real4",
			"Bucket Brigade.Real8", "Bucket Brigade.String", "Bucket Brigade.Time", "Bucket Brigade.UInt1",
			"Bucket Brigade.UInt2", "Bucket Brigade.UInt4", ".ArrayOfBool", ".ArrayOfByte", ".ArrayOfChar",
			".ArrayOfDate", ".ArrayOfReal4", ".ArrayOfReal8", ".ArrayOfShort", ".ArrayOfString",
			".ArrayOfUlong", ".ArrayOfUshort", ".ArrayOfLong", ".ArrayOfInt", ".ArrayOfUint",
			".ArrayOfInt64", ".ArrayOfUint64", ".Int", ".Uint", ".Int64", ".Uint64",
		}
		values := []interface{}{
			[]float64{1.2, 2.3, 3.4}, []string{"hello", "world"}, true,
			int8(1), int16(2), int32(3), float32(5.5777), float64(6.6777777777),
			"hello", date, uint8(7), uint16(8), uint32(9),
			[]bool{true, false, true}, []byte{1, 2, 3}, []int8{'a', 'b', 'c'},
			[]time.Time{date, date}, []float32{1.2, 2.3, 3.4}, []float64{1.2, 2.3, 3.4},
			[]int16{1, 2, 3}, []string{"hello", "world"}, []uint32{1, 2, 3}, []uint16{1, 2, 3},
			[]int32{1, 2, 3}, []int{4, 5, 6}, []uint{7, 8, 9}, []int64{10, 11, 13}, []uint64{20, 21, 23},
			int(100), uint(200), int64(300), uint64(400),
		}
		encoded, err := encodeWriteValues(values)
		if err != nil {
			t.Fatal(err)
		}
		out, err := c.writeItems(ctx, items, encoded)
		if err != nil || len(out) != len(items) {
			t.Fatalf("Write = %+v, %v", out, err)
		}
		for _, r := range out {
			if r.AddHRESULT != 0 || r.WriteHRESULT != 0 {
				t.Errorf("write status = %+v", r)
			}
		}
		c, err = connect(ctx)
		if err != nil {
			t.Fatal(err)
		}
		read, err := c.readItems(ctx, ReadDevice, items)
		if err != nil || len(read) != len(items) {
			t.Fatalf("Read = %+v, %v", read, err)
		}
		for i, r := range read {
			want := values[i]
			switch want.(type) {
			case time.Time:
				want = date.UTC()
			case []time.Time:
				want = []time.Time{date.UTC(), date.UTC()}
			}
			if !reflect.DeepEqual(r.Value, want) {
				t.Errorf("%s = %T(%v), want %T(%v)", r.Item, r.Value, r.Value, want, want)
			}
			requireGoodRead(t, r)
		}
	})
	run("Common", func(t *testing.T, ctx context.Context, c opcCall) {
		err := c.withCommon(ctx, func(common commonObject) error {
			ids, err := common.locales(ctx)
			if err != nil || len(ids) == 0 {
				return fmt.Errorf("QueryAvailableLocaleIDs = %v, %w", ids, err)
			}
			if err := common.setLocale(ctx, ids[0]); err != nil {
				return err
			}
			id, err := common.locale(ctx)
			if err != nil || id != ids[0] {
				return fmt.Errorf("GetLocaleID = %d, want %d: %v", id, ids[0], err)
			}
			description, err := common.errorString(ctx, 0xc0040001)
			if err != nil || description == "" {
				return fmt.Errorf("GetErrorString = %q, %v", description, err)
			}
			return common.setClientName(ctx, "Pure Go DCOM Integration Test")
		})
		err = errors.Join(err, c.release(ctx, c.root))
		if err != nil {
			t.Fatal(err)
		}
	})

	for _, version := range []int{1, 2} {
		v, _ := discoveryFor(version)
		name := "OPCEnumV1"
		if version == 2 {
			name = "OPCEnumV2"
		}
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			c, err := open(ctx, opcEnumCLSID, v.list)
			if err != nil {
				t.Fatal(err)
			}
			servers, err := c.listServers(ctx, v)
			if err != nil {
				t.Fatal(err)
			}
			const progID = "Matrikon.OPC.Simulation.1"
			found := false
			for _, s := range servers {
				found = found || s.ProgID == progID && s.CLSID == matrikonCLSID && s.Description != ""
			}
			if !found {
				t.Fatalf("missing simulator in %+v", servers)
			}
			c, err = open(ctx, opcEnumCLSID, v.list)
			if err != nil {
				t.Fatal(err)
			}
			id, err := c.resolveProgID(ctx, v, progID)
			if err != nil || id != matrikonCLSID {
				t.Fatalf("CLSIDFromProgID = %x, %v", id, err)
			}
		})
	}

}

func requireGoodRead(t *testing.T, r ReadResult) {
	t.Helper()
	if r.AddHRESULT != 0 || r.ReadHRESULT != 0 || r.Quality&0xc0 != 0xc0 || r.Timestamp == nil || r.Timestamp.IsZero() {
		t.Fatalf("expected good quality and timestamp: %+v", r)
	}
}
