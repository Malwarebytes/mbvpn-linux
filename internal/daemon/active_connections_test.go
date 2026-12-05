package daemon

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/malwarebytes/mbvpn-linux/pkg/config"
	"github.com/malwarebytes/mbvpn-linux/pkg/connections"
	"github.com/malwarebytes/mbvpn-linux/pkg/wireguard"
)

func TestHasActiveConnection(t *testing.T) {
	for _, tt := range []struct {
		name       string
		records    map[uint32][]string
		active     map[string]bool
		inspectErr bool
		want       bool
		wantErr    bool
	}{
		{name: "no users"},
		{name: "same user active", records: map[uint32][]string{42: {"first"}}, active: map[string]bool{"first": true}, want: true},
		{name: "other user active", records: map[uint32][]string{42: {"stale"}, 43: {"second"}}, active: map[string]bool{"second": true}, want: true},
		{name: "stale records", records: map[uint32][]string{42: {"first", "second"}}},
		{name: "inspection failure", records: map[uint32][]string{42: {"first"}}, inspectErr: true, wantErr: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			svc := Service{Paths: Paths{StateDir: t.TempDir()}}
			for uid, names := range tt.records {
				store := connections.NewStore(config.NewDirectoryProvider(svc.Paths.UserConfigDir(uid)))
				for _, name := range names {
					if err := store.Save(connections.Connection{InterfaceName: name}); err != nil {
						t.Fatal(err)
					}
				}
			}
			got, err := svc.hasActiveConnection(func(name string) (*wireguard.Device, error) {
				if tt.inspectErr {
					return nil, errors.New("inspection failed")
				}
				if tt.active[name] {
					return &wireguard.Device{Name: name}, nil
				}
				return nil, nil
			})
			if got != tt.want || (err != nil) != tt.wantErr {
				t.Fatalf("hasActiveConnection() = %t, %v; want %t, error %t", got, err, tt.want, tt.wantErr)
			}
			if tt.name == "stale records" {
				store := connections.NewStore(config.NewDirectoryProvider(svc.Paths.UserConfigDir(42)))
				remaining, err := store.List()
				if err != nil || len(remaining) != 0 {
					t.Fatalf("stale records not removed: %v, %v", remaining, err)
				}
			}
			if tt.name == "inspection failure" || tt.name == "same user active" {
				store := connections.NewStore(config.NewDirectoryProvider(svc.Paths.UserConfigDir(42)))
				remaining, err := store.List()
				if err != nil || len(remaining) != 1 || remaining[0].InterfaceName != "first" {
					t.Fatalf("record should be preserved: %v, %v", remaining, err)
				}
			}
		})
	}
}

func TestHasActiveConnectionUnreadableUsers(t *testing.T) {
	svc := Service{Paths: Paths{StateDir: t.TempDir()}}
	if err := os.WriteFile(filepath.Join(svc.Paths.StateDir, "users"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.hasActiveConnection(nil); err == nil {
		t.Fatal("expected an error when the users directory cannot be read")
	}
}

func TestHasActiveConnectionCorruptStore(t *testing.T) {
	svc := Service{Paths: Paths{StateDir: t.TempDir()}}
	dir := filepath.Join(svc.Paths.UserConfigDir(43), "mbvpn")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "connections.json"), []byte("invalid"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.hasActiveConnection(func(string) (*wireguard.Device, error) {
		t.Fatal("should not inspect a corrupt record")
		return nil, nil
	}); err == nil {
		t.Fatal("expected an error for corrupt connection data")
	}
}
