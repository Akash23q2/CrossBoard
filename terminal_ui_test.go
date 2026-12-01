package main

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func TestDashboardShowsLANQRAndServerURLsByDefault(t *testing.T) {
	serverURLs.Lock()
	previousTunnel, previousLAN := serverURLs.tunnel, serverURLs.lan
	serverURLs.tunnel = "https://crossboard.example"
	serverURLs.lan = "http://192.0.2.10:5050"
	serverURLs.Unlock()
	t.Cleanup(func() {
		serverURLs.Lock()
		serverURLs.tunnel, serverURLs.lan = previousTunnel, previousLAN
		serverURLs.Unlock()
	})

	view := (dashboardModel{width: 100, height: 30, logs: []appLogEntry{}}).View()
	for _, want := range []string{
		"CROSSBOARD",
		"APP MODE · LOCAL NETWORK",
		"LAN · http://192.0.2.10:5050",
		"http://192.0.2.10:5050",
		"https://crossboard.example",
		"q quit",
		"█",
	} {
		if !strings.Contains(view, want) {
			t.Errorf("dashboard view is missing %q", want)
		}
	}
	if strings.Contains(view, "Alt+C") || strings.Contains(view, "Alt+V") {
		t.Error("global shortcuts should be hidden until requested")
	}
}

func TestDashboardRendersBeforeTerminalSizeIsReported(t *testing.T) {
	view := (dashboardModel{logs: []appLogEntry{}}).View()
	if strings.Contains(view, "Starting CrossBoard...") || !strings.Contains(view, "CROSSBOARD") {
		t.Fatalf("dashboard should render with fallback dimensions before receiving a resize event: %q", view)
	}
}

func TestDashboardADBSetupShowsUSBInstructionsAndAcceptsC(t *testing.T) {
	model := dashboardModel{width: 100, height: 30}
	updated, _ := model.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'a'}})
	model = updated.(dashboardModel)
	if !model.showADBSetup {
		t.Fatal("pressing a should open ADB setup")
	}
	for _, want := range []string{"ADB SETUP", "connect your phone by USB", "press c", "2004"} {
		if !strings.Contains(model.View(), want) {
			t.Errorf("ADB setup view is missing %q", want)
		}
	}
	if strings.Contains(model.View(), "Connect the phone to Wi-Fi") {
		t.Fatal("ADB setup should not display the removed Wi-Fi instruction")
	}
	updated, command := model.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'c'}})
	if command == nil {
		t.Fatal("pressing c in ADB setup should start setup")
	}
	if got := updated.(dashboardModel).status; !strings.Contains(got, "Setting up ADB") {
		t.Errorf("setup status = %q, want setup progress", got)
	}
}

func TestDashboardADBSetupOffersOptionalAPKInstall(t *testing.T) {
	model := dashboardModel{width: 100, height: 30, showADBSetup: true}
	updated, _ := model.Update(dashboardADBSetupMsg{device: "192.168.1.20:2004"})
	model = updated.(dashboardModel)
	if !model.awaitingADBInstallChoice || model.adbInstallDevice != "192.168.1.20:2004" {
		t.Fatalf("ADB setup state = (%t, %q), want install prompt for connected device", model.awaitingADBInstallChoice, model.adbInstallDevice)
	}
	if view := model.View(); !strings.Contains(view, "Install CrossBoard on the phone?") {
		t.Fatalf("ADB setup view does not show the optional APK prompt: %s", view)
	}

	updated, command := model.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'n'}})
	model = updated.(dashboardModel)
	if command != nil || model.awaitingADBInstallChoice || !strings.Contains(model.status, "installation skipped") {
		t.Fatalf("declining APK installation = (command %v, prompt %t, status %q)", command != nil, model.awaitingADBInstallChoice, model.status)
	}

	model.awaitingADBInstallChoice = true
	updated, command = model.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
	if command == nil || updated.(dashboardModel).awaitingADBInstallChoice {
		t.Fatal("accepting APK installation should start installation and dismiss the prompt")
	}
}

func TestDashboardDoesNotShowHelpContentAndRemovesFileHotkey(t *testing.T) {
	model := dashboardModel{width: 100, height: 30}
	view := model.View()
	if strings.Contains(view, "f files") || strings.Contains(view, "Cloudflare: optional") {
		t.Fatal("dashboard should not display the file hotkey or FAQ content")
	}
	updated, _ := model.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'f'}})
	model = updated.(dashboardModel)
	if model.status != "" {
		t.Fatalf("pressing f should not launch a browser action; status = %q", model.status)
	}
}

