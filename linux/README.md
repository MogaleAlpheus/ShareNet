# ShareNet for Linux (Fedora)

The Linux client for ShareNet. It does what the Windows app does: it turns the
VPN running **on your phone** into a transparent tunnel for this machine, so
every program uses the phone's connection without a proxy, a VPN client, or
per-app configuration.

The phone app is unchanged; this client speaks the same link protocol v1 over USB
(adb) or Wi-Fi, and ships a native GTK window with the same live traffic meters,
menus, tray icon and remembered settings as the Windows build.

```
programs ──> sharenet TUN (198.18.0.1/15) ──> tun2socks ──> 127.0.0.1:<port>
           ──> link protocol v1 ──> Android ShareNet app ──> phone VPN
```

## What matches the Windows app

| Windows | Linux |
| --- | --- |
| WPF window with connect panel, live traffic and activity log | Native Wails/GTK window (`sharenet-desktop`) with the same panels |
| USB device list with Scan, remembers the last phone | `adb devices -l`, Scan button, `lastSerial` remembered |
| Wi-Fi address, password, adapter, Find | Same fields, subnet scan on the chosen adapter |
| Hotspot join (`ShareNet-XXXX`, WPA2) | `nmcli` join with the same derived SSID and key, verified by a real handshake on the gateway |
| Password remembered with DPAPI | Desktop keyring (`secret-tool`), 0600 file fallback |
| Tray icon with live rates, connect/disconnect, Exit | StatusNotifierItem tray with Show, Disconnect and Quit |
| Single instance mutex | `flock` on a session lock file (root sessions use `/run/lock`) |
| Tray balloon on connect/failure | `notify-send`, delivered in your own session when elevated |
| `--autoconnect` | `sharenet ui --autoconnect` |
| Cleanup on startup | The window removes leftovers before the first connect |
| Installer, Start menu entry | `scripts/install.sh` with desktop entry, icon, polkit policy, licences and the APK when built |

The window runs as **your** user. A small root helper, started with `pkexec` the
first time you connect, scan or search, creates the TUN device and changes the
routes and DNS. Closing the window or pressing Quit disconnects the helper and
restores networking. The browser window from earlier releases (`sudo sharenet
ui`) is still available for terminal-only machines.

## Requirements

- Fedora with `systemd-resolved` (the default) and `iproute2`
- `polkit` for the password prompt when the helper starts (installed by default
  on Fedora Workstation)
- Root rights (through `pkexec`) for the helper that creates the TUN device and
  changes routes and DNS; the window itself never runs as root
- `NetworkManager` (`nmcli`) only for joining the phone's own hotspot
- `webkit2gtk4.1` for the native window (installed by default on Fedora
  Workstation and KDE)
- The tun2socks engine, pinned to v2.7.0 and checksum-verified by the fetch
  script, staged in `linux/tools/` (the installer does not download it)
- The phone runs the ShareNet Android app (Android 8 or newer); the app's
  automatic `ShareNet-XXXX` hotspot needs Android 11 or newer
- For USB: USB debugging on the phone. `adb` is bundled with the client, so
  `android-tools` is not required
- For Wi-Fi: the phone and this machine on the same network
- For the tray icon: KDE, or GNOME with
  `gnome-shell-extension-appindicator` (stock GNOME shows no tray icon)

```bash
sudo dnf install iproute systemd-resolved libnotify
sudo modprobe tun
```

## Install

The installer is **offline**. It copies the binaries and the engine that are
already in the `linux/` folder tree and never builds or downloads anything, so
the same folder works on a machine with no network.

```bash
cd linux
sudo bash scripts/install.sh        # binary, engine, menu entry, icon, polkit action
```

If an artifact is missing it stops with an error naming the file instead of
fetching it.

### Preparing the payload

Do this once, on a machine with a network, the Go toolchain, and the WebKitGTK
development headers:

