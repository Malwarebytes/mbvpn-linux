package cmd

import (
	"context"
	stderrors "errors"
	"fmt"
	"net"
	"os"
	"strings"
	"syscall"

	"github.com/malwarebytes/mbvpn-linux/internal/rpc"
	"github.com/malwarebytes/mbvpn-linux/pkg/errors"
	"github.com/malwarebytes/mbvpn-linux/pkg/output"
	"github.com/malwarebytes/mbvpn-linux/pkg/remote"
)

type daemonClient struct{ client rpc.Client }

func newDaemonClient() daemonClient {
	socket := os.Getenv("MBVPN_SOCKET")
	if socket == "" {
		socket = "/run/mbvpn/mbvpnd.sock"
	}
	return daemonClient{client: rpc.Client{Socket: socket}}
}

func (c daemonClient) LoginWithCode(code string) error {
	return c.login(map[string]string{"code": code})
}

func (c daemonClient) LoginWithKey(key string) error {
	return c.login(map[string]string{"key": key})
}

func (c daemonClient) login(params map[string]string) error {
	if err := c.call("login", params, nil); err != nil {
		return err
	}

	output.PrintMsg("Welcome to Malwarebytes VPN client!", output.MsgOutput)
	output.PrintMsg("Activated successfully!", output.MsgSuccess)

	return nil
}

func (c daemonClient) Logout() error {
	var result struct {
		DeactivationUnconfirmed bool `json:"deactivation_unconfirmed"`
	}
	if err := c.call("logout", nil, &result); err != nil {
		return err
	}
	output.PrintMsg("Logged out; local session removed.", output.MsgSuccess)
	if result.DeactivationUnconfirmed {
		output.PrintMsg("Backend deactivation could not be confirmed; the license seat may still be in use. Check the device in your Malwarebytes account or contact support.", output.MsgWarning)
	}
	return nil
}
func (c daemonClient) Active() bool { return true }

func (c daemonClient) Servers(showCities bool, showServers bool) error {
	var result struct {
		Locations remote.VpnLocations `json:"locations"`
	}
	if err := c.call("locations", nil, &result); err != nil {
		return err
	}
	for _, country := range result.Locations.Countries {
		output.PrintMsg(fmt.Sprintf("%s, %s", country.Name, country.Code), output.MsgOutput)
		if !showCities {
			continue
		}
		for cityIndex, city := range country.Cities {
			cityPrefix := "└─"
			if cityIndex < len(country.Cities)-1 {
				cityPrefix = "├─"
			}
			output.PrintMsg(fmt.Sprintf("  %s %s, %s", cityPrefix, city.Name, city.Code), output.MsgOutput)
			if !showServers {
				continue
			}
			for serverIndex, server := range city.Servers {
				serverPrefix := "└─"
				if serverIndex < len(city.Servers)-1 {
					serverPrefix = "├─"
				}
				output.PrintMsg(fmt.Sprintf("     %s %s", serverPrefix, strings.Split(server.Hostname, ".")[0]), output.MsgOutput)
			}
		}
	}
	return nil
}
func (c daemonClient) Connect(selector string) error {
	var result struct {
		Country  string `json:"country"`
		City     string `json:"city"`
		Hostname string `json:"hostname"`
	}
	if err := c.call("connect", map[string]string{"selector": selector}, &result); err != nil {
		return err
	}
	if result.Hostname != "" {
		if result.Country == "" {
			result.Country = "Unknown country"
		}
		if result.City == "" {
			result.City = "Unknown city"
		}
		output.PrintMsg(fmt.Sprintf("VPN connected: %s, %s (%s)", result.Country, result.City, result.Hostname), output.MsgSuccess)
	} else {
		output.PrintMsg(fmt.Sprintf("VPN connected using selection: %s", selector), output.MsgSuccess)
	}
	return nil
}
func (c daemonClient) Disconnect(server string) error {
	params := map[string]any{"server": server, "all_owned": server == ""}
	var result struct {
		Disconnected *bool `json:"disconnected"`
	}
	if err := c.call("disconnect", params, &result); err != nil {
		return err
	}
	switch {
	case result.Disconnected == nil:
		output.PrintMsg("Disconnect request completed.", output.MsgSuccess)
	case *result.Disconnected:
		output.PrintMsg("VPN disconnected.", output.MsgSuccess)
	case server != "":
		output.PrintMsg(fmt.Sprintf("No active VPN connection matches %q.", server), output.MsgOutput)
	default:
		output.PrintMsg("No active VPN connection.", output.MsgOutput)
	}
	return nil
}
func (c daemonClient) Status() error {
	var result struct {
		LoggedIn    *bool `json:"logged_in"`
		Connections []struct {
			ServerName    string `json:"server_name"`
			InterfaceName string `json:"interface_name"`
		} `json:"connections"`
	}
	if err := c.call("status", nil, &result); err != nil {
		return err
	}
	if result.LoggedIn != nil {
		if *result.LoggedIn {
			output.PrintMsg("Session: logged in.", output.MsgOutput)
		} else {
			output.PrintMsg("Session: not logged in. Run 'mbvpn login --code <MB-code>' to log in.", output.MsgOutput)
		}
	}
	if len(result.Connections) == 0 {
		output.PrintMsg("No active connections.", output.MsgOutput)
		return nil
	}
	for _, connection := range result.Connections {
		output.PrintMsg(fmt.Sprintf("Connected to: %s (interface: %s)", connection.ServerName, connection.InterfaceName), output.MsgSuccess)
	}
	return nil
}

func (daemonClient) Close() error { return nil }

func (c daemonClient) call(method string, params any, result any) error {
	err := c.client.Call(context.Background(), method, params, result)
	return c.mapError(err)
}

func (daemonClient) mapError(err error) error {
	if rpcErr, ok := stderrors.AsType[*rpc.Error](err); ok {
		switch rpcErr.Code {
		case "not_authenticated":
			return errors.NewUserError("No active session. Run 'mbvpn login --code <MB-code>' first.", errors.ErrUnauthorized)
		case "not_authorized":
			return errors.NewUserError(rpcErr.Message, errors.ErrPermissionDenied)
		case "invalid_request":
			return errors.NewUserError(rpcErr.Message, errors.ErrInvalidInput)
		case "operation_failed", "already_connected":
			return errors.NewUserError(rpcErr.Message, nil)
		}
	}
	var opErr *net.OpError
	if stderrors.As(err, &opErr) && opErr.Op == "dial" && opErr.Net == "unix" {
		switch {
		case stderrors.Is(err, os.ErrPermission):
			return errors.NewUserError("Permission denied accessing VPN daemon. Check mbvpn group membership and socket permissions.", err)
		case stderrors.Is(err, os.ErrNotExist), stderrors.Is(err, syscall.ECONNREFUSED):
			return errors.NewUserError("VPN daemon is unavailable. Check that mbvpnd.service is running.", err)
		}
	}
	return err
}
