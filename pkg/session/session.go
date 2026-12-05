package session

import (
	stderrors "errors"
	"fmt"
	"strings"

	log "github.com/sirupsen/logrus"

	"github.com/malwarebytes/mbvpn-linux/pkg/config"
	"github.com/malwarebytes/mbvpn-linux/pkg/errors"
	"github.com/malwarebytes/mbvpn-linux/pkg/remote"
)

type SessionManager interface {
	LoginWithCode(code string) error
	LoginWithKey(key string) error
	Logout() error
	Active() bool
}

// ErrDeactivationUnconfirmed means local logout succeeded but the remote seat may remain in use.
var ErrDeactivationUnconfirmed = stderrors.New("backend device deactivation could not be confirmed")

type DefaultSessionManager struct {
	cfgProvider config.ConfigProvider
	holocron    remote.Holocron
}

func NewDefaultSessionManager(cfgProvider config.ConfigProvider, holocron remote.Holocron) SessionManager {
	return &DefaultSessionManager{
		cfgProvider: cfgProvider,
		holocron:    holocron,
	}
}

func (sm *DefaultSessionManager) LoginWithCode(code string) error {
	formattedCode := strings.ToUpper(code)
	formattedCode = strings.TrimPrefix(formattedCode, "MB-")

	if len(formattedCode) != 6 {
		return errors.NewUserError("Invalid MB-code. MB-code should look like MB-XXXXXX or XXXXXX.", errors.ErrInvalidInput)
	}

	return sm.login(func(token string) (*remote.DeviceModule, error) {
		return sm.holocron.ActivateDevice(token, formattedCode)
	})
}

func (sm *DefaultSessionManager) LoginWithKey(key string) error {
	key = strings.TrimSpace(key)
	if key == "" {
		return errors.NewUserError("License key is required.", errors.ErrInvalidInput)
	}
	return sm.login(func(token string) (*remote.DeviceModule, error) {
		return sm.holocron.ActivateDeviceWithKey(token, key)
	})
}

func (sm *DefaultSessionManager) login(activate func(string) (*remote.DeviceModule, error)) error {
	// Check current session
	if sm.Active() {
		return errors.NewUserError("There is an active session on your device. Try logout command first if you want to re-login.", nil)
	}

	// Register device
	log.Debug("Registering device")
	installationToken, err := sm.holocron.RegisterDevice()
	if err != nil {
		return errors.NewNetworkError("register device", err)
	}

	err = sm.cfgProvider.StoreInstallationToken(installationToken)
	if err != nil {
		return errors.NewConfigError("store installation token", err)
	}

	// Activate device
	log.Debug("Activating device")
	m, err := activate(installationToken)
	if err != nil {
		if cleanupErr := sm.cfgProvider.DeleteConfig(); cleanupErr != nil {
			log.Warn("Failed to clean up session after activation failure")
		}
		return errors.NewNetworkError("activate device", err)
	}

	if m.Status != remote.DeviceStatusLicensed && m.Status != remote.DeviceStatusTrial {
		if cleanupErr := sm.cfgProvider.DeleteConfig(); cleanupErr != nil {
			log.Warn("Failed to clean up session after invalid license status")
		}
		err := fmt.Errorf("device status: %s", m.Status)
		return errors.NewAuthError("check license status", err)
	}

	return nil
}

func (sm *DefaultSessionManager) Logout() error {
	installationToken, err := sm.cfgProvider.GetInstallationToken()
	unconfirmed := err != nil
	if err == nil && installationToken != "" {
		log.Debug("Deactivating device")
		_, deactivateErr := sm.holocron.DeactivateDevice(installationToken)
		if deactivateErr != nil {
			log.Warn("Backend device deactivation failed; the license seat may remain in use")
			unconfirmed = true
		}
	}

	err = sm.cfgProvider.DeleteConfig()
	if err != nil {
		message := "Could not remove local session data."
		if unconfirmed {
			message += " Backend deactivation could not be confirmed; the license seat may still be in use."
		}
		return errors.NewUserError(message, err)
	}
	if unconfirmed {
		return ErrDeactivationUnconfirmed
	}

	return nil
}

func (sm *DefaultSessionManager) Active() bool {
	installationToken, err := sm.cfgProvider.GetInstallationToken()
	return installationToken != "" && err == nil
}
