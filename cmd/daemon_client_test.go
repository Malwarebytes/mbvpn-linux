package cmd

import (
	"errors"
	"fmt"
	"net"
	"os"
	"strings"
	"syscall"
	"testing"

	"github.com/malwarebytes/mbvpn-linux/internal/rpc"
	mbvpnerors "github.com/malwarebytes/mbvpn-linux/pkg/errors"
)

func TestDaemonErrorMapsToUserError(t *testing.T) {
	client := daemonClient{}
	err := client.mapError(&rpc.Error{Code: "not_authenticated", Message: "there is no active session"})
	if !mbvpnerors.IsUserError(err) || !mbvpnerors.IsUnauthorized(err) {
		t.Fatalf("expected an unauthorized user error, got %v", err)
	}
	if !strings.Contains(err.Error(), "mbvpn login --code <MB-code>") {
		t.Fatalf("expected login guidance, got %v", err)
	}
}

func TestDaemonErrorLeavesInternalErrorsTyped(t *testing.T) {
	client := daemonClient{}
	err := client.mapError(&rpc.Error{Code: "internal", Message: "operation failed"})
	var rpcErr *rpc.Error
	if !errors.As(err, &rpcErr) || rpcErr.Code != "internal" {
		t.Fatalf("expected typed RPC error, got %v", err)
	}
}

func TestDaemonDialErrorMessages(t *testing.T) {
	for _, tt := range []struct {
		name string
		err  error
		want string
	}{
		{"missing", os.ErrNotExist, "VPN daemon is unavailable"},
		{"refused", syscall.ECONNREFUSED, "VPN daemon is unavailable"},
		{"permission", os.ErrPermission, "Check mbvpn group membership"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			cause := fmt.Errorf("connect to mbvpnd: %w", &net.OpError{Op: "dial", Net: "unix", Err: tt.err})
			err := (daemonClient{}).mapError(cause)
			if !mbvpnerors.IsUserError(err) || !strings.Contains(err.Error(), tt.want) || !errors.Is(err, tt.err) {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
	other := &net.OpError{Op: "read", Net: "unix", Err: os.ErrPermission}
	if got := (daemonClient{}).mapError(other); got != other {
		t.Fatalf("non-dial error was changed: %v", got)
	}
}
