//go:build linux

package daemon

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"sync/atomic"
	"testing"

	"github.com/malwarebytes/mbvpn-linux/internal/rpc"
	"github.com/malwarebytes/mbvpn-linux/pkg/config"
	"github.com/malwarebytes/mbvpn-linux/pkg/remote"
	"github.com/malwarebytes/mbvpn-linux/pkg/servers"
)

func TestConnectSingleMachineConnection(t *testing.T) {
	if os.Getenv("MBVPN_TEST_NETWORK_NAMESPACE") != "1" {
		t.Skip("requires NET_ADMIN in an isolated network namespace")
	}
	var requests atomic.Int32
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		_, _ = w.Write([]byte(`{"data":{"vpnRegisterPublicKey":{"ipv4":"10.88.0.2/32","ipv6":"fd00:88::2/128"}}}`))
	}))
	defer backend.Close()
	t.Setenv("MBVPN_HOLOCRON_URL", backend.URL)

	svc := Service{Paths: Paths{StateDir: t.TempDir()}}
	names := make([]string, 2)
	locations := &remote.VpnLocations{Countries: []remote.Country{{Code: "US", Name: "United States", Cities: []remote.City{{Name: "Test"}}}}}
	for i, uid := range []uint32{42, 43} {
		name, err := generateInterfaceName()
		if err != nil {
			t.Fatal(err)
		}
		names[i] = name
		publicKey, _, err := generateKeys()
		if err != nil {
			t.Fatal(err)
		}
		locations.Countries[0].Cities[0].Servers = append(locations.Countries[0].Cities[0].Servers, remote.Server{
			Hostname: name + ".example.com", IPv4AddrIn: "192.0.2.1", PublicKey: publicKey.String(),
		})
		dir := config.NewDirectoryProvider(svc.Paths.UserConfigDir(uid))
		if err := config.NewYamlConfigProvider(dir).StoreInstallationToken("token"); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _, _ = svc.disconnect(context.Background(), uid, "", true) })
	}
	for _, uid := range []uint32{42, 43} {
		dir := config.NewDirectoryProvider(svc.Paths.UserConfigDir(uid))
		if err := servers.NewDefaultServerStorage(dir).Save(locations); err != nil {
			t.Fatal(err)
		}
	}
	type result struct {
		uid uint32
		err *rpc.Error
	}
	results := make(chan result, 2)
	start := make(chan struct{})
	for i, uid := range []uint32{42, 43} {
		go func() {
			<-start
			_, err := svc.connect(context.Background(), uid, names[i])
			results <- result{uid: uid, err: err}
		}()
	}
	close(start)
	var winner, loser uint32
	for range 2 {
		result := <-results
		if result.err == nil {
			winner = result.uid
		} else if result.err.Code == "already_connected" {
			loser = result.uid
		} else {
			t.Fatalf("connect for uid %d failed: %v", result.uid, result.err)
		}
	}
	if winner == 0 || loser == 0 || requests.Load() != 1 {
		t.Fatalf("winner = %d, loser = %d, backend requests = %d", winner, loser, requests.Load())
	}
	for _, name := range names {
		if _, err := svc.connect(context.Background(), winner, name); err == nil || err.Code != "already_connected" {
			t.Fatalf("second connection from owner to %s: %v", name, err)
		}
	}
	if _, err := svc.disconnect(context.Background(), winner, "", true); err != nil {
		t.Fatalf("disconnect: %v", err)
	}
	if _, err := svc.connect(context.Background(), loser, names[0]); err != nil {
		t.Fatalf("connect after disconnect: %v", err)
	}
	if requests.Load() != 2 {
		t.Fatalf("backend requests = %d, want 2", requests.Load())
	}
}
