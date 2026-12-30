//go:build windows

package platform

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"unicode/utf16"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"github.com/amnezia-vpn/amneziawg-windows/v3/tunnel/winipcfg"

	"krilvox/internal/model"
)

const (
	ksGroup       = "Krilvox"
	ksGroupLegacy = "TunnelDeck"
)

func IsSupported() bool { return true }

func IsAdmin() bool {
	tok := windows.GetCurrentProcessToken()
	return tok.IsElevated()
}

// Snapshot снимает сетевое состояние через нативные Win32 API (без PowerShell).
func Snapshot() (NetSnapshot, error) {
	snap := NetSnapshot{Admin: IsAdmin()}
	adapters, err := winipcfg.GetAdaptersAddresses(winipcfg.AddressFamily(0), 0)
	if err != nil {
		return snap, err
	}
	aliasOf := map[uint32]string{}
	for _, a := range adapters {
		alias := a.FriendlyName()
		aliasOf[a.IfIndex] = alias
		if a.IPv6IfIndex != 0 {
			aliasOf[a.IPv6IfIndex] = alias
		}
		status := "Down"
		if a.OperStatus == winipcfg.IfOperStatusUp {
			status = "Up"
		}
		mtu := a.MTU
		if mtu > 65535 {
			mtu = 0
		}
		snap.Adapters = append(snap.Adapters, AdapterInfo{
			IfIndex: a.IfIndex, Alias: alias, Description: a.Description(), Status: status,
		})
		// Метрики и состояние по семействам.
		for _, fam := range []struct {
			af   winipcfg.AddressFamily
			name string
		}{{winipcfg.AddressFamily(windows.AF_INET), "IPv4"}, {winipcfg.AddressFamily(windows.AF_INET6), "IPv6"}} {
			if row, err := a.LUID.IPInterface(fam.af); err == nil && row != nil {
				idx := a.IfIndex
				if fam.name == "IPv6" && a.IPv6IfIndex != 0 {
					idx = a.IPv6IfIndex
				}
				state := "Disconnected"
				if row.Connected {
					state = "Up"
				}
				m := row.Metric
				if m > 0x7fffffff {
					m = 0x7fffffff
				}
				nlmtu := row.NLMTU
				if nlmtu == 0 || nlmtu > 65535 {
					nlmtu = mtu
				}
				snap.Interfaces = append(snap.Interfaces, NetInterface{
					IfIndex: idx, Alias: alias, Family: fam.name, Metric: m, MTU: nlmtu, State: state,
				})
			}
		}
	}
	for _, fam := range []struct {
		af   winipcfg.AddressFamily
		name string
	}{{winipcfg.AddressFamily(windows.AF_INET), "IPv4"}, {winipcfg.AddressFamily(windows.AF_INET6), "IPv6"}} {
		if rows, err := winipcfg.GetUnicastIPAddressTable(fam.af); err == nil {
			for _, r := range rows {
				ip := r.Address.IP()
				if ip == nil {
					continue
				}
				snap.IPs = append(snap.IPs, NetIP{
					IfIndex: r.InterfaceIndex, Alias: aliasOf[r.InterfaceIndex],
					Address: ip.String(), PrefixLength: r.OnLinkPrefixLength,
				})
			}
		}
		if rows, err := winipcfg.GetIPForwardTable2(fam.af); err == nil {
			for _, r := range rows {
				nh := r.NextHop.IP()
				if nh == nil {
					continue
				}
				metric := r.Metric
				if metric > 0x7fffffff {
					metric = 0x7fffffff
				}
				if r.DestinationPrefix.PrefixLength == 0 {
					snap.Defaults = append(snap.Defaults, DefaultRoute{
						IfIndex: r.InterfaceIndex, Alias: aliasOf[r.InterfaceIndex], Family: fam.name,
						NextHop: nh.String(), RouteMetric: metric,
					})
					// Маршрут по умолчанию тоже попадает в Routes: HasRoute
					// проверяет наличие 0.0.0.0/0 через интерфейс туннеля.
				}
				ipnet := r.DestinationPrefix.IPNet()
				if ipnet.IP == nil {
					continue
				}
				ones, bits := ipnet.Mask.Size()
				if ones == 0 && bits == 0 {
					continue
				}
				snap.Routes = append(snap.Routes, RouteEntry{
					Prefix: ipnet.String(), IfIndex: r.InterfaceIndex, Alias: aliasOf[r.InterfaceIndex],
					Family: fam.name, NextHop: nh.String(), RouteMetric: metric,
				})
			}
		}
	}
	if rows, err := winipcfg.GetIfTable2Ex(winipcfg.MibIfEntryNormal); err == nil {
		for _, r := range rows {
			snap.Stats = append(snap.Stats, AdapterStats{
				Alias: r.Alias(), ReceivedBytes: r.InOctets, SentBytes: r.OutOctets,
			})
		}
	}
	return snap, nil
}

