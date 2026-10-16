package main

import "testing"

func TestActiveCastDeviceUsesRegisteredAppIP(t *testing.T) {
	pairedDevice.Lock()
	previousActive := pairedDevice.ip
	pairedDevice.ip = "192.0.2.42"
	pairedDevice.Unlock()
	t.Cleanup(func() {
		pairedDevice.Lock()
		pairedDevice.ip = previousActive
		pairedDevice.Unlock()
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
	pairedDevice.Lock()
	previousActive := pairedDevice.ip
	pairedDevice.ip = ""
	pairedDevice.Unlock()
	t.Cleanup(func() {
		pairedDevice.Lock()
		pairedDevice.ip = previousActive
		pairedDevice.Unlock()
	})

	if _, err := activeCastDeviceIP(); err == nil {
		t.Fatal("activeCastDeviceIP() accepted when no device is registered")
	}
}
