package main

import (
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

var (
	dashboardTitleStyle = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#00ffe0"))
	dashboardMutedStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("#9292a8"))
	dashboardKeyStyle   = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#ff9c66"))
	dashboardPanelStyle = lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(lipgloss.Color("#44445a")).Padding(0, 1)
)

type dashboardModel struct {
	logs                     []appLogEntry
	width                    int
	height                   int
	status                   string
	readOnly                 bool
	showShortcuts            bool
	cloudflaredMode          bool
	webAccessCode            string
	showADBSetup             bool
	pairingCode              string
	pairedIP                 string
	adbInstallDevice         string
	awaitingADBInstallChoice bool
	serverDone               <-chan error
}

type dashboardLogsMsg struct {
	entries     []appLogEntry
	pairingCode string
	pairedIP    string
}
type dashboardActionMsg string
type dashboardPairingStateMsg struct {
	code string
	ip   string
}
type dashboardADBSetupMsg struct {
	device string
}
type dashboardServerErrorMsg error

func runTerminalDashboard(serverDone <-chan error) error {
	program := tea.NewProgram(dashboardModel{
		logs:       recentAppLogs(),
		status:     "CrossBoard is running",
		serverDone: serverDone,
	}, tea.WithAltScreen())
	_, err := program.Run()
	return err
}

func runTerminalDashboardNotice(message string) error {
	program := tea.NewProgram(dashboardModel{
		status:   message,
		readOnly: true,
	}, tea.WithAltScreen())
	_, err := program.Run()
	return err
}

func (m dashboardModel) Init() tea.Cmd {
	if m.readOnly {
		return nil
	}
	return tea.Batch(refreshDashboardLogs(), waitForDashboardServer(m.serverDone))
}

func (m dashboardModel) Update(message tea.Msg) (tea.Model, tea.Cmd) {
	if m.readOnly {
		if key, ok := message.(tea.KeyMsg); ok && (key.String() == "q" || key.String() == "ctrl+c") {
			return m, tea.Quit
		}
		return m, nil
	}
	switch message := message.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = message.Width, message.Height
	case dashboardLogsMsg:
		m.logs = message.entries
		m.pairingCode = message.pairingCode
		m.pairedIP = message.pairedIP
		return m, refreshDashboardLogs()
	case dashboardPairingStateMsg:
		m.pairingCode = message.code
		m.pairedIP = message.ip
		m.status = "Pairing mode active; enter the code in the app"
	case dashboardADBSetupMsg:
		m.adbInstallDevice = message.device
		m.awaitingADBInstallChoice = true
		m.status = "ADB connected at " + message.device + "; install CrossBoard APK? (y/n)"
	case dashboardActionMsg:
		m.status = string(message)
	case dashboardServerErrorMsg:
		m.status = fmt.Sprintf("HTTP server stopped: %v", error(message))
		return m, tea.Quit
	case tea.KeyMsg:
		switch message.String() {
		case "ctrl+c", "q":
			return m, tea.Quit
		case "esc":
			m.showShortcuts = false
			m.showADBSetup = false
			m.status = "CrossBoard is running"
		case "a":
			m.showADBSetup = !m.showADBSetup
			if m.showADBSetup {
				m.status = "ADB setup: connect your phone by USB, enable USB debugging, then press c"
			} else {
				m.status = "CrossBoard is running"
			}
		case "c":
			if m.showADBSetup {
				m.status = "Setting up ADB over TCP :2004..."
				return m, doDashboardAction("adb-setup")
			}
		case "y":
			if m.awaitingADBInstallChoice {
				m.awaitingADBInstallChoice = false
				return m, doADBInstall(m.adbInstallDevice)
			}
		case "n":
			if m.awaitingADBInstallChoice {
				m.awaitingADBInstallChoice = false
				m.status = "ADB setup complete; APK installation skipped"
			}
		case "p":
			return m, doDashboardAction("pair")
		case "k":
			return m, doDashboardAction("scrcpy")
		case "l":
			return m, doDashboardAction("logs")
		case "r":
			m.status = "Dashboard refreshed"
			return m, func() tea.Msg { return tea.ClearScreen() }
		case "m", "t":
			m.cloudflaredMode = !m.cloudflaredMode
			if m.cloudflaredMode {
				tunnel, _ := getServerURLs()
				if tunnel == "" {
					m.status = "Cloudflared tunnel is unavailable"
					break
				}
				code, err := startWebAccessMode()
				if err != nil {
					m.cloudflaredMode = false
					m.status = "Browser access code could not be generated: " + err.Error()
					break
				}
				m.webAccessCode = code
				m.status = "Cloudflared mode: scan this QR for internet access"
			} else {
				stopWebAccessMode()
				m.webAccessCode = ""
				m.status = "App mode: scan this QR on your local network"
			}
		case "s":
			return m, doDashboardAction("settings")
		case "?":
			m.showShortcuts = !m.showShortcuts
		case "h":
			openDesktopPage("/help")
			m.status = "Help opened in your browser"
		}
	}
	return m, nil
}

