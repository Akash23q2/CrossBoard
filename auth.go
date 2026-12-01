package main

import (
	"bytes"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	pairingCodeLifetime   = 5 * time.Minute
	pairingAttemptWindow  = time.Minute
	maxPairingAttempts    = 5
	maxPairRequestBytes   = 16 << 10
	maxPairDeviceNameSize = 128
	maxPairPlatformSize   = 32
	pairStateMaxBytes     = 4096
	webAccessCookieName   = "crossboard_web_session"
)

type pairingPersistentState struct {
	Secret         string `json:"secret"`
	PairID         string `json:"pair_id"`
	CurrentVersion int64  `json:"current_version"`
	DeviceIP       string `json:"device_ip,omitempty"`
	DevicePort     int    `json:"device_port,omitempty"`
	DeviceName     string `json:"device_name,omitempty"`
	Platform       string `json:"platform,omitempty"`
}

type jwtClaims struct {
	PairID string `json:"pair_id"`
	Ver    int64  `json:"ver"`
	Issued int64  `json:"iat"`
}

type pairRequest struct {
	Code       string `json:"code"`
	DeviceName string `json:"device_name"`
	Platform   string `json:"platform"`
}

type deviceIdentity struct {
	IP   string `json:"device_ip"`
	Port int    `json:"device_port"`
}

type pairResponse struct {
	Status    string `json:"status"`
	Token     string `json:"token"`
	TokenType string `json:"token_type"`
	Version   int64  `json:"ver"`
	PairID    string `json:"pair_id"`
	Message   string `json:"message"`
}

var pairingAuth = struct {
	sync.RWMutex
	secret         []byte
	pairID         string
	currentVersion int64
	deviceIP       string
	devicePort     int
	deviceName     string
	platform       string
	pendingCode    string
	pendingUntil   time.Time
	path           string
	loaded         bool
	attempts       map[string][]time.Time
}{attempts: make(map[string][]time.Time)}

var webAccessAuth = struct {
	sync.Mutex
	enabled  bool
	code     string
	sessions map[string]struct{}
	attempts map[string][]time.Time
}{sessions: make(map[string]struct{}), attempts: make(map[string][]time.Time)}

func startWebAccessMode() (string, error) {
	number, err := rand.Int(rand.Reader, bigIntRange)
	if err != nil {
		return "", fmt.Errorf("generate browser access code: %w", err)
	}
	code := fmt.Sprintf("%08d", number.Int64()+10000000)
	webAccessAuth.Lock()
	webAccessAuth.enabled = true
	webAccessAuth.code = code
	webAccessAuth.sessions = make(map[string]struct{})
	webAccessAuth.attempts = make(map[string][]time.Time)
	webAccessAuth.Unlock()
	return code, nil
}

func stopWebAccessMode() {
	webAccessAuth.Lock()
	webAccessAuth.enabled = false
	webAccessAuth.code = ""
	webAccessAuth.sessions = make(map[string]struct{})
	webAccessAuth.attempts = make(map[string][]time.Time)
	webAccessAuth.Unlock()
}

func webAccessEnabled() bool {
	webAccessAuth.Lock()
	defer webAccessAuth.Unlock()
	return webAccessAuth.enabled
}

func hasWebAccessSession(r *http.Request) bool {
	cookie, err := r.Cookie(webAccessCookieName)
	if err != nil || cookie.Value == "" {
		return false
	}
	webAccessAuth.Lock()
	defer webAccessAuth.Unlock()
	if !webAccessAuth.enabled {
		return false
	}
	_, ok := webAccessAuth.sessions[cookie.Value]
	return ok
}

