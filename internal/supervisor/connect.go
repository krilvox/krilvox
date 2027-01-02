package supervisor

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/netip"
	"os"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	"krilvox/internal/model"
	"krilvox/internal/platform"
	"krilvox/internal/profiles"
	"krilvox/internal/routing"
	"krilvox/internal/store"
	"krilvox/internal/xraycfg"
)

func (s *Supervisor) connectProfile(id string) {
	_ = s.connectProfileMode(id, false)
}

// connectProfileMode подключает профиль. auto=true используется при
// восстановлении после перезагрузки: без тостов и без лишних сообщений.
func (s *Supervisor) connectProfileMode(id string, auto bool) error {
	if _, ok := s.running[id]; ok {
		return nil
	}
	if s.connecting[id] {
		return nil
	}
	p, ok := s.findProfile(id)
	if !ok {
		return fmt.Errorf("профиль не найден")
	}
	if !platform.IsSupported() {
		if !auto {
			s.toast("error", "Подключение доступно только в Windows")
		}
		return fmt.Errorf("подключение доступно только в Windows")
	}
	s.connecting[id] = true
	// Проба-рукопожатие использует тот же ключ, что и туннель: если она ещё
	// идёт в фоне, отменяем её и дожидаемся остановки до запуска движка.
	s.cancelWGProbe(id, 2*time.Second)
	delete(s.errors, id)
	s.refreshView()
	s.setBusy("Подключение: " + p.Meta.Name)
	s.log("info", fmt.Sprintf("подключение «%s» (%s)", p.Meta.Name, p.Meta.Engine.Label()))
	err := s.connectInner(p)
	delete(s.connecting, id)
	s.setBusy("")
	if err != nil {
		delete(s.hostRoutes, id)
		s.log("error", fmt.Sprintf("«%s»: %v", p.Meta.Name, err))
		s.errors[id] = err.Error()
		if !auto {
			s.toast("error", err.Error())
		}
		s.refreshView()
		return err
	}
	s.connectedWant[id] = true
	s.persistConnected()
	delete(s.restoreAttempts, id)
	s.log("info", fmt.Sprintf("«%s» подключён", p.Meta.Name))
	if !auto {
		s.toast("success", fmt.Sprintf("«%s» подключён", p.Meta.Name))
	}
	if (s.lastSnapshot.Admin || s.state.Wsl.Present) && len(s.state.Wsl.Distros) == 0 && len(s.connecting) == 0 {
		s.state.Wsl = platform.ProbeWSL()
	}
	s.updateWslHostIP()
	s.refreshView()
	return nil
}

