<p align="center">
  <img src="./crossboard_icon.ico" width="88" alt="CrossBoard">
</p>

<h1 align="center">CrossBoard</h1>

<p align="center">
  Share your clipboard, files, and desktop controls between your computer and mobile devices.
</p>

<p align="center">
  <a href="https://github.com/Akash23q2/CrossBoard/blob/master/LICENSE"><img src="https://img.shields.io/badge/license-MIT-00bfa6" alt="MIT License"></a>
  <img src="https://img.shields.io/badge/built%20with-Go-00add8" alt="Built with Go">
</p>

CrossBoard runs a small server on your computer and provides a browser-based client for connected devices. Use it over your local network, through USB tethering, or from another network with an optional Cloudflare Tunnel. The companion Android app pairs with the server using a short code and a versioned JWT.

## Features

- **Clipboard sync:** paired app devices can sync clipboards with the computer.
- **Touchpad and remote input:** use the browser client for mouse and keyboard control; the Android app adds configurable multi-touch gestures.
- **File transfer:** browse folders, upload files, and download files through the web client. Set the shared root folder in local settings; by default it is the folder containing the CrossBoard executable.
- **Android app features:** launch installed Android apps, mirror the screen using scrcpy, and sync clipboards.
- **Versioned pairing auth:** each pairing issues a signed JWT. Re-pairing advances the pair version and revokes older tokens.
- **LAN and USB tethering:** CrossBoard prints a local URL and QR code. It prefers common USB-tethering IPv4 ranges when choosing a local address.
- **Cross-network access:** optionally install `cloudflared` to get a temporary Cloudflare Tunnel URL. Connect multiple devices from different network seamlessly and share/access clipboard or files. Local network access continues if Cloudflare Tunnel is unavailable.
- **Terminal dashboard:** view QR codes and recent logs, open help/settings, and use shortcuts while CrossBoard runs in an interactive terminal.
- **Configurable server and device settings:** server/device ports, request timeouts, ADB timeout, and file-browser root are saved in the user configuration directory.

## Quick start

### Run a release binary

