package vpn

import (
	"errors"
	"net"
	"os"
	"strings"
	"testing"

	"github.com/malwarebytes/mbvpn-linux/pkg/config"
	"github.com/malwarebytes/mbvpn-linux/pkg/connections"
	"github.com/malwarebytes/mbvpn-linux/pkg/remote"
	"github.com/malwarebytes/mbvpn-linux/pkg/servers"
	"github.com/malwarebytes/mbvpn-linux/pkg/wireguard"
)

type connectHolocron struct{ remote.Holocron }

func (connectHolocron) VpnRegisterPublicKey(string, string) (*remote.VpnIpAddresses, error) {
	return &remote.VpnIpAddresses{IpV4: "10.0.0.1/32"}, nil
}

type connectWireGuard struct {
	wireguard.Manager
	configured   wireguard.DeviceConfig
	configureErr error
}

type disconnectWireGuard struct {
	wireguard.Manager
	device  *wireguard.Device
	removed bool
}

func (m *disconnectWireGuard) GetDevice(string) (*wireguard.Device, error) { return m.device, nil }
func (m *disconnectWireGuard) RemoveInterface(string) error {
	m.removed = true
	return nil
}

func TestDisconnectWithResult(t *testing.T) {
	for _, tt := range []struct {
		name, selector string
		device         *wireguard.Device
		want, wantErr  bool
	}{
		{"active", "", &wireguard.Device{PublicKey: "device", Peers: []wireguard.Peer{{PublicKey: "peer"}}}, true, false},
		{"no match", "other", &wireguard.Device{PublicKey: "device", Peers: []wireguard.Peer{{PublicKey: "peer"}}}, false, false},
		{"stale", "", nil, false, false},
		{"unverified", "", &wireguard.Device{PublicKey: "other"}, false, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			store := connections.NewStore(config.NewDirectoryProvider(t.TempDir()))
			if err := store.Save(connections.Connection{InterfaceName: "wg0", ServerName: "server", DevicePublicKey: "device", PeerPublicKey: "peer"}); err != nil {
				t.Fatal(err)
			}
			wg := &disconnectWireGuard{device: tt.device}
			vpn := &DefaultVpn{connections: store, wgManager: wg}
			got, err := vpn.DisconnectWithResult(tt.selector)
			if got != tt.want || (err != nil) != tt.wantErr || wg.removed != tt.want {
				t.Fatalf("DisconnectWithResult() = %t, %v; removed = %t", got, err, wg.removed)
			}
		})
	}
}

func (*connectWireGuard) CreateInterface(string) error { return nil }
func (*connectWireGuard) RemoveInterface(string) error { return nil }
func (m *connectWireGuard) Configure(_ string, cfg wireguard.DeviceConfig) error {
	m.configured = cfg
	return m.configureErr
}
func (*connectWireGuard) AssignAddresses(string, []string) error   { return nil }
func (*connectWireGuard) SetInterfaceUp(string) error              { return nil }
func (*connectWireGuard) AddRoutes(string, []string, net.IP) error { return nil }

func TestConnectWithDetails(t *testing.T) {
	for _, fail := range []bool{false, true} {
		name := "success"
		if fail {
			name = "configure failure"
		}
		t.Run(name, func(t *testing.T) {
			dir := config.NewDirectoryProvider(t.TempDir())
			cfg := config.NewYamlConfigProvider(dir)
			if err := cfg.StoreInstallationToken("token"); err != nil {
				t.Fatal(err)
			}
			if err := cfg.StoreData("device-public", "device-private"); err != nil {
				t.Fatal(err)
			}
			storage := servers.NewDefaultServerStorage(dir)
			locations := &remote.VpnLocations{Countries: []remote.Country{{
				Code: "US", Name: "United States", Cities: []remote.City{
					{Name: "New York", Servers: []remote.Server{{Hostname: "ny.example.com", IPv4AddrIn: "192.0.2.1", PublicKey: "ny-key"}}},
					{Name: "Los Angeles", Servers: []remote.Server{{Hostname: "la.example.com", IPv4AddrIn: "192.0.2.2", PublicKey: "la-key"}}},
				},
			}}}
			if err := storage.Save(locations); err != nil {
				t.Fatal(err)
			}
			wg := &connectWireGuard{}
			if fail {
				wg.configureErr = errors.New("configure failed")
			}
			vpn := &DefaultVpn{cfgProvider: cfg, holocron: connectHolocron{}, serverStorage: storage, wgManager: wg, connections: connections.NewStore(dir)}
			selected, err := vpn.ConnectWithDetails("US")
			if fail {
				if err == nil || selected != nil {
					t.Fatalf("expected error and no selection, got %+v, %v", selected, err)
				}
				return
			}
			if err != nil || selected == nil {
				t.Fatalf("connect failed: %v", err)
			}
			if selected.Country != "United States" || len(wg.configured.Peers) != 1 || wg.configured.Peers[0].PublicKey != selected.Server.PublicKey || wg.configured.Peers[0].Endpoint != selected.Server.IPv4AddrIn+":51820" {
				t.Fatalf("reported selection does not match configured peer: %+v, %+v", selected, wg.configured.Peers)
			}
			if (selected.City == "New York" && selected.Server.Hostname != "ny.example.com") || (selected.City == "Los Angeles" && selected.Server.Hostname != "la.example.com") || (selected.City != "New York" && selected.City != "Los Angeles") {
				t.Fatalf("reported city does not match server: %+v", selected)
			}
		})
	}
}

