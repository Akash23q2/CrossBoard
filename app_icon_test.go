package main

import (
	"bytes"
	"encoding/binary"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestAppIconIsServedByMiddlewareWithoutPairingAuth(t *testing.T) {
	for _, test := range []struct {
		path        string
		contentType string
		icon        []byte
	}{
		{path: "/crossboard_icon.ico", contentType: "image/x-icon", icon: crossBoardIcon},
		{path: "/crossboard_icon.png", contentType: "image/png", icon: crossBoardLinuxIcon},
	} {
		handler := authenticateRequests(http.HandlerFunc(appIconHandler))
		request := httptest.NewRequest(http.MethodGet, test.path, nil)
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)

		if response.Code != http.StatusOK {
			t.Fatalf("%s status = %d, want %d", test.path, response.Code, http.StatusOK)
		}
		if got := response.Header().Get("Content-Type"); got != test.contentType {
			t.Fatalf("%s Content-Type = %q, want %q", test.path, got, test.contentType)
		}
		if response.Body.Len() == 0 {
			t.Fatalf("%s embedded app icon response is empty", test.path)
		}
		if got := response.Header().Get("Cache-Control"); got != "no-cache, no-store, must-revalidate" {
			t.Errorf("%s Cache-Control = %q", test.path, got)
		}
		if got := response.Header().Get("ETag"); got != appIconETag(test.icon) {
			t.Errorf("%s ETag = %q, want %q", test.path, got, appIconETag(test.icon))
		}
		if !bytes.Equal(response.Body.Bytes(), test.icon) {
			t.Errorf("%s response does not contain the bundled icon", test.path)
		}
	}
}

func TestAppIconReturnsNotModifiedForCurrentETag(t *testing.T) {
	request := httptest.NewRequest(http.MethodGet, "/crossboard_icon.png", nil)
	request.Header.Set("If-None-Match", appIconETag(crossBoardLinuxIcon))
	response := httptest.NewRecorder()
	appIconHandler(response, request)
	if response.Code != http.StatusNotModified || response.Body.Len() != 0 {
		t.Fatalf("icon cache response = (%d, %d bytes), want (304, empty)", response.Code, response.Body.Len())
	}
}

func TestMacAppIconResourceIsWellFormed(t *testing.T) {
	if len(crossBoardMacIcon) < 8 || string(crossBoardMacIcon[:4]) != "icns" {
		t.Fatal("embedded macOS icon is not an ICNS resource")
	}
	if size := binary.BigEndian.Uint32(crossBoardMacIcon[4:8]); int(size) != len(crossBoardMacIcon) {
		t.Fatalf("ICNS resource declares %d bytes, got %d", size, len(crossBoardMacIcon))
	}
}

func TestEmbeddedIconsMatchResourceFiles(t *testing.T) {
	for _, test := range []struct {
		path string
		data []byte
	}{
		{path: "resources/crossboard_icon.ico", data: crossBoardIcon},
		{path: "resources/crossboard_icon.png", data: crossBoardLinuxIcon},
		{path: "resources/crossboard_icon.icns", data: crossBoardMacIcon},
	} {
		content, err := os.ReadFile(test.path)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(content, test.data) {
			t.Errorf("embedded %s does not match resource file", test.path)
		}
	}
}

func TestWebPagesUseVersionedCrossBoardIconsWithoutStalePlaceholder(t *testing.T) {
	tests := []struct {
		name    string
		handler http.HandlerFunc
	}{
		{name: "web client", handler: root},
		{name: "cast manager", handler: deviceAppManagerPage},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:5050/", nil)
			if test.name == "cast manager" {
				request = httptest.NewRequest(http.MethodGet, "http://127.0.0.1:5050/apps-manager", nil)
			} else {
				request.Header.Set("is_app", "true")
				request.Header.Set("X-Is-App", "true")
			}
			request.RemoteAddr = "127.0.0.1:45678"
			response := httptest.NewRecorder()
			test.handler(response, request)
			body := response.Body.String()
			if !strings.Contains(body, "/crossboard_icon.png?v="+appIconVersion()) ||
				!strings.Contains(body, "/crossboard_icon.ico?v="+appIconVersion()) ||
				strings.Contains(body, "{{ICON_VERSION}}") {
				t.Fatalf("page does not use cache-busted CrossBoard icon paths: %s", body[:min(len(body), 512)])
			}
			if response.Header().Get("Cache-Control") != "no-cache, no-store, must-revalidate" {
				t.Fatalf("page Cache-Control = %q", response.Header().Get("Cache-Control"))
			}
		})
	}
}

func TestLocalCastWindowLoadsPageAndStatusWithoutPairingJWT(t *testing.T) {
	tests := []struct {
		path    string
		handler http.Handler
	}{
		{path: "/apps-manager", handler: http.HandlerFunc(deviceAppManagerPage)},
		{path: "/api/scrcpy-status", handler: http.HandlerFunc(scrcpyStatusHandler)},
	}
	for _, test := range tests {
		request := httptest.NewRequest(http.MethodGet, test.path, nil)
		request.RemoteAddr = "127.0.0.1:45678"
		request.Host = "127.0.0.1:5050"
		response := httptest.NewRecorder()
		authenticateRequests(test.handler).ServeHTTP(response, request)
		if response.Code != http.StatusOK {
			t.Fatalf("%s status = %d, want %d; body = %s", test.path, response.Code, http.StatusOK, response.Body.String())
		}
		if test.path == "/apps-manager" {
			if !strings.Contains(response.Body.String(), `<title>CrossBoard</title>`) ||
				!strings.Contains(response.Body.String(), `href="/crossboard_icon.png?v=`+appIconVersion()+`"`) ||
				!strings.Contains(response.Body.String(), `href="/crossboard_icon.ico?v=`+appIconVersion()+`"`) {
				t.Fatal("cast window page is missing CrossBoard title or icon")
			}
		}
	}
}
