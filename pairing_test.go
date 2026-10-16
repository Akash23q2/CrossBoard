package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func resetPairingState(t *testing.T) {
	t.Helper()
	configState.Lock()
	previousPath := configState.path
	configState.path = filepath.Join(t.TempDir(), "config.json")
	configState.Unlock()
	pairedDevice.Lock()
	previousCode, previousIP, previousApps := pairedDevice.code, pairedDevice.ip, pairedDevice.apps
	pairedDevice.code, pairedDevice.ip, pairedDevice.apps = "", "", nil
	pairedDevice.Unlock()
	t.Cleanup(func() {
		configState.Lock()
		configState.path = previousPath
		configState.Unlock()
		pairedDevice.Lock()
		pairedDevice.code, pairedDevice.ip, pairedDevice.apps = previousCode, previousIP, previousApps
		pairedDevice.Unlock()
	})
}

func TestCreatePairingCodeCreatesEightDigitCodeAndReplacesPendingCode(t *testing.T) {
	resetPairingState(t)
	first, err := createPairingCode()
	if err != nil {
		t.Fatal(err)
	}
	second, err := createPairingCode()
	if err != nil {
		t.Fatal(err)
	}
	if len(first) != 8 || len(second) != 8 {
		t.Fatalf("pairing codes have lengths %d and %d, want 8", len(first), len(second))
	}
	for _, digit := range second {
		if digit < '0' || digit > '9' {
			t.Fatalf("pairing code %q is not numeric", second)
		}
	}
	code, _ := pairingStatus()
	if code != second {
		t.Fatalf("pending pairing code = %q, want latest code %q", code, second)
	}
}

func TestPairDeviceAssociatesIPAndConsumesCode(t *testing.T) {
	resetPairingState(t)
	code, err := createPairingCode()
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/device/pair", nil)
	request.RemoteAddr = "192.0.2.10:1234"
	request.Header.Set(pairingCodeHeader, code)
	response := httptest.NewRecorder()

	pairDevice(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("pair status = %d, body = %s", response.Code, response.Body.String())
	}
	var identity deviceIdentity
	if err := json.NewDecoder(response.Body).Decode(&identity); err != nil {
		t.Fatal(err)
	}
	if identity.IP != "192.0.2.10" {
		t.Fatalf("paired IP = %q, want 192.0.2.10", identity.IP)
	}
	if pending, ip := pairingStatus(); pending != "" || ip != identity.IP {
		t.Fatalf("pairing state = (%q, %q), want empty code and paired IP", pending, ip)
	}
}

func TestPairDeviceRejectsMissingOrInvalidCodeWithoutChangingPairedDevice(t *testing.T) {
	resetPairingState(t)
	pairedDevice.Lock()
	pairedDevice.ip = "192.0.2.5"
	pairedDevice.code = "12345678"
	pairedDevice.Unlock()

	for _, code := range []string{"", "87654321"} {
		request := httptest.NewRequest(http.MethodPost, "/device/pair", nil)
		request.RemoteAddr = "192.0.2.10:1234"
		if code != "" {
			request.Header.Set(pairingCodeHeader, code)
		}
		response := httptest.NewRecorder()
		pairDevice(response, request)
		if response.Code != http.StatusUnauthorized {
			t.Errorf("pair status for code %q = %d, want %d", code, response.Code, http.StatusUnauthorized)
		}
		if _, ip := pairingStatus(); ip != "192.0.2.5" {
			t.Fatalf("invalid pairing request changed paired IP to %q", ip)
		}
	}
}

func TestOnlyFirstConcurrentClientCanUsePairingCode(t *testing.T) {
	resetPairingState(t)
	code, err := createPairingCode()
	if err != nil {
		t.Fatal(err)
	}

	start := make(chan struct{})
	statuses := make(chan int, 2)
	var workers sync.WaitGroup
	for _, ip := range []string{"192.0.2.10:1234", "192.0.2.11:1234"} {
		workers.Add(1)
		go func(remoteAddr string) {
			defer workers.Done()
			<-start
			request := httptest.NewRequest(http.MethodPost, "/device/pair", nil)
			request.RemoteAddr = remoteAddr
			request.Header.Set(pairingCodeHeader, code)
			response := httptest.NewRecorder()
			pairDevice(response, request)
			statuses <- response.Code
		}(ip)
	}
	close(start)
	workers.Wait()
	close(statuses)

	successes, unauthorized := 0, 0
	for status := range statuses {
		switch status {
		case http.StatusOK:
			successes++
		case http.StatusUnauthorized:
			unauthorized++
		default:
			t.Errorf("unexpected pair status %d", status)
		}
	}
	if successes != 1 || unauthorized != 1 {
		t.Fatalf("concurrent pair results: %d successes, %d rejected; want one each", successes, unauthorized)
	}
}