func TestConnectUnknownSelectorSuggestsLocations(t *testing.T) {
	dir := config.NewDirectoryProvider(t.TempDir())
	cfg := config.NewYamlConfigProvider(dir)
	if err := cfg.StoreInstallationToken("token"); err != nil {
		t.Fatal(err)
	}
	storage := servers.NewDefaultServerStorage(dir)
	if err := storage.Save(&remote.VpnLocations{}); err != nil {
		t.Fatal(err)
	}
	vpn := &DefaultVpn{cfgProvider: cfg, serverStorage: storage}
	_, err := vpn.ConnectWithDetails("missing")
	if err == nil || !strings.Contains(err.Error(), `No server or location matches "missing"`) || !strings.Contains(err.Error(), "mbvpn servers") || !strings.Contains(err.Error(), "mbvpn cities") || !strings.Contains(err.Error(), "mbvpn countries") {
		t.Fatalf("unexpected error: %v", err)
	}
}

// Mock DirectoryProvider for error testing
type mockDirectoryProvider struct {
	shouldError bool
}

func (m *mockDirectoryProvider) GetConfigDir() (string, error) {
	if m.shouldError {
		return "", os.ErrPermission
	}
	return "", nil
}

func (m *mockDirectoryProvider) GetServersDir() (string, error) {
	if m.shouldError {
		return "", os.ErrPermission
	}
	return "", nil
}

func (m *mockDirectoryProvider) GetConfigFile() (string, error) {
	if m.shouldError {
		return "", os.ErrPermission
	}
	return "", nil
}

func (m *mockDirectoryProvider) GetMachineIDFile() (string, error) {
	if m.shouldError {
		return "", os.ErrPermission
	}
	return "", nil
}

func (m *mockDirectoryProvider) GetServersFile() (string, error) {
	if m.shouldError {
		return "", os.ErrPermission
	}
	return "", nil
}

func TestGetCountryFlag(t *testing.T) {
	tests := []struct {
		name        string
		countryCode string
		expected    string
	}{
		{"United States", "US", "🇺🇸"},
		{"United Kingdom", "GB", "🇬🇧"},
		{"Germany", "DE", "🇩🇪"},
		{"Japan", "JP", "🇯🇵"},
		{"Canada", "CA", "🇨🇦"},
		{"France", "FR", "🇫🇷"},
		{"Australia", "AU", "🇦🇺"},
		{"Brazil", "BR", "🇧🇷"},
		{"India", "IN", "🇮🇳"},
		{"China", "CN", "🇨🇳"},
		{"Russia", "RU", "🇷🇺"},
		{"South Africa", "ZA", "🇿🇦"},
		{"Netherlands", "NL", "🇳🇱"},
		{"Sweden", "SE", "🇸🇪"},
		{"Switzerland", "CH", "🇨🇭"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := getCountryFlag(tt.countryCode)
			if result != tt.expected {
				t.Errorf("getCountryFlag(%s) = %s, expected %s", tt.countryCode, result, tt.expected)
			}
		})
	}
}

