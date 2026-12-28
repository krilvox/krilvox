package embedded

import (
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"

	"krilvox/internal/store"
)

func TestExtractFS(t *testing.T) {
	paths := store.AppPaths{Root: t.TempDir()}
	fsys := fstest.MapFS{
		"files/README.txt":     {Data: []byte("doc")},
		"files/xray/xray.exe":  {Data: []byte("XRAY")},
		"files/xray/geoip.dat": {Data: []byte("GEO")},
		"files/xray/.gitkeep":  {Data: nil},
		"files/awg/wintun.dll": {Data: []byte("WINTUN")},
	}
	if err := extractFS(fsys, "files", paths); err != nil {
		t.Fatal(err)
	}
	xe := filepath.Join(paths.EngineDir("xray"), "xray.exe")
	if data, err := os.ReadFile(xe); err != nil || string(data) != "XRAY" {
		t.Fatalf("xray.exe: %v %q", err, data)
	}
	if _, err := os.Stat(filepath.Join(paths.EngineDir("awg"), "wintun.dll")); err != nil {
		t.Fatalf("wintun.dll: %v", err)
	}
	if _, err := os.Stat(filepath.Join(paths.EngineDir("xray"), "README.txt")); err == nil {
		t.Fatal("placeholder README must not be copied")
	}
	// Существующие файлы не перезаписываются.
	if err := os.WriteFile(xe, []byte("NEW"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := extractFS(fsys, "files", paths); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(xe); string(data) != "NEW" {
		t.Fatalf("expected existing file preserved, got %q", data)
	}
}