func TestActiveDeviceReturnsOnlyPairedIP(t *testing.T) {
	resetPairingState(t)
	if _, ok := activeDevice(); ok {
		t.Fatal("activeDevice() returned a device before pairing")
	}
	pairedDevice.Lock()
	pairedDevice.ip = "192.0.2.42"
	pairedDevice.Unlock()
	device, ok := activeDevice()
	if !ok || device.IP != "192.0.2.42" {
		t.Fatalf("activeDevice() = (%+v, %t), want paired IP", device, ok)
	}
}

func TestPairingCodeAndPairedIPPersistAcrossReload(t *testing.T) {
	resetPairingState(t)
	code, err := createPairingCode()
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/device/pair", nil)
	request.RemoteAddr = "192.0.2.42:1234"
	request.Header.Set(pairingCodeHeader, code)
	response := httptest.NewRecorder()
	pairDevice(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("pair status = %d, body = %s", response.Code, response.Body.String())
	}

	pairedDevice.Lock()
	pairedDevice.code, pairedDevice.ip = "", ""
	pairedDevice.Unlock()
	if err := loadDeviceAppState(); err != nil {
		t.Fatalf("load paired device state: %v", err)
	}
	if pending, ip := pairingStatus(); pending != "" || ip != "192.0.2.42" {
		t.Fatalf("reloaded pair state = (%q, %q), want empty code and persisted IP", pending, ip)
	}

	newCode, err := createPairingCode()
	if err != nil {
		t.Fatal(err)
	}
	pairedDevice.Lock()
	pairedDevice.code, pairedDevice.ip = "", ""
	pairedDevice.Unlock()
	if err := loadDeviceAppState(); err != nil {
		t.Fatalf("load pending pairing code: %v", err)
	}
	if pending, ip := pairingStatus(); pending != newCode || ip != "192.0.2.42" {
		t.Fatalf("reloaded pending state = (%q, %q), want (%q, preserved paired IP)", pending, ip, newCode)
	}
}

func TestPairingStatePersistenceFailureDoesNotChangeCurrentState(t *testing.T) {
	resetPairingState(t)
	if _, err := createPairingCode(); err != nil {
		t.Fatal(err)
	}
	code, ip := pairingStatus()

	blockedDirectory := filepath.Join(t.TempDir(), "not-a-directory")
	if err := os.WriteFile(blockedDirectory, []byte("block"), 0600); err != nil {
		t.Fatal(err)
	}
	configState.Lock()
	configState.path = filepath.Join(blockedDirectory, "config.json")
	configState.Unlock()
	if _, err := createPairingCode(); err == nil {
		t.Fatal("createPairingCode succeeded when the state directory could not be created")
	}
	if gotCode, gotIP := pairingStatus(); gotCode != code || gotIP != ip {
		t.Fatalf("failed persistence changed in-memory state to (%q, %q)", gotCode, gotIP)
	}
}

func TestPairDevicePersistenceFailureKeepsExistingPairAndCode(t *testing.T) {
	resetPairingState(t)
	code, err := createPairingCode()
	if err != nil {
		t.Fatal(err)
	}
	pairedDevice.Lock()
	pairedDevice.ip = "192.0.2.5"
	pairedDevice.Unlock()

	blockedDirectory := filepath.Join(t.TempDir(), "not-a-directory")
	if err := os.WriteFile(blockedDirectory, []byte("block"), 0600); err != nil {
		t.Fatal(err)
	}
	configState.Lock()
	configState.path = filepath.Join(blockedDirectory, "config.json")
	configState.Unlock()

	request := httptest.NewRequest(http.MethodPost, "/device/pair", nil)
	request.RemoteAddr = "192.0.2.10:1234"
	request.Header.Set(pairingCodeHeader, code)
	response := httptest.NewRecorder()
	pairDevice(response, request)
	if response.Code != http.StatusInternalServerError {
		t.Fatalf("pair status = %d, want %d", response.Code, http.StatusInternalServerError)
	}
	if pending, ip := pairingStatus(); pending != code || ip != "192.0.2.5" {
		t.Fatalf("failed pair changed state to (%q, %q), want (%q, %q)", pending, ip, code, "192.0.2.5")
	}
}

