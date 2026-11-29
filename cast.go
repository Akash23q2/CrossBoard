package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

const scrcpyTCPPort = "2004"

var androidPackageName = regexp.MustCompile(`^[A-Za-z0-9_]+(\.[A-Za-z0-9_]+)+$`)
var scrcpyProcesses = struct {
	sync.Mutex
	active map[int]*os.Process
}{active: make(map[int]*os.Process)}

func castHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	path := strings.TrimPrefix(r.URL.Path, "/cast/")
	if path == "stop" {
		stopScrcpy(w)
		return
	}

	screenOff, isPotrait, err := castOptions(r)
	if err != nil {
		http.Error(w, "invalid screen_off value", http.StatusBadRequest)
		return
	}

	ip, err := requestingIPv4(r)
	if err != nil {
		http.Error(w, "requesting device must connect over IPv4", http.StatusBadRequest)
		return
	}

	packageName := ""
	switch {
	case path == "screen":
	case androidPackageName.MatchString(path):
		packageName = path
	default:
		http.NotFound(w, r)
		return
	}

	if err := startScrcpy(ip, packageName, screenOff, isPotrait); err != nil {
		writeCastError(w, http.StatusServiceUnavailable, "scrcpy_start_failed", err.Error())
		return
	}

	w.WriteHeader(http.StatusAccepted)
	_, _ = w.Write([]byte("scrcpy started"))
}

func castOptions(r *http.Request) (bool, bool, error) {
	var body struct {
		ScreenOff *bool `json:"screen_off"`
		IsPotrait *bool `json:"is_potrait"`
	}
	if r.Body != nil {
		decoder := json.NewDecoder(io.LimitReader(r.Body, 1<<20))
		if err := decoder.Decode(&body); err != nil && !errors.Is(err, io.EOF) {
			return false, false, err
		}
	}
	screenOff := body.ScreenOff != nil && *body.ScreenOff
	isPotrait := body.IsPotrait != nil && *body.IsPotrait
	var err error
	if values, exists := r.URL.Query()["screen_off"]; exists {
		screenOff, err = parseCastBool(values)
		if err != nil {
			return false, false, err
		}
	}
	if values, exists := r.URL.Query()["is_potrait"]; exists {
		isPotrait, err = parseCastBool(values)
		if err != nil {
			return false, false, err
		}
	}
	return screenOff, isPotrait, nil
}

func parseCastBool(values []string) (bool, error) {
	if len(values) != 1 {
		return false, fmt.Errorf("boolean option must be specified once")
	}
	return strconv.ParseBool(values[0])
}

func scrcpyArgs(ip, packageName string, screenOff, isPotrait, noAudio bool) []string {
	windowTitle := "CrossBoard"
	if packageName != "" {
		windowTitle = cachedDeviceAppName(packageName)
		if windowTitle == "" {
			windowTitle = packageName
		}
	} else {
		pairingAuth.RLock()
		deviceName := strings.TrimSpace(pairingAuth.deviceName)
		pairingAuth.RUnlock()
		if deviceName != "" {
			windowTitle = deviceName
		}
	}
	args := []string{
		"--tcpip=" + net.JoinHostPort(ip, scrcpyTCPPort),
		"--window-title=" + windowTitle,
	}
	if packageName != "" {
		if isPotrait {
			args = append(args, "--new-display")
		} else {
			args = append(args, "--new-display=1920x1080/240")
		}
		args = append(args, "--start-app="+packageName)
	}
	if screenOff {
		args = append(args, "-S")
	}
	if noAudio {
		args = append(args, "--no-audio")
	}
	return args
}

func ensureADBConnected(ip string) error {
	device := net.JoinHostPort(ip, scrcpyTCPPort)
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(currentAppConfig().ADBConnectTimeout)*time.Second)
	defer cancel()

	connect := exec.CommandContext(ctx, "adb", "connect", device)
	if output, err := connect.CombinedOutput(); err != nil {
		return fmt.Errorf("ADB could not connect to %s: %s", device, strings.TrimSpace(string(output)))
	}

	state := exec.CommandContext(ctx, "adb", "-s", device, "get-state")
	if output, err := state.CombinedOutput(); err != nil || strings.TrimSpace(string(output)) != "device" {
		return fmt.Errorf("ADB device %s is not ready: %s", device, strings.TrimSpace(string(output)))
	}
	return nil
}

