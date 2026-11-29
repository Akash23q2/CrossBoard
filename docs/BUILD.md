# Build and platform notes

## Requirements

- The Go toolchain version declared in `go.mod`.
- A C/C++ toolchain and platform libraries required by `robotgo` for desktop input.
- `adb` and `scrcpy` for Android screen or app casting.
- `cloudflared` for optional remote access through Cloudflare Tunnel.

## Build

```sh
go test ./...
go vet ./...
go build -o crossboard .
```

Windows:

```powershell
.\build_windows.ps1
```

The build embeds the browser client and the PNG, ICO, and ICNS icons from `resources/`. Keep `resource.syso` at the repository root; it is a Windows executable resource consumed by the Go linker.

## Running and platform integration

Run `./crossboard` (or `crossboard.exe`) in a terminal to start the server and dashboard. Linux graphical sessions can install a user-level launcher; macOS installs a `CrossBoard.app` bundle; Windows can install a Start Menu shortcut. Native desktop integration varies by platform and should be built and tested on its target OS.

## Firewall

Allow inbound TCP on the configured CrossBoard server port (default `5050`) only from trusted networks. For UFW, replace `5050` if the server port was changed:

```sh
sudo ufw allow from 10.0.0.0/8 to any port 5050 proto tcp
sudo ufw allow from 172.16.0.0/12 to any port 5050 proto tcp
sudo ufw allow from 192.168.0.0/16 to any port 5050 proto tcp
```

Do not expose the server port directly to the public internet. For remote access, use the optional Cloudflare Tunnel integration.
