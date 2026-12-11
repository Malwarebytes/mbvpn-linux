package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/malwarebytes/mbvpn-linux/internal/rpc"
	"github.com/malwarebytes/mbvpn-linux/pkg/config"
)

// TestCLIProcess runs the real entry point in a subprocess so exit codes and
// output written directly to stdout or stderr can be tested.
func TestCLIProcess(t *testing.T) {
	if os.Getenv("MBVPN_TEST_CLI_PROCESS") != "1" {
		return
	}
	for i, arg := range os.Args {
		if arg == "--" {
			os.Args = append([]string{"mbvpn"}, os.Args[i+1:]...)
			Execute()
			os.Exit(0)
		}
	}
	t.Fatal("missing argument separator")
}

func TestCLIExecution(t *testing.T) {
	type testCase struct {
		name        string
		args        []string
		exitCode    int
		stdoutHas   []string
		stderrHas   []string
		stdoutLacks []string
		stderrLacks []string
	}
	tests := []testCase{
		{
			name:        "root help",
			args:        []string{"--help"},
			stdoutHas:   []string{"Usage:", "Available Commands:", "mbvpn", "connect", "version", "completion"},
			stdoutLacks: []string{"--version", "Generates manpages"},
		},
		{
			name:      "subcommand help",
			args:      []string{"connect", "--help"},
			stdoutHas: []string{"Usage:", "mbvpn connect <server>", "Server Specification Options"},
		},
		{
			name:        "login help",
			args:        []string{"login", "--help"},
			stdoutHas:   []string{"mbvpn login --code MB-XXXXXX", "shell history and process listings"},
			stdoutLacks: []string{"--key"},
		},
		{
			name:      "alias help",
			args:      []string{"c", "--help"},
			stdoutHas: []string{"mbvpn connect", "Server Specification Options"},
		},
		{
			name:        "invalid flag",
			args:        []string{"--not-a-flag"},
			exitCode:    1,
			stderrHas:   []string{"Error:", "--not-a-flag"},
			stderrLacks: []string{"Usage:"},
		},
		{
			name:        "missing argument",
			args:        []string{"connect"},
			exitCode:    1,
			stderrHas:   []string{"Error:", "server or location is required", "mbvpn connect US", "mbvpn servers"},
			stderrLacks: []string{"Usage:"},
		},
		{
			name:        "too many connect arguments",
			args:        []string{"connect", "one", "two"},
			exitCode:    1,
			stderrHas:   []string{"Error:", "received 2"},
			stderrLacks: []string{"VPN daemon"},
		},
		{
			name:        "too many disconnect arguments",
			args:        []string{"disconnect", "one", "two"},
			exitCode:    1,
			stderrHas:   []string{"Error:", "received 2"},
			stderrLacks: []string{"VPN daemon"},
		},
		{
			name:      "conflicting login flags",
			args:      []string{"login", "--code", "abc", "--key", "xyz"},
			exitCode:  1,
			stderrHas: []string{"Error:", "code", "key"},
		},
		{
			name:      "version command",
			args:      []string{"version"},
			stdoutHas: []string{"v" + config.Version + "\n"},
		},
		{
			name:      "version flag remains unsupported",
			args:      []string{"--version"},
			exitCode:  1,
			stderrHas: []string{"--version"},
		},
		{
			name:      "completion",
			args:      []string{"completion", "bash"},
			stdoutHas: []string{"bash completion", "__mbvpn"},
		},
	}
	for _, command := range []string{"login", "logout", "servers", "countries", "cities", "status", "version"} {
		tests = append(tests, testCase{
			name:        command + " rejects positional arguments",
			args:        []string{command, "extra"},
			exitCode:    1,
			stderrHas:   []string{"Error:", "extra"},
			stderrLacks: []string{"VPN daemon"},
		})
	}
	errorTest := testCase{
		name:      "daemon connection error",
		args:      []string{"status"},
		exitCode:  1,
		stderrHas: []string{"VPN daemon is unavailable", "mbvpnd.service"},
	}
	if config.Debug() {
		errorTest.stderrHas = append(errorTest.stderrHas, "Error details: connect to mbvpnd")
	} else {
		errorTest.stderrLacks = append(errorTest.stderrLacks, "Error details:")
	}
	tests = append(tests, errorTest)

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir, err := os.MkdirTemp("", "mbvpn-")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { os.RemoveAll(dir) })
			args := append([]string{"-test.run=^TestCLIProcess$", "--"}, tt.args...)
			command := exec.Command(os.Args[0], args...)
			command.Env = append(os.Environ(), "MBVPN_TEST_CLI_PROCESS=1", "NO_COLOR=1", "TERM=dumb", "MBVPN_SOCKET="+filepath.Join(dir, "missing.sock"))
			var stdout, stderr bytes.Buffer
			command.Stdout = &stdout
			command.Stderr = &stderr
			err = command.Run()
			if tt.exitCode == 0 && err != nil {
				t.Fatalf("unexpected error: %v\nstderr: %s", err, stderr.String())
			}
			if tt.exitCode != 0 {
				exitErr, ok := err.(*exec.ExitError)
				if !ok || exitErr.ExitCode() != tt.exitCode {
					t.Fatalf("expected exit code %d, got %v\nstderr: %s", tt.exitCode, err, stderr.String())
				}
			}
			for _, stream := range []struct {
				name  string
				value string
				has   []string
				lacks []string
			}{
				{"stdout", stdout.String(), tt.stdoutHas, tt.stdoutLacks},
				{"stderr", stderr.String(), tt.stderrHas, tt.stderrLacks},
			} {
				if strings.Contains(stream.value, "\x1b[") {
					t.Errorf("%s contains ANSI escapes with NO_COLOR: %q", stream.name, stream.value)
				}
				for _, want := range stream.has {
					if !strings.Contains(stream.value, want) {
						t.Errorf("%s does not contain %q: %q", stream.name, want, stream.value)
					}
				}
				for _, unwanted := range stream.lacks {
					if strings.Contains(stream.value, unwanted) {
						t.Errorf("%s unexpectedly contains %q: %q", stream.name, unwanted, stream.value)
					}
				}
			}
		})
	}
}

