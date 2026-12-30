package opcda

import (
	"syscall"
	"testing"

	"github.com/huskar-t/opcda/com"
	"github.com/stretchr/testify/require"
	"golang.org/x/sys/windows"
)

func TestCollectServers(t *testing.T) {
	for _, tt := range []struct {
		name    string
		stop    error
		wantErr bool
	}{
		{"end of enumeration", syscall.Errno(1), false},
		{"access denied after one server", syscall.Errno(0x80070005), true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			calls := 0
			next := func(count uint32, id *windows.GUID, fetched *uint32) error {
				calls++
				if calls == 1 {
					*fetched = 1
					id.Data1 = 42
					return nil
				}
				return tt.stop
			}
			servers, err := collectServers("IOPCServerListV2", next, func(id *windows.GUID) (*ServerInfo, error) {
				return &ServerInfo{ClsID: id}, nil
			})
			if tt.wantErr {
				require.ErrorIs(t, err, tt.stop)
				require.Nil(t, servers)
				return
			}
			require.NoError(t, err)
			require.Len(t, servers, 1)
			require.EqualValues(t, 42, servers[0].ClsID.Data1)
		})
	}
}

func TestLookupPreservesUnderlyingErrors(t *testing.T) {
	node := TestHost
	if testConnectionBackend == nil {
		node = registryTestNode(t)
	}
	_, err := getClsID("OPCDA.Nonexistent.1", node, com.CLSCTX_REMOTE_SERVER)
	var code syscall.Errno
	require.ErrorAs(t, err, &code)
}
