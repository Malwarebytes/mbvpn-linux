package remote

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/malwarebytes/mbvpn-linux/pkg/config"
	log "github.com/sirupsen/logrus"
	"github.com/stretchr/testify/assert"
)

type MockMachineIdProvider struct {
	shouldFail bool
}

func TestActivationCredentialsAndTraceRedaction(t *testing.T) {
	tests := []struct {
		name, method, field, secret, omitted string
	}{
		{"code", "oneTimeToken", "oneTimeToken", "secret-code", "licenseKey"},
		{"key", "licenseKey", "licenseKey", "secret-license-key", "oneTimeToken"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var input map[string]any
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body struct {
					Variables struct {
						Input map[string]any `json:"input"`
					} `json:"variables"`
				}
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Error(err)
				}
				input = body.Variables.Input
				w.Write([]byte(`{"data":{"activateDevice":{"deviceModules":{"privacy":{"status":"licensed"}}}},"sensitive":"response-secret"}`))
			}))
			defer server.Close()
			var logs bytes.Buffer
			logger := log.StandardLogger()
			oldOutput, oldLevel := logger.Out, logger.Level
			logger.SetOutput(&logs)
			logger.SetLevel(log.TraceLevel)
			defer func() { logger.SetOutput(oldOutput); logger.SetLevel(oldLevel) }()
			api := NewMockHolocron(server.URL, &MockMachineIdProvider{})
			var err error
			if tt.name == "key" {
				_, err = api.ActivateDeviceWithKey("secret-token", tt.secret)
			} else {
				_, err = api.ActivateDevice("secret-token", tt.secret)
			}
			assert.NoError(t, err)
			assert.Equal(t, tt.method, input["activationMethod"])
			assert.Equal(t, "passive", input["activationMode"])
			assert.Equal(t, []any{"privacy"}, input["modules"])
			assert.Equal(t, tt.secret, input[tt.field])
			assert.NotContains(t, input, tt.omitted)
			for _, secret := range []string{tt.secret, "secret-token", "mock-machine-id", "response-secret"} {
				assert.NotContains(t, logs.String(), secret)
			}
		})
	}
}

func (m *MockMachineIdProvider) Get() (string, error) {
	if m.shouldFail {
		return "", fmt.Errorf("mock machine ID error")
	}
	return "mock-machine-id", nil
}

func NewMockHolocron(mockUrl string, mIdProvider config.MachineIdProvider) *DefaultHolocron {
	return &DefaultHolocron{
		baseUrl:     mockUrl,
		mIdProvider: mIdProvider,
	}
}

func setupMockServer(response string) (*httptest.Server, *DefaultHolocron) {
	mockServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(response))
	}))

	api := NewMockHolocron(mockServer.URL, &MockMachineIdProvider{})
	return mockServer, api
}

func TestGetVpnNetworkDetailsValidation(t *testing.T) {
	for _, tt := range []struct {
		name, body string
		status     int
		wantErr    bool
		wantVPN    bool
	}{
		{"enabled", `{"data":{"vpnNetworkDetails":{"ip":"203.0.113.1","vpnEnabled":true}}}`, http.StatusOK, false, true},
		{"disabled", `{"data":{"vpnNetworkDetails":{"ip":"203.0.113.1","vpnEnabled":false}}}`, http.StatusOK, false, false},
		{"missing flag", `{"data":{"vpnNetworkDetails":{"ip":"203.0.113.1"}}}`, http.StatusOK, true, false},
		{"null flag", `{"data":{"vpnNetworkDetails":{"ip":"203.0.113.1","vpnEnabled":null}}}`, http.StatusOK, true, false},
		{"missing ip", `{"data":{"vpnNetworkDetails":{"vpnEnabled":true}}}`, http.StatusOK, true, false},
		{"invalid ip", `{"data":{"vpnNetworkDetails":{"ip":"bad","vpnEnabled":true}}}`, http.StatusOK, true, false},
		{"missing details", `{"data":{}}`, http.StatusOK, true, false},
		{"invalid json", `{`, http.StatusOK, true, false},
		{"http error", `{"data":{"vpnNetworkDetails":{"ip":"203.0.113.1","vpnEnabled":true}}}`, http.StatusServiceUnavailable, true, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tt.status)
				_, _ = w.Write([]byte(tt.body))
			}))
			defer server.Close()
			api := NewMockHolocron(server.URL, &MockMachineIdProvider{})
			details, err := api.GetVpnNetworkDetails()
			if (err != nil) != tt.wantErr {
				t.Fatalf("GetVpnNetworkDetails() = %v, %v", details, err)
			}
			if err == nil && (details == nil || details.VpnEnabled != tt.wantVPN) {
				t.Fatalf("unexpected details: %+v", details)
			}
		})
	}
}

