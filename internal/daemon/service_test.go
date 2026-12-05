//go:build linux

package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/malwarebytes/mbvpn-linux/internal/rpc"
	"github.com/malwarebytes/mbvpn-linux/pkg/config"
	log "github.com/sirupsen/logrus"
)

func TestStatusSessionState(t *testing.T) {
	svc := Service{Paths: Paths{StateDir: t.TempDir()}}
	dir := config.NewDirectoryProvider(svc.Paths.UserConfigDir(42))
	path, _ := dir.GetConfigFile()
	check := func(want bool) {
		t.Helper()
		result, err := svc.status(42)
		if err != nil {
			t.Fatal(err)
		}
		if got := result.(map[string]any)["logged_in"]; got != want {
			t.Fatalf("logged_in = %v, want %t", got, want)
		}
	}
	check(false)
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("status created a session config: %v", err)
	}
	if err := config.NewYamlConfigProvider(dir).StoreInstallationToken("token"); err != nil {
		t.Fatal(err)
	}
	check(true)
	if err := os.WriteFile(path, []byte("[invalid"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.status(42); err == nil {
		t.Fatal("corrupt session should not be reported as logged out")
	}
}

func TestLogoutReportsBackendFailure(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"errors":[{"message":"sensitive backend details"}]}`))
	}))
	defer server.Close()
	t.Setenv("MBVPN_HOLOCRON_URL", server.URL)
	svc := Service{Paths: Paths{StateDir: t.TempDir()}}
	dir := config.NewDirectoryProvider(svc.Paths.UserConfigDir(0))
	if err := config.NewYamlConfigProvider(dir).StoreInstallationToken("token"); err != nil {
		t.Fatal(err)
	}
	result, rpcErr := svc.Handle(context.Background(), rpc.Caller{UID: 0}, rpc.Request{Method: "logout"})
	if rpcErr != nil {
		t.Fatal(rpcErr)
	}
	if got := result.(map[string]any)["deactivation_unconfirmed"]; got != true {
		t.Fatalf("expected deactivation warning, got %v", result)
	}
	path, _ := dir.GetConfigFile()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("local session not removed: %v", err)
	}
}

func TestQueuedLoginCancellation(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		var body struct {
			Query string `json:"query"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
			return
		}
		if strings.Contains(body.Query, "RegisterDevice") {
			_, _ = w.Write([]byte(`{"data":{"registerDevice":{"device":{"installationToken":"token"}}}}`))
		} else {
			_, _ = w.Write([]byte(`{"data":{"activateDevice":{"deviceModules":{"privacy":{"status":"licensed"}}}}}`))
		}
	}))
	defer server.Close()
	t.Setenv("MBVPN_HOLOCRON_URL", server.URL)

	for _, params := range []string{`{"code":"ABC123"}`, `{"key":"test-key"}`} {
		t.Run(params, func(t *testing.T) {
			svc := Service{Paths: Paths{StateDir: t.TempDir()}}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			started := make(chan struct{})
			done := make(chan *rpc.Error, 1)
			svc.mu.Lock()
			go func() {
				close(started)
				_, err := svc.Handle(ctx, rpc.Caller{UID: 0}, rpc.Request{Method: "login", Params: json.RawMessage(params)})
				done <- err
			}()
			<-started
			select {
			case err := <-done:
				svc.mu.Unlock()
				t.Fatalf("login did not wait for the mutex: %v", err)
			case <-time.After(20 * time.Millisecond):
			}
			cancel()
			svc.mu.Unlock()
			select {
			case err := <-done:
				if err == nil || err.Code != "request_cancelled" {
					t.Fatalf("expected request_cancelled, got %v", err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("canceled login did not finish")
			}
			if got := requests.Load(); got != 0 {
				t.Fatalf("canceled login made %d backend requests", got)
			}
			path, _ := config.NewDirectoryProvider(svc.Paths.UserConfigDir(0)).GetConfigFile()
			if _, err := os.Stat(path); !os.IsNotExist(err) {
				t.Fatalf("canceled login created session data: %v", err)
			}
		})
	}
}

func TestLoginLogging(t *testing.T) {
	for _, fail := range []bool{false, true} {
		t.Run(fmt.Sprintf("failure=%t", fail), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body struct {
					Query string `json:"query"`
				}
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Error(err)
				}
				if strings.Contains(body.Query, "RegisterDevice") {
					_, _ = w.Write([]byte(`{"data":{"registerDevice":{"device":{"installationToken":"secret-token"}}}}`))
				} else if fail {
					_, _ = w.Write([]byte(`{"errors":[{"message":"secret-backend-response"}]}`))
				} else {
					_, _ = w.Write([]byte(`{"data":{"activateDevice":{"deviceModules":{"privacy":{"status":"licensed"}}}}}`))
				}
			}))
			defer server.Close()
			t.Setenv("MBVPN_HOLOCRON_URL", server.URL)
			var output bytes.Buffer
			logger := log.StandardLogger()
			oldOutput, oldLevel := logger.Out, logger.Level
			logger.SetOutput(&output)
			logger.SetLevel(log.DebugLevel)
			defer func() { logger.SetOutput(oldOutput); logger.SetLevel(oldLevel) }()
			svc := Service{Paths: Paths{StateDir: t.TempDir()}}
			_, rpcErr := svc.Handle(context.Background(), rpc.Caller{UID: 0}, rpc.Request{Method: "login", Params: json.RawMessage(`{"key":"secret-key"}`)})
			if (rpcErr != nil) != fail {
				t.Fatalf("unexpected result: %v", rpcErr)
			}
			logs := output.String()
			for _, secret := range []string{"secret-key", "secret-token", "secret-backend-response"} {
				if strings.Contains(logs, secret) {
					t.Errorf("log contains %q: %s", secret, logs)
				}
			}
			want := "Operation completed"
			if fail {
				want = "Operation failed"
				if !strings.Contains(logs, `step="activate device"`) || !strings.Contains(logs, `reason="backend error"`) {
					t.Errorf("missing failure details: %s", logs)
				}
			}
			if strings.Count(logs, want) != 1 {
				t.Errorf("expected one %q event: %s", want, logs)
			}
		})
	}
}

