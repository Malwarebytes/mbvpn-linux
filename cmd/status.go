package cmd

import (
	"github.com/malwarebytes/mbvpn-linux/pkg/vpn"
	"github.com/spf13/cobra"
)

func NewStatusCommand(vpn vpn.Vpn) *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Show the status of the current VPN connection",
		Args:  cobra.NoArgs,
		Long: `Displays the login state and current VPN connections, including each
server and network interface.`,
		Run: func(cmd *cobra.Command, args []string) {
			err := vpn.Status()
			HandleError(err)
		},
	}
}
