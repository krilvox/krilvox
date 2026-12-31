<p align="center"><img src="assets/branding/logo.png" width="120" alt="Krilvox"></p>

<h1 align="center">Krilvox</h1>

<p align="center">WireGuard · AmneziaWG 3.1 · Xray — three engines, one desktop window.</p>

<p align="center"><b>English</b> · <a href="README.ru.md">Русский</a></p>

![Krilvox preview](assets/branding/preview.png)

A single Windows 10/11 desktop client that runs **WireGuard**, **AmneziaWG 3.1** and **Xray** from one exe. Multiple tunnels work at the same time: one coordinator manages routes, metrics, DNS and the kill switch so the engines never fight each other.

Backend in **Go**, interface in **Wails v3** (HTML/CSS/JS in WebView2). WireGuard and AmneziaWG run on the built-in Go engine `amneziawg-go` — no `tunnel.dll` and no external WireGuard services. Xray runs as a child process with a TUN inbound and a local SOCKS5.

## Features

- **Three engines in one window.** WireGuard and AmneziaWG 3.1 run on the built-in Go engine (`amneziawg-go/v3`) inside a Windows service named `kr-…` (Wintun adapter with the same name); Xray is an external `xray.exe` with a TUN inbound (Wintun) and a local SOCKS5 on `127.0.0.1:<port>`.
- **Routes and conflicts.** A tunnel whose route prefix is already claimed by a running tunnel fails to connect with a clear error; the running tunnel and its routes are left untouched (no silent override by priority).
- **Host-mask split tunneling.** A profile can carry `Host masks` such as `*.example.com, example.org`: their addresses are resolved via DNS and only those IPs are routed through the tunnel (plus an explicit route override if set). Addresses are refreshed every 30 s; updates that conflict with another tunnel are rejected with a warning.
- **Interface languages and themes.** Russian and English UI, light and dark themes, five accent colors (red, blue, green, purple, orange); language and appearance are stored in `settings.json` and applied live. Emoji picker in the profile editor and emoji fallback fonts across the UI.
- **Full-device coverage**, including WSL2 in NAT mode (WSL uses the host default route and DNS); WSL status is shown in «Kill Switch & WSL».
- **Built-in Tor (pure Go).** The Tor client is built into `Krilvox.exe` as a Go module (`tor-go`) — no external `tor.exe`. The Tor card with its toggle appears only while a full-device VPN (`0.0.0.0/0`) is active, not for split tunnels that cover separate subnets: with Tor enabled and a full-tunnel VPN connected, a local SOCKS5 proxy starts on `127.0.0.1:19050` (or the next free port). Tor traffic goes only through the VPN, and the proxy stops as soon as Tor is turned off or the VPN disconnects. All device traffic is transparently routed VPN → Tor (TUN interface); no proxy setup in apps is needed, and the local SOCKS5 remains available. The card lists the built circuits (guard → middle → exit) and has a "Refresh circuits" button.
- **Import WireGuard and AmneziaWG** (`.conf`), Xray JSON and share links (`vless://`, `vmess://`, `trojan://`, `ss://`); paste text in the editor.
- **Xray subscriptions** (Happ / v2rayN / Clash): base64 link list, plain link list, Xray JSON (single config, config array, multiple proxy outbounds in one config — Happ/Incy), Clash/Mihomo YAML (`proxies:`), base64 JSON/YAML, local file. Auto-update on start and every 6 hours, manual refresh, picking and connecting a server inside a subscription. On refresh, IDs, priorities and route/DNS overrides are preserved; removed servers are deleted; a changed connected server is disconnected. Subscription requests use Happ client headers (`User-Agent`, `x-hwid`, `x-device-os`, `x-ver-os`, `x-device-model`, `x-ver-core`), so panels that only serve Happ clients work; `x-hwid` is stable and stored in `state\hwid.txt`. If a panel returns a stub («Приложение не поддерживается», «Ссылка недействительна», «Максимальное кол-во устройств»), the message is shown in the subscription instead of fake servers. A Happ/Incy JSON array (one config per server) is stored as-is — with balancers, fallback and routing rules.
- **AmneziaWG 3.1**: `S3/S4`, `HeaderProtectionKey`, `PacketProtectionKey`, `ContentPaddingAddition`, `RekeyAfterTime`, `RekeyTimeout`, `RejectAfterTime`, `KeepaliveTimeout`, `MaxHandshakeAttempts`, `RandomTrailers`, `DisableCookies`, `I1–I5`.
- **Unified routing plan**: profile priorities, primary tunnel for DNS, bypass routes to servers via the physical gateway, kill switch (firewall + removing physical default routes), network recovery after crashes and restarts. The kill switch is active only while a full-coverage tunnel is running; if the primary tunnel disappears (drop, disconnect, delete), the block is lifted and a warning is shown.
- **Traffic counters and speed chart**: receive/transmit, totals, 48-point history.
- **Config editor** with syntax highlighting (WireGuard/AmneziaWG INI, Xray JSON, share links), live validation, route, host-mask, DNS and domain overrides, emoji picker for names.
- **Xray engine updates** via a manifest (schema 1, sha256) or a local ZIP; the built-in AWG/WG engine updates with the app.
- **Log**, runtime configs in `%ProgramData%\Krilvox\runtime\<id>`, route plan, engine and WSL diagnostics.
- **Clean exit**: on exit (and on the next start after a crash) Krilvox stops and removes its `kr-*` services (and legacy `td-*` from the old name), terminates its `xray.exe` processes (plus a Job Object with kill-on-close), removes `kr-*`/`krx*` adapters (and `td-*`/`tdx*`), routes, DNS and kill-switch rules. Only one instance runs — a second launch just shows the first window.

