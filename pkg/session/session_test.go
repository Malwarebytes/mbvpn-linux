package session

import (
	"bytes"
	"encoding/json"
	stderrors "errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/malwarebytes/mbvpn-linux/pkg/config"
	"github.com/malwarebytes/mbvpn-linux/pkg/errors"
	"github.com/malwarebytes/mbvpn-linux/pkg/remote"
	log "github.com/sirupsen/logrus"
)

type logoutHolocron struct {
	remote.Holocron
	err error
}

type failingLogoutConfig struct{ config.ConfigProvider }

func (failingLogoutConfig) GetInstallationToken() (string, error) { return "token", nil }
func (failingLogoutConfig) DeleteConfig() error                   { return stderrors.New("delete failed") }

func (h logoutHolocron) DeactivateDevice(string) (*remote.DeviceModule, error) {
	return nil, h.err
}

func TestLogoutReportsDeactivationFailureAfterRemovingSession(t *testing.T) {
	for _, fail := range []bool{false, true} {
		t.Run(fmt.Sprintf("failure=%t", fail), func(t *testing.T) {
			dir := config.NewDirectoryProvider(t.TempDir())
			cfg := config.NewYamlConfigProvider(dir)
			if err := cfg.StoreInstallationToken("token"); err != nil {
				t.Fatal(err)
			}
			var backendErr error
			if fail {
				backendErr = stderrors.New("backend failed")
			}
			manager := NewDefaultSessionManager(cfg, logoutHolocron{err: backendErr})
			err := manager.Logout()
			if stderrors.Is(err, ErrDeactivationUnconfirmed) != fail || (!fail && err != nil) {
				t.Fatalf("Logout() = %v", err)
			}
			path, _ := dir.GetConfigFile()
			if _, err := os.Stat(path); !os.IsNotExist(err) {
				t.Fatalf("local session was not removed: %v", err)
			}
		})
	}
}

func TestLogoutReportsBothCleanupFailures(t *testing.T) {
	manager := NewDefaultSessionManager(failingLogoutConfig{}, logoutHolocron{err: stderrors.New("backend failed")})
	err := manager.Logout()
	if err == nil || !strings.Contains(err.Error(), "Could not remove local session data") || !strings.Contains(err.Error(), "license seat may still be in use") || stderrors.Is(err, ErrDeactivationUnconfirmed) {
		t.Fatalf("unexpected logout error: %v", err)
	}
}

