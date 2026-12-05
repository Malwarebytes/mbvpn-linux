//go:build e2e && linux

package e2e

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/malwarebytes/mbvpn-linux/internal/rpc"
	"github.com/malwarebytes/mbvpn-linux/pkg/config"
	"github.com/malwarebytes/mbvpn-linux/pkg/remote"
	"gopkg.in/yaml.v3"
)

const trafficURL = "https://www.malwarebytes.com/"

type machineID string

func (id machineID) Get() (string, error) { return string(id), nil }

type liveTest struct {
	t               *testing.T
	key             string
	token           string
	machine         string
	api             remote.Holocron
	loginAttempted  bool
	logoutAttempted bool
	seatReleased    bool
}

func (s *liveTest) redact(text string) string {
	for _, secret := range []string{s.key, s.token, s.machine} {
		if secret != "" {
			text = strings.ReplaceAll(text, secret, "[redacted]")
		}
	}
	return text
}

func (s *liveTest) cli(args ...string) (string, error) {
	s.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Getenv("MBVPN_TEST_BINARY"), args...)
	out, err := cmd.CombinedOutput()
	return s.redact(string(out)), err
}

func (s *liveTest) mustCLI(name string, args ...string) string {
	s.t.Helper()
	out, err := s.cli(args...)
	if err != nil {
		s.t.Fatalf("%s failed: %v; output: %s", name, err, out)
	}
	return out
}

func readDaemonFile(name string) ([]byte, error) {
	path := filepath.Join("/var/lib/mbvpn/users", strconv.Itoa(os.Getuid()), "mbvpn", name)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	// The daemon owns this directory. Do not include file contents in errors.
	return exec.CommandContext(ctx, "sudo", "-n", "cat", path).Output()
}

func (s *liveTest) captureSession() error {
	data, err := readDaemonFile("config.yml")
	if err != nil {
		return errors.New("cannot read daemon session config")
	}
	var cfg config.Config
	if err := yaml.Unmarshal(data, &cfg); err != nil || cfg.InstallationToken == "" {
		return errors.New("daemon session has no installation token")
	}
	id, err := readDaemonFile("machine-id")
	if err != nil || strings.TrimSpace(string(id)) == "" {
		return errors.New("cannot read daemon machine ID")
	}
	s.token, s.machine = cfg.InstallationToken, strings.TrimSpace(string(id))
	s.api = remote.NewDefaultHolocron(machineID(s.machine))
	return nil
}

func statusLabel(status remote.DeviceStatus) string {
	switch status {
	case remote.DeviceStatusFree, remote.DeviceStatusLicenseExpired, remote.DeviceStatusLicenseGrace,
		remote.DeviceStatusLicensed, remote.DeviceStatusTrial, remote.DeviceStatusTrialExpired,
		remote.DeviceStatusUnknown, remote.DeviceStatusLicenseOnHold:
		return string(status)
	default:
		return "unexpected backend status"
	}
}

func (s *liveTest) seatStatus() (bool, string) {
	status, err := s.api.CheckDevice(s.token)
	if err != nil {
		return false, "backend status check failed"
	}
	return status.Status == remote.DeviceStatusFree || status.Status == remote.DeviceStatusUnknown, statusLabel(status.Status)
}

func (s *liveTest) waitSeatFree() (bool, string) {
	deadline := time.Now().Add(10 * time.Second)
	for {
		free, status := s.seatStatus()
		if free || time.Now().After(deadline) {
			return free, status
		}
		time.Sleep(time.Second)
	}
}

func (s *liveTest) cleanup() {
	if !s.loginAttempted || s.seatReleased {
		return
	}
	if !s.logoutAttempted {
		// Attempt disconnect even if connect failed partway through.
		if _, err := s.cli("disconnect"); err != nil {
			s.t.Error("cleanup: disconnect failed")
		}
		s.logoutAttempted = true
		if _, err := s.cli("logout"); err != nil {
			s.t.Error("cleanup: logout failed; retrying backend deactivation")
		}
	}
	if s.api == nil {
		s.t.Log("cleanup: could not confirm license release; check the test device manually")
		return
	}
	if free, _ := s.seatStatus(); free {
		s.t.Log("cleanup: backend confirmed license seat release")
		return
	}
	s.t.Log("cleanup: retrying backend deactivation")
	if _, err := s.api.DeactivateDevice(s.token); err != nil {
		s.t.Log("cleanup: backend deactivation retry failed")
	}
	if free, status := s.waitSeatFree(); !free {
		s.t.Errorf("cleanup: could not confirm the license seat was released: %s; manually deactivate the test device", status)
	} else {
		s.t.Log("cleanup: backend confirmed license seat release")
	}
}

