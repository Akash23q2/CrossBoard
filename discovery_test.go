package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestDiscoverHandlerReturnsServerInfoToPrivateIPv4(t *testing.T) {
	setupPairingAuthTest(t)
	code, err := startPairingMode()
	if err != nil {
		t.Fatal(err)
	}
	status, paired := performPair(t, code, "192.168.1.41")
	if status != http.StatusOK {
		t.Fatalf("pair status = %d", status)
	}
	previousPort := serverListenPort
	serverListenPort = 8080
	t.Cleanup(func() { serverListenPort = previousPort })

	handler := authenticateRequests(http.HandlerFunc(discoverHandler))
	request := httptest.NewRequest(http.MethodGet, "/discover", nil)
	request.RemoteAddr = "192.168.1.42:54321"
	request.Header.Set("Authorization", "Bearer "+paired.Token)
	request.Header.Set("is_app", "true")
	request.Header.Set("X-Is-App", "true")
	request.Header.Set("X-Device-Port", "8088")
	request.Header.Set("X-Device-Name", "Pixel 9")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body = %s", response.Code, http.StatusOK, response.Body.String())
	}
	var body map[string]any
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body["app"] != "CrossBoard" || body["role"] != "server" || body["status"] != "ok" ||
		body["port"] != float64(8080) || body["paired"] != true || body["authorized"] != true {
		t.Fatalf("discovery response = %v", body)
	}
	if _, hasToken := body["token"]; hasToken {
		t.Fatal("discovery response exposed a token")
	}
	pairingAuth.RLock()
	gotIP, gotPort, gotName := pairingAuth.deviceIP, pairingAuth.devicePort, pairingAuth.deviceName
	pairingAuth.RUnlock()
	if gotIP != "192.168.1.42" || gotPort != 8088 || gotName != "Pixel 9" {
		t.Fatalf("authenticated discovery state = %s:%d (%s)", gotIP, gotPort, gotName)
	}
	if err := loadPairingAuthState(); err != nil {
		t.Fatalf("reload pairing state: %v", err)
	}
	pairingAuth.RLock()
	defer pairingAuth.RUnlock()
	if pairingAuth.deviceIP != "192.168.1.42" || pairingAuth.devicePort != 8088 {
		t.Fatalf("persisted discovery address = %s:%d", pairingAuth.deviceIP, pairingAuth.devicePort)
	}
}

func TestDiscoverHandlerRejectsNonPrivateAndNonGETRequests(t *testing.T) {
	for _, test := range []struct {
		name       string
		method     string
		remoteAddr string
		wantStatus int
	}{
		{name: "public source", method: http.MethodGet, remoteAddr: "203.0.113.10:54321", wantStatus: http.StatusForbidden},
		{name: "loopback source", method: http.MethodGet, remoteAddr: "127.0.0.1:54321", wantStatus: http.StatusForbidden},
		{name: "wrong method", method: http.MethodPut, remoteAddr: "192.168.1.42:54321", wantStatus: http.StatusMethodNotAllowed},
	} {
		t.Run(test.name, func(t *testing.T) {
			request := httptest.NewRequest(test.method, "/discover", nil)
			request.RemoteAddr = test.remoteAddr
			request.Header.Set("is_app", "true")
			request.Header.Set("X-Is-App", "true")
			response := httptest.NewRecorder()
			discoverHandler(response, request)
			if response.Code != test.wantStatus {
				t.Fatalf("status = %d, want %d", response.Code, test.wantStatus)
			}
		})
	}
}

func TestDiscoverHandlerMarksMissingTokenAsPairRequired(t *testing.T) {
	setupPairingAuthTest(t)
	handler := authenticateRequests(http.HandlerFunc(discoverHandler))
	request := httptest.NewRequest(http.MethodGet, "/discover", nil)
	request.RemoteAddr = "192.168.1.42:54321"
	request.Header.Set("is_app", "true")
	request.Header.Set("X-Is-App", "true")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusOK)
	}
	var body discoveryResponse
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.App != "CrossBoard" || body.Role != "server" || body.Paired || !body.AccessDenied {
		t.Fatalf("discovery response = %+v", body)
	}
}

func TestUDPDiscoveryResponseRequiresCurrentJWTBeforeAddressUpdate(t *testing.T) {
	setupPairingAuthTest(t)
	code, err := startPairingMode()
	if err != nil {
		t.Fatal(err)
	}
	status, paired := performPair(t, code, "192.168.1.41")
	if status != http.StatusOK {
		t.Fatalf("pair status = %d", status)
	}

	response, err := json.Marshal(androidDiscoveryResponse{
		App:           "CrossBoard",
		Role:          "client",
		Platform:      "android",
		DeviceName:    "Pixel 9",
		IsApp:         true,
		ListeningPort: 8088,
		Paired:        true,
		Token:         paired.Token,
		TokenType:     "Bearer",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !acceptAndroidDiscoveryResponse(response, "10.1.2.3") {
		t.Fatal("current paired Android response was rejected")
	}
	pairingAuth.RLock()
	gotIP, gotPort := pairingAuth.deviceIP, pairingAuth.devicePort
	pairingAuth.RUnlock()
	if gotIP != "10.1.2.3" || gotPort != 8088 {
		t.Fatalf("discovered address = %s:%d, want 10.1.2.3:8088", gotIP, gotPort)
	}

	response = []byte(`{"app":"CrossBoard","role":"client","platform":"android","device_name":"Pixel 9","is_app":true,"listening_port":80,"paired":true,"token":"invalid","token_type":"Bearer"}`)
	if acceptAndroidDiscoveryResponse(response, "10.1.2.4") {
		t.Fatal("invalid JWT discovery response was accepted")
	}
	pairingAuth.RLock()
	defer pairingAuth.RUnlock()
	if pairingAuth.deviceIP != "10.1.2.3" || pairingAuth.devicePort != 8088 {
		t.Fatalf("invalid token changed paired address to %s:%d", pairingAuth.deviceIP, pairingAuth.devicePort)
	}
}

func TestRFC1918IPv4Ranges(t *testing.T) {
	for _, test := range []struct {
		ip   string
		want bool
	}{
		{ip: "10.1.2.3", want: true},
		{ip: "172.16.0.1", want: true},
		{ip: "172.31.255.254", want: true},
		{ip: "192.168.1.1", want: true},
		{ip: "172.15.255.255", want: false},
		{ip: "172.32.0.0", want: false},
		{ip: "127.0.0.1", want: false},
		{ip: "8.8.8.8", want: false},
		{ip: "::1", want: false},
	} {
		if got := isRFC1918IPv4(test.ip); got != test.want {
			t.Errorf("isRFC1918IPv4(%q) = %t, want %t", test.ip, got, test.want)
		}
	}
}
