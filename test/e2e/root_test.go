//go:build e2e

package e2e

import (
	"strings"
	"testing"
)

func TestRootCommandNoArgs(t *testing.T) {
	// Create a temporary home directory
	homeDir := setupTestHome(t)
	defer cleanupTestHome(t, homeDir)

	// Execute the root command without arguments
	output, err := execCommand(t, []string{}, homeDir)

	if err != nil {
		t.Errorf("root command without arguments failed with error: %v", err)
	}

	// Should show help text when no arguments are provided
	if !strings.Contains(output, "MBVPN is a command-line VPN client") {
		t.Errorf("expected help text in output, got: %s", output)
	}

	// Should show usage information
	if !strings.Contains(output, "Usage:") {
		t.Errorf("expected usage information in output, got: %s", output)
	}

	// Should show available commands
	if !strings.Contains(output, "Available Commands:") {
		t.Errorf("expected available commands section in output, got: %s", output)
	}
}

func TestRootCommandWithHelp(t *testing.T) {
	// Create a temporary home directory
	homeDir := setupTestHome(t)
	defer cleanupTestHome(t, homeDir)

	// Execute the root command with help flag
	output, err := execCommand(t, []string{"--help"}, homeDir)

	if err != nil {
		t.Errorf("root command with help flag failed with error: %v", err)
	}

	// Should show detailed help text
	if !strings.Contains(output, "MBVPN is a command-line VPN client for Malwarebytes VPN service") {
		t.Errorf("expected short description in help output, got: %s", output)
	}

	// Should show long description
	if !strings.Contains(output, "MBVPN is a command-line VPN client for Malwarebytes VPN service") {
		t.Errorf("expected long description in help output, got: %s", output)
	}

	// Should mention license requirement
	if !strings.Contains(output, "Requires a valid Malwarebytes license") {
		t.Errorf("expected license requirement in help output, got: %s", output)
	}

	// Should show global flags
	if !strings.Contains(output, "--debug") {
		t.Errorf("expected debug flag in help output, got: %s", output)
	}

	if !strings.Contains(output, "--trace") {
		t.Errorf("expected trace flag in help output, got: %s", output)
	}
}

func TestRootCommandWithTraceFlag(t *testing.T) {
	// Create a temporary home directory
	homeDir := setupTestHome(t)
	defer cleanupTestHome(t, homeDir)

	// Execute the root command with trace flag
	output, err := execCommand(t, []string{"--trace"}, homeDir)

	if err != nil {
		t.Errorf("root command with trace flag failed with error: %v", err)
	}

	// Trace mode indicator only appears when a subcommand is executed
	// Root command with no subcommand shows help, so no trace indicator
	// Should still show help text since no command was specified
	if !strings.Contains(output, "Usage:") {
		t.Errorf("expected usage information in output, got: %s", output)
	}

	// Should show the trace flag in help
	if !strings.Contains(output, "--trace") {
		t.Errorf("expected trace flag in help output, got: %s", output)
	}
}

func TestRootCommandAvailableCommands(t *testing.T) {
	// Create a temporary home directory
	homeDir := setupTestHome(t)
	defer cleanupTestHome(t, homeDir)

	// Execute the root command
	output, err := execCommand(t, []string{}, homeDir)

	if err != nil {
		t.Errorf("root command failed with error: %v", err)
	}

	// Check that all expected commands are listed
	expectedCommands := []string{
		"cities",
		"connect",
		"countries",
		"disconnect",
		"login",
		"logout",
		"servers",
		"status",
		"version",
	}

	for _, cmd := range expectedCommands {
		if !strings.Contains(output, cmd) {
			t.Errorf("expected command '%s' to be listed in available commands, got: %s", cmd, output)
		}
	}
}

func TestRootCommandInvalidSubcommand(t *testing.T) {
	// Create a temporary home directory
	homeDir := setupTestHome(t)
	defer cleanupTestHome(t, homeDir)

	// Execute the root command with invalid subcommand
	output, err := execCommand(t, []string{"invalid-command"}, homeDir)

	// Should fail with error
	if err == nil {
		t.Errorf("root command with invalid subcommand should fail, but succeeded with output: %s", output)
	}

	// Should show error message about unknown command
	if !strings.Contains(output, "unknown command") && !strings.Contains(output, "Error: unknown command") {
		t.Errorf("expected error message about unknown command, got: %s", output)
	}
}

func TestRootCommandGlobalFlagsWithSubcommand(t *testing.T) {
	// Create a temporary home directory
	homeDir := setupTestHome(t)
	defer cleanupTestHome(t, homeDir)

	// Execute a subcommand with global trace flag
	output, err := execCommand(t, []string{"--trace", "version"}, homeDir)

	if err != nil {
		t.Errorf("root command with trace flag and version subcommand failed with error: %v", err)
	}

	// Should show trace mode indicator
	if !strings.Contains(output, "=== Running in trace mode ===") {
		t.Errorf("expected trace mode indicator in output, got: %s", output)
	}

	// Validate the version separately from the trace banner.
	assertVersionOutput(t, strings.TrimPrefix(strings.TrimSpace(output), "=== Running in trace mode ===\n"))
}

func TestRootCommandFlagOrder(t *testing.T) {
	// Create a temporary home directory
	homeDir := setupTestHome(t)
	defer cleanupTestHome(t, homeDir)

	// Test flag before subcommand
	output1, err1 := execCommand(t, []string{"--trace", "version"}, homeDir)

	// Test flag after subcommand
	output2, err2 := execCommand(t, []string{"version", "--trace"}, homeDir)

	// Both should work (Cobra supports both flag positions)
	if err1 != nil {
		t.Errorf("flag before subcommand failed: %v", err1)
	}

	if err2 != nil {
		t.Errorf("flag after subcommand failed: %v", err2)
	}

	// Both should show trace mode
	if !strings.Contains(output1, "=== Running in trace mode ===") {
		t.Errorf("flag before subcommand should enable trace mode, got: %s", output1)
	}

	if !strings.Contains(output2, "=== Running in trace mode ===") {
		t.Errorf("flag after subcommand should enable trace mode, got: %s", output2)
	}
}

func TestRootCommandOutputStructure(t *testing.T) {
	// Create a temporary home directory
	homeDir := setupTestHome(t)
	defer cleanupTestHome(t, homeDir)

	// Execute the root command
	output, err := execCommand(t, []string{}, homeDir)

	if err != nil {
		t.Errorf("root command failed with error: %v", err)
	}

	// Output should not be empty
	if strings.TrimSpace(output) == "" {
		t.Errorf("root command produced empty output")
	}

	// Output should be properly formatted (no error traces)
	lines := strings.Split(strings.TrimSpace(output), "\n")
	for i, line := range lines {
		// Lines should not contain Go stack traces or panic information
		if strings.Contains(line, "panic:") || strings.Contains(line, "goroutine") {
			t.Errorf("root output contains unexpected error trace on line %d: %s", i+1, line)
		}
	}

	// Should have multiple lines (help text is multi-line)
	if len(lines) < 5 {
		t.Errorf("expected multi-line help output, got %d lines: %s", len(lines), output)
	}
}
