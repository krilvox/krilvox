// Package store хранит профили, подписки и настройки в ProgramData (или в XDG-каталоге).
package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"krilvox/internal/model"
	"krilvox/internal/profiles"
)

type AppPaths struct {
	Root   string
	ExeDir string
}

func Discover() AppPaths {
	exe, _ := os.Executable()
	exeDir := filepath.Dir(exe)
	root := os.Getenv("KRILVOX_HOME")
	if root == "" {
		root = os.Getenv("TUNNELDECK_HOME")
	}
	if root == "" {
		if runtime.GOOS == "windows" {
			pd := os.Getenv("ProgramData")
			if pd == "" {
				pd = `C:\ProgramData`
			}
			root = migrateLegacyDir(filepath.Join(pd, "Krilvox"), filepath.Join(pd, "TunnelDeck"))
		} else {
			base := os.Getenv("XDG_DATA_HOME")
			if base == "" {
				home, _ := os.UserHomeDir()
				base = filepath.Join(home, ".local", "share")
			}
			root = migrateLegacyDir(filepath.Join(base, "krilvox"), filepath.Join(base, "tunneldeck"))
		}
	}
	return AppPaths{Root: root, ExeDir: exeDir}
}

// migrateLegacyDir переносит каталог данных прежнего имени (TunnelDeck), чтобы
// сохранить профили, настройки и x-hwid подписки. Если перенести не удалось
// (каталог занят работающей службой), работаем со старым каталогом.
func migrateLegacyDir(root, legacy string) string {
	if dirExists(root) || !dirExists(legacy) {
		return root
	}
	if err := os.Rename(legacy, root); err == nil {
		return root
	}
	return legacy
}

func dirExists(path string) bool {
	st, err := os.Stat(path)
	return err == nil && st.IsDir()
}

func (p AppPaths) ProfilesDir() string          { return filepath.Join(p.Root, "profiles") }
func (p AppPaths) ProfileDir(id string) string  { return filepath.Join(p.ProfilesDir(), id) }
func (p AppPaths) RuntimeRoot() string          { return filepath.Join(p.Root, "runtime") }
func (p AppPaths) RuntimeDir(id string) string  { return filepath.Join(p.RuntimeRoot(), id) }
func (p AppPaths) LogsDir() string              { return filepath.Join(p.Root, "logs") }
func (p AppPaths) StateDir() string             { return filepath.Join(p.Root, "state") }
func (p AppPaths) StateFile(name string) string { return filepath.Join(p.StateDir(), name) }
func (p AppPaths) EnginesRoot() string          { return filepath.Join(p.Root, "engines") }
func (p AppPaths) EngineDir(component string) string {
	return filepath.Join(p.EnginesRoot(), component)
}
func (p AppPaths) EngineSearchDirs(component string) []string {
	return []string{p.EngineDir(component), filepath.Join(p.ExeDir, "engines", component)}
}
func (p AppPaths) ServiceDir() string { return filepath.Join(p.Root, "service") }
func (p AppPaths) SettingsFile() string {
	return filepath.Join(p.Root, "settings.json")
}
func (p AppPaths) SubscriptionsFile() string {
	return filepath.Join(p.Root, "subscriptions.json")
}
func (p AppPaths) ConfigFileName(engine model.EngineKind) string {
	if engine == model.EngineXray {
		return "config.json"
	}
	return "config.conf"
}
func (p AppPaths) ConfigPath(meta model.ProfileMeta) string {
	return filepath.Join(p.ProfileDir(meta.ID), p.ConfigFileName(meta.Engine))
}

type Settings struct {
	KillSwitch  bool   `json:"kill_switch"`
	TorEnabled  bool   `json:"tor_enabled,omitempty"`
	AutoStart   bool   `json:"autostart,omitempty"`
	ManifestURL string `json:"manifest_url"`
	SelectedID  string `json:"selected_id,omitempty"`
	Language    string `json:"language,omitempty"`
	Theme       string `json:"theme,omitempty"`
	Accent      string `json:"accent,omitempty"`
}

func DefaultSettings() Settings {
	return Settings{KillSwitch: true, Language: "ru", Theme: "dark", Accent: "red"}
}

// NormalizeSettings приводит значения оформления к допустимым (ru/en,
// light/dark, red/blue/green/purple/orange), остальные заменяет на значения по умолчанию.
func NormalizeSettings(s Settings) Settings {
	switch s.Language {
	case "ru", "en":
	default:
		s.Language = "ru"
	}
	switch s.Theme {
	case "light", "dark":
	default:
		s.Theme = "dark"
	}
	switch s.Accent {
	case "red", "blue", "green", "purple", "orange":
	default:
		s.Accent = "red"
	}
	return s
}

