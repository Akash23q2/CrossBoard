package main

import (
	"encoding/binary"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAppIconIsServedByMiddlewareWithoutPairingAuth(t *testing.T) {
	for _, test := range []struct {
		path        string
		contentType string
	}{
		{path: "/crossboard_icon.ico", contentType: "image/x-icon"},
		{path: "/crossboard_icon.png", contentType: "image/png"},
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
				!strings.Contains(response.Body.String(), `href="/crossboard_icon.png?v=2"`) ||
				strings.Contains(response.Body.String(), `href="/crossboard_icon.ico"`) {
				t.Fatal("cast window page is missing CrossBoard title or icon")
			}
		}
	}
}