func webAccessHandler(w http.ResponseWriter, r *http.Request) {
	if !isCloudflaredRequest(r) || isAppRequest(r) {
		http.NotFound(w, r)
		return
	}
	switch r.Method {
	case http.MethodGet:
		if !hasWebAccessSession(r) {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	case http.MethodPost:
		issueWebAccessSession(w, r)
	default:
		w.Header().Set("Allow", "GET, POST")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func issueWebAccessSession(w http.ResponseWriter, r *http.Request) {
	ip, err := webAccessClientIP(r)
	if err != nil {
		writePairError(w, http.StatusBadRequest, "invalid_client", "could not determine client IP")
		return
	}

	webAccessAuth.Lock()
	defer webAccessAuth.Unlock()
	if !webAccessAuth.enabled || webAccessAuth.code == "" {
		writePairError(w, http.StatusForbidden, "web_access_inactive", "Cloudflared browser access is not active")
		return
	}
	now := time.Now()
	attempts := webAccessAuth.attempts[ip]
	cutoff := now.Add(-pairingAttemptWindow)
	recent := attempts[:0]
	for _, attempt := range attempts {
		if attempt.After(cutoff) {
			recent = append(recent, attempt)
		}
	}
	webAccessAuth.attempts[ip] = recent
	if len(recent) >= maxPairingAttempts {
		writePairError(w, http.StatusTooManyRequests, "rate_limited", "too many browser access attempts, try again later")
		return
	}
	code := strings.TrimSpace(r.Header.Get("X-CrossBoard-Pairing-Code"))
	if subtle.ConstantTimeCompare([]byte(code), []byte(webAccessAuth.code)) != 1 {
		if len(webAccessAuth.attempts) >= 1024 {
			for key, attempts := range webAccessAuth.attempts {
				if len(attempts) == 0 || !attempts[len(attempts)-1].After(cutoff) {
					delete(webAccessAuth.attempts, key)
				}
			}
		}
		webAccessAuth.attempts[ip] = append(webAccessAuth.attempts[ip], now)
		writePairError(w, http.StatusUnauthorized, "invalid_web_access_code", "invalid browser access code")
		return
	}
	sessionBytes := make([]byte, 32)
	if _, err := rand.Read(sessionBytes); err != nil {
		writePairError(w, http.StatusInternalServerError, "server_error", "could not create browser session")
		return
	}
	session := base64.RawURLEncoding.EncodeToString(sessionBytes)
	webAccessAuth.sessions[session] = struct{}{}
	delete(webAccessAuth.attempts, ip)
	http.SetCookie(w, &http.Cookie{
		Name:     webAccessCookieName,
		Value:    session,
		Path:     "/",
		HttpOnly: true,
		Secure:   true,
		SameSite: http.SameSiteStrictMode,
	})
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusNoContent)
}

func webAccessClientIP(r *http.Request) (string, error) {
	if forwardedIP := net.ParseIP(strings.TrimSpace(r.Header.Get("CF-Connecting-IP"))); forwardedIP != nil {
		return forwardedIP.String(), nil
	}
	return requestIP(r)
}

func isCloudflaredRequest(r *http.Request) bool {
	tunnel, _ := getServerURLs()
	tunnelURL, err := url.Parse(tunnel)
	if err != nil || tunnelURL.Scheme != "https" || tunnelURL.Hostname() == "" {
		return false
	}
	remoteIP, err := requestIP(r)
	if err != nil || !net.ParseIP(remoteIP).IsLoopback() {
		return false
	}
	host := r.Host
	if requestHost, _, err := net.SplitHostPort(host); err == nil {
		host = requestHost
	}
	host = strings.Trim(strings.TrimSpace(host), "[]")
	return strings.EqualFold(host, tunnelURL.Hostname())
}

func isLocalNetworkRequest(r *http.Request) bool {
	ip, err := requestIP(r)
	if err != nil {
		return false
	}
	address := net.ParseIP(ip)
	return address != nil && (address.IsLoopback() || address.IsPrivate() || address.IsLinkLocalUnicast())
}

func isWebAccessRoute(r *http.Request) bool {
	if !isCloudflaredRequest(r) || isAppRequest(r) {
		return false
	}
	switch {
	case r.URL.Path == "/" && r.Method == http.MethodGet:
		return webAccessEnabled()
	case r.URL.Path == "/web-access" && (r.Method == http.MethodGet || r.Method == http.MethodPost):
		return webAccessEnabled() && isSameOriginWebRequest(r)
	case (r.URL.Path == "/health" || r.URL.Path == "/clipboard" ||
		r.URL.Path == "/clipboard/send" || r.URL.Path == "/ws" || r.URL.Path == "/help" ||
		r.URL.Path == "/listfiles") && r.Method == http.MethodGet:
		return hasWebAccessSession(r) && isSameOriginWebRequest(r)
	case r.URL.Path == "/uploadfile" && r.Method == http.MethodPost:
		return hasWebAccessSession(r) && isSameOriginWebRequest(r)
	case strings.HasPrefix(r.URL.Path, "/getfile/") && (r.Method == http.MethodGet || r.Method == http.MethodHead):
		return hasWebAccessSession(r) && isSameOriginWebRequest(r)
	default:
		return false
	}
}

func isSameOriginWebRequest(r *http.Request) bool {
	if origin := strings.TrimSpace(r.Header.Get("Origin")); origin != "" {
		parsedOrigin, err := url.Parse(origin)
		if err != nil || parsedOrigin.Scheme != "https" || parsedOrigin.User != nil ||
			parsedOrigin.Path != "" || parsedOrigin.RawQuery != "" || parsedOrigin.Fragment != "" {
			return false
		}
		originPort := parsedOrigin.Port()
		if originPort != "" && originPort != "443" {
			return false
		}
		tunnel, _ := getServerURLs()
		tunnelURL, err := url.Parse(tunnel)
		return err == nil && strings.EqualFold(parsedOrigin.Hostname(), tunnelURL.Hostname())
	}
	fetchSite := strings.TrimSpace(r.Header.Get("Sec-Fetch-Site"))
	return fetchSite == "" || strings.EqualFold(fetchSite, "same-origin")
}

func loadPairingAuthState() error {
	configState.RLock()
	configPath := configState.path
	configState.RUnlock()
	if configPath == "" {
		return fmt.Errorf("configuration path is not initialized")
	}
	path := filepath.Join(filepath.Dir(configPath), "pair_auth.json")
	content, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("read pairing state %s: %w", path, err)
	}
	missing := os.IsNotExist(err)
	state := pairingPersistentState{}
	if missing {
		state.Secret, err = createSigningSecret()
		if err != nil {
			return err
		}
		state.PairID, err = createPairID()
		if err != nil {
			return err
		}
	} else {
		if len(content) > pairStateMaxBytes {
			return fmt.Errorf("pairing state %s exceeds %d bytes", path, pairStateMaxBytes)
		}
		decoder := json.NewDecoder(bytes.NewReader(content))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&state); err != nil {
			return fmt.Errorf("decode pairing state %s: %w", path, err)
		}
		if err := decoder.Decode(new(any)); err != io.EOF {
			return fmt.Errorf("decode pairing state %s: unexpected trailing data", path)
		}
	}
	secret, err := base64.RawStdEncoding.DecodeString(state.Secret)
	if err != nil || len(secret) != sha256.Size {
		return fmt.Errorf("pairing state %s contains an invalid signing key", path)
	}
	if !strings.HasPrefix(state.PairID, "pair_") || len(state.PairID) != len("pair_")+16 {
		return fmt.Errorf("pairing state %s contains an invalid pair ID", path)
	}
	if state.CurrentVersion < 0 {
		return fmt.Errorf("pairing state %s contains a negative version", path)
	}
	if state.DeviceIP != "" && !validPairIP(state.DeviceIP) {
		return fmt.Errorf("pairing state %s contains an invalid device IP", path)
	}
	if state.DevicePort < 0 || state.DevicePort > 65535 {
		return fmt.Errorf("pairing state %s contains an invalid device port", path)
	}
	if state.DevicePort == 0 {
		state.DevicePort = currentAppConfig().DevicePort
	}

	pairingAuth.Lock()
	pairingAuth.secret = secret
	pairingAuth.pairID = state.PairID
	pairingAuth.currentVersion = state.CurrentVersion
	pairingAuth.deviceIP = state.DeviceIP
	pairingAuth.devicePort = state.DevicePort
	pairingAuth.deviceName = state.DeviceName
	pairingAuth.platform = state.Platform
	pairingAuth.pendingCode = ""
	pairingAuth.pendingUntil = time.Time{}
	pairingAuth.path = path
	pairingAuth.loaded = true
	pairingAuth.attempts = make(map[string][]time.Time)
	if missing {
		err = savePairingAuthStateLocked(pairingPersistentState{
			Secret:         state.Secret,
			PairID:         state.PairID,
			CurrentVersion: state.CurrentVersion,
		})
	}
	pairingAuth.Unlock()
	if err != nil {
		return err
	}

	pairedDevice.Lock()
	pairedDevice.ip = state.DeviceIP
	pairedDevice.Unlock()
	return nil
}

