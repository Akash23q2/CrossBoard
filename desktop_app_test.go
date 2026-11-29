package main

import (
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
)

func TestIsCrossBoardServerRunningRecognizesOlderIcon(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/crossboard_icon.ico", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "image/x-icon")
		_, _ = w.Write([]byte("previous CrossBoard icon"))
	})
	mux.HandleFunc("/apps-manager", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`<title>CrossBoard</title>`))
	})
	server := httptest.NewServer(mux)
	defer server.Close()

	_, portText, err := net.SplitHostPort(server.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		t.Fatal(err)
	}
	if !isCrossBoardServerRunning(port) {
		t.Fatal("CrossBoard server with an older icon was not recognized")
	}
}
