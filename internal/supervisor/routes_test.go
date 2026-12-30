package supervisor

import (
	"testing"

	"krilvox/internal/platform"
)

func TestMissingTunnelRoute(t *testing.T) {
	s := &Supervisor{
		appliedTunnelRoutes: []appliedRoute{
			{Prefix: "10.60.0.0/24", IfIndex: 7, NextHop: "0.0.0.0"},
			{Prefix: "fd00::/64", IfIndex: 7, NextHop: "::"},
		},
	}
	snap := platform.NetSnapshot{Routes: []platform.RouteEntry{
		{Prefix: "10.60.0.0/24", IfIndex: 7, NextHop: "0.0.0.0"},
		{Prefix: "fd00::/64", IfIndex: 7, NextHop: "::"},
	}}
	if a, missing := s.missingTunnelRoute(snap); missing {
		t.Fatalf("unexpected missing route: %+v", a)
	}
	snap.Routes = snap.Routes[:1]
	a, missing := s.missingTunnelRoute(snap)
	if !missing || a.Prefix != "fd00::/64" {
		t.Fatalf("expected fd00::/64 to be reported missing, got %+v missing=%v", a, missing)
	}
}