## Quick start

1. Download and run `Krilvox-<version>-win64-setup.exe` — the installer puts Krilvox into `C:\Program Files\Krilvox` and creates shortcuts (Xray and wintun are embedded in the exe and extracted to `%ProgramData%\Krilvox\engines` on first launch).
2. Launch Krilvox from the shortcut (or the finish page) — the manifest requests administrator rights (needed for the tunnel service, routes, DNS and firewall).
3. Add a tunnel:
   - **Add tunnel ▾ → Import from file…** or the folder icon — `.conf` / `.json` / link list;
   - **Add tunnel ▾ → Paste config…** — paste config text or a `vless://…` link;
   - **Add tunnel ▾ → Add subscription…** — paste a subscription URL.
4. Select a tunnel in the left list and press **Connect** (double-click toggles the connection, right-click opens profile actions).
5. **Edit** opens the config editor with syntax highlighting; the **Log** tab shows the application log. Language, theme and accent color are in **Add tunnel ▾ → Kill Switch & WSL…** (also quick toggles in the header).

### Subscriptions

- **Add tunnel ▾ → Subscriptions…** lists all subscriptions: server count, update time, error.
- Subscription servers are listed with **Select** and **Connect/Disconnect** and also appear in the left list.
- **Auto-update** is on by default: on start and every 6 hours. «Refresh» and «Refresh all» update manually.
- On refresh, existing servers keep their ID, priority and route/DNS settings (only the config is updated), new servers are added, vanished ones are removed. If a connected server's config changes, the tunnel is disconnected.
- Supported transports: `raw`/`tcp`, `ws`, `grpc`, `httpupgrade`, `xhttp`; security `none`, `tls`, `reality`; `flow=xtls-rprx-vision`.
- A local link-list file creates a local subscription without auto-update.

## How it works

```
main.go                    entry point: Wails v3, KVService, --tunnel-service mode
service_windows.go         SCM service mode dispatcher
internal/awgtunnel/        port of the AmneziaWG service (amneziawg-windows, MIT): Wintun, UAPI, config
internal/engine/           start/stop tunnels: SCM service (AWG/WG), Xray process, service exe + wintun.dll copy
internal/supervisor/       coordinator: connect, route plan, host masks, DNS, kill switch, traffic, subscriptions, updates
internal/platform/         network snapshot (winipcfg), net ops and firewall (PowerShell), WSL
internal/wgcfg/            WireGuard/AmneziaWG INI parser, runtime config (Table = off)
internal/xraycfg/          Xray JSON parser, runtime builder (TUN + SOCKS + DNS + rules), server details
internal/sub/              subscriptions and share-link parser
internal/profiles/         profiles: metadata + parsed config, tunnel names, host masks, routes, DNS
internal/routing/          priority-based route plan and conflict detection
internal/store/            %ProgramData%\Krilvox: profiles, settings.json, subscriptions.json
internal/updater/          update manifest, download, sha256 check, ZIP install
internal/model/            shared state types for the UI
frontend/                  interface (HTML/CSS/JS, embedded into the exe; i18n.js, themes, emoji)
```

### AWG/WG tunnels