func createSigningSecret() (string, error) {
	secret := make([]byte, sha256.Size)
	if _, err := rand.Read(secret); err != nil {
		return "", fmt.Errorf("generate JWT signing key: %w", err)
	}
	return base64.RawStdEncoding.EncodeToString(secret), nil
}

func createPairID() (string, error) {
	random := make([]byte, 8)
	if _, err := rand.Read(random); err != nil {
		return "", fmt.Errorf("generate pair ID: %w", err)
	}
	return "pair_" + hex.EncodeToString(random), nil
}

func savePairingAuthStateLocked(state pairingPersistentState) error {
	content, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return fmt.Errorf("encode pairing state: %w", err)
	}
	directory := filepath.Dir(pairingAuth.path)
	if err := os.MkdirAll(directory, 0700); err != nil {
		return fmt.Errorf("create pairing state directory: %w", err)
	}
	temp, err := os.CreateTemp(directory, ".pair-auth-*.json")
	if err != nil {
		return fmt.Errorf("create temporary pairing state: %w", err)
	}
	tempPath := temp.Name()
	defer os.Remove(tempPath)
	if err := temp.Chmod(0600); err != nil {
		temp.Close()
		return fmt.Errorf("secure temporary pairing state: %w", err)
	}
	if _, err := temp.Write(content); err != nil {
		temp.Close()
		return fmt.Errorf("write pairing state: %w", err)
	}
	if err := temp.Sync(); err != nil {
		temp.Close()
		return fmt.Errorf("sync pairing state: %w", err)
	}
	if err := temp.Close(); err != nil {
		return fmt.Errorf("close pairing state: %w", err)
	}
	if err := replaceConfigFile(tempPath, pairingAuth.path); err != nil {
		return fmt.Errorf("replace pairing state: %w", err)
	}
	return nil
}

