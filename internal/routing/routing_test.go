package routing

import (
	"net/netip"
	"testing"
)

func prefixes(list ...string) []netip.Prefix {
	var out []netip.Prefix
	for _, s := range list {
		out = append(out, netip.MustParsePrefix(s))
	}
	return out
}

func TestPlanPriority(t *testing.T) {
	plan := Plan([]RouteClaim{
		{ProfileID: "b", Name: "Work", Priority: 2, Prefixes: prefixes("0.0.0.0/0", "10.0.0.0/8")},
		{ProfileID: "a", Name: "Home", Priority: 1, Prefixes: prefixes("0.0.0.0/0", "10.0.0.0/8")},
	})
	if plan.PrimaryV4 != "a" {
		t.Fatalf("primary = %q, want a", plan.PrimaryV4)
	}
	if plan.Primary() != "a" || !plan.CoversDefault() {
		t.Fatal("default coverage not detected")
	}
	if len(plan.Conflicts) == 0 {
		t.Fatal("expected conflicts for overlapping prefixes")
	}
	for _, c := range plan.Conflicts {
		if c.WinnerID != "a" || c.LoserID != "b" {
			t.Fatalf("unexpected conflict: %+v", c)
		}
	}
	// у b нет собственных маршрутов — профиль простаивает
	found := false
	for _, id := range plan.Idle {
		if id == "b" {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected b to be idle, got %v", plan.Idle)
	}
}

func TestPlanDisjoint(t *testing.T) {
	plan := Plan([]RouteClaim{
		{ProfileID: "a", Name: "Home", Priority: 1, Prefixes: prefixes("10.0.0.0/8")},
		{ProfileID: "b", Name: "Work", Priority: 2, Prefixes: prefixes("192.168.1.0/24", "192.168.2.0/24")},
	})
	if len(plan.Routes) != 3 {
		t.Fatalf("routes = %d, want 3", len(plan.Routes))
	}
	if len(plan.Conflicts) != 0 {
		t.Fatalf("unexpected conflicts: %+v", plan.Conflicts)
	}
	if plan.CoversDefault() {
		t.Fatal("disjoint plan must not cover default")
	}
}
