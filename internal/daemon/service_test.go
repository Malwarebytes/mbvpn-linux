//go:build linux

package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/malwarebytes/mbvpn-linux/internal/rpc"
	log "github.com/sirupsen/logrus"
)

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
