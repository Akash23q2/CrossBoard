package main

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/net/ipv4"
)

const (
	discoveryUDPPort       = 45454
	discoveryMagic         = "CROSSBOARD_DISCOVER_V1"
	discoveryReadTimeout   = 180 * time.Millisecond
	discoveryHTTPTimeout   = 700 * time.Millisecond
	discoveryScanInterval  = 45 * time.Second
	discoveryWorkerCount   = 32
	discoverySubnetLimit   = 8
	maxDiscoveryRequest    = 4 << 10
	maxDiscoveryReplyBytes = 16 << 10
)

type discoveryProbe struct {
	Type     string `json:"type"`
	Magic    string `json:"magic"`
	Role     string `json:"role"`
	Platform string `json:"platform,omitempty"`
}

type androidDiscoveryResponse struct {
	App           string `json:"app"`
	Role          string `json:"role"`
	Platform      string `json:"platform"`
	DeviceName    string `json:"device_name"`
	IsApp         bool   `json:"is_app"`
	ListeningPort int    `json:"listening_port"`
	Paired        bool   `json:"paired"`
	Token         string `json:"token"`
	TokenType     string `json:"token_type"`
}

type discoveryResponse struct {
	Status       string `json:"status,omitempty"`
	App          string `json:"app"`
	Role         string `json:"role"`
	Name         string `json:"name"`
	Platform     string `json:"platform"`
	Port         int    `json:"port,omitempty"`
	Paired       bool   `json:"paired"`
	Authorized   bool   `json:"authorized,omitempty"`
	AccessDenied bool   `json:"access_denied,omitempty"`
	Error        string `json:"error,omitempty"`
}

func discoverHandler(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/discover" {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodPost {
		w.Header().Set("Allow", "GET, POST")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if r.Method == http.MethodPost {
		if _, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxDiscoveryRequest)); err != nil {
			http.Error(w, "discovery request exceeds 4 KiB", http.StatusRequestEntityTooLarge)
			return
		}
	}
	if !isAppRequest(r) {
		http.Error(w, "is_app and X-Is-App headers are required", http.StatusBadRequest)
		return
	}
	ip, err := requestIP(r)
	if err != nil || !isRFC1918IPv4(ip) {
		http.Error(w, "discovery is available only to private IPv4 clients", http.StatusForbidden)
		return
	}
	response := localServerDiscoveryResponse()
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	token, hasToken := bearerToken(r.Header.Get("Authorization"))
	if !hasToken {
		response.Status = "error"
		response.AccessDenied = true
		response.Error = "Access denied. Pair with this device first."
		writeDiscoveryResponse(w, http.StatusOK, response)
		return
	}
	claims, err := verifyPairTokenClaims(token)
	if err != nil {
		response.Status = "error"
		response.AccessDenied = true
		response.Error = "Access denied. Pair with this device first."
		writeDiscoveryResponse(w, http.StatusForbidden, response)
		return
	}
	devicePort, err := discoveryDevicePort(r.Header.Get("X-Device-Port"))
	if err != nil {
		http.Error(w, "X-Device-Port must be between 1 and 65535", http.StatusBadRequest)
		return
	}
	deviceName := strings.TrimSpace(r.Header.Get("X-Device-Name"))
	current, err := refreshAuthenticatedDeviceAddress(claims, ip, devicePort, deviceName, "android")
	if err != nil {
		appLogf("could not update authenticated device address: %v", err)
		writeDiscoveryResponse(w, http.StatusInternalServerError, discoveryResponse{
			Status: "error", App: response.App, Role: response.Role, Name: response.Name,
			Platform: response.Platform, Port: response.Port, Paired: false,
			AccessDenied: true, Error: "Could not update paired device address.",
		})
		return
	}
	if !current {
		response.Status = "error"
		response.AccessDenied = true
		response.Error = "Access denied. Pair with this device first."
		writeDiscoveryResponse(w, http.StatusForbidden, response)
		return
	}
	response.Status = "ok"
	response.Paired = true
	response.Authorized = true
	writeDiscoveryResponse(w, http.StatusOK, response)
}

func writeDiscoveryResponse(w http.ResponseWriter, status int, response discoveryResponse) {
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(response); err != nil {
		appLogf("could not write discovery response: %v", err)
	}
}

func localServerDiscoveryResponse() discoveryResponse {
	name, err := os.Hostname()
	if err != nil || strings.TrimSpace(name) == "" {
		name = "CrossBoard PC"
	}
	return discoveryResponse{
		Status:   "ok",
		App:      "CrossBoard",
		Role:     "server",
		Name:     name,
		Platform: runtime.GOOS,
		Port:     serverListenPort,
	}
}

func discoveryDevicePort(value string) (int, error) {
	if strings.TrimSpace(value) == "" {
		return 0, nil
	}
	port, err := strconv.Atoi(strings.TrimSpace(value))
	if err != nil || port < 1 || port > 65535 {
		return 0, fmt.Errorf("invalid device port")
	}
	return port, nil
}

