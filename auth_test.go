package main

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func setupPairingAuthTest(t *testing.T) {
	t.Helper()
	configState.Lock()
	previousConfigPath := configState.path
	configState.path = filepath.Join(t.TempDir(), "config.json")
	configState.Unlock()

	pairingAuth.Lock()
	previousSecret := append([]byte(nil), pairingAuth.secret...)
	previousPairID := pairingAuth.pairID
	previousVersion := pairingAuth.currentVersion
	previousIP := pairingAuth.deviceIP
	previousDevicePort := pairingAuth.devicePort
	previousDeviceName := pairingAuth.deviceName
	previousPlatform := pairingAuth.platform
	previousCode := pairingAuth.pendingCode
	previousUntil := pairingAuth.pendingUntil
	previousPath := pairingAuth.path
	previousLoaded := pairingAuth.loaded
	previousAttempts := pairingAuth.attempts
	pairingAuth.Unlock()

	pairedDevice.Lock()
	previousPairedCode, previousPairedIP, previousApps := pairedDevice.code, pairedDevice.ip, pairedDevice.apps
	pairedDevice.code, pairedDevice.ip, pairedDevice.apps = "", "", nil
	pairedDevice.Unlock()

	if err := loadPairingAuthState(); err != nil {
		t.Fatalf("loadPairingAuthState(): %v", err)
	}
	t.Cleanup(func() {
		configState.Lock()
		configState.path = previousConfigPath
		configState.Unlock()
		pairingAuth.Lock()
		pairingAuth.secret = previousSecret
		pairingAuth.pairID = previousPairID
		pairingAuth.currentVersion = previousVersion
		pairingAuth.deviceIP = previousIP
		pairingAuth.devicePort = previousDevicePort
		pairingAuth.deviceName = previousDeviceName
		pairingAuth.platform = previousPlatform
		pairingAuth.pendingCode = previousCode
		pairingAuth.pendingUntil = previousUntil
		pairingAuth.path = previousPath
		pairingAuth.loaded = previousLoaded
		pairingAuth.attempts = previousAttempts
		pairingAuth.Unlock()
		pairedDevice.Lock()
		pairedDevice.code, pairedDevice.ip, pairedDevice.apps = previousPairedCode, previousPairedIP, previousApps
		pairedDevice.Unlock()
	})
}

func setupWebAccessTest(t *testing.T) string {
	t.Helper()
	previousTunnel, previousLAN := getServerURLs()
	setServerURLs("https://crossboard.example", previousLAN)
	stopWebAccessMode()
	code, err := startWebAccessMode()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		stopWebAccessMode()
		setServerURLs(previousTunnel, previousLAN)
	})
	return code
}

func browserAccessTestHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/web-access", webAccessHandler)
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	return authenticateRequests(mux)
}

func performPair(t *testing.T, code, ip string) (int, pairResponse) {
	t.Helper()
	request := httptest.NewRequest(http.MethodPost, "/pair", strings.NewReader(`{"code":"`+code+`","device_name":"Pixel 9","platform":"android"}`))
	request.RemoteAddr = ip + ":12345"
	request.Header.Set("Content-Type", "application/json; charset=utf-8")
	request.Header.Set("is_app", "true")
	request.Header.Set("X-Is-App", "true")
	request.Header.Set("Authorization", "Bearer stale-token")
	response := httptest.NewRecorder()
	pairHandler(response, request)
	result := pairResponse{}
	if response.Code == http.StatusOK {
		if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
			t.Fatalf("decode pair response: %v", err)
		}
	}
	return response.Code, result
}

