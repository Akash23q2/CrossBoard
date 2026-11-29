package main

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

func TestCastScreenOff(t *testing.T) {
	tests := []struct {
		name          string
		url           string
		body          string
		wantScreenOff bool
		wantIsPotrait bool
	}{
		{name: "unset", url: "/cast/screen"},
		{name: "query enabled", url: "/cast/screen?screen_off=true", wantScreenOff: true},
		{name: "portrait query", url: "/cast/screen?is_potrait=true", wantIsPotrait: true},
		{name: "body options", url: "/cast/screen", body: `{"screen_off":true,"is_potrait":true}`, wantScreenOff: true, wantIsPotrait: true},
		{name: "query overrides body", url: "/cast/screen?screen_off=false&is_potrait=false", body: `{"screen_off":true,"is_potrait":true}`},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			request := httptest.NewRequest("POST", test.url, strings.NewReader(test.body))
			gotScreenOff, gotIsPotrait, err := castOptions(request)
			if err != nil {
				t.Fatalf("castOptions() error = %v", err)
			}
			if gotScreenOff != test.wantScreenOff || gotIsPotrait != test.wantIsPotrait {
				t.Errorf("castOptions() = (%t, %t), want (%t, %t)", gotScreenOff, gotIsPotrait, test.wantScreenOff, test.wantIsPotrait)
			}
		})
	}
}

func TestScrcpyArgs(t *testing.T) {
	tests := []struct {
		name        string
		packageName string
		screenOff   bool
		isPotrait   bool
		noAudio     bool
		want        []string
	}{
		{
			name:      "screen with screen off",
			screenOff: true,
			want:      []string{"--tcpip=192.168.1.20:2004", "--window-title=Pixel 9", "-S"},
		},
		{
			name:        "app without screen off",
			packageName: "com.example.app",
			want: []string{
				"--tcpip=192.168.1.20:2004",
				"--window-title=Example App",
				"--new-display=1920x1080/240",
				"--start-app=com.example.app",
			},
		},
		{
			name:        "portrait app omits landscape resolution",
			packageName: "com.example.app",
			isPotrait:   true,
			want: []string{
				"--tcpip=192.168.1.20:2004",
				"--window-title=Example App",
				"--new-display",
				"--start-app=com.example.app",
			},
		},
		{
			name:        "app with screen off",
			packageName: "com.example.app",
			screenOff:   true,
			noAudio:     true,
			want: []string{
				"--tcpip=192.168.1.20:2004",
				"--window-title=Example App",
				"--new-display=1920x1080/240",
				"--start-app=com.example.app",
				"-S",
				"--no-audio",
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			pairedDevice.Lock()
			previousApps := pairedDevice.apps
			pairedDevice.apps = []deviceApp{{Name: "Example App", Package: "com.example.app"}}
			pairedDevice.Unlock()
			pairingAuth.Lock()
			previousDeviceName := pairingAuth.deviceName
			pairingAuth.deviceName = "Pixel 9"
			pairingAuth.Unlock()
			t.Cleanup(func() {
				pairedDevice.Lock()
				pairedDevice.apps = previousApps
				pairedDevice.Unlock()
				pairingAuth.Lock()
				pairingAuth.deviceName = previousDeviceName
				pairingAuth.Unlock()
			})

			got := scrcpyArgs("192.168.1.20", test.packageName, test.screenOff, test.isPotrait, test.noAudio)
			if !reflect.DeepEqual(got, test.want) {
				t.Errorf("scrcpyArgs() = %v, want %v", got, test.want)
			}
		})
	}
}