func (m dashboardModel) View() string {
	width, height := m.width, m.height
	if width == 0 {
		width = 80
	}
	if height == 0 {
		height = 24
	}
	var out strings.Builder
	tunnel, _ := getServerURLs()
	out.WriteString(dashboardTitleStyle.Render("╭─ CROSSBOARD ─────────────────────────────────────────────────╮"))
	out.WriteString("\n")
	out.WriteString("  " + dashboardMutedStyle.Render(m.status) + "\n")
	if m.readOnly {
		out.WriteString("\n  Close the existing CrossBoard window with Exit CrossBoard, then relaunch this CLI.\n")
		out.WriteString("\n" + dashboardMutedStyle.Render("Press q to close"))
		return out.String()
	}
	if tunnel != "" {
		out.WriteString("  " + dashboardMutedStyle.Render("Cloudflare tunnel: "+tunnel) + "\n")
	}
	out.WriteString("\n")
	qrText := currentLANQRText()
	modeLabel := "APP MODE · LOCAL NETWORK"
	if m.cloudflaredMode {
		modeLabel = "CLOUDFLARED MODE · INTERNET"
		qrText = currentTunnelQRText()
	}
	out.WriteString("  " + dashboardTitleStyle.Render(modeLabel) + "\n")
	out.WriteString(dashboardPanelStyle.Render(qrText))
	out.WriteString("\n")
	if m.cloudflaredMode && m.webAccessCode != "" {
		out.WriteString(dashboardPanelStyle.Render(
			"Browser access code: " + m.webAccessCode + "\nEnter this code on the Cloudflare web page. It works for multiple browsers and is cleared when you return to App mode.",
		))
		out.WriteString("\n")
	}
	if m.pairingCode != "" || m.pairedIP != "" {
		var pairing strings.Builder
		if m.pairedIP != "" {
			pairing.WriteString("Paired app device: " + m.pairedIP)
		}
		if m.pairingCode != "" {
			if pairing.Len() > 0 {
				pairing.WriteByte('\n')
			}
			pairing.WriteString("Pairing code: " + m.pairingCode + "\n")
			pairing.WriteString("Enter this code in the app before pairing mode expires.")
		}
		out.WriteString(dashboardPanelStyle.Render(pairing.String()))
		out.WriteString("\n")
	}
	if m.showShortcuts {
		out.WriteString("\n" + dashboardTitleStyle.Render("GLOBAL SHORTCUTS") + "\n")
		out.WriteString(renderGlobalShortcuts())
	}
	if m.showADBSetup {
		out.WriteString("\n" + dashboardTitleStyle.Render("ADB SETUP") + "\n")
		out.WriteString("  Connect your phone by USB, enable USB debugging, and accept its authorization prompt.\n")
		out.WriteString("  Press " + dashboardKeyStyle.Render("c") + " to enable ADB TCP port 2004 and connect to scrcpy.\n")
		if m.awaitingADBInstallChoice {
			out.WriteString("  Install CrossBoard on the phone? Press " + dashboardKeyStyle.Render("y") + " or " + dashboardKeyStyle.Render("n") + ".\n")
		}
	}
	out.WriteString("\n" + dashboardTitleStyle.Render("RECENT LOGS") + "\n")

	logLimit := height - 19
	if m.cloudflaredMode && m.webAccessCode != "" {
		logLimit -= 3
	}
	if m.pairingCode != "" || m.pairedIP != "" {
		logLimit -= 4
	}
	if m.showShortcuts {
		logLimit -= 8
	}
	if m.showADBSetup {
		logLimit -= 4
	}
	if logLimit < 1 {
		logLimit = 1
	}
	logs := m.logs
	if len(logs) > logLimit {
		logs = logs[len(logs)-logLimit:]
	}
	for _, entry := range logs {
		line := fmt.Sprintf("%s  %s", entry.Time.Format("15:04:05"), entry.Message)
		out.WriteString(dashboardMutedStyle.Render(lipgloss.NewStyle().Width(max(width-4, 20)).Render(line)))
		out.WriteByte('\n')
	}
	if len(m.logs) == 0 {
		out.WriteString(dashboardMutedStyle.Render("  Waiting for log entries…\n"))
	}
	out.WriteString("\n" + dashboardMutedStyle.Render("p pair app · a ADB setup · k scrcpy · l logs · r refresh screen · m app/cloudflared mode · s settings · ? global shortcuts · h help · q quit"))
	return out.String()
}