func TestCloudflaredBrowserAccessAllowsMultipleIsolatedSessions(t *testing.T) {
	setupPairingAuthTest(t)
	webCode := setupWebAccessTest(t)
	appCode, err := startPairingMode()
	if err != nil {
		t.Fatal(err)
	}
	pairingStatusBefore, _ := pairingStatus()
	if pairingStatusBefore != appCode {
		t.Fatal("starting browser access changed the app pairing code")
	}
	status, appPair := performPair(t, appCode, "192.0.2.61")
	if status != http.StatusOK {
		t.Fatalf("app pairing status = %d, want 200", status)
	}

	handler := browserAccessTestHandler()
	cloudflaredRequest := func(method, path string) *http.Request {
		request := httptest.NewRequest(method, "https://crossboard.example"+path, nil)
		request.RemoteAddr = "127.0.0.1:45678"
		return request
	}

	page := httptest.NewRecorder()
	handler.ServeHTTP(page, cloudflaredRequest(http.MethodGet, "/"))
	if page.Code != http.StatusNoContent {
		t.Fatalf("Cloudflared page status = %d, want 204", page.Code)
	}

	var browserCookies []*http.Cookie
	for index := 0; index < 2; index++ {
		request := cloudflaredRequest(http.MethodPost, "/web-access")
		request.Header.Set("X-CrossBoard-Pairing-Code", webCode)
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != http.StatusNoContent {
			t.Fatalf("browser %d code exchange status = %d, want 204; body = %s", index, response.Code, response.Body.String())
		}
		cookies := response.Result().Cookies()
		if len(cookies) != 1 || cookies[0].Name != webAccessCookieName || !cookies[0].HttpOnly || !cookies[0].Secure {
			t.Fatalf("browser %d session cookie = %+v", index, cookies)
		}
		browserCookies = append(browserCookies, cookies[0])
	}
	if browserCookies[0].Value == browserCookies[1].Value {
		t.Fatal("separate browser clients received the same session token")
	}

	for index, cookie := range browserCookies {
		request := cloudflaredRequest(http.MethodGet, "/clipboard")
		request.AddCookie(cookie)
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != http.StatusNoContent {
			t.Errorf("browser %d clipboard request status = %d, want 204", index, response.Code)
		}

		request = cloudflaredRequest(http.MethodGet, "/clipboard")
		request.AddCookie(cookie)
		request.Header.Set("Origin", "https://another-tunnel.example")
		response = httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != http.StatusUnauthorized {
			t.Errorf("browser %d cross-origin clipboard request status = %d, want 401", index, response.Code)
		}

		request = cloudflaredRequest(http.MethodGet, "/settings")
		request.AddCookie(cookie)
		response = httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != http.StatusForbidden {
			t.Errorf("browser %d settings request status = %d, want 403", index, response.Code)
		}

		request = cloudflaredRequest(http.MethodGet, "/help")
		request.AddCookie(cookie)
		response = httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != http.StatusNoContent {
			t.Errorf("browser %d help request status = %d, want 204", index, response.Code)
		}
	}

	appRequest := cloudflaredRequest(http.MethodGet, "/health")
	appRequest.Header.Set("Authorization", "Bearer "+appPair.Token)
	appRequest.Header.Set("is_app", "true")
	appRequest.Header.Set("X-Is-App", "true")
	appResponse := httptest.NewRecorder()
	handler.ServeHTTP(appResponse, appRequest)
	if appResponse.Code != http.StatusNoContent {
		t.Fatalf("app JWT request status = %d, want 204", appResponse.Code)
	}
	pairingStatusAfter, _ := pairingStatus()
	if pairingStatusAfter != "" {
		t.Fatalf("browser sessions changed app pairing state; pending code = %q", pairingStatusAfter)
	}
}