func runPS(script string) (string, error) {
	wrapped := "$ErrorActionPreference='Stop'; $ProgressPreference='SilentlyContinue'; " +
		"[Console]::OutputEncoding=[System.Text.UTF8Encoding]::new($false); " + script
	cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-Command", wrapped)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	if err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = strings.TrimSpace(stdout.String())
		}
		if msg == "" {
			msg = err.Error()
		}
		return "", fmt.Errorf("%s", msg)
	}
	return strings.TrimSpace(stdout.String()), nil
}

func psQuote(s string) string { return strings.ReplaceAll(s, "'", "''") }

// RunNetOps выполняет пакет сетевых операций одной командой PowerShell.
func RunNetOps(ops []NetOp) error {
	if len(ops) == 0 {
		return nil
	}
	if !IsAdmin() {
		return errors.New("нужны права администратора")
	}
	var lines []string
	for _, op := range ops {
		switch op.Kind {
		case OpRemoveRoute:
			if err := removeRouteNative(op.IfIndex, op.Prefix, op.NextHop); err != nil {
				return err
			}
		case OpAddRoute:
			metric := op.Metric
			if metric == 0 {
				metric = 1
			}
			if err := addRouteNative(op.IfIndex, op.Prefix, op.NextHop, metric); err != nil {
				return err
			}
		case OpSetMetric:
			if err := setInterfaceMetricNative(op.IfIndex, op.Family, op.Metric); err != nil {
				return err
			}
		case OpSetDNS:
			var servers []string
			for _, s := range append(append([]string{}, op.V4...), op.V6...) {
				servers = append(servers, "'"+psQuote(s)+"'")
			}
			lines = append(lines, fmt.Sprintf(
				"try { Set-DnsClientServerAddress -InterfaceIndex %d -ServerAddresses @(%s) -ErrorAction Stop | Out-Null } catch { throw 'DNS интерфейса %d: ' + $_.Exception.Message }",
				op.IfIndex, strings.Join(servers, ","), op.IfIndex))
		case OpResetDNS:
			lines = append(lines, fmt.Sprintf(
				"try { Set-DnsClientServerAddress -InterfaceIndex %d -ResetServerAddresses -ErrorAction Stop | Out-Null } catch { }", op.IfIndex))
		}
	}
	if len(lines) == 0 {
		return nil
	}
	_, err := runPS(strings.Join(lines, "\n"))
	return err
}

func KillSwitchRemoveRules() error {
	script := fmt.Sprintf(
		"try { Remove-NetFirewallRule -Group '%s' -PolicyStore ActiveStore -ErrorAction SilentlyContinue | Out-Null } catch { }; "+
			"try { Remove-NetFirewallRule -Group '%s' -ErrorAction SilentlyContinue | Out-Null } catch { }; "+
			"try { Remove-NetFirewallRule -Group '%s' -PolicyStore ActiveStore -ErrorAction SilentlyContinue | Out-Null } catch { }; "+
			"try { Remove-NetFirewallRule -Group '%s' -ErrorAction SilentlyContinue | Out-Null } catch { }; exit 0",
		ksGroup, ksGroup, ksGroupLegacy, ksGroupLegacy)
	_, err := runPS(script)
	return err
}

func KillSwitchInstallRules(endpoints []netip.Addr, physicalAliases []string) error {
	_ = KillSwitchRemoveRules()
	if len(physicalAliases) == 0 {
		return nil
	}
	exclV4 := []netip.Prefix{
		netip.MustParsePrefix("255.255.255.255/32"),
		netip.MustParsePrefix("0.0.0.0/32"),
	}
	exclV6 := []netip.Prefix{
		netip.MustParsePrefix("ff02::/16"),
		netip.MustParsePrefix("fe80::/10"),
		netip.MustParsePrefix("ff01::/16"),
	}
	for _, ip := range endpoints {
		if ip.Is4() {
			exclV4 = append(exclV4, netip.PrefixFrom(ip, 32))
		} else {
			exclV6 = append(exclV6, netip.PrefixFrom(ip, 128))
		}
	}
	compV4 := ComplementPrefixes(false, exclV4)
	compV6 := ComplementPrefixes(true, exclV6)
	var b strings.Builder
	ruleNo := 0
	addChunk := func(family, alias string, chunk []netip.Prefix) {
		ruleNo++
		var addrs []string
		for _, p := range chunk {
			addrs = append(addrs, "'"+p.String()+"'")
		}
		fmt.Fprintf(&b, "New-NetFirewallRule -DisplayName 'Krilvox KS %d %s' -Group '%s' -Direction Outbound -Action Block -Profile Any -InterfaceAlias '%s' -RemoteAddress @(%s) -Enabled True -PolicyStore ActiveStore -ErrorAction Stop | Out-Null\n",
			ruleNo, family, ksGroup, psQuote(alias), strings.Join(addrs, ","))
	}
	for _, alias := range physicalAliases {
		for _, chunk := range chunks(compV4, 20) {
			addChunk("IPv4", alias, chunk)
		}
		for _, chunk := range chunks(compV6, 20) {
			addChunk("IPv6", alias, chunk)
		}
	}
	if b.Len() == 0 {
		return nil
	}
	wrapped := fmt.Sprintf("try { %s } catch { Remove-NetFirewallRule -Group '%s' -PolicyStore ActiveStore -ErrorAction SilentlyContinue | Out-Null; throw $_.Exception.Message }", b.String(), ksGroup)
	_, err := runPS(wrapped)
	return err
}

