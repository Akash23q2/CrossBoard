//go:build windows

package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
)

const (
	detachedProcess       = 0x00000008
	createNewProcessGroup = 0x00000200
	createNoWindow        = 0x08000000
)

func desktopSessionAvailable() bool {
	return !strings.EqualFold(os.Getenv("SESSIONNAME"), "Services")
}

func shouldDetachDesktopProcess(bool) bool {
	return true
}

func launchDesktopProcess(executable string, args []string) error {
	cmd := exec.Command(executable, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: detachedProcess | createNewProcessGroup | createNoWindow,
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start detached process: %w", err)
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

func launchTerminalProcess(executable string) error {
	cmd := exec.Command("cmd.exe", "/c", "start", "CrossBoard", executable, "--terminal")
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("open CrossBoard console: %w", err)
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

func registerDesktopApp(executable string) error {
	appData := os.Getenv("APPDATA")
	if appData == "" {
		var err error
		appData, err = os.UserConfigDir()
		if err != nil {
			return fmt.Errorf("locate user config directory: %w", err)
		}
	}
	programs := filepath.Join(appData, "Microsoft", "Windows", "Start Menu", "Programs")
	if err := os.MkdirAll(programs, 0755); err != nil {
		return fmt.Errorf("create Start Menu app directory: %w", err)
	}
	link := filepath.Join(programs, "CrossBoard.lnk")
	const script = `$ErrorActionPreference = 'Stop'; $shell = New-Object -ComObject WScript.Shell; $shortcut = $shell.CreateShortcut($env:CROSSBOARD_LINK); $shortcut.TargetPath = $env:CROSSBOARD_TARGET; $shortcut.Arguments = '--terminal'; $shortcut.WorkingDirectory = Split-Path -Parent $env:CROSSBOARD_TARGET; $shortcut.IconLocation = $env:CROSSBOARD_TARGET + ',0'; $shortcut.Save()`
	cmd := exec.Command("powershell.exe", "-NoLogo", "-NoProfile", "-NonInteractive", "-Command", script)
	cmd.Env = append(os.Environ(),
		"CROSSBOARD_LINK="+link,
		"CROSSBOARD_TARGET="+executable,
	)
	if output, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("create Start Menu shortcut: %w: %s", err, strings.TrimSpace(string(output)))
	}
	return nil
}
