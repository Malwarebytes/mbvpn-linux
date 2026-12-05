package servers

import (
	"encoding/json"
	"errors"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/malwarebytes/mbvpn-linux/pkg/config"
	errs "github.com/malwarebytes/mbvpn-linux/pkg/errors"
	"github.com/malwarebytes/mbvpn-linux/pkg/remote"
)

// setupTestDir creates a temporary directory and returns a directory provider for testing
func setupTestDir(t *testing.T) (config.DirectoryProvider, func()) {
	tempDir := t.TempDir()
	configDir := filepath.Join(tempDir, "mbvpn")
	err := os.MkdirAll(configDir, 0755)
	if err != nil {
		t.Fatalf("Failed to create test config directory: %v", err)
	}

	dirProvider := config.NewDirectoryProvider(tempDir)

	return dirProvider, func() {
		// No cleanup needed as t.TempDir() handles it
	}
}

// createTestLocations creates sample VPN locations for testing
func createTestLocations() *remote.VpnLocations {
	return &remote.VpnLocations{
		Countries: []remote.Country{
			{
				Code:        "US",
				Name:        "United States",
				DefaultCity: "NYC",
				Cities: []remote.City{
					{
						Code:      "NYC",
						UnLocode:  "USNYC",
						Name:      "New York",
						Latitude:  40.7128,
						Longitude: -74.0060,
						Servers: []remote.Server{
							{
								Hostname:     "vpn01.us.example.com",
								IPv4AddrIn:   "203.0.113.1",
								IPv6AddrIn:   "2001:db8::1",
								Weight:       100,
								PublicKey:    "test-public-key-1",
								PortRanges:   []remote.PortRange{{From: 51820, To: 51830}},
								MultihopPort: 51821,
								IPv4Gateway:  "203.0.113.254",
								IPv6Gateway:  "2001:db8::254",
							},
							{
								Hostname:  "vpn02.us.example.com",
								Weight:    80,
								PublicKey: "test-public-key-2",
							},
						},
					},
					{
						Code: "LAX",
						Name: "Los Angeles",
						Servers: []remote.Server{
							{
								Hostname:  "vpn01.lax.example.com",
								Weight:    90,
								PublicKey: "test-public-key-3",
							},
						},
					},
				},
			},
			{
				Code: "UK",
				Name: "United Kingdom",
				Cities: []remote.City{
					{
						Code: "LON",
						Name: "London",
						Servers: []remote.Server{
							{
								Hostname:  "vpn01.uk.example.com",
								Weight:    95,
								PublicKey: "test-public-key-4",
							},
						},
					},
				},
			},
		},
	}
}

func TestNewDefaultServerStorage(t *testing.T) {
	dirProvider, cleanup := setupTestDir(t)
	defer cleanup()

	storage := NewDefaultServerStorage(dirProvider)
	if storage == nil {
		t.Fatal("NewDefaultServerStorage should return a non-nil storage")
	}

	// Verify it implements the interface
	var _ ServerStorage = storage
}

func TestDefaultServerStorage_Save(t *testing.T) {
	dirProvider, cleanup := setupTestDir(t)
	defer cleanup()

	storage := NewDefaultServerStorage(dirProvider)
	locations := createTestLocations()

	t.Run("Save locations successfully", func(t *testing.T) {
		err := storage.Save(locations)
		if err != nil {
			t.Fatalf("Save should succeed: %v", err)
		}

		// Verify file was created
		filePath, _ := dirProvider.GetServersFile()

		if _, err := os.Stat(filePath); os.IsNotExist(err) {
			t.Error("servers.json file should be created")
		}

		// Verify file contents
		data, err := os.ReadFile(filePath)
		if err != nil {
			t.Fatalf("Failed to read saved file: %v", err)
		}

		var saved remote.VpnLocations
		err = json.Unmarshal(data, &saved)
		if err != nil {
			t.Fatalf("Failed to unmarshal saved data: %v", err)
		}

		if len(saved.Countries) != len(locations.Countries) {
			t.Errorf("Expected %d countries, got %d", len(locations.Countries), len(saved.Countries))
		}
	})

	t.Run("Save with nil locations", func(t *testing.T) {
		err := storage.Save(nil)
		if err != nil {
			t.Fatalf("Save should handle nil locations: %v", err)
		}
	})
}