func TestGetCountryFlag_CaseInsensitive(t *testing.T) {
	tests := []struct {
		input    string
		expected string
	}{
		{"us", "🇺🇸"},
		{"Us", "🇺🇸"},
		{"US", "🇺🇸"},
		{"uS", "🇺🇸"},
	}

	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			result := getCountryFlag(tt.input)
			if result != tt.expected {
				t.Errorf("getCountryFlag(%s) = %s, expected %s", tt.input, result, tt.expected)
			}
		})
	}
}

func TestGetCountryFlag_UnknownCountry(t *testing.T) {
	tests := []struct {
		name        string
		countryCode string
	}{
		{"Unknown two letter code", "XX"},
		{"Made up code", "ZZ"},
		{"Another unknown", "QQ"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := getCountryFlag(tt.countryCode)
			// Should generate a flag from Unicode Regional Indicator symbols
			if len(result) == 0 {
				t.Errorf("getCountryFlag(%s) should return non-empty result", tt.countryCode)
			}
			// Verify it's not the default globe
			if result == "🌍" {
				t.Errorf("getCountryFlag(%s) should generate flag, not default to globe", tt.countryCode)
			}
		})
	}
}

func TestGetCountryFlag_InvalidInput(t *testing.T) {
	tests := []struct {
		name        string
		countryCode string
		expected    string
	}{
		{"Empty string", "", "🌍"},
		{"Single character", "A", "🌍"},
		{"Three characters", "USA", "🌍"},
		{"Long string", "UNITED_STATES", "🌍"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := getCountryFlag(tt.countryCode)
			if result != tt.expected {
				t.Errorf("getCountryFlag(%s) = %s, expected %s", tt.countryCode, result, tt.expected)
			}
		})
	}
}

func TestGetCountryFlag_NonLetterInput(t *testing.T) {
	// Test that non-letter inputs generate flags rather than globe
	// This is the actual behavior of the function which converts any 2-char input to Unicode flags
	tests := []struct {
		name        string
		countryCode string
	}{
		{"Numbers", "12"},
		{"Special characters", "!@"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := getCountryFlag(tt.countryCode)
			// For 2-character inputs, the function generates Unicode flags even for non-letters
			// The specific flag depends on the Unicode values, so we just verify it's not empty and not the globe
			if result == "" {
				t.Errorf("getCountryFlag(%s) should return non-empty result", tt.countryCode)
			}
			if result == "🌍" {
				t.Errorf("getCountryFlag(%s) should generate flag for 2-char input, not globe", tt.countryCode)
			}
		})
	}
}