func TestInstallCrossBoardAPKUsesDeviceAndResourcesDirectory(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake adb executable uses a POSIX shell script")
	}
	dir := t.TempDir()
	resourcesDir := filepath.Join(dir, "resources")
	if err := os.Mkdir(resourcesDir, 0700); err != nil {
		t.Fatal(err)
	}
	apkPath := filepath.Join(resourcesDir, "crossboard.apk")
	if err := os.WriteFile(apkPath, []byte("apk"), 0600); err != nil {
		t.Fatal(err)
	}
	argsPath := filepath.Join(dir, "adb-args")
	fakeADB := filepath.Join(dir, "adb")
	script := "#!/bin/sh\nprintf '%s\\n' \"$@\" > \"$CROSSBOARD_ADB_TEST_ARGS\"\n"
	if err := os.WriteFile(fakeADB, []byte(script), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	t.Setenv("CROSSBOARD_ADB_TEST_ARGS", argsPath)
	previousHome := appHome
	appHome = dir
	t.Cleanup(func() { appHome = previousHome })

	if err := installCrossBoardAPK("192.168.1.20:2004"); err != nil {
		t.Fatal(err)
	}
	args, err := os.ReadFile(argsPath)
	if err != nil {
		t.Fatal(err)
	}
	want := "-s\n192.168.1.20:2004\ninstall\n" + apkPath + "\n"
	if string(args) != want {
		t.Fatalf("adb install args = %q, want %q", args, want)
	}
}

func TestFindCrossBoardAPKSelectsUniqueAPKAndRejectsAmbiguousCandidates(t *testing.T) {
	dir := t.TempDir()
	previousHome := appHome
	appHome = dir
	t.Cleanup(func() { appHome = previousHome })
	resourcesDir := filepath.Join(dir, "resources")
	if err := os.Mkdir(resourcesDir, 0700); err != nil {
		t.Fatal(err)
	}
	first := filepath.Join(resourcesDir, "release.apk")
	if err := os.WriteFile(first, []byte("apk"), 0600); err != nil {
		t.Fatal(err)
	}
	if got, err := findCrossBoardAPK(); err != nil || got != first {
		t.Fatalf("findCrossBoardAPK() = (%q, %v), want %q", got, err, first)
	}
	if err := os.WriteFile(filepath.Join(resourcesDir, "debug.apk"), []byte("apk"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := findCrossBoardAPK(); err == nil || !strings.Contains(err.Error(), "multiple APK files") {
		t.Fatalf("ambiguous APK search error = %v, want multiple APK diagnostic", err)
	}
	canonical := filepath.Join(dir, "crossboard.apk")
	if err := os.WriteFile(canonical, []byte("apk"), 0600); err != nil {
		t.Fatal(err)
	}
	if got, err := findCrossBoardAPK(); err != nil || got != canonical {
		t.Fatalf("canonical APK lookup = (%q, %v), want %q", got, err, canonical)
	}
}

func TestADBUSBDeviceSerial(t *testing.T) {
	tests := []struct {
		name    string
		output  string
		want    string
		wantErr string
	}{
		{
			name:   "one authorized USB phone",
			output: "List of devices attached\nphone-serial device product:phone\n",
			want:   "phone-serial",
		},
		{
			name:    "no authorized USB phone",
			output:  "List of devices attached\nphone-serial unauthorized usb:1-1\n",
			wantErr: "no authorized USB ADB device",
		},
		{
			name:    "network devices are not USB phones",
			output:  "List of devices attached\n192.0.2.10:2004 device\n",
			wantErr: "no authorized USB ADB device",
		},
		{
			name:    "multiple USB phones",
			output:  "List of devices attached\nphone-one device\nphone-two device\n",
			wantErr: "multiple USB ADB devices",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := adbUSBDeviceSerial(test.output)
			if test.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), test.wantErr) {
					t.Fatalf("adbUSBDeviceSerial() error = %v, want text %q", err, test.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("adbUSBDeviceSerial() error = %v", err)
			}
			if got != test.want {
				t.Errorf("adbUSBDeviceSerial() = %q, want %q", got, test.want)
			}
		})
	}
}

func TestADBInterfaceIPv4(t *testing.T) {
	got, err := adbInterfaceIPv4("3: wlan0 inet 192.0.2.10/24 brd 192.0.2.255 scope global wlan0")
	if err != nil {
		t.Fatalf("adbInterfaceIPv4() error = %v", err)
	}
	if got != "192.0.2.10" {
		t.Errorf("adbInterfaceIPv4() = %q, want %q", got, "192.0.2.10")
	}
	if _, err := adbInterfaceIPv4("3: wlan0 inet 127.0.0.1/8 scope host wlan0"); err == nil {
		t.Fatal("adbInterfaceIPv4() accepted a loopback address")
	}
}
