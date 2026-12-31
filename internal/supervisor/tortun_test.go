package supervisor

import (
	"bytes"
	"testing"

	"github.com/xtls/xray-core/core"

	"krilvox/internal/xraycfg"
)

func TestTorTunConfigAcceptedByXray(t *testing.T) {
	built, err := torTunRuntime(19050, 2, 12345)
	if err != nil {
		t.Fatalf("torTunRuntime: %v", err)
	}
	if got := len(built.AdapterIPs()); got != 2 {
		t.Fatalf("AdapterIPs = %d, want 2", got)
	}
	pretty, err := xraycfg.MarshalPretty(built.Value)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if _, err := core.LoadConfig("json", bytes.NewReader(pretty)); err != nil {
		t.Fatalf("Xray rejected Tor TUN config: %v", err)
	}
}
