package daemon

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/malwarebytes/mbvpn-linux/internal/rpc"
	"github.com/malwarebytes/mbvpn-linux/pkg/config"
	"github.com/malwarebytes/mbvpn-linux/pkg/connections"
	"github.com/malwarebytes/mbvpn-linux/pkg/remote"
	"github.com/malwarebytes/mbvpn-linux/pkg/wireguard"
	log "github.com/sirupsen/logrus"
)

type inactiveConnection struct {
	ServerName    string `json:"server_name"`
	InterfaceName string `json:"interface_name"`
	State         string `json:"state"`
}

type networkStatus struct {
	VPNEnabled *bool  `json:"vpn_enabled"`
	IP         string `json:"ip,omitempty"`
	Country    string `json:"country,omitempty"`
	City       string `json:"city,omitempty"`
}

type statusResult struct {
	LoggedIn         bool                     `json:"logged_in"`
	InterfaceChecked bool                     `json:"interface_checked"`
	Connections      []connections.Connection `json:"connections"`
	Inactive         []inactiveConnection     `json:"inactive_connections,omitempty"`
	Network          *networkStatus           `json:"network,omitempty"`
}

func (s *Service) status(uid uint32) (any, *rpc.Error) {
	s.mu.Lock()
	result, err := s.statusSnapshot(uid)
	revision := s.connectionRevision
	s.mu.Unlock()
	if err != nil {
		return nil, internalError("status", err)
	}
	if len(result.Connections) == 0 {
		return result, nil
	}

	directory := config.NewDirectoryProvider(s.Paths.UserConfigDir(uid))
	holocron := remote.NewDefaultHolocron(statusMachineID{directory})
	details, networkErr := holocron.GetVpnNetworkDetails()

	s.mu.Lock()
	current, err := s.statusSnapshot(uid)
	unchanged := revision == s.connectionRevision && slices.Equal(result.Connections, current.Connections) && slices.Equal(result.Inactive, current.Inactive)
	s.mu.Unlock()
	if err != nil {
		return nil, internalError("status", err)
	}
	if !unchanged {
		log.WithField("operation", "status").Warn("VPN network check discarded after connection changed")
	} else if networkErr != nil {
		log.WithFields(log.Fields{"operation": "status", "reason": failureReason(networkErr)}).Warn("VPN network check unavailable")
	}
	if len(current.Connections) > 0 {
		current.Network = &networkStatus{}
		if unchanged && networkErr == nil {
			current.Network = &networkStatus{VPNEnabled: &details.VpnEnabled, IP: details.Ip, Country: details.Geo.Country, City: details.Geo.City}
		}
	}
	return current, nil
}

type statusMachineID struct{ directory config.DirectoryProvider }

func (p statusMachineID) Get() (string, error) {
	path, err := p.directory.GetMachineIDFile()
	if err != nil {
		return "", err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	id := strings.TrimSuffix(string(data), "\n")
	if id == "" {
		return "", fmt.Errorf("machine ID is empty")
	}
	return id, nil
}

// statusSnapshot must be called while holding s.mu.
func (s *Service) statusSnapshot(uid uint32) (statusResult, error) {
	result := statusResult{InterfaceChecked: true}
	directory := config.NewDirectoryProvider(s.Paths.UserConfigDir(uid))
	path, err := directory.GetConfigFile()
	if err != nil {
		return result, err
	}
	if _, err := os.Stat(path); err == nil {
		token, err := config.NewYamlConfigProvider(directory).GetInstallationToken()
		if err != nil {
			return result, err
		}
		result.LoggedIn = token != ""
	} else if !errors.Is(err, os.ErrNotExist) {
		return result, err
	}
	tracked, err := connections.NewStore(directory).List()
	if err != nil || len(tracked) == 0 {
		return result, err
	}
	manager, err := wireguard.NewManager()
	if err != nil {
		return result, err
	}
	defer manager.Close()
	result.Connections, result.Inactive, err = inspectConnections(tracked, manager)
	return result, err
}

func inspectConnections(tracked []connections.Connection, manager wireguard.Manager) ([]connections.Connection, []inactiveConnection, error) {
	var active []connections.Connection
	var inactive []inactiveConnection
	for _, connection := range tracked {
		device, err := manager.GetDevice(connection.InterfaceName)
		if err != nil {
			return nil, nil, err
		}
		state := "missing"
		if device != nil {
			state = "unverified"
			peerMatches := false
			for _, peer := range device.Peers {
				if connection.PeerPublicKey != "" && peer.PublicKey == connection.PeerPublicKey {
					peerMatches = true
					break
				}
			}
			if connection.DevicePublicKey != "" && device.PublicKey == connection.DevicePublicKey && peerMatches {
				up, err := manager.IsInterfaceUp(connection.InterfaceName)
				if err != nil {
					return nil, nil, err
				}
				if up {
					active = append(active, connection)
					continue
				}
				state = "down"
			}
		}
		inactive = append(inactive, inactiveConnection{ServerName: connection.ServerName, InterfaceName: connection.InterfaceName, State: state})
	}
	return active, inactive, nil
}
