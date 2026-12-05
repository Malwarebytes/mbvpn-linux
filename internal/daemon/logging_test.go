package daemon

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	apperrors "github.com/malwarebytes/mbvpn-linux/pkg/errors"
	"github.com/malwarebytes/mbvpn-linux/pkg/remote"
	log "github.com/sirupsen/logrus"
)

func TestFailureDiagnostics(t *testing.T) {
	tests := []struct {
		err          error
		reason, step string
	}{
		{apperrors.NewVPNError("add routes", fmt.Errorf("secret: %w", os.ErrPermission)), "permission denied", "add routes"},
		{apperrors.NewNetworkError("activate device", fmt.Errorf("secret: %w", remote.ErrorServerResponse)), "backend error", "activate device"},
		{apperrors.NewNetworkError("register device", context.DeadlineExceeded), "timeout", "register device"},
		{fmt.Errorf("secret: %w", remote.ErrInvalidNetworkDetails), "invalid backend response", ""},
		{apperrors.NewConfigError("secret-step", errors.New("secret-value")), "configuration error", ""},
		{apperrors.NewUserError("secret-message", apperrors.ErrNotFound), "not found", ""},
	}
	for _, tt := range tests {
		if got := failureReason(tt.err); got != tt.reason {
			t.Errorf("failureReason(%T) = %q, want %q", tt.err, got, tt.reason)
		}
		if got := failureStep(tt.err); got != tt.step {
			t.Errorf("failureStep(%T) = %q, want %q", tt.err, got, tt.step)
		}
	}
}

func TestOperationFailureLogDoesNotIncludeUntrustedData(t *testing.T) {
	var output bytes.Buffer
	logger := log.StandardLogger()
	oldOutput := logger.Out
	logger.SetOutput(&output)
	defer logger.SetOutput(oldOutput)
	err := apperrors.NewNetworkError("activate device", fmt.Errorf("secret-response: %w", remote.ErrorServerResponse))
	result := userError("login", err)
	if result.Code != "operation_failed" {
		t.Fatalf("unexpected RPC error: %v", result)
	}
	logFailure("secret-method", apperrors.NewVPNError("secret-step", errors.New("secret-value")))
	logs := output.String()
	for _, secret := range []string{"secret-response", "secret-method", "secret-step", "secret-value"} {
		if strings.Contains(logs, secret) {
			t.Errorf("log contains %q: %s", secret, logs)
		}
	}
	for _, want := range []string{"operation=login", "step=\"activate device\"", "reason=\"backend error\"", "operation=unknown"} {
		if !strings.Contains(logs, want) {
			t.Errorf("log missing %q: %s", want, logs)
		}
	}
}
