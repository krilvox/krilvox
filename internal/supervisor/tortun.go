package supervisor

import (
	"fmt"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"time"

	"krilvox/internal/engine"
	"krilvox/internal/model"
	"krilvox/internal/platform"
	"krilvox/internal/store"
	"krilvox/internal/xraycfg"
)

type torTunState struct {
	handle  *engine.Handle
	alias   string
	ifIndex uint32
	slot    int
}

// torTunSlotFree выбирает слот TUN-интерфейса для прозрачного Tor, не
// пересекаясь со слотами Xray-профилей.
func (s *Supervisor) torTunSlotFree() (int, error) {
	used := map[int]bool{}
	for _, r := range s.running {
		if r.Engine == model.EngineXray && r.Slot > 0 {
			used[r.Slot] = true
		}
	}
	for slot := 1; slot <= 60; slot++ {
		if !used[slot] {
			return slot, nil
		}
	}
	return 0, fmt.Errorf("слишком много одновременных TUN-интерфейсов (максимум 60)")
}

// startTorTun поднимает прозрачный TUN-интерфейс через Xray-core, который
// направляет весь системный трафик в локальный SOCKS5 встроенного Tor. Tor
// при этом остаётся в VPN-туннеле: /32 маршруты к его guard/directory узлам
// идут через VPN-интерфейс напрямую.
func (s *Supervisor) startTorTun(r *Running) error {
	if s.torTun != nil {
		return nil
	}
	active, ready, addr, _ := s.tor.Status()
	if !active || !ready {
		return fmt.Errorf("Tor ещё не готов")
	}
	_, portStr, ok := strings.Cut(addr, ":")
	if !ok {
		return fmt.Errorf("некорректный адрес Tor %q", addr)
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port <= 0 || port > 65535 {
		return fmt.Errorf("некорректный порт Tor %q", addr)
	}
	slot, err := s.torTunSlotFree()
	if err != nil {
		return err
	}
	socksPort, err := allocateLocalPort()
	if err != nil {
		return err
	}
	cfg := map[string]any{
		"log": map[string]any{"loglevel": "warning"},
		"dns": map[string]any{"servers": []any{"https://1.1.1.1/dns-query", "https://1.0.0.1/dns-query"}},
		"outbounds": []any{
			map[string]any{
				"tag": "tor", "protocol": "socks",
				"settings": map[string]any{"servers": []any{
					map[string]any{"address": "127.0.0.1", "port": port},
				}},
			},
		},
	}
	built, err := xraycfg.BuildRuntime(cfg, slot, socksPort)
	if err != nil {
		return fmt.Errorf("конфиг Tor TUN: %w", err)
	}
	// Исходящий Xray здесь — только локальный SOCKS5 Tor (127.0.0.1), поэтому
	// привязка исходящих к интерфейсу по умолчанию не нужна и мешала бы loopback.
	if arr, ok := built.Value["inbounds"].([]any); ok {
		for _, it := range arr {
			m, _ := it.(map[string]any)
			if m == nil || m["protocol"] != "tun" {
				continue
			}
			if st, ok := m["settings"].(map[string]any); ok {
				delete(st, "autoOutboundsInterface")
			}
		}
	}
	pretty, err := xraycfg.MarshalPretty(built.Value)
	if err != nil {
		return fmt.Errorf("сериализация конфига Tor TUN: %w", err)
	}
	dir := s.paths.RuntimeDir("tor-tun")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("каталог Tor TUN: %w", err)
	}
	cfgPath := dir + "/xray.json"
	if err := store.WriteFileAtomic(cfgPath, pretty); err != nil {
		return fmt.Errorf("конфиг Tor TUN не записан: %w", err)
	}
	handle, err := s.engine.StartTunnel(model.EngineXray, "tor-tun", cfgPath)
	if err != nil {
		return err
	}
	var expected []netip.Prefix
	for _, s2 := range built.AdapterIPs() {
		if pref, perr := netip.ParsePrefix(s2); perr == nil {
			expected = append(expected, pref)
		}
	}
	run := &Running{
		ProfileID: "tor-tun", Engine: model.EngineXray, Handle: handle, Alias: built.InterfaceName,
		ExpectedIPs: expected, SystemDNS: built.AdapterDNS(), TunnelName: "tor-tun", Slot: slot,
		StartedAt: time.Now(),
	}
	ifIndex, err := s.waitForInterface(run, 25*time.Second)
	if err != nil {
		_ = s.engine.StopTunnel(handle)
		return err
	}
	ops := []platform.NetOp{
		platform.SetMetricOp(ifIndex, "IPv4", 1),
		platform.SetMetricOp(ifIndex, "IPv6", 1),
		platform.AddRoute("0.0.0.0/0", ifIndex, "0.0.0.0", 1),
		platform.AddRoute("::/0", ifIndex, "::", 1),
		platform.SetDNSOp(ifIndex, []string{built.DNSV4}, []string{built.DNSV6}),
	}
	if err := platform.RunNetOps(ops); err != nil {
		_ = platform.RunNetOps([]platform.NetOp{
			platform.RemoveRoute("0.0.0.0/0", ifIndex, "0.0.0.0"),
			platform.RemoveRoute("::/0", ifIndex, "::"),
		})
		_ = s.engine.StopTunnel(handle)
		return fmt.Errorf("маршруты Tor TUN: %w", err)
	}
	s.torTun = &torTunState{handle: handle, alias: built.InterfaceName, ifIndex: ifIndex, slot: slot}
	name := r.ProfileID
	if p, ok := s.findProfile(r.ProfileID); ok {
		name = p.Meta.Name
	}
	s.log("info", fmt.Sprintf("Tor: прозрачный режим включён — весь трафик идёт через VPN «%s» → Tor (интерфейс %s)", name, built.InterfaceName))
	return nil
}

