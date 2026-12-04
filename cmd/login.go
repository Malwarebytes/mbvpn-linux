package cmd

import (
	"github.com/malwarebytes/mbvpn-linux/pkg/session"
	"github.com/spf13/cobra"
)

func NewLoginCommand(sm session.SessionManager) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "login",
		Short: "Activates this device with your Malwarebytes license.",
		Args:  cobra.NoArgs,
		Long: `Activates this device and claims an available seat of your Malwarebytes license.

Example:
  mbvpn login --code MB-XXXXXX

Credentials entered on the command line may be visible in shell history and process listings.`,
		Run: func(cmd *cobra.Command, args []string) {
			var err error
			if cmd.Flags().Changed("key") {
				key, _ := cmd.Flags().GetString("key")
				err = sm.LoginWithKey(key)
			} else {
				code, _ := cmd.Flags().GetString("code")
				err = sm.LoginWithCode(code)
			}
			HandleError(err)
		},
	}

	cmd.Flags().StringP("code", "c", "", "MB-code.")
	cmd.Flags().String("key", "", "")
	cmd.Flags().MarkHidden("key")
	cmd.MarkFlagsOneRequired("code", "key")
	cmd.MarkFlagsMutuallyExclusive("code", "key")

	return cmd
}
