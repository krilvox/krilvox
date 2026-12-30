package torproxy

import (
	"os"
	"path/filepath"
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
