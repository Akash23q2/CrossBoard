package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

const (
	maxDeviceAppState        = 128 << 20
	maxDeviceAppsRequest     = 16 << 20
	deviceAppsSuccessMessage = "Device apps received successfully"
)

type deviceApp struct {
	Name    string `json:"name"`
	Package string `json:"package"`
	Icon    string `json:"icon"`
}

var pairedDevice = struct {
	sync.RWMutex
	code string
	ip   string
	apps []deviceApp
}{}

type deviceAppState struct {
	PairingCode string      `json:"pairing_code,omitempty"`
	PairedIP    string      `json:"paired_device_ip,omitempty"`
	Apps        []deviceApp `json:"apps,omitempty"`
}

func deviceAppStatePath() (string, error) {
	configState.RLock()
	configPath := configState.path
	configState.RUnlock()
	if configPath == "" {
		return "", fmt.Errorf("configuration path is not initialized")
	}
	return filepath.Join(filepath.Dir(configPath), "device_app.json"), nil
}

func loadDeviceAppState() error {
	path, err := deviceAppStatePath()
	if err != nil {
		return err
	}
	file, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		pairedDevice.Lock()
		pairedDevice.apps = nil
		pairedDevice.Unlock()
		return nil
	}
	if err != nil {
		return fmt.Errorf("open device app state %s: %w", path, err)
	}
	defer file.Close()

	content, err := io.ReadAll(io.LimitReader(file, maxDeviceAppState+1))
	if err != nil {
		return fmt.Errorf("read device app state %s: %w", path, err)
	}
	if len(content) > maxDeviceAppState {
		return fmt.Errorf("device app state %s exceeds 128 MiB", path)
	}
	var state deviceAppState
	decoder := json.NewDecoder(bytes.NewReader(content))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&state); err != nil {
		return fmt.Errorf("decode device app state %s: %w", path, err)
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return fmt.Errorf("decode device app state %s: unexpected trailing data", path)
	}
	if state.PairedIP != "" && net.ParseIP(state.PairedIP) == nil {
		return fmt.Errorf("device app state %s contains an invalid paired device IP", path)
	}
	if state.Apps == nil && state.PairedIP != "" {
		state.Apps = []deviceApp{}
	}
	if state.Apps != nil {
		if _, err := validateDeviceApps(state.Apps); err != nil {
			return fmt.Errorf("device app state %s contains invalid cached apps: %w", path, err)
		}
	}

	pairingAuth.RLock()
	activeIP := pairingAuth.deviceIP
	pairingAuth.RUnlock()
	pairedDevice.Lock()
	pairedDevice.ip = activeIP
	if state.PairedIP == activeIP {
		pairedDevice.apps = state.Apps
	} else {
		pairedDevice.apps = nil
	}
	pairedDevice.Unlock()
	return nil
}

func saveDeviceAppState(state deviceAppState) error {
	path, err := deviceAppStatePath()
	if err != nil {
		return err
	}
	content, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return fmt.Errorf("encode device app state: %w", err)
	}
	directory := filepath.Dir(path)
	if err := os.MkdirAll(directory, 0700); err != nil {
		return fmt.Errorf("create device app state directory: %w", err)
	}
	temp, err := os.CreateTemp(directory, ".device-app-*.json")
	if err != nil {
		return fmt.Errorf("create temporary device app state: %w", err)
	}
	tempPath := temp.Name()
	defer os.Remove(tempPath)
	if err := temp.Chmod(0600); err != nil {
		temp.Close()
		return fmt.Errorf("secure temporary device app state: %w", err)
	}
	if _, err := temp.Write(content); err != nil {
		temp.Close()
		return fmt.Errorf("write device app state: %w", err)
	}
	if err := temp.Sync(); err != nil {
		temp.Close()
		return fmt.Errorf("sync device app state: %w", err)
	}
	if err := temp.Close(); err != nil {
		return fmt.Errorf("close device app state: %w", err)
	}
	if err := replaceConfigFile(tempPath, path); err != nil {
		return fmt.Errorf("replace device app state: %w", err)
	}
	return nil
}