func TestCloudflaredBrowserAccessRequiresTunnelModeAndLimitsRoutes(t *testing.T) {
	code := setupWebAccessTest(t)
	handler := browserAccessTestHandler()

	request := httptest.NewRequest(http.MethodPost, "https://crossboard.example/web-access", nil)
	request.RemoteAddr = "192.168.1.40:45678"
	request.Header.Set("X-CrossBoard-Pairing-Code", code)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("non-loopback code exchange status = %d, want 401", response.Code)
	}

	request = httptest.NewRequest(http.MethodPost, "http://192.168.1.40/web-access", nil)
	request.RemoteAddr = "127.0.0.1:45678"
	request.Header.Set("X-CrossBoard-Pairing-Code", code)
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("non-tunnel code exchange status = %d, want 401", response.Code)
	}

	request = httptest.NewRequest(http.MethodGet, "https://crossboard.example/clipboard", nil)
	request.RemoteAddr = "127.0.0.1:45678"
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("clipboard without browser session status = %d, want 401", response.Code)
	}

	request = httptest.NewRequest(http.MethodPost, "https://crossboard.example/web-access", nil)
	request.RemoteAddr = "127.0.0.1:45678"
	request.Header.Set("X-CrossBoard-Pairing-Code", "00000000")
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("invalid code status = %d, want 401", response.Code)
	}

	request = httptest.NewRequest(http.MethodPost, "https://crossboard.example/web-access", nil)
	request.RemoteAddr = "127.0.0.1:45678"
	request.Header.Set("X-CrossBoard-Pairing-Code", code)
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusNoContent {
		t.Fatalf("valid code status = %d, want 204", response.Code)
	}
	cookies := response.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatalf("valid code response cookies = %v, want one", cookies)
	}

	stopWebAccessMode()
	request = httptest.NewRequest(http.MethodGet, "https://crossboard.example/clipboard", nil)
	request.RemoteAddr = "127.0.0.1:45678"
	request.AddCookie(cookies[0])
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("clipboard request after disabling browser access status = %d, want 401", response.Code)
	}

	request = httptest.NewRequest(http.MethodGet, "https://crossboard.example/", nil)
	request.RemoteAddr = "127.0.0.1:45678"
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("page request after disabling browser access status = %d, want 401", response.Code)
	}
}

func TestRootShowsLocalPairingGuidanceAndCloudflaredWebAppSeparately(t *testing.T) {
	previousTunnel, previousLAN := getServerURLs()
	setServerURLs("", "")
	t.Cleanup(func() { setServerURLs(previousTunnel, previousLAN) })

	handler := authenticateRequests(http.HandlerFunc(root))
	request := httptest.NewRequest(http.MethodGet, "http://192.168.1.10:5050/", nil)
	request.RemoteAddr = "192.168.1.20:45678"
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("local root status = %d, want 200", response.Code)
	}
	for _, want := range []string{"scan the QR code shown in the server terminal", "https://github.com/Akash23q2/crossboard_app"} {
		if !strings.Contains(response.Body.String(), want) {
			t.Errorf("local landing page is missing %q", want)
		}
	}

	request = httptest.NewRequest(http.MethodGet, "http://192.168.1.10:5050/health", nil)
	request.RemoteAddr = "192.168.1.20:45678"
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("local health request without app auth status = %d, want 401", response.Code)
	}

	setupWebAccessTest(t)
	request = httptest.NewRequest(http.MethodGet, "https://crossboard.example/", nil)
	request.RemoteAddr = "127.0.0.1:45678"
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `id="webAccessGate"`) {
		t.Fatalf("Cloudflared root should show the code-gated web app; status = %d", response.Code)
	}
	if strings.Contains(response.Body.String(), "Get the CrossBoard Android app") {
		t.Fatal("Cloudflared root should not show the local pairing landing page")
	}
}

