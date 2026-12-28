// Package routing планирует маршруты между одновременно работающими туннелями.
package routing

import (
	"sort"
	"strings"

	"net/netip"
)

type RouteClaim struct {
	ProfileID string
	Name      string
	Priority  int
	Prefixes  []netip.Prefix
}

type PlannedRoute struct {
	Prefix    netip.Prefix
	ProfileID string
	Metric    uint32
	Rank      int
}

type Conflict struct {
	Prefix     netip.Prefix
	WinnerID   string
	WinnerName string
	LoserID    string
	LoserName  string
}

type RoutePlan struct {
	Routes         []PlannedRoute
	Conflicts      []Conflict
	RankByProfile  map[string]int
	PrimaryV4      string
	PrimaryV6      string
	Idle           []string
}

func (p *RoutePlan) Primary() string {
	if p.PrimaryV4 != "" {
		return p.PrimaryV4
	}
	return p.PrimaryV6
}

func (p *RoutePlan) CoversDefault() bool { return p.PrimaryV4 != "" || p.PrimaryV6 != "" }

func (p *RoutePlan) RoutesFor(id string) []PlannedRoute {
	var out []PlannedRoute
	for _, r := range p.Routes {
		if r.ProfileID == id {
			out = append(out, r)
		}
	}
	return out
}

func (p *RoutePlan) ConflictsFor(id string) []Conflict {
	var out []Conflict
	for _, c := range p.Conflicts {
		if c.WinnerID == id || c.LoserID == id {
			out = append(out, c)
		}
	}
	return out
}

func Plan(claims []RouteClaim) RoutePlan {
	ordered := append([]RouteClaim(nil), claims...)
	sort.SliceStable(ordered, func(i, j int) bool {
		if ordered[i].Priority != ordered[j].Priority {
			return ordered[i].Priority < ordered[j].Priority
		}
		return ordered[i].ProfileID < ordered[j].ProfileID
	})
	rank := make(map[string]int, len(ordered))
	for i, c := range ordered {
		rank[c.ProfileID] = i
	}
	winners := map[netip.Prefix]*RouteClaim{}
	var conflicts []Conflict
	prefixSets := map[string]map[netip.Prefix]bool{}
	for i := range ordered {
		claim := &ordered[i]
		set := map[netip.Prefix]bool{}
		for _, prefix := range claim.Prefixes {
			p := prefix.Masked()
			set[p] = true
			win, ok := winners[p]
			if !ok {
				winners[p] = claim
			} else if win.ProfileID != claim.ProfileID {
				conflicts = append(conflicts, Conflict{
					Prefix: p, WinnerID: win.ProfileID, WinnerName: win.Name,
					LoserID: claim.ProfileID, LoserName: claim.Name,
				})
			}
		}
		prefixSets[claim.ProfileID] = set
	}
	var routes []PlannedRoute
	for prefix, claim := range winners {
		routes = append(routes, PlannedRoute{
			Prefix: prefix, ProfileID: claim.ProfileID, Metric: 1, Rank: rank[claim.ProfileID],
		})
	}
	sort.Slice(routes, func(i, j int) bool {
		a, b := routes[i], routes[j]
		ai, bi := a.Prefix.Addr().Is6(), b.Prefix.Addr().Is6()
		if ai != bi {
			return !ai
		}
		if a.Prefix.Bits() != b.Prefix.Bits() {
			return a.Prefix.Bits() > b.Prefix.Bits()
		}
		return a.Prefix.Addr().String() < b.Prefix.Addr().String()
	})
	sort.Slice(conflicts, func(i, j int) bool {
		if conflicts[i].Prefix.String() != conflicts[j].Prefix.String() {
			return conflicts[i].Prefix.String() < conflicts[j].Prefix.String()
		}
		return conflicts[i].LoserID < conflicts[j].LoserID
	})
	d4 := netip.MustParsePrefix("0.0.0.0/0")
	d6 := netip.MustParsePrefix("::/0")
	plan := RoutePlan{Routes: routes, Conflicts: conflicts, RankByProfile: rank}
	if w := winners[d4]; w != nil {
		plan.PrimaryV4 = w.ProfileID
	}
	if w := winners[d6]; w != nil {
		plan.PrimaryV6 = w.ProfileID
	}
	for _, claim := range ordered {
		any := false
		for p := range prefixSets[claim.ProfileID] {
			if w := winners[p]; w != nil && w.ProfileID == claim.ProfileID {
				any = true
				break
			}
		}
		if !any {
			plan.Idle = append(plan.Idle, claim.ProfileID)
		}
	}
	return plan
}

// NormalizePrefixes чистит список CIDR.
func NormalizePrefixes(in []string) []netip.Prefix {
	var out []netip.Prefix
	seen := map[netip.Prefix]bool{}
	for _, s := range in {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		var p netip.Prefix
		if strings.Contains(s, "/") {
			parsed, err := netip.ParsePrefix(s)
			if err != nil {
				continue
			}
			p = parsed.Masked()
		} else {
			a, err := netip.ParseAddr(s)
			if err != nil {
				continue
			}
			p = netip.PrefixFrom(a, a.BitLen())
		}
		if !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	return out
}
