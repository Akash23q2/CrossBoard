//go:build !linux && !windows && !darwin

package main

func registerDesktopApp(string) error {
	return nil
}

func desktopSessionAvailable() bool {
	return false
}

func shouldDetachDesktopProcess(interactiveTerminal bool) bool {
	return interactiveTerminal
}

func launchDesktopProcess(string, []string) error {
	return nil
}

func launchTerminalProcess(string) error {
	return nil
}
