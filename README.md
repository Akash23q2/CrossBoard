<p align="center">
  <img src="resources/crossboard_icon.png" width="120" height="120" alt="CrossBoard icon">
</p>

<h1 align="center">CrossBoard for Desktop</h1>

<p align="center">
  A local-first Android-to-desktop bridge aiming to outperform KDE Connect and Microsoft Phone Link on clipboard sharing, file transfer, remote control, and screen casting.
</p>

<p align="center">
  <img src="https://img.shields.io/badge/Platform-Linux%20%7C%20Windows%20%7C%20macOS-475569?style=flat-square" alt="Desktop platforms">
  <img src="https://img.shields.io/badge/Language-Go-00add8?style=flat-square" alt="Go">
  <img src="https://img.shields.io/badge/Companion-Android-3DDC84?style=flat-square&logo=android&logoColor=white" alt="Android companion">
  <a href="LICENSE"><img src="https://img.shields.io/badge/License-MIT-0f766e?style=flat-square" alt="MIT License"></a>
</p>

<p align="center">
  <a href="#screenshots">Screenshots</a> &bull;
  <a href="#features">Features</a> &bull;
  <a href="#comparison">Comparison</a> &bull;
  <a href="#desktop-cast-manager">Cast Manager</a> &bull;
  <a href="#setup">Setup</a> &bull;
  <a href="docs/README.md">Docs</a>
</p>

---