func TestGetCountryFlag_AllMappedCountries(t *testing.T) {
	// Test that all mapped countries return their expected flags
	// This ensures the hardcoded map is working correctly
	mappedCountries := map[string]string{
		"AF": "🇦🇫", "AL": "🇦🇱", "DZ": "🇩🇿", "AR": "🇦🇷", "AM": "🇦🇲",
		"AU": "🇦🇺", "AT": "🇦🇹", "AZ": "🇦🇿", "BH": "🇧🇭", "BD": "🇧🇩",
		"BY": "🇧🇾", "BE": "🇧🇪", "BO": "🇧🇴", "BA": "🇧🇦", "BR": "🇧🇷",
		"KH": "🇰🇭", "CA": "🇨🇦", "CL": "🇨🇱", "CN": "🇨🇳", "CO": "🇨🇴",
		"CR": "🇨🇷", "HR": "🇭🇷", "CU": "🇨🇺", "CY": "🇨🇾", "CZ": "🇨🇿",
		"DK": "🇩🇰", "DO": "🇩🇴", "EC": "🇪🇨", "EG": "🇪🇬", "SV": "🇸🇻",
		"EE": "🇪🇪", "FI": "🇫🇮", "FR": "🇫🇷", "GE": "🇬🇪", "DE": "🇩🇪",
		"GH": "🇬🇭", "GB": "🇬🇧", "GR": "🇬🇷", "GT": "🇬🇹", "HK": "🇭🇰",
		"HN": "🇭🇳", "HU": "🇭🇺", "IS": "🇮🇸", "IN": "🇮🇳", "ID": "🇮🇩",
		"IR": "🇮🇷", "IQ": "🇮🇶", "IE": "🇮🇪", "IL": "🇮🇱", "IT": "🇮🇹",
		"JM": "🇯🇲", "JP": "🇯🇵", "JO": "🇯🇴", "KZ": "🇰🇿", "KE": "🇰🇪",
		"KR": "🇰🇷", "KW": "🇰🇼", "LV": "🇱🇻", "LB": "🇱🇧", "LY": "🇱🇾",
		"LT": "🇱🇹", "LU": "🇱🇺", "MK": "🇲🇰", "MY": "🇲🇾", "MT": "🇲🇹",
		"MX": "🇲🇽", "MD": "🇲🇩", "MN": "🇲🇳", "ME": "🇲🇪", "MA": "🇲🇦",
		"MM": "🇲🇲", "NP": "🇳🇵", "NL": "🇳🇱", "NZ": "🇳🇿", "NI": "🇳🇮",
		"NG": "🇳🇬", "NO": "🇳🇴", "OM": "🇴🇲", "PK": "🇵🇰", "PA": "🇵🇦",
		"PY": "🇵🇾", "PE": "🇵🇪", "PH": "🇵🇭", "PL": "🇵🇱", "PT": "🇵🇹",
		"PR": "🇵🇷", "QA": "🇶🇦", "RO": "🇷🇴", "RU": "🇷🇺", "SA": "🇸🇦",
		"RS": "🇷🇸", "SG": "🇸🇬", "SK": "🇸🇰", "SI": "🇸🇮", "ZA": "🇿🇦",
		"ES": "🇪🇸", "LK": "🇱🇰", "SD": "🇸🇩", "SE": "🇸🇪", "CH": "🇨🇭",
		"SY": "🇸🇾", "TW": "🇹🇼", "TJ": "🇹🇯", "TH": "🇹🇭", "TN": "🇹🇳",
		"TR": "🇹🇷", "TM": "🇹🇲", "UA": "🇺🇦", "AE": "🇦🇪", "US": "🇺🇸",
		"UY": "🇺🇾", "UZ": "🇺🇿", "VE": "🇻🇪", "VN": "🇻🇳",
	}

	for code, expectedFlag := range mappedCountries {
		t.Run(code, func(t *testing.T) {
			result := getCountryFlag(code)
			if result != expectedFlag {
				t.Errorf("getCountryFlag(%s) = %s, expected %s", code, result, expectedFlag)
			}
		})
	}
}

// TestVpnInterface verifies that DefaultVpn implements the Vpn interface
func TestVpnInterface(t *testing.T) {
	// This test ensures DefaultVpn implements all required methods
	var vpn Vpn = &DefaultVpn{}
	_ = vpn // Use the variable to avoid unused variable error
}

// Test helper functions and edge cases
func TestGenerateKeys(t *testing.T) {
	// Test key generation
	publicKey, preSharedKey, privateKey, err := generateKeys()
	if err != nil {
		t.Fatalf("generateKeys should succeed: %v", err)
	}

	// Verify keys are not empty
	if publicKey.String() == "" {
		t.Error("Public key should not be empty")
	}
	if preSharedKey.String() == "" {
		t.Error("Pre-shared key should not be empty")
	}
	if privateKey.String() == "" {
		t.Error("Private key should not be empty")
	}

	// Verify public key matches private key
	expectedPublicKey := privateKey.PublicKey()
	if publicKey.String() != expectedPublicKey.String() {
		t.Error("Public key should match the private key's public key")
	}

	// Test that multiple calls generate different keys
	publicKey2, _, privateKey2, err := generateKeys()
	if err != nil {
		t.Fatalf("Second generateKeys should succeed: %v", err)
	}

	if publicKey.String() == publicKey2.String() {
		t.Error("Multiple calls should generate different public keys")
	}
	if privateKey.String() == privateKey2.String() {
		t.Error("Multiple calls should generate different private keys")
	}
}

// Test NewDefaultVpn constructor - requires root/CAP_NET_ADMIN
func TestNewDefaultVpn(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("requires root or CAP_NET_ADMIN")
	}

	dirProvider, err := config.NewDefaultDirectoryProvider()
	if err != nil {
		t.Fatalf("Failed to create directory provider: %v", err)
	}

	_, err = NewDefaultVpn(nil, nil, nil, dirProvider)
	if err != nil {
		t.Fatalf("NewDefaultVpn should succeed with root/CAP_NET_ADMIN: %v", err)
	}
}