func TestLoginDoesNotLogBackendErrorOrCredentials(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Query string `json:"query"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		if strings.Contains(body.Query, "RegisterDevice") {
			_, _ = w.Write([]byte(`{"data":{"registerDevice":{"device":{"installationToken":"secret-token"}}}}`))
			return
		}
		_, _ = w.Write([]byte(`{"errors":[{"message":"backend echoed secret-key"}]}`))
	}))
	defer server.Close()
	t.Setenv("MBVPN_HOLOCRON_URL", server.URL)
	var logs bytes.Buffer
	logger := log.StandardLogger()
	oldOutput, oldLevel := logger.Out, logger.Level
	logger.SetOutput(&logs)
	logger.SetLevel(log.DebugLevel)
	defer func() { logger.SetOutput(oldOutput); logger.SetLevel(oldLevel) }()
	dir := config.NewDirectoryProvider(t.TempDir())
	manager := NewDefaultSessionManager(config.NewYamlConfigProvider(dir), remote.NewDefaultHolocron(config.NewConfigFileMachineIdProvider(dir)))
	if err := manager.LoginWithKey("secret-key"); err == nil {
		t.Fatal("expected activation failure")
	}
	for _, secret := range []string{"secret-key", "secret-token", "backend echoed"} {
		if strings.Contains(logs.String(), secret) {
			t.Errorf("logs contain %q: %s", secret, logs.String())
		}
	}
	if !strings.Contains(logs.String(), "Holocron response status: 200") {
		t.Errorf("missing debug HTTP status: %s", logs.String())
	}
}

func TestValidateMBCodeFormat(t *testing.T) {
	tests := []struct {
		name        string
		code        string
		shouldError bool
		errorMsg    string
	}{
		{"Too short", "ABC", true, "Invalid MB-code"},
		{"Too long", "ABCDEFGH", true, "Invalid MB-code"},
		{"Empty", "", true, "Invalid MB-code"},
		{"With prefix too long", "MB-ABCDEFGH", true, "Invalid MB-code"},
	}

	manager := &DefaultSessionManager{}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := manager.LoginWithCode(tt.code)

			if err == nil {
				t.Error("Expected error but got none")
				return
			}

			userErr := errors.GetUserErrorMessage(err)
			if !strings.Contains(userErr, tt.errorMsg) {
				t.Errorf("Expected error message to contain '%s', got: %s", tt.errorMsg, userErr)
			}
		})
	}
}

func TestLoginWithKey(t *testing.T) {
	for _, tt := range []struct {
		name, response string
		wantError      bool
	}{
		{"licensed", `{"data":{"activateDevice":{"deviceModules":{"privacy":{"status":"licensed"}}}}}`, false},
		{"trial", `{"data":{"activateDevice":{"deviceModules":{"privacy":{"status":"trial"}}}}}`, false},
		{"expired", `{"data":{"activateDevice":{"deviceModules":{"privacy":{"status":"licenseExpired"}}}}}`, true},
		{"backend error", `{"errors":[{"message":"invalid license"}]}`, true},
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
					w.Write([]byte(`{"data":{"registerDevice":{"device":{"installationToken":"test-token"}}}}`))
					return
				}
				input = body.Variables.Input
				w.Write([]byte(tt.response))
			}))
			defer server.Close()
			t.Setenv("MBVPN_HOLOCRON_URL", server.URL)
			dir := config.NewDirectoryProvider(t.TempDir())
			cfg := config.NewYamlConfigProvider(dir)
			manager := NewDefaultSessionManager(cfg, remote.NewDefaultHolocron(config.NewConfigFileMachineIdProvider(dir)))
			err := manager.LoginWithKey("  test-key  ")
			if (err != nil) != tt.wantError {
				t.Fatalf("LoginWithKey error = %v, wantError %v", err, tt.wantError)
			}
			if input["licenseKey"] != "test-key" || input["activationMethod"] != "licenseKey" {
				t.Fatalf("incorrect activation input: %v", input)
			}
			path, _ := dir.GetConfigFile()
			_, statErr := os.Stat(path)
			if tt.wantError && !os.IsNotExist(statErr) {
				t.Fatalf("failed activation left config behind: %v", statErr)
			}
			if !tt.wantError && !manager.Active() {
				t.Fatal("successful activation is not active")
			}
		})
	}
}

func TestLoginWithEmptyKey(t *testing.T) {
	manager := &DefaultSessionManager{}
	for _, key := range []string{"", " \t "} {
		if err := manager.LoginWithKey(key); !errors.IsInvalidInput(err) {
			t.Fatalf("expected invalid input for blank key, got %v", err)
		}
	}
}

func TestLoginWithKeyRejectsActiveSession(t *testing.T) {
	dir := config.NewDirectoryProvider(t.TempDir())
	cfg := config.NewYamlConfigProvider(dir)
	if err := cfg.StoreInstallationToken("existing-token"); err != nil {
		t.Fatal(err)
	}
	manager := NewDefaultSessionManager(cfg, nil)
	if err := manager.LoginWithKey("test-key"); err == nil {
		t.Fatal("expected an active session error")
	}
	token, err := cfg.GetInstallationToken()
	if err != nil || token != "existing-token" {
		t.Fatal("existing session was changed")
	}
}

func TestMBCodeCaseConversion(t *testing.T) {
	manager := &DefaultSessionManager{}

	shortCode := "abc"
	shortCodeUpper := "ABC"
	shortCodeWithPrefix := "mb-abc"

	err1 := manager.LoginWithCode(shortCode)
	err2 := manager.LoginWithCode(shortCodeUpper)
	err3 := manager.LoginWithCode(shortCodeWithPrefix)

	if err1 == nil || err2 == nil || err3 == nil {
		t.Error("All should fail with format validation")
		return
	}

	userErr1 := errors.GetUserErrorMessage(err1)
	userErr2 := errors.GetUserErrorMessage(err2)
	userErr3 := errors.GetUserErrorMessage(err3)

	if userErr1 != userErr2 || userErr2 != userErr3 {
		t.Errorf("Case conversion should result in same error. Got:\n'%s'\n'%s'\n'%s'", userErr1, userErr2, userErr3)
	}
}