func TestLoadDeviceAppStateRejectsInvalidPersistedValues(t *testing.T) {
	resetPairingState(t)
	path, err := deviceAppStatePath()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`{"pairing_code":"bad","paired_device_ip":"192.0.2.1"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := loadDeviceAppState(); err == nil {
		t.Fatal("loadDeviceAppState accepted an invalid pairing code")
	}
}

func TestDeviceAppsEndpointStoresReturnsAndPersistsAppsForPairedIP(t *testing.T) {
	resetPairingState(t)
	pairedDevice.Lock()
	pairedDevice.ip = "192.0.2.42"
	pairedDevice.Unlock()
	body := `[{"name":"Example App","package":"com.example.app","icon":"aWNvbg=="}]`

	request := httptest.NewRequest(http.MethodPost, "/device-apps", strings.NewReader(body))
	request.RemoteAddr = "192.0.2.42:4321"
	request.Header.Set("is_app", "true")
	request.Header.Set("Content-Type", "application/json; charset=utf-8")
	response := httptest.NewRecorder()
	deviceAppsHandler(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("POST status = %d, body = %s", response.Code, response.Body.String())
	}
	var result struct {
		Status        string `json:"status"`
		Message       string `json:"message"`
		BytesReceived int    `json:"bytes_received"`
		Endpoint      string `json:"endpoint"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result.Status != "ok" || result.Message != deviceAppsSuccessMessage || result.BytesReceived != len(body) || result.Endpoint != "/device-apps" {
		t.Fatalf("POST result = %+v", result)
	}

	for _, method := range []string{http.MethodGet, http.MethodPost} {
		request := httptest.NewRequest(method, "/device-apps/", nil)
		request.RemoteAddr = "192.0.2.42:4321"
		request.Header.Set("is_app", "true")
		response := httptest.NewRecorder()
		deviceAppsHandler(response, request)
		if response.Code != http.StatusOK {
			t.Fatalf("%s cached query status = %d, body = %s", method, response.Code, response.Body.String())
		}
		var apps []deviceApp
		if err := json.Unmarshal(response.Body.Bytes(), &apps); err != nil {
			t.Fatal(err)
		}
		if len(apps) != 1 || apps[0].Name != "Example App" || apps[0].Package != "com.example.app" || apps[0].Icon != "aWNvbg==" {
			t.Fatalf("%s cached apps = %+v", method, apps)
		}
	}

	pairedDevice.Lock()
	pairedDevice.apps = nil
	pairedDevice.Unlock()
	if err := loadDeviceAppState(); err != nil {
		t.Fatalf("reload app cache: %v", err)
	}
	if len(pairedDevice.apps) != 1 || pairedDevice.apps[0].Package != "com.example.app" {
		t.Fatalf("persisted app cache = %+v", pairedDevice.apps)
	}
}

func TestDeviceAppsCacheRejectsDifferentIPAndIsClearedOnNewPair(t *testing.T) {
	resetPairingState(t)
	pairedDevice.Lock()
	pairedDevice.ip = "192.0.2.42"
	pairedDevice.apps = []deviceApp{{Name: "Old App", Package: "com.example.old", Icon: "old"}}
	pairedDevice.Unlock()

	request := httptest.NewRequest(http.MethodGet, "/device-apps", nil)
	request.RemoteAddr = "192.0.2.43:4321"
	request.Header.Set("is_app", "true")
	response := httptest.NewRecorder()
	deviceAppsHandler(response, request)
	if response.Code != http.StatusForbidden {
		t.Fatalf("different-IP query status = %d, want %d", response.Code, http.StatusForbidden)
	}

	code, err := createPairingCode()
	if err != nil {
		t.Fatal(err)
	}
	request = httptest.NewRequest(http.MethodPost, "/device/pair", nil)
	request.RemoteAddr = "192.0.2.43:1234"
	request.Header.Set(pairingCodeHeader, code)
	response = httptest.NewRecorder()
	pairDevice(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("repair status = %d, body = %s", response.Code, response.Body.String())
	}
	if len(pairedDevice.apps) != 0 {
		t.Fatalf("app cache was not cleared when paired IP changed: %+v", pairedDevice.apps)
	}
}

func TestDeviceAppsEndpointRejectsInvalidRequestAndUnpairedDevice(t *testing.T) {
	resetPairingState(t)
	pairedDevice.Lock()
	pairedDevice.ip = "192.0.2.42"
	pairedDevice.Unlock()

	tests := []struct {
		name        string
		method      string
		ip          string
		header      string
		contentType string
		body        string
		want        int
	}{
		{name: "unmarked client", method: http.MethodGet, ip: "192.0.2.42:1234", want: http.StatusBadRequest},
		{name: "unpaired IP", method: http.MethodGet, ip: "192.0.2.43:1234", header: "true", want: http.StatusForbidden},
		{name: "wrong content type", method: http.MethodPost, ip: "192.0.2.42:1234", header: "true", contentType: "text/plain", body: "[]", want: http.StatusUnsupportedMediaType},
		{name: "invalid JSON", method: http.MethodPost, ip: "192.0.2.42:1234", header: "true", contentType: "application/json", body: "{", want: http.StatusBadRequest},
		{name: "missing app fields", method: http.MethodPost, ip: "192.0.2.42:1234", header: "true", contentType: "application/json", body: `[{"name":"","package":"com.example"}]`, want: http.StatusBadRequest},
		{name: "unsupported method", method: http.MethodPut, ip: "192.0.2.42:1234", header: "true", want: http.StatusMethodNotAllowed},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			request := httptest.NewRequest(test.method, "/device-apps", strings.NewReader(test.body))
			request.RemoteAddr = test.ip
			if test.header != "" {
				request.Header.Set("is_app", test.header)
			}
			if test.contentType != "" {
				request.Header.Set("Content-Type", test.contentType)
			}
			response := httptest.NewRecorder()
			deviceAppsHandler(response, request)
			if response.Code != test.want {
				t.Fatalf("status = %d, body = %s, want %d", response.Code, response.Body.String(), test.want)
			}
		})
	}
}