func TestPairHandlerIssuesVersionedJWTAndRePairRevokesPreviousToken(t *testing.T) {
	setupPairingAuthTest(t)
	firstCode, err := startPairingMode()
	if err != nil {
		t.Fatal(err)
	}
	status, first := performPair(t, firstCode, "192.0.2.10")
	if status != http.StatusOK {
		t.Fatalf("first pair status = %d, want 200", status)
	}
	if first.Status != "ok" || first.TokenType != "Bearer" || first.Version != 1 || !strings.HasPrefix(first.PairID, "pair_") {
		t.Fatalf("first pair response = %+v", first)
	}
	if err := verifyPairToken(first.Token); err != nil {
		t.Fatalf("new token rejected: %v", err)
	}

	parts := strings.Split(first.Token, ".")
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		t.Fatal(err)
	}
	var claims jwtClaims
	if err := json.Unmarshal(payload, &claims); err != nil {
		t.Fatal(err)
	}
	if claims.PairID != first.PairID || claims.Ver != first.Version || claims.Issued == 0 {
		t.Fatalf("JWT claims = %+v, response = %+v", claims, first)
	}
	var claimFields map[string]json.RawMessage
	if err := json.Unmarshal(payload, &claimFields); err != nil {
		t.Fatal(err)
	}
	if _, hasExpiry := claimFields["exp"]; hasExpiry {
		t.Fatal("paired JWT unexpectedly contains an expiration claim")
	}
	claims.Issued = time.Now().Add(-100 * 365 * 24 * time.Hour).Unix()
	pairingAuth.RLock()
	secret := append([]byte(nil), pairingAuth.secret...)
	pairingAuth.RUnlock()
	oldIssuedToken, err := signPairToken(secret, claims)
	if err != nil {
		t.Fatal(err)
	}
	if err := verifyPairToken(oldIssuedToken); err != nil {
		t.Fatalf("token with an old issued-at timestamp was rejected: %v", err)
	}

	secondCode, err := startPairingMode()
	if err != nil {
		t.Fatal(err)
	}
	status, second := performPair(t, secondCode, "192.0.2.11")
	if status != http.StatusOK {
		t.Fatalf("second pair status = %d, want 200", status)
	}
	if second.Version != 2 || second.PairID != first.PairID {
		t.Fatalf("second pair response = %+v, expected version 2 for the same pair", second)
	}
	if err := verifyPairToken(first.Token); err == nil {
		t.Fatal("previous version token remained valid after re-pairing")
	}
	if err := verifyPairToken(second.Token); err != nil {
		t.Fatalf("current token rejected: %v", err)
	}

	configState.RLock()
	authPath := filepath.Join(filepath.Dir(configState.path), "pair_auth.json")
	configState.RUnlock()
	info, err := os.Stat(authPath)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0600 {
		t.Fatalf("pairing state permissions = %o, want 600", info.Mode().Perm())
	}
}

func TestPairHandlerRejectsInactiveExpiredAndInvalidCodes(t *testing.T) {
	t.Run("inactive", func(t *testing.T) {
		setupPairingAuthTest(t)
		status, _ := performPair(t, "12345678", "192.0.2.20")
		if status != http.StatusForbidden {
			t.Fatalf("inactive pairing status = %d, want 403", status)
		}
	})
	t.Run("invalid", func(t *testing.T) {
		setupPairingAuthTest(t)
		if _, err := startPairingMode(); err != nil {
			t.Fatal(err)
		}
		for attempt := 1; attempt <= maxPairingAttempts; attempt++ {
			status, _ := performPair(t, "00000000", "192.0.2.21")
			want := http.StatusUnauthorized
			if attempt == maxPairingAttempts {
				want = http.StatusTooManyRequests
			}
			if status != want {
				t.Fatalf("attempt %d status = %d, want %d", attempt, status, want)
			}
		}
	})
	t.Run("expired", func(t *testing.T) {
		setupPairingAuthTest(t)
		code, err := startPairingMode()
		if err != nil {
			t.Fatal(err)
		}
		pairingAuth.Lock()
		pairingAuth.pendingUntil = time.Now().Add(-time.Second)
		pairingAuth.Unlock()
		status, _ := performPair(t, code, "192.0.2.22")
		if status != http.StatusUnauthorized {
			t.Fatalf("expired pairing status = %d, want 401", status)
		}
	})
}