func startPairingMode() (string, error) {
	number, err := rand.Int(rand.Reader, bigIntRange)
	if err != nil {
		return "", fmt.Errorf("generate pairing code: %w", err)
	}
	code := fmt.Sprintf("%08d", number.Int64()+10000000)
	pairingAuth.Lock()
	defer pairingAuth.Unlock()
	if !pairingAuth.loaded {
		return "", fmt.Errorf("pairing authentication is not initialized")
	}
	pairingAuth.pendingCode = code
	pairingAuth.pendingUntil = time.Now().Add(pairingCodeLifetime)
	pairedDevice.Lock()
	pairedDevice.code = code
	pairedDevice.Unlock()
	return code, nil
}

var bigIntRange = big.NewInt(90000000)

func pairHandler(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/pair" {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writePairError(w, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed")
		return
	}
	if !isAppRequest(r) {
		writePairError(w, http.StatusBadRequest, "invalid_client", "is_app and X-Is-App headers are required")
		return
	}
	if mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mediaType != "application/json" {
		writePairError(w, http.StatusUnsupportedMediaType, "invalid_content_type", "Content-Type must be application/json")
		return
	}
	var body pairRequest
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxPairRequestBytes))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&body); err != nil {
		writePairError(w, http.StatusBadRequest, "invalid_request", "invalid pairing request")
		return
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		writePairError(w, http.StatusBadRequest, "invalid_request", "request must contain one JSON object")
		return
	}
	body.Code = strings.TrimSpace(body.Code)
	body.DeviceName = strings.TrimSpace(body.DeviceName)
	body.Platform = strings.TrimSpace(body.Platform)
	if !validPairingCode(body.Code) || len(body.DeviceName) > maxPairDeviceNameSize || len(body.Platform) > maxPairPlatformSize {
		writePairError(w, http.StatusBadRequest, "invalid_request", "code, device_name, or platform is invalid")
		return
	}
	ip, err := requestIP(r)
	if err != nil {
		writePairError(w, http.StatusBadRequest, "invalid_client", "could not determine client IP")
		return
	}

	pairingAuth.Lock()
	defer pairingAuth.Unlock()
	if !pairingAuth.loaded {
		writePairError(w, http.StatusInternalServerError, "server_error", "pairing authentication is unavailable")
		return
	}
	if tooManyPairingAttemptsLocked(ip, time.Now()) {
		writePairError(w, http.StatusTooManyRequests, "rate_limited", "too many pairing attempts, try again later")
		return
	}
	if pairingAuth.pendingCode == "" {
		writePairError(w, http.StatusForbidden, "pairing_inactive", "pairing mode is not active on server")
		return
	}
	if time.Now().After(pairingAuth.pendingUntil) {
		pairingAuth.pendingCode = ""
		pairingAuth.pendingUntil = time.Time{}
		writePairError(w, http.StatusUnauthorized, "pairing_code_expired", "pairing code expired")
		return
	}
	if subtle.ConstantTimeCompare([]byte(body.Code), []byte(pairingAuth.pendingCode)) != 1 {
		recordPairingAttemptLocked(ip, time.Now())
		if len(pairingAuth.attempts[ip]) >= maxPairingAttempts {
			writePairError(w, http.StatusTooManyRequests, "rate_limited", "too many pairing attempts, try again later")
			return
		}
		writePairError(w, http.StatusUnauthorized, "invalid_pairing_code", "invalid pairing code")
		return
	}
	if pairingAuth.currentVersion == int64(^uint64(0)>>1) {
		writePairError(w, http.StatusInternalServerError, "server_error", "pair version limit reached")
		return
	}

	version := pairingAuth.currentVersion + 1
	token, err := signPairToken(pairingAuth.secret, jwtClaims{
		PairID: pairingAuth.pairID,
		Ver:    version,
		Issued: time.Now().Unix(),
	})
	if err != nil {
		writePairError(w, http.StatusInternalServerError, "server_error", "could not issue pairing token")
		return
	}
	state := pairingPersistentState{
		Secret:         base64.RawStdEncoding.EncodeToString(pairingAuth.secret),
		PairID:         pairingAuth.pairID,
		CurrentVersion: version,
		DeviceIP:       ip,
		DevicePort:     currentAppConfig().DevicePort,
		DeviceName:     body.DeviceName,
		Platform:       body.Platform,
	}
	if err := savePairingAuthStateLocked(state); err != nil {
		appLogf("could not persist pairing version: %v", err)
		writePairError(w, http.StatusInternalServerError, "server_error", "could not save pairing")
		return
	}
	pairingAuth.currentVersion = version
	pairingAuth.deviceIP = ip
	pairingAuth.devicePort = state.DevicePort
	pairingAuth.deviceName = body.DeviceName
	pairingAuth.platform = body.Platform
	pairingAuth.pendingCode = ""
	pairingAuth.pendingUntil = time.Time{}
	delete(pairingAuth.attempts, ip)

	pairedDevice.Lock()
	pairedDevice.ip = ip
	pairedDevice.code = ""
	pairedDevice.apps = nil
	pairedDevice.Unlock()
	if err := saveDeviceAppState(deviceAppState{PairedIP: ip, Apps: []deviceApp{}}); err != nil {
		appLogf("could not persist paired app cache state: %v", err)
	}

	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(pairResponse{
		Status:    "ok",
		Token:     token,
		TokenType: "Bearer",
		Version:   version,
		PairID:    pairingAuth.pairID,
		Message:   "Paired successfully",
	})
}