func TestSanitizeInterfaceName(t *testing.T) {
	tests := []struct {
		name     string
		hostname string
		expected string
	}{
		{"simple hostname", "server1.example.com", "server1"},
		{"hostname with dashes", "us-east-01.vpn.example.com", "us-east-01"},
		{"long hostname", "very-long-server-name-that-exceeds-limit.example.com", "very-long-serve"},
		{"special chars", "server!@#$%^&*().example.com", "server"},
		{"underscores", "server_01.example.com", "server_01"},
		{"mixed case", "ServerName.example.com", "ServerName"},
		{"numbers only", "12345.example.com", "12345"},
		{"empty after sanitize", "!@#$.example.com", ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := sanitizeInterfaceName(tt.hostname)
			if result != tt.expected {
				t.Errorf("sanitizeInterfaceName(%s) = %s, expected %s", tt.hostname, result, tt.expected)
			}
		})
	}
}

func TestMatchesConnection(t *testing.T) {
	tests := []struct {
		name     string
		cfg      string
		conn     connections.Connection
		expected bool
	}{
		{"matching server name", "server1", connections.Connection{ServerName: "server1"}, true},
		{"matching interface name", "wg0", connections.Connection{InterfaceName: "wg0"}, true},
		{"non-matching server name", "server2", connections.Connection{ServerName: "server1"}, false},
		{"non-matching interface name", "wg1", connections.Connection{InterfaceName: "wg0"}, false},
		{"empty selector", "", connections.Connection{ServerName: "server1", InterfaceName: "wg0"}, true},
		{"full hostname", "us-nyc-wg-001.example.com", connections.Connection{ServerName: "us-nyc-wg-001", InterfaceName: "us-nyc-wg-001"}, true},
		{"truncated interface name", "averylongservername123", connections.Connection{ServerName: "averylongservername123", InterfaceName: "averylongserver"}, true},
		{"full hostname of other server", "us-nyc-wg-002.example.com", connections.Connection{ServerName: "us-nyc-wg-001", InterfaceName: "us-nyc-wg-001"}, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := matchesConnection(tt.cfg, tt.conn)
			if result != tt.expected {
				t.Errorf("matchesConnection(%s, %+v) = %v, expected %v", tt.cfg, tt.conn, result, tt.expected)
			}
		})
	}
}

func TestFormatBytes(t *testing.T) {
	tests := []struct {
		name     string
		bytes    int64
		expected string
	}{
		{"zero bytes", 0, "0 B"},
		{"small bytes", 512, "512 B"},
		{"one KB", 1024, "1.0 KB"},
		{"1.5 KB", 1536, "1.5 KB"},
		{"one MB", 1024 * 1024, "1.0 MB"},
		{"one GB", 1024 * 1024 * 1024, "1.0 GB"},
		{"one TB", 1024 * 1024 * 1024 * 1024, "1.0 TB"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := formatBytes(tt.bytes)
			if result != tt.expected {
				t.Errorf("formatBytes(%d) = %s, expected %s", tt.bytes, result, tt.expected)
			}
		})
	}
}

func TestGenerateKeys_ErrorPaths(t *testing.T) {
	// This test mainly verifies the function signature and return types
	publicKey, preSharedKey, privateKey, err := generateKeys()
	if err != nil {
		t.Fatalf("generateKeys should succeed: %v", err)
	}

	// Test that the keys are different (coverage for key generation logic)
	if publicKey.String() == preSharedKey.String() {
		t.Error("Public key and pre-shared key should be different")
	}

	if publicKey.String() == privateKey.String() {
		t.Error("Public key and private key should be different")
	}

	if preSharedKey.String() == privateKey.String() {
		t.Error("Pre-shared key and private key should be different")
	}
}

// Benchmark tests
func BenchmarkGetCountryFlag(b *testing.B) {
	for i := 0; i < b.N; i++ {
		getCountryFlag("US")
	}
}

func BenchmarkGetCountryFlag_Unknown(b *testing.B) {
	for i := 0; i < b.N; i++ {
		getCountryFlag("XX")
	}
}

func BenchmarkGenerateKeys(b *testing.B) {
	for i := 0; i < b.N; i++ {
		generateKeys()
	}
}

func BenchmarkSanitizeInterfaceName(b *testing.B) {
	for i := 0; i < b.N; i++ {
		sanitizeInterfaceName("very-long-server-name.example.com")
	}
}
