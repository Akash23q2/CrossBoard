//go:build linux

package main

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestRegisterDesktopAppInstallsLauncherAndIcon(t *testing.T) {
	dataDir := t.TempDir()
	t.Setenv("XDG_DATA_HOME", dataDir)
	executable := filepath.Join(t.TempDir(), "CrossBoard App", "crossboard")
	if err := os.MkdirAll(filepath.Dir(executable), 0755); err != nil {
		t.Fatal(err)
	}

	if err := registerDesktopApp(executable); err != nil {
		t.Fatal(err)
	}
	desktopPath := filepath.Join(dataDir, "applications", "crossboard.desktop")
	content, err := os.ReadFile(desktopPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, expected := range []string{
		"Name=CrossBoard",
		"Exec=" + desktopExecArg(executable) + " --terminal",
		"Icon=" + filepath.Join(dataDir, "icons", "crossboard.png"),
		"Terminal=true",
		"StartupWMClass=CrossBoard",
	} {
		if !strings.Contains(string(content), expected) {
			t.Errorf("desktop entry missing %q", expected)
		}
	}
	icon, err := os.ReadFile(filepath.Join(dataDir, "icons", "crossboard.png"))
	if err != nil {
		t.Fatal(err)
	}
	if string(icon) != string(crossBoardLinuxIcon) {
		t.Fatal("installed launcher icon does not match the embedded CrossBoard icon")
	}
}

func TestDesktopExecArgEscapesFieldCodes(t *testing.T) {
	if got, want := desktopExecArg("/opt/CrossBoard 100%/crossboard"), `"/opt/CrossBoard 100%%/crossboard"`; got != want {
		t.Fatalf("desktopExecArg() = %q, want %q", got, want)
	}
}

func TestDesktopSessionAvailableUsesGraphicalDisplay(t *testing.T) {
	t.Setenv("DISPLAY", "")
	t.Setenv("WAYLAND_DISPLAY", "")
	if desktopSessionAvailable() {
		t.Fatal("desktop session unexpectedly detected without a display")
	}
	t.Setenv("WAYLAND_DISPLAY", "wayland-0")
	if !desktopSessionAvailable() {
		t.Fatal("Wayland desktop session was not detected")
	}
}

func TestLaunchTerminalProcessUsesPtyxisWhenAvailable(t *testing.T) {
	dir := t.TempDir()
	argsPath := filepath.Join(dir, "args")
	launcher := filepath.Join(dir, "ptyxis")
	script := "#!/bin/sh\nprintf '%s\\n' \"$@\" > \"$CROSSBOARD_TERMINAL_TEST_ARGS\"\n"
	if err := os.WriteFile(launcher, []byte(script), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	t.Setenv("CROSSBOARD_TERMINAL_TEST_ARGS", argsPath)

	executable := filepath.Join(dir, "crossboard")
	if err := launchTerminalProcess(executable); err != nil {
		t.Fatal(err)
	}

	var args []string
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		content, err := os.ReadFile(argsPath)
		if err == nil {
			args = strings.Split(strings.TrimSpace(string(content)), "\n")
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	want := []string{"--new-window", "--title", "CrossBoard", "--", executable, "--terminal"}
	if !reflect.DeepEqual(args, want) {
		t.Fatalf("Ptyxis arguments = %#v, want %#v", args, want)
	}
}
