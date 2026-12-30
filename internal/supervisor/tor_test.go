package supervisor

import (
	"testing"

	"krilvox/internal/platform"
	"krilvox/internal/routing"
)

func TestTorWantedRequiresFullTunnelRoute(t *testing.T) {
	s := &Supervisor{
		plan:    routing.RoutePlan{PrimaryV4: "p1"},
		running: map[string]*Running{"p1": {ProfileID: "p1", IfIndex: 7}},
		lastSnapshot: platform.NetSnapshot{Routes: []platform.RouteEntry{
			{Prefix: "0.0.0.0/0", IfIndex: 7, NextHop: "0.0.0.0"},
		}},
	}
	if want, r := s.torWanted(); !want || r == nil {
		t.Fatal("expected Tor to be wanted while the VPN default route exists")
	}
	s.lastSnapshot.Routes = nil
	if want, _ := s.torWanted(); want {
		t.Fatal("Tor must not start without the VPN default route")
	}
	s.lastSnapshot.Routes = []platform.RouteEntry{{Prefix: "0.0.0.0/0", IfIndex: 7, NextHop: "0.0.0.0"}}
	s.plan.PrimaryV4 = ""
	if want, _ := s.torWanted(); want {
		t.Fatal("Tor must not start without a full-tunnel VPN")
	}
}
