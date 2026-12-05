//go:build e2e && linux

package e2e

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/malwarebytes/mbvpn-linux/pkg/remote"
)

func TestCleanupRetriesBackendDeactivation(t *testing.T) {
	for _, logoutAttempted := range []bool{false, true} {
		t.Run(map[bool]string{false: "cleanup logout", true: "already attempted logout"}[logoutAttempted], func(t *testing.T) {
			var deactivations atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body struct {
					Query string `json:"query"`
				}
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Error(err)
					return
				}
				if strings.Contains(body.Query, "DeactivateDevice") {
					deactivations.Add(1)
					_, _ = w.Write([]byte(`{"data":{"deactivateDevice":{"deviceModules":{"privacy":{"status":"free"}}}}}`))
					return
				}
				status := "licensed"
				if deactivations.Load() > 0 {
					status = "free"
				}
				_, _ = w.Write([]byte(`{"data":{"checkDevice":{"deviceModules":{"privacy":{"status":"` + status + `"}}}}}`))
			}))
			defer server.Close()
			t.Setenv("MBVPN_HOLOCRON_URL", server.URL)
			binary := filepath.Join(t.TempDir(), "mbvpn")
			if err := os.WriteFile(binary, []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
				t.Fatal(err)
			}
			t.Setenv("MBVPN_TEST_BINARY", binary)
			s := &liveTest{t: t, token: "token", api: remote.NewDefaultHolocron(machineID("machine")), loginAttempted: true, logoutAttempted: logoutAttempted}
			s.cleanup()
			if deactivations.Load() != 1 {
				t.Fatalf("backend deactivations = %d, want 1", deactivations.Load())
			}
		})
	}
}
