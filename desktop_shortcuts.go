package main

import (
	"fmt"
	"net"
	"sync"
)

var serverURLs = struct {
	sync.RWMutex
	tunnel string
	lan    string
}{}

func setServerURLs(tunnel, lan string) {
	serverURLs.Lock()
	serverURLs.tunnel = tunnel
	serverURLs.lan = lan
	serverURLs.Unlock()
}

func getServerURLs() (string, string) {
	serverURLs.RLock()
	defer serverURLs.RUnlock()
	return serverURLs.tunnel, serverURLs.lan
}

func refreshQRCodes() {
	serverURLs.RLock()
	tunnel, lan := serverURLs.tunnel, serverURLs.lan
	serverURLs.RUnlock()
	if tunnel == "" && lan == "" {
		appLogf("QR refresh requested, but no server URL is available")
		return
	}
	if tunnel != "" {
		appLogf("reprinting tunnel QR code for %s", tunnel)
		generateQr(tunnel)
	}
	if lan != "" {
		appLogf("reprinting local network QR code for %s", lan)
		generateQr(lan)
	}
}

func castActiveAppDevice() error {
	ip, err := discoverActiveCastDeviceIP(discoverPairedAndroidDevice)
	if err != nil {
		return err
	}
	if err := startScrcpy(ip, "", false, false); err != nil {
		return fmt.Errorf("could not start scrcpy for app device %s: %w", ip, err)
	}
	appLogf("started scrcpy for paired app device %s on ADB TCP port %s", ip, scrcpyTCPPort)
	return nil
}

func discoverActiveCastDeviceIP(discover func() (bool, error)) (string, error) {
	found, err := discover()
	if err != nil {
		return "", fmt.Errorf("could not refresh the paired app device address before casting: %w", err)
	}
	if !found {
		return "", fmt.Errorf("could not find the paired app device on the current local network; reconnect the phone to Wi-Fi and try again")
	}
	return activeCastDeviceIP()
}

func activeCastDeviceIP() (string, error) {
	device, ok := activeDevice()
	if !ok {
		return "", fmt.Errorf("no app device is paired; press p in the terminal to pair one")
	}
	ip := net.ParseIP(device.IP)
	if ip == nil || ip.To4() == nil {
		return "", fmt.Errorf("paired app device IP %q is not IPv4; scrcpy requires IPv4", device.IP)
	}
	return ip.To4().String(), nil
}