func TestGetVpnNetworkDetailsTimeout(t *testing.T) {
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, _ *http.Request) {
		<-release
	}))
	defer server.Close()
	defer close(release)
	originalClient := client
	client = &http.Client{Timeout: 30 * time.Millisecond}
	defer func() { client = originalClient }()
	api := NewMockHolocron(server.URL, &MockMachineIdProvider{})
	if details, err := api.GetVpnNetworkDetails(); err == nil {
		t.Fatalf("expected timeout, got %+v", details)
	}
}

func TestCloseIdleConnections(t *testing.T) {
	var connections atomic.Int32
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"data":{"vpnNetworkDetails":{"ip":"203.0.113.1","vpnEnabled":true}}}`))
	}))
	server.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		if state == http.StateNew {
			connections.Add(1)
		}
	}
	server.Start()
	defer server.Close()
	originalClient := client
	client = &http.Client{Transport: http.DefaultTransport.(*http.Transport).Clone(), Timeout: time.Second}
	defer func() {
		client.CloseIdleConnections()
		client = originalClient
	}()
	api := NewMockHolocron(server.URL, &MockMachineIdProvider{})
	for range 2 {
		if _, err := api.GetVpnNetworkDetails(); err != nil {
			t.Fatal(err)
		}
	}
	if got := connections.Load(); got != 1 {
		t.Fatalf("connections before route change = %d, want 1", got)
	}
	CloseIdleConnections()
	if _, err := api.GetVpnNetworkDetails(); err != nil {
		t.Fatal(err)
	}
	if got := connections.Load(); got != 2 {
		t.Fatalf("connections after route change = %d, want 2", got)
	}
}

func TestNewDefaultHolocron(t *testing.T) {
	mIdProvider := &MockMachineIdProvider{}
	holocron := NewDefaultHolocron(mIdProvider)

	defaultHolocron, ok := holocron.(*DefaultHolocron)
	assert.True(t, ok, "Should return DefaultHolocron implementation")
	assert.Equal(t, config.GetHolocronUrl(), defaultHolocron.baseUrl)
	assert.Equal(t, mIdProvider, defaultHolocron.mIdProvider)
}

func TestApiSuccessCases(t *testing.T) {
	testCases := []struct {
		name     string
		response string
		testFunc func(*DefaultHolocron) (any, error)
		validate func(t *testing.T, result any)
	}{
		{
			name:     "RegisterDevice",
			response: `{"data": {"registerDevice": {"device": {"installationToken": "mock-token"}}}}`,
			testFunc: func(api *DefaultHolocron) (any, error) {
				return api.RegisterDevice()
			},
			validate: func(t *testing.T, result any) {
				token := result.(string)
				assert.Equal(t, "mock-token", token)
			},
		},
		{
			name:     "ActivateDevice",
			response: `{"data": {"activateDevice": {"deviceModules": {"privacy": {"status": "licensed", "termEndsOn": "2025-12-31"}}}}}`,
			testFunc: func(api *DefaultHolocron) (any, error) {
				return api.ActivateDevice("mock-token", "mock-code")
			},
			validate: func(t *testing.T, result any) {
				deviceModule := result.(*DeviceModule)
				assert.Equal(t, DeviceStatusLicensed, deviceModule.Status)
			},
		},
		{
			name:     "DeactivateDevice",
			response: `{"data": {"deactivateDevice": {"deviceModules": {"privacy": {"status": "unknown", "termEndsOn": "2025-12-31"}}}}}`,
			testFunc: func(api *DefaultHolocron) (any, error) {
				return api.DeactivateDevice("mock-token")
			},
			validate: func(t *testing.T, result any) {
				deviceModule := result.(*DeviceModule)
				assert.Equal(t, DeviceStatusUnknown, deviceModule.Status)
			},
		},
		{
			name:     "CheckDevice",
			response: `{"data": {"checkDevice": {"deviceModules": {"privacy": {"status": "licensed", "termEndsOn": "2025-12-31"}}}}}`,
			testFunc: func(api *DefaultHolocron) (any, error) {
				return api.CheckDevice("mock-token")
			},
			validate: func(t *testing.T, result any) {
				deviceModule := result.(*DeviceModule)
				assert.Equal(t, DeviceStatusLicensed, deviceModule.Status)
			},
		},
		{
			name:     "VpnRegisterPublicKey",
			response: `{"data": {"vpnRegisterPublicKey": {"ipv4": "mock-ipv4", "ipv6": "mock-ipv6", "keyExpirationHours": 24}}}`,
			testFunc: func(api *DefaultHolocron) (any, error) {
				return api.VpnRegisterPublicKey("mock-token", "mock-key")
			},
			validate: func(t *testing.T, result any) {
				vpnIpAddresses := result.(*VpnIpAddresses)
				assert.Equal(t, "mock-ipv4", vpnIpAddresses.IpV4)
				assert.Equal(t, "mock-ipv6", vpnIpAddresses.IpV6)
				assert.Equal(t, 24, vpnIpAddresses.KeyExpirationHours)
			},
		},
		{
			name:     "GetVpnNetworkDetails",
			response: `{"data": {"vpnNetworkDetails": {"ip": "203.0.113.1", "vpnEnabled": true, "geo": {"country": "mock-country", "city": "mock-city", "latitude": 1.23, "longitude": 4.56}}}}`,
			testFunc: func(api *DefaultHolocron) (any, error) {
				return api.GetVpnNetworkDetails()
			},
			validate: func(t *testing.T, result any) {
				details := result.(*VpnNetworkDetails)
				assert.Equal(t, "203.0.113.1", details.Ip)
				assert.True(t, details.VpnEnabled)
				assert.Equal(t, "mock-country", details.Geo.Country)
				assert.Equal(t, "mock-city", details.Geo.City)
				assert.Equal(t, float32(1.23), details.Geo.Latitude)
				assert.Equal(t, float32(4.56), details.Geo.Longitude)
			},
		},
		{
			name:     "GetVpnLocations",
			response: `{"data": {"vpnLocations": {"countries": [{"code": "mock-code", "name": "mock-name", "defaultCity": "mock-city", "cities": [{"code": "mock-city-code", "unLocode": "mock-unlocode", "name": "mock-city-name", "latitude": 1.23, "longitude": 4.56, "servers": [{"hostname": "mock-hostname", "ipv4AddrIn": "mock-ipv4", "ipv6AddrIn": "mock-ipv6", "weight": 1, "publicKey": "mock-public-key", "portRanges": [{"from": 1000, "to": 2000}], "multihopPort": 3000, "ipv4Gateway": "mock-ipv4-gateway", "ipv6Gateway": "mock-ipv6-gateway"}]}]}]}}}`,
			testFunc: func(api *DefaultHolocron) (any, error) {
				return api.GetVpnLocations()
			},
			validate: func(t *testing.T, result any) {
				vpnLocations := result.(*VpnLocations)
				assert.Equal(t, "mock-code", vpnLocations.Countries[0].Code)
				assert.Equal(t, "mock-name", vpnLocations.Countries[0].Name)
				assert.Equal(t, "mock-city", vpnLocations.Countries[0].DefaultCity)
				assert.Equal(t, "mock-city-code", vpnLocations.Countries[0].Cities[0].Code)
				assert.Equal(t, "mock-hostname", vpnLocations.Countries[0].Cities[0].Servers[0].Hostname)
			},
		},
		{
			name:     "GetVpnClientDefaults",
			response: `{"data": {"vpnClientDefaults": {"ipv4": {"maskAll": "true", "mtu": 1500, "maskNolocal": "false"}, "ipv6": {"maskAll": "true", "mtu": 1500, "maskNolocal": "false"}, "keyExpirationHours": 24}}}`,
			testFunc: func(api *DefaultHolocron) (any, error) {
				return api.GetVpnClientDefaults()
			},
			validate: func(t *testing.T, result any) {
				defaults := result.(*VpnClientDefaults)
				assert.Equal(t, "true", defaults.IPv4.MaskAll)
				assert.Equal(t, 1500, defaults.IPv4.MTU)
				assert.Equal(t, "false", defaults.IPv4.MaskNolocal)
				assert.Equal(t, "true", defaults.IPv6.MaskAll)
				assert.Equal(t, 1500, defaults.IPv6.MTU)
				assert.Equal(t, "false", defaults.IPv6.MaskNolocal)
				assert.Equal(t, 24, defaults.KeyExpirationHours)
			},
		},
		{
			name:     "DoRequest",
			response: `{"data": {"response": "mock-response"}}`,
			testFunc: func(api *DefaultHolocron) (any, error) {
				var body map[string]any
				var result map[string]any
				err := api.doRequest("", &body, &result)
				return result, err
			},
			validate: func(t *testing.T, result any) {
				resultMap := result.(map[string]any)
				assert.Equal(t, "mock-response", resultMap["data"].(map[string]any)["response"])
			},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			mockServer, api := setupMockServer(tc.response)
			defer mockServer.Close()

			result, err := tc.testFunc(api)
			assert.NoError(t, err)
			tc.validate(t, result)
		})
	}
}

func TestApiErrorCases(t *testing.T) {
	testCases := []struct {
		name     string
		response string
		testFunc func(*DefaultHolocron) (any, error)
	}{
		{
			name:     "RegisterDevice",
			response: `{ "errors": [ { "message": "mock-error" } ] }`,
			testFunc: func(api *DefaultHolocron) (any, error) {
				return api.RegisterDevice()
			},
		},
		{
			name:     "ActivateDevice",
			response: `{ "errors": [ { "message": "mock-error" } ] }`,
			testFunc: func(api *DefaultHolocron) (any, error) {
				return api.ActivateDevice("", "")
			},
		},
		{
			name:     "DeactivateDevice",
			response: `{ "errors": [ { "message": "mock-error" } ] }`,
			testFunc: func(api *DefaultHolocron) (any, error) {
				return api.DeactivateDevice("")
			},
		},
		{
			name:     "CheckDevice",
			response: `{ "errors": [ { "message": "mock-error" } ] }`,
			testFunc: func(api *DefaultHolocron) (any, error) {
				return api.CheckDevice("")
			},
		},
		{
			name:     "VpnRegisterPublicKey",
			response: `{ "errors": [ { "message": "mock-error" } ] }`,
			testFunc: func(api *DefaultHolocron) (any, error) {
				return api.VpnRegisterPublicKey("", "")
			},
		},
		{
			name:     "GetVpnNetworkDetails",
			response: `{ "errors": [ { "message": "mock-error" } ] }`,
			testFunc: func(api *DefaultHolocron) (any, error) {
				return api.GetVpnNetworkDetails()
			},
		},
		{
			name:     "GetVpnLocations",
			response: `{ "errors": [ { "message": "mock-error" } ] }`,
			testFunc: func(api *DefaultHolocron) (any, error) {
				return api.GetVpnLocations()
			},
		},
		{
			name:     "GetVpnClientDefaults",
			response: `{ "errors": [ { "message": "mock-error" } ] }`,
			testFunc: func(api *DefaultHolocron) (any, error) {
				return api.GetVpnClientDefaults()
			},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			mockServer, api := setupMockServer(tc.response)
			defer mockServer.Close()

			_, err := tc.testFunc(api)
			assert.Error(t, err)
		})
	}
}

// Mock implementation for HTTP client testing
type mockReadCloser struct {
	readErr bool
}

func (m *mockReadCloser) Read(p []byte) (int, error) {
	if m.readErr {
		return 0, fmt.Errorf("mock read error")
	}
	return 0, io.EOF
}

func (m *mockReadCloser) Close() error {
	return nil
}

type mockTransport struct {
	response *http.Response
}

func (m *mockTransport) RoundTrip(*http.Request) (*http.Response, error) {
	return m.response, nil
}

func TestDoRequestMachineIdError(t *testing.T) {
	mockServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(`{"data": {"response": "mock-response"}}`))
	}))
	defer mockServer.Close()

	failingProvider := &MockMachineIdProvider{shouldFail: true}
	api := NewMockHolocron(mockServer.URL, failingProvider)

	var body map[string]any
	var result map[string]any
	err := api.doRequest("mock-token", &body, &result)

	assert.Error(t, err)
	assert.Contains(t, err.Error(), "failed to get machine id")
}

func TestDoRequestInvalidBody(t *testing.T) {
	mockServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(`{"data": {"response": "mock-response"}}`))
	}))
	defer mockServer.Close()

	api := NewMockHolocron(mockServer.URL, &MockMachineIdProvider{})

	// Create a body that can't be marshaled to JSON
	invalidBody := map[string]any{
		"func": func() {}, // Functions can't be marshaled to JSON
	}
	var result map[string]any
	err := api.doRequest("mock-token", &invalidBody, &result)

	assert.Error(t, err)
	assert.Contains(t, err.Error(), "failed to parse request body")
}

func TestDoRequestNewRequestError(t *testing.T) {
	// Test with a URL that will cause http.NewRequest to fail
	api := &DefaultHolocron{
		baseUrl:     string([]byte{0x7f}), // Invalid URL with control character
		mIdProvider: &MockMachineIdProvider{},
	}

	var body map[string]any
	var result map[string]any
	err := api.doRequest("mock-token", &body, &result)

	assert.Error(t, err)
	assert.Contains(t, err.Error(), "failed to create request")
}

func TestDoRequestParseResponseError(t *testing.T) {
	// Create a custom transport that returns a response with JSON that can't be parsed
	originalClient := client
	defer func() { client = originalClient }()

	client = &http.Client{
		Transport: &mockTransport{
			response: &http.Response{
				StatusCode: 200,
				Body:       io.NopCloser(strings.NewReader(`not a json response`)),
			},
		},
	}

	api := &DefaultHolocron{
		baseUrl:     "http://example.com",
		mIdProvider: &MockMachineIdProvider{},
	}

	var body map[string]any
	var result map[string]any
	err := api.doRequest("mock-token", &body, &result)

	assert.Error(t, err)
	assert.Contains(t, err.Error(), "failed to parse")
}

func TestDoRequestReadBodyError(t *testing.T) {
	// Create a custom transport that returns a response with a mock body reader that fails
	originalClient := client
	defer func() { client = originalClient }()

	client = &http.Client{
		Transport: &mockTransport{
			response: &http.Response{
				StatusCode: 200,
				Body:       &mockReadCloser{readErr: true},
			},
		},
	}

	api := &DefaultHolocron{
		baseUrl:     "http://example.com",
		mIdProvider: &MockMachineIdProvider{},
	}

	var body map[string]any
	var result map[string]any
	err := api.doRequest("mock-token", &body, &result)

	assert.Error(t, err)
	assert.Contains(t, err.Error(), "failed to read response body")
}

func TestDoRequestBadURL(t *testing.T) {
	api := &DefaultHolocron{
		baseUrl:     "http://invalid-url-that-wont-resolve.example",
		mIdProvider: &MockMachineIdProvider{},
	}

	var body map[string]any
	var result map[string]any
	err := api.doRequest("mock-token", &body, &result)

	assert.Error(t, err)
	assert.Contains(t, err.Error(), "failed to execute request")
}

func TestDoRequestVariants(t *testing.T) {
	testCases := []struct {
		name     string
		response string
		wantErr  bool
	}{
		{
			name:     "Success",
			response: `{"data": {"response": "mock-response"}}`,
			wantErr:  false,
		},
		{
			name:     "Error",
			response: `{ "errors": [ { "message": "mock-error" } ] }`,
			wantErr:  true,
		},
		{
			name:     "InvalidJson",
			response: `{`,
			wantErr:  true,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			mockServer, api := setupMockServer(tc.response)
			defer mockServer.Close()

			var body map[string]any
			var result map[string]any
			err := api.doRequest("", &body, &result)

			if tc.wantErr {
				assert.Error(t, err)
			} else {
				assert.NoError(t, err)
				assert.Equal(t, "mock-response", result["data"].(map[string]any)["response"])
			}
		})
	}
}
