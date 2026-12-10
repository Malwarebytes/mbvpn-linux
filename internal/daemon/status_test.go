package daemon

import (
	"errors"
	"slices"
	"testing"

	"github.com/malwarebytes/mbvpn-linux/pkg/config"
	"github.com/malwarebytes/mbvpn-linux/pkg/connections"
	"github.com/malwarebytes/mbvpn-linux/pkg/wireguard"
)

type statusManager struct {
	wireguard.Manager
	device    *wireguard.Device
	deviceErr error
	devices   map[string]*wireguard.Device
	names     []string
	listErr   error
	up        bool
	upErr     error
	upCalls   int
	listCalls int
	getCalls  int
}

func (m *statusManager) GetDevice(name string) (*wireguard.Device, error) {
	m.getCalls++
	if m.deviceErr != nil {
		return nil, m.deviceErr
	}
	if m.devices != nil {
		return m.devices[name], nil
	}
	return m.device, nil
}

func (m *statusManager) ListDevices() ([]string, error) {
	m.listCalls++
	return m.names, m.listErr
}

func (m *statusManager) Close() error { return nil }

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

func TestInspectUntracked(t *testing.T) {
	tracked := []connections.Connection{{InterfaceName: "tracked"}}
	for _, tt := range []struct {
		name      string
		manager   statusManager
		publicKey string
		want      []string
		wantErr   bool
		wantList  int
		wantGets  int
	}{
		{
			name: "no key does not query the kernel",
			manager: statusManager{
				names: []string{"orphan"},
			},
		},
		{
			name: "matching key",
			manager: statusManager{
				names: []string{"tracked", "orphan", "other", "gone"},
				devices: map[string]*wireguard.Device{
					"tracked": {PublicKey: "key"},
					"orphan":  {PublicKey: "key"},
					"other":   {PublicKey: "other"},
				},
			},
			publicKey: "key",
			want:      []string{"orphan"},
			wantList:  1,
			wantGets:  3,
		},
		{
			name: "sorted",
			manager: statusManager{
				names: []string{"b-orphan", "a-orphan"},
				devices: map[string]*wireguard.Device{
					"a-orphan": {PublicKey: "key"},
					"b-orphan": {PublicKey: "key"},
				},
			},
			publicKey: "key",
			want:      []string{"a-orphan", "b-orphan"},
			wantList:  1,
			wantGets:  2,
		},
		{
			name:      "list error",
			manager:   statusManager{listErr: errors.New("list error")},
			publicKey: "key",
			wantErr:   true,
			wantList:  1,
		},
		{
			name:      "device error",
			manager:   statusManager{names: []string{"orphan"}, deviceErr: errors.New("device error")},
			publicKey: "key",
			wantErr:   true,
			wantList:  1,
			wantGets:  1,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			untracked, err := inspectUntracked(tracked, &tt.manager, tt.publicKey)
			if (err != nil) != tt.wantErr || !slices.Equal(untracked, tt.want) || tt.manager.listCalls != tt.wantList || tt.manager.getCalls != tt.wantGets {
				t.Fatalf("untracked = %v, err = %v, list calls = %d, get calls = %d", untracked, err, tt.manager.listCalls, tt.manager.getCalls)
			}
		})
	}
}

func TestStatusSnapshotReportsUntracked(t *testing.T) {
	svc := Service{Paths: Paths{StateDir: t.TempDir()}}
	dir := config.NewDirectoryProvider(svc.Paths.UserConfigDir(42))
	if err := config.NewYamlConfigProvider(dir).StoreData("key", "private"); err != nil {
		t.Fatal(err)
	}
	manager := &statusManager{
		names:   []string{"orphan"},
		devices: map[string]*wireguard.Device{"orphan": {PublicKey: "key"}},
	}
	result, err := svc.statusSnapshotWithManager(42, func() (wireguard.Manager, error) {
		return manager, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if !result.InterfaceChecked || !slices.Equal(result.Untracked, []string{"orphan"}) {
		t.Fatalf("interface checked = %v, untracked = %v", result.InterfaceChecked, result.Untracked)
	}
}

func TestStatusSnapshotSkipsKernelWithoutKeyOrRecords(t *testing.T) {
	svc := Service{Paths: Paths{StateDir: t.TempDir()}}
	calls := 0
	result, err := svc.statusSnapshotWithManager(42, func() (wireguard.Manager, error) {
		calls++
		return &statusManager{}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if calls != 0 || result.InterfaceChecked || len(result.Untracked) != 0 {
		t.Fatalf("kernel was queried without a key or records: calls = %d, result = %+v", calls, result)
	}
}
