package opcda

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"testing"
	"time"

	"github.com/huskar-t/opcda/com"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
)

const TestProgID = "Matrikon.OPC.Simulation.1"

// Use a fixed expected CLSID because the remote client has no simulator installed.
const testCLSID = "{F8582CF2-88FB-11D0-B850-00C0F0104305}"

var TestHost = "localhost"
var testLocation = com.CLSCTX_LOCAL_SERVER

const TestServiceName = "MatrikonOPC Server for Simulation and Testing"
const TestBoolItem = "Bucket Brigade.Boolean"
const TestFloatItem = "Bucket Brigade.Real4"
const TestAsyncWriteItem = ".AsyncInt4"
const TestSyncWriteItem = ".SyncInt4"
const TestPropertyItem = ".PropInt4"
const TestWriteErrorItem = "Write Error.Int4"
const TestReadErrorItem = "Write Only.Int4"

func TestMain(m *testing.M) {
	if address := os.Getenv("OPCDA_PURE_DCOM_ADDR"); address != "" {
		if host := os.Getenv("OPCDA_TEST_REMOTE_HOST"); host != "" {
			TestHost = host
			testLocation = com.CLSCTX_REMOTE_SERVER
		}
		code, err := runPureTests(m, address)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
		}
		os.Exit(code)
	}
	if host := os.Getenv("OPCDA_TEST_REMOTE_HOST"); host != "" {
		TestHost = host
		testLocation = com.CLSCTX_REMOTE_SERVER
		os.Exit(runRemoteTests(m))
	}
	os.Exit(func() int {
		if err := com.Initialize(); err != nil {
			panic(err)
		}
		defer com.Uninitialize()
		return m.Run()
	}())
}
func TestServers(t *testing.T) {
	serverInfos, err := GetOPCServers(TestHost)
	assert.NoError(t, err)
	assert.Greater(t, len(serverInfos), 0)
	for i := 0; i < len(serverInfos); i++ {
		if serverInfos[i].ProgID == TestProgID {
			return
		}
	}
	t.Fatalf("not found progID %s", TestProgID)
}

func TestServersFromOpcV1(t *testing.T) {
	serverInfos, err := getServersFromOpcServerListV1(TestHost)
	assert.NoError(t, err)
	assert.Greater(t, len(serverInfos), 0)
	for i := 0; i < len(serverInfos); i++ {
		if serverInfos[i].ProgID == TestProgID {
			return
		}
	}
	t.Fatalf("not found progID %s", TestProgID)
}

func TestServersFromOpcV2(t *testing.T) {
	serverInfos, err := getServersFromOpcServerListV2(TestHost)
	assert.NoError(t, err)
	assert.Greater(t, len(serverInfos), 0)
	for i := 0; i < len(serverInfos); i++ {
		if serverInfos[i].ProgID == TestProgID {
			return
		}
	}
	t.Fatalf("not found progID %s", TestProgID)
}

func TestServersFromOPCMixed(t *testing.T) {
	serverInfosV1, err := getServersFromOpcServerListV1(TestHost)
	assert.NoError(t, err)
	assert.Greater(t, len(serverInfosV1), 0)
	serverInfosV2, err := getServersFromOpcServerListV2(TestHost)
	assert.NoError(t, err)
	assert.Greater(t, len(serverInfosV2), 0)
	assert.Equal(t, len(serverInfosV1), len(serverInfosV2))

	sort.Slice(serverInfosV1, func(i, j int) bool {
		return serverInfosV1[i].ProgID < serverInfosV1[j].ProgID
	})
	sort.Slice(serverInfosV2, func(i, j int) bool {
		return serverInfosV2[i].ProgID < serverInfosV2[j].ProgID
	})
	for i := 0; i < len(serverInfosV1); i++ {
		assert.Equal(t, serverInfosV1[i].ProgID, serverInfosV2[i].ProgID)
		assert.Equal(t, serverInfosV1[i].ClsStr, serverInfosV2[i].ClsStr)
		assert.Equal(t, serverInfosV1[i].ClsID, serverInfosV2[i].ClsID)
		assert.Empty(t, serverInfosV1[i].VerIndProgID)
		assert.NotEmpty(t, serverInfosV2[i].VerIndProgID)
	}
}

