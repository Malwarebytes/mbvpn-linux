package daemon

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"

	"github.com/malwarebytes/mbvpn-linux/pkg/config"
	"github.com/malwarebytes/mbvpn-linux/pkg/connections"
	"github.com/malwarebytes/mbvpn-linux/pkg/wireguard"
)

// hasActiveConnection must be called while holding s.mu.
func (s *Service) hasActiveConnection(getDevice func(string) (*wireguard.Device, error)) (bool, error) {
	users, err := os.ReadDir(filepath.Join(s.Paths.StateDir, "users"))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	for _, user := range users {
		uid, err := strconv.ParseUint(user.Name(), 10, 32)
		if !user.IsDir() || err != nil || strconv.FormatUint(uid, 10) != user.Name() {
			continue
		}
		store := connections.NewStore(config.NewDirectoryProvider(s.Paths.UserConfigDir(uint32(uid))))
		tracked, err := store.List()
		if err != nil {
			return false, err
		}
		for _, connection := range tracked {
			device, err := getDevice(connection.InterfaceName)
			if err != nil {
				return false, err
			}
			if device != nil {
				return true, nil
			}
			if err := store.Delete(connection.InterfaceName); err != nil {
				return false, err
			}
		}
	}
	return false, nil
}
