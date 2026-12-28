package supervisor

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"testing"

	"krilvox/internal/model"
	"krilvox/internal/profiles"
)

func TestResolveHostMasks(t *testing.T) {
	lookup := func(_ context.Context, host string) ([]net.IPAddr, error) {
		switch host {
		case "example.com":
			return []net.IPAddr{{IP: net.ParseIP("93.184.216.34")}, {IP: net.ParseIP("93.184.216.34")}}, nil
		case "youtube.com":
			return []net.IPAddr{{IP: net.ParseIP("2001:db8::1")}}, nil
		default:
			return nil, errors.New("nxdomain")
		}
	}
	prefixes, failed, err := resolveHostMasks([]string{"example.com", "*.youtube.com", "missing.test"}, lookup)
	if err != nil {
		t.Fatalf("resolveHostMasks: %v", err)
	}
	if len(failed) != 1 || failed[0] != "missing.test" {
		t.Fatalf("failed = %v", failed)
	}
	if len(prefixes) != 2 || prefixes[0].String() != "2001:db8::1/128" || prefixes[1].String() != "93.184.216.34/32" {
		t.Fatalf("prefixes = %v", prefixes)
	}
	if _, _, err := resolveHostMasks([]string{"missing.test"}, lookup); err == nil {
		t.Fatal("expected error when nothing resolved")
	}
}

func TestProfilePrefixesWithHostMasks(t *testing.T) {
	s := &Supervisor{hostRoutes: map[string][]netip.Prefix{}}
	p := &profiles.Loaded{Meta: model.ProfileMeta{
		ID: "p-1", Name: "Split", HostMasks: []string{"example.com"},
		RouteOverride: []string{"10.0.0.0/8"},
	}}
	pref := func(s string) netip.Prefix { return netip.MustParsePrefix(s) }
	s.hostRoutes["p-1"] = []netip.Prefix{pref("93.184.216.34/32")}
	got := s.profilePrefixes(p)
	if len(got) != 2 {
		t.Fatalf("prefixes = %v, want override + resolved host", got)
	}
	// Без RouteOverride маски хостов не тянут за собой полный маршрут из конфига.
	p.Meta.RouteOverride = nil
	got = s.profilePrefixes(p)
	if len(got) != 1 || got[0].String() != "93.184.216.34/32" {
		t.Fatalf("prefixes without override = %v", got)
	}
}