Download a binary from the [Releases](https://github.com/Akash23q2/CrossBoard/releases) page, then run it:

```sh
# Linux
./crossboard
```

```powershell
# Windows
.\crossboard.exe
```

CrossBoard opens the CLI dashboard when run in a terminal. Scan the LAN QR code with a device on the same network. If the device is connected over USB tethering, use the tethering URL printed by CrossBoard.

### Build from source

Install Go, clone the repository, and build:

```sh
git clone https://github.com/Akash23q2/CrossBoard.git
cd CrossBoard
go build -o crossboard .
./crossboard
```

On Windows:

```powershell
.\build_windows.ps1
.\crossboard.exe
```

The Windows build script creates a console executable using the embedded CrossBoard icon, so the CLI dashboard appears in its own console window when launched from the Start Menu. Build it on Windows with the Go toolchain and the C/C++ toolchain required by `robotgo`.

## Connect across networks

For connections outside your LAN, install [`cloudflared`](https://developers.cloudflare.com/cloudflare-one/connections/connect-apps/install-and-setup/installation/) on the computer running CrossBoard, then restart CrossBoard. It starts a temporary tunnel automatically when available; the tunnel URL is shown in the terminal dashboard. Press `m` to switch between App mode (local network QR) and Cloudflared mode (internet QR).

Without `cloudflared`, CrossBoard continues to serve over the LAN. A Cloudflare Tunnel provides access to the CrossBoard web server; it does **not** make a phone's private IP reachable from the computer for direct traffic such as ADB.

## Android app

### Pair an app device

Scan the CrossBoard server QR code in the Android app, then press `p` in the terminal dashboard to activate pairing for five minutes and display an eight-digit code. The app submits it to `POST /pair` with `device_name` and `platform`; CrossBoard returns a Bearer JWT, `pair_id`, and version. Pairing again increments the version and revokes every older JWT for that pair.

The app must send `Authorization: Bearer <jwt>`, `is_app: true`, and `X-Is-App: true` on all requests, including the `/ws` WebSocket handshake and notification pushes. The server verifies the JWT signature and compares its `ver` claim to the current pair version before routing protected requests. Missing, invalid, or revoked tokens receive `401 Unauthorized` with `token_version_mismatch`. The `/pair` endpoint is exempt so a client can re-pair without sending a stale token.

The server stores its 256-bit HS256 signing key, pair ID, version, and paired device metadata in `pair_auth.json` under the user config directory with owner-only permissions. The Android app should persist its JWT encrypted with Android Keystore AES-GCM and clear it and reconnect after any `401`. Tokens are accepted only in the Authorization header, never in URLs.

Install `adb` (Android platform-tools) and [scrcpy](https://github.com/Genymobile/scrcpy/blob/master/doc/README.md#installation) on the CrossBoard computer. In the terminal dashboard, press `a`, connect the phone by USB, enable USB debugging and accept its authorization prompt, then connect it to Wi-Fi and press `c`. CrossBoard enables ADB TCP on port `2004` and connects to the phone's Wi-Fi address.

The app-list upload and query contract is documented in [DEVICE_APPS_API.md](DEVICE_APPS_API.md). Authenticated clients may upload app data through `POST /device-apps`; `/cast/apps-info` uses the same handler.

### Notification broadcasting

The Android notification listener can POST notifications to `/pushnotification` with the same Bearer JWT and app headers. CrossBoard uses the cross-platform `beeep` library to show an operating-system desktop popup, using the app and notification title plus its message. An optional Base64 WebP icon is converted to PNG for the popup. The server responds `200 OK` after display, or `500` if the desktop notification service cannot show it; a graphical desktop notification service must be available.

## Desktop shortcuts

These shortcuts are handled by the computer running CrossBoard:

| Shortcut | Action |
| --- | --- |
| `Alt+C` | Copy selected PC text and send it to the paired app device. |
| `Alt+V` | Fetch device clipboard text, copy it to the PC, then paste. |
| `Alt+K` | Connect over ADB TCP port `2004` and start scrcpy. |

The CLI dashboard is the default. The separate cast/app-manager window remains available when explicitly launched with `--desktop` from a terminal; it uses Chrome, Edge, Chromium, or Brave in app mode.

On Linux, the first graphical launch installs a per-user **CrossBoard** entry in the desktop app launcher (GNOME Dash) with the embedded PNG icon. The entry opens the CLI dashboard in a terminal window. Use `--terminal` to select the CLI explicitly.

On Windows, build with `build_windows.ps1`; the executable uses the embedded icon and registers a Start Menu shortcut on first launch. On macOS, the first launch installs `~/Applications/CrossBoard.app` with the embedded ICNS icon and opens the CLI dashboard in Terminal. **Exit CrossBoard** stops the server.

Press `k` in the terminal dashboard or `Alt+K` to open the phone mirror in a separate scrcpy window titled **CrossBoard**. Its window and API routes are restricted to localhost and do not require a device-pairing JWT. Requests from LAN devices still require valid JWT authentication.

Use **Refresh from phone** in the cast window to request and persist the latest installed-app list from the paired Android service.

## Browser controls and gestures

The bundled browser interface is not yet JWT-aware. Protected browser routes therefore require a paired client that sends the Bearer token and both app headers; opening the URL in an ordinary browser currently returns `401`. The local CrossBoard app manager is separate and works from its localhost-only standalone window.

In the remote-control interface:

| Gesture | Action |
| --- | --- |
| One-finger move | Move the PC pointer |
| One-finger tap | Left-click |
| Two-finger tap | Right-click |
| Two-finger swipe | Scroll |
| Three- or four-finger swipe | Trigger a configurable keyboard shortcut |

Gesture shortcuts can be edited in the remote-control panel. Enter a key or combination such as `alt+tab` or `win+n`, or use `off` to disable a gesture. Gesture mappings are saved in that browser's local storage.

## File transfer

Use the web client's file browser to navigate folders, download files, and upload files. The file-browser root is configurable in Settings, opened with `s` from the terminal dashboard. Hidden dotfiles are omitted by default; enable **Show hidden files in the file browser** in Settings to list them. By default, the root is the directory containing the CrossBoard executable. Only choose a directory you intend to share: its contents are made available to connected clients.

The server confines file operations to the configured root and rejects paths that escape it, including symlinks leading outside the root.

## Terminal dashboard

In an interactive terminal, CrossBoard opens a dashboard with the LAN QR code visible by default. Press:

| Key | Action |
| --- | --- |
| `h` | Open the web help page |
| `p` | Activate pairing mode and display an eight-digit code for five minutes |
| `a` | Open ADB setup; connect the phone by USB and press `c` to configure TCP port `2004` |
| `c` | Run ADB setup when the ADB setup panel is open |
| `m` | Toggle between App mode (LAN QR) and Cloudflared mode (internet QR) |
| `r` | Redraw the dashboard |
| `s` | Open local settings |
| `l` | Open recent logs |
| `q` | Exit CrossBoard |

Dashboard keys work while the terminal is focused. Non-interactive launches print regular logs instead.

## Settings and configuration

The CrossBoard HTTP server starts automatically when the app launches. Settings are available from the terminal dashboard with `s` and are restricted to requests from the CrossBoard computer. They include:

- CrossBoard server port (default `5050`; restart required after changing)
- File-browser root folder
- Cloudflare Tunnel startup timeout
- ADB connection timeout

Configuration is saved as `config.json` under the operating system's user configuration directory in `CrossBoard` (typically `~/.config/CrossBoard/config.json` on Linux).

## Network and permissions

Devices on the same LAN can connect using the printed local URL. For USB tethering, connect the phone to the computer with USB tethering enabled and use the URL/QR printed for that network interface. CrossBoard prioritizes common USB tethering address ranges when selecting its local IPv4 address.

If a firewall blocks access, allow inbound TCP to the configured CrossBoard server port from your trusted private network only. Do not expose the server port publicly.

## License

CrossBoard is licensed under the [MIT License](LICENSE).
