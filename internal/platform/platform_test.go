package platform

import "testing"

func TestHasRoute(t *testing.T) {
	snap := NetSnapshot{Routes: []RouteEntry{
		{Prefix: "10.60.0.0/24", IfIndex: 7, NextHop: "0.0.0.0", RouteMetric: 1},
		{Prefix: "fd00::/64", IfIndex: 7, NextHop: "::", RouteMetric: 1},
		{Prefix: "0.0.0.0/0", IfIndex: 7, NextHop: "0.0.0.0", RouteMetric: 1},
	}}
	if !snap.HasRoute("10.60.0.0/24", 7, "0.0.0.0") {
		t.Fatal("expected IPv4 route to be present")
	}
	if !snap.HasRoute("10.60.0.0/24", 7, "0.0.0.0") {
		t.Fatal("expected route lookup to be repeatable")
	}
	if snap.HasRoute("10.60.0.0/24", 8, "0.0.0.0") {
		t.Fatal("route on another interface must not match")
	}
	if snap.HasRoute("10.61.0.0/24", 7, "0.0.0.0") {
		t.Fatal("different prefix must not match")
	}
	if !snap.HasRoute("fd00::/64", 7, "::") {
		t.Fatal("expected IPv6 route to be present")
	}
	if !snap.HasRoute("0.0.0.0/0", 7, "0.0.0.0") {
		t.Fatal("expected default route to be found")
	}
	if snap.HasRoute("0.0.0.0/0", 8, "0.0.0.0") {
		t.Fatal("default route on another interface must not match")
	}
	if snap.HasRoute("bad-prefix", 7, "0.0.0.0") {
		t.Fatal("invalid prefix must not match")
	}
}