func (s *Supervisor) connectInner(p *profiles.Loaded) error {
	if !s.snapshotLoaded {
		snap, err := platform.Snapshot()
		if err != nil {
			return err
		}
		s.lastSnapshot = snap
		s.snapshotLoaded = true
	}
	if !s.lastSnapshot.Admin {
		return fmt.Errorf("нужны права администратора: перезапустите Krilvox от имени администратора")
	}
	id := p.Meta.ID
	if len(p.Meta.HostMasks) > 0 {
		prefixes, failed, err := resolveHostMasks(p.Meta.HostMasks, lookupIPAddr)
		if err != nil {
			return err
		}
		if len(failed) > 0 {
			s.log("warn", fmt.Sprintf("«%s»: не разрешились маски хостов: %s", p.Meta.Name, strings.Join(failed, ", ")))
		}
		s.hostRoutes[id] = prefixes
	}
	if err := s.checkRouteConflicts(p); err != nil {
		delete(s.hostRoutes, id)
		return err
	}
	endpoints, err := s.resolveEndpoints(p)
	if err != nil {
		return err
	}
	tunnelName := profiles.TunnelName(p.Meta.Name, id)
	runtimeDir := s.paths.RuntimeDir(id)
	if err := os.MkdirAll(runtimeDir, 0o700); err != nil {
		return fmt.Errorf("не создаётся %s: %w", runtimeDir, err)
	}
	var running *Running
	switch {
	case p.WG != nil:
		cfgPath := runtimeDir + "/" + tunnelName + ".conf"
		text := p.WG.RuntimeConfig()
		if err := store.WriteFileAtomic(cfgPath, []byte(text)); err != nil {
			return fmt.Errorf("не записан runtime-конфиг: %w", err)
		}
		handle, err := s.engine.StartTunnel(p.Meta.Engine, tunnelName, cfgPath)
		if err != nil {
			return err
		}
		var expected []netip.Prefix
		expected = append(expected, p.WG.Interface.Addresses...)
		running = &Running{
			ProfileID: id, Engine: p.Meta.Engine, Handle: handle, Alias: tunnelName,
			ExpectedIPs: expected, SystemDNS: p.DNSServers(), Endpoints: endpoints, TunnelName: tunnelName,
			StartedAt: time.Now(),
		}
	case p.Xray != nil:
		slot, err := s.allocateXraySlot()
		if err != nil {
			return err
		}
		socksPort, err := allocateLocalPort()
		if err != nil {
			return err
		}
		built, err := xraycfg.BuildRuntime(p.Xray, slot, socksPort)
		if err != nil {
			return err
		}
		pretty, err := xraycfg.MarshalPretty(built.Value)
		if err != nil {
			return fmt.Errorf("сериализация конфига Xray: %w", err)
		}
		cfgPath := runtimeDir + "/xray.json"
		if err := store.WriteFileAtomic(cfgPath, pretty); err != nil {
			return fmt.Errorf("не записан конфиг Xray: %w", err)
		}
		handle, err := s.engine.StartTunnel(model.EngineXray, tunnelName, cfgPath)
		if err != nil {
			return err
		}
		var expected []netip.Prefix
		for _, s2 := range built.AdapterIPs() {
			if pref, err := netip.ParsePrefix(s2); err == nil {
				expected = append(expected, pref)
			}
		}
		running = &Running{
			ProfileID: id, Engine: model.EngineXray, Handle: handle, Alias: built.InterfaceName,
			ExpectedIPs: expected, SystemDNS: built.AdapterDNS(), Endpoints: endpoints,
			SocksPort: socksPort, Slot: slot, TunnelName: tunnelName,
			StartedAt: time.Now(),
		}
	default:
		return fmt.Errorf("конфигурация профиля не разобрана")
	}

	s.setBusy("Ожидание интерфейса: " + running.Alias)
	ifIndex, err := s.waitForInterface(running, 25*time.Second)
	if err != nil {
		_ = s.engine.StopTunnel(running.Handle)
		return err
	}
	running.IfIndex = ifIndex
	s.running[id] = running
	delete(s.errors, id)
	delete(s.trafficPrev, id)
	delete(s.trafficSpeed, id)
	delete(s.trafficHistory, id)

	snap, err := platform.Snapshot()
	if err != nil {
		s.rollbackRun(id)
		return err
	}
	s.lastSnapshot = snap
	s.snapshotLoaded = true
	// 1) bypass-маршруты к серверам через физический шлюз
	if err := s.syncBypassRoutes(&snap); err != nil {
		s.rollbackRun(id)
		return err
	}
	// 2) единый план маршрутов/DNS/kill switch
	if err := s.replanAndApplyWith(true, snap); err != nil {
		s.rollbackRun(id)
		return err
	}
	if fresh, err := platform.Snapshot(); err == nil {
		s.lastSnapshot = fresh
		s.snapshotLoaded = true
		if a, missing := s.missingTunnelRoute(fresh); missing {
			s.rollbackRun(id)
			return fmt.Errorf("маршрут %s через интерфейс %s не добавился в таблицу маршрутизации", a.Prefix, tunnelName)
		}
	}
	if p.WG != nil {
		s.setBusy("Проверка рукопожатия: " + p.Meta.Name)
		ms, err := s.verifyWGHandshakeResult(p, tunnelName)
		if err != nil {
			s.rollbackRun(id)
			return err
		}
		if ms > 0 {
			s.latencies[id] = ms
			s.log("info", fmt.Sprintf("«%s»: рукопожатие WireGuard установлено за %d мс", p.Meta.Name, ms))
		}
	}
	delete(s.missingTicks, id)
	s.syncTor()
	return nil
}

