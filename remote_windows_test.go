package opcda

import (
	"fmt"
	"os"
	"runtime"
	"syscall"
	"testing"
	"time"

	"github.com/huskar-t/opcda/com"
	"github.com/stretchr/testify/require"
)

// A network-only Windows logon runs without the container console.
func runRemoteTests(m *testing.M) int {
	if path := os.Getenv("OPCDA_TEST_LOG"); path != "" {
		log, err := os.Create(path)
		if err != nil {
			panic(err)
		}
		defer log.Close()
		os.Stdout, os.Stderr = log, log
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	cfg := com.DefaultInitConfig()
	if os.Getenv("OPCDA_TEST_AUTH") == "none" {
		cfg.AuthLevel = com.RPC_C_AUTHN_LEVEL_NONE
	}
	fmt.Println("Initializing COM at authentication level", cfg.AuthLevel)
	if err := com.InitializeWithConfig(cfg); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	code := m.Run()
	fmt.Println("Uninitializing remote COM")
	com.Uninitialize()
	fmt.Println("Remote COM uninitialized")
	return code
}

// Run on a separate Windows client. Check OPCEnum directly so a successful
// registry fallback cannot hide an authentication failure.
func TestRemoteDCOM(t *testing.T) {
	host := os.Getenv("OPCDA_TEST_REMOTE_HOST")
	if host == "" {
		t.Skip("requires a remote Matrikon simulator")
	}
	require.False(t, com.IsLocal(host))
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	t.Logf("Connecting to %s from %s", host, runtime.GOARCH)
	servers, err := getServersFromOpcServerListV2(host)
	if os.Getenv("OPCDA_TEST_AUTH") == "none" {
		require.ErrorIs(t, err, syscall.Errno(0x80070005))
		require.ErrorContains(t, err, "enum classes of categories")
		t.Log("Anonymous OPCEnum call rejected as expected", err)
		return
	}
	require.NoError(t, err, "OPCEnum enumeration")
	clsid, err := getClsIDFromServerListV2(TestProgID, host, com.CLSCTX_REMOTE_SERVER)
	require.NoError(t, err, "OPCEnum CLSIDFromProgID")
	var found bool
	for _, info := range servers {
		if info.ProgID == TestProgID {
			require.Equal(t, clsid, info.ClsID)
			found = true
		}
	}
	require.True(t, found, "missing %s", TestProgID)
	t.Log("OPCEnum resolved", clsid)
	server, err := Connect(TestProgID, host)
	require.NoError(t, err)
	defer server.Disconnect()
	vendor, err := server.GetVendorInfo()
	require.NoError(t, err)
	t.Log("GetStatus", vendor)

	group, err := server.GetOPCGroups().Add("remote-read")
	require.NoError(t, err)
	items, errs, err := group.OPCItems().AddItems([]string{"Random.Int4"})
	require.NoError(t, err)
	require.NoError(t, errs[0])
	value, quality, _, err := items[0].Read(OPC_DS_DEVICE)
	require.NoError(t, err)
	require.NotNil(t, value)
	require.EqualValues(t, 0xc0, quality&0xc0)
	t.Log("Read", value, quality)
	changes := make(chan *DataChangeCallBackData, 8)
	require.NoError(t, group.RegisterDataChange(changes))
	select {
	case change := <-changes:
		require.NotNil(t, change)
		require.NoError(t, change.MasterErr)
		require.Len(t, change.Values, 1)
		require.NoError(t, change.Errors[0])
		require.EqualValues(t, 0xc0, change.Qualities[0]&0xc0)
		t.Log("DataChange", change.Values, change.Qualities)
	case <-time.After(20 * time.Second):
		t.Fatal("timed out waiting for a remote data change")
	}
}
