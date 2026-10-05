package servers

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"strings"

	"github.com/malwarebytes/mbvpn-linux/pkg/config"
	"github.com/malwarebytes/mbvpn-linux/pkg/remote"
)

type ServerStorage interface {
	Save(locations *remote.VpnLocations) error
	Get() (*remote.VpnLocations, error)
	GetByServerName(name string) (*remote.Server, error)
}

type Selection struct {
	Server  remote.Server
	Country string
	City    string
}

func NewDefaultServerStorage(dirProvider config.DirectoryProvider) ServerStorage {
	return &DefaultServerStorage{
		dirProvider: dirProvider,
	}
}

type DefaultServerStorage struct {
	dirProvider config.DirectoryProvider
}

func (s *DefaultServerStorage) Save(locations *remote.VpnLocations) error {
	path, err := s.dirProvider.GetServersFile()
	if err != nil {
		return fmt.Errorf("failed to get servers file path: %w", err)
	}

	// Ensure directory exists
	configDir := filepath.Dir(path)
	if err := os.MkdirAll(configDir, 0o755); err != nil {
		return fmt.Errorf("failed to create config directory '%s': %w", configDir, err)
	}

	file, err := os.Create(path)
	if err != nil {
		return fmt.Errorf("failed to create file at path '%s': %w", path, err)
	}
	defer file.Close()

	encoder := json.NewEncoder(file)
	return encoder.Encode(locations)
}

func (s *DefaultServerStorage) Get() (*remote.VpnLocations, error) {
	path, err := s.dirProvider.GetServersFile()
	if err != nil {
		return nil, fmt.Errorf("failed to get servers file path: %w", err)
	}

	file, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("failed to open file at path '%s': %w", path, err)
	}
	defer file.Close()

	var locations remote.VpnLocations
	decoder := json.NewDecoder(file)
	err = decoder.Decode(&locations)
	if err != nil {
		return nil, fmt.Errorf("failed to decode locations from file: %w", err)
	}

	return &locations, nil
}

func (s *DefaultServerStorage) GetByServerName(name string) (*remote.Server, error) {
	locations, err := s.Get()
	if err != nil {
		return nil, fmt.Errorf("failed to get locations: %w", err)
	}
	selected := Select(locations, name)
	if selected == nil {
		return nil, nil
	}
	return &selected.Server, nil
}

func Select(locations *remote.VpnLocations, name string) *Selection {
	for _, country := range locations.Countries {
		for _, city := range country.Cities {
			for _, server := range city.Servers {
				shortHost, _, _ := strings.Cut(server.Hostname, ".")
				if strings.EqualFold(server.Hostname, name) || strings.EqualFold(shortHost, name) {
					return &Selection{Server: server, Country: country.Name, City: city.Name}
				}
			}
			if (strings.EqualFold(city.Code, name) || strings.EqualFold(city.Name, name)) && len(city.Servers) > 0 {
				return &Selection{Server: city.Servers[randomInt(len(city.Servers))], Country: country.Name, City: city.Name}
			}
		}
		if strings.EqualFold(country.Code, name) || strings.EqualFold(country.Name, name) {
			var available []remote.City
			for _, city := range country.Cities {
				if len(city.Servers) > 0 {
					available = append(available, city)
				}
			}
			if len(available) > 0 {
				city := available[randomInt(len(available))]
				return &Selection{Server: city.Servers[randomInt(len(city.Servers))], Country: country.Name, City: city.Name}
			}
		}
	}

	return nil
}

func randomInt(max int) int {
	if max <= 0 {
		return 0
	}
	return rand.Intn(max)
}
