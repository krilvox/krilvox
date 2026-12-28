package updater

import (
	"archive/zip"
	"os"
	"path/filepath"
	"testing"

	"krilvox/internal/store"
)

func TestInstallArchiveXray(t *testing.T) {
	root := t.TempDir()
	paths := store.AppPaths{Root: root, ExeDir: root}
	// локальный wintun.dll в engines/awg — должен подхватиться для xray
	awgDir := paths.EngineDir("awg")
	if err := os.MkdirAll(awgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(awgDir, "wintun.dll"), []byte("WINTUN"), 0o644)

	archive := filepath.Join(root, "xray.zip")
	f, err := os.Create(archive)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	add := func(name, body string) {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write([]byte(body))
	}
	add("xray/xray.exe", "EXE")
	add("xray/wintun.dll", "WINTUN-NEW")
	add("xray/geoip.dat", "GEO")
	add("xray/VERSION", "26.12.22\n")
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	f.Close()

	sum, err := SHA256File(archive)
	if err != nil || !IsSHA256(sum) {
		t.Fatalf("sha: %v %q", err, sum)
	}
	// неверная сумма — отказ
	if _, err := InstallArchive(paths, "xray", archive, "0000000000000000000000000000000000000000000000000000000000000000", "1"); err == nil {
		t.Fatal("expected checksum mismatch error")
	}
	inst, err := InstallArchive(paths, "xray", archive, sum, "26.12.22")
	if err != nil {
		t.Fatalf("InstallArchive: %v", err)
	}
	if !inst.Present || inst.Version != "26.12.22" {
		t.Fatalf("installed: %+v", inst)
	}
	data, err := os.ReadFile(filepath.Join(paths.EngineDir("xray"), "xray.exe"))
	if err != nil || string(data) != "EXE" {
		t.Fatalf("xray.exe content: %q %v", data, err)
	}
	if _, err := os.Stat(filepath.Join(paths.EngineDir("xray"), "geoip.dat")); err != nil {
		t.Fatalf("geoip.dat missing: %v", err)
	}
	info := InstalledEngineInfo(paths, "xray")
	if !info.Present || !info.Managed || info.Version != "26.12.22" {
		t.Fatalf("InstalledEngineInfo: %+v", info)
	}
}

func TestParseManifestValidation(t *testing.T) {
	good := `{"schema":1,"components":{"xray":{"version":"1.0","url":"https://example.com/x.zip","sha256":"` + "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef" + `"}}}`
	m, err := ParseManifest(good)
	if err != nil || m.Components["xray"].Version != "1.0" {
		t.Fatalf("ParseManifest good: %v %+v", err, m)
	}
	badSchema := `{"schema":2,"components":{}}`
	if _, err := ParseManifest(badSchema); err == nil {
		t.Fatal("expected schema error")
	}
	badHash := `{"schema":1,"components":{"xray":{"version":"1.0","url":"https://example.com/x.zip","sha256":"abc"}}}`
	if _, err := ParseManifest(badHash); err == nil {
		t.Fatal("expected sha256 error")
	}
}
