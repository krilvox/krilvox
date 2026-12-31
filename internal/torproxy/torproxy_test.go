package torproxy

import (
	"strconv"
	"strings"
	"testing"

	"krilvox/internal/store"
)

func TestResolveAddr(t *testing.T) {
	m := New(store.AppPaths{Root: t.TempDir()})
	addr, err := m.resolveAddr()
	if err != nil {
		t.Fatalf("resolveAddr: %v", err)
	}
	port, err := strconv.Atoi(strings.TrimPrefix(addr, "127.0.0.1:"))
	if err != nil || port < DefaultPort || port >= DefaultPort+PortRange {
		t.Fatalf("port out of range: %q (%v)", addr, err)
	}
	m.Addr = addr
	if again, err := m.resolveAddr(); err != nil || again != addr {
		t.Fatalf("explicit addr: %q %v", again, err)
	}
}

func TestStatusStopped(t *testing.T) {
	m := New(store.AppPaths{Root: t.TempDir()})
	active, ready, addr, errMsg := m.Status()
	if active || ready || addr != "" || errMsg != "" {
		t.Fatalf("unexpected status: %v %v %q %q", active, ready, addr, errMsg)
	}
	m.Stop()
}
