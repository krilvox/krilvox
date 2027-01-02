<p align="center"><img src="assets/branding/logo.png" width="120" alt="Krilvox"></p>

<h1 align="center">Krilvox</h1>

<p align="center">WireGuard · AmneziaWG 3.1 · Xray · Tor — one desktop VPN client for Windows.</p>

<p align="center">
  <a href="https://github.com/krilvox/krilvox/releases/latest"><img src="https://img.shields.io/github/v/release/krilvox/krilvox?label=release&color=e11d2d" alt="Latest release"></a>
  <a href="https://github.com/krilvox/krilvox/releases"><img src="https://img.shields.io/github/downloads/krilvox/krilvox/total?label=downloads&color=e11d2d" alt="Downloads"></a>
  <a href="https://github.com/krilvox/krilvox/actions/workflows/release.yml"><img src="https://github.com/krilvox/krilvox/actions/workflows/release.yml/badge.svg" alt="Build status"></a>
  <a href="LICENSE"><img src="https://img.shields.io/github/license/krilvox/krilvox?color=e11d2d" alt="License"></a>
  <img src="https://img.shields.io/badge/platform-Windows%2010%2F11-0078d4" alt="Platform">
</p>

<p align="center"><b>English</b> · <a href="README.ru.md">Русский</a></p>

![Krilvox preview](assets/branding/preview.png)

Krilvox is a single-window Windows 10/11 client for **WireGuard**, **AmneziaWG 3.1** and **Xray** tunnels with a built-in **Tor** mode. Several tunnels can run at the same time: one coordinator manages routes, metrics, DNS, the kill switch and failover so the engines never fight each other.

## Features

- **Three engines, one window.** WireGuard and AmneziaWG run in a Windows service (`kr-…`) with a Wintun adapter; Xray uses a TUN inbound (`krxNN`) with a local SOCKS5. No external `xray.exe`, `tunnel.dll` or WireGuard services are needed.
- **Unified routing plan.** Profile priorities, a primary tunnel for DNS, bypass routes to servers via the physical gateway, conflict detection (a second tunnel claiming the same prefix fails with a clear error instead of silently overriding), and full-device coverage (`0.0.0.0/0`) including WSL2 in NAT mode.
- **Split tunneling and host masks.** Route overrides per profile and `Host masks` like `*.example.com`: their IPs are resolved and routed through the tunnel, refreshed automatically.
- **Transparent Tor mode.** Enable the Tor switch while a full-device VPN is connected — all device traffic goes VPN → Tor through a TUN interface, no proxy settings in apps. The local SOCKS5 stays available on `127.0.0.1:19050` (or the next free port). Tor runs only through the VPN and stops as soon as Tor or the VPN is turned off.
- **Tor circuits with flags.** The Tor card lists live guard → middle → exit circuits with country flags, and can rebuild them with one click.
- **Kill switch.** Firewall rules plus removal of physical default routes; active only while a full-coverage tunnel is running and lifted automatically if the tunnel disappears.
- **Import almost anything.** WireGuard / AmneziaWG `.conf`, Xray JSON, share links (`vless://`, `vmess://`, `trojan://`, `ss://`), pasted text or files.
- **Subscriptions.** Happ / v2rayN / Clash formats, base64 link lists, Xray JSON arrays, Clash YAML, auto-update on start and every 6 hours, server picking and connecting inside a subscription.
- **AmneziaWG 3.1.** `S3/S4`, header and packet protection keys, content padding, rekey and keepalive timers, `I1–I5` and other AWG parameters.
- **Comfort features.** Traffic counters and speed chart, speed test (works on slow links), config editor with syntax highlighting and live validation, 48-point history, log viewer, route/engine/WSL diagnostics.
- **Bilingual UI.** Russian and English, light and dark themes, five accent colors, emoji picker in the editor.
- **Self-update**, automatic restore of tunnels after restart, clean exit with orphan cleanup (services, adapters, routes, DNS, firewall rules), and a hang watchdog that writes diagnostics if the UI stops responding.

## Download

