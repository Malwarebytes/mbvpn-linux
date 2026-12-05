package remote

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"time"

	"github.com/malwarebytes/mbvpn-linux/pkg/config"
	log "github.com/sirupsen/logrus"
)

const (
	productCode    = "MBMA-C"
	productVersion = "5.14.0"
)

var ErrorServerResponse = errors.New("error response from server")
var ErrInvalidNetworkDetails = errors.New("invalid VPN network details response")

var client = &http.Client{Timeout: time.Second * 10}

// CloseIdleConnections discards connections established before a route change.
func CloseIdleConnections() {
	client.CloseIdleConnections()
}

type Holocron interface {
	RegisterDevice() (string, error)
	ActivateDevice(installationToken string, code string) (*DeviceModule, error)
	ActivateDeviceWithKey(installationToken string, key string) (*DeviceModule, error)
	CheckDevice(installationToken string) (*DeviceModule, error)
	DeactivateDevice(installationToken string) (*DeviceModule, error)
	VpnRegisterPublicKey(installationToken string, key string) (*VpnIpAddresses, error)
	GetVpnNetworkDetails() (*VpnNetworkDetails, error)
	GetVpnLocations() (*VpnLocations, error)
	GetVpnClientDefaults() (*VpnClientDefaults, error)

	doRequest(installationToken string, body *map[string]any, responseBody any) error
}

type DefaultHolocron struct {
	baseUrl     string
	mIdProvider config.MachineIdProvider
}

func NewDefaultHolocron(mIdProvider config.MachineIdProvider) Holocron {
	return &DefaultHolocron{
		baseUrl:     config.GetHolocronUrl(),
		mIdProvider: mIdProvider,
	}
}

func (api *DefaultHolocron) RegisterDevice() (string, error) {
	log.Debugln("Begin: `RegisterDevice` request")
	input := RegisterDeviceInput{
		ProductCode:    productCode,
		ProductVersion: productVersion,
		Modules:        []ProductModule{ProductModulePrivacy},
	}
	requestBody := map[string]any{
		"query": `
      mutation RegisterDevice($input: RegisterDeviceInput!) {
        registerDevice(input: $input) {
          device {
            installationToken
          }
        }
      }
    `,
		"variables": map[string]any{
			"input": input,
		},
	}

	var response HolocronResponse[RegisterDeviceResponseData]
	err := api.doRequest("", &requestBody, &response)
	if err != nil {
		log.Debugln("Error: `RegisterDevice` request")
		return "", fmt.Errorf("failed to register device: %w", err)
	}

	log.Debugln("Success: `RegisterDevice` request")
	return response.Data.RegisterDevice.Device.InstallationToken, nil
}

func (api *DefaultHolocron) ActivateDevice(installationToken string, code string) (*DeviceModule, error) {
	return api.activateDevice(installationToken, ActivateDeviceInput{
		Modules:          []ProductModule{ProductModulePrivacy},
		ActivationMode:   ActivationModePassive,
		ActivationMethod: ActivationMethodOneTimeToken,
		OneTimeToken:     code,
	})
}

func (api *DefaultHolocron) ActivateDeviceWithKey(installationToken string, key string) (*DeviceModule, error) {
	return api.activateDevice(installationToken, ActivateDeviceInput{
		Modules:          []ProductModule{ProductModulePrivacy},
		ActivationMode:   ActivationModePassive,
		ActivationMethod: ActivationMethodLicenseKey,
		LicenseKey:       key,
	})
}

func (api *DefaultHolocron) activateDevice(installationToken string, input ActivateDeviceInput) (*DeviceModule, error) {
	log.Debugln("Begin: `ActivateDevice` request")

	requestBody := map[string]any{
		"query": `
      mutation ActivateDevice($input: ActivateDeviceInput!) {
        activateDevice(input: $input) {
          deviceModules {
            privacy {
              status
              termEndsOn
            }
          }
        }
      }
    `,
		"variables": map[string]any{
			"input": input,
		},
	}

	var response HolocronResponse[ActivateDeviceResponseData]
	err := api.doRequest(installationToken, &requestBody, &response)
	if err != nil {
		log.Debugln("Error: `ActivateDevice` request")
		return nil, fmt.Errorf("failed to activate device: %w", err)
	}

	log.Debugln("Success: `ActivateDevice` request")
	return &response.Data.ActivateDevice.DeviceModules.Privacy, nil
}

