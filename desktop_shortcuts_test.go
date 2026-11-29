package main

import "testing"

func TestActiveCastDeviceUsesRegisteredAppIP(t *testing.T) {
	pairingAuth.Lock()
	previousActive := pairingAuth.deviceIP
	pairingAuth.deviceIP = "192.0.2.42"
	pairingAuth.Unlock()
	t.Cleanup(func() {
		pairingAuth.Lock()
		pairingAuth.deviceIP = previousActive
		pairingAuth.Unlock()
	})

	got, err := activeCastDeviceIP()
	if err != nil {
		t.Fatal(err)
	}
	if got != "192.0.2.42" {
		t.Fatalf("activeCastDeviceIP() = %q, want paired IP %q", got, "192.0.2.42")
	}
}

func TestActiveCastDeviceRequiresRegisteredIPv4(t *testing.T) {
	pairingAuth.Lock()
	previousActive := pairingAuth.deviceIP
	pairingAuth.deviceIP = ""
	pairingAuth.Unlock()
	t.Cleanup(func() {
		pairingAuth.Lock()
		pairingAuth.deviceIP = previousActive
		pairingAuth.Unlock()
	})

	if _, err := activeCastDeviceIP(); err == nil {
		t.Fatal("activeCastDeviceIP() accepted when no device is registered")
	}
}