func isAppRequest(r *http.Request) bool {
	return strings.EqualFold(strings.TrimSpace(r.Header.Get("is_app")), "true") &&
		strings.EqualFold(strings.TrimSpace(r.Header.Get("X-Is-App")), "true")
}

func tooManyPairingAttemptsLocked(ip string, now time.Time) bool {
	attempts := pairingAuth.attempts[ip]
	cutoff := now.Add(-pairingAttemptWindow)
	recent := attempts[:0]
	for _, attempt := range attempts {
		if attempt.After(cutoff) {
			recent = append(recent, attempt)
		}
	}
	pairingAuth.attempts[ip] = recent
	return len(recent) >= maxPairingAttempts
}

func recordPairingAttemptLocked(ip string, now time.Time) {
	if len(pairingAuth.attempts) >= 1024 {
		for key, attempts := range pairingAuth.attempts {
			if len(attempts) == 0 || !attempts[len(attempts)-1].After(now.Add(-pairingAttemptWindow)) {
				delete(pairingAuth.attempts, key)
			}
		}
	}
	pairingAuth.attempts[ip] = append(pairingAuth.attempts[ip], now)
}

func writePairError(w http.ResponseWriter, status int, code, message string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{
		"status":  "error",
		"error":   code,
		"message": message,
	})
}