```bash
cd linux
# sudo dnf install gcc webkit2gtk4.1-devel   # native window build deps
# sudo dnf install curl unzip                # engine download/unpack
bash scripts/build.sh               # dist/sharenet + dist/sharenet.sha256
bash scripts/build-desktop.sh       # dist/sharenet-desktop + its checksum
bash scripts/fetch-engine.sh        # tools/tun2socks (v2.7.0, checksum-verified)
```

`build-desktop.sh` uses plain `go build -tags "production webkit2_41"`; the
Wails CLI is not needed. The window's assets are embedded, so the resulting
binary stands alone.

Then carry `linux/` over as a folder — zip it or copy it from a USB stick.
`dist/` and `tools/` are gitignored, so a `git clone` on the target brings
neither file and the installer will refuse to run.

The binary built above is `linux/amd64`. For another architecture, build with
`GOARCH=arm64 bash scripts/build.sh` and fetch the matching engine with
`bash scripts/fetch-engine.sh arm64` (both steps still happen on the connected
machine).

`install.sh` accepts `--prefix` (default `/usr/local`). It adds:

- `$prefix/bin/sharenet` (CLI and root helper), `$prefix/bin/sharenet-desktop`
  (the window) and `$prefix/bin/tun2socks`
- bundled `adb` at `$prefix/libexec/sharenet/adb`, kept out of `PATH` so it
  cannot clash with a platform-tools install
- a **ShareNet** menu entry that launches the unprivileged window
- `/usr/share/polkit-1/actions/com.sharenet.helper.policy`, which authorises
  only `sharenet helper`, plus the app icon
- `$prefix/share/doc/sharenet/` with the user guide and both licences
- `$prefix/share/sharenet/ShareNet-android.apk` when a built APK is present

`build.sh` writes `dist/sharenet` and `dist/sharenet.sha256` without installing.
To remove ShareNet again (settings are kept):

```bash
sudo bash scripts/uninstall.sh
```

## Install the phone app

Copy `ShareNet-android.apk` to the phone and open it, allowing installs from
this source when Android asks. The installer places a built APK at
`$prefix/share/sharenet/ShareNet-android.apk`; release downloads carry the same
file. Open it, choose a transport (USB, Wi-Fi, or both) and tap the power
button. The password belongs to that install and is shown in the app; the PC
needs it only the first time.

`adb` is bundled at `$prefix/libexec/sharenet/adb`, like Google's platform-tools
in the Windows build, so Fedora's `android-tools` package is not required. Set
`SHARENET_ADB` to use a different copy.

## Use the window

Open **ShareNet** from the applications menu, or run the window directly:

```bash
sharenet-desktop                 # native window, USB selected
sharenet ui                      # browser window for terminal-only machines
sharenet ui --autoconnect        # browser window, connect straight away
```

1. Start sharing in the Android app (USB or Wi-Fi).
2. USB: plug in the cable, press **Scan**, pick the phone, press **Connect**.
3. Wi-Fi: enter the password from the phone app and press **Connect** — the
   phone is searched for on the current network first, and the phone's hotspot
   is joined only when that search finds nothing. Typing an address or pressing
   **Find** pins the phone instead. **Join the phone's hotspot automatically**
   is on by default and can be turned off.
4. The right side shows live download/upload rates, a one-minute sparkline,
   peak rates, totals and the session clock; **Activity** expands the log.

The first Connect, Scan or Find shows the polkit password prompt and starts the
root helper. Cancelling the prompt leaves the window usable; nothing else runs
as root. The footer's badge reads `ADMIN` while the helper is running and
`HELPER OFF` before it starts. Every choice — transport, address, adapter,
serial, hotspot toggle and the Wi-Fi password — is remembered for the next
launch.

## Use the terminal

```bash
sudo sharenet connect                       # USB if a phone is attached
sudo sharenet connect --wifi 192.168.1.20
sudo sharenet connect --find
sudo sharenet connect --hotspot --token 7K4P-9Q2M
sudo sharenet connect --usb --serial R58M123ABC --token 7K4P-9Q2M
sudo sharenet doctor
sudo sharenet cleanup
```

