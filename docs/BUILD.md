# Build and platform notes

## Requirements

- The Go toolchain version declared in `go.mod`.
- A C/C++ toolchain and platform libraries required by `robotgo` for desktop input.
- `adb` and `scrcpy` (optional) only for Android screen or app casting.
- `cloudflared` (optional) for remote access through Cloudflare Tunnel.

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

## Linux and Wayland

CrossBoard supports desktop input on both X11 and Wayland. On Wayland, it uses the kernel `uinput` device for remote mouse and keyboard input. If `/dev/uinput` is not accessible, the log explains the permission setup; one common setup is:

```sh
echo 'KERNEL=="uinput", SUBSYSTEM=="misc", MODE="0660", TAG+="uaccess", OPTIONS+="static_node=uinput"' | sudo tee /etc/udev/rules.d/99-crossboard-uinput.rules
echo uinput | sudo tee /etc/modules-load.d/uinput.conf
sudo modprobe uinput
sudo udevadm control --reload-rules
sudo udevadm trigger
```

Log out and back in, then restart CrossBoard. Global keyboard shortcuts also require access to the Linux keyboard input devices.

## Firewall

Allow inbound TCP on the configured CrossBoard server port (default `5050`) only from trusted networks. For UFW, replace `5050` if the server port was changed:

```sh
sudo ufw allow from 10.0.0.0/8 to any port 5050 proto tcp
sudo ufw allow from 172.16.0.0/12 to any port 5050 proto tcp
sudo ufw allow from 192.168.0.0/16 to any port 5050 proto tcp
```

Do not expose the server port directly to the public internet. For remote access, use the optional Cloudflare Tunnel integration.
