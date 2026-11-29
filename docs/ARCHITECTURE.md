# Architecture

CrossBoard is a Go desktop server. It provides HTTP endpoints and a WebSocket interface for a companion Android client, serves the browser interface, and bridges requests to desktop capabilities.

```mermaid
flowchart LR
    Android["Android companion"]
    Server["CrossBoard Go server"]
    Browser["Browser client"]
    Auth["Pairing and JWT validation"]
    Files["Configured shared folder"]
    Desktop["Clipboard and input"]
    Cast["ADB and scrcpy"]
    Tunnel["Optional cloudflared process"]

    Android <-->|"HTTP + WebSocket"| Auth
    Auth <--> Server
    Browser <--> Server
    Server <--> Files
    Server <--> Desktop
    Server --> Cast
    Tunnel --> Server
```

## Main components

| Area | Responsibility |
| --- | --- |
| `main.go`, `server.go` | Application startup, HTTP routes, WebSocket controls, embedded browser client |
| `auth.go` | Pairing codes, versioned JWT issuance and verification, persisted pair state |
| `discovery.go` | Private IPv4 LAN discovery and paired-device address refresh |
| `file.go` | Shared-root path resolution, directory listing, uploads, downloads |
| `cast.go`, `device_app.go` | ADB/scrcpy operations and paired app-list handling |
| `terminal_ui.go` | Interactive terminal dashboard and key actions |
| `desktop_*.go` | Per-platform launcher, terminal, and application integration |
| `resources/` | Embedded icons and browser client, plus an optional Android APK |

## Request authorization

Pairing and discovery have dedicated handling. Other client endpoints require a valid Bearer JWT, `is_app: true`, and `X-Is-App: true`. Local desktop-only pages use a loopback check rather than bypassing all authorization. File operations are confined to the configured browser root, including symlink resolution checks.

The Android implementation is maintained separately; this repository contains the desktop endpoint implementation and protocol contracts. There is no iOS companion in this project. An iPhone can reach the server from Safari, but the bundled browser client does not attach JWT headers to protected requests; those requests return `401 Unauthorized` until browser authentication is implemented. ADB and `scrcpy` casting is Android-only.