`connect` runs in the foreground, prints live rates every five seconds, and
restores networking on Ctrl+C. Flags override remembered settings; anything not
passed comes from the last session.

| Command | What it does |
| --- | --- |
| `sharenet ui` | browser window and session control |

`sharenet helper` is internal: the native window starts it through `pkexec`, and
it speaks JSON-RPC over stdin/stdout. It refuses to run without root and is not
meant to be launched from a terminal.
| `sharenet connect` | connect and hold the tunnel open |
| `sharenet devices` | list phones attached over USB |
| `sharenet doctor` | check root, TUN, iproute2, DNS, engine (runs its `--version`), adb, nmcli, notify-send |
| `sharenet cleanup` | remove a leftover adapter, DNS link, hotspot profile and adb forwards |

Global options: `-v/--verbose`, `--engine PATH`, `--log FILE`, `--no-notify`,
`--version`.

`doctor` prints the engine's reported release. An engine that is not the pinned
v2.7.0 is listed as a warning, and `connect` logs the same mismatch before it
starts, because a newer or older release may not accept the flags ShareNet
passes. Neither refuses to run: the engine still gets its chance.

## The phone's hotspot

When **Join the phone's hotspot automatically** is on and no address is typed,
the client first searches the network this machine is already on and uses the
phone if it answers — both devices on one Wi-Fi never need a join. Only when that
search finds nothing does it:

1. derive the SSID as `ShareNet-` plus the first four letters and digits of the
   password (upper-cased), and the WPA2 key as the full normalized password —
   the same rules as the Windows app;
2. join it with `nmcli device wifi connect`;
3. wait up to 25 seconds for the ShareNet handshake on the new default gateway,
   so success means the phone answered, not that nmcli printed something;
4. connect the tunnel and pin the gateway route like any other Wi-Fi session.

On disconnect it brings the connection down and deletes the `ShareNet-*`
profile, so the machine returns to its usual network.

## What it changes on this machine

While connected:

- creates a TUN device named `sharenet`, address `198.18.0.1/15` (the
  benchmarking range, never a real network), MTU 1400 over USB and 1500 over
  Wi-Fi
- installs `0.0.0.0/1` and `128.0.0.0/1` instead of replacing the default route,
  so all traffic goes through the tunnel and cleanup is one link delete
- adds a `/32` host route for the phone through the physical adapter, so the link
  itself can never be pulled into the tunnel
- pins the Wi-Fi link socket to that adapter and source address
  (`SO_BINDTODEVICE`)
- points DNS at the tunnel with `resolvectl dns sharenet 1.1.1.1 8.8.8.8`,
  `resolvectl domain sharenet "~."` and `default-route yes`
- only enables IPv6 when the phone's VPN actually reaches an IPv6 address

On disconnect it reverts the DNS link, deletes the adapter and its routes, stops
the engine, removes the adb forward, and leaves the phone's hotspot network.

## Settings and the password

- The native window stores settings in `~/.config/sharenet/settings.json`
  (mode 0600). The `sudo sharenet` commands keep a separate copy under
  `/root/.config/sharenet/settings.json`.
- The Wi-Fi password is stored in the desktop keyring with `secret-tool` when
  one is reachable. When it is not (common for `sudo` sessions with no session
  bus), it falls back to an encoded value in the 0600 settings file —
  `SHARENET_NO_KEYRING=1` forces the fallback.
- Leaving the password box empty reuses the saved one; typing a new password
  replaces it after a successful connection.

## Troubleshooting