func TestOpcServer_GetLocaleID(t *testing.T) {
	server, err := Connect(TestProgID, TestHost)
	assert.NoError(t, err)
	defer func() {
		err = server.Disconnect()
		assert.NoError(t, err)
	}()
	localID, err := server.GetLocaleID()
	assert.NoError(t, err)
	assert.Equal(t, uint32(0x800), localID)
}

func TestOpcServer_GetStartTime(t *testing.T) {
	server, err := Connect(TestProgID, TestHost)
	assert.NoError(t, err)
	defer func() {
		err = server.Disconnect()
		assert.NoError(t, err)
	}()
	startTime, err := server.GetStartTime()
	assert.NoError(t, err)
	assert.False(t, startTime.IsZero())
	t.Log("startTime", startTime)
}

func TestOpcServer_GetCurrentTime(t *testing.T) {
	server, err := Connect(TestProgID, TestHost)
	assert.NoError(t, err)
	defer func() {
		err = server.Disconnect()
		assert.NoError(t, err)
	}()
	currentTime, err := server.GetCurrentTime()
	assert.NoError(t, err)
	assert.False(t, currentTime.IsZero())
	t.Log("currentTime", currentTime)
}

func TestOpcServer_GetLastUpdateTime(t *testing.T) {
	server, err := Connect(TestProgID, TestHost)
	assert.NoError(t, err)
	defer func() {
		err = server.Disconnect()
		assert.NoError(t, err)
	}()
	lastUpdateTime, err := server.GetLastUpdateTime()
	assert.NoError(t, err)
	assert.False(t, lastUpdateTime.IsZero())
	t.Log("lastUpdateTime", lastUpdateTime)
}

func TestOpcServer_GetMajorVersion(t *testing.T) {
	server, err := Connect(TestProgID, TestHost)
	assert.NoError(t, err)
	defer func() {
		err = server.Disconnect()
		assert.NoError(t, err)
	}()
	majorVersion, err := server.GetMajorVersion()
	assert.NoError(t, err)
	assert.GreaterOrEqual(t, majorVersion, uint16(0))
	t.Log("majorVersion", majorVersion)
}

func TestOpcServer_GetMinorVersion(t *testing.T) {
	server, err := Connect(TestProgID, TestHost)
	assert.NoError(t, err)
	defer func() {
		err = server.Disconnect()
		assert.NoError(t, err)
	}()
	minorVersion, err := server.GetMinorVersion()
	assert.NoError(t, err)
	assert.GreaterOrEqual(t, minorVersion, uint16(0))
	t.Log("minorVersion", minorVersion)
}

func TestOpcServer_GetBuildNumber(t *testing.T) {
	server, err := Connect(TestProgID, TestHost)
	assert.NoError(t, err)
	defer func() {
		err = server.Disconnect()
		assert.NoError(t, err)
	}()
	buildNumber, err := server.GetBuildNumber()
	assert.NoError(t, err)
	assert.GreaterOrEqual(t, buildNumber, uint16(0))
	t.Log("buildNumber", buildNumber)
}

func TestOpcServer_GetVendorInfo(t *testing.T) {
	server, err := Connect(TestProgID, TestHost)
	assert.NoError(t, err)
	defer func() {
		err = server.Disconnect()
		assert.NoError(t, err)
	}()
	vendorInfo, err := server.GetVendorInfo()
	assert.NoError(t, err)
	assert.NotEmpty(t, vendorInfo)
	t.Log("vendorInfo", vendorInfo)
}

func TestOpcServer_GetServerState(t *testing.T) {
	server, err := Connect(TestProgID, TestHost)
	assert.NoError(t, err)
	defer func() {
		err = server.Disconnect()
		assert.NoError(t, err)
	}()
	status, err := server.GetServerState()
	assert.NoError(t, err)
	assert.Equal(t, OPC_STATUS_RUNNING, status)
	t.Log("status", status)
}