func TestAuthenticatedRequestsRequireBearerAndAppMarkers(t *testing.T) {
	setupPairingAuthTest(t)
	code, err := startPairingMode()
	if err != nil {
		t.Fatal(err)
	}
	status, paired := performPair(t, code, "192.0.2.30")
	if status != http.StatusOK {
		t.Fatalf("pair status = %d", status)
	}
	tokenParts := strings.Split(paired.Token, ".")
	signature := []byte(tokenParts[2])
	signature[0] = 'A'
	if signature[0] == tokenParts[2][0] {
		signature[0] = 'B'
	}
	tamperedToken := strings.Join([]string{tokenParts[0], tokenParts[1], string(signature)}, ".")
	handler := authenticateRequests(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))

	tests := []struct {
		name        string
		auth        string
		query       string
		isApp       string
		xIsApp      string
		wantStatus  int
		wantErrorID string
	}{
		{name: "missing token", isApp: "true", xIsApp: "true", wantStatus: http.StatusUnauthorized, wantErrorID: "token_version_mismatch"},
		{name: "query token is ignored", query: "?token=" + paired.Token, isApp: "true", xIsApp: "true", wantStatus: http.StatusUnauthorized, wantErrorID: "token_version_mismatch"},
		{name: "invalid signature", auth: "Bearer " + tamperedToken, isApp: "true", xIsApp: "true", wantStatus: http.StatusUnauthorized, wantErrorID: "token_version_mismatch"},
		{name: "missing app marker", auth: "Bearer " + paired.Token, isApp: "true", wantStatus: http.StatusUnauthorized, wantErrorID: "token_version_mismatch"},
		{name: "valid token", auth: "Bearer " + paired.Token, isApp: "true", xIsApp: "true", wantStatus: http.StatusNoContent},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodGet, "/health"+test.query, nil)
			request.Header.Set("Authorization", test.auth)
			if test.isApp != "" {
				request.Header.Set("is_app", test.isApp)
			}
			if test.xIsApp != "" {
				request.Header.Set("X-Is-App", test.xIsApp)
			}
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if response.Code != test.wantStatus {
				t.Fatalf("status = %d, want %d; body = %s", response.Code, test.wantStatus, response.Body.String())
			}
			if test.wantErrorID != "" {
				var body map[string]string
				if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
					t.Fatal(err)
				}
				if body["error"] != test.wantErrorID {
					t.Fatalf("error = %q, want %q", body["error"], test.wantErrorID)
				}
			}
		})
	}
}

func TestLocalDesktopRoutesUseLocalGuardInsteadOfPairingJWT(t *testing.T) {
	handler := authenticateRequests(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	for _, path := range []string{
		"/apps-manager",
		"/apps-manager/open",
		"/apps-manager/launch",
		"/apps-manager/stop",
		"/apps-manager/refresh-apps",
		"/apps-manager/exit",
		"/api/device-apps-view",
		"/api/scrcpy-status",
		"/settings",
		"/api/config",
		"/help",
		"/logs",
		"/api/logs",
	} {
		request := httptest.NewRequest(http.MethodGet, path, nil)
		request.RemoteAddr = "127.0.0.1:45678"
		request.Host = "127.0.0.1:5050"
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != http.StatusNoContent {
			t.Errorf("%s local status = %d, want %d", path, response.Code, http.StatusNoContent)
		}

		request = httptest.NewRequest(http.MethodGet, path, nil)
		request.RemoteAddr = "192.168.1.40:45678"
		request.Host = "192.168.1.40:5050"
		response = httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != http.StatusForbidden {
			t.Errorf("%s remote status = %d, want %d", path, response.Code, http.StatusForbidden)
		}
	}
}

func TestLocalSettingsHelpAndLogsPagesLoadWithoutPairingJWT(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/settings", settingsPage)
	mux.HandleFunc("/api/config", appConfigHandler)
	mux.HandleFunc("/help", helpPage)
	mux.HandleFunc("/logs", logsPage)
	mux.HandleFunc("/api/logs", getAppLogs)
	handler := authenticateRequests(mux)

	for _, path := range []string{"/settings", "/api/config", "/help", "/logs", "/api/logs"} {
		request := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:5050"+path, nil)
		request.RemoteAddr = "127.0.0.1:45678"
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != http.StatusOK {
			t.Errorf("%s local status = %d, want %d; body = %s", path, response.Code, http.StatusOK, response.Body.String())
		}
	}
}

func TestPairAuthStateReloadKeepsCurrentTokenValid(t *testing.T) {
	setupPairingAuthTest(t)
	code, err := startPairingMode()
	if err != nil {
		t.Fatal(err)
	}
	status, paired := performPair(t, code, "192.0.2.40")
	if status != http.StatusOK {
		t.Fatalf("pair status = %d", status)
	}
	if err := loadPairingAuthState(); err != nil {
		t.Fatalf("reload pairing state: %v", err)
	}
	if err := verifyPairToken(paired.Token); err != nil {
		t.Fatalf("token rejected after reload: %v", err)
	}
}

func TestAuthenticatedPrivateRequestRefreshesPairedDeviceIP(t *testing.T) {
	setupPairingAuthTest(t)
	code, err := startPairingMode()
	if err != nil {
		t.Fatal(err)
	}
	status, paired := performPair(t, code, "192.0.2.40")
	if status != http.StatusOK {
		t.Fatalf("pair status = %d", status)
	}
	handler := authenticateRequests(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))

	request := httptest.NewRequest(http.MethodGet, "/health", nil)
	request.RemoteAddr = "192.168.1.77:45678"
	request.Header.Set("Authorization", "Bearer "+paired.Token)
	request.Header.Set("is_app", "true")
	request.Header.Set("X-Is-App", "true")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusNoContent {
		t.Fatalf("authenticated request status = %d, want %d", response.Code, http.StatusNoContent)
	}
	pairingAuth.RLock()
	gotIP := pairingAuth.deviceIP
	pairingAuth.RUnlock()
	if gotIP != "192.168.1.77" {
		t.Fatalf("paired device IP = %q, want refreshed IP", gotIP)
	}

	if err := loadPairingAuthState(); err != nil {
		t.Fatalf("reload pairing state: %v", err)
	}
	pairingAuth.RLock()
	gotIP = pairingAuth.deviceIP
	pairingAuth.RUnlock()
	if gotIP != "192.168.1.77" {
		t.Fatalf("persisted paired device IP = %q, want refreshed IP", gotIP)
	}
}

