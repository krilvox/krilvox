package xraycore_test

import (
	"bytes"
	"fmt"
	"net"
	"strings"
	"testing"

	"github.com/xtls/xray-core/core"

	"krilvox/internal/xraycfg"
	"krilvox/internal/xraycore"
)

const sampleConfig = `{
  "outbounds": [
    {
      "protocol": "vless",
      "settings": {
        "vnext": [{
          "address": "vpn.example.com",
          "port": 443,
          "users": [{"id": "11111111-2222-3333-4444-555555555555", "encryption": "none"}]
        }]
      },
      "streamSettings": {"network": "tcp", "security": "tls", "tlsSettings": {"serverName": "vpn.example.com"}}
    }
  ]
}`

func TestRuntimeConfigLoadsInEmbeddedXray(t *testing.T) {
	cfg, err := xraycfg.Parse(sampleConfig)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	rt, err := xraycfg.BuildRuntime(cfg, 3, 10808)
	if err != nil {
		t.Fatalf("BuildRuntime: %v", err)
	}
	raw, err := xraycfg.MarshalPretty(rt.Value)
	if err != nil {
		t.Fatalf("MarshalPretty: %v", err)
	}
	if _, err := core.LoadConfig("json", bytes.NewReader(raw)); err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if v := xraycore.Version(); v == "" || strings.HasPrefix(v, "0.0.0") {
		t.Fatalf("unexpected embedded Xray version: %q", v)
	}
}

func TestEmbeddedInstanceStartsAndStops(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	cfg := fmt.Sprintf(`{
	  "inbounds": [{"tag":"socks","listen":"127.0.0.1","port":%d,"protocol":"socks","settings":{"auth":"noauth"}}],
	  "outbounds": [{"protocol":"freedom","tag":"direct"}]
	}`, port)
	inst, err := xraycore.Start([]byte(cfg))
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	conn, err := net.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		_ = inst.Close()
		t.Fatalf("instance did not listen: %v", err)
	}
	_ = conn.Close()
	if err := inst.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
}
