package supervisor

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"net"
	"net/netip"
	"strconv"
	"testing"

	"github.com/amnezia-vpn/amneziawg-go/v3/conn"
	"github.com/amnezia-vpn/amneziawg-go/v3/device"

	"krilvox/internal/profiles"
	"krilvox/internal/wgcfg"
)

func randomKeyB64(t *testing.T) string {
	t.Helper()
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(raw[:])
}

func keyHex(t *testing.T, b64 string) string {
	t.Helper()
	raw, err := base64.StdEncoding.DecodeString(b64)
	if err != nil || len(raw) != 32 {
		t.Fatalf("bad key %q", b64)
	}
	return hex.EncodeToString(raw)
}

func freeUDPPort(t *testing.T) int {
	t.Helper()
	c, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := c.LocalAddr().(*net.UDPAddr).Port
	_ = c.Close()
	return port
}

func TestProbeWGHandshake(t *testing.T) {
	privA := randomKeyB64(t)
	privB := randomKeyB64(t)
	pubA, err := wgcfg.DerivePublicKey(privA)
	if err != nil {
		t.Fatal(err)
	}
	pubB, err := wgcfg.DerivePublicKey(privB)
	if err != nil {
		t.Fatal(err)
	}
	port := freeUDPPort(t)

	srvTun := newProbeTUN()
	server := device.NewDevice(srvTun, conn.NewStdNetBind(), device.NewLogger(device.LogLevelSilent, ""))
	defer server.Close()
	cfg := fmt.Sprintf("private_key=%s\nlisten_port=%d\nreplace_peers=true\npublic_key=%s\nallowed_ip=0.0.0.0/0\n",
		keyHex(t, privB), port, keyHex(t, pubA))
	if err := server.IpcSet(cfg); err != nil {
		t.Fatalf("server IpcSet: %v", err)
	}
	if err := server.Up(); err != nil {
		t.Fatalf("server Up: %v", err)
	}

	p := &profiles.Loaded{WG: &wgcfg.Config{
		Interface: wgcfg.Interface{
			PrivateKey: privA,
			Addresses:  []netip.Prefix{netip.MustParsePrefix("10.0.0.2/32")},
		},
		Peers: []wgcfg.Peer{{
			PublicKey: pubB,
			Endpoint:  &wgcfg.Endpoint{Host: "127.0.0.1", Port: uint16(port)},
		}},
	}}
	ms := probeWGHandshake(p)
	if ms <= 0 {
		t.Fatalf("probeWGHandshake returned %d, want >0 (port %s)", ms, strconv.Itoa(port))
	}
}
