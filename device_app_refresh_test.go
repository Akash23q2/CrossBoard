package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestFetchDeviceAppsRequestsAuthenticatedList(t *testing.T) {
	setupPairingAuthTest(t)
	code, err := startPairingMode()
	if err != nil {
		t.Fatal(err)
	}
	status, paired := performPair(t, code, "192.168.1.40")
	if status != http.StatusOK {
		t.Fatalf("pair status = %d", status)
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/device-apps" {
			t.Errorf("request = %s %s, want GET /device-apps", r.Method, r.URL.Path)
		}
		scheme, token, ok := strings.Cut(r.Header.Get("Authorization"), " ")
		if !ok || !strings.EqualFold(scheme, "Bearer") || verifyPairToken(token) != nil {
			t.Error("refresh request is missing a valid Bearer token")
		}
		if r.Header.Get("is_app") != "true" || r.Header.Get("X-Is-App") != "true" {
			t.Error("refresh request is missing app marker headers")
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[{"name":"Camera","package":"com.example.camera","icon":"abc"}]`))
	}))
	defer server.Close()

	apps, err := fetchDeviceApps(server.Client(), server.URL+"/device-apps", paired.Token)
	if err != nil {
		t.Fatal(err)
	}
	if len(apps) != 1 || apps[0].Name != "Camera" || apps[0].Package != "com.example.camera" {
		t.Fatalf("refreshed apps = %+v", apps)
	}
}

func TestFetchDeviceAppsRejectsInvalidResponses(t *testing.T) {
	for _, test := range []struct {
		name    string
		status  int
		body    string
		wantErr bool
	}{
		{name: "unauthorized", status: http.StatusUnauthorized, body: `{"error":"unauthorized"}`, wantErr: true},
		{name: "malformed app list", status: http.StatusOK, body: `[{"name":"","package":"com.example.app"}]`, wantErr: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(test.status)
				_, _ = w.Write([]byte(test.body))
			}))
			defer server.Close()

			_, err := fetchDeviceApps(server.Client(), server.URL+"/device-apps", "test-token")
			if (err != nil) != test.wantErr {
				t.Fatalf("fetchDeviceApps() error = %v, wantErr %t", err, test.wantErr)
			}
		})
	}
}

type deviceAppsRoundTripper func(*http.Request) (*http.Response, error)

func (roundTripper deviceAppsRoundTripper) RoundTrip(request *http.Request) (*http.Response, error) {
	return roundTripper(request)
}

func TestRefreshPairedDeviceAppsPersistsClientList(t *testing.T) {
	setupPairingAuthTest(t)
	code, err := startPairingMode()
	if err != nil {
		t.Fatal(err)
	}
	status, _ := performPair(t, code, "10.0.0.42")
	if status != http.StatusOK {
		t.Fatalf("pair status = %d", status)
	}

	client := &http.Client{Transport: deviceAppsRoundTripper(func(request *http.Request) (*http.Response, error) {
		if request.URL.Host != "10.0.0.42:80" || request.URL.Path != "/device-apps" {
			t.Errorf("refresh URL = %s, want http://10.0.0.42:80/device-apps", request.URL)
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader(`[{"name":"Camera","package":"com.example.camera"}]`)),
			Request:    request,
		}, nil
	})}
	count, err := refreshPairedDeviceAppsWithClient(client)
	if err != nil {
		t.Fatal(err)
	}
	if count != 1 || !cachedDeviceHasPackage("com.example.camera") {
		t.Fatalf("refresh count = %d; app was not cached", count)
	}

	pairedDevice.Lock()
	pairedDevice.apps = nil
	pairedDevice.Unlock()
	if err := loadDeviceAppState(); err != nil {
		t.Fatal(err)
	}
	if !cachedDeviceHasPackage("com.example.camera") {
		t.Fatal("refreshed app list was not persisted")
	}
}

func TestDeviceAppRefreshHandlerRequiresPairing(t *testing.T) {
	setupPairingAuthTest(t)
	request := httptest.NewRequest(http.MethodPost, "/apps-manager/refresh-apps", nil)
	request.RemoteAddr = "127.0.0.1:45678"
	request.Host = "127.0.0.1:5050"
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	authenticateRequests(http.HandlerFunc(deviceAppRefreshHandler)).ServeHTTP(response, request)

	if response.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want %d; body = %s", response.Code, http.StatusBadGateway, response.Body.String())
	}
}