func bearerToken(value string) (string, bool) {
	scheme, token, ok := strings.Cut(strings.TrimSpace(value), " ")
	token = strings.TrimSpace(token)
	return token, ok && strings.EqualFold(scheme, "Bearer") && token != ""
}

func listenForLANDiscovery() error {
	address := &net.UDPAddr{IP: net.IPv4zero, Port: discoveryUDPPort}
	connection, err := net.ListenUDP("udp4", address)
	if err != nil {
		return err
	}
	defer connection.Close()
	packetConnection := ipv4.NewPacketConn(connection)
	if err := packetConnection.SetControlMessage(ipv4.FlagDst, true); err != nil {
		return err
	}

	buffer := make([]byte, 2048)
	for {
		count, control, remote, err := packetConnection.ReadFrom(buffer)
		if err != nil {
			return err
		}
		remoteUDP, ok := remote.(*net.UDPAddr)
		if !ok || !isRFC1918IPv4(remoteUDP.IP.String()) {
			continue
		}
		var probe discoveryProbe
		if err := json.Unmarshal(buffer[:count], &probe); err != nil {
			continue
		}
		if probe.Type == "crossboard_discover" && probe.Magic == discoveryMagic && probe.Role == "client" {
			response, err := json.Marshal(localServerDiscoveryResponse())
			if err != nil {
				appLogf("could not encode UDP discovery response: %v", err)
				continue
			}
			if _, err := connection.WriteToUDP(response, remoteUDP); err != nil {
				appLogf("could not send UDP discovery response: %v", err)
			}
			continue
		}
		var androidResponse androidDiscoveryResponse
		if json.Unmarshal(buffer[:count], &androidResponse) != nil ||
			!strings.EqualFold(androidResponse.App, "CrossBoard") ||
			!strings.EqualFold(androidResponse.Role, "client") ||
			!isPrivateUnicastDestination(control.Dst) {
			continue
		}
		acceptAndroidDiscoveryResponse(buffer[:count], remoteUDP.IP.String())
	}
}

func acceptAndroidDiscoveryResponse(content []byte, ip string) bool {
	if !isRFC1918IPv4(ip) {
		return false
	}
	var response androidDiscoveryResponse
	if err := json.Unmarshal(content, &response); err != nil ||
		!strings.EqualFold(response.App, "CrossBoard") ||
		!strings.EqualFold(response.Role, "client") ||
		!response.IsApp || !response.Paired ||
		!strings.EqualFold(response.TokenType, "Bearer") ||
		response.ListeningPort < 1 || response.ListeningPort > 65535 ||
		strings.TrimSpace(response.Token) == "" {
		return false
	}
	claims, err := verifyPairTokenClaims(response.Token)
	if err != nil {
		return false
	}
	current, err := refreshAuthenticatedDeviceAddress(claims, ip, response.ListeningPort, response.DeviceName, response.Platform)
	if err != nil {
		appLogf("could not update discovered paired device address: %v", err)
		return false
	}
	return current
}

func isPrivateUnicastDestination(destination net.IP) bool {
	if destination == nil || !isRFC1918IPv4(destination.String()) {
		return false
	}
	interfaces, err := net.Interfaces()
	if err != nil {
		return false
	}
	for _, networkInterface := range interfaces {
		addresses, err := networkInterface.Addrs()
		if err != nil {
			continue
		}
		for _, address := range addresses {
			ip, _, err := net.ParseCIDR(address.String())
			if err == nil && ip.Equal(destination) {
				return true
			}
		}
	}
	return false
}

type privateLANSubnet struct {
	LocalIP   net.IP
	Broadcast net.IP
	Hosts     []string
}

func runLANDeviceDiscovery() {
	for {
		if err := discoverPairedAndroidDevices(); err != nil {
			appLogf("LAN device discovery failed: %v", err)
		}
		time.Sleep(discoveryScanInterval)
	}
}

func discoverPairedAndroidDevices() error {
	_, err := discoverPairedAndroidDevice()
	return err
}

func discoverPairedAndroidDevice() (bool, error) {
	subnets, err := privateLANSubnets()
	if err != nil {
		return false, err
	}
	if len(subnets) == 0 {
		return false, nil
	}
	for _, subnet := range subnets {
		if discoverAndroidByUDP(subnet) {
			return true, nil
		}
	}
	return discoverAndroidByHTTP(subnets)
}