func (api *DefaultHolocron) CheckDevice(installationToken string) (*DeviceModule, error) {
	log.Debugln("Begin: `CheckDevice` request")
	input := CheckDeviceInput{
		Modules: []ProductModule{ProductModulePrivacy},
	}

	requestBody := map[string]any{
		"query": `
      mutation CheckDevice($input: CheckDeviceInput!) {
        checkDevice(input: $input) {
          deviceModules {
            privacy {
              status
              termEndsOn
            }
          }
        }
      }
    `,
		"variables": map[string]any{
			"input": input,
		},
	}

	var response HolocronResponse[CheckDeviceResponseData]
	err := api.doRequest(installationToken, &requestBody, &response)
	if err != nil {
		log.Debugln("Error: `CheckDevice` request")
		return nil, fmt.Errorf("failed to check device: %w", err)
	}

	log.Debugln("Success: `CheckDevice` request")
	return &response.Data.CheckDevice.DeviceModules.Privacy, nil
}

func (api *DefaultHolocron) DeactivateDevice(installationToken string) (*DeviceModule, error) {
	log.Debugln("Begin: `DeactivateDevice` request")
	input := DeactivateDeviceInput{
		Modules:          []ProductModule{ProductModulePrivacy},
		DeactivationMode: DeactivationModePassive,
	}

	requestBody := map[string]any{
		"query": `
      mutation DeactivateDevice($input: DeactivateDeviceInput!) {
        deactivateDevice(input: $input) {
          deviceModules {
            privacy {
              status
              termEndsOn
            }
          }
        }
      }
    `,
		"variables": map[string]any{
			"input": input,
		},
	}

	var response HolocronResponse[DeactivateDeviceResponseData]
	err := api.doRequest(installationToken, &requestBody, &response)
	if err != nil {
		log.Debugln("Error: `DeactivateDevice` request")
		return nil, fmt.Errorf("failed to deactivate device: %w", err)
	}

	log.Debugln("Success: `DeactivateDevice` request")
	return &response.Data.DeactivateDevice.DeviceModules.Privacy, nil
}

func (api *DefaultHolocron) VpnRegisterPublicKey(installationToken string, key string) (*VpnIpAddresses, error) {
	log.Debugln("Begin: `VpnRegisterPublicKey` request")
	input := VpnRegisterPublicKeyInput{
		PublicKey: key,
	}

	requestBody := map[string]any{
		"query": `
      mutation VpnRegisterPublicKey($input: VpnRegisterPublicKeyInput!) {
        vpnRegisterPublicKey(input: $input) {
          ipv4
          ipv6
          keyExpirationHours
        }
      }
    `,
		"variables": map[string]any{
			"input": input,
		},
	}

	var response HolocronResponse[VpnRegisterPublicKeyResponseData]
	err := api.doRequest(installationToken, &requestBody, &response)
	if err != nil {
		log.Debugln("Error: `VpnRegisterPublicKey` request")
		return nil, fmt.Errorf("failed to register VPN public key: %w", err)
	}

	log.Debugln("Success: `VpnRegisterPublicKey` request")
	return &response.Data.VpnIpAddresses, nil
}

func (api *DefaultHolocron) GetVpnNetworkDetails() (*VpnNetworkDetails, error) {
	log.Debugln("Begin: `GetVpnNetworkDetails` request")
	requestBody := map[string]any{
		"query": `
      query VpnNetworkDetails {
        vpnNetworkDetails {
          ip
          vpnEnabled
          geo {
            country
            city
            latitude
            longitude
          }
        }
      }
    `,
	}

	var response HolocronResponse[struct {
		Details *struct {
			IP         string `json:"ip"`
			VPNEnabled *bool  `json:"vpnEnabled"`
			Geo        Geo    `json:"geo"`
		} `json:"vpnNetworkDetails"`
	}]
	err := api.doRequest("", &requestBody, &response)
	if err != nil {
		log.Debugln("Error: `GetVpnNetworkDetails` request")
		return nil, fmt.Errorf("failed to get VPN network details: %w", err)
	}

	details := response.Data.Details
	if details == nil || details.VPNEnabled == nil || net.ParseIP(details.IP) == nil {
		return nil, ErrInvalidNetworkDetails
	}
	log.Debugln("Success: `GetVpnNetworkDetails` request")
	return &VpnNetworkDetails{Ip: details.IP, VpnEnabled: *details.VPNEnabled, Geo: details.Geo}, nil
}

