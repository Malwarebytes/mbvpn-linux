package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sync"

	"github.com/malwarebytes/mbvpn-linux/internal/rpc"
	"github.com/malwarebytes/mbvpn-linux/pkg/config"
	"github.com/malwarebytes/mbvpn-linux/pkg/connections"
	"github.com/malwarebytes/mbvpn-linux/pkg/remote"
	"github.com/malwarebytes/mbvpn-linux/pkg/servers"
	"github.com/malwarebytes/mbvpn-linux/pkg/session"
	"github.com/malwarebytes/mbvpn-linux/pkg/vpn"
	"github.com/malwarebytes/mbvpn-linux/pkg/wireguard"
	log "github.com/sirupsen/logrus"
)

type Service struct {
	Authorizer Authorizer
	Paths      Paths
	mu         sync.Mutex
}

func (s *Service) Handle(ctx context.Context, caller rpc.Caller, request rpc.Request) (result any, rpcErr *rpc.Error) {
	operation := safeOperation(request.Method)
	log.WithField("operation", operation).Debug("Request received")
	defer func() {
		if rpcErr != nil {
			// These failures are logged where the underlying error is still available.
			if rpcErr.Code != "internal" && rpcErr.Code != "operation_failed" {
				log.WithFields(log.Fields{"operation": operation, "reason": rpcErr.Code}).Warn("Request rejected")
			}
			return
		}
		switch operation {
		case "login", "logout", "connect", "disconnect":
			log.WithField("operation", operation).Info("Operation completed")
		default:
			log.WithField("operation", operation).Debug("Request completed")
		}
	}()
	if err := s.Authorizer.Authorize(caller); err != nil {
		return nil, &rpc.Error{Code: "not_authorized", Message: "caller is not authorized"}
	}
	switch request.Method {
	case "ping":
		return map[string]any{"protocol_version": rpc.Version}, nil
	case "login":
		var params struct {
			Code *string `json:"code"`
			Key  *string `json:"key"`
		}
		if err := DecodeParams(request, &params); err != nil {
			return nil, err
		}
		if (params.Code == nil) == (params.Key == nil) {
			return nil, &rpc.Error{Code: "invalid_request", Message: "exactly one of code or key is required"}
		}
		return s.login(ctx, caller.UID, params.Code, params.Key)
	case "logout":
		return s.logout(caller.UID)
	case "connect":
		var params struct {
			Selector string `json:"selector"`
		}
		if err := DecodeParams(request, &params); err != nil {
			return nil, err
		}
		return s.connect(ctx, caller.UID, params.Selector)
	case "disconnect":
		var params struct {
			Server   string `json:"server"`
			AllOwned bool   `json:"all_owned"`
		}
		if err := DecodeParams(request, &params); err != nil {
			return nil, err
		}
		return s.disconnect(ctx, caller.UID, params.Server, params.AllOwned)
	case "status":
		return s.status(caller.UID)
	case "locations":
		return s.locations(caller.UID)
	default:
		return nil, &rpc.Error{Code: "not_supported", Message: "unsupported operation"}
	}
}

func (s *Service) newConfig(uid uint32) (config.ConfigProvider, config.DirectoryProvider, remote.Holocron) {
	directory := config.NewDirectoryProvider(s.Paths.UserConfigDir(uid))
	configuration := config.NewYamlConfigProvider(directory)
	holocron := remote.NewDefaultHolocron(config.NewConfigFileMachineIdProvider(directory))
	return configuration, directory, holocron
}

func (s *Service) newSession(uid uint32) session.SessionManager {
	configuration, _, holocron := s.newConfig(uid)
	return session.NewDefaultSessionManager(configuration, holocron)
}

func (s *Service) newVpn(uid uint32) (session.SessionManager, *vpn.DefaultVpn, error) {
	configuration, directory, holocron := s.newConfig(uid)
	vpnService, err := vpn.NewDefaultVpn(configuration, holocron, servers.NewDefaultServerStorage(directory), directory)
	if err != nil {
		return nil, nil, err
	}
	return session.NewDefaultSessionManager(configuration, holocron), vpnService, nil
}

func (s *Service) login(ctx context.Context, uid uint32, code, key *string) (any, *rpc.Error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if ctx.Err() != nil {
		return nil, &rpc.Error{Code: "request_cancelled", Message: "request was cancelled"}
	}
	sessionService := s.newSession(uid)
	var err error
	if key != nil {
		err = sessionService.LoginWithKey(*key)
	} else {
		err = sessionService.LoginWithCode(*code)
	}
	if err != nil {
		return nil, userError("login", err)
	}
	return map[string]any{"state": "active"}, nil
}