func TestDefaultServerStorage_Save_Errors(t *testing.T) {
	locations := createTestLocations()

	t.Run("Error when directory provider fails", func(t *testing.T) {
		mockDirProvider := &mockDirectoryProvider{shouldError: true}
		storage := NewDefaultServerStorage(mockDirProvider)

		err := storage.Save(locations)
		if err == nil {
			t.Error("Save should fail when directory provider fails")
		}
		if !strings.Contains(err.Error(), "failed to get servers file path") {
			t.Errorf("Expected error about servers file path, got: %v", err)
		}
	})

	t.Run("Error when directory is not writable", func(t *testing.T) {
		dirProvider, cleanup := setupTestDir(t)
		defer cleanup()

		storage := NewDefaultServerStorage(dirProvider)

		// Make config directory read-only
		configDir, _ := dirProvider.GetConfigDir()
		err := os.Chmod(configDir, 0555) // read and execute only
		if err != nil {
			t.Fatalf("Failed to change directory permissions: %v", err)
		}

		// Ensure permissions cleanup happens even if test fails
		defer func() {
			os.Chmod(configDir, 0755)
		}()

		err = storage.Save(locations)
		// Running as root may bypass permission restrictions
		if os.Getuid() == 0 {
			t.Skip("Test running as root, skipping permission test")
			return
		}
		if err == nil {
			t.Error("Save should fail when directory is not writable")
			return
		}
		if !strings.Contains(err.Error(), "failed to create file") {
			t.Errorf("Expected error about creating file, got: %v", err)
		}
	})
}

// mockDirectoryProvider for error testing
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

func TestDefaultServerStorage_Get(t *testing.T) {
	dirProvider, cleanup := setupTestDir(t)
	defer cleanup()

	storage := NewDefaultServerStorage(dirProvider)
	originalLocations := createTestLocations()

	t.Run("Get after save", func(t *testing.T) {
		// First save the data
		err := storage.Save(originalLocations)
		if err != nil {
			t.Fatalf("Failed to save locations: %v", err)
		}

		// Then retrieve it
		locations, err := storage.Get()
		if err != nil {
			t.Fatalf("Get should succeed: %v", err)
		}

		if locations == nil {
			t.Fatal("Get should return non-nil locations")
		}

		if len(locations.Countries) != len(originalLocations.Countries) {
			t.Errorf("Expected %d countries, got %d", len(originalLocations.Countries), len(locations.Countries))
		}

		// Verify specific data
		if locations.Countries[0].Code != "US" {
			t.Errorf("Expected first country code 'US', got '%s'", locations.Countries[0].Code)
		}
	})

	t.Run("Get non-existent file", func(t *testing.T) {
		// Create a fresh temporary directory for this test
		freshDirProvider, freshCleanup := setupTestDir(t)
		defer freshCleanup()

		// Use a fresh storage instance with no saved data
		newStorage := NewDefaultServerStorage(freshDirProvider)

		_, err := newStorage.Get()
		if err == nil {
			t.Error("Get should fail when file doesn't exist")
		} else if !strings.Contains(err.Error(), "failed to open file") {
			t.Errorf("Expected error about opening file, got: %v", err)
		}
	})

	t.Run("Get corrupted file", func(t *testing.T) {
		// Create corrupted JSON file
		filePath, _ := dirProvider.GetServersFile()

		err := os.WriteFile(filePath, []byte("invalid json {"), 0644)
		if err != nil {
			t.Fatalf("Failed to create corrupted file: %v", err)
		}

		_, err = storage.Get()
		if err == nil {
			t.Error("Get should fail with corrupted JSON")
		}
		if err != nil && !strings.Contains(err.Error(), "failed to decode") {
			t.Errorf("Expected decode error, got: %v", err)
		}
	})
}

func TestDefaultServerStorage_Get_Errors(t *testing.T) {
	t.Run("Error when directory provider fails", func(t *testing.T) {
		mockDirProvider := &mockDirectoryProvider{shouldError: true}
		storage := NewDefaultServerStorage(mockDirProvider)

		_, err := storage.Get()
		if err == nil {
			t.Error("Get should fail when directory provider fails")
		}
		if !strings.Contains(err.Error(), "failed to get servers file path") {
			t.Errorf("Expected error about servers file path, got: %v", err)
		}
	})
}

func TestSelectWithEmptyName(t *testing.T) {
	locations := createTestLocations()
	loc, err := Select(locations, "")
	if !errors.Is(err, errs.ErrNotFound) {
		t.Errorf("select with empty name should return ErrNotFound, got: %v", err)
	}
	if loc != nil {
		t.Errorf("select with empty name should return nil location, got: %+v", loc)
	}

	loc, err = Select(locations, "unknown_server")
	if !errors.Is(err, errs.ErrNotFound) {
		t.Errorf("select with unknown server should return ErrNotFound, got: %v", err)
	}
	if loc != nil {
		t.Errorf("select with unknown server should return nil location, got: %+v", loc)
	}
}

