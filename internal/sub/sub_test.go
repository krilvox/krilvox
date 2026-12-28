package sub

import (
	"encoding/base64"
	"strings"
	"testing"
)

func TestParseSubscriptionBase64(t *testing.T) {
	list := strings.Join([]string{
		"vless://11111111-2222-3333-4444-555555555555@example.com:443?security=tls&type=ws&path=%2Fws&sni=example.com#Node%20One",
		"trojan://pass123@trojan.example.org:443?sni=trojan.example.org#Trojan",
		"ss://" + base64.RawURLEncoding.EncodeToString([]byte("aes-256-gcm:secret")) + "@ss.example.net:8388#SS",
	}, "\n")
	body := base64.StdEncoding.EncodeToString([]byte(list))
	entries, err := ParseSubscription(body)
	if err != nil {
		t.Fatalf("ParseSubscription: %v", err)
	}
	if len(entries) != 3 {
		t.Fatalf("entries = %d, want 3", len(entries))
	}
	for _, e := range entries {
		if e.Key == "" || e.Name == "" || e.Config == nil {
			t.Fatalf("incomplete entry: %+v", e)
		}
	}
	if entries[0].Name != "Node One" {
		t.Errorf("name = %q", entries[0].Name)
	}
}

func TestParseSubscriptionJSONAndSingleURI(t *testing.T) {
	uri := "vless://11111111-2222-3333-4444-555555555555@example.com:443?security=tls&type=tcp#Direct"
	if !IsShareURI(uri) {
		t.Fatal("IsShareURI false")
	}
	entries, err := ParseSubscription(uri)
	if err != nil || len(entries) != 1 {
		t.Fatalf("single URI: entries=%d err=%v", len(entries), err)
	}
	cfg := `{"outbounds":[{"protocol":"vless","settings":{"vnext":[{"address":"example.com","port":443,"users":[{"id":"11111111-2222-3333-4444-555555555555"}]}]}}]}`
	entries, err = ParseSubscription(cfg)
	if err != nil || len(entries) != 1 {
		t.Fatalf("JSON: entries=%d err=%v", len(entries), err)
	}
}

func TestClashYAMLSubscription(t *testing.T) {
	yamlBody := `mixed-port: 7890
proxies:
  - name: "VLESS Reality"
    type: vless
    server: de.example.org
    port: 443
    uuid: 11111111-2222-3333-4444-555555555555
    tls: true
    flow: xtls-rprx-vision
    servername: www.microsoft.com
    client-fingerprint: chrome
    reality-opts:
      public-key: "MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY"
      short-id: abcd1234
  - name: "Trojan gRPC"
    type: trojan
    server: tr.example.org
    port: 443
    password: secret
    sni: tr.example.org
    network: grpc
    grpc-opts:
      grpc-service-name: grpcsvc
  - name: "VMess WS"
    type: vmess
    server: vm.example.org
    port: 443
    uuid: 11111111-2222-3333-4444-555555555555
    tls: true
    servername: vm.example.org
    network: ws
    ws-opts:
      path: /vm
      headers:
        Host: vm.example.org
  - name: "SS"
    type: ss
    server: ss.example.org
    port: 8388
    cipher: chacha20-ietf-poly1305
    password: pass
  - name: "Hysteria2"
    type: hysteria2
    server: hy.example.org
    port: 443
    password: pass
proxy-groups:
  - name: PROXY
    type: select
    proxies: ["VLESS Reality"]
`
	entries, err := ParseSubscription(yamlBody)
	if err != nil {
		t.Fatalf("ParseSubscription: %v", err)
	}
	if len(entries) != 4 {
		t.Fatalf("entries = %d, want 4 (hysteria2 skipped)", len(entries))
	}
	protos := map[string]int{}
	for _, e := range entries {
		protos[e.Protocol]++
		if e.Name == "" || e.Config == nil {
			t.Fatalf("incomplete entry: %+v", e)
		}
	}
	if protos["vless"] != 1 || protos["trojan"] != 1 || protos["vmess"] != 1 || protos["shadowsocks"] != 1 {
		t.Fatalf("protocols: %v", protos)
	}
}

func TestBase64JSONConfigArray(t *testing.T) {
	// Happ/Incy: массив Xray-конфигов, в каждом может быть несколько outbounds
	// (балансировщик/fallback) — это один сервер, конфиг сохраняется целиком.
	arr := `[{"remarks":"Batch","outbounds":[{"tag":"NL","protocol":"vless","settings":{"address":"nl.example.org","port":443,"id":"11111111-2222-3333-4444-555555555555","encryption":"none"},"streamSettings":{"network":"tcp","security":"tls","tlsSettings":{"serverName":"nl.example.org"}}},{"tag":"DE","protocol":"trojan","settings":{"address":"de.example.org","port":443,"password":"pw"},"streamSettings":{"network":"tcp","security":"tls","tlsSettings":{"serverName":"de.example.org"}}},{"tag":"direct","protocol":"freedom"}]}]`
	entries, err := ParseSubscription(base64.StdEncoding.EncodeToString([]byte(arr)))
	if err != nil {
		t.Fatalf("ParseSubscription: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("entries = %d, want 1", len(entries))
	}
	if entries[0].Name != "Batch" || entries[0].Server != "nl.example.org:443" {
		t.Fatalf("entry: name=%q server=%q", entries[0].Name, entries[0].Server)
	}
	obs, _ := entries[0].Config["outbounds"].([]any)
	if len(obs) != 3 {
		t.Fatalf("config must keep all outbounds (balancer/fallback), got %d", len(obs))
	}
}

func TestSubscriptionStubAndUnsupportedFiltered(t *testing.T) {
	// Заглушка панели для неподдерживаемого клиента.
	stub := base64.StdEncoding.EncodeToString([]byte(
		"vless://00000000-0000-0000-0000-000000000000@0.0.0.0:1?encryption=none&type=tcp&security=none#%D0%9F%D1%80%D0%B8%D0%BB%D0%BE%D0%B6%D0%B5%D0%BD%D0%B8%D0%B5%20%D0%BD%D0%B5%20%D0%BF%D0%BE%D0%B4%D0%B4%D0%B5%D1%80%D0%B6%D0%B8%D0%B2%D0%B0%D0%B5%D1%82%D1%81%D1%8F\n"))
	if _, err := ParseSubscription(stub); err == nil || !strings.Contains(err.Error(), "не поддерживается") {
		t.Fatalf("stub must be rejected with provider message, got %v", err)
	}
	// vless без TLS Xray 26 не запускает — такие серверы отсеиваются.
	plain := "vless://11111111-2222-3333-4444-555555555555@example.com:80?encryption=none&security=none&type=tcp#NoTLS\n" +
		"vless://11111111-2222-3333-4444-555555555555@example.com:443?encryption=none&security=tls&type=tcp&sni=example.com#TLS\n"
	entries, err := ParseSubscription(plain)
	if err != nil {
		t.Fatalf("ParseSubscription: %v", err)
	}
	if len(entries) != 1 || entries[0].Name != "TLS" {
		t.Fatalf("expected only TLS vless, got %+v", entries)
	}
}