func setupADBForScrcpy() (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(currentAppConfig().ADBConnectTimeout)*time.Second)
	defer cancel()

	devicesOutput, err := exec.CommandContext(ctx, "adb", "devices").CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("could not list ADB devices: %s", commandOutput(err, devicesOutput))
	}
	serial, err := adbUSBDeviceSerial(string(devicesOutput))
	if err != nil {
		return "", err
	}

	ipOutput, err := exec.CommandContext(ctx, "adb", "-s", serial, "shell", "ip", "-o", "-4", "addr", "show", "wlan0").CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("could not find the phone's Wi-Fi IP; connect it to Wi-Fi and try again: %s", commandOutput(err, ipOutput))
	}
	ip, err := adbInterfaceIPv4(string(ipOutput))
	if err != nil {
		return "", err
	}

	tcpipOutput, err := exec.CommandContext(ctx, "adb", "-s", serial, "tcpip", scrcpyTCPPort).CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("could not enable ADB TCP on port %s: %s", scrcpyTCPPort, commandOutput(err, tcpipOutput))
	}
	device := net.JoinHostPort(ip, scrcpyTCPPort)
	connectOutput, err := exec.CommandContext(ctx, "adb", "connect", device).CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("could not connect to %s: %s", device, commandOutput(err, connectOutput))
	}
	if err := ensureADBConnected(ip); err != nil {
		return "", err
	}
	return device, nil
}

func installCrossBoardAPK(device string) error {
	apkPath, err := findCrossBoardAPK()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	output, err := exec.CommandContext(ctx, "adb", "-s", device, "install", apkPath).CombinedOutput()
	if err != nil {
		return fmt.Errorf("could not install %s: %s", filepath.Base(apkPath), commandOutput(err, output))
	}
	return nil
}

func findCrossBoardAPK() (string, error) {
	directories := []string{filepath.Join(appHome, "resources"), filepath.Join(appHome, "..", "Resources"), appHome}
	var fallback []string
	for _, directory := range directories {
		entries, err := os.ReadDir(directory)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return "", fmt.Errorf("could not search for an APK in %s: %w", directory, err)
		}
		for _, entry := range entries {
			if entry.IsDir() || !strings.EqualFold(filepath.Ext(entry.Name()), ".apk") {
				continue
			}
			info, err := entry.Info()
			if err != nil {
				return "", fmt.Errorf("could not inspect APK %s: %w", filepath.Join(directory, entry.Name()), err)
			}
			if !info.Mode().IsRegular() {
				continue
			}
			path := filepath.Join(directory, entry.Name())
			if strings.EqualFold(entry.Name(), "crossboard.apk") {
				return path, nil
			}
			fallback = append(fallback, path)
		}
	}
	if len(fallback) == 1 {
		return fallback[0], nil
	}
	if len(fallback) > 1 {
		return "", fmt.Errorf("multiple APK files found; keep one APK or name the intended package crossboard.apk")
	}
	return "", fmt.Errorf("no APK found; put crossboard.apk or a single .apk file beside the CrossBoard executable or in its resources directory")
}

func adbUSBDeviceSerial(output string) (string, error) {
	var serials []string
	for _, line := range strings.Split(output, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 || fields[1] != "device" || strings.Contains(fields[0], ":") {
			continue
		}
		serials = append(serials, fields[0])
	}
	switch len(serials) {
	case 0:
		return "", fmt.Errorf("no authorized USB ADB device found; connect the phone by USB and allow its debugging prompt")
	case 1:
		return serials[0], nil
	default:
		return "", fmt.Errorf("multiple USB ADB devices found; disconnect all but the phone you want to configure")
	}
}

func adbInterfaceIPv4(output string) (string, error) {
	fields := strings.Fields(output)
	for i := 0; i+1 < len(fields); i++ {
		if fields[i] != "inet" {
			continue
		}
		ip, _, _ := strings.Cut(fields[i+1], "/")
		parsed := net.ParseIP(ip)
		if parsed != nil && parsed.To4() != nil && !parsed.IsLoopback() {
			return parsed.To4().String(), nil
		}
	}
	return "", fmt.Errorf("no usable IPv4 address found on the phone's wlan0 interface; connect it to Wi-Fi and try again")
}

