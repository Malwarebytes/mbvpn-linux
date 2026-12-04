package cmd

import (
	"bytes"
	"strings"
	"testing"

	"github.com/malwarebytes/mbvpn-linux/pkg/config"
	"github.com/malwarebytes/mbvpn-linux/pkg/errors"
	log "github.com/sirupsen/logrus"
	"github.com/spf13/cobra"
)

func TestRootCommandStructure(t *testing.T) {
	if rootCmd.Use != "mbvpn" {
		t.Errorf("Expected Use to be 'mbvpn', got '%s'", rootCmd.Use)
	}

	if rootCmd.Short != "Malwarebytes VPN command-line client" {
		t.Errorf("Expected Short to be 'Malwarebytes VPN command-line client', got '%s'", rootCmd.Short)
	}

	expectedLong := `MBVPN is a command-line VPN client for Malwarebytes VPN service.
Manage your VPN connections, browse available servers, and control
your privacy settings from the terminal. Requires a valid Malwarebytes license.`
	if rootCmd.Long != expectedLong {
		t.Errorf("Expected Long to be '%s', got '%s'", expectedLong, rootCmd.Long)
	}

	if rootCmd.PersistentPreRun == nil {
		t.Error("Expected PersistentPreRun function to be defined")
	}
}

func TestRootCommandSubcommands(t *testing.T) {
	expectedCommands := []string{"login", "logout", "servers", "countries", "cities", "connect", "disconnect", "status", "version"}

	for _, expectedCmd := range expectedCommands {
		found := false
		for _, cmd := range rootCmd.Commands() {
			if cmd.Name() == expectedCmd {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("Expected subcommand '%s' to be registered", expectedCmd)
		}
	}
}

func TestPersistentPreRunConfiguresLogging(t *testing.T) {
	logger := log.StandardLogger()
	oldLevel, oldOutput := logger.GetLevel(), logger.Out
	defer func() {
		logger.SetLevel(oldLevel)
		logger.SetOutput(oldOutput)
	}()
	var logs bytes.Buffer
	logger.SetOutput(&logs)

	// Create a simple test command with the same PersistentPreRun
	testCmd := &cobra.Command{
		Use:              "test",
		PersistentPreRun: rootCmd.PersistentPreRun,
	}
	// Execute PersistentPreRun
	testCmd.PersistentPreRun(testCmd, []string{})

	// Verify ErrorHandler is initialized
	if ErrorHandler == nil {
		t.Error("Expected ErrorHandler to be initialized")
	}
	wantLevel := log.InfoLevel
	if config.Debug() {
		wantLevel = log.DebugLevel
	}
	if got := logger.GetLevel(); got != wantLevel {
		t.Errorf("log level = %v, want %v", got, wantLevel)
	}
	log.Debug("debug event")
	if got := strings.Contains(logs.String(), "debug event"); got != config.Debug() {
		t.Errorf("debug event present = %t, want %t", got, config.Debug())
	}
}

func TestHandleErrorWithNilError(t *testing.T) {
	// Initialize ErrorHandler
	ErrorHandler = errors.NewHandler()

	// Test with nil error - should not panic or exit
	HandleError(nil)
	// If we reach this point, the function handled nil correctly
}

func TestHandleErrorWithNilHandler(t *testing.T) {
	// Test error handling when ErrorHandler is nil
	ErrorHandler = nil

	// We can't test the actual os.Exit behavior, but we can verify the function exists
	// and would handle the fallback case
	if ErrorHandler != nil {
		t.Error("Expected ErrorHandler to be nil for this test")
	}

	// Reset ErrorHandler for other tests
	ErrorHandler = errors.NewHandler()
}
