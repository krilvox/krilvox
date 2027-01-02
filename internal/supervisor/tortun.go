package supervisor

import (
	"errors"
	"fmt"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"time"

	"krilvox/internal/applog"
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

type torTunStartResult struct {
	state      *torTunState
	vpnIfIndex uint32
	err        error
}

var errTorTunCanceled = errors.New("запуск Tor TUN отменён")

// torTunSlotFree выбирает слот TUN-интерфейса для прозрачного Tor, не
// пересекаясь со слотами Xray-профилей и запускаемым сейчас Tor TUN.
func (s *Supervisor) torTunSlotFree() (int, error) {
	used := map[int]bool{}
	for _, r := range s.running {
		if r.Engine == model.EngineXray && r.Slot > 0 {
			used[r.Slot] = true
		}
	}
	if s.torTun != nil && s.torTun.slot > 0 {
		used[s.torTun.slot] = true
	}
	if s.torTunPendingSlot > 0 {
		used[s.torTunPendingSlot] = true
	}
	for slot := 1; slot <= 60; slot++ {
		if !used[slot] {
			return slot, nil
		}
	}
	return 0, fmt.Errorf("слишком много одновременных TUN-интерфейсов (максимум 60)")
}

// launchTorTun запускает прозрачный TUN-интерфейс в фоне: ожидание адаптера
// и запуск Xray-core могут занимать десятки секунд, поэтому цикл супервизора
// не должен их ждать. Результат возвращается через s.torTunResults.
func (s *Supervisor) launchTorTun(r *Running) {
	if s.torTun != nil || s.torTunBusy {
		return
	}
	active, ready, addr, _ := s.tor.Status()
	if !active || !ready {
		return
	}
	slot, err := s.torTunSlotFree()
	if err != nil {
		s.log("warn", "Tor TUN: "+err.Error())
		return
	}
	s.torTunBusy = true
	s.torTunPendingSlot = slot
	s.torTunAbort.Store(false)
	done := make(chan struct{})
	s.torTunStartDone = done
	iface := r.IfIndex
	go func() {
		var st *torTunState
		err := applog.Run("tortun.start", func() error {
			var err error
			st, err = s.buildTorTun(slot, addr, iface)
			return err
		})
		s.torTunResults <- torTunStartResult{state: st, vpnIfIndex: iface, err: err}
		close(done)
	}()
}

// torTunRuntime собирает конфиг Xray для прозрачного Tor: TUN-инбаунд с
// маршрутом по умолчанию в локальный SOCKS5 Tor. Формат outbound'а socks —
// плоский (address/port прямо в settings): вложенный settings.servers в
// текущем Xray-core удалён и приводит к ошибке разбора конфига.
func torTunRuntime(port, slot, socksPort int) (*xraycfg.Runtime, error) {
	cfg := map[string]any{
		"log": map[string]any{"loglevel": "warning"},
		"dns": map[string]any{"servers": []any{"https://1.1.1.1/dns-query", "https://1.0.0.1/dns-query"}},
		"outbounds": []any{
			map[string]any{
				"tag": "tor", "protocol": "socks",
				"settings": map[string]any{"address": "127.0.0.1", "port": port},
			},
		},
	}
	built, err := xraycfg.BuildRuntime(cfg, slot, socksPort)
	if err != nil {
		return nil, fmt.Errorf("конфиг Tor TUN: %w", err)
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
	return built, nil
}

// buildTorTun поднимает TUN-интерфейс через Xray-core, направляющий весь
// системный трафик в локальный SOCKS5 встроенного Tor. Tor при этом остаётся
// в VPN-туннеле: /32 маршруты к его guard/directory узлам идут через
// VPN-интерфейс напрямую.
func (s *Supervisor) buildTorTun(slot int, addr string, vpnIfIndex uint32) (*torTunState, error) {
	_, portStr, ok := strings.Cut(addr, ":")
	if !ok {
		return nil, fmt.Errorf("некорректный адрес Tor %q", addr)
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port <= 0 || port > 65535 {
		return nil, fmt.Errorf("некорректный порт Tor %q", addr)
	}
	if s.torTunAbort.Load() {
		return nil, errTorTunCanceled
	}
	socksPort, err := allocateLocalPort()
	if err != nil {
		return nil, err
	}
	built, err := torTunRuntime(port, slot, socksPort)
	if err != nil {
		return nil, err
	}
	pretty, err := xraycfg.MarshalPretty(built.Value)
	if err != nil {
		return nil, fmt.Errorf("сериализация конфига Tor TUN: %w", err)
	}
	dir := s.paths.RuntimeDir("tor-tun")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("каталог Tor TUN: %w", err)
	}
	cfgPath := dir + "/xray.json"
	if err := store.WriteFileAtomic(cfgPath, pretty); err != nil {
		return nil, fmt.Errorf("конфиг Tor TUN не записан: %w", err)
	}
	handle, err := s.engine.StartTunnel(model.EngineXray, "tor-tun", cfgPath)
	if err != nil {
		return nil, err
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
	ifIndex, err := s.waitForInterfaceAbort(run, 25*time.Second, &s.torTunAbort)
	if err != nil {
		_ = s.engine.StopTunnel(handle)
		return nil, err
	}
	if s.torTunAbort.Load() {
		_ = s.engine.StopTunnel(handle)
		return nil, errTorTunCanceled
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
		return nil, fmt.Errorf("маршруты Tor TUN: %w", err)
	}
	if s.torTunAbort.Load() {
		_ = platform.RunNetOps([]platform.NetOp{
			platform.RemoveRoute("0.0.0.0/0", ifIndex, "0.0.0.0"),
			platform.RemoveRoute("::/0", ifIndex, "::"),
		})
		_ = s.engine.StopTunnel(handle)
		return nil, errTorTunCanceled
	}
	return &torTunState{handle: handle, alias: built.InterfaceName, ifIndex: ifIndex, slot: slot}, nil
}

// handleTorTunResult принимает результат фонового запуска Tor TUN в цикле
// супервизора и либо вводит его в работу, либо сразу снимает.
func (s *Supervisor) handleTorTunResult(res torTunStartResult) {
	s.torTunBusy = false
	s.torTunPendingSlot = 0
	s.torTunStartDone = nil
	if res.err != nil {
		if !errors.Is(res.err, errTorTunCanceled) {
			s.torTunError = res.err.Error()
			s.log("warn", "Tor TUN: "+s.torTunError)
			s.refreshView()
		}
		return
	}
	accepted := false
	var r *Running
	if s.settings.TorEnabled && s.torTun == nil && !s.torTunAbort.Load() {
		if want, rr := s.torWanted(); want && rr != nil && rr.IfIndex == res.vpnIfIndex {
			accepted = true
			r = rr
		}
	}
	if !accepted {
		s.discardTorTun(res.state)
		return
	}
	s.torTun = res.state
	s.torTunError = ""
	name := r.ProfileID
	if p, ok := s.findProfile(r.ProfileID); ok {
		name = p.Meta.Name
	}
	s.log("info", fmt.Sprintf("Tor: прозрачный режим включён — весь трафик идёт через VPN «%s» → Tor (интерфейс %s)", name, res.state.alias))
	s.refreshView()
}

// stopTunnelWait останавливает движок и ждёт завершения не дольше wait.
// Закрытие Xray TUN нужно завершить до остановки следующего туннеля: Xray
// подменяет net.DefaultResolver на весь процесс и восстанавливает его в
// порядке, обратном запуску.
func (s *Supervisor) stopTunnelWait(h *engine.Handle, wait time.Duration) {
	if h == nil {
		return
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer applog.RecoverPanic("tortun.stop")
		_ = s.engine.StopTunnel(h)
	}()
	select {
	case <-done:
	case <-time.After(wait):
	}
}

// discardTorTun снимает маршруты и останавливает TUN-интерфейс, который не
// был принят в работу (Tor выключили или VPN сменился во время запуска).
func (s *Supervisor) discardTorTun(st *torTunState) {
	if st == nil {
		return
	}
	_ = platform.RunNetOps([]platform.NetOp{
		platform.RemoveRoute("0.0.0.0/0", st.ifIndex, "0.0.0.0"),
		platform.RemoveRoute("::/0", st.ifIndex, "::"),
	})
	s.stopTunnelWait(st.handle, 3*time.Second)
}

func (s *Supervisor) stopTorTun() {
	s.torTunAbort.Store(true)
	s.torTunError = ""
	// Если TUN ещё запускается в фоне, дожидаемся его отмены и закрытия,
	// чтобы интерфейс и подменённый резолвер не остались после остановки.
	if s.torTunBusy && s.torTunStartDone != nil {
		select {
		case <-s.torTunStartDone:
		case <-time.After(3 * time.Second):
		}
		if s.torTunBusy {
			select {
			case res := <-s.torTunResults:
				s.torTunBusy = false
				s.torTunPendingSlot = 0
				s.torTunStartDone = nil
				s.discardTorTun(res.state)
			default:
			}
		}
	}
	tun := s.torTun
	if tun == nil {
		return
	}
	s.torTun = nil
	_ = platform.RunNetOps([]platform.NetOp{
		platform.RemoveRoute("0.0.0.0/0", tun.ifIndex, "0.0.0.0"),
		platform.RemoveRoute("::/0", tun.ifIndex, "::"),
	})
	s.stopTunnelWait(tun.handle, 3*time.Second)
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
