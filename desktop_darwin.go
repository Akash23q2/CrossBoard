//go:build darwin

package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

func desktopSessionAvailable() bool {
	return os.Getenv("SSH_TTY") == "" && os.Getenv("SSH_CONNECTION") == ""
}

func shouldDetachDesktopProcess(interactiveTerminal bool) bool {
	return interactiveTerminal
}

func registerDesktopApp(executable string) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return fmt.Errorf("locate user home directory: %w", err)
	}
	bundle := filepath.Join(home, "Applications", "CrossBoard.app")
	bundleExecutable := filepath.Join(bundle, "Contents", "MacOS", "CrossBoard")
	if sameExecutablePath(executable, bundleExecutable) {
		return nil
	}
	resources := filepath.Join(bundle, "Contents", "Resources")
	if err := os.MkdirAll(filepath.Dir(bundleExecutable), 0755); err != nil {
		return fmt.Errorf("create app bundle: %w", err)
	}
	if err := os.MkdirAll(resources, 0755); err != nil {
		return fmt.Errorf("create app bundle resources: %w", err)
	}
	if err := copyExecutable(executable, bundleExecutable); err != nil {
		return fmt.Errorf("install app bundle executable: %w", err)
	}
	if err := os.WriteFile(filepath.Join(resources, "CrossBoard.icns"), crossBoardMacIcon, 0644); err != nil {
		return fmt.Errorf("install app bundle icon: %w", err)
	}
	info := []byte(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>CFBundleExecutable</key><string>CrossBoard</string>
  <key>CFBundleIconFile</key><string>CrossBoard.icns</string>
  <key>CFBundleIdentifier</key><string>com.akash23q2.crossboard</string>
  <key>CFBundleName</key><string>CrossBoard</string>
  <key>CFBundlePackageType</key><string>APPL</string>
  <key>LSMinimumSystemVersion</key><string>10.13</string>
  <key>NSHighResolutionCapable</key><true/>
</dict>
</plist>
`)
	if err := os.WriteFile(filepath.Join(bundle, "Contents", "Info.plist"), info, 0644); err != nil {
		return fmt.Errorf("write app bundle metadata: %w", err)
	}
	return nil
}

func launchDesktopProcess(_ string, args []string) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return fmt.Errorf("locate user home directory: %w", err)
	}
	bundle := filepath.Join(home, "Applications", "CrossBoard.app")
	openArgs := []string{"-a", bundle, "--args"}
	openArgs = append(openArgs, args...)
	if err := exec.Command("/usr/bin/open", openArgs...).Run(); err != nil {
		return fmt.Errorf("open CrossBoard app bundle: %w", err)
	}
	return nil
}

func launchTerminalProcess(executable string) error {
	command := shellQuote(executable) + " --terminal"
	script := "tell application \"Terminal\" to do script " + appleScriptString(command)
	if output, err := exec.Command("/usr/bin/osascript", "-e", script).CombinedOutput(); err != nil {
		return fmt.Errorf("open Terminal: %w: %s", err, string(output))
	}
	return nil
}

func sameExecutablePath(left, right string) bool {
	leftAbs, leftErr := filepath.Abs(left)
	rightAbs, rightErr := filepath.Abs(right)
	return leftErr == nil && rightErr == nil && filepath.Clean(leftAbs) == filepath.Clean(rightAbs)
}

func shellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "'\\''") + "'"
}

func appleScriptString(value string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(value) + `"`
}

func copyExecutable(source, destination string) error {
	input, err := os.Open(source)
	if err != nil {
		return err
	}
	defer input.Close()
	temp, err := os.CreateTemp(filepath.Dir(destination), ".crossboard-*")
	if err != nil {
		return err
	}
	tempPath := temp.Name()
	defer os.Remove(tempPath)
	if _, err := input.WriteTo(temp); err != nil {
		temp.Close()
		return err
	}
	if err := temp.Chmod(0755); err != nil {
		temp.Close()
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	return os.Rename(tempPath, destination)
}
