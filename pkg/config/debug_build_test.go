//go:build mbvpn_debug

package config

import "testing"

func TestDebugBuild(t *testing.T) {
	if !Debug() {
		t.Error("Debug() should be enabled in debug builds")
	}
}
