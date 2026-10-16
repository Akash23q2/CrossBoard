package main

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"mime"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

const (
	pairingCodeHeader        = "X-CrossBoard-Pairing-Code"
	maxDeviceAppState        = 128 << 20
	maxDeviceAppsRequest     = 16 << 20
	deviceAppsSuccessMessage = "Device apps received successfully"
)

type deviceIdentity struct {
	IP string `json:"device_ip"`
}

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

func createPairingCode() (string, error) {
	number, err := rand.Int(rand.Reader, big.NewInt(90000000))
	if err != nil {
		return "", fmt.Errorf("generate pairing code: %w", err)
	}
	code := fmt.Sprintf("%08d", number.Int64()+10000000)
	pairedDevice.Lock()
	state := deviceAppState{
		PairingCode: code,
		PairedIP:    pairedDevice.ip,
		Apps:        pairedDevice.apps,
	}
	if err := saveDeviceAppState(state); err != nil {
		pairedDevice.Unlock()
		return "", err
	}
	pairedDevice.code = code
	pairedDevice.Unlock()
	appLogf("new app pairing code generated")
	return code, nil
}

func pairDevice(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	code := strings.TrimSpace(r.Header.Get(pairingCodeHeader))
	if code == "" {
		http.Error(w, "pairing code header is required", http.StatusUnauthorized)
		return
	}
	ip, err := requestIP(r)
	if err != nil {
		http.Error(w, "could not determine device IP", http.StatusBadRequest)
		return
	}

	pairedDevice.Lock()
	if pairedDevice.code == "" || pairedDevice.code != code {
		pairedDevice.Unlock()
		http.Error(w, "pairing code is invalid or already used", http.StatusUnauthorized)
		return
	}
	state := deviceAppState{PairedIP: ip}
	if pairedDevice.ip == ip {
		state.Apps = pairedDevice.apps
	}
	if err := saveDeviceAppState(state); err != nil {
		pairedDevice.Unlock()
		http.Error(w, "could not save paired device", http.StatusInternalServerError)
		appLogf("could not persist paired app device: %v", err)
		return
	}
	pairedDevice.ip = ip
	pairedDevice.code = ""
	pairedDevice.apps = state.Apps
	pairedDevice.Unlock()
	appLogf("app device paired: %s", ip)

	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(deviceIdentity{IP: ip})
}

func activeDevice() (deviceIdentity, bool) {
	pairedDevice.RLock()
	defer pairedDevice.RUnlock()
	if pairedDevice.ip == "" {
		return deviceIdentity{}, false
	}
	return deviceIdentity{IP: pairedDevice.ip}, true
}

func pairingStatus() (code, ip string) {
	pairedDevice.RLock()
	defer pairedDevice.RUnlock()
	return pairedDevice.code, pairedDevice.ip
}

func requestIP(r *http.Request) (string, error) {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return "", fmt.Errorf("invalid peer address %q", host)
	}
	return ip.String(), nil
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
		pairedDevice.code = ""
		pairedDevice.ip = ""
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
	if state.PairingCode != "" && !validPairingCode(state.PairingCode) {
		return fmt.Errorf("device app state %s contains an invalid pairing code", path)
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

	pairedDevice.Lock()
	pairedDevice.code = state.PairingCode
	pairedDevice.ip = state.PairedIP
	pairedDevice.apps = state.Apps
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

func validPairingCode(code string) bool {
	if len(code) != 8 {
		return false
	}
	for _, digit := range code {
		if digit < '0' || digit > '9' {
			return false
		}
	}
	return true
}

func deviceAppsHandler(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/device-apps" && r.URL.Path != "/device-apps/" {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodPost {
		w.Header().Set("Allow", "GET, POST")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !strings.EqualFold(strings.TrimSpace(r.Header.Get("is_app")), "true") &&
		!strings.EqualFold(strings.TrimSpace(r.Header.Get("X-Is-App")), "true") {
		http.Error(w, "is_app:true is required", http.StatusBadRequest)
		return
	}
	ip, err := requestIP(r)
	if err != nil {
		http.Error(w, "could not determine device IP", http.StatusBadRequest)
		return
	}

	if r.Method == http.MethodGet {
		serveCachedDeviceApps(w, ip)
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
		serveCachedDeviceApps(w, ip)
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

	pairedDevice.Lock()
	if pairedDevice.ip == "" || pairedDevice.ip != ip {
		pairedDevice.Unlock()
		http.Error(w, "request IP is not the paired app device", http.StatusForbidden)
		return
	}
	state := deviceAppState{
		PairingCode: pairedDevice.code,
		PairedIP:    pairedDevice.ip,
		Apps:        apps,
	}
	if err := saveDeviceAppState(state); err != nil {
		pairedDevice.Unlock()
		appLogf("could not persist app list from %s: %v", ip, err)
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
		Endpoint:      "/device-apps",
	})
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

func serveCachedDeviceApps(w http.ResponseWriter, requestIP string) {
	pairedDevice.RLock()
	if pairedDevice.ip == "" || pairedDevice.ip != requestIP {
		pairedDevice.RUnlock()
		http.Error(w, "request IP is not the paired app device", http.StatusForbidden)
		return
	}
	apps := append([]deviceApp(nil), pairedDevice.apps...)
	pairedDevice.RUnlock()
	if apps == nil {
		apps = []deviceApp{}
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(apps)
}
