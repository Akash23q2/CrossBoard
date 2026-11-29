package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gen2brain/beeep"
)

func TestPushNotificationHandlerDisplaysDesktopPopup(t *testing.T) {
	if beeep.AppName != "CrossBoard" {
		t.Fatalf("notification application name = %q, want CrossBoard", beeep.AppName)
	}
	previousNotify := desktopNotify
	t.Cleanup(func() { desktopNotify = previousNotify })

	var gotTitle, gotMessage string
	var gotIcon any
	shown := 0
	desktopNotify = func(title, message string, icon any) error {
		shown++
		gotTitle, gotMessage, gotIcon = title, message, icon
		return nil
	}

	body := `{
		"app_name":"WhatsApp",
		"title":"Alex",
		"text":"Hey, are you free?"
	}`
	request := httptest.NewRequest(http.MethodPost, "/pushnotification", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json; charset=utf-8")
	response := httptest.NewRecorder()
	pushNotificationHandler(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body = %s", response.Code, http.StatusOK, response.Body.String())
	}
	iconBytes, ok := gotIcon.([]byte)
	if gotTitle != "WhatsApp: Alex" || gotMessage != "Hey, are you free?" || !ok || len(iconBytes) != 0 {
		t.Fatalf("desktop notification = (%q, %q, %v)", gotTitle, gotMessage, gotIcon)
	}
	var result map[string]string
	if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result["status"] != "ok" || result["message"] != "Notification received" {
		t.Fatalf("response = %v", result)
	}

	duplicateRequest := httptest.NewRequest(http.MethodPost, "/pushnotification", strings.NewReader(body))
	duplicateRequest.Header.Set("Content-Type", "application/json; charset=utf-8")
	duplicateResponse := httptest.NewRecorder()
	pushNotificationHandler(duplicateResponse, duplicateRequest)
	if duplicateResponse.Code != http.StatusOK {
		t.Fatalf("duplicate status = %d, want %d; body = %s", duplicateResponse.Code, http.StatusOK, duplicateResponse.Body.String())
	}
	if shown != 1 {
		t.Fatalf("desktop notification shown %d times, want once", shown)
	}
}

func TestPushNotificationHandlerReturnsErrorWhenPopupFails(t *testing.T) {
	previousNotify := desktopNotify
	t.Cleanup(func() { desktopNotify = previousNotify })
	desktopNotify = func(string, string, any) error {
		return errors.New("desktop notifications unavailable")
	}

	request := httptest.NewRequest(http.MethodPost, "/pushnotification", strings.NewReader(`{
		"app_name":"WhatsApp",
		"title":"Alex"
	}`))
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	pushNotificationHandler(response, request)

	if response.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusInternalServerError)
	}
}

func TestPushNotificationHandlerRejectsInvalidIcon(t *testing.T) {
	previousNotify := desktopNotify
	t.Cleanup(func() { desktopNotify = previousNotify })
	called := false
	desktopNotify = func(string, string, any) error {
		called = true
		return nil
	}

	request := httptest.NewRequest(http.MethodPost, "/pushnotification", strings.NewReader(`{
		"app_name":"WhatsApp",
		"title":"Alex",
		"icon":"not-base64"
	}`))
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	pushNotificationHandler(response, request)

	if response.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusBadRequest)
	}
	if called {
		t.Fatal("desktop notification was shown with an invalid icon")
	}
}