// SetLocaleID
func TestOpcServer_SetLocaleID(t *testing.T) {
	server, err := Connect(TestProgID, TestHost)
	assert.NoError(t, err)
	defer func() {
		err = server.Disconnect()
		assert.NoError(t, err)
	}()
	ids, err := server.QueryAvailableLocaleIDs()
	assert.NoError(t, err)
	assert.Greater(t, len(ids), 0)
	err = server.SetLocaleID(ids[0])
	assert.NoError(t, err)
	localID, err := server.GetLocaleID()
	assert.NoError(t, err)
	assert.Equal(t, ids[0], localID)
}

func TestOpcServer_GetBandwidth(t *testing.T) {
	server, err := Connect(TestProgID, TestHost)
	assert.NoError(t, err)
	defer func() {
		err = server.Disconnect()
		assert.NoError(t, err)
	}()
	bandwidth, err := server.GetBandwidth()
	assert.NoError(t, err)
	assert.GreaterOrEqual(t, bandwidth, uint32(0))
	t.Log("bandwidth", bandwidth)
}

func TestOpcServer_OPCGroups(t *testing.T) {
	server, err := Connect(TestProgID, TestHost)
	assert.NoError(t, err)
	defer func() {
		err = server.Disconnect()
		assert.NoError(t, err)
	}()
	groups := server.GetOPCGroups()
	assert.NotNil(t, groups)
}

// GetServerName
func TestOpcServer_GetServerName(t *testing.T) {
	server, err := Connect(TestProgID, TestHost)
	assert.NoError(t, err)
	defer func() {
		err = server.Disconnect()
		assert.NoError(t, err)
	}()
	serverName := server.GetServerName()
	assert.Equal(t, TestProgID, serverName)
}

// GetServerNode
func TestOpcServer_GetServerNode(t *testing.T) {
	server, err := Connect(TestProgID, TestHost)
	assert.NoError(t, err)
	defer func() {
		err = server.Disconnect()
		assert.NoError(t, err)
	}()
	serverNode := server.GetServerNode()
	assert.Equal(t, TestHost, serverNode)
}

// GetClientName
func TestOpcServer_GetClientName(t *testing.T) {
	server, err := Connect(TestProgID, TestHost)
	assert.NoError(t, err)
	defer func() {
		err = server.Disconnect()
		assert.NoError(t, err)
	}()
	err = server.SetClientName("test")
	assert.NoError(t, err)
	clientName := server.GetClientName()
	assert.Equal(t, "test", clientName)
}

func TestOpcServer_QueryAvailableProperties(t *testing.T) {
	server, err := Connect(TestProgID, TestHost)
	assert.NoError(t, err)
	defer func() {
		err = server.Disconnect()
		assert.NoError(t, err)
	}()
	ppPropertyIDs, ppDescriptions, ppvtDataTypes, err := server.QueryAvailableProperties(TestPropertyItem)
	assert.NoError(t, err)
	assert.Greater(t, len(ppPropertyIDs), 0)
	assert.Greater(t, len(ppDescriptions), 0)
	assert.Greater(t, len(ppvtDataTypes), 0)
	t.Log(ppPropertyIDs, ppDescriptions, ppvtDataTypes)
}

// GetItemProperties
func TestOpcServer_GetItemProperties(t *testing.T) {
	server, err := Connect(TestProgID, TestHost)
	assert.NoError(t, err)
	defer func() {
		err = server.Disconnect()
		assert.NoError(t, err)
	}()
	ppPropertyIDs, ppDescriptions, ppvtDataTypes, err := server.QueryAvailableProperties(TestPropertyItem)
	assert.NoError(t, err)
	assert.Greater(t, len(ppPropertyIDs), 0)
	assert.Greater(t, len(ppDescriptions), 0)
	assert.Greater(t, len(ppvtDataTypes), 0)
	t.Log(ppPropertyIDs, ppDescriptions, ppvtDataTypes)
	properties, errors, err := server.GetItemProperties(TestPropertyItem, ppPropertyIDs)
	assert.NoError(t, err)
	assert.Greater(t, len(properties), 0)
	assert.Greater(t, len(errors), 0)
	assert.Equal(t, len(properties), len(errors))
	for i := 0; i < len(properties); i++ {
		assert.NoError(t, errors[i])
	}
	t.Log(properties)
}

