package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"

	apperrors "github.com/malwarebytes/mbvpn-linux/pkg/errors"
	"github.com/malwarebytes/mbvpn-linux/pkg/remote"
	log "github.com/sirupsen/logrus"
)

// Request methods and error messages may contain caller or backend data. Only
// fixed, allowlisted values and categories may be included in daemon logs.
func safeOperation(method string) string {
	switch method {
	case "ping", "login", "logout", "connect", "disconnect", "status", "locations":
		return method
	default:
		return "unknown"
	}
}

func logFailure(operation string, err error) {
	fields := log.Fields{"operation": safeOperation(operation), "reason": failureReason(err)}
	if step := failureStep(err); step != "" {
		fields["step"] = step
	}
	log.WithFields(fields).Error("Operation failed")
}

func failureReason(err error) string {
	var networkError net.Error
	switch {
	case errors.Is(err, os.ErrPermission), errors.Is(err, apperrors.ErrPermissionDenied):
		return "permission denied"
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &networkError) && networkError.Timeout():
		return "timeout"
	case errors.Is(err, remote.ErrorServerResponse):
		return "backend error"
	case errors.Is(err, remote.ErrInvalidNetworkDetails):
		return "invalid backend response"
	case errors.Is(err, apperrors.ErrInvalidInput):
		return "invalid input"
	case errors.Is(err, apperrors.ErrUnauthorized):
		return "unauthorized"
	case errors.Is(err, apperrors.ErrNotFound), errors.Is(err, os.ErrNotExist):
		return "not found"
	}
	if _, ok := errors.AsType[*json.SyntaxError](err); ok {
		return "invalid backend response"
	}
	if _, ok := errors.AsType[*json.UnmarshalTypeError](err); ok {
		return "invalid backend response"
	}
	if _, ok := errors.AsType[*apperrors.NetworkError](err); ok || errors.As(err, &networkError) {
		return "network error"
	}
	if _, ok := errors.AsType[*apperrors.ConfigError](err); ok {
		return "configuration error"
	}
	if _, ok := errors.AsType[*apperrors.VPNError](err); ok {
		return "VPN error"
	}
	if _, ok := errors.AsType[*apperrors.AuthError](err); ok {
		return "authentication error"
	}
	return "internal error"
}

func failureStep(err error) string {
	var step string
	if e, ok := errors.AsType[*apperrors.ConfigError](err); ok {
		step = e.Op
	} else if e, ok := errors.AsType[*apperrors.NetworkError](err); ok {
		step = e.Op
	} else if e, ok := errors.AsType[*apperrors.VPNError](err); ok {
		step = e.Op
	} else if e, ok := errors.AsType[*apperrors.AuthError](err); ok {
		step = e.Op
	}
	switch step {
	case "register device", "store installation token", "activate device", "check license status",
		"get installation token", "get server by name", "generate keys", "store keys",
		"get updated config", "register public key", "create interface", "configure device",
		"assign addresses", "set interface up", "add routes", "save connection",
		"list connections", "inspect connection", "disconnect", "delete connection":
		return step
	default:
		return ""
	}
}