| Platform | Asset | Notes |
|---|---|---|
| **Windows 10/11 x64** | [`Krilvox-<version>-win64-setup.exe`](https://github.com/krilvox/krilvox/releases/latest) | Installer with shortcuts and uninstaller; engines are embedded |
| Linux x64 | `Krilvox-<version>-linux-amd64` | Preview: UI works, network layer is Windows-only |
| macOS arm64 / x64 | `Krilvox-<version>-macos-*.dmg` | Preview: UI works, network layer is Windows-only |

Checksums are attached to every release as `SHA256SUMS.txt`.

## Quick start

1. Download and run `Krilvox-<version>-win64-setup.exe`. The installer puts Krilvox into `C:\Program Files\Krilvox`. Administrator rights are requested by the manifest (needed for tunnels, routes, DNS and firewall).
2. Add a tunnel: **Add tunnel ▾ → Import from file…**, **Paste config…** or **Add subscription…**.
3. Select the tunnel in the left list and press **Connect** (double-click toggles it, right-click opens actions).
4. **Edit** opens the config editor; **Log** shows the application log. Language, theme and accent color are in **Add tunnel ▾ → Kill Switch & WSL…** or in the header.

Closing the window hides Krilvox to the tray; tunnels keep running. Full exit is in the tray menu.

### Tor

1. Connect a profile that covers the whole device (`0.0.0.0/0`).
2. Turn on the **Tor** switch in the Tor card.
3. When Tor says **Active: VPN → Tor**, all system traffic goes through Tor and the card lists the circuits. Use **Refresh circuits** to rebuild them.
4. The local SOCKS5 proxy `127.0.0.1:19050` (or the port shown) is also available for individual apps:
   `curl -x socks5h://127.0.0.1:19050 https://api.ipify.org`

Tor works only while a full-tunnel VPN is connected; with split-subnet profiles the Tor card is not shown.

## How it works

```
main.go                    entry point: KVService, --tunnel-service mode
service_windows.go         SCM service mode dispatcher
internal/awgtunnel/        AmneziaWG/WireGuard service: Wintun, UAPI, config
internal/engine/           start/stop tunnels: SCM service, embedded Xray, service host copy
internal/supervisor/       coordinator: connect, routes, DNS, kill switch, Tor TUN, subscriptions, updates
internal/platform/         network snapshot (winipcfg), route/DNS/firewall operations, WSL
internal/torproxy/         embedded Tor client: SOCKS5 server, circuits, consensus cache
internal/wgcfg/            WireGuard/AmneziaWG INI parser and runtime config
internal/xraycfg/          Xray JSON parser and runtime builder (TUN + SOCKS + DNS + rules)
internal/sub/              subscriptions and share-link parser
internal/profiles/         profiles: metadata, parsing, tunnel names, host masks, routes, DNS
internal/routing/          priority-based route plan and conflict detection
internal/store/            %ProgramData%\Krilvox: profiles, settings, subscriptions
internal/updater/          update manifest, download, sha256, ZIP install
internal/geoip/            embedded IP-to-country table for Tor circuit flags
internal/model/            shared state types for the UI
frontend/                  interface (HTML/CSS/JS embedded into the exe; i18n, themes, flags)
packaging/                 Windows manifest, resources, NSIS installer
```

- **AWG/WG:** runtime config with `Table = off`; an SCM service named after the tunnel starts the same `Krilvox.exe --tunnel-service`, creates the Wintun adapter, assigns addresses/MTU; the supervisor applies routes, metrics and DNS.
- **Xray:** runtime config with a TUN inbound, local SOCKS5, DNS outbound and port-53 rule; core runs inside the process, waits for the adapter and then adds routes.
- **Tor:** embedded client builds circuits through the VPN, exposes SOCKS5; transparent mode starts an Xray TUN router with a default route into Tor and pins Tor's relay connections to the VPN interface with `/32` routes.

## Build from source

Requirements: toolchain from `go.mod`, Node.js only for optional JS syntax checks.

```sh
# Windows (cross-compile)
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -tags production -ldflags "-H windowsgui -s -w" -o Krilvox.exe .

# Linux (needs libgtk-3-dev, libwebkit2gtk-4.1-dev, pkg-config)
CGO_ENABLED=1 go build -tags production -ldflags "-s -w" -o Krilvox .

# macOS
CGO_ENABLED=1 go build -tags production -ldflags "-s -w" -o Krilvox .

# Tests
go test ./internal/...
go vet ./...
```

Windows resources (administrator manifest, icon, version) are built from `packaging/win/rsrc.rc` into `rsrc_windows_amd64.syso`:

```sh
(cd packaging/win && x86_64-w64-mingw32-windres -i rsrc.rc -O coff -o ../../rsrc_windows_amd64.syso)
```

CI (`.github/workflows/release.yml`): tests on every push/PR; on a `v*` tag (or a manual run with a version) it builds the Windows installer, Linux and macOS builds, then creates a GitHub Release with `SHA256SUMS.txt`.

## Data and privacy

`%ProgramData%\Krilvox\` (access limited to SYSTEM and Administrators):

| Path | Purpose |
|---|---|
| `profiles\<id>\meta.json`, `config.conf` / `config.json` | profiles and configs |
| `subscriptions.json` | subscriptions (URL, profiles, update time, auto-update) |
| `runtime\<id>\` | runtime config of an active tunnel |
| `engines\<component>\` | engine assets and `VERSION` |
| `service\<hash>\` | tunnel service host copy (`Krilvox.exe`, `wintun.dll`) |
| `state\killswitch.json` | saved kill-switch state for recovery |
| `logs\` | `krilvox.log` (+ copy in `%LOCALAPPDATA%\Krilvox\logs`), `crash.log`, `tunnel-<name>.log`, `tor.log`, `hang.txt` |
| `settings.json` | settings (kill switch, selected profile, language, theme, accent, Tor toggle) |

No telemetry is collected. Krilvox only contacts the addresses you configure (VPN servers, subscriptions, update manifest) and Tor directory/relay nodes. GeoIP flags are resolved locally from an embedded table.

## Contributing

Issues and pull requests are welcome — see [CONTRIBUTING.md](CONTRIBUTING.md). For security reports use [SECURITY.md](SECURITY.md). Change history is in [CHANGELOG.md](CHANGELOG.md).

## License and credits

Krilvox is released under the [MIT License](LICENSE).

- AmneziaWG service code is based on `amneziawg-windows` (MIT).
- Xray-core is embedded as a module (MPL-2.0).
- Tor client is based on `tor-go`.
- Country flags from `flag-icons` (MIT); IP geolocation data by [DB-IP](https://db-ip.com) Lite (CC BY 4.0).
