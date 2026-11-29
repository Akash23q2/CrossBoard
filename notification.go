package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image/png"
	"io"
	"mime"
	"net/http"
	"strings"
	"sync"

	"github.com/gen2brain/beeep"
	"golang.org/x/image/webp"
)

const maxNotificationRequestBytes = 256 << 10

type pushedNotification struct {
	PackageName string `json:"package_name"`
	Package     string `json:"package"`
	PackageAlt  string `json:"packageName"`
	AppName     string `json:"app_name"`
	AppNameAlt  string `json:"appName"`
	Title       string `json:"title"`
	Text        string `json:"text"`
	Message     string `json:"message"`
	Icon        string `json:"icon"`
}

var desktopNotify = beeep.Notify
var notificationSession = struct {
	sync.Mutex
	seen map[[sha256.Size]byte]struct{}
}{seen: make(map[[sha256.Size]byte]struct{})}

func init() {
	beeep.AppName = "CrossBoard"
}

func pushNotificationHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mediaType != "application/json" {
		http.Error(w, "Content-Type must be application/json", http.StatusUnsupportedMediaType)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxNotificationRequestBytes))
	if err != nil {
		http.Error(w, "could not read notification", http.StatusBadRequest)
		return
	}
	var notification pushedNotification
	if err := json.Unmarshal(body, &notification); err != nil {
		http.Error(w, "invalid notification JSON", http.StatusBadRequest)
		return
	}
	app := firstNonEmpty(notification.AppName, notification.AppNameAlt, notification.PackageName, notification.Package, notification.PackageAlt)
	title := strings.TrimSpace(notification.Title)
	text := firstNonEmpty(notification.Text, notification.Message)
	if app == "" || title == "" {
		http.Error(w, "notification must include an app name and title", http.StatusBadRequest)
		return
	}
	icon, err := decodeNotificationIcon(notification.Icon)
	if err != nil {
		http.Error(w, "invalid notification icon", http.StatusBadRequest)
		return
	}
	popupTitle := truncateNotificationText(app) + ": " + truncateNotificationText(title)
	fingerprintData, err := json.Marshal([]string{app, title, text})
	if err != nil {
		http.Error(w, "could not identify notification", http.StatusInternalServerError)
		return
	}
	fingerprint := sha256.Sum256(fingerprintData)
	notificationSession.Lock()
	if _, alreadyShown := notificationSession.seen[fingerprint]; alreadyShown {
		notificationSession.Unlock()
		writeNotificationSuccess(w)
		return
	}
	if err := desktopNotify(popupTitle, truncateNotificationText(text), icon); err != nil {
		notificationSession.Unlock()
		appLogf("could not display Android notification: %v", err)
		http.Error(w, "could not display notification", http.StatusInternalServerError)
		return
	}
	notificationSession.seen[fingerprint] = struct{}{}
	notificationSession.Unlock()
	writeNotificationSuccess(w)
}

func writeNotificationSuccess(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(map[string]string{
		"status":  "ok",
		"message": "Notification received",
	})
}

func decodeNotificationIcon(encoded string) ([]byte, error) {
	if strings.TrimSpace(encoded) == "" {
		return nil, nil
	}
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		raw, err = base64.RawStdEncoding.DecodeString(encoded)
	}
	if err != nil {
		return nil, fmt.Errorf("decode notification icon: %w", err)
	}
	config, err := webp.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		return nil, fmt.Errorf("decode notification WebP: %w", err)
	}
	if config.Width < 1 || config.Height < 1 || config.Width > 512 || config.Height > 512 {
		return nil, fmt.Errorf("notification icon dimensions %dx%d are outside the allowed range", config.Width, config.Height)
	}
	image, err := webp.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, fmt.Errorf("decode notification WebP: %w", err)
	}
	var pngData bytes.Buffer
	if err := png.Encode(&pngData, image); err != nil {
		return nil, fmt.Errorf("encode notification icon: %w", err)
	}
	return pngData.Bytes(), nil
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value = strings.TrimSpace(value); value != "" {
			return value
		}
	}
	return ""
}

func truncateNotificationText(value string) string {
	runes := []rune(value)
	if len(runes) > 1024 {
		return fmt.Sprintf("%s…", string(runes[:1024]))
	}
	return value
}
