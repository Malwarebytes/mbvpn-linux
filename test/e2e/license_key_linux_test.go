//go:build e2e && linux

package e2e

import (
	"context"
	"net"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/malwarebytes/mbvpn-linux/internal/daemon"
	"github.com/malwarebytes/mbvpn-linux/internal/rpc"
	"github.com/malwarebytes/mbvpn-linux/pkg/config"
	"github.com/malwarebytes/mbvpn-linux/pkg/remote"
)

func TestLoginWithLicenseKey(t *testing.T) {
	key := os.Getenv("MBVPN_TEST_LICENSE_KEY")
	if strings.TrimSpace(key) == "" {
		t.Skip("MBVPN_TEST_LICENSE_KEY is not set")
	}
	if os.Getenv("MBVPN_HOLOCRON_URL") == "" {
		t.Skip("MBVPN_HOLOCRON_URL must be set explicitly for live activation")
	}
	group, err := user.LookupGroupId(strconv.Itoa(os.Getgid()))
	if err != nil {
		t.Fatal(err)
	}
	stateDir := t.TempDir()
	socket := filepath.Join(stateDir, "daemon.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	server := rpc.Server{Handler: &daemon.Service{Authorizer: daemon.Authorizer{Group: group.Name}, Paths: daemon.Paths{StateDir: stateDir}}}
	go func() { done <- server.Serve(listener, ctx) }()
	t.Cleanup(func() {
		cancel()
		listener.Close()
		if err := <-done; err != nil {
			t.Errorf("daemon server: %v", err)
		}
	})
	t.Setenv("MBVPN_SOCKET", socket)
	userDir := config.NewDirectoryProvider(filepath.Join(stateDir, "users", strconv.Itoa(os.Getuid())))
	cfg := config.NewYamlConfigProvider(userDir)
	api := remote.NewDefaultHolocron(config.NewConfigFileMachineIdProvider(userDir))
	var token string
	// Retain the token even if logout deletes local state, so a failed logout can
	// still be repaired without touching any existing daemon or user session.
	t.Cleanup(func() {
		if token == "" {
			token, _ = cfg.GetInstallationToken()
		}
		if token == "" {
			return
		}
		status, err := api.CheckDevice(token)
		if err == nil && status.Status != remote.DeviceStatusLicensed && status.Status != remote.DeviceStatusTrial {
			return
		}
		if _, err := api.DeactivateDevice(token); err != nil {
			t.Error("failed to release the test license seat")
		}
	})

	homeDir := t.TempDir()
	output, err := execCommand(t, []string{"login", "--key", key}, homeDir)
	if err != nil || !strings.Contains(output, "Activated successfully!") {
		t.Fatalf("license key login failed: %v; output: %s", err, strings.ReplaceAll(output, key, "[redacted]"))
	}
	token, err = cfg.GetInstallationToken()
	if err != nil || token == "" {
		t.Fatal("activation did not save an installation token")
	}
	output, err = execCommand(t, []string{"logout"}, homeDir)
	if err != nil {
		t.Fatalf("logout failed: %v; output: %s", err, output)
	}
	path, _ := userDir.GetConfigFile()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("logout did not remove the session config")
	}
	status, err := api.CheckDevice(token)
	if err != nil || status.Status == remote.DeviceStatusLicensed || status.Status == remote.DeviceStatusTrial {
		t.Error("logout did not confirm release of the license seat")
	}
}
