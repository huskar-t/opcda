package opcda

import (
	"fmt"
	"io"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/huskar-t/opcda/internal/dcom"
	"github.com/huskar-t/opcda/internal/dcom/auth"
	"github.com/stretchr/testify/require"
)

// runPureTests runs existing public API tests with native COM initialization
// omitted. Credentials are read from a file supplied by the lab runner.
func runPureTests(m *testing.M, address string) (int, error) {
	f, err := os.Open(os.Getenv("OPCDA_PURE_DCOM_PASSWORD_FILE"))
	if err != nil {
		return 2, fmt.Errorf("open lab credential file: %w", err)
	}
	b, err := io.ReadAll(io.LimitReader(f, 1027))
	_ = f.Close()
	if err != nil {
		return 2, err
	}
	pass := strings.TrimSuffix(strings.TrimSuffix(string(b), "\n"), "\r")
	credentials := auth.Credentials{Domain: os.Getenv("OPCDA_PURE_DCOM_DOMAIN"), User: os.Getenv("OPCDA_PURE_DCOM_USER"), Password: pass}
	if credentials.Domain == "" || credentials.User == "" || pass == "" || len(pass) > 1024 || strings.ContainsAny(pass, "\r\n") {
		return 2, fmt.Errorf("invalid pure Go DCOM lab credentials")
	}
	backend := &pureBackend{node: TestHost, address: address, credentials: credentials}
	if bind := os.Getenv("OPCDA_PURE_DCOM_CALLBACK_BIND"); bind != "" {
		ip, err := netip.ParseAddr(os.Getenv("OPCDA_PURE_DCOM_CALLBACK_IPV4"))
		port, portErr := strconv.ParseUint(os.Getenv("OPCDA_PURE_DCOM_CALLBACK_PORT"), 10, 16)
		if err != nil || portErr != nil {
			return 2, fmt.Errorf("invalid pure Go DCOM callback address")
		}
		backend.callbacks, err = dcom.NewCallbackHost(bind, ip, uint16(port), credentials)
		if err != nil {
			return 2, err
		}
		defer backend.callbacks.Close()
	}
	testConnectionBackend = backend
	fmt.Fprintln(os.Stderr, "Running the public OPC DA suite through the pure Go DCOM backend")
	return m.Run(), nil
}

func TestPureBackendSessionLifecycle(t *testing.T) {
	if testConnectionBackend == nil {
		t.Skip("requires the opt-in pure Go DCOM backend")
	}
	s, err := Connect(TestProgID, TestHost)
	require.NoError(t, err)
	t.Cleanup(func() { _ = s.Disconnect() })
	require.NotNil(t, s.pure)
	require.Nil(t, s.iServer)
	_, err = s.GetCurrentTime()
	require.NoError(t, err)
	_, _, _, err = s.QueryAvailableProperties(TestBoolItem)
	require.NoError(t, err)
	g, err := s.GetOPCGroups().Add("PureLifecycle")
	require.NoError(t, err)
	require.NotNil(t, g.pure)
	require.Nil(t, g.syncIO)
	i, err := g.OPCItems().AddItem(TestSyncWriteItem)
	require.NoError(t, err)
	_, _, _, err = i.Read(OPC_DS_DEVICE)
	require.NoError(t, err)
	require.NoError(t, s.Disconnect())
	require.NoError(t, s.Disconnect())
	_, err = s.GetCurrentTime()
	require.Error(t, err)
	_, _, _, err = i.Read(OPC_DS_DEVICE)
	require.Error(t, err)
}
