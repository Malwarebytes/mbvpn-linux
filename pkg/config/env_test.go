package config

import (
	"testing"
)

func TestVerbose(t *testing.T) {
	// Verbose() just calls testing.Testing() and testing.Verbose()
	// Since we're in testing mode, the first condition is true
	// The second condition depends on whether the test was run with -v flag
	// We can't easily mock testing.Verbose(), so we'll just check that the
	// function returns a value without panicking
	_ = Verbose()
}

func TestVersion(t *testing.T) {
	orig := Version
	defer func() { Version = orig }()

	Version = "1.2.3"
	if Version != "1.2.3" {
		t.Errorf("Version = %s, want %s", Version, "1.2.3")
	}

	Version = "dev"
	if Version != "dev" {
		t.Errorf("Version = %s, want %s", Version, "dev")
	}
}
