package wgcfg

import (
	"encoding/base64"
	"strings"
	"testing"
)

func key(b byte) string {
	arr := make([]byte, 32)
	for i := range arr {
		arr[i] = b + byte(i)
	}
	return base64.StdEncoding.EncodeToString(arr)
}

func TestParseWireGuardAndRuntime(t *testing.T) {
	raw := `[Interface]
PrivateKey = ` + key(1) + `
Address = 10.8.0.2/32, fd00:1::2/128
DNS = 1.1.1.1
MTU = 1420

[Peer]
PublicKey = ` + key(2) + `
AllowedIPs = 0.0.0.0/0, ::/0
Endpoint = vpn.example.com:51820
PersistentKeepalive = 25
`
	c, err := Parse(raw)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if c.IsAWG() {
		t.Fatal("WireGuard config detected as AWG")
	}
	if len(c.Interface.Addresses) != 2 {
		t.Fatalf("addresses: %v", c.Interface.Addresses)
	}
	if len(c.Peers) != 1 || c.Peers[0].Endpoint == nil || c.Peers[0].Endpoint.Port != 51820 {
		t.Fatalf("peer endpoint: %+v", c.Peers)
	}
	rt := c.RuntimeConfig()
	for _, want := range []string{"Table = off", "Address = 10.8.0.2/32, fd00:1::2/128", "AllowedIPs = 0.0.0.0/0, ::/0", "PrivateKey = " + key(1)} {
		if !strings.Contains(rt, want) {
			t.Errorf("runtime config missing %q:\n%s", want, rt)
		}
	}
	if _, err := Parse(rt); err != nil {
		t.Fatalf("runtime config must re-parse: %v", err)
	}
	if _, err := DerivePublicKey(c.Interface.PrivateKey); err != nil {
		t.Fatalf("DerivePublicKey: %v", err)
	}
}

func TestParseAWG(t *testing.T) {
	raw := `[Interface]
PrivateKey = ` + key(3) + `
Address = 10.9.0.2/32
Jc = 4
Jmin = 10
Jmax = 50
S1 = 12
S2 = 14
H1 = 1234567
H2 = 7654321
H3 = 111
H4 = 222
I1 = <b 0x01000000>
I2 = <r 32>
I3 = <rc 8>
I4 = <rd 4>
I5 = <t>
HeaderProtectionKey = ` + key(4) + `
PacketProtectionKey = ` + key(5) + `

[Peer]
PublicKey = ` + key(6) + `
AllowedIPs = 0.0.0.0/0
Endpoint = 1.2.3.4:443
`
	c, err := Parse(raw)
	if err != nil {
		t.Fatalf("Parse AWG: %v", err)
	}
	if !c.IsAWG() {
		t.Fatal("AWG config not detected")
	}
	if hint := c.AWGVersionHint(); hint == "" {
		t.Fatal("empty AWG version hint")
	}
	rt := c.RuntimeConfig()
	for _, want := range []string{"Table = off", "Jc = 4", "I1 = <b 0x01000000>", "HeaderProtectionKey = " + key(4)} {
		if !strings.Contains(rt, want) {
			t.Errorf("runtime missing %q:\n%s", want, rt)
		}
	}
}

func TestParseRejectsBadInput(t *testing.T) {
	if _, err := Parse("hello world"); err == nil {
		t.Fatal("expected error for non-INI input")
	}
	if _, err := Parse("[Interface]\nAddress = 10.0.0.1/32\n"); err == nil {
		t.Fatal("expected error without PrivateKey")
	}
	if err := ValidateKey("not-base64", "PrivateKey"); err == nil {
		t.Fatal("expected key validation error")
	}
}