func TestOpcServer_GetItemPropertiesPartialSuccess(t *testing.T) {
	server, err := Connect(TestProgID, TestHost)
	require.NoError(t, err)
	defer server.Disconnect()
	ids, _, _, err := server.QueryAvailableProperties(TestPropertyItem)
	require.NoError(t, err)
	require.NotEmpty(t, ids)
	values, errs, err := server.GetItemProperties(TestPropertyItem, []uint32{ids[0], 0xffffffff})
	require.NoError(t, err)
	require.Len(t, values, 2)
	require.Len(t, errs, 2)
	require.NoError(t, errs[0])
	require.Error(t, errs[1])
}

// LookupItemIDs The simulator does not support
func TestOpcServer_LookupItemIDs(t *testing.T) {
	server, err := Connect(TestProgID, TestHost)
	assert.NoError(t, err)
	defer func() {
		err = server.Disconnect()
		assert.NoError(t, err)
	}()
	ppPropertyIDs, ppDescriptions, ppvtDataTypes, err := server.QueryAvailableProperties(TestBoolItem)
	assert.NoError(t, err)
	assert.Equal(t, len(ppPropertyIDs), 14)
	assert.Equal(t, len(ppDescriptions), 14)
	assert.Equal(t, len(ppvtDataTypes), 14)
	//t.Log(ppPropertyIDs, ppDescriptions, ppvtDataTypes)
	itemIDs, errors, err := server.LookupItemIDs(TestBoolItem, ppPropertyIDs)
	assert.NoError(t, err)
	assert.Equal(t, len(itemIDs), 14)
	assert.Equal(t, len(errors), 14)
	assert.Equal(t, len(itemIDs), len(errors))
	for i := 0; i < 9; i++ {
		//[0xc0040203]: The server does not recognise the passed property ID or the string was not recognized as an area name.
		assert.Error(t, errors[i])
	}
	expected := []string{
		"Triangle Waves.Boolean",
		"Square Waves.Boolean",
		"Saw-toothed Waves.Boolean",
		"Random.Boolean",
		"Bucket Brigade.Boolean",
	}
	for i := 9; i < 14; i++ {
		assert.Equal(t, expected[i-9], itemIDs[i])
	}
}

func TestOPCGroup_AddItems(t *testing.T) {
	server, err := Connect(TestProgID, TestHost)
	assert.NoError(t, err)
	defer func() {
		err = server.Disconnect()
		assert.NoError(t, err)
	}()
	groups := server.GetOPCGroups()
	assert.NotNil(t, groups)
	group, err := groups.Add("test")
	assert.NoError(t, err)
	assert.NotNil(t, group)
	assert.Equal(t, "test", group.groupName)
	items := group.OPCItems()
	itemList, errors, err := items.AddItems([]string{TestBoolItem, "x.x"})
	assert.NoError(t, err)
	hasError := false

	for i := 0; i < len(errors); i++ {
		if errors[i] != nil {
			hasError = true
		}
	}
	assert.Equal(t, 2, len(itemList))
	assert.NotNil(t, itemList[0])
	assert.Nil(t, itemList[1])
	assert.True(t, hasError)
}

func TestOPCGroup_AddItems_Success(t *testing.T) {
	server, err := Connect(TestProgID, TestHost)
	assert.NoError(t, err)
	defer func() {
		err = server.Disconnect()
		assert.NoError(t, err)
	}()
	groups := server.GetOPCGroups()
	assert.NotNil(t, groups)
	group, err := groups.Add("test")
	assert.NoError(t, err)
	assert.NotNil(t, group)
	assert.Equal(t, "test", group.groupName)
	items := group.OPCItems()
	itemList, errors, err := items.AddItems([]string{TestBoolItem, TestFloatItem})
	assert.NoError(t, err)
	assert.Equal(t, 2, len(itemList))
	assert.Equal(t, 2, len(errors))
	for i := 0; i < 1; i++ {
		assert.NoError(t, errors[i])
	}
	assert.NoError(t, err)
	assert.NotNil(t, items)
	assert.Equal(t, TestBoolItem, itemList[0].tag)
	time.Sleep(time.Millisecond * 10)
	value, quality, ts, err := itemList[1].Read(OPC_DS_CACHE)
	assert.NoError(t, err)
	t.Log(value)
	t.Log(quality)
	t.Log(ts)
}