func commandOutput(err error, output []byte) string {
	if message := strings.TrimSpace(string(output)); message != "" {
		return message
	}
	return err.Error()
}

type scrcpyLaunchOptions struct {
	Package   string // empty = mirror the entire screen
	ScreenOff bool
	Portrait  bool
	NoAudio   bool
}

func startScrcpy(ip, packageName string, screenOff, isPotrait bool) error {
	return startScrcpyWithOptions(ip, scrcpyLaunchOptions{
		Package:   packageName,
		ScreenOff: screenOff,
		Portrait:  isPotrait,
	})
}

func startScrcpyWithOptions(ip string, opts scrcpyLaunchOptions) error {
	if err := ensureADBConnected(ip); err != nil {
		return fmt.Errorf("ADB connection failed: %w", err)
	}
	scrcpyProcesses.Lock()
	// A second session is always muted, as before, so audio is not duplicated.
	noAudio := opts.NoAudio || len(scrcpyProcesses.active) > 0
	args := scrcpyArgs(ip, opts.Package, opts.ScreenOff, opts.Portrait, noAudio)
	cmd := exec.Command("scrcpy", args...)
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard
	if err := cmd.Start(); err != nil {
		scrcpyProcesses.Unlock()
		appLogf("could not start scrcpy: %v", err)
		return err
	}
	scrcpyProcesses.active[cmd.Process.Pid] = cmd.Process
	scrcpyProcesses.Unlock()
	go func() {
		defer func() {
			scrcpyProcesses.Lock()
			delete(scrcpyProcesses.active, cmd.Process.Pid)
			scrcpyProcesses.Unlock()
		}()
		_ = cmd.Wait()
	}()
	return nil
}

func activeScrcpyCount() int {
	scrcpyProcesses.Lock()
	defer scrcpyProcesses.Unlock()
	return len(scrcpyProcesses.active)
}

// stopAllScrcpy asks every tracked scrcpy process to exit, then force-kills
// any that are still running after a short grace period.
func stopAllScrcpy() (int, error) {
	scrcpyProcesses.Lock()
	processes := make([]*os.Process, 0, len(scrcpyProcesses.active))
	for _, process := range scrcpyProcesses.active {
		processes = append(processes, process)
	}
	scrcpyProcesses.Unlock()

	var stopErrors []string
	for _, process := range processes {
		if err := process.Signal(os.Interrupt); err != nil && !errors.Is(err, os.ErrProcessDone) {
			// Interrupt is not supported on every platform; fall back to Kill.
			if killErr := process.Kill(); killErr != nil && !errors.Is(killErr, os.ErrProcessDone) {
				stopErrors = append(stopErrors, killErr.Error())
			}
		}
	}
	if len(processes) > 0 {
		go func() {
			time.Sleep(3 * time.Second)
			scrcpyProcesses.Lock()
			defer scrcpyProcesses.Unlock()
			for _, process := range processes {
				if _, stillRunning := scrcpyProcesses.active[process.Pid]; stillRunning {
					_ = process.Kill()
				}
			}
		}()
	}
	if len(stopErrors) > 0 {
		return len(processes), errors.New(strings.Join(stopErrors, "; "))
	}
	return len(processes), nil
}

func stopScrcpy(w http.ResponseWriter) {
	count, err := stopAllScrcpy()
	if err != nil {
		writeCastError(w, http.StatusInternalServerError, "stop_failed", err.Error())
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]any{
		"success": true,
		"message": "scrcpy stop signal sent",
		"stopped": count,
	})
}

func writeCastError(w http.ResponseWriter, status int, code, message string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{
		"error":   code,
		"message": message,
	})
}

func requestingIPv4(r *http.Request) (string, error) {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	ip := net.ParseIP(host)
	if ip == nil || ip.To4() == nil {
		return "", fmt.Errorf("invalid IPv4 peer address %q", host)
	}
	return ip.To4().String(), nil
}
