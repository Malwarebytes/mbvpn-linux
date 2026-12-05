package daemon

import (
	"errors"
	"testing"

	"github.com/malwarebytes/mbvpn-linux/pkg/connections"
	"github.com/malwarebytes/mbvpn-linux/pkg/wireguard"
)

type statusManager struct {
	wireguard.Manager
	device    *wireguard.Device
	deviceErr error
	up        bool
	upErr     error
	upCalls   int
}

func (m *statusManager) GetDevice(string) (*wireguard.Device, error) {
	return m.device, m.deviceErr
}

func (m *statusManager) IsInterfaceUp(string) (bool, error) {
	m.upCalls++
	return m.up, m.upErr
}

func TestInspectConnections(t *testing.T) {
	connection := connections.Connection{InterfaceName: "wg0", ServerName: "server", DevicePublicKey: "device", PeerPublicKey: "peer"}
	verified := &wireguard.Device{PublicKey: "device", Peers: []wireguard.Peer{{PublicKey: "peer"}}}
	for _, tt := range []struct {
		name    string
		manager statusManager
		state   string
		wantErr bool
		wantUp  int
	}{
		{name: "missing", state: "missing"},
		{name: "wrong device", manager: statusManager{device: &wireguard.Device{PublicKey: "other", Peers: verified.Peers}}, state: "unverified"},
		{name: "wrong peer", manager: statusManager{device: &wireguard.Device{PublicKey: "device"}}, state: "unverified"},
		{name: "down", manager: statusManager{device: verified}, state: "down", wantUp: 1},
		{name: "up", manager: statusManager{device: verified, up: true}, wantUp: 1},
		{name: "device error", manager: statusManager{deviceErr: errors.New("device error")}, wantErr: true},
		{name: "interface error", manager: statusManager{device: verified, upErr: errors.New("interface error")}, wantErr: true, wantUp: 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			active, inactive, err := inspectConnections([]connections.Connection{connection}, &tt.manager)
			if (err != nil) != tt.wantErr || tt.manager.upCalls != tt.wantUp {
				t.Fatalf("inspectConnections error = %v, up calls = %d", err, tt.manager.upCalls)
			}
			if tt.wantErr {
				return
			}
			if tt.state == "" {
				if len(active) != 1 || active[0] != connection || len(inactive) != 0 {
					t.Fatalf("active = %v, inactive = %v", active, inactive)
				}
			} else if len(active) != 0 || len(inactive) != 1 || inactive[0].State != tt.state {
				t.Fatalf("active = %v, inactive = %v", active, inactive)
			}
		})
	}
}

func TestInspectConnectionsRejectsEmptyKeys(t *testing.T) {
	manager := &statusManager{device: &wireguard.Device{Peers: []wireguard.Peer{{}}}, up: true}
	active, inactive, err := inspectConnections([]connections.Connection{{InterfaceName: "wg0"}}, manager)
	if err != nil || len(active) != 0 || len(inactive) != 1 || inactive[0].State != "unverified" || manager.upCalls != 0 {
		t.Fatalf("empty keys were accepted: %v, %v, %v", active, inactive, err)
	}
}
