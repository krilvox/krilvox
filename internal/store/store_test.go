package store

import (
	"encoding/base64"
	"os"
	"testing"

	"krilvox/internal/model"
)

func b64key(seed byte) string {
	b := make([]byte, 32)
	for i := range b {
		b[i] = seed + byte(i)
	}
	return base64.StdEncoding.EncodeToString(b)
}

func TestStoreRoundTrip(t *testing.T) {
	paths := AppPaths{Root: t.TempDir(), ExeDir: t.TempDir()}
	st := New(paths)
	if err := st.EnsureDirs(); err != nil {
		t.Fatalf("EnsureDirs: %v", err)
	}
	raw := "[Interface]\nPrivateKey = " + b64key(1) + "\nAddress = 10.0.0.2/32\n\n[Peer]\nPublicKey = " + b64key(2) + "\nAllowedIPs = 0.0.0.0/0\nEndpoint = 192.0.2.1:51820\n"
	meta := model.ProfileMeta{
		ID: "p-1", Name: "Дом", Engine: model.EngineAmneziaWG, Priority: 7,
		RouteOverride: []string{"0.0.0.0/0"}, DNSOverride: []string{"1.1.1.1"},
		CreatedAt: 100, UpdatedAt: 200,
	}
	if err := st.SaveProfile(meta, raw); err != nil {
		t.Fatalf("SaveProfile: %v", err)
	}
	rep := st.LoadAll()
	if len(rep.Problems) != 0 || len(rep.Profiles) != 1 {
		t.Fatalf("LoadAll: problems=%v profiles=%d", rep.Problems, len(rep.Profiles))
	}
	got := rep.Profiles[0].Meta
	if got.ID != meta.ID || got.Name != meta.Name || got.Priority != 7 || got.Engine != model.EngineAmneziaWG {
		t.Fatalf("meta mismatch: %+v", got)
	}
	if len(got.RouteOverride) != 1 || got.RouteOverride[0] != "0.0.0.0/0" {
		t.Fatalf("route override lost: %+v", got.RouteOverride)
	}
	settings := Settings{KillSwitch: false, ManifestURL: "https://example.com/m.json", SelectedID: "p-1",
		Language: "en", Theme: "dark", Accent: "orange"}
	if err := st.SaveSettings(settings); err != nil {
		t.Fatal(err)
	}
	if got := st.LoadSettings(); got != NormalizeSettings(settings) {
		t.Fatalf("settings mismatch: %+v", got)
	}
	subs := []SubscriptionMeta{{ID: "s-1", Name: "Sub", URL: "https://example.com/sub", ProfileIDs: []string{"p-1"}, AutoUpdate: true}}
	if err := st.SaveSubscriptions(subs); err != nil {
		t.Fatal(err)
	}
	gotSubs := st.LoadSubscriptions()
	if len(gotSubs) != 1 || gotSubs[0].ID != "s-1" || !gotSubs[0].AutoUpdate || len(gotSubs[0].ProfileIDs) != 1 {
		t.Fatalf("subscriptions mismatch: %+v", gotSubs)
	}
	if err := st.DeleteProfile("p-1"); err != nil {
		t.Fatal(err)
	}
	if rep := st.LoadAll(); len(rep.Profiles) != 0 {
		t.Fatalf("profile not deleted: %+v", rep.Profiles)
	}
	if err := st.DeleteProfile("../evil"); err == nil {
		t.Fatal("expected invalid id rejection")
	}
}

func TestMigrateLegacyDir(t *testing.T) {
	base := t.TempDir()
	root := base + "/Krilvox"
	legacy := base + "/TunnelDeck"

	// Старого каталога нет — используется новый, ничего не создаётся.
	if got := migrateLegacyDir(root, legacy); got != root {
		t.Fatalf("без старого каталога: got %q, want %q", got, root)
	}

	// Старый каталог есть — переименовывается вместе с содержимым.
	if err := os.MkdirAll(legacy+"/state", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(legacy+"/state/hwid.txt", []byte("abc"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := migrateLegacyDir(root, legacy); got != root {
		t.Fatalf("миграция: got %q, want %q", got, root)
	}
	data, err := os.ReadFile(root + "/state/hwid.txt")
	if err != nil || string(data) != "abc" {
		t.Fatalf("содержимое не перенесено: %q, %v", data, err)
	}
	if _, err := os.Stat(legacy); !os.IsNotExist(err) {
		t.Fatalf("старый каталог остался: %v", err)
	}

	// Новый каталог уже есть — старый не трогается.
	if err := os.MkdirAll(legacy, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := migrateLegacyDir(root, legacy); got != root {
		t.Fatalf("существующий новый каталог: got %q", got)
	}
	if _, err := os.Stat(legacy); err != nil {
		t.Fatalf("старый каталог должен остаться нетронутым: %v", err)
	}
}

func TestNormalizeSettings(t *testing.T) {
	def := DefaultSettings()
	if def.Language != "ru" || def.Theme != "dark" || def.Accent != "red" || !def.KillSwitch {
		t.Fatalf("defaults: %+v", def)
	}
	got := NormalizeSettings(Settings{Language: "en", Theme: "dark", Accent: "blue", KillSwitch: false})
	if got.Language != "en" || got.Theme != "dark" || got.Accent != "blue" || got.KillSwitch {
		t.Fatalf("valid values changed: %+v", got)
	}
	bad := NormalizeSettings(Settings{Language: "xx", Theme: "neon", Accent: "pink"})
	if bad.Language != "ru" || bad.Theme != "dark" || bad.Accent != "red" {
		t.Fatalf("invalid values not reset: %+v", bad)
	}
}
