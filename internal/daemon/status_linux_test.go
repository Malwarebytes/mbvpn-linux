//go:build linux

package daemon

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/malwarebytes/mbvpn-linux/pkg/config"
	"github.com/malwarebytes/mbvpn-linux/pkg/connections"
	"github.com/malwarebytes/mbvpn-linux/pkg/wireguard"
	log "github.com/sirupsen/logrus"
	"github.com/vishvananda/netlink"
)

func TestStatusWithWireGuard(t *testing.T) {
	if os.Getenv("MBVPN_TEST_NETWORK_NAMESPACE") != "1" {
		t.Skip("requires NET_ADMIN in an isolated network namespace")
	}
	var logs bytes.Buffer
	logger := log.StandardLogger()
	oldOutput := logger.Out
	logger.SetOutput(&logs)
	t.Cleanup(func() { logger.SetOutput(oldOutput) })
	var mode, requests atomic.Int32
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		switch mode.Load() {
		case 1:
			_, _ = w.Write([]byte(`{"data":{"vpnNetworkDetails":{"ip":"203.0.113.1","vpnEnabled":false}}}`))
		case 2:
			_, _ = w.Write([]byte(`{"data":{"vpnNetworkDetails":{"ip":"203.0.113.1"}}}`))
		case 3:
			w.WriteHeader(http.StatusServiceUnavailable)
		case 4:
			started <- struct{}{}
			<-release
			_, _ = w.Write([]byte(`{"data":{"vpnNetworkDetails":{"ip":"203.0.113.1","vpnEnabled":true}}}`))
		default:
			_, _ = w.Write([]byte(`{"data":{"vpnNetworkDetails":{"ip":"203.0.113.1","vpnEnabled":true,"geo":{"city":"New York","country":"US"}}}}`))
		}
	}))
	t.Cleanup(backend.Close)
	t.Cleanup(func() { close(release) })
	t.Setenv("MBVPN_HOLOCRON_URL", backend.URL)

	manager, err := wireguard.NewManager()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = manager.Close() })
	name, err := generateInterfaceName()
	if err != nil {
		t.Fatal(err)
	}
	publicKey, privateKey, err := generateKeys()
	if err != nil {
		t.Fatal(err)
	}
	peerKey, _, err := generateKeys()
	if err != nil {
		t.Fatal(err)
	}
	create := func() {
		t.Helper()
		if err := manager.CreateInterface(name); err != nil {
			t.Fatal(err)
		}
		if err := manager.Configure(name, wireguard.DeviceConfig{PrivateKey: privateKey.String(), Peers: []wireguard.PeerConfig{{PublicKey: peerKey.String(), Endpoint: "192.0.2.1:51820", AllowedIPs: []string{"0.0.0.0/0"}}}}); err != nil {
			t.Fatal(err)
		}
		if err := manager.SetInterfaceUp(name); err != nil {
			t.Fatal(err)
		}
	}
	create()
	t.Cleanup(func() { _ = manager.RemoveInterface(name) })

	svc := Service{Paths: Paths{StateDir: t.TempDir()}}
	store := connections.NewStore(config.NewDirectoryProvider(svc.Paths.UserConfigDir(42)))
	connection := connections.Connection{InterfaceName: name, ServerName: "server", DevicePublicKey: publicKey.String(), PeerPublicKey: peerKey.String()}
	if err := store.Save(connection); err != nil {
		t.Fatal(err)
	}
	checkStatus := func(uid uint32) statusResult {
		t.Helper()
		result, rpcErr := svc.status(uid)
		if rpcErr != nil {
			t.Fatal(rpcErr)
		}
		return result.(statusResult)
	}
	if other := checkStatus(43); len(other.Connections) != 0 || len(other.Inactive) != 0 || other.Network != nil || requests.Load() != 0 {
		t.Fatalf("another user's connection was exposed: %+v", other)
	}
	machineID, err := config.NewDirectoryProvider(svc.Paths.UserConfigDir(42)).GetMachineIDFile()
	if err != nil {
		t.Fatal(err)
	}
	if result := checkStatus(42); result.Network == nil || result.Network.VPNEnabled != nil || requests.Load() != 0 {
		t.Fatalf("missing machine ID should leave connectivity unknown: %+v", result)
	}
	if _, err := os.Stat(machineID); !os.IsNotExist(err) {
		t.Fatalf("status created a machine ID: %v", err)
	}
	if err := os.WriteFile(machineID, []byte("test-machine-id\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		mode    int32
		wantVPN *bool
	}{
		{0, new(true)}, {1, new(false)}, {2, nil}, {3, nil},
	} {
		mode.Store(tt.mode)
		result := checkStatus(42)
		if len(result.Connections) != 1 || result.Network == nil || (result.Network.VPNEnabled == nil) != (tt.wantVPN == nil) {
			t.Fatalf("mode %d: %+v", tt.mode, result)
		}
		if tt.wantVPN != nil && *result.Network.VPNEnabled != *tt.wantVPN {
			t.Fatalf("mode %d: %+v", tt.mode, result.Network)
		}
		if tt.mode == 0 && (result.Network.IP != "203.0.113.1" || result.Network.City != "New York" || result.Network.Country != "US") {
			t.Fatalf("network details not reported: %+v", result.Network)
		}
	}
	requestCount := requests.Load()
	wrong := connection
	wrong.PeerPublicKey = "other"
	if err := store.Save(wrong); err != nil {
		t.Fatal(err)
	}
	if result := checkStatus(42); len(result.Inactive) != 1 || result.Inactive[0].State != "unverified" || result.Network != nil {
		t.Fatalf("unverified interface: %+v", result)
	}
	if err := store.Save(connection); err != nil {
		t.Fatal(err)
	}
	link, err := netlink.LinkByName(name)
	if err != nil {
		t.Fatal(err)
	}
	if err := netlink.LinkSetDown(link); err != nil {
		t.Fatal(err)
	}
	if result := checkStatus(42); len(result.Inactive) != 1 || result.Inactive[0].State != "down" || result.Network != nil {
		t.Fatalf("down interface: %+v", result)
	}
	if requests.Load() != requestCount {
		t.Fatalf("network check ran for an inactive interface")
	}
	if err := manager.SetInterfaceUp(name); err != nil {
		t.Fatal(err)
	}

	mode.Store(4)
	type statusResponse struct {
		result any
		err    error
	}
	done := make(chan statusResponse, 1)
	go func() {
		result, err := svc.status(42)
		if err != nil {
			done <- statusResponse{err: err}
			return
		}
		done <- statusResponse{result: result}
	}()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("network check did not start")
	}
	disconnected := make(chan error, 1)
	go func() {
		_, err := svc.disconnect(context.Background(), 42, "", true)
		if err != nil {
			disconnected <- err
			return
		}
		disconnected <- nil
	}()
	select {
	case err := <-disconnected:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("disconnect blocked by network check")
	}
	// Restore the same record and interface to exercise the disconnect/reconnect ABA case.
	create()
	if err := store.Save(connection); err != nil {
		t.Fatal(err)
	}
	release <- struct{}{}
	select {
	case response := <-done:
		if response.err != nil {
			t.Fatal(response.err)
		}
		result := response.result.(statusResult)
		if len(result.Connections) != 1 || result.Network == nil || result.Network.VPNEnabled != nil {
			t.Fatalf("stale network observation was not discarded: %+v", result)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("status did not finish")
	}
	if err := manager.RemoveInterface(name); err != nil {
		t.Fatal(err)
	}
	if result := checkStatus(42); len(result.Inactive) != 1 || result.Inactive[0].State != "missing" || result.Network != nil {
		t.Fatalf("missing interface: %+v", result)
	}
	if remaining, err := store.List(); err != nil || len(remaining) != 1 {
		t.Fatalf("status modified records: %v, %v", remaining, err)
	}
	for _, want := range []string{"VPN network check unavailable", `reason="invalid backend response"`, `reason="backend error"`, "VPN network check discarded after connection changed"} {
		if !strings.Contains(logs.String(), want) {
			t.Errorf("missing diagnostic %q: %s", want, logs.String())
		}
	}
	for _, secret := range []string{"test-machine-id", "203.0.113.1", connection.DevicePublicKey, connection.PeerPublicKey} {
		if strings.Contains(logs.String(), secret) {
			t.Errorf("diagnostic exposed %q", secret)
		}
	}
}