func TestLoginRPC(t *testing.T) {
	for _, tt := range []struct {
		name, params, method, field, value string
		invalid                            bool
	}{
		{"code", `{"code":"mb-abc123"}`, "oneTimeToken", "oneTimeToken", "ABC123", false},
		{"key", `{"key":"test-key"}`, "licenseKey", "licenseKey", "test-key", false},
		{"none", `{}`, "", "", "", true},
		{"both", `{"code":"ABC123","key":"test-key"}`, "", "", "", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var input map[string]any
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body struct {
					Query     string `json:"query"`
					Variables struct {
						Input map[string]any `json:"input"`
					} `json:"variables"`
				}
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Error(err)
				}
				if strings.Contains(body.Query, "RegisterDevice") {
					w.Write([]byte(`{"data":{"registerDevice":{"device":{"installationToken":"token"}}}}`))
				} else {
					input = body.Variables.Input
					w.Write([]byte(`{"data":{"activateDevice":{"deviceModules":{"privacy":{"status":"licensed"}}}}}`))
				}
			}))
			defer server.Close()
			t.Setenv("MBVPN_HOLOCRON_URL", server.URL)
			svc := Service{Paths: Paths{StateDir: t.TempDir()}}
			_, rpcErr := svc.Handle(context.Background(), rpc.Caller{UID: 0}, rpc.Request{Method: "login", Params: json.RawMessage(tt.params)})
			if tt.invalid {
				if rpcErr == nil || rpcErr.Code != "invalid_request" || input != nil {
					t.Fatalf("expected invalid request without activation, got %v, %v", rpcErr, input)
				}
				return
			}
			if rpcErr != nil {
				t.Fatalf("login failed: %v", rpcErr)
			}
			if input["activationMethod"] != tt.method || input[tt.field] != tt.value {
				t.Fatalf("incorrect activation input: %v", input)
			}
		})
	}
}
