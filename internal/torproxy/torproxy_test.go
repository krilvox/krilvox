package torproxy

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"krilvox/internal/store"
)

func TestBuildArgs(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, BinaryName())
	if err := os.WriteFile(filepath.Join(dir, "geoip"), []byte("g"), 0o644); err != nil {
		t.Fatal(err)
	}
	args := buildArgs(bin, filepath.Join(dir, "data"), ListenAddr)
	joined := ""
	for _, a := range args {
		joined += a + "\n"
	}
	for _, want := range []string{"--SocksPort\n" + ListenAddr, "--ClientOnly\n1", "--DataDirectory\n" + filepath.Join(dir, "data"), "--GeoIPFile\n" + filepath.Join(dir, "geoip")} {
		if !strings.Contains(joined, want) {
			t.Fatalf("args missing %q:\n%s", want, joined)
		}
	}
	if strings.Contains(joined, "--GeoIPv6File") {
		t.Fatalf("geoip6 is absent and must not be passed:\n%s", joined)
	}
}

func TestResolveAddr(t *testing.T) {
	m := New(store.AppPaths{Root: t.TempDir()})
	addr, err := m.resolveAddr()
	if err != nil {
		t.Fatalf("resolveAddr: %v", err)
	}
	if !strings.HasPrefix(addr, "127.0.0.1:") {
		t.Fatalf("unexpected addr %q", addr)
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

func TestFindBinary(t *testing.T) {
	paths := store.AppPaths{Root: t.TempDir()}
	if got := FindBinary(paths); got != "" {
		t.Fatalf("expected no binary, got %q", got)
	}
	dir := paths.EngineDir("tor")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(dir, BinaryName())
	if err := os.WriteFile(want, []byte("bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := FindBinary(paths); got != want {
		t.Fatalf("FindBinary = %q, want %q", got, want)
	}
}
