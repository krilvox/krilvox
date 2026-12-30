// Package platform инкапсулирует сетевые операции ОС: снимок сети, маршруты, DNS, kill switch, WSL.
package platform

import (
	"fmt"
	"math/big"
	"net/netip"
	"sort"
	"strings"
)

type AdapterStats struct {
	Alias         string `json:"alias"`
	ReceivedBytes uint64 `json:"receivedBytes"`
	SentBytes     uint64 `json:"sentBytes"`
}

type NetInterface struct {
	IfIndex uint32 `json:"ifIndex"`
	Alias   string `json:"alias"`
	Family  string `json:"family"`
	Metric  uint32 `json:"metric"`
	MTU     uint32 `json:"mtu"`
	State   string `json:"state"`
}

type NetIP struct {
	IfIndex      uint32 `json:"ifIndex"`
	Alias        string `json:"alias"`
	Address      string `json:"address"`
	PrefixLength uint8  `json:"prefixLength"`
}

type DefaultRoute struct {
	IfIndex     uint32 `json:"ifIndex"`
	Alias       string `json:"alias"`
	Family      string `json:"family"`
	NextHop     string `json:"nextHop"`
	RouteMetric uint32 `json:"routeMetric"`
}

type AdapterInfo struct {
	IfIndex     uint32 `json:"ifIndex"`
	Alias       string `json:"alias"`
	Description string `json:"description"`
	Status      string `json:"status"`
}

type RouteEntry struct {
	Prefix      string `json:"prefix"`
	IfIndex     uint32 `json:"ifIndex"`
	Alias       string `json:"alias"`
	Family      string `json:"family"`
	NextHop     string `json:"nextHop"`
	RouteMetric uint32 `json:"routeMetric"`
}

type NetSnapshot struct {
	Interfaces []NetInterface `json:"interfaces"`
	IPs        []NetIP        `json:"ips"`
	Defaults   []DefaultRoute `json:"defaults"`
	Routes     []RouteEntry   `json:"routes"`
	Adapters   []AdapterInfo  `json:"adapters"`
	Stats      []AdapterStats `json:"stats"`
	Admin      bool           `json:"admin"`
}

// HasRoute проверяет наличие маршрута до префикса через интерфейс с заданным
// шлюзом (0.0.0.0/:: — on-link).
func (s *NetSnapshot) HasRoute(prefix string, ifIndex uint32, nextHop string) bool {
	want, err := netip.ParsePrefix(prefix)
	if err != nil {
		return false
	}
	want = want.Masked()
	for _, r := range s.Routes {
		if r.IfIndex != ifIndex || r.NextHop != nextHop {
			continue
		}
		got, err := netip.ParsePrefix(r.Prefix)
		if err == nil && got.Masked() == want {
			return true
		}
	}
	return false
}

func (s *NetSnapshot) InterfaceMetric(ifIndex uint32, family string) uint32 {
	for _, i := range s.Interfaces {
		if i.IfIndex == ifIndex && strings.EqualFold(i.Family, family) {
			return i.Metric
		}
	}
	return 0
}

func (s *NetSnapshot) IfIndexByAlias(alias string) (uint32, bool) {
	for _, a := range s.Adapters {
		if strings.EqualFold(a.Alias, alias) {
			return a.IfIndex, true
		}
	}
	for _, i := range s.Interfaces {
		if strings.EqualFold(i.Alias, alias) {
			return i.IfIndex, true
		}
	}
	return 0, false
}

func (s *NetSnapshot) HasAlias(alias string) bool {
	_, ok := s.IfIndexByAlias(alias)
	return ok
}

func (s *NetSnapshot) TotalMetric(r DefaultRoute) uint32 {
	return r.RouteMetric + s.InterfaceMetric(r.IfIndex, r.Family)
}

func IsVirtualAlias(alias string) bool {
	a := strings.ToLower(alias)
	return strings.HasPrefix(a, "wg") || strings.HasPrefix(a, "awg") ||
		strings.HasPrefix(a, "krx") || strings.HasPrefix(a, "kr-") ||
		strings.HasPrefix(a, "tdx") || strings.HasPrefix(a, "td-") ||
		strings.HasPrefix(a, "vethernet") || strings.Contains(a, "wsl") ||
		strings.Contains(a, "loopback")
}