// checkRouteConflicts проверяет, что маршруты подключаемого профиля не
// конфликтуют с уже работающими туннелями. При пересечении префиксов
// подключение запрещается: новый туннель не должен отбирать маршруты
// у другого и молча менять его план.
func (s *Supervisor) checkRouteConflicts(p *profiles.Loaded) error {
	return s.checkRouteConflictsWith(p, nil)
}

// checkRouteConflictsWith дополнительно учитывает профили extra, которые
// подключаются одновременно с p (параллельный автозапуск).
func (s *Supervisor) checkRouteConflictsWith(p *profiles.Loaded, extra []*profiles.Loaded) error {
	claims := []routing.RouteClaim{{
		ProfileID: p.Meta.ID, Name: p.Meta.Name, Priority: p.Meta.Priority,
		Prefixes: s.profilePrefixes(p),
	}}
	for _, other := range s.profiles {
		if other.Meta.ID == p.Meta.ID {
			continue
		}
		if _, ok := s.running[other.Meta.ID]; !ok {
			continue
		}
		claims = append(claims, routing.RouteClaim{
			ProfileID: other.Meta.ID, Name: other.Meta.Name, Priority: other.Meta.Priority,
			Prefixes: s.profilePrefixes(other),
		})
	}
	for _, other := range extra {
		if other == nil || other.Meta.ID == p.Meta.ID {
			continue
		}
		claims = append(claims, routing.RouteClaim{
			ProfileID: other.Meta.ID, Name: other.Meta.Name, Priority: other.Meta.Priority,
			Prefixes: s.profilePrefixes(other),
		})
	}
	if len(claims) == 1 {
		return nil
	}
	plan := routing.Plan(claims)
	for _, c := range plan.ConflictsFor(p.Meta.ID) {
		otherName := c.WinnerName
		if c.WinnerID == p.Meta.ID {
			otherName = c.LoserName
		}
		return fmt.Errorf("конфликт маршрутов: префикс %s уже используется туннелем «%s» — отключите его или измените маршруты", c.Prefix, otherName)
	}
	return nil
}

func (s *Supervisor) rollbackRun(id string) {
	if r, ok := s.running[id]; ok {
		_ = s.engine.StopTunnel(r.Handle)
		delete(s.running, id)
	}
	snap, err := platform.Snapshot()
	if err == nil {
		s.lastSnapshot = snap
		_ = s.syncBypassRoutes(&snap)
		_ = s.replanAndApplyWith(true, snap)
	}
	s.syncTor()
}

func (s *Supervisor) waitForInterface(r *Running, timeout time.Duration) (uint32, error) {
	return s.waitForInterfaceAbort(r, timeout, nil)
}

func (s *Supervisor) waitForInterfaceAbort(r *Running, timeout time.Duration, abort *atomic.Bool) (uint32, error) {
	start := time.Now()
	for {
		if abort != nil && abort.Load() {
			return 0, errTorTunCanceled
		}
		if !s.engine.Alive(r.Handle) {
			return 0, fmt.Errorf("движок %s остановился, не создав интерфейс %s", r.Engine.Label(), r.Alias)
		}
		if snap, err := platform.Snapshot(); err == nil {
			// Ждём не только адаптер, но и назначенные ему адреса: движок
			// настраивает интерфейс уже после его появления.
			if idx, ok := snap.IfIndexByAlias(r.Alias); ok {
				if len(r.ExpectedIPs) == 0 {
					return idx, nil
				}
				for _, pref := range r.ExpectedIPs {
					wanted := pref.Addr().String()
					for _, ip := range snap.IPs {
						if ip.IfIndex == idx && ip.Address == wanted {
							return idx, nil
						}
					}
				}
			}
			for _, pref := range r.ExpectedIPs {
				wanted := pref.Addr().String()
				for _, ip := range snap.IPs {
					if ip.Address == wanted {
						r.Alias = ip.Alias
						return ip.IfIndex, nil
					}
				}
			}
		}
		if time.Since(start) >= timeout {
			return 0, fmt.Errorf("интерфейс %s не появился за %d с", r.Alias, int(timeout.Seconds()))
		}
		time.Sleep(200 * time.Millisecond)
	}
}

