//go:build linux

package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
)

func desktopSessionAvailable() bool {
	return os.Getenv("DISPLAY") != "" || os.Getenv("WAYLAND_DISPLAY") != ""
}

func shouldDetachDesktopProcess(interactiveTerminal bool) bool {
	return interactiveTerminal
}

func launchDesktopProcess(executable string, args []string) error {
	cmd := exec.Command(executable, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start detached process: %w", err)
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

func launchTerminalProcess(executable string) error {
	candidates := []struct {
		name string
		args []string
	}{
		{"ptyxis", []string{"--new-window", "--title", "CrossBoard", "--", executable, "--terminal"}},
		{"x-terminal-emulator", []string{"-e", executable, "--terminal"}},
		{"gnome-terminal", []string{"--", executable, "--terminal"}},
		{"kgx", []string{"--", executable, "--terminal"}},
		{"konsole", []string{"-e", executable, "--terminal"}},
		{"xfce4-terminal", []string{"-e", executable, "--terminal"}},
		{"kitty", []string{executable, "--terminal"}},
		{"foot", []string{"--", executable, "--terminal"}},
		{"xterm", []string{"-T", "CrossBoard", "-e", executable, "--terminal"}},
	}
	for _, candidate := range candidates {
		path, err := exec.LookPath(candidate.name)
		if err != nil {
			continue
		}
		cmd := exec.Command(path, candidate.args...)
		if err := cmd.Start(); err == nil {
			go func() { _ = cmd.Wait() }()
			return nil
		}
	}
	return fmt.Errorf("no supported terminal emulator was found")
}

func registerDesktopApp(executable string) error {
	executable, err := filepath.Abs(executable)
	if err != nil {
		return fmt.Errorf("resolve CrossBoard executable path: %w", err)
	}
	dataDir := os.Getenv("XDG_DATA_HOME")
	if dataDir == "" || !filepath.IsAbs(dataDir) {
		home, err := os.UserHomeDir()
		if err != nil {
			return fmt.Errorf("locate user data directory: %w", err)
		}
		dataDir = filepath.Join(home, ".local", "share")
	}
	iconPath := filepath.Join(dataDir, "icons", "crossboard.png")
	desktopPath := filepath.Join(dataDir, "applications", "crossboard.desktop")
	if err := writeUserFile(iconPath, crossBoardLinuxIcon, 0644); err != nil {
		return fmt.Errorf("install CrossBoard desktop icon: %w", err)
	}
	desktopEntry := fmt.Sprintf(`[Desktop Entry]
Type=Application
Name=CrossBoard
Comment=Cross-device control and clipboard sharing
Exec=%s --terminal
TryExec=%s
Icon=%s
Terminal=true
StartupWMClass=CrossBoard
Categories=Network;Utility;
`, desktopExecArg(executable), desktopExecArg(executable), iconPath)
	if err := writeUserFile(desktopPath, []byte(desktopEntry), 0644); err != nil {
		return fmt.Errorf("install CrossBoard application launcher: %w", err)
	}
	return nil
}

func writeUserFile(path string, content []byte, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	file, err := os.CreateTemp(filepath.Dir(path), ".crossboard-*")
	if err != nil {
		return err
	}
	tempPath := file.Name()
	defer os.Remove(tempPath)
	if err := file.Chmod(mode); err != nil {
		file.Close()
		return err
	}
	if _, err := file.Write(content); err != nil {
		file.Close()
		return err
	}
	if err := file.Sync(); err != nil {
		file.Close()
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	if err := os.Rename(tempPath, path); err != nil {
		return err
	}
	return nil
}

func desktopExecArg(value string) string {
	var escaped strings.Builder
	escaped.WriteByte('"')
	for _, char := range value {
		switch char {
		case '%':
			escaped.WriteString("%%")
		case '\\', '"', '`', '$':
			escaped.WriteByte('\\')
			escaped.WriteRune(char)
		default:
			escaped.WriteRune(char)
		}
	}
	escaped.WriteByte('"')
	return escaped.String()
}