const torRuleGroup = "Krilvox Tor"

// TorInstallRules запрещает tor.exe выходить в сеть через физические адаптеры:
// трафик Tor разрешён только через VPN-интерфейс (на него запрета нет).
func TorInstallRules(program string, physicalAliases []string) error {
	_ = TorRemoveRules()
	program = strings.TrimSpace(program)
	if program == "" || len(physicalAliases) == 0 {
		return nil
	}
	var b strings.Builder
	n := 0
	for _, alias := range physicalAliases {
		n++
		fmt.Fprintf(&b, "New-NetFirewallRule -DisplayName 'Krilvox Tor %d' -Group '%s' -Direction Outbound -Action Block -Program '%s' -InterfaceAlias '%s' -Enabled True -PolicyStore ActiveStore -ErrorAction Stop | Out-Null\n",
			n, torRuleGroup, psQuote(program), psQuote(alias))
	}
	wrapped := fmt.Sprintf("try { %s } catch { Remove-NetFirewallRule -Group '%s' -PolicyStore ActiveStore -ErrorAction SilentlyContinue | Out-Null; throw $_.Exception.Message }", b.String(), torRuleGroup)
	_, err := runPS(wrapped)
	return err
}

func TorRemoveRules() error {
	script := fmt.Sprintf(
		"try { Remove-NetFirewallRule -Group '%s' -PolicyStore ActiveStore -ErrorAction SilentlyContinue | Out-Null } catch { }; "+
			"try { Remove-NetFirewallRule -Group '%s' -ErrorAction SilentlyContinue | Out-Null } catch { }; exit 0",
		torRuleGroup, torRuleGroup)
	_, err := runPS(script)
	return err
}

func chunks(in []netip.Prefix, size int) [][]netip.Prefix {
	var out [][]netip.Prefix
	for len(in) > size {
		out = append(out, in[:size])
		in = in[size:]
	}
	if len(in) > 0 {
		out = append(out, in)
	}
	return out
}

func RestoreDefaults(removed []RemovedDefault) error {
	var ops []NetOp
	for _, d := range removed {
		metric := d.RouteMetric
		if metric == 0 {
			metric = 1
		}
		ops = append(ops, AddRoute(d.Prefix(), d.IfIndex, d.NextHop, metric))
	}
	return RunNetOps(ops)
}

// CleanupStale снимает правила firewall и возвращает удалённые ранее default-маршруты.
func CleanupStale(state *KillSwitchState) error {
	var errs []string
	if err := KillSwitchRemoveRules(); err != nil {
		errs = append(errs, err.Error())
	}
	if state != nil && len(state.RemovedDefaults) > 0 {
		if err := RestoreDefaults(state.RemovedDefaults); err != nil {
			errs = append(errs, err.Error())
		}
	}
	if len(errs) > 0 {
		return errors.New(strings.Join(errs, "; "))
	}
	return nil
}

func decodeWSLOutput(b []byte) string {
	looksUTF16 := len(b) >= 2 && (b[0] == 0xFF && b[1] == 0xFE || func() bool {
		for i := 1; i < len(b) && i < 32; i += 2 {
			if b[i] == 0 {
				return true
			}
		}
		return false
	}())
	var text string
	if looksUTF16 {
		if b[0] == 0xFF && b[1] == 0xFE {
			b = b[2:]
		}
		units := make([]uint16, 0, len(b)/2)
		for i := 0; i+1 < len(b); i += 2 {
			units = append(units, binary.LittleEndian.Uint16(b[i:i+2]))
		}
		text = string(utf16.Decode(units))
	} else {
		text = string(b)
	}
	return strings.ReplaceAll(text, "\x00", "")
}