func (api *DefaultHolocron) GetVpnLocations() (*VpnLocations, error) {
	log.Debugln("Begin: `GetVpnLocations` request")
	requestBody := map[string]any{
		"query": `
      query VpnLocations {
        vpnLocations {
          countries {
            code
            name
            defaultCity
            cities {
              code
              unLocode
              name
              latitude
              longitude
              servers {
                hostname
                ipv4AddrIn
                ipv6AddrIn
                weight
                publicKey
                portRanges {
                  from
                  to
                }
                multihopPort
                ipv4Gateway
                ipv6Gateway
              }
            }
          }
        }
      }
    `,
	}

	var response HolocronResponse[VpnLocationsResponseData]
	err := api.doRequest("", &requestBody, &response)
	if err != nil {
		log.Debugln("Error: `GetVpnLocations` request")
		return nil, fmt.Errorf("failed to get VPN locations: %w", err)
	}

	log.Debugln("Success: `GetVpnLocations` request")
	return &response.Data.VpnLocations, nil
}

func (api *DefaultHolocron) GetVpnClientDefaults() (*VpnClientDefaults, error) {
	log.Debugln("Begin: `GetVpnClientDefaults` request")
	requestBody := map[string]any{
		"query": `
      query VpnClientDefaults {
        vpnClientDefaults {
          ipv4 {
            maskAll
            mtu
            maskNolocal
          }
          ipv6 {
            maskAll
            mtu
            maskNolocal
          }
          keyExpirationHours
        }
      }
    `,
	}

	var response HolocronResponse[VpnClientDefaultsResponseData]
	err := api.doRequest("", &requestBody, &response)
	if err != nil {
		log.Debugln("Error: `GetVpnClientDefaults` request")
		return nil, fmt.Errorf("failed to get VPN client defaults: %w", err)
	}

	log.Debugln("Success: `GetVpnClientDefaults` request")
	return &response.Data.VpnClientDefaults, nil
}

func (api *DefaultHolocron) doRequest(installationToken string, body *map[string]any, responseBody any) error {
	jsonValue, err := json.Marshal(body)
	if err != nil {
		return fmt.Errorf("failed to parse request body: %w", err)
	}

	request, err := http.NewRequest("POST", api.baseUrl, bytes.NewBuffer(jsonValue))
	if err != nil {
		return fmt.Errorf("failed to create request: %w", err)
	}

	request.Header.Set("Content-Type", "application/json")

	machineId, err := api.mIdProvider.Get()
	if err != nil {
		return fmt.Errorf("failed to get machine id: %w", err)
	}

	request.Header.Set("X-Device-Bearer", fmt.Sprintf("%s|%s", installationToken, machineId))
	request.Header.Set("User-Agent", config.GetUserAgent(productVersion))

	// Do not log headers or bodies: they can contain credentials and bearer tokens.
	log.Debugf("Holocron request: %s", request.Method)

	response, err := client.Do(request)
	if err != nil {
		return fmt.Errorf("failed to execute request: %w", err)
	}
	defer response.Body.Close()

	log.Debugf("Holocron response status: %d", response.StatusCode)
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		return fmt.Errorf("backend returned HTTP status %d: %w", response.StatusCode, ErrorServerResponse)
	}

	data, err := io.ReadAll(response.Body)
	if err != nil {
		return fmt.Errorf("failed to read response body: %w", err)
	}

	var errorResponse ErrorResponse
	err = json.Unmarshal(data, &errorResponse)
	if err != nil {
		return fmt.Errorf("failed to parse error response: %w", err)
	}
	if len(errorResponse.Errors) > 0 {
		return fmt.Errorf("backend error: %w", errors.Join(ErrorServerResponse, errors.New(errorResponse.Errors[0].Message)))
	}

	err = json.Unmarshal(data, &responseBody)
	if err != nil {
		return fmt.Errorf("failed to parse response body: %w", err)
	}

	return nil
}
