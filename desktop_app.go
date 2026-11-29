package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

var crossBoardServerState struct {
	sync.RWMutex
	server *http.Server
}

func setCrossBoardHTTPServer(server *http.Server) {
	crossBoardServerState.Lock()
	crossBoardServerState.server = server
	crossBoardServerState.Unlock()
}

func isCrossBoardServerRunning(port int) bool {
	client := &http.Client{Timeout: 250 * time.Millisecond}
	defer client.CloseIdleConnections()
	url := "http://" + net.JoinHostPort("127.0.0.1", fmt.Sprint(port)) + "/crossboard_icon.ico"
	response, err := client.Get(url)
	if err != nil {
		return false
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK || response.Header.Get("Content-Type") != "image/x-icon" {
		return crossBoardManagerPageAvailable(port, client)
	}
	icon, err := io.ReadAll(io.LimitReader(response.Body, int64(len(crossBoardIcon)+1)))
	if err == nil && bytes.Equal(icon, crossBoardIcon) {
		return true
	}
	return crossBoardManagerPageAvailable(port, client)
}

func crossBoardManagerPageAvailable(port int, client *http.Client) bool {
	url := "http://" + net.JoinHostPort("127.0.0.1", fmt.Sprint(port)) + "/apps-manager"
	response, err := client.Get(url)
	if err != nil {
		return false
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return false
	}
	page, err := io.ReadAll(io.LimitReader(response.Body, 1<<20))
	return err == nil && strings.Contains(string(page), "<title>CrossBoard</title>")
}

func shutdownCrossBoardHTTPServer() error {
	crossBoardServerState.RLock()
	server := crossBoardServerState.server
	crossBoardServerState.RUnlock()
	if server == nil {
		return fmt.Errorf("CrossBoard HTTP server is not running")
	}
	go func() {
		time.Sleep(100 * time.Millisecond)
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = server.Shutdown(ctx)
	}()
	return nil
}