type daemonStatus struct {
	Connections []struct {
		ServerName    string `json:"server_name"`
		InterfaceName string `json:"interface_name"`
	} `json:"connections"`
}

func status() (daemonStatus, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	var result daemonStatus
	err := (rpc.Client{Socket: "/run/mbvpn/mbvpnd.sock"}).Call(ctx, "status", nil, &result)
	return result, err
}

func selectServer() (string, error) {
	if selector := strings.TrimSpace(os.Getenv("MBVPN_TEST_SERVER")); selector != "" {
		return selector, nil
	}
	data, err := readDaemonFile("servers.json")
	if err != nil {
		return "", errors.New("cannot read the daemon's location cache")
	}
	var locations remote.VpnLocations
	if err := json.Unmarshal(data, &locations); err != nil {
		return "", errors.New("invalid location cache")
	}
	for _, country := range locations.Countries {
		for _, city := range country.Cities {
			for _, server := range city.Servers {
				if server.Hostname != "" && net.ParseIP(server.IPv4AddrIn).To4() != nil && server.PublicKey != "" {
					return server.Hostname, nil
				}
			}
		}
	}
	return "", errors.New("backend returned no usable VPN servers")
}

func wgValues(iface, field string) ([]string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "sudo", "-n", "wg", "show", iface, field).Output()
	if err != nil {
		return nil, err
	}
	return strings.Fields(string(out)), nil
}

func verifyTraffic(iface string) error {
	deadline := time.Now().Add(60 * time.Second)
	for time.Now().Before(deadline) {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		// Bind HTTPS to the WireGuard interface and bypass proxy environment
		// variables so a direct connection cannot produce a false positive.
		err := exec.CommandContext(ctx, "sudo", "-n", "curl", "--silent", "--show-error", "--fail", "--location", "--max-redirs", "5", "--noproxy", "*", "-4", "--interface", "if!"+iface, "--connect-timeout", "5", "--max-time", "12", "--output", "/dev/null", trafficURL).Run()
		cancel()
		if err == nil {
			handshake, hErr := wgValues(iface, "latest-handshakes")
			transfer, xErr := wgValues(iface, "transfer")
			if hErr == nil && xErr == nil && len(handshake) >= 2 && len(transfer) >= 3 {
				when, _ := strconv.ParseInt(handshake[1], 10, 64)
				rx, _ := strconv.ParseUint(transfer[1], 10, 64)
				tx, _ := strconv.ParseUint(transfer[2], 10, 64)
				if when > 0 && rx > 0 && tx > 0 {
					return nil
				}
			}
		}
		time.Sleep(time.Second)
	}
	return errors.New("HTTPS over WireGuard did not succeed with a handshake and traffic in 60 seconds")
}