func TestCLIDaemonCommandOutput(t *testing.T) {
	tests := []struct {
		name   string
		args   []string
		method string
		params string
		result string
		output string
	}{
		{"connect", []string{"connect", "US"}, "connect", `{"selector":"US"}`, `{"country":"United States","city":"New York","hostname":"vpn01.us.example.com"}`, "✔ VPN connected: United States, New York (vpn01.us.example.com)\n"},
		{"connect old daemon", []string{"connect", "US"}, "connect", `{"selector":"US"}`, `{"state":"connected","server":"US"}`, "✔ VPN connected using selection: US\n"},
		{"connect partial details", []string{"connect", "US"}, "connect", `{"selector":"US"}`, `{"country":"United States","hostname":"vpn01.us.example.com"}`, "✔ VPN connected: United States, Unknown city (vpn01.us.example.com)\n"},
		{"disconnect all", []string{"disconnect"}, "disconnect", `{"all_owned":true,"server":""}`, `{}`, "✔ Disconnect request completed.\n"},
		{"disconnect active", []string{"disconnect"}, "disconnect", `{"all_owned":true,"server":""}`, `{"disconnected":true}`, "✔ VPN disconnected.\n"},
		{"disconnect inactive", []string{"disconnect"}, "disconnect", `{"all_owned":true,"server":""}`, `{"disconnected":false}`, "No active VPN connection.\n"},
		{"disconnect server", []string{"disconnect", "example"}, "disconnect", `{"all_owned":false,"server":"example"}`, `{"disconnected":false}`, "No active VPN connection matches \"example\".\n"},
		{"logout", []string{"logout"}, "logout", `null`, `{}`, "✔ Logged out; local session removed.\n"},
		{"logout warning", []string{"logout"}, "logout", `null`, `{"deactivation_unconfirmed":true}`, "✔ Logged out; local session removed.\n⚠ Backend deactivation could not be confirmed; the license seat may still be in use. Check the device in your Malwarebytes account or contact support.\n"},
		{"status logged out", []string{"status"}, "status", `null`, `{"logged_in":false,"connections":[]}`, "Session: not logged in. Run 'mbvpn login --code <MB-code>' to log in.\nNo active connections.\n"},
		{"status logged in", []string{"status"}, "status", `null`, `{"logged_in":true,"connections":[]}`, "Session: logged in.\nNo active connections.\n"},
		{"status connected", []string{"status"}, "status", `null`, `{"logged_in":true,"connections":[{"server_name":"vpn1","interface_name":"wg0"}]}`, "Session: logged in.\n✔ Connected to: vpn1 (interface: wg0)\n"},
		{"status vpn detected", []string{"status"}, "status", `null`, `{"logged_in":true,"interface_checked":true,"connections":[{"server_name":"vpn1","interface_name":"wg0"}],"network":{"vpn_enabled":true,"ip":"203.0.113.1","country":"US","city":"New York"}}`, "Session: logged in.\nVPN interface up: vpn1 (interface: wg0)\nVPN detected by network check.\nObserved IP: 203.0.113.1\nObserved location: New York, US\n"},
		{"status vpn not detected", []string{"status"}, "status", `null`, `{"interface_checked":true,"connections":[{"server_name":"vpn1","interface_name":"wg0"}],"network":{"vpn_enabled":false,"ip":"203.0.113.1"}}`, "VPN interface up: vpn1 (interface: wg0)\n⚠ VPN not detected by network check.\nObserved IP: 203.0.113.1\n"},
		{"status connectivity unknown", []string{"status"}, "status", `null`, `{"interface_checked":true,"connections":[{"server_name":"vpn1","interface_name":"wg0"}],"network":{"vpn_enabled":null}}`, "VPN interface up: vpn1 (interface: wg0)\n⚠ VPN connectivity: unknown (network check unavailable or connection changed).\n"},
		{"status down", []string{"status"}, "status", `null`, `{"interface_checked":true,"connections":[],"inactive_connections":[{"interface_name":"wg0","state":"down"}]}`, "No active connections.\n⚠ VPN interface wg0 is down. Run 'mbvpn disconnect' before reconnecting.\n"},
		{"status missing and unverified", []string{"status"}, "status", `null`, `{"interface_checked":true,"connections":[],"inactive_connections":[{"interface_name":"wg0","state":"missing"},{"interface_name":"wg1","state":"unverified"}]}`, "No active connections.\n⚠ Recorded VPN interface wg0 no longer exists.\n⚠ Cannot verify recorded VPN interface wg1; it was not reported as connected.\n"},
		{"status untracked", []string{"status"}, "status", `null`, `{"interface_checked":true,"connections":[],"untracked_interfaces":["ch-zrh"]}`, "No active connections.\n⚠ WireGuard interface ch-zrh matches this account's key but has no connection record; it was left untouched.\n"},
		{"status old daemon", []string{"status"}, "status", `null`, `{"connections":[]}`, "No active connections.\n"},
	}
	for _, tt := range tests {
		for _, fail := range []bool{false, true} {
			name := tt.name + "/success"
			if fail {
				name = tt.name + "/failure"
			}
			t.Run(name, func(t *testing.T) {
				// Use a short path to stay within the Unix socket path limit.
				dir, err := os.MkdirTemp("", "mbvpn-")
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { os.RemoveAll(dir) })
				socket := filepath.Join(dir, "daemon.sock")
				listener, err := net.Listen("unix", socket)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { listener.Close() })

				type serverResult struct {
					request rpc.Request
					err     error
				}
				done := make(chan serverResult, 1)
				go func() {
					conn, err := listener.Accept()
					if err != nil {
						done <- serverResult{err: err}
						return
					}
					defer conn.Close()
					request, err := rpc.ReadRequest(conn)
					if err == nil {
						response := rpc.Response{ID: request.ID, Result: json.RawMessage(tt.result)}
						if fail {
							response.Error = &rpc.Error{Code: "operation_failed", Message: "daemon failure"}
							if tt.name == "connect" {
								response.Error = &rpc.Error{Code: "already_connected", Message: "A VPN connection is already active. Disconnect it first."}
							}
						}
						err = rpc.WriteResponse(conn, response)
					}
					done <- serverResult{request: request, err: err}
				}()

				ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				defer cancel()
				args := append([]string{"-test.run=^TestCLIProcess$", "--"}, tt.args...)
				command := exec.CommandContext(ctx, os.Args[0], args...)
				command.Env = append(os.Environ(), "MBVPN_TEST_CLI_PROCESS=1", "NO_COLOR=1", "TERM=dumb", "MBVPN_SOCKET="+socket)
				var stdout, stderr bytes.Buffer
				command.Stdout, command.Stderr = &stdout, &stderr
				err = command.Run()
				listener.Close()
				result := <-done
				if result.err != nil {
					t.Fatalf("fake daemon: %v", result.err)
				}
				if result.request.Method != tt.method || string(result.request.Params) != tt.params {
					t.Errorf("unexpected request: %s %s", result.request.Method, result.request.Params)
				}
				if fail {
					exitErr, ok := err.(*exec.ExitError)
					want := "daemon failure"
					if tt.name == "connect" {
						want = "A VPN connection is already active. Disconnect it first."
					}
					if !ok || exitErr.ExitCode() != 1 || stdout.Len() != 0 || !strings.Contains(stderr.String(), want) {
						t.Errorf("expected failure without success output; err: %v, stdout: %q, stderr: %q", err, stdout.String(), stderr.String())
					}
				} else if err != nil || stdout.String() != tt.output || stderr.Len() != 0 {
					t.Errorf("unexpected result; err: %v, stdout: %q, stderr: %q", err, stdout.String(), stderr.String())
				}
			})
		}
	}
}