func (s *Supervisor) resolveEndpoints(p *profiles.Loaded) ([]netip.Addr, error) {
	hosts := p.EndpointHosts()
	var ips []netip.Addr
	for _, h := range hosts {
		if addr, err := netip.ParseAddr(h.Host); err == nil {
			ips = append(ips, addr)
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		res, err := directResolver.LookupIPAddr(ctx, h.Host)
		cancel()
		if err != nil || len(res) == 0 {
			return nil, fmt.Errorf("не удалось разрешить сервер %s:%d: %v", h.Host, h.Port, err)
		}
		for _, r := range res {
			if addr, ok := netip.AddrFromSlice(r.IP); ok {
				ips = append(ips, addr.Unmap())
			}
		}
	}
	// уникальность и стабильный порядок
	seen := map[netip.Addr]bool{}
	var uniq []netip.Addr
	for _, ip := range ips {
		if !seen[ip] {
			seen[ip] = true
			uniq = append(uniq, ip)
		}
	}
	sort.Slice(uniq, func(i, j int) bool {
		if uniq[i].Is6() != uniq[j].Is6() {
			return !uniq[i].Is6()
		}
		return uniq[i].String() < uniq[j].String()
	})
	if len(uniq) == 0 {
		return nil, fmt.Errorf("в конфиге не найден адрес сервера (Endpoint/outbound)")
	}
	return uniq, nil
}

func (s *Supervisor) allocateXraySlot() (int, error) {
	used := map[int]bool{}
	for _, r := range s.running {
		if r.Engine == model.EngineXray && r.Slot > 0 {
			used[r.Slot] = true
		}
	}
	if s.torTun != nil && s.torTun.slot > 0 {
		used[s.torTun.slot] = true
	}
	if s.torTunBusy && s.torTunPendingSlot > 0 {
		used[s.torTunPendingSlot] = true
	}
	for slot := 1; slot <= 60; slot++ {
		if !used[slot] {
			return slot, nil
		}
	}
	return 0, fmt.Errorf("слишком много одновременных Xray-профилей (максимум 60)")
}

func allocateLocalPort() (int, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, fmt.Errorf("не удалось выделить локальный порт для SOCKS5: %w", err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	_ = l.Close()
	return port, nil
}

func (s *Supervisor) physicalDefaultFor(snap *platform.NetSnapshot, family string) (platform.DefaultRoute, bool) {
	if d, ok := snap.BestPhysicalDefault(family, nil); ok {
		return d, true
	}
	for _, d := range s.killState.RemovedDefaults {
		if strings.EqualFold(d.Family, family) && d.NextHop != "" {
			return platform.DefaultRoute{
				IfIndex: d.IfIndex, Alias: d.Alias, Family: d.Family, NextHop: d.NextHop, RouteMetric: d.RouteMetric,
			}, true
		}
	}
	return platform.DefaultRoute{}, false
}

func (s *Supervisor) syncBypassRoutes(snap *platform.NetSnapshot) error {
	type key struct {
		prefix  string
		ifIndex uint32
		nextHop string
	}
	desired := map[key]appliedRoute{}
	for _, r := range s.running {
		for _, ip := range r.Endpoints {
			family := "IPv4"
			bits := 32
			if ip.Is6() {
				family = "IPv6"
				bits = 128
			}
			phys, ok := s.physicalDefaultFor(snap, family)
			if !ok {
				return fmt.Errorf("нет физического шлюза по умолчанию для доступа к серверу %s", ip)
			}
			prefix := netip.PrefixFrom(ip, bits).String()
			desired[key{prefix, phys.IfIndex, phys.NextHop}] = appliedRoute{Prefix: prefix, IfIndex: phys.IfIndex, NextHop: phys.NextHop}
		}
	}
	applied := map[key]bool{}
	for _, a := range s.appliedBypassRoutes {
		applied[key{a.Prefix, a.IfIndex, a.NextHop}] = true
	}
	var ops []platform.NetOp
	// удалить лишние
	for _, a := range s.appliedBypassRoutes {
		if _, ok := desired[key{a.Prefix, a.IfIndex, a.NextHop}]; !ok {
			ops = append(ops, platform.RemoveRoute(a.Prefix, a.IfIndex, a.NextHop))
		}
	}
	// добавить новые
	keys := make([]key, 0, len(desired))
	for k := range desired {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].prefix != keys[j].prefix {
			return keys[i].prefix < keys[j].prefix
		}
		return keys[i].ifIndex < keys[j].ifIndex
	})
	for _, k := range keys {
		if applied[k] {
			continue
		}
		d := desired[k]
		metric := uint32(1)
		for _, dr := range snap.Defaults {
			if dr.IfIndex == d.IfIndex && dr.NextHop == d.NextHop {
				metric = dr.RouteMetric
				if metric == 0 {
					metric = 1
				}
				break
			}
		}
		ops = append(ops, platform.AddRoute(d.Prefix, d.IfIndex, d.NextHop, metric))
	}
	if len(ops) > 0 {
		if err := platform.RunNetOps(ops); err != nil {
			return err
		}
	}
	out := make([]appliedRoute, 0, len(desired))
	for _, k := range keys {
		out = append(out, desired[k])
	}
	s.appliedBypassRoutes = out
	return nil
}