| Symptom | Fix |
| --- | --- |
| `HELPER OFF` badge / window never asks for a password | the polkit policy is missing: reinstall with `scripts/install.sh`, then connect again |
| `administrator rights were not granted` | the password prompt was cancelled or timed out; press Connect again |
| `administrator rights could not be obtained` | `sharenet` is not installed where the polkit policy expects it; reinstall, or start from the installed menu entry |
| Window does not open | run `sharenet-desktop` in a terminal to see its error; check `webkit2gtk4.1` is installed |
| Tray icon missing | KDE shows it natively; on GNOME install `gnome-shell-extension-appindicator` and enable it |
| `/dev/net/tun is missing` | `sudo modprobe tun` |
| `the tunnel engine (tun2socks) is missing` | `tools/tun2socks` was not carried over; copy it or pass `--engine` |
| `adb was not found` | the bundled `$prefix/libexec/sharenet/adb` is missing; reinstall, or set `SHARENET_ADB`, or use Wi-Fi |
| `Tunnel engine v2.x.y does not match the pinned v2.7.0` | stage the pinned engine with `bash scripts/fetch-engine.sh` on a connected machine and reinstall; a different release may reject ShareNet's flags |
| `the tunnel engine exited before the ShareNet adapter was ready` | the message quotes the engine's own complaint; reinstall with `scripts/install.sh` and run `sharenet doctor` |
| USB shows no phone | press Scan again and accept the prompt on the phone |
| phone shows as `unauthorized` | unlock it and accept the USB debugging prompt |
| phone shows as `no permissions` | add a udev rule for the vendor ID, or use Wi-Fi |
| `could not reach the phone` | start sharing in the app, check the address and password, check both devices share a network |
| hotspot join fails | `nmcli device wifi list` must show `ShareNet-XXXX`; the password must be the full one from the app |
| connected, but sites do not load | check the phone's VPN is up; `resolvectl status sharenet`; try `--verbose` |
| DNS leaks or fails | `systemctl status systemd-resolved`; `sudo sharenet cleanup`, then reconnect |
| `ShareNet is already running (pid N)` | use the open window, or `sudo sharenet cleanup` if it crashed |

`--verbose` shows per-connection and engine details. `--log /var/log/sharenet.log`
keeps a copy.

## Limitations

- **Fedora first.** Any systemd-resolved + iproute2 distribution should work, but
  only Fedora is tested.
- **Tray icon depends on the desktop.** KDE shows it natively; stock GNOME needs
  `gnome-shell-extension-appindicator`. Without a tray host the window and
  notifications still work.
- **One phone, one session.** The lock file makes a second window or `connect`
  refuse to start instead of fighting over the adapter.
- **IPv6 is opportunistic.** Enabled only when the phone's VPN answers over IPv6;
  otherwise the tunnel stays IPv4-only rather than leaking IPv6 around it.
- **UDP is best effort.** DNS and QUIC go through the tunnel; applications that
  need UDP hole punching may not work through the netstack.
- **No suspend handling.** After resume, reconnect if traffic stops.

## Layout

```
linux/
  cmd/sharenet/        CLI, root helper and browser-window entry point
  desktop/             native Wails window (nested Go module)
  internal/link/       link protocol v1 client (TCP + UDP)
  internal/socks/      loopback SOCKS5 bridge for the engine
  internal/engine/     tun2socks process supervision
  internal/netcfg/     TUN addressing, routes, DNS, adapter list (Linux)
  internal/tunnel/     session orchestration, watchdog, hotspot, notifications
  internal/helper/     privileged JSON-RPC helper and its pkexec launcher
  internal/hotspot/    nmcli join/leave with handshake verification
  internal/webui/      the browser window: HTTP API, embedded page, live traffic
  internal/settings/   remembered choices and the protected password
  internal/adb/        adb forward management (bundled adb lookup)
  internal/discovery/  beacon + subnet scan for Wi-Fi
  internal/session/    the desktop user behind sudo/pkexec
  internal/instance/   single-instance lock
  internal/notify/     desktop notifications
  internal/mockphone/  test-only mock of the Android app
  packaging/           desktop entry, polkit policy and licence texts
  scripts/             engine fetch, builds, install and uninstall
```