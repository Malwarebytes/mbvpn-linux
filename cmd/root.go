package cmd

import (
	"context"
	"fmt"
	"os"

	"charm.land/fang/v2"
	"github.com/malwarebytes/mbvpn-linux/pkg/config"
	"github.com/malwarebytes/mbvpn-linux/pkg/errors"
	log "github.com/sirupsen/logrus"
	"github.com/spf13/cobra"
)

// ErrorHandler is the central error handler for all commands
var ErrorHandler *errors.Handler

var rootCmd = &cobra.Command{
	Use:   "mbvpn",
	Short: "Malwarebytes VPN command-line client",
	Long: `MBVPN is a command-line VPN client for Malwarebytes VPN service.
Manage your VPN connections, browse available servers, and control
your privacy settings from the terminal. Requires a valid Malwarebytes license.`,
	PersistentPreRun: func(cmd *cobra.Command, args []string) {
		debug, _ := cmd.Flags().GetBool("debug")
		trace, _ := cmd.Flags().GetBool("trace")

		// Set log level based on flags
		switch {
		case trace:
			fmt.Println("=== Running in trace mode ===")
			log.SetLevel(log.TraceLevel)
			config.DebugFlag = true // Trace mode implies debug mode
		case debug:
			fmt.Println("=== Running in debug mode ===")
			log.SetLevel(log.DebugLevel)
			config.DebugFlag = true
		default:
			// Set default log level to info
			log.SetLevel(log.InfoLevel)
			config.DebugFlag = false
		}

		// Initialize error handler with current debug setting
		ErrorHandler = errors.NewHandler()
	},
}

func Execute() {
	err := fang.Execute(context.Background(), rootCmd, fang.WithoutVersion(), fang.WithColorSchemeFunc(brandColorScheme))
	if err != nil {
		os.Exit(1)
	}
}

func init() {
	client := newDaemonClient()

	rootCmd.AddCommand(NewLoginCommand(client))
	rootCmd.AddCommand(NewLogoutCommand(client))
	rootCmd.AddCommand(NewServersCommand(client, client))
	rootCmd.AddCommand(NewCountriesCommand(client, client))
	rootCmd.AddCommand(NewCitiesCommand(client, client))
	rootCmd.AddCommand(NewConnectCommand(client, client))
	rootCmd.AddCommand(NewDisconnectCommand(client))
	rootCmd.AddCommand(NewStatusCommand(client))
	rootCmd.AddCommand(NewVersionCommand())

	rootCmd.PersistentFlags().Bool("debug", false, "Run command in debug mode.")
	rootCmd.PersistentFlags().Bool("trace", false, "Run command in trace mode with request/response metadata logging.")
}

// HandleError processes errors according to their type and debug mode
func HandleError(err error) {
	if err == nil {
		return
	}

	if ErrorHandler == nil {
		// Fallback if handler isn't initialized
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}

	if ErrorHandler.Handle(err) {
		os.Exit(1)
	}
}
