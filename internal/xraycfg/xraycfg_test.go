package xraycfg

import (
	"strings"
	"testing"
)

const sampleXray = `{
  "remarks": "Test",
  "outbounds": [
    {
      "protocol": "vless",
      "settings": {
        "vnext": [{
          "address": "vpn.example.com",
          "port": 443,
          "users": [{"id": "11111111-2222-3333-4444-555555555555", "flow": "xtls-rprx-vision", "encryption": "none"}]
        }]
      },
      "streamSettings": {
        "network": "tcp",
        "security": "tls",
        "tlsSettings": {"serverName": "vpn.example.com"}
      }
    }
  ]
}`

func TestParseAndBuildRuntime(t *testing.T) {
	cfg, err := Parse(sampleXray)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	eps := ServerEndpoints(cfg)
	if len(eps) != 1 || eps[0].Host != "vpn.example.com" || eps[0].Port != 443 {
		t.Fatalf("endpoints: %+v", eps)
	}
	rt, err := BuildRuntime(cfg, 3, 10808)
	if err != nil {
		t.Fatalf("BuildRuntime: %v", err)
	}
	if rt.InterfaceName != "krx03" || rt.SocksPort != 10808 {
		t.Fatalf("runtime meta: %+v", rt)
	}
	if rt.GatewayV4 != "198.18.3.1/30" {
		t.Errorf("gateway v4 = %q", rt.GatewayV4)
	}
	inbounds, _ := rt.Value["inbounds"].([]any)
	if len(inbounds) != 2 {
		t.Fatalf("inbounds = %d, want 2 (socks + tun)", len(inbounds))
	}
	foundTun := false
	for _, it := range inbounds {
		ib := it.(map[string]any)
		if ib["tag"] == TTUNTag {
			foundTun = true
			st := ib["settings"].(map[string]any)
			if st["name"] != "krx03" {
				t.Errorf("tun name = %v", st["name"])
			}
		}
	}
	if !foundTun {
		t.Fatal("tun inbound missing")
	}
	pretty, err := MarshalPretty(rt.Value)
	if err != nil || !strings.Contains(string(pretty), "kr-tun") {
		t.Fatalf("MarshalPretty: %v", err)
	}
	d := ExtractDetails(cfg)
	if d == nil || d.Protocol != "vless" || d.Server != "vpn.example.com" || d.Port != 443 {
		t.Fatalf("details: %+v", d)
	}
	if err := ValidateBasic(map[string]any{"outbounds": []any{map[string]any{"protocol": "freedom"}}}); err == nil {
		t.Fatal("expected error for config without proxy outbound")
	}
}