func privateLANSubnets() ([]privateLANSubnet, error) {
	interfaces, err := net.Interfaces()
	if err != nil {
		return nil, fmt.Errorf("list network interfaces: %w", err)
	}
	subnets := make(map[string]privateLANSubnet)
	for _, networkInterface := range interfaces {
		if networkInterface.Flags&net.FlagUp == 0 || networkInterface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addresses, err := networkInterface.Addrs()
		if err != nil {
			continue
		}
		for _, address := range addresses {
			localIP, network, err := net.ParseCIDR(address.String())
			if err != nil || localIP.To4() == nil || !isRFC1918IPv4(localIP.String()) {
				continue
			}
			ipv4Local := localIP.To4()
			ones, _ := network.Mask.Size()
			mask := network.Mask
			if ones < 24 {
				mask = net.CIDRMask(24, 32)
			}
			if ones > 30 {
				continue
			}
			networkIP := ipv4Local.Mask(mask)
			key := (&net.IPNet{IP: networkIP, Mask: mask}).String()
			if _, exists := subnets[key]; exists {
				continue
			}
			base := binary.BigEndian.Uint32(networkIP)
			maskValue := binary.BigEndian.Uint32(mask)
			last := base | ^maskValue
			hosts := make([]string, 0, min(int(last-base)-1, 254))
			for value := base + 1; value < last; value++ {
				candidate := make(net.IP, net.IPv4len)
				binary.BigEndian.PutUint32(candidate, value)
				if candidate.Equal(ipv4Local) {
					continue
				}
				hosts = append(hosts, candidate.String())
			}
			sort.Strings(hosts)
			broadcast := make(net.IP, net.IPv4len)
			binary.BigEndian.PutUint32(broadcast, last)
			subnets[key] = privateLANSubnet{
				LocalIP:   append(net.IP(nil), ipv4Local...),
				Broadcast: broadcast,
				Hosts:     hosts,
			}
			if len(subnets) >= discoverySubnetLimit {
				break
			}
		}
		if len(subnets) >= discoverySubnetLimit {
			break
		}
	}
	keys := make([]string, 0, len(subnets))
	for key := range subnets {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	result := make([]privateLANSubnet, 0, len(keys))
	for _, key := range keys {
		result = append(result, subnets[key])
	}
	return result, nil
}

func discoverAndroidByUDP(subnet privateLANSubnet) bool {
	connection, err := net.ListenUDP("udp4", &net.UDPAddr{IP: subnet.LocalIP})
	if err != nil {
		return false
	}
	defer connection.Close()
	packetConnection := ipv4.NewPacketConn(connection)
	if err := packetConnection.SetControlMessage(ipv4.FlagDst, true); err != nil {
		return false
	}
	probe, err := json.Marshal(discoveryProbe{
		Type:  "crossboard_discover",
		Magic: discoveryMagic,
		Role:  "server",
	})
	if err != nil {
		return false
	}
	if _, err := connection.WriteToUDP(probe, &net.UDPAddr{IP: subnet.Broadcast, Port: discoveryUDPPort}); err != nil {
		return false
	}
	if err := connection.SetReadDeadline(time.Now().Add(discoveryReadTimeout)); err != nil {
		return false
	}
	buffer := make([]byte, 4096)
	for {
		count, control, remote, err := packetConnection.ReadFrom(buffer)
		if err != nil {
			return false
		}
		remoteUDP, ok := remote.(*net.UDPAddr)
		if !ok || !isRFC1918IPv4(remoteUDP.IP.String()) || !isPrivateUnicastDestination(control.Dst) {
			continue
		}
		if acceptAndroidDiscoveryResponse(buffer[:count], remoteUDP.IP.String()) {
			return true
		}
	}
}

func discoverAndroidByHTTP(subnets []privateLANSubnet) (bool, error) {
	client := &http.Client{
		Timeout:   discoveryHTTPTimeout,
		Transport: &http.Transport{Proxy: nil},
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	defer client.CloseIdleConnections()
	ports := make(chan string)
	var found atomic.Bool
	var workers sync.WaitGroup
	for range discoveryWorkerCount {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for ip := range ports {
				if found.Load() {
					continue
				}
				if scanAndroidHTTPHost(client, ip) {
					found.Store(true)
				}
			}
		}()
	}
	for _, subnet := range subnets {
		for _, host := range subnet.Hosts {
			ports <- host
		}
	}
	close(ports)
	workers.Wait()
	return found.Load(), nil
}

func scanAndroidHTTPHost(client *http.Client, ip string) bool {
	port := currentAppConfig().DevicePort
	if device, ok := activeDevice(); ok && device.Port > 0 {
		port = device.Port
	}
	endpoint := "http://" + net.JoinHostPort(ip, strconv.Itoa(port)) + "/discover"
	request, err := http.NewRequest(http.MethodGet, endpoint, nil)
	if err != nil {
		return false
	}
	request.Header.Set("is_app", "true")
	request.Header.Set("X-Is-App", "true")
	response, err := client.Do(request)
	if err != nil {
		return false
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return false
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, maxDiscoveryReplyBytes+1))
	if err != nil || len(body) > maxDiscoveryReplyBytes {
		return false
	}
	return acceptAndroidDiscoveryResponse(body, ip)
}

func isRFC1918IPv4(address string) bool {
	ip := net.ParseIP(address).To4()
	if ip == nil {
		return false
	}
	return ip[0] == 10 ||
		(ip[0] == 172 && ip[1] >= 16 && ip[1] <= 31) ||
		(ip[0] == 192 && ip[1] == 168)
}