func (s *Supervisor) stopTorTun() {
	tun := s.torTun
	if tun == nil {
		return
	}
	s.torTun = nil
	_ = platform.RunNetOps([]platform.NetOp{
		platform.RemoveRoute("0.0.0.0/0", tun.ifIndex, "0.0.0.0"),
		platform.RemoveRoute("::/0", tun.ifIndex, "::"),
	})
	_ = s.engine.StopTunnel(tun.handle)
	s.log("info", "Tor: прозрачный режим выключен")
}

// addTorRelayRoute направляет трафик к узлу Tor (guard/directory authority)
// через VPN-интерфейс, чтобы он не попал в собственный TUN Tor.
func (s *Supervisor) addTorRelayRoute(ip string, vpnIfIndex uint32) error {
	ip = strings.TrimSpace(ip)
	ip = strings.Trim(ip, "[]")
	addr, err := netip.ParseAddr(ip)
	if err != nil {
		return fmt.Errorf("некорректный адрес Tor-узла %q", ip)
	}
	addr = addr.Unmap()
	bits := addr.BitLen()
	nextHop := "0.0.0.0"
	if addr.Is6() {
		nextHop = "::"
	}
	prefix := netip.PrefixFrom(addr, bits).String()
	key := prefix + "|" + strconv.FormatUint(uint64(vpnIfIndex), 10)
	s.torRelayMu.Lock()
	defer s.torRelayMu.Unlock()
	if s.torRelayRoutes == nil {
		s.torRelayRoutes = map[string]appliedRoute{}
	}
	if _, ok := s.torRelayRoutes[key]; ok {
		return nil
	}
	op := platform.AddRoute(prefix, vpnIfIndex, nextHop, 1)
	if err := platform.RunNetOps([]platform.NetOp{op}); err != nil {
		return err
	}
	s.torRelayRoutes[key] = appliedRoute{Prefix: prefix, IfIndex: vpnIfIndex, NextHop: nextHop}
	return nil
}

// clearTorRelayRoutes снимает /32 маршруты к узлам Tor.
func (s *Supervisor) clearTorRelayRoutes() {
	s.torRelayMu.Lock()
	routes := make([]appliedRoute, 0, len(s.torRelayRoutes))
	for _, rt := range s.torRelayRoutes {
		routes = append(routes, rt)
	}
	s.torRelayRoutes = nil
	s.torRelayMu.Unlock()
	if len(routes) == 0 {
		return
	}
	ops := make([]platform.NetOp, 0, len(routes))
	for _, rt := range routes {
		ops = append(ops, platform.RemoveRoute(rt.Prefix, rt.IfIndex, rt.NextHop))
	}
	_ = platform.RunNetOps(ops)
}
