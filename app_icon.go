package main

import (
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"net/http"
)

//go:embed resources/crossboard_icon.ico
var crossBoardIcon []byte

//go:embed resources/crossboard_icon.icns
var crossBoardMacIcon []byte

//go:embed resources/crossboard_icon.png
var crossBoardLinuxIcon []byte

func appIconVersion() string {
	hash := sha256.New()
	_, _ = hash.Write(crossBoardLinuxIcon)
	_, _ = hash.Write(crossBoardIcon)
	return hex.EncodeToString(hash.Sum(nil)[:8])
}

func appIconETag(icon []byte) string {
	hash := sha256.Sum256(icon)
	return `"` + hex.EncodeToString(hash[:]) + `"`
}

func appIconHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	icon := crossBoardIcon
	contentType := "image/x-icon"
	if r.URL.Path == "/crossboard_icon.png" {
		icon = crossBoardLinuxIcon
		contentType = "image/png"
	}
	etag := appIconETag(icon)
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")
	w.Header().Set("ETag", etag)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if r.Header.Get("If-None-Match") == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodGet {
		_, _ = w.Write(icon)
	}
}