- On connect, Krilvox writes a runtime config with `Table = off` and registers an SCM service named after the tunnel (`kr-<id>-<slug>`, allowed characters `a-z0-9-`).
- The service is started from the same `Krilvox.exe` with `--tunnel-service <config> <name> <log>`. A copy of the exe and `wintun.dll` lives in `%ProgramData%\Krilvox\service\<hash>\` — a separate folder per build, so a running service never blocks file updates; old folders are cleaned automatically.
- `amneziawg-go` creates the Wintun adapter, assigns addresses and MTU; the supervisor applies routes, metrics and DNS from the unified plan.
- Service log: `%ProgramData%\Krilvox\logs\tunnel-<name>.log`.

### Xray tunnels

- The supervisor builds the runtime config: TUN inbound (`krxNN`, addresses `198.18.N.1/30` and `fd00:6b72:3a00:N::1/126`, DNS `…N.2`), SOCKS5 on `127.0.0.1:<free port>`, DNS outbound and a rule for port 53.
- `xray.exe` runs as a child process; the supervisor waits for the adapter with the assigned addresses and then adds routes.

### Build

Go 1.26+ is required.

```sh
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -tags production -ldflags "-H windowsgui -s -w" -o Krilvox.exe .
```

`-H windowsgui` hides the console window: the app starts as a GUI process (log in `%ProgramData%\Krilvox\logs\krilvox.log`). Closing the window hides Krilvox to the system tray — tunnels keep running; full exit is via the tray menu item «Exit». Zoom (Ctrl+±/wheel) and page reload (Ctrl+R/F5) are disabled.

Windows resources (administrator manifest, icon, version) are built from `packaging/win/rsrc.rc` into `rsrc_windows_amd64.syso`:

```sh
(cd packaging/win && x86_64-w64-mingw32-windres -i rsrc.rc -O coff -o ../../rsrc_windows_amd64.syso)
```

Linux and macOS (preview: the interface starts, but the network layer is Windows-only for now):

```sh
# Linux: needs libgtk-3-dev, libwebkit2gtk-4.1-dev, pkg-config
CGO_ENABLED=1 go build -tags production -ldflags "-s -w" -o Krilvox .

# macOS
CGO_ENABLED=1 go build -tags production -ldflags "-s -w" -o Krilvox .
```

Tests:

```sh
go test ./internal/...
```

### CI and releases

GitHub Actions (`.github/workflows/release.yml`): tests on every push/PR; on a `v*` tag (or a manual run with a version) it builds `Krilvox-<version>-win64-setup.exe` (Windows x64 installer, engines embedded), `Krilvox-<version>-linux-amd64` (raw executable) and `Krilvox-<version>-macos-{arm64,amd64}.dmg`, then creates a GitHub Release with `SHA256SUMS.txt`. Xray-core (v26.12.22) and `wintun.dll` are downloaded from the official Xray-core release during the build and embedded into the binary (`internal/embedded/files`).

## Files

`%ProgramData%\Krilvox\` (ACL restricted to SYSTEM and Administrators):

| Path | Purpose |
|---|---|
| `profiles\<id>\meta.json`, `config.conf`/`config.json` | profiles and their configs |
| `subscriptions.json` | subscriptions (URL, profiles, update time, auto-update) |
| `runtime\<id>\` | runtime config of an active tunnel |
| `engines\<component>\` | engines (`xray`) + `VERSION`; when started from a network path, the engine is copied here |
| `service\<hash>\Krilvox.exe`, `service\<hash>\wintun.dll` | AWG/WG tunnel service host (own folder per build) |
| `state\killswitch.json` | saved kill-switch routes/rules for recovery |
| `logs\` | logs (`krilvox.log`, `tunnel-<name>.log`) |
| `settings.json` | settings (`kill_switch`, `manifest_url`, `selected_id`, `language`, `theme`, `accent`) |

Next to the exe:

```
Krilvox.exe
engines\
  awg\    wintun.dll, VERSION
  xray\   xray.exe, wintun.dll, geoip.dat, geosite.dat, VERSION
manifest.example.json
README.md
```

`settings.json`, `subscriptions.json` and `meta.json` stay compatible with earlier versions.

On first launch, the old-name data folder `%ProgramData%\TunnelDeck` is renamed to `%ProgramData%\Krilvox` (profiles, settings and `state\hwid.txt` are kept). If the old folder is locked by a running TunnelDeck service and cannot be renamed, the app keeps using it; legacy `td-*` services, `td-*`/`tdx*` adapters and `TunnelDeck` firewall rules are cleaned up on start and exit.

## GeoIP data

Tor circuit country flags use a compact embedded IP-to-country table derived from DB-IP Lite (IP Geolocation by DB-IP, https://db-ip.com, CC BY 4.0).