func ProbeWSL() model.WslStatus {
	var st model.WslStatus
	if snap, err := Snapshot(); err == nil {
		for _, a := range snap.Adapters {
			low := strings.ToLower(a.Alias)
			if strings.Contains(low, "wsl") {
				st.Present = true
				st.Adapter = a.Alias
				break
			}
		}
	}
	if out, err := hiddenOutput("wsl.exe", "-l", "-q"); err == nil {
		text := decodeWSLOutput(out)
		for _, line := range strings.Split(text, "\n") {
			s := strings.TrimSpace(line)
			if s != "" && len(st.Distros) < 16 {
				st.Distros = append(st.Distros, s)
			}
		}
	}
	if len(st.Distros) > 0 {
		if out, err := hiddenOutput("wsl.exe", "--exec", "sh", "-lc", "grep -E '^nameserver' /etc/resolv.conf 2>/dev/null | awk '{print $2}' | tr '\\n' ' '"); err == nil {
			for _, tok := range strings.Fields(decodeWSLOutput(out)) {
				if _, err := netip.ParseAddr(tok); err == nil {
					st.ResolvNameserver = append(st.ResolvNameserver, tok)
				}
			}
		}
	}
	if st.Present {
		if len(st.Distros) == 0 {
			st.Note = "Адаптер WSL найден, но дистрибутивы не установлены"
		} else {
			st.Note = "WSL2 (NAT) выходит в сеть через хост: маршрут по умолчанию и DNS хоста применяются к WSL автоматически"
		}
	} else {
		st.Note = "WSL не обнаружен (нет адаптера vEthernet (WSL))"
	}
	return st
}

func hiddenOutput(name string, args ...string) ([]byte, error) {
	cmd := exec.Command(name, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	return cmd.Output()
}

// RemoveTunnelAdapters удаляет оставшиеся сетевые интерфейсы Krilvox (kr-*, krx*),
// а также адаптеры прежнего имени TunnelDeck (td-*, tdx*).
func RemoveTunnelAdapters() error {
	script := "Get-NetAdapter -ErrorAction SilentlyContinue | Where-Object { $_.Name -like 'kr-*' -or $_.Name -like 'krx*' -or $_.Name -like 'td-*' -or $_.Name -like 'tdx*' } | " +
		"ForEach-Object { try { Remove-NetAdapter -Name $_.Name -Confirm:$false -ErrorAction SilentlyContinue | Out-Null } catch { } }; exit 0"
	_, err := runPS(script)
	return err
}

// KillOrphanXray завершает процессы xray.exe, запущенные из каталога движков Krilvox.
func KillOrphanXray(dir string) {
	dir = filepath.Clean(strings.TrimSpace(dir))
	if dir == "" || dir == "." || dir == string(filepath.Separator) {
		return
	}
	pattern := psQuote(dir) + "*"
	script := fmt.Sprintf("Get-CimInstance Win32_Process -Filter \"Name='xray.exe'\" -ErrorAction SilentlyContinue | "+
		"Where-Object { $_.ExecutablePath -like '%s' } | ForEach-Object { Stop-Process -Id $_.ProcessId -Force -ErrorAction SilentlyContinue }; exit 0", pattern)
	_, _ = runPS(script)
}

// KillOrphanTor завершает tor.exe, запущенные из каталога движка Tor.
func KillOrphanTor(dir string) {
	dir = filepath.Clean(strings.TrimSpace(dir))
	if dir == "" || dir == "." || dir == string(filepath.Separator) {
		return
	}
	pattern := psQuote(dir) + "*"
	script := fmt.Sprintf("Get-CimInstance Win32_Process -Filter \"Name='tor.exe'\" -ErrorAction SilentlyContinue | "+
		"Where-Object { $_.ExecutablePath -like '%s' } | ForEach-Object { Stop-Process -Id $_.ProcessId -Force -ErrorAction SilentlyContinue }; exit 0", pattern)
	_, _ = runPS(script)
}

const autoStartValueName = "Krilvox"

// SetAutoStart пишет/удаляет значение в HKCU\Software\Microsoft\Windows\CurrentVersion\Run.
func SetAutoStart(enabled bool) error {
	key, _, err := registry.CreateKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Run`, registry.SET_VALUE|registry.QUERY_VALUE)
	if err != nil {
		return err
	}
	defer key.Close()
	if !enabled {
		if err := key.DeleteValue(autoStartValueName); err != nil && !errors.Is(err, registry.ErrNotExist) {
			return err
		}
		return nil
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	return key.SetStringValue(autoStartValueName, `"`+exe+`"`)
}
