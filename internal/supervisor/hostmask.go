package supervisor

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"sort"
	"strings"
	"time"

	"krilvox/internal/profiles"
	"krilvox/internal/routing"
)

type ipLookupFunc func(ctx context.Context, host string) ([]net.IPAddr, error)

// directResolver не использует net.DefaultResolver: встроенный Xray TUN
// подменяет его для всего процесса на время работы. Если порядок остановки
// туннелей нарушится, глобальный резолвер может остаться с dialer'ом,
// привязанным к уже удалённому интерфейсу, и любой Lookup через него виснет.
var directResolver = &net.Resolver{PreferGo: true}

func lookupIPAddr(ctx context.Context, host string) ([]net.IPAddr, error) {
	return directResolver.LookupIPAddr(ctx, host)
}

// resolveHostMasks превращает маски хостов в IP-префиксы (/32 и /128) через DNS.
// Для маски *.example.com запрашивается базовый домен example.com.
func resolveHostMasks(masks []string, lookup ipLookupFunc) ([]netip.Prefix, []string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	seen := map[netip.Prefix]bool{}
	var out []netip.Prefix
	var failed []string
	for _, mask := range masks {
		base := profiles.HostMaskBase(mask)
		ips, err := lookup(ctx, base)
		if err != nil || len(ips) == 0 {
			failed = append(failed, mask)
			continue
		}
		for _, ip := range ips {
			addr, ok := netip.AddrFromSlice(ip.IP)
			if !ok {
				continue
			}
			addr = addr.Unmap()
			bits := 32
			if addr.Is6() {
				bits = 128
			}
			p := netip.PrefixFrom(addr, bits)
			if !seen[p] {
				seen[p] = true
				out = append(out, p)
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].String() < out[j].String() })
	if len(masks) > 0 && len(out) == 0 {
		return nil, failed, fmt.Errorf("не удалось разрешить маски хостов: %s", strings.Join(failed, ", "))
	}
	return out, failed, nil
}

// profilePrefixes — маршруты профиля для плана: обычные префиксы либо, если
// заданы маски хостов, разрешённые IP-адреса масок (+ явный RouteOverride).
func (s *Supervisor) profilePrefixes(p *profiles.Loaded) []netip.Prefix {
	if len(p.Meta.HostMasks) == 0 {
		return p.RoutePrefixes()
	}
	var out []netip.Prefix
	if len(p.Meta.RouteOverride) > 0 {
		out = append(out, p.RoutePrefixes()...)
	}
	out = append(out, s.hostRoutes[p.Meta.ID]...)
	return dedupePrefixes(out)
}

func dedupePrefixes(in []netip.Prefix) []netip.Prefix {
	seen := map[netip.Prefix]bool{}
	var out []netip.Prefix
	for _, p := range in {
		p = p.Masked()
		if !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	return out
}

func samePrefixes(a, b []netip.Prefix) bool {
	if len(a) != len(b) {
		return false
	}
	as := make([]string, 0, len(a))
	bs := make([]string, 0, len(b))
	for _, p := range a {
		as = append(as, p.String())
	}
	for _, p := range b {
		bs = append(bs, p.String())
	}
	sort.Strings(as)
	sort.Strings(bs)
	for i := range as {
		if as[i] != bs[i] {
			return false
		}
	}
	return true
}

// conflictForRunning ищет конфликт маршрутов профиля id с другими работающими туннелями.
func (s *Supervisor) conflictForRunning(id string) (netip.Prefix, string, bool) {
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
	if len(claims) < 2 {
		return netip.Prefix{}, "", false
	}
	plan := routing.Plan(claims)
	for _, c := range plan.ConflictsFor(id) {
		other := c.WinnerName
		if c.WinnerID == id {
			other = c.LoserName
		}
		return c.Prefix, other, true
	}
	return netip.Prefix{}, "", false
}

// refreshHostMasks периодически переразрешает маски хостов работающих туннелей,
// чтобы маршруты следовали за сменой DNS-адресов. Конфликтующие обновления
// отклоняются, прежние маршруты сохраняются.
func (s *Supervisor) refreshHostMasks() bool {
	if time.Since(s.lastHostCheck) < 30*time.Second {
		return false
	}
	s.lastHostCheck = time.Now()
	changed := false
	for id := range s.running {
		p, ok := s.findProfile(id)
		if !ok || len(p.Meta.HostMasks) == 0 {
			continue
		}
		prefixes, failed, err := resolveHostMasks(p.Meta.HostMasks, lookupIPAddr)
		if err != nil {
			s.log("warn", fmt.Sprintf("«%s»: %v", p.Meta.Name, err))
			continue
		}
		if len(failed) > 0 {
			s.log("warn", fmt.Sprintf("«%s»: не разрешились маски хостов: %s", p.Meta.Name, strings.Join(failed, ", ")))
		}
		old := s.hostRoutes[id]
		if samePrefixes(old, prefixes) {
			continue
		}
		s.hostRoutes[id] = prefixes
		if prefix, other, conflict := s.conflictForRunning(id); conflict {
			s.hostRoutes[id] = old
			s.log("warn", fmt.Sprintf("«%s»: новые адреса масок конфликтуют с «%s» (%s) — оставлены прежние маршруты", p.Meta.Name, other, prefix))
			continue
		}
		changed = true
	}
	return changed
}