type SubscriptionMeta struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	URL         string   `json:"url"`
	ProfileIDs  []string `json:"profile_ids,omitempty"`
	LastUpdated int64    `json:"last_updated,omitempty"`
	LastError   string   `json:"last_error,omitempty"`
	AutoUpdate  bool     `json:"auto_update"`
}

func WriteFileAtomic(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	_ = os.Remove(path)
	return os.Rename(tmp, path)
}

func (p AppPaths) EnsureDirs() error {
	for _, dir := range []string{
		p.Root, p.ProfilesDir(), p.RuntimeRoot(), p.LogsDir(), p.StateDir(), p.EnginesRoot(),
	} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
	}
	restrictRoot(p.Root)
	return nil
}

type Store struct{ Paths AppPaths }

func New(paths AppPaths) *Store { return &Store{Paths: paths} }

func (s *Store) EnsureDirs() error { return s.Paths.EnsureDirs() }

func (s *Store) LoadSettings() Settings {
	settings := DefaultSettings()
	data, err := os.ReadFile(s.Paths.SettingsFile())
	if err != nil {
		return settings
	}
	if err := json.Unmarshal(data, &settings); err != nil {
		return DefaultSettings()
	}
	return NormalizeSettings(settings)
}

func (s *Store) SaveSettings(settings Settings) error {
	settings = NormalizeSettings(settings)
	data, err := json.MarshalIndent(settings, "", "  ")
	if err != nil {
		return err
	}
	return WriteFileAtomic(s.Paths.SettingsFile(), data)
}

func (s *Store) LoadSubscriptions() []SubscriptionMeta {
	data, err := os.ReadFile(s.Paths.SubscriptionsFile())
	if err != nil {
		return nil
	}
	var items []SubscriptionMeta
	if err := json.Unmarshal(data, &items); err != nil {
		return nil
	}
	return items
}

func (s *Store) SaveSubscriptions(items []SubscriptionMeta) error {
	data, err := json.MarshalIndent(items, "", "  ")
	if err != nil {
		return err
	}
	return WriteFileAtomic(s.Paths.SubscriptionsFile(), data)
}

type LoadReport struct {
	Profiles []*profiles.Loaded
	Problems []string
}

func (s *Store) LoadAll() LoadReport {
	var report LoadReport
	entries, err := os.ReadDir(s.Paths.ProfilesDir())
	if err != nil {
		return report
	}
	for _, e := range entries {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		dir := filepath.Join(s.Paths.ProfilesDir(), e.Name())
		metaData, err := os.ReadFile(filepath.Join(dir, "meta.json"))
		if err != nil {
			report.Problems = append(report.Problems, fmt.Sprintf("%s: нет meta.json", e.Name()))
			continue
		}
		var meta model.ProfileMeta
		if err := json.Unmarshal(metaData, &meta); err != nil {
			report.Problems = append(report.Problems, fmt.Sprintf("%s: некорректный meta.json: %v", e.Name(), err))
			continue
		}
		if meta.ID == "" {
			meta.ID = e.Name()
		}
		meta.Engine = model.ParseEngine(string(meta.Engine))
		cfgPath := s.Paths.ConfigPath(meta)
		cfgData, err := os.ReadFile(cfgPath)
		if err != nil {
			report.Problems = append(report.Problems, fmt.Sprintf("%s: нет конфига %s", meta.Name, filepath.Base(cfgPath)))
			continue
		}
		loaded, err := profiles.ParseForEngine(meta.Engine, string(cfgData))
		if err != nil {
			report.Problems = append(report.Problems, fmt.Sprintf("%s: %v", meta.Name, err))
			continue
		}
		loaded.Meta = meta
		report.Profiles = append(report.Profiles, loaded)
	}
	return report
}

func (s *Store) SaveProfile(meta model.ProfileMeta, raw string) error {
	dir := s.Paths.ProfileDir(meta.ID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	cfgPath := s.Paths.ConfigPath(meta)
	if err := WriteFileAtomic(cfgPath, []byte(raw)); err != nil {
		return err
	}
	metaData, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return err
	}
	return WriteFileAtomic(filepath.Join(dir, "meta.json"), metaData)
}

func (s *Store) DeleteProfile(id string) error {
	if id == "" || strings.ContainsAny(id, `/\..`) {
		return errors.New("некорректный id профиля")
	}
	return os.RemoveAll(s.Paths.ProfileDir(id))
}

// Restrict ACL root on Windows: only SYSTEM and Administrators.
func restrictRoot(root string) {
	if runtime.GOOS != "windows" {
		return
	}
	runHidden("icacls.exe", root,
		"/inheritance:r",
		"/grant:r", "*S-1-5-18:(OI)(CI)F",
		"/grant:r", "*S-1-5-32-544:(OI)(CI)F",
	)
}

func NowUnix() int64 { return time.Now().Unix() }