func (s *Supervisor) replanAndApply(allowDisableKS bool) error {
	snap, err := platform.Snapshot()
	if err != nil {
		return err
	}
	s.lastSnapshot = snap
	s.snapshotLoaded = true
	return s.replanAndApplyWith(allowDisableKS, snap)
}

func (s *Supervisor) replanAndApplyWith(_ bool, snapshot platform.NetSnapshot) error {
	// Актуализируем ifIndex запущенных интерфейсов.
	for id, r := range s.running {
		if idx, ok := snapshot.IfIndexByAlias(r.Alias); ok {
			r.IfIndex = idx
			continue
		}
		found := false
		for _, pref := range r.ExpectedIPs {
			wanted := pref.Addr().String()
			for _, ip := range snapshot.IPs {
				if ip.Address == wanted {
					r.IfIndex = ip.IfIndex
					r.Alias = ip.Alias
					found = true
					break
				}
			}
			if found {
				break
			}
		}
		if !found {
			name := id
			if p, ok := s.findProfile(id); ok {
				name = p.Meta.Name
			}
			return fmt.Errorf("интерфейс %s профиля «%s» не найден", r.Alias, name)
		}
	}
	var claims []routing.RouteClaim
	for _, p := range s.profiles {
		if _, ok := s.running[p.Meta.ID]; !ok {
			continue
		}
		claims = append(claims, routing.RouteClaim{
			ProfileID: p.Meta.ID, Name: p.Meta.Name, Priority: p.Meta.Priority,
			Prefixes: s.profilePrefixes(p),
		})
	}
	newPlan := routing.Plan(claims)

	type metricKey struct {
		ifIndex uint32
		family  string
	}
	var desiredRoutes []platform.NetOp
	metricTargets := map[metricKey]uint32{}
	for _, route := range newPlan.Routes {
		r := s.running[route.ProfileID]
		if r == nil || r.IfIndex == 0 {
			continue
		}
		family := "IPv4"
		nextHop := "0.0.0.0"
		if route.Prefix.Addr().Is6() {
			family = "IPv6"
			nextHop = "::"
		}
		desiredRoutes = append(desiredRoutes, platform.AddRoute(route.Prefix.String(), r.IfIndex, nextHop, 1))
		rank := newPlan.RankByProfile[route.ProfileID]
		metricTargets[metricKey{r.IfIndex, family}] = uint32(10 + rank)
	}
	wantKS := s.settings.KillSwitch && newPlan.CoversDefault()
	wasActive := s.killState.Active()
	// Kill switch держим только пока есть туннель с полным покрытием. Если
	// основной туннель пропал (отключился/упал/удалён) — не блокируем сеть,
	// а снимаем правила и только предупреждаем.
	disablingKS := !wantKS && wasActive
	if disablingKS && s.settings.KillSwitch && !newPlan.CoversDefault() {
		s.log("warn", "Kill Switch снят: нет активного туннеля с полным покрытием — блокировка трафика не применяется")
		s.toast("warning", "Kill Switch снят: основной туннель не активен, трафик не блокируется")
	}

	var ops []platform.NetOp
	var dnsOps []platform.NetOp
	for _, a := range s.appliedTunnelRoutes {
		ops = append(ops, platform.RemoveRoute(a.Prefix, a.IfIndex, a.NextHop))
	}
	ops = append(ops, desiredRoutes...)
	// метрики интерфейсов
	var mkeys []metricKey
	for k := range metricTargets {
		mkeys = append(mkeys, k)
	}
	sort.Slice(mkeys, func(i, j int) bool {
		if mkeys[i].ifIndex != mkeys[j].ifIndex {
			return mkeys[i].ifIndex < mkeys[j].ifIndex
		}
		return mkeys[i].family < mkeys[j].family
	})
	for _, k := range mkeys {
		ops = append(ops, platform.SetMetricOp(k.ifIndex, k.family, metricTargets[k]))
	}
	// DNS основного профиля
	primary := newPlan.Primary()
	var newDNSIf uint32
	if r := s.running[primary]; r != nil {
		newDNSIf = r.IfIndex
	}
	dnsServers := s.systemDNSForPrimary(primary, &newPlan)
	if s.appliedDNSIf != 0 && s.appliedDNSIf != newDNSIf {
		dnsOps = append(dnsOps, platform.ResetDNSOp(s.appliedDNSIf))
	}
	if newDNSIf != 0 {
		var v4, v6 []string
		for _, d := range dnsServers {
			if ip, err := netip.ParseAddr(d); err == nil {
				if ip.Is4() {
					v4 = append(v4, d)
				} else {
					v6 = append(v6, d)
				}
			}
		}
		if len(v4) > 0 || len(v6) > 0 {
			dnsOps = append(dnsOps, platform.SetDNSOp(newDNSIf, v4, v6))
		}
	}
	// Kill switch: удаление/восстановление физических default-маршрутов.
	if wantKS {
		if len(snapshot.Adapters) > 0 {
			alive := map[uint32]bool{}
			for _, a := range snapshot.Adapters {
				alive[a.IfIndex] = true
			}
			var keep []platform.RemovedDefault
			for _, d := range s.killState.RemovedDefaults {
				if alive[d.IfIndex] {
					keep = append(keep, d)
				}
			}
			s.killState.RemovedDefaults = keep
		}
		for _, d := range snapshot.PhysicalDefaults(nil) {
			pos := -1
			for i, r := range s.killState.RemovedDefaults {
				if strings.EqualFold(r.Family, d.Family) && r.IfIndex == d.IfIndex {
					pos = i
					break
				}
			}
			entry := platform.RemovedDefault{Family: d.Family, IfIndex: d.IfIndex, Alias: d.Alias, NextHop: d.NextHop, RouteMetric: d.RouteMetric}
			if pos >= 0 {
				s.killState.RemovedDefaults[pos] = entry
			} else {
				s.killState.RemovedDefaults = append(s.killState.RemovedDefaults, entry)
			}
			prefix := "0.0.0.0/0"
			if d.Family == "IPv6" {
				prefix = "::/0"
			}
			ops = append(ops, platform.RemoveRoute(prefix, d.IfIndex, d.NextHop))
		}
	} else if disablingKS {
		for _, d := range s.killState.RemovedDefaults {
			present := false
			for _, r := range snapshot.Defaults {
				if strings.EqualFold(r.Family, d.Family) && r.IfIndex == d.IfIndex && strings.EqualFold(r.NextHop, d.NextHop) {
					present = true
					break
				}
			}
			if !present {
				metric := d.RouteMetric
				if metric == 0 {
					metric = 1
				}
				ops = append(ops, platform.AddRoute(d.Prefix(), d.IfIndex, d.NextHop, metric))
			}
		}
	}
	if len(ops) > 0 {
		if err := platform.RunNetOps(ops); err != nil {
			return err
		}
	}
	if len(dnsOps) > 0 {
		if err := platform.RunNetOps(dnsOps); err != nil {
			s.log("warn", "DNS: "+err.Error())
		}
	}
	applied := make([]appliedRoute, 0, len(desiredRoutes))
	for _, route := range newPlan.Routes {
		if r := s.running[route.ProfileID]; r != nil && r.IfIndex != 0 {
			nextHop := "0.0.0.0"
			if route.Prefix.Addr().Is6() {
				nextHop = "::"
			}
			applied = append(applied, appliedRoute{Prefix: route.Prefix.String(), IfIndex: r.IfIndex, NextHop: nextHop})
		}
	}
	s.appliedTunnelRoutes = applied
	s.appliedDNSIf = newDNSIf
	s.plan = newPlan

	// Firewall-правила kill switch.
	if wantKS {
		var endpoints []netip.Addr
		for _, r := range s.running {
			endpoints = append(endpoints, r.Endpoints...)
		}
		var aliases []string
		for _, a := range snapshot.PhysicalAdapters(nil) {
			aliases = append(aliases, a.Alias)
		}
		if err := platform.KillSwitchInstallRules(endpoints, aliases); err != nil {
			s.killError = err.Error()
			s.log("warn", "kill switch: "+err.Error())
		} else {
			s.killError = ""
			s.killState.RulesApplied = true
			s.lastPhysicalAliases = aliases
		}
	} else if disablingKS {
		if err := platform.KillSwitchRemoveRules(); err != nil {
			s.killError = err.Error()
		} else {
			s.killError = ""
		}
		s.killState.RulesApplied = false
		s.killState.Endpoints = nil
		if len(s.killState.RemovedDefaults) == 0 {
			s.killState = platform.KillSwitchState{}
		}
	}
	s.persistKillState()
	return nil
}