func IsVirtualAdapter(a AdapterInfo) bool {
	if IsVirtualAlias(a.Alias) {
		return true
	}
	d := strings.ToLower(a.Description)
	return strings.Contains(d, "wintun") || strings.Contains(d, "wireguard") ||
		strings.Contains(d, "amnezia") || strings.Contains(d, "hyper-v") ||
		strings.Contains(d, "loopback") || strings.Contains(d, "virtual")
}

func (s *NetSnapshot) isPhysicalCandidate(r DefaultRoute, exclude []string) bool {
	unspecified := "0.0.0.0"
	if r.Family == "IPv6" {
		unspecified = "::"
	}
	if r.NextHop == unspecified || r.NextHop == "" {
		return false
	}
	for _, a := range exclude {
		if strings.EqualFold(a, r.Alias) {
			return false
		}
	}
	return !IsVirtualAlias(r.Alias)
}

func (s *NetSnapshot) BestPhysicalDefault(family string, exclude []string) (DefaultRoute, bool) {
	var best *DefaultRoute
	for i := range s.Defaults {
		r := &s.Defaults[i]
		if !strings.EqualFold(r.Family, family) || !s.isPhysicalCandidate(*r, exclude) {
			continue
		}
		if best == nil || s.TotalMetric(*r) < s.TotalMetric(*best) ||
			(s.TotalMetric(*r) == s.TotalMetric(*best) && strings.ToLower(r.Alias) < strings.ToLower(best.Alias)) {
			best = r
		}
	}
	if best == nil {
		return DefaultRoute{}, false
	}
	return *best, true
}

func (s *NetSnapshot) PhysicalDefaults(exclude []string) []DefaultRoute {
	var out []DefaultRoute
	for _, r := range s.Defaults {
		if s.isPhysicalCandidate(r, exclude) {
			out = append(out, r)
		}
	}
	return out
}

func (s *NetSnapshot) PhysicalAdapters(exclude []string) []AdapterInfo {
	var out []AdapterInfo
	for _, a := range s.Adapters {
		if !strings.EqualFold(a.Status, "Up") {
			continue
		}
		excluded := false
		for _, e := range exclude {
			if strings.EqualFold(a.Alias, e) {
				excluded = true
				break
			}
		}
		if excluded || IsVirtualAdapter(a) {
			continue
		}
		out = append(out, a)
	}
	return out
}

func (s *NetSnapshot) StatsForAlias(alias string) (uint64, uint64, bool) {
	for _, st := range s.Stats {
		if strings.EqualFold(st.Alias, alias) {
			return st.ReceivedBytes, st.SentBytes, true
		}
	}
	return 0, 0, false
}

func (s *NetSnapshot) IPForAlias(alias string) (string, bool) {
	for _, ip := range s.IPs {
		if strings.EqualFold(ip.Alias, alias) {
			return ip.Address, true
		}
	}
	return "", false
}

// RemovedDefault — удалённый kill switch физический default-маршрут.
type RemovedDefault struct {
	Family      string `json:"family"`
	IfIndex     uint32 `json:"if_index"`
	Alias       string `json:"alias"`
	NextHop     string `json:"next_hop"`
	RouteMetric uint32 `json:"route_metric"`
}

func (r RemovedDefault) Prefix() string {
	if r.Family == "IPv6" {
		return "::/0"
	}
	return "0.0.0.0/0"
}

type KillSwitchState struct {
	RemovedDefaults []RemovedDefault `json:"removed_defaults,omitempty"`
	RulesApplied    bool             `json:"rules_applied,omitempty"`
	Endpoints       []string         `json:"endpoints,omitempty"`
}

func (k *KillSwitchState) Active() bool {
	return len(k.RemovedDefaults) > 0 || k.RulesApplied
}

type NetOpKind int

const (
	OpRemoveRoute NetOpKind = iota
	OpAddRoute
	OpSetMetric
	OpSetDNS
	OpResetDNS
)

type NetOp struct {
	Kind    NetOpKind
	Prefix  string
	IfIndex uint32
	NextHop string
	Family  string
	Metric  uint32
	V4      []string
	V6      []string
}