func TestDashboardModeSwitchesBetweenLANAndCloudflaredQR(t *testing.T) {
	t.Cleanup(stopWebAccessMode)
	serverURLs.Lock()
	previousTunnel, previousLAN := serverURLs.tunnel, serverURLs.lan
	serverURLs.tunnel = "https://crossboard.example"
	serverURLs.lan = "http://192.0.2.10:5050"
	serverURLs.Unlock()
	t.Cleanup(func() {
		serverURLs.Lock()
		serverURLs.tunnel, serverURLs.lan = previousTunnel, previousLAN
		serverURLs.Unlock()
	})

	lanDefault := (dashboardModel{width: 100}).View()
	if !strings.Contains(lanDefault, "LAN · http://192.0.2.10:5050") {
		t.Fatal("default dashboard should show LAN QR")
	}
	model := dashboardModel{width: 100}
	updated, _ := model.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'m'}})
	model = updated.(dashboardModel)
	tunnelView := model.View()
	for _, want := range []string{"CLOUDFLARED MODE · INTERNET", "CLOUDFLARE · https://crossboard.example", "Browser access code:", "https://crossboard.example"} {
		if !strings.Contains(tunnelView, want) {
			t.Errorf("Cloudflared mode is missing %q", want)
		}
	}
	if !strings.Contains(model.status, "internet access") {
		t.Errorf("Cloudflared mode status = %q", model.status)
	}

	updated, _ = model.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'m'}})
	model = updated.(dashboardModel)
	if model.cloudflaredMode || !strings.Contains(model.View(), "LAN · http://192.0.2.10:5050") {
		t.Fatal("second m press should return to App mode and display the LAN QR")
	}
	updated, _ = model.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'m'}})
	model = updated.(dashboardModel)
	updated, _ = model.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if !updated.(dashboardModel).cloudflaredMode {
		t.Fatal("leaving a panel should not reset the selected connection mode")
	}
}

func TestDashboardLANQRContainsRenderedCode(t *testing.T) {
	serverURLs.Lock()
	previousTunnel, previousLAN := serverURLs.tunnel, serverURLs.lan
	serverURLs.tunnel = ""
	serverURLs.lan = "http://192.0.2.10:5050"
	serverURLs.Unlock()
	t.Cleanup(func() {
		serverURLs.Lock()
		serverURLs.tunnel, serverURLs.lan = previousTunnel, previousLAN
		serverURLs.Unlock()
	})

	qr := currentLANQRText()
	if !strings.Contains(qr, "LAN · http://192.0.2.10:5050") || !strings.Contains(qr, "█") {
		t.Fatalf("QR view is missing URL or rendered QR blocks: %q", qr)
	}
}

func TestDashboardRefreshShortcutRedrawsWithoutReprintingQR(t *testing.T) {
	serverURLs.Lock()
	previousTunnel, previousLAN := serverURLs.tunnel, serverURLs.lan
	serverURLs.tunnel = ""
	serverURLs.lan = "http://192.0.2.10:5050"
	serverURLs.Unlock()
	t.Cleanup(func() {
		serverURLs.Lock()
		serverURLs.tunnel, serverURLs.lan = previousTunnel, previousLAN
		serverURLs.Unlock()
	})

	model := dashboardModel{width: 100, status: "before"}
	updated, command := model.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'r'}})
	model = updated.(dashboardModel)
	if model.status != "Dashboard refreshed" {
		t.Fatalf("refresh status = %q, want dashboard refresh confirmation", model.status)
	}
	if command == nil {
		t.Fatal("refresh shortcut should request a terminal redraw")
	}
	if view := model.View(); !strings.Contains(view, "LAN · http://192.0.2.10:5050") || !strings.Contains(view, "█") {
		t.Fatalf("refreshed dashboard is missing the LAN QR: %q", view)
	}
}

func TestDashboardPairShortcutDisplaysGeneratedCode(t *testing.T) {
	setupPairingAuthTest(t)
	model := dashboardModel{width: 100, height: 30}
	updated, command := model.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'p'}})
	if command == nil {
		t.Fatal("pair shortcut should generate a pairing code")
	}
	message := command()
	updated, _ = updated.Update(message)
	model = updated.(dashboardModel)
	if len(model.pairingCode) != 8 {
		t.Fatalf("dashboard pairing code = %q, want an eight-digit code", model.pairingCode)
	}
	for _, digit := range model.pairingCode {
		if digit < '0' || digit > '9' {
			t.Fatalf("dashboard pairing code %q is not numeric", model.pairingCode)
		}
	}
	view := model.View()
	for _, want := range []string{"Pairing code: " + model.pairingCode, "Enter this code in the app", "pairing mode expires"} {
		if !strings.Contains(view, want) {
			t.Errorf("pairing dashboard is missing %q", want)
		}
	}
}