CrossBoard runs an HTTP and WebSocket server on your computer. Pair it with the Android companion app over your local network or an optional Cloudflare Tunnel to share clipboard content, browse files, send notifications, control the desktop, and cast Android screens or apps. The Android app is maintained separately in the [CrossBoard Android app repository](https://github.com/Akash23q2/crossboard_app).

Linux desktop control supports X11 and Wayland. On Wayland, remote input uses `/dev/uinput` and may require a one-time permission setup; see [Linux and Wayland notes](docs/BUILD.md#linux-and-wayland).

## Features

- **Clipboard and remote input:** HTTP clipboard endpoints, WebSocket controls, keyboard input, and touchpad gestures.
- **File transfer:** browse, upload, and download within a configured shared directory. Hidden files are off by default.
- **Pairing and authorization:** short-lived pairing codes and versioned HS256 JWTs; pairing again revokes the previous token.
- **LAN discovery:** private-subnet discovery and authenticated device-address refresh.
- **Remote access:** optional Cloudflare Tunnel, while local access remains available.
- **Android integration:** clipboard, file transfer, and remote control through the companion app; optional ADB setup and `scrcpy` casting.
- **Desktop dashboard:** terminal UI for pairing, connection QR codes, ADB setup, logs, settings, and help.
- **Settings:** server and device ports, timeouts, shared-folder path, and hidden-file visibility.

## Screenshots

<table>
  <tr>
    <td align="center"><img src="resources/android-cast.png" width="220" alt="CrossBoard Android remote cast controls"></td>
    <td align="center"><img src="resources/android-actions.png" width="220" alt="CrossBoard Android desktop actions"></td>
    <td align="center"><img src="resources/android-clipboard.png" width="220" alt="CrossBoard Android clipboard screen"></td>
    <td align="center"><img src="resources/android-app-list.png" width="220" alt="CrossBoard Android app selection"></td>
  </tr>
  <tr>
    <td align="center"><strong>Casting</strong></td>
    <td align="center"><strong>Actions</strong></td>
    <td align="center"><strong>Clipboard</strong></td>
    <td align="center"><strong>App selection</strong></td>
  </tr>
</table>

## Desktop cast manager

The CrossBoard desktop cast manager lets you mirror a connected Android phone, launch individual apps in separate scrcpy windows, and browse the phone's installed apps.

<p align="center">
  <img src="resources/crossboard-desktop-cast.png" width="1000" alt="CrossBoard desktop cast manager showing phone casting controls and installed apps">
</p>

### Desktop keyboard shortcuts

With CrossBoard running and an Android device paired, use these global shortcuts from the desktop:

| Shortcut | Action |
| --- | --- |
| `Alt+C` | Copy the selected desktop text and send it to the paired Android app's clipboard. |
| `Alt+V` | Fetch the paired Android app's clipboard, copy it to the desktop clipboard, and paste it. |
| `Alt+K` | Open the cast manager to mirror the phone or launch an app (requires ADB and `scrcpy`). |

These clipboard shortcuts require the Android app to be paired and available. Shortcut availability depends on the desktop input backend and permissions. On Linux, CrossBoard needs access to the keyboard input device; see [Build and platform notes](docs/BUILD.md).

## How it works

<p align="center">
  <img src="resources/crossboard-terminal.png" width="860" alt="CrossBoard terminal dashboard">
</p>

The desktop server is the hub. The Android companion connects over HTTP and WebSocket, the browser client handles local web access, ADB and `scrcpy` provide Android casting, and the optional Cloudflare Tunnel exposes the server outside the local network. File requests stay inside the configured shared folder.

### Pairing

Press `p` in the terminal dashboard to create a temporary pairing code. Enter that code in the Android companion app, then the app sends `POST /pair` to the desktop server. A successful pairing issues a signed JWT and advances the pair version. Re-pairing revokes older tokens.

The server stores its signing key and pair metadata in the user configuration directory. Protected requests must include the JWT and both app marker headers. The Android companion is expected to store its token securely; client-side Android code is outside this repository.

## Android app

CrossBoard's companion app provides clipboard transfer, desktop controls, remote casting, file access, and live device status for Android.

The Android source and APK releases are maintained in the [CrossBoard Android app repository](https://github.com/Akash23q2/crossboard_app).

The companion app is Android-only; there is no iOS app. ADB and `scrcpy` casting are Android-only. ADB is only needed for screen or app casting; clipboard transfer, file transfer, and remote control work over the network without it.

## Comparison

CrossBoard, KDE Connect, and Microsoft Phone Link overlap in device integration, but have different scope and requirements. This table describes their general approach; availability can vary by operating system, Android version, and device vendor.

| Area | CrossBoard | KDE Connect | Microsoft Phone Link |
| --- | --- | --- | --- |
| Primary setup | Self-hosted desktop server and companion app | Paired devices on a local network | Windows app and Android companion |
| Network model | LAN; optional Cloudflare Tunnel | Primarily local network | Microsoft services and supported local connections |
| Desktop scope | Server targets Linux, Windows, macOS | Linux, Windows, macOS | Windows |
| Native mobile app | Android companion; no iOS app | Android companion | Android companion |
| File access | Browse a configured desktop folder | Device sharing and plugins | Phone Link file/photo features vary by device |
| Screen/app casting | Android only, through ADB and `scrcpy` | Not a core feature | Available for selected Android devices |
| Pair authorization | Pairing code and versioned JWT on the server | Device pairing and trust | Microsoft account/device association |

CrossBoard is useful when you want a self-hosted desktop endpoint, a configurable shared folder, and direct ADB/`scrcpy` integration. It does not replace the companion app or the Android permissions those features require.

## Requirements

- Go version from `go.mod` to build from source.
- Android device and a compatible CrossBoard companion app for paired phone features.
- `adb` and `scrcpy` (optional) only for Android screen or app casting.
- `cloudflared` only for internet access through a Cloudflare Tunnel.
- A graphical notification service for desktop notification popups.

Some desktop input dependencies use native platform libraries. Consult [Build and platform notes](docs/BUILD.md) for platform-specific setup.

## Download

Download a packaged desktop build from the [latest CrossBoard release](https://github.com/Akash23q2/CrossBoard/releases/latest):

| Platform | Download |
| --- | --- |
| Windows x64 | [Executable](https://github.com/Akash23q2/CrossBoard/releases/latest/download/CrossBoard-windows-amd64.exe) · [ZIP archive](https://github.com/Akash23q2/CrossBoard/releases/latest/download/CrossBoard-windows-amd64.zip) |
| macOS Intel | [DMG app](https://github.com/Akash23q2/CrossBoard/releases/latest/download/CrossBoard-macos-amd64.dmg) · [Tar archive](https://github.com/Akash23q2/CrossBoard/releases/latest/download/CrossBoard-macos-amd64.tar.gz) |
| macOS Apple Silicon | [DMG app](https://github.com/Akash23q2/CrossBoard/releases/latest/download/CrossBoard-macos-arm64.dmg) · [Tar archive](https://github.com/Akash23q2/CrossBoard/releases/latest/download/CrossBoard-macos-arm64.tar.gz) |
| Linux x64 | [Executable](https://github.com/Akash23q2/CrossBoard/releases/latest/download/CrossBoard-linux-amd64) · [Tar archive](https://github.com/Akash23q2/CrossBoard/releases/latest/download/CrossBoard-linux-amd64.tar.gz) |

Archives include the CrossBoard executable, README, and license. macOS DMGs contain an app bundle with the CrossBoard icon. Version-tagged builds are packaged and attached to GitHub Releases automatically. The Android app is distributed separately from the [CrossBoard Android app repository](https://github.com/Akash23q2/crossboard_app).

macOS builds are not signed or notarized, so macOS may require allowing the app under **System Settings → Privacy & Security** on first launch.

## Setup

1. Download the desktop server for your computer's operating system from the table above. Extract the archive if you chose one; for macOS, open the matching DMG and drag **CrossBoard.app** into Applications.
2. Install the [CrossBoard Android app](https://github.com/Akash23q2/crossboard_app/releases/latest) on the phone and connect the computer and phone to the **same local network (LAN)**.
3. Launch CrossBoard on the computer. The server starts automatically and displays a QR code in the terminal.
4. In the CrossBoard Android app, scan the QR code shown in the terminal. If you scan the local URL with a regular QR scanner instead, it opens an informational page explaining that pairing must be done through the app and linking to the [Android app repository](https://github.com/Akash23q2/crossboard_app); that page does not pair devices.
5. Press `p` in the terminal to generate a temporary pairing code, enter that code in the Android app, and you're connected.

Clipboard transfer, file transfer, and remote control work over the network without ADB.

### Optional ADB setup for casting

ADB and `scrcpy` are only needed to mirror the phone screen or cast individual Android apps:

1. Install `adb` and `scrcpy` on the computer.
2. In the terminal dashboard, press `a` to open **ADB setup**. Connect the phone to the computer by USB, enable USB debugging, and accept the authorization prompt on the phone. Keep the phone on Wi-Fi, then press `c`. CrossBoard enables ADB over TCP on port `2004` and connects to the phone.
3. If prompted to install the Android app, press `y` to install the available `crossboard.apk` using ADB, or `n` to skip. You can also install it separately from the [latest Android app release](https://github.com/Akash23q2/crossboard_app/releases/latest). From the folder containing the APK, run:

   ```sh
   adb install crossboard.apk
   ```

### Access from another network

For remote access, install [`cloudflared`](https://developers.cloudflare.com/cloudflare-one/connections/connect-networks/) on the computer, then restart CrossBoard. Press `m` to switch the terminal QR code to Cloudflared mode. The CrossBoard Android app can scan this QR code to connect through the tunnel from another network.

To use the web interface, scan the Cloudflared QR code with any QR scanner and enter the browser access code displayed in the terminal. The code is held in memory, works for multiple browser clients, and is cleared when you switch back to App mode or stop CrossBoard. Browser access supports clipboard, trackpad/keyboard controls, and file browsing/transfers; it does not change or revoke Android app pairing.

### Build from source

```sh
git clone https://github.com/Akash23q2/CrossBoard.git
cd CrossBoard
go build -o crossboard .
./crossboard
```

On Windows, use PowerShell:

```powershell
.\build_windows.ps1
.\crossboard.exe
```

APK lookup checks `resources/` next to the executable, the macOS app bundle's `Contents/Resources`, then the executable directory. It prefers a file named `crossboard.apk`; otherwise it installs a single `.apk` candidate. If multiple unnamed APKs are found, rename the intended one to `crossboard.apk`.

### Run tests

```sh
./tests/run.sh
```

The Go unit tests remain beside their packages, which lets them test internal package behavior without exporting implementation details. The script runs the repository-wide test suite and `go vet`.

## Dashboard shortcuts

| Key | Action |
| --- | --- |
| `m` | Switch between App (LAN) and Cloudflared (internet) QR modes |
| `p` | Start pairing and show a temporary code |
| `a` | Open ADB setup |
| `c` | Configure ADB TCP on port `2004` while ADB setup is open |
| `k` | Start `scrcpy` for the paired phone |
| `l` | Open recent logs |
| `s` | Open local settings |
| `h` | Open help |
| `?` | Show global shortcuts |
| `q` | Exit |

## Configuration and file access

Settings are available locally with `s`. The configuration file is stored under the operating system's user configuration directory in `CrossBoard` (for example, `~/.config/CrossBoard/config.json` on Linux).

The file browser shares only the configured root and its descendants. Paths that escape the root, including symlinks pointing outside it, are rejected. Hidden dotfiles are not listed unless **Show hidden files in the file browser** is enabled in Settings.

Allow inbound connections only from networks you trust. The server listens on the configured port (default `5050`); do not expose it directly to the public internet.

## Project layout

```text
.
├── docs/                 Protocols, API references, and platform notes
├── resources/            App icons, optional APK, and embedded web client
│   └── static/           Embedded browser client
├── tests/                Test runner
├── *.go                  Go server and desktop integration
├── go.mod, go.sum        Go dependencies
└── build_windows.ps1     Windows build helper
```

## Documentation

- [Documentation index](docs/README.md)
- [Build and platform notes](docs/BUILD.md)
- [Pairing and authentication](docs/PAIRING.md)
- [Subnet discovery protocol](docs/SUBNET_DISCOVERY_PROTOCOL.md)
- [Device apps API](docs/DEVICE_APPS_API.md)
- [Architecture and design notes](docs/ARCHITECTURE.md)

## License

CrossBoard is distributed under the [MIT License](LICENSE).