func RemoveRoute(prefix string, ifIndex uint32, nextHop string) NetOp {
	return NetOp{Kind: OpRemoveRoute, Prefix: prefix, IfIndex: ifIndex, NextHop: nextHop}
}
func AddRoute(prefix string, ifIndex uint32, nextHop string, metric uint32) NetOp {
	return NetOp{Kind: OpAddRoute, Prefix: prefix, IfIndex: ifIndex, NextHop: nextHop, Metric: metric}
}
func SetMetricOp(ifIndex uint32, family string, metric uint32) NetOp {
	return NetOp{Kind: OpSetMetric, IfIndex: ifIndex, Family: family, Metric: metric}
}
func SetDNSOp(ifIndex uint32, v4, v6 []string) NetOp {
	if len(v4) == 0 && len(v6) == 0 {
		return NetOp{Kind: OpResetDNS, IfIndex: ifIndex}
	}
	return NetOp{Kind: OpSetDNS, IfIndex: ifIndex, V4: v4, V6: v6}
}
func ResetDNSOp(ifIndex uint32) NetOp { return NetOp{Kind: OpResetDNS, IfIndex: ifIndex} }

// ComplementPrefixes возвращает дополнение объединения excluded до всего пространства семейства.
func ComplementPrefixes(v6 bool, excluded []netip.Prefix) []netip.Prefix {
	bits := 32
	if v6 {
		bits = 128
	}
	// Интервалы excluded в виде [start, end] (big.Int).
	type iv struct{ lo, hi *big.Int }
	var ex []iv
	for _, p := range excluded {
		if p.Addr().Is6() != v6 {
			continue
		}
		p = p.Masked()
		lo := ipToBig(p.Addr())
		hostBits := bits - p.Bits()
		count := new(big.Int).Lsh(big.NewInt(1), uint(hostBits))
		hi := new(big.Int).Add(lo, count)
		// hi эксклюзивный
		ex = append(ex, iv{lo, hi})
	}
	sort.Slice(ex, func(i, j int) bool { return ex[i].lo.Cmp(ex[j].lo) < 0 })
	var merged []iv
	for _, e := range ex {
		if len(merged) > 0 && e.lo.Cmp(merged[len(merged)-1].hi) <= 0 {
			if e.hi.Cmp(merged[len(merged)-1].hi) > 0 {
				merged[len(merged)-1].hi = e.hi
			}
		} else {
			merged = append(merged, e)
		}
	}
	total := new(big.Int).Lsh(big.NewInt(1), uint(bits))
	var out []netip.Prefix
	cur := big.NewInt(0)
	emit := func(a, b *big.Int) {
		// [a, b) в набор минимальных CIDR
		x := new(big.Int).Set(a)
		for x.Cmp(b) < 0 {
			// максимальный размер блока, выровненный по x и помещающийся в b
			maxLen := bits
			for maxLen > 0 {
				size := new(big.Int).Lsh(big.NewInt(1), uint(maxLen))
				rem := new(big.Int).Sub(b, x)
				// выравнивание: x % size == 0
				if rem.Cmp(size) >= 0 {
					mask := new(big.Int).Sub(size, big.NewInt(1))
					if new(big.Int).And(x, mask).Sign() == 0 {
						break
					}
				}
				maxLen--
			}
			size := new(big.Int).Lsh(big.NewInt(1), uint(maxLen))
			addr, ok := bigToIP(x, v6)
			if !ok {
				break
			}
			out = append(out, netip.PrefixFrom(addr, bits-maxLen))
			x = new(big.Int).Add(x, size)
		}
	}
	for _, e := range merged {
		if cur.Cmp(e.lo) < 0 {
			emit(cur, e.lo)
		}
		if e.hi.Cmp(cur) > 0 {
			cur = e.hi
		}
	}
	if cur.Cmp(total) < 0 {
		emit(cur, total)
	}
	return out
}

func ipToBig(a netip.Addr) *big.Int {
	b := a.AsSlice()
	return new(big.Int).SetBytes(b)
}

func bigToIP(x *big.Int, v6 bool) (netip.Addr, bool) {
	size := 4
	if v6 {
		size = 16
	}
	raw := x.Bytes()
	if len(raw) > size {
		return netip.Addr{}, false
	}
	buf := make([]byte, size)
	copy(buf[size-len(raw):], raw)
	a, ok := netip.AddrFromSlice(buf)
	return a, ok
}

func ErrorUnsupported() error {
	return fmt.Errorf("сетевые функции доступны только в Windows 10/11")
}

// SetAutoStart включает или выключает автозапуск Krilvox при входе в систему.
// Реализация зависит от ОС (Windows — HKCU\...\Run; остальные — заглушка).
