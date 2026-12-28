package model

import "testing"

func TestParseEngineLegacy(t *testing.T) {
	cases := map[string]EngineKind{
		"wireguard": EngineWireGuard, "wire_guard": EngineWireGuard,
		"amneziawg": EngineAmneziaWG, "amnezia_wg": EngineAmneziaWG,
		"xray": EngineXray, "": EngineWireGuard,
	}
	for in, want := range cases {
		if got := ParseEngine(in); got != want {
			t.Errorf("ParseEngine(%q) = %q, want %q", in, got, want)
		}
	}
	if EngineAmneziaWG.Label() != "AmneziaWG" {
		t.Fatal("label mismatch")
	}
}