func renderGlobalShortcuts() string {
	lines := [][2]string{
		{"Alt+C", "send Ctrl+Shift+C to copy selected PC text, then send it to the paired app device"},
		{"Alt+V", "fetch app clipboard, copy it to the PC, then paste"},
		{"Alt+K", "connect over ADB TCP :2004 and start scrcpy"},
	}
	var out strings.Builder
	for _, line := range lines {
		out.WriteString("  " + dashboardKeyStyle.Render(line[0]) + "  " + line[1] + "\n")
	}
	return out.String()
}

func refreshDashboardLogs() tea.Cmd {
	return tea.Tick(500*time.Millisecond, func(time.Time) tea.Msg {
		code, ip := pairingStatus()
		return dashboardLogsMsg{entries: recentAppLogs(), pairingCode: code, pairedIP: ip}
	})
}

func waitForDashboardServer(serverDone <-chan error) tea.Cmd {
	return func() tea.Msg {
		if err := <-serverDone; err != nil {
			return dashboardServerErrorMsg(err)
		}
		return dashboardServerErrorMsg(fmt.Errorf("server stopped"))
	}
}

func doDashboardAction(action string) tea.Cmd {
	return func() tea.Msg {
		var err error
		var code string
		switch action {
		case "pair":
			code, err = startPairingMode()
		case "scrcpy":
			err = castActiveAppDevice()
		case "adb-setup":
			var device string
			device, err = setupADBForScrcpy()
			if err == nil {
				return dashboardADBSetupMsg{device: device}
			}
		case "logs":
			openDesktopPage("/logs")
		case "settings":
			openDesktopPage("/settings")
		}
		if err != nil {
			appLogf("terminal action %s failed: %v", action, err)
			return dashboardActionMsg(action + " failed: " + err.Error())
		}
		if action == "pair" {
			_, ip := pairingStatus()
			return dashboardPairingStateMsg{code: code, ip: ip}
		}
		return dashboardActionMsg(action + " complete")
	}
}

func doADBInstall(device string) tea.Cmd {
	return func() tea.Msg {
		if err := installCrossBoardAPK(device); err != nil {
			appLogf("CrossBoard APK installation failed: %v", err)
			return dashboardActionMsg("APK installation failed: " + err.Error())
		}
		return dashboardActionMsg("CrossBoard APK installed on " + device)
	}
}

func currentLANQRText() string {
	serverURLs.RLock()
	lan := serverURLs.lan
	serverURLs.RUnlock()
	if lan != "" {
		return "LAN · " + lan + "\n\n" + renderQr(lan)
	}
	return "LAN QR is unavailable: no local network address was found."
}

func currentTunnelQRText() string {
	serverURLs.RLock()
	tunnel := serverURLs.tunnel
	serverURLs.RUnlock()
	if tunnel == "" {
		return "Cloudflare tunnel is unavailable.\nInstall cloudflared to enable remote access."
	}
	return "CLOUDFLARE · " + tunnel + "\n\n" + renderQr(tunnel)
}