func (s *Supervisor) persistKillState() {
	path := s.paths.StateFile("killswitch.json")
	if s.killState.Active() {
		data, err := json.MarshalIndent(s.killState, "", "  ")
		if err == nil {
			_ = store.WriteFileAtomic(path, data)
		}
	} else {
		_ = os.Remove(path)
	}
}

func (s *Supervisor) disconnectProfile(id string) {
	if _, ok := s.running[id]; !ok && !s.disconnecting[id] {
		return
	}
	s.disconnecting[id] = true
	s.refreshView()
	r := s.running[id]
	if r != nil {
		// Tor TUN (тоже Xray) обязан закрыться до VPN-туннеля: Xray
		// восстанавливает подменённый net.DefaultResolver в порядке,
		// обратном запуску.
		if s.plan.PrimaryV4 == id && s.torTun != nil {
			s.stopTor("остановлен: VPN отключается")
		}
		if err := s.engine.StopTunnel(r.Handle); err != nil {
			s.log("warn", fmt.Sprintf("остановка движка: %v", err))
		}
		delete(s.running, id)
	}
	delete(s.missingTicks, id)
	delete(s.errors, id)
	delete(s.hostRoutes, id)
	snap, err := platform.Snapshot()
	if err == nil {
		s.lastSnapshot = snap
		s.snapshotLoaded = true
		_ = s.syncBypassRoutes(&snap)
		if err := s.replanAndApplyWith(true, snap); err != nil {
			s.log("error", fmt.Sprintf("пересборка маршрутов: %v", err))
		}
		s.updateTraffic(&snap)
	} else {
		_ = s.replanAndApply(true)
	}
	delete(s.disconnecting, id)
	if s.connectedWant[id] {
		delete(s.connectedWant, id)
		s.persistConnected()
	}
	if p, ok := s.findProfile(id); ok {
		s.log("info", fmt.Sprintf("«%s» отключён", p.Meta.Name))
	}
	s.syncTor()
	s.refreshView()
}