func TestOPCServer_RegisterServerShutDown(t *testing.T) {
	if testLocation == com.CLSCTX_REMOTE_SERVER {
		testRemoteShutdown(t)
		return
	}

	manager, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_CONNECT)
	require.NoError(t, err)
	defer windows.CloseServiceHandle(manager)
	handle, err := windows.OpenService(manager, windows.StringToUTF16Ptr(TestServiceName),
		windows.SERVICE_QUERY_STATUS|windows.SERVICE_START|windows.SERVICE_STOP)
	require.NoError(t, err)
	service := &mgr.Service{Name: TestServiceName, Handle: handle}
	defer service.Close()

	server, err := Connect(TestProgID, TestHost)
	require.NoError(t, err)
	// After restart the subscription belongs to the previous server process.
	defer func() { assert.Error(t, server.Disconnect()) }()
	ch := make(chan string, 1)
	require.NoError(t, server.RegisterServerShutDown(ch))
	_, err = service.Control(svc.Stop)
	require.NoError(t, err)
	waitFor := func(state svc.State) {
		require.Eventually(t, func() bool {
			status, err := service.Query()
			return err == nil && status.State == state
		}, 30*time.Second, 250*time.Millisecond, "waiting for simulator state %v", state)
	}
	defer func() {
		waitFor(svc.Stopped)
		require.NoError(t, service.Start())
		waitFor(svc.Running)
		recovered, err := Connect(TestProgID, TestHost)
		require.NoError(t, err)
		defer func() { assert.NoError(t, recovered.Disconnect()) }()
		state, err := recovered.GetServerState()
		require.NoError(t, err)
		require.Equal(t, OPC_STATUS_RUNNING, state)
	}()
	select {
	case reason := <-ch:
		t.Log(reason)
	case <-time.After(20 * time.Second):
		t.Fatal("timed out waiting for the server shutdown callback")
	}
}

// The host restarts the simulator after the remote client has subscribed.
func testRemoteShutdown(t *testing.T) {
	t.Helper()
	signals := os.Getenv("OPCDA_TEST_SIGNALS")
	require.NotEmpty(t, signals)

	server, err := Connect(TestProgID, TestHost)
	require.NoError(t, err)

	defer server.Disconnect()
	ch := make(chan string, 1)
	require.NoError(t, server.RegisterServerShutDown(ch))
	require.NoError(t, os.WriteFile(filepath.Join(signals, "restart-request"), nil, 0600))

	select {
	case reason := <-ch:
		t.Log("Remote shutdown callback received", reason)
	case <-time.After(30 * time.Second):
		t.Fatal("timed out waiting for the remote shutdown callback")
	}

	// Disconnect goes through the public teardown path after restart.

	require.Eventually(t, func() bool {
		_, err := os.Stat(filepath.Join(signals, "restart-complete"))
		return err == nil
	}, 40*time.Second, 250*time.Millisecond, "waiting for the host to restart the simulator")
	require.Error(t, server.Disconnect(), "the old server cannot unadvise the shutdown callback")
	recovered, err := Connect(TestProgID, TestHost)
	require.NoError(t, err)
	require.NoError(t, recovered.Disconnect())
}

func registryTestNode(t *testing.T) string {
	t.Helper()
	if testLocation == com.CLSCTX_REMOTE_SERVER {
		return TestHost
	}
	name, err := windows.ComputerName()
	require.NoError(t, err)
	return name
}

