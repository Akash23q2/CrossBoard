// imports
package main

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"

	"golang.org/x/term"
)

var appHome string

func main() {
	var err error
	desktopMode := false
	terminalMode := false
	desktopChild := false
	for _, arg := range os.Args[1:] {
		switch arg {
		case "--desktop":
			desktopMode = true
		case "--terminal":
			terminalMode = true
		case "--desktop-child":
			desktopChild = true
		}
	}
	interactiveTerminal := term.IsTerminal(int(os.Stdin.Fd())) && term.IsTerminal(int(os.Stdout.Fd()))
	if terminalMode {
		desktopMode = false
	}
	if err := loadAppConfig(); err != nil {
		appLogf("could not load configuration; using defaults: %v", err)
	}
	serverListenPort = currentAppConfig().ServerPort
	executablePath, err := os.Executable()
	if err != nil {
		appLogf("could not get executable path: %v", err)
		return
	}
	if desktopMode || desktopSessionAvailable() {
		if err := registerDesktopApp(executablePath); err != nil {
			appLogf("could not register CrossBoard in the desktop app launcher: %v", err)
		}
	}
	if !interactiveTerminal && desktopSessionAvailable() && !desktopChild {
		if err := launchTerminalProcess(executablePath); err != nil {
			fmt.Fprintf(os.Stderr, "CrossBoard: could not open a terminal window: %v\n", err)
			return
		}
		return
	}
	if !desktopMode && interactiveTerminal && isCrossBoardServerRunning(serverListenPort) {
		terminalDashboardActive.Store(true)
		if err := runTerminalDashboardNotice("CrossBoard is already running"); err != nil {
			fmt.Fprintf(os.Stderr, "CrossBoard: terminal dashboard stopped: %v\n", err)
		}
		terminalDashboardActive.Store(false)
		return
	}
	if desktopMode && !desktopChild && shouldDetachDesktopProcess(interactiveTerminal) {
		if err := launchDesktopProcess(executablePath, []string{"--desktop", "--desktop-child"}); err != nil {
			appLogf("could not detach CrossBoard desktop app: %v", err)
		} else {
			return
		}
	}
	if desktopMode && isCrossBoardServerRunning(serverListenPort) {
		if err := openDeviceAppManagerWindow(); err != nil {
			appLogf("could not open CrossBoard desktop window: %v", err)
		}
		return
	}
	if err := loadPairingAuthState(); err != nil {
		appLogf("could not initialize pairing authentication: %v", err)
		return
	}
	if err := loadDeviceAppState(); err != nil {
		appLogf("could not load paired app state: %v", err)
	}
	appHome = filepath.Dir(executablePath)
	initializeFileBrowserDir(appHome)
	// fmt.Println("App home directory:", appHome)
	startKeyBindingListener()
	//register routes
	http.HandleFunc("/pair", pairHandler)
	http.HandleFunc("/web-access", webAccessHandler)
	http.HandleFunc("/discover", discoverHandler)
	http.HandleFunc("/crossboard_icon.ico", appIconHandler)
	http.HandleFunc("/crossboard_icon.png", appIconHandler)
	http.HandleFunc("/health", getHealth)
	http.HandleFunc("/platform", getPlatform)
	http.HandleFunc("/clipboard", getClipboard)
	http.HandleFunc("/clipboard/send", sendClipboard)
	http.HandleFunc("/device-apps", deviceAppsHandler)
	http.HandleFunc("/device-apps/", deviceAppsHandler)
	http.HandleFunc("/help", helpPage)
	http.HandleFunc("/settings", settingsPage)
	http.HandleFunc("/api/config", appConfigHandler)
	http.HandleFunc("/logs", logsPage)
	http.HandleFunc("/api/logs", getAppLogs)
	http.HandleFunc("/ws", wsHandler)
	http.HandleFunc("/getfile/", getFile)
	http.HandleFunc("/listfiles", listFiles)
	http.HandleFunc("/uploadfile", uploadFile)
	http.HandleFunc("/cast/", castHandler)
	http.HandleFunc("/", root) // Register "/" LAST so specific routes take priority
	http.HandleFunc("/cast/apps-info", deviceAppsHandler)
	http.HandleFunc("/pushnotification", pushNotificationHandler)

	http.HandleFunc("/apps-manager", deviceAppManagerPage)
	http.HandleFunc("/apps-manager/open", deviceAppManagerOpenHandler)
	http.HandleFunc("/api/device-apps-view", deviceAppsViewHandler)
	http.HandleFunc("/apps-manager/launch", deviceAppLaunchHandler)
	http.HandleFunc("/apps-manager/stop", deviceAppStopHandler)
	http.HandleFunc("/apps-manager/refresh-apps", deviceAppRefreshHandler)
	http.HandleFunc("/apps-manager/exit", deviceAppExitHandler)
	http.HandleFunc("/api/scrcpy-status", scrcpyStatusHandler)

	//start the server
	appLogf("starting CrossBoard server")
	tunnelURL, lanURL := handleTunneling()
	if tunnelURL != "" {
		appLogf("tunnel URL: %s", tunnelURL)
	}
	if lanURL != "" {
		appLogf("local network URL: %s", lanURL)
	}
	setServerURLs(tunnelURL, lanURL)
	if !interactiveTerminal || desktopMode {
		refreshQRCodes()
	}

	serverErrors := make(chan error, 1)
	listener, err := net.Listen("tcp", fmt.Sprintf("0.0.0.0:%d", serverListenPort))
	if err != nil {
		appLogf("could not start CrossBoard HTTP server: %v", err)
		if interactiveTerminal && !desktopMode {
			terminalDashboardActive.Store(true)
			if dashboardErr := runTerminalDashboardNotice(fmt.Sprintf("Cannot start CrossBoard server: %v", err)); dashboardErr != nil {
				fmt.Fprintf(os.Stderr, "CrossBoard: terminal dashboard stopped: %v\n", dashboardErr)
			}
			terminalDashboardActive.Store(false)
		}
		return
	}
	go func() {
		if err := listenForLANDiscovery(); err != nil {
			appLogf("LAN discovery listener stopped: %v", err)
		}
	}()
	go runLANDeviceDiscovery()
	server := &http.Server{Handler: authenticateRequests(http.DefaultServeMux)}
	setCrossBoardHTTPServer(server)
	go func() {
		serverErrors <- server.Serve(listener)
	}()

	if desktopMode {
		if err := openDeviceAppManagerWindow(); err != nil {
			appLogf("could not open CrossBoard desktop window: %v", err)
			_ = listener.Close()
			return
		}
	} else if interactiveTerminal {
		terminalDashboardActive.Store(true)
		if err := runTerminalDashboard(serverErrors); err != nil {
			terminalDashboardActive.Store(false)
			appLogf("terminal dashboard stopped: %v", err)
		}
		return
	}

	if err := <-serverErrors; err != nil && !errors.Is(err, http.ErrServerClosed) {
		appLogf("HTTP server stopped: %v", err)
	}

}
