package main

import (
	_ "embed"
	"net/http"
)

//go:embed crossboard_icon.ico
var crossBoardIcon []byte

//go:embed crossboard_icon.icns
var crossBoardMacIcon []byte

//go:embed crossboard_icon.png
var crossBoardLinuxIcon []byte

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
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", "public, max-age=86400")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodGet {
		_, _ = w.Write(icon)
	}
}