func Test_getClsIDFromReg(t *testing.T) {
	if testConnectionBackend != nil {
		t.Skip("tests native Windows registry discovery")
	}
	id, err := windows.GUIDFromString(testCLSID)
	if err != nil {
		t.Fatal(err)
	}
	node := registryTestNode(t)
	type args struct {
		progID string
		node   string
	}

	tests := []struct {
		name    string
		args    args
		want    *windows.GUID
		wantErr assert.ErrorAssertionFunc
	}{
		{
			name: "normal",
			args: args{
				progID: TestProgID,
				node:   node,
			},
			want:    &id,
			wantErr: assert.NoError,
		},
		{
			name: "wrong node",
			args: args{
				progID: TestProgID,
				node:   "wrong",
			},
			want:    nil,
			wantErr: assert.Error,
		},
		{
			name: "wrong progID",
			args: args{
				progID: "wrong",
				node:   node,
			},
			want:    nil,
			wantErr: assert.Error,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := getClsIDFromReg(tt.args.progID, tt.args.node)
			if !tt.wantErr(t, err, fmt.Sprintf("getClsIDFromReg(%v, %v)", tt.args.progID, tt.args.node)) {
				return
			}
			assert.Equalf(t, tt.want, got, "getClsIDFromReg(%v, %v)", tt.args.progID, tt.args.node)
		})
	}
}

func Test_getClsIDFromServerList(t *testing.T) {
	id, err := windows.GUIDFromString(testCLSID)
	if err != nil {
		t.Fatal(err)
	}
	type args struct {
		progID   string
		node     string
		location com.CLSCTX
	}
	tests := []struct {
		name    string
		args    args
		want    *windows.GUID
		wantErr assert.ErrorAssertionFunc
	}{
		{
			name: "Test with valid progID and node",
			args: args{
				progID:   TestProgID,
				node:     TestHost,
				location: testLocation,
			},
			want:    &id,
			wantErr: assert.NoError,
		},
		{
			name: "Test with invalid progID",
			args: args{
				progID:   "InvalidProgID",
				node:     TestHost,
				location: testLocation,
			},
			want:    nil,
			wantErr: assert.Error,
		},
		{
			name: "Test with invalid node",
			args: args{
				progID:   TestProgID,
				node:     "InvalidNode",
				location: com.CLSCTX_REMOTE_SERVER,
			},
			want:    nil,
			wantErr: assert.Error,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := getClsIDFromServerListV2(tt.args.progID, tt.args.node, tt.args.location)
			if !tt.wantErr(t, err, fmt.Sprintf("getClsIDFromServerListV2(%v, %v, %v)", tt.args.progID, tt.args.node, tt.args.location)) {
				return
			}
			assert.Equalf(t, tt.want, got, "getClsIDFromServerListV2(%v, %v, %v)", tt.args.progID, tt.args.node, tt.args.location)
		})
	}
}

func Test_getClsIDFromServerListV1(t *testing.T) {
	id, err := windows.GUIDFromString(testCLSID)
	if err != nil {
		t.Fatal(err)
	}
	type args struct {
		progID   string
		node     string
		location com.CLSCTX
	}
	tests := []struct {
		name    string
		args    args
		want    *windows.GUID
		wantErr assert.ErrorAssertionFunc
	}{
		{
			name: "Test with valid progID and node",
			args: args{
				progID:   TestProgID,
				node:     TestHost,
				location: testLocation,
			},
			want:    &id,
			wantErr: assert.NoError,
		},
		{
			name: "Test with invalid progID",
			args: args{
				progID:   "InvalidProgID",
				node:     TestHost,
				location: testLocation,
			},
			want:    nil,
			wantErr: assert.Error,
		},
		{
			name: "Test with invalid node",
			args: args{
				progID:   TestProgID,
				node:     "InvalidNode",
				location: com.CLSCTX_REMOTE_SERVER,
			},
			want:    nil,
			wantErr: assert.Error,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := getClsIDFromServerListV1(tt.args.progID, tt.args.node, tt.args.location)
			if !tt.wantErr(t, err, fmt.Sprintf("getClsIDFromServerListV1(%v, %v, %v)", tt.args.progID, tt.args.node, tt.args.location)) {
				return
			}
			assert.Equalf(t, tt.want, got, "getClsIDFromServerListV1(%v, %v, %v)", tt.args.progID, tt.args.node, tt.args.location)
		})
	}
}

func Test_getServersFromReg(t *testing.T) {
	if testConnectionBackend != nil {
		t.Skip("tests native Windows registry discovery")
	}
	node := registryTestNode(t)
	servers, err := getServersFromReg(node)
	assert.NoError(t, err)
	assert.NotEmpty(t, servers)
	for _, server := range servers {
		t.Log(server)
	}
}
