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

func TestDiscoverActiveCastDeviceIPUsesFreshDiscoveryAddress(t *testing.T) {
	pairingAuth.Lock()
	previousActive := pairingAuth.deviceIP
	pairingAuth.deviceIP = "10.71.19.179"
	pairingAuth.Unlock()
	t.Cleanup(func() {
		pairingAuth.Lock()
		pairingAuth.deviceIP = previousActive
		pairingAuth.Unlock()
	})

	got, err := discoverActiveCastDeviceIP(func() (bool, error) {
		pairingAuth.Lock()
		pairingAuth.deviceIP = "10.71.19.200"
		pairingAuth.Unlock()
		return true, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if got != "10.71.19.200" {
		t.Fatalf("discovered cast IP = %q, want refreshed address", got)
	}
}

func TestDiscoverActiveCastDeviceIPDoesNotFallBackToStaleAddress(t *testing.T) {
	pairingAuth.Lock()
	previousActive := pairingAuth.deviceIP
	pairingAuth.deviceIP = "10.71.19.179"
	pairingAuth.Unlock()
	t.Cleanup(func() {
		pairingAuth.Lock()
		pairingAuth.deviceIP = previousActive
		pairingAuth.Unlock()
	})

	if _, err := discoverActiveCastDeviceIP(func() (bool, error) {
		return false, nil
	}); err == nil {
		t.Fatal("cast IP resolution should fail instead of using the remembered address when discovery finds no phone")
	}
}
