//imports

package main

import (
	_ "embed"
	"io"
	"net/http"
	"runtime"
	"strings"

	"github.com/gorilla/websocket"
)

//register ui

//go:embed resources/static/index.html
var indexHtml string

var upgrader = websocket.Upgrader{
	CheckOrigin: func(r *http.Request) bool {
		return true
	},
}

func wsHandler(w http.ResponseWriter, r *http.Request) {
	// Upgrade the HTTP connection to a WebSocket connection
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		appLogf("websocket upgrade failed: %v", err)
		return
	}
	remoteControlListener(conn)
}

func root(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" || r.Method != http.MethodGet {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")
	if !isAppRequest(r) && !isCloudflaredRequest(r) && isLocalNetworkRequest(r) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.WriteString(w, localURLLandingHTML)
		return
	}
	page := strings.ReplaceAll(indexHtml, "{{ICON_VERSION}}", appIconVersion())
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = io.WriteString(w, page)
}

func getHealth(w http.ResponseWriter, r *http.Request) {
	io.WriteString(w, "OK")
	// fmt.Println("server is healthy and running!")
}

func getPlatform(w http.ResponseWriter, r *http.Request) {
	io.WriteString(w, runtime.GOOS)
}

func getClipboard(w http.ResponseWriter, r *http.Request) {
	content, err := readClipboard()
	if err != nil {
		http.Error(w, "could not read clipboard", http.StatusInternalServerError)
		return
	}
	io.WriteString(w, content)
}

func sendClipboard(w http.ResponseWriter, r *http.Request) {
	content, exists := r.URL.Query()["content"]
	if exists && len(content) > 0 && content[0] != "" {
		if err := writeClipboard(content[0]); err != nil {
			http.Error(w, "could not write clipboard", http.StatusInternalServerError)
			return
		}
	}
	io.WriteString(w, "copied content to clipboard")
}

const localURLLandingHTML = `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<meta name="color-scheme" content="dark">
<title>Connect with CrossBoard</title>
<style>
*{box-sizing:border-box}body{margin:0;min-height:100vh;display:grid;place-items:center;padding:24px;background:#0a0a0f;color:#e0e0f0;font:16px system-ui,sans-serif}
main{width:min(100%,560px);padding:36px;background:#111118;border:1px solid #1e1e2e;border-radius:8px;text-align:center}
h1{margin:0 0 16px;color:#00ffe0;font-size:clamp(1.7rem,6vw,2.4rem)}
p{margin:12px 0;color:#aaaabc;line-height:1.65}
a{display:inline-block;margin:12px 0;padding:12px 18px;border-radius:4px;background:#00ffe0;color:#000;font-weight:700;text-decoration:none}
a:hover{background:#fff}
small{display:block;margin-top:12px;color:#77778e}
</style>
</head>
<body><main>
<h1>Connect with CrossBoard</h1>
<p>This is the CrossBoard server on your local network. To pair your phone, open the CrossBoard Android app and scan the QR code shown in the server terminal.</p>
<a href="https://github.com/Akash23q2/crossboard_app" target="_blank" rel="noopener noreferrer">Get the CrossBoard Android app</a>
<small>Clipboard, file transfer, and remote control are available through the paired app.</small>
</main></body>
</html>`
