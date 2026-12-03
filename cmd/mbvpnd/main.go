package main

import (
	"context"
	"flag"
	"os"
	"os/signal"
	"syscall"

	"github.com/malwarebytes/mbvpn-linux/internal/daemon"
	"github.com/malwarebytes/mbvpn-linux/internal/rpc"
	"github.com/malwarebytes/mbvpn-linux/pkg/config"
	log "github.com/sirupsen/logrus"
)

func main() {
	configureLogging(log.StandardLogger(), os.Stderr)
	var socket string
	var group string
	flag.StringVar(&socket, "socket", "/run/mbvpn/mbvpnd.sock", "Unix socket path")
	flag.StringVar(&group, "group", "mbvpn", "authorized Unix group")
	flag.Parse()

	if os.Geteuid() != 0 {
		log.Error("Daemon must run as root")
		os.Exit(1)
	}
	listener, err := rpc.Listen(socket, group)
	if err != nil {
		startupFailure(err).Error("Failed to listen on daemon socket")
		os.Exit(1)
	}
	defer listener.Close()
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	const stateDir = "/var/lib/mbvpn"
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		startupFailure(err).Error("Failed to create state directory")
		os.Exit(1)
	}
	if err := os.Chown(stateDir, 0, 0); err != nil {
		startupFailure(err).Error("Failed to set state directory ownership")
		os.Exit(1)
	}
	if err := os.Chmod(stateDir, 0o700); err != nil {
		startupFailure(err).Error("Failed to set state directory permissions")
		os.Exit(1)
	}
	server := rpc.Server{Handler: &daemon.Service{Authorizer: daemon.Authorizer{Group: group}, Paths: daemon.Paths{StateDir: "/var/lib/mbvpn"}}}
	log.WithFields(log.Fields{"variant": buildVariant, "version": config.Version}).Info("Daemon started")
	if err := server.Serve(listener, ctx); err != nil {
		startupFailure(err).Error("Daemon failed to serve requests")
		os.Exit(1)
	}
	log.Info("Daemon stopped")
}