func TestSelectReportsLocationOfSelectedServer(t *testing.T) {
	locations := createTestLocations()
	for _, tt := range []struct {
		selector string
		country  string
		city     string
		hostname string
	}{
		{"vpn02.us.example.com", "United States", "New York", "vpn02.us.example.com"},
		{"vpn01.lax.example.com", "United States", "Los Angeles", "vpn01.lax.example.com"},
		{"vpn01.LAX.example.com", "United States", "Los Angeles", "vpn01.lax.example.com"},
		{"VPN01.LAX.example.com", "United States", "Los Angeles", "vpn01.lax.example.com"},
		{"Vpn01.Uk.Example.Com", "United Kingdom", "London", "vpn01.uk.example.com"},
		{"vpn01", "United States", "New York", "vpn01.us.example.com"},
		{"VPN01", "United States", "New York", "vpn01.us.example.com"},
		{"VPN02", "United States", "New York", "vpn02.us.example.com"},
		{"NYC", "United States", "New York", ""},
		{"nyc", "United States", "New York", ""},
		{"lAx", "United States", "Los Angeles", ""},
		{"New York", "United States", "New York", ""},
		{"NEW YORK", "United States", "New York", ""},
		{"LOS ANGELES", "United States", "Los Angeles", ""},
		{"US", "United States", "", ""},
		{"us", "United States", "", ""},
		{"Uk", "United Kingdom", "London", ""},
		{"united states", "United States", "", ""},
		{"United Kingdom", "United Kingdom", "London", ""},
		{"UNITED KINGDOM", "United Kingdom", "London", ""},
	} {
		t.Run(tt.selector, func(t *testing.T) {
			for range 50 {
				selected, err := Select(locations, tt.selector)
				if err != nil || selected == nil || selected.Country != tt.country || (tt.city != "" && selected.City != tt.city) {
					t.Fatalf("unexpected selection: %+v, error: %v", selected, err)
				}
				if tt.hostname != "" && selected.Server.Hostname != tt.hostname {
					t.Fatalf("hostname = %q, want %q", selected.Server.Hostname, tt.hostname)
				}
				matched := false
				for _, country := range locations.Countries {
					for _, city := range country.Cities {
						for _, server := range city.Servers {
							if server.Hostname == selected.Server.Hostname && city.Name == selected.City && country.Name == selected.Country {
								matched = true
							}
						}
					}
				}
				if !matched {
					t.Fatalf("location does not match server: %+v", selected)
				}
			}
		})
	}
}

func TestSelectSkipsEmptyLocations(t *testing.T) {
	locations := &remote.VpnLocations{Countries: []remote.Country{
		{Code: "EMPTY"},
		{Code: "US", Name: "United States", Cities: []remote.City{
			{Code: "EMPTYCITY"},
			{Code: "NYC", Name: "New York", Servers: []remote.Server{{Hostname: "vpn.example.com"}}},
		}},
	}}
	for _, selector := range []string{"EMPTY", "EMPTYCITY", "missing"} {
		if got, err := Select(locations, selector); err == nil || got != nil {
			t.Errorf("Select(%q) = %+v, want nil", selector, got)
		}
	}
	for range 50 {
		selected, err := Select(locations, "US")
		if err != nil || selected == nil || selected.City != "New York" || selected.Server.Hostname != "vpn.example.com" {
			t.Fatalf("unexpected selection: %+v", selected)
		}
	}
}

func TestRandomInt(t *testing.T) {
	// Set a seed for reproducible tests
	rand.Seed(time.Now().UnixNano())

	t.Run("Random int within range", func(t *testing.T) {
		max := 10
		for range 100 {
			result := randomInt(max)
			if result < 0 || result >= max {
				t.Errorf("randomInt(%d) returned %d, should be 0 <= result < %d", max, result, max)
			}
		}
	})

	t.Run("Random int with max 1", func(t *testing.T) {
		result := randomInt(1)
		if result != 0 {
			t.Errorf("randomInt(1) should always return 0, got %d", result)
		}
	})

	t.Run("Max zero returns zero", func(t *testing.T) {
		defer func() {
			if r := recover(); r != nil {
				t.Fatalf("randomInt(0) panicked: %v", r)
			}
		}()

		result := randomInt(0)
		if result != 0 {
			t.Errorf("randomInt(0) should return 0, got %d", result)
		}
	})

	t.Run("Random distribution", func(t *testing.T) {
		// Test that randomInt produces different values over multiple calls
		max := 10
		results := make(map[int]bool)

		for range 100 {
			result := randomInt(max)
			results[result] = true
		}

		// We should see at least a few different values in 100 calls
		if len(results) < 3 {
			t.Errorf("Expected at least 3 different values in 100 calls, got %d", len(results))
		}
	})
}

func TestServerStorage_Interface(t *testing.T) {
	// Test that DefaultServerStorage implements ServerStorage interface
	tempDir := t.TempDir()
	dirProvider := config.NewDirectoryProvider(tempDir)
	var storage ServerStorage = NewDefaultServerStorage(dirProvider)

	// Interface compliance test - this will fail to compile if interface is not implemented
	_ = storage
}
