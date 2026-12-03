//go:build !mbvpn_debug

package config

import "testing"

func TestReleaseBuild(t *testing.T) {
	if Debug() {
		t.Error("Debug() should be disabled in release builds, including tests")
	}
}