func TestAuthenticatedPublicRequestDoesNotReplacePrivateDeviceIP(t *testing.T) {
	setupPairingAuthTest(t)
	code, err := startPairingMode()
	if err != nil {
		t.Fatal(err)
	}
	status, paired := performPair(t, code, "192.168.1.77")
	if status != http.StatusOK {
		t.Fatalf("pair status = %d", status)
	}
	handler := authenticateRequests(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))

	request := httptest.NewRequest(http.MethodGet, "/health", nil)
	request.RemoteAddr = "198.51.100.20:45678"
	request.Header.Set("Authorization", "Bearer "+paired.Token)
	request.Header.Set("is_app", "true")
	request.Header.Set("X-Is-App", "true")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusNoContent {
		t.Fatalf("authenticated request status = %d, want %d", response.Code, http.StatusNoContent)
	}
	pairingAuth.RLock()
	defer pairingAuth.RUnlock()
	if pairingAuth.deviceIP != "192.168.1.77" {
		t.Fatalf("public request changed paired device IP to %q", pairingAuth.deviceIP)
	}
}

func TestRevokedTokenCannotRefreshPairedDeviceIP(t *testing.T) {
	setupPairingAuthTest(t)
	code, err := startPairingMode()
	if err != nil {
		t.Fatal(err)
	}
	status, paired := performPair(t, code, "192.168.1.77")
	if status != http.StatusOK {
		t.Fatalf("pair status = %d", status)
	}
	nextCode, err := startPairingMode()
	if err != nil {
		t.Fatal(err)
	}
	if status, _ := performPair(t, nextCode, "192.168.1.77"); status != http.StatusOK {
		t.Fatalf("re-pair status = %d", status)
	}

	handler := authenticateRequests(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	request := httptest.NewRequest(http.MethodGet, "/health", nil)
	request.RemoteAddr = "192.168.1.88:45678"
	request.Header.Set("Authorization", "Bearer "+paired.Token)
	request.Header.Set("is_app", "true")
	request.Header.Set("X-Is-App", "true")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("revoked token status = %d, want %d", response.Code, http.StatusUnauthorized)
	}
	pairingAuth.RLock()
	defer pairingAuth.RUnlock()
	if pairingAuth.deviceIP != "192.168.1.77" {
		t.Fatalf("revoked token changed paired device IP to %q", pairingAuth.deviceIP)
	}
}