func TestLiveVPN(t *testing.T) {
	key := strings.TrimSpace(os.Getenv("MBVPN_TEST_LICENSE_KEY"))
	if key == "" {
		t.Fatal("MBVPN_TEST_LICENSE_KEY is required")
	}
	backend := strings.TrimSpace(os.Getenv("MBVPN_HOLOCRON_URL"))
	u, err := url.Parse(backend)
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
		t.Fatal("MBVPN_HOLOCRON_URL must be an explicit HTTP(S) URL")
	}
	if os.Getenv("MBVPN_TEST_BINARY") == "" || os.Getenv("MBVPN_E2E_CONTAINER") != "1" {
		t.Fatal("run the live E2E suite with task test-e2e")
	}
	s := &liveTest{t: t, key: key}
	t.Cleanup(s.cleanup)

	initial, err := status()
	if err != nil || len(initial.Connections) != 0 {
		t.Fatal("test daemon must start with no connections")
	}
	output := s.mustCLI("status before login", "status")
	if !strings.Contains(output, "Session: not logged in.") || !strings.Contains(output, "No active connections.") {
		t.Fatalf("status did not report the logged-out state: %s", output)
	}
	t.Log("Activate test license")
	s.loginAttempted = true
	output = s.mustCLI("login", "login", "--key", key)
	if !strings.Contains(output, "Activated successfully!") {
		t.Fatalf("login did not report activation: %s", output)
	}
	if err := s.captureSession(); err != nil {
		t.Fatal(err)
	}
	licensed, err := s.api.CheckDevice(s.token)
	if err != nil || (licensed.Status != remote.DeviceStatusLicensed && licensed.Status != remote.DeviceStatusTrial) {
		t.Fatal("backend did not confirm an active license")
	}

	t.Log("Fetch real VPN locations")
	s.mustCLI("servers", "servers")
	server, err := selectServer()
	if err != nil {
		t.Fatal(err)
	}
	t.Log("Connect and verify traffic through the VPN")
	output = s.mustCLI("connect", "connect", server)
	connected, err := status()
	if err != nil || len(connected.Connections) != 1 || connected.Connections[0].InterfaceName == "" {
		t.Fatal("daemon did not report the expected connection")
	}
	data, err := readDaemonFile("servers.json")
	if err != nil {
		t.Fatal("cannot read the daemon's location cache")
	}
	var locations remote.VpnLocations
	if err := json.Unmarshal(data, &locations); err != nil {
		t.Fatal("invalid location cache")
	}
	matched := false
	for _, country := range locations.Countries {
		for _, city := range country.Cities {
			for _, server := range city.Servers {
				shortName, _, _ := strings.Cut(server.Hostname, ".")
				message := fmt.Sprintf("VPN connected: %s, %s (%s)", country.Name, city.Name, server.Hostname)
				if shortName == connected.Connections[0].ServerName && strings.Contains(output, message) {
					matched = true
				}
			}
		}
	}
	if !matched {
		t.Fatalf("connect did not report the selected server location: %s", output)
	}
	iface := connected.Connections[0].InterfaceName
	if err := verifyTraffic(iface); err != nil {
		t.Fatal(err)
	}
	output = s.mustCLI("status", "status")
	if !strings.Contains(output, "Session: logged in.") || !strings.Contains(output, "VPN interface up:") || !strings.Contains(output, "interface: "+iface) {
		t.Fatalf("status did not report the VPN interface: %s", output)
	}
	if !strings.Contains(output, "VPN detected by network check.") {
		t.Fatalf("status did not confirm VPN connectivity: %s", output)
	}

	t.Log("Disconnect and release the license seat")
	output = s.mustCLI("disconnect", "disconnect")
	if !strings.Contains(output, "VPN disconnected.") {
		t.Fatalf("disconnect did not report the removed connection: %s", output)
	}
	output = s.mustCLI("disconnect again", "disconnect")
	if !strings.Contains(output, "No active VPN connection.") {
		t.Fatalf("disconnect did not report the absence of connections: %s", output)
	}
	disconnected, err := status()
	if err != nil || len(disconnected.Connections) != 0 {
		t.Fatal("daemon still reports an active connection")
	}
	interfaces, err := net.Interfaces()
	if err != nil {
		t.Fatal("cannot inspect interfaces after disconnect")
	}
	for _, device := range interfaces {
		if device.Name == iface {
			t.Fatal("WireGuard interface still exists after disconnect")
		}
	}
	s.logoutAttempted = true
	s.mustCLI("logout", "logout")
	if free, status := s.waitSeatFree(); !free {
		t.Fatalf("backend did not confirm the license seat was released: %s; manually deactivate the test device", status)
	}
	s.seatReleased = true
	output = s.mustCLI("status after logout", "status")
	if !strings.Contains(output, "Session: not logged in.") {
		t.Fatalf("status did not report the logged-out state: %s", output)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	path := filepath.Join("/var/lib/mbvpn/users", strconv.Itoa(os.Getuid()), "mbvpn", "config.yml")
	if err := exec.CommandContext(ctx, "sudo", "-n", "test", "!", "-f", path).Run(); err != nil {
		t.Fatal("logout did not remove the daemon session config")
	}
	fmt.Println("Live VPN lifecycle completed successfully.")
}