// missingTunnelRoute находит применённый маршрут, которого нет в текущей
// таблице маршрутизации (например, его сбросила перенастройка интерфейса).
func (s *Supervisor) missingTunnelRoute(snap platform.NetSnapshot) (appliedRoute, bool) {
	for _, a := range s.appliedTunnelRoutes {
		if !snap.HasRoute(a.Prefix, a.IfIndex, a.NextHop) {
			return a, true
		}
	}
	return appliedRoute{}, false
}

func (s *Supervisor) healthTick() {
	if len(s.running) == 0 && !s.killState.Active() {
		return
	}
	snap, err := platform.Snapshot()
	if err != nil {
		return
	}
	adminChanged := snap.Admin != s.lastSnapshot.Admin
	s.lastSnapshot = snap
	s.snapshotLoaded = true
	s.updateTraffic(&snap)
	// Сначала гасим Tor, если его VPN-маршрут пропал, и только потом чиним
	// маршруты: так трафик Tor не утечёт в физическую сеть.
	s.syncTor()
	if a, missing := s.missingTunnelRoute(snap); missing {
		// Восстановление пробуем с нарастающей паузой, а не каждый тик:
		// если маршрут не удаётся вернуть (интерфейс исчез, ошибка API),
		// это не должно превращаться в бесконечный цикл с нагрузкой.
		if !time.Now().Before(s.routeRecoverAt) {
			s.log("warn", fmt.Sprintf("маршрут %s пропал из таблицы маршрутизации — восстанавливаю", a.Prefix))
			if err := s.replanAndApplyWith(false, snap); err != nil {
				if s.routeRecoverBackoff <= 0 {
					s.routeRecoverBackoff = 15 * time.Second
				} else {
					s.routeRecoverBackoff *= 2
					if s.routeRecoverBackoff > 2*time.Minute {
						s.routeRecoverBackoff = 2 * time.Minute
					}
				}
				s.routeRecoverAt = time.Now().Add(s.routeRecoverBackoff)
				s.log("error", fmt.Sprintf("восстановление маршрутов: %v", err))
			} else {
				s.routeRecoverBackoff = 0
				s.routeRecoverAt = time.Time{}
				s.syncTor()
				s.refreshView()
			}
		}
	} else if !s.routeRecoverAt.IsZero() {
		s.routeRecoverBackoff = 0
		s.routeRecoverAt = time.Time{}
	}
	changed := false
	ids := make([]string, 0, len(s.running))
	for id := range s.running {
		ids = append(ids, id)
	}
	for _, id := range ids {
		r := s.running[id]
		if r == nil {
			continue
		}
		if snap.HasAlias(r.Alias) {
			delete(s.missingTicks, id)
			continue
		}
		s.missingTicks[id]++
		alive := s.engine.Alive(r.Handle)
		if alive && s.missingTicks[id] < 3 {
			continue
		}
		delete(s.missingTicks, id)
		if s.plan.PrimaryV4 == id && s.torTun != nil {
			s.stopTor("остановлен: VPN остановился")
		}
		_ = s.engine.StopTunnel(r.Handle)
		delete(s.running, id)
		if s.connectedWant[id] {
			delete(s.connectedWant, id)
			s.persistConnected()
		}
		name := id
		if p, ok := s.findProfile(id); ok {
			name = p.Meta.Name
		}
		msg := "туннель неожиданно остановлен"
		s.errors[id] = msg
		s.log("error", fmt.Sprintf("«%s»: %s", name, msg))
		s.toast("error", fmt.Sprintf("«%s»: %s", name, msg))
		changed = true
	}
	if changed {
		if fresh, err := platform.Snapshot(); err == nil {
			snap = fresh
			s.lastSnapshot = fresh
		}
		_ = s.syncBypassRoutes(&snap)
		if err := s.replanAndApplyWith(false, snap); err != nil {
			s.log("error", fmt.Sprintf("пересборка после аварии: %v", err))
		}
		s.syncTor()
		s.refreshView()
		return
	}
	if s.killState.Active() && s.settings.KillSwitch {
		reappeared := false
		for _, d := range snap.PhysicalDefaults(nil) {
			found := false
			for _, r := range s.killState.RemovedDefaults {
				if strings.EqualFold(r.Family, d.Family) && r.IfIndex == d.IfIndex && strings.EqualFold(r.NextHop, d.NextHop) {
					found = true
					break
				}
			}
			if !found {
				reappeared = true
				break
			}
		}
		var current []string
		for _, a := range snap.PhysicalAdapters(nil) {
			current = append(current, a.Alias)
		}
		aliasesChanged := strings.Join(current, "|") != strings.Join(s.lastPhysicalAliases, "|")
		if reappeared || aliasesChanged {
			_ = s.syncBypassRoutes(&snap)
			allow := s.plan.CoversDefault()
			if err := s.replanAndApplyWith(allow, snap); err != nil {
				s.log("warn", fmt.Sprintf("health: пересборка плана: %v", err))
			}
			s.refreshView()
		}
	}
	if len(s.running) > 0 && s.refreshHostMasks() {
		if err := s.replanAndApplyWith(false, snap); err != nil {
			s.log("warn", fmt.Sprintf("health: пересборка маршрутов масок хостов: %v", err))
		}
	}
	s.syncTor()
	if adminChanged || len(s.running) > 0 {
		s.refreshView()
	}
}