func signPairToken(secret []byte, claims jwtClaims) (string, error) {
	header, err := json.Marshal(map[string]string{"alg": "HS256", "typ": "JWT"})
	if err != nil {
		return "", err
	}
	payload, err := json.Marshal(claims)
	if err != nil {
		return "", err
	}
	unsigned := base64.RawURLEncoding.EncodeToString(header) + "." + base64.RawURLEncoding.EncodeToString(payload)
	mac := hmac.New(sha256.New, secret)
	if _, err := io.WriteString(mac, unsigned); err != nil {
		return "", err
	}
	signature := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	return unsigned + "." + signature, nil
}

func verifyPairToken(token string) error {
	_, err := verifyPairTokenClaims(token)
	return err
}

func currentPairToken() (string, jwtClaims, error) {
	pairingAuth.RLock()
	secret := append([]byte(nil), pairingAuth.secret...)
	claims := jwtClaims{
		PairID: pairingAuth.pairID,
		Ver:    pairingAuth.currentVersion,
		Issued: time.Now().Unix(),
	}
	loaded := pairingAuth.loaded
	pairingAuth.RUnlock()
	if !loaded || len(secret) != sha256.Size || claims.Ver < 1 {
		return "", jwtClaims{}, fmt.Errorf("no active device pairing")
	}
	token, err := signPairToken(secret, claims)
	if err != nil {
		return "", jwtClaims{}, fmt.Errorf("create device app refresh token: %w", err)
	}
	return token, claims, nil
}

func verifyPairTokenClaims(token string) (jwtClaims, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return jwtClaims{}, fmt.Errorf("invalid JWT structure")
	}
	headerJSON, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return jwtClaims{}, fmt.Errorf("invalid JWT header")
	}
	var header struct {
		Algorithm string `json:"alg"`
		Type      string `json:"typ"`
	}
	if err := json.Unmarshal(headerJSON, &header); err != nil || header.Algorithm != "HS256" || header.Type != "JWT" {
		return jwtClaims{}, fmt.Errorf("unsupported JWT header")
	}
	signature, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return jwtClaims{}, fmt.Errorf("invalid JWT signature encoding")
	}

	pairingAuth.RLock()
	secret := append([]byte(nil), pairingAuth.secret...)
	pairID := pairingAuth.pairID
	currentVersion := pairingAuth.currentVersion
	loaded := pairingAuth.loaded
	pairingAuth.RUnlock()
	if !loaded || len(secret) != sha256.Size {
		return jwtClaims{}, fmt.Errorf("pairing authentication unavailable")
	}
	mac := hmac.New(sha256.New, secret)
	_, _ = io.WriteString(mac, parts[0]+"."+parts[1])
	expected := mac.Sum(nil)
	if !hmac.Equal(signature, expected) {
		return jwtClaims{}, fmt.Errorf("invalid JWT signature")
	}

	payloadJSON, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return jwtClaims{}, fmt.Errorf("invalid JWT payload")
	}
	var claims jwtClaims
	if err := json.Unmarshal(payloadJSON, &claims); err != nil {
		return jwtClaims{}, fmt.Errorf("invalid JWT claims")
	}
	if claims.PairID != pairID || claims.Ver != currentVersion {
		return jwtClaims{}, fmt.Errorf("JWT pair version is revoked")
	}
	return claims, nil
}

func authenticateRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/pair" {
			next.ServeHTTP(w, r)
			return
		}
		if r.URL.Path == "/discover" {
			next.ServeHTTP(w, r)
			return
		}
		if r.URL.Path == "/" && r.Method == http.MethodGet && !isAppRequest(r) && !isCloudflaredRequest(r) && isLocalNetworkRequest(r) {
			next.ServeHTTP(w, r)
			return
		}
		if r.URL.Path == "/crossboard_icon.ico" || r.URL.Path == "/crossboard_icon.png" {
			next.ServeHTTP(w, r)
			return
		}
		if isLocalDesktopRoute(r) {
			if !isLocalRequest(r) {
				if r.URL.Path == "/help" && isWebAccessRoute(r) {
					next.ServeHTTP(w, r)
					return
				}
				http.Error(w, "available only from the CrossBoard computer", http.StatusForbidden)
				return
			}
			next.ServeHTTP(w, r)
			return
		}
		if isWebAccessRoute(r) {
			next.ServeHTTP(w, r)
			return
		}
		value := strings.TrimSpace(r.Header.Get("Authorization"))
		scheme, token, ok := strings.Cut(value, " ")
		if !ok || !strings.EqualFold(scheme, "Bearer") || strings.TrimSpace(token) == "" {
			writePairError(w, http.StatusUnauthorized, "token_version_mismatch", "Token version revoked. Please re-pair this device.")
			return
		}
		if !isAppRequest(r) {
			writePairError(w, http.StatusUnauthorized, "token_version_mismatch", "Token version revoked. Please re-pair this device.")
			return
		}
		claims, err := verifyPairTokenClaims(strings.TrimSpace(token))
		if err != nil {
			writePairError(w, http.StatusUnauthorized, "token_version_mismatch", "Token version revoked. Please re-pair this device.")
			return
		}
		if ip, err := requestIP(r); err == nil && isRFC1918IPv4(ip) {
			current, err := refreshAuthenticatedDeviceAddress(claims, ip, 0, "", "")
			if err != nil {
				appLogf("could not update authenticated device IP: %v", err)
				http.Error(w, "could not update paired device address", http.StatusInternalServerError)
				return
			}
			if !current {
				writePairError(w, http.StatusUnauthorized, "token_version_mismatch", "Token version revoked. Please re-pair this device.")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func isLocalDesktopRoute(r *http.Request) bool {
	switch r.URL.Path {
	case "/apps-manager",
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
		"/api/logs":
		return true
	default:
		return false
	}
}

func refreshAuthenticatedDeviceAddress(claims jwtClaims, ip string, port int, name, platform string) (bool, error) {
	if !isRFC1918IPv4(ip) {
		return true, nil
	}
	pairingAuth.Lock()
	defer pairingAuth.Unlock()
	if !pairingAuth.loaded || pairingAuth.pairID != claims.PairID || pairingAuth.currentVersion != claims.Ver {
		return false, nil
	}
	if port == 0 {
		port = pairingAuth.devicePort
	}
	if port == 0 {
		port = currentAppConfig().DevicePort
	}
	if name == "" {
		name = pairingAuth.deviceName
	}
	if platform == "" {
		platform = pairingAuth.platform
	}
	if pairingAuth.deviceIP == ip && pairingAuth.devicePort == port &&
		pairingAuth.deviceName == name && pairingAuth.platform == platform {
		return true, nil
	}
	state := pairingPersistentState{
		Secret:         base64.RawStdEncoding.EncodeToString(pairingAuth.secret),
		PairID:         pairingAuth.pairID,
		CurrentVersion: pairingAuth.currentVersion,
		DeviceIP:       ip,
		DevicePort:     port,
		DeviceName:     name,
		Platform:       platform,
	}
	if err := savePairingAuthStateLocked(state); err != nil {
		return true, err
	}
	pairingAuth.deviceIP = ip
	pairingAuth.devicePort = port
	pairingAuth.deviceName = name
	pairingAuth.platform = platform
	pairedDevice.Lock()
	pairedDevice.ip = ip
	apps := append([]deviceApp(nil), pairedDevice.apps...)
	if err := saveDeviceAppState(deviceAppState{PairedIP: ip, Apps: apps}); err != nil {
		appLogf("could not update paired app cache address: %v", err)
	}
	pairedDevice.Unlock()
	appLogf("refreshed paired device IP from authenticated request: %s", ip)
	return true, nil
}

func activeDevice() (deviceIdentity, bool) {
	pairingAuth.RLock()
	defer pairingAuth.RUnlock()
	if pairingAuth.deviceIP == "" {
		return deviceIdentity{}, false
	}
	port := pairingAuth.devicePort
	if port == 0 {
		port = currentAppConfig().DevicePort
	}
	return deviceIdentity{IP: pairingAuth.deviceIP, Port: port}, true
}

func pairingStatus() (code, ip string) {
	pairingAuth.RLock()
	defer pairingAuth.RUnlock()
	if time.Now().After(pairingAuth.pendingUntil) {
		return "", pairingAuth.deviceIP
	}
	return pairingAuth.pendingCode, pairingAuth.deviceIP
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

func validPairIP(ip string) bool {
	return net.ParseIP(ip) != nil
}