func (s *Service) logout(uid uint32) (any, *rpc.Error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sessionService, vpnService, err := s.newVpn(uid)
	if err != nil {
		return nil, internalError("logout", err)
	}
	defer vpnService.Close()
	if err := vpnService.Disconnect(""); err != nil {
		return nil, userError("logout", err)
	}
	err = sessionService.Logout()
	if errors.Is(err, session.ErrDeactivationUnconfirmed) {
		return map[string]any{"state": "logged_out", "deactivation_unconfirmed": true}, nil
	}
	if err != nil {
		return nil, userError("logout", err)
	}
	return map[string]any{"state": "logged_out"}, nil
}

func (s *Service) connect(ctx context.Context, uid uint32, selector string) (any, *rpc.Error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if ctx.Err() != nil {
		return nil, &rpc.Error{Code: "request_cancelled", Message: "request was cancelled"}
	}
	if selector == "" {
		return nil, &rpc.Error{Code: "invalid_request", Message: "server selector is required"}
	}
	sessionService, vpnService, err := s.newVpn(uid)
	if err != nil {
		return nil, internalError("connect", err)
	}
	defer vpnService.Close()
	if !sessionService.Active() {
		return nil, &rpc.Error{Code: "not_authenticated", Message: "there is no active session"}
	}
	manager, err := wireguard.NewManager()
	if err != nil {
		return nil, internalError("connect", err)
	}
	defer manager.Close()
	connected, err := s.hasActiveConnection(manager.GetDevice)
	if err != nil {
		logFailure("connect", err)
		return nil, &rpc.Error{Code: "internal", Message: "could not check existing VPN connections"}
	}
	if connected {
		return nil, &rpc.Error{Code: "already_connected", Message: "A VPN connection is already active. Disconnect it, or ask its owner to disconnect it, before connecting again."}
	}
	selected, err := vpnService.ConnectWithDetails(selector)
	if err != nil {
		return nil, userError("connect", err)
	}
	return map[string]any{
		"state": "connected", "server": selector,
		"country": selected.Country, "city": selected.City, "hostname": selected.Server.Hostname,
	}, nil
}

func (s *Service) disconnect(ctx context.Context, uid uint32, server string, allOwned bool) (any, *rpc.Error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if ctx.Err() != nil {
		return nil, &rpc.Error{Code: "request_cancelled", Message: "request was cancelled"}
	}
	_, vpnService, err := s.newVpn(uid)
	if err != nil {
		return nil, internalError("disconnect", err)
	}
	defer vpnService.Close()
	if !allOwned && server == "" {
		return nil, &rpc.Error{Code: "invalid_request", Message: "connection target is required"}
	}
	disconnected, err := vpnService.DisconnectWithResult(server)
	if err != nil {
		return nil, userError("disconnect", err)
	}
	return map[string]any{"state": "disconnected", "disconnected": disconnected}, nil
}

func (s *Service) status(uid uint32) (any, *rpc.Error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	directory := config.NewDirectoryProvider(s.Paths.UserConfigDir(uid))
	path, err := directory.GetConfigFile()
	if err != nil {
		return nil, internalError("status", err)
	}
	loggedIn := false
	if _, err := os.Stat(path); err == nil {
		token, err := config.NewYamlConfigProvider(directory).GetInstallationToken()
		if err != nil {
			return nil, internalError("status", err)
		}
		loggedIn = token != ""
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, internalError("status", err)
	}
	store := connections.NewStore(directory)
	connections, err := store.List()
	if err != nil {
		return nil, internalError("status", err)
	}
	return map[string]any{"connections": connections, "logged_in": loggedIn}, nil
}

func (s *Service) locations(uid uint32) (any, *rpc.Error) {
	configuration, directory, holocron := s.newConfig(uid)
	sessionService := session.NewDefaultSessionManager(configuration, holocron)
	if !sessionService.Active() {
		return nil, &rpc.Error{Code: "not_authenticated", Message: "there is no active session"}
	}
	locations, err := holocron.GetVpnLocations()
	if err != nil {
		return nil, userError("locations", err)
	}
	if err := servers.NewDefaultServerStorage(directory).Save(locations); err != nil {
		return nil, userError("locations", err)
	}
	return map[string]any{"locations": locations}, nil
}

func internalError(operation string, err error) *rpc.Error {
	logFailure(operation, err)
	return &rpc.Error{Code: "internal", Message: fmt.Sprintf("operation failed: %v", err)}
}
func userError(operation string, err error) *rpc.Error {
	logFailure(operation, err)
	return &rpc.Error{Code: "operation_failed", Message: err.Error()}
}

func DecodeParams(request rpc.Request, target any) *rpc.Error {
	if len(request.Params) == 0 {
		return nil
	}
	decoder := json.NewDecoder(bytes.NewReader(request.Params))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return &rpc.Error{Code: "invalid_request", Message: "invalid request parameters"}
	}
	return nil
}