func deviceAppsHandler(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/device-apps" && r.URL.Path != "/device-apps/" && r.URL.Path != "/cast/apps-info" {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodPost {
		w.Header().Set("Allow", "GET, POST")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if r.Method == http.MethodGet {
		serveCachedDeviceApps(w)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxDeviceAppsRequest))
	if err != nil {
		var maxBytesError *http.MaxBytesError
		if errors.As(err, &maxBytesError) {
			http.Error(w, "device app request exceeds 16 MiB", http.StatusRequestEntityTooLarge)
			return
		}
		http.Error(w, "could not read device apps request", http.StatusBadRequest)
		return
	}
	if len(bytes.TrimSpace(body)) == 0 {
		serveCachedDeviceApps(w)
		return
	}
	if mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mediaType != "application/json" {
		http.Error(w, "Content-Type must be application/json", http.StatusUnsupportedMediaType)
		return
	}

	apps, err := decodeDeviceApps(body)
	if err != nil {
		http.Error(w, "invalid device apps JSON: "+err.Error(), http.StatusBadRequest)
		return
	}

	pairingAuth.RLock()
	pairedIP := pairingAuth.deviceIP
	pairingAuth.RUnlock()
	pairedDevice.Lock()
	state := deviceAppState{PairedIP: pairedIP, Apps: apps}
	if err := saveDeviceAppState(state); err != nil {
		pairedDevice.Unlock()
		appLogf("could not persist app list: %v", err)
		http.Error(w, "could not save device apps", http.StatusInternalServerError)
		return
	}
	pairedDevice.apps = apps
	pairedDevice.Unlock()

	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(struct {
		Status        string `json:"status"`
		Message       string `json:"message"`
		BytesReceived int    `json:"bytes_received"`
		Endpoint      string `json:"endpoint"`
	}{
		Status:        "ok",
		Message:       deviceAppsSuccessMessage,
		BytesReceived: len(body),
		Endpoint:      r.URL.Path,
	})
}

func refreshPairedDeviceApps() (int, error) {
	client := deviceRequestClient()
	client.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}
	return refreshPairedDeviceAppsWithClient(client)
}

func refreshPairedDeviceAppsWithClient(client *http.Client) (int, error) {
	device, paired := activeDevice()
	if !paired {
		return 0, fmt.Errorf("no app device is paired")
	}
	if !isRFC1918IPv4(device.IP) {
		return 0, fmt.Errorf("paired device is not reachable on a private IPv4 address")
	}
	endpoint, err := deviceEndpoint(device, "device-apps")
	if err != nil {
		return 0, err
	}
	token, claims, err := currentPairToken()
	if err != nil {
		return 0, err
	}
	apps, err := fetchDeviceApps(client, endpoint, token)
	if err != nil {
		return 0, err
	}

	pairingAuth.RLock()
	defer pairingAuth.RUnlock()
	if !pairingAuth.loaded || pairingAuth.pairID != claims.PairID ||
		pairingAuth.currentVersion != claims.Ver || pairingAuth.deviceIP != device.IP ||
		pairingAuth.devicePort != device.Port {
		return 0, fmt.Errorf("device pairing changed during app refresh; try again")
	}
	pairedDevice.Lock()
	defer pairedDevice.Unlock()
	if err := saveDeviceAppState(deviceAppState{PairedIP: device.IP, Apps: apps}); err != nil {
		return 0, fmt.Errorf("save refreshed device app list: %w", err)
	}
	pairedDevice.apps = apps
	return len(apps), nil
}

func fetchDeviceApps(client *http.Client, endpoint, token string) ([]deviceApp, error) {
	request, err := http.NewRequest(http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, fmt.Errorf("create device app refresh request: %w", err)
	}
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("is_app", "true")
	request.Header.Set("X-Is-App", "true")
	response, err := client.Do(request)
	if err != nil {
		return nil, fmt.Errorf("request updated apps from paired device: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		return nil, fmt.Errorf("paired device rejected app refresh (HTTP %d)", response.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, maxDeviceAppsRequest+1))
	if err != nil {
		return nil, fmt.Errorf("read refreshed app list: %w", err)
	}
	if len(body) > maxDeviceAppsRequest {
		return nil, fmt.Errorf("paired device app list exceeds 16 MiB")
	}
	apps, err := decodeDeviceApps(body)
	if err != nil {
		return nil, fmt.Errorf("paired device returned an invalid app list: %w", err)
	}
	return apps, nil
}

func decodeDeviceApps(body []byte) ([]deviceApp, error) {
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	var apps []deviceApp
	if err := decoder.Decode(&apps); err != nil {
		return nil, err
	}
	if apps == nil {
		return nil, fmt.Errorf("request body must be a JSON array")
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return nil, fmt.Errorf("request body must contain exactly one JSON value")
	}
	for index, app := range apps {
		if err := validateDeviceApp(app, index); err != nil {
			return nil, err
		}
	}
	return apps, nil
}

func validateDeviceApps(apps []deviceApp) ([]deviceApp, error) {
	for index, app := range apps {
		if err := validateDeviceApp(app, index); err != nil {
			return nil, err
		}
	}
	return apps, nil
}

func validateDeviceApp(app deviceApp, index int) error {
	if strings.TrimSpace(app.Name) == "" || strings.TrimSpace(app.Package) == "" {
		return fmt.Errorf("app at index %d must include name and package", index)
	}
	return nil
}

func serveCachedDeviceApps(w http.ResponseWriter) {
	pairedDevice.RLock()
	apps := append([]deviceApp(nil), pairedDevice.apps...)
	pairedDevice.RUnlock()
	if apps == nil {
		apps = []deviceApp{}
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(apps)
}
