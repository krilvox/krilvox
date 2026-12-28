// Package updater скачивает манифест обновлений и ставит ZIP-пакеты движков.
package updater

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"krilvox/internal/model"
	"krilvox/internal/store"
)

var Components = []struct{ ID, Title string }{
	{"awg", "AmneziaWG"},
	{"wg", "WireGuard"},
	{"xray", "Xray"},
}

func ComponentTitle(component string) string {
	for _, c := range Components {
		if c.ID == component {
			return c.Title
		}
	}
	return "Движок"
}

func IsValidComponent(component string) bool {
	for _, c := range Components {
		if c.ID == component {
			return true
		}
	}
	return false
}

func RequiredFiles(component string) []string {
	switch component {
	case "awg":
		return []string{"tunnel.dll", "wintun.dll"}
	case "wg":
		return []string{"wireguard.exe"}
	case "xray":
		return []string{"xray.exe", "wintun.dll"}
	}
	return nil
}

type Manifest struct {
	Schema     int                         `json:"schema"`
	Components map[string]ComponentRelease `json:"components"`
}

type ComponentRelease struct {
	Version string   `json:"version"`
	URL     string   `json:"url"`
	SHA256  string   `json:"sha256"`
	Files   []string `json:"files,omitempty"`
	Notes   string   `json:"notes,omitempty"`
	Size    *int64   `json:"size,omitempty"`
}

type InstalledEngine struct {
	Component string
	Present   bool
	Version   string
	Dir       string
	Managed   bool
}

func InstalledEngineInfo(paths store.AppPaths, component string) InstalledEngine {
	required := RequiredFiles(component)
	for i, dir := range paths.EngineSearchDirs(component) {
		present := len(required) > 0
		for _, f := range required {
			if st, err := os.Stat(filepath.Join(dir, f)); err != nil || st.IsDir() {
				present = false
				break
			}
		}
		if present {
			version := ""
			if b, err := os.ReadFile(filepath.Join(dir, "VERSION")); err == nil {
				version = strings.TrimSpace(string(b))
			}
			return InstalledEngine{Component: component, Present: true, Version: version, Dir: dir, Managed: i == 0}
		}
	}
	return InstalledEngine{Component: component}
}

func IsSHA256(s string) bool {
	if len(s) != 64 {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil
}

func SHA256File(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

var httpClient = &http.Client{Timeout: 120 * time.Second}

func DownloadFile(url, dest string) error {
	if !strings.HasPrefix(url, "https://") && !strings.HasPrefix(url, "http://") {
		return errors.New("разрешены только http/https URL")
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "Krilvox/"+model.AppVersion)
	resp, err := httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	tmp := dest + ".part"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	if _, err := io.Copy(f, resp.Body); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	f.Close()
	_ = os.Remove(dest)
	return os.Rename(tmp, dest)
}

func ParseManifest(text string) (*Manifest, error) {
	var m Manifest
	if err := json.Unmarshal([]byte(text), &m); err != nil {
		return nil, fmt.Errorf("некорректный манифест обновлений: %w", err)
	}
	if m.Schema != 1 {
		return nil, fmt.Errorf("неподдерживаемая версия схемы манифеста: %d", m.Schema)
	}
	for id, rel := range m.Components {
		if !IsValidComponent(id) {
			continue
		}
		if strings.TrimSpace(rel.Version) == "" {
			return nil, fmt.Errorf("компонент %s: не указана версия", id)
		}
		if strings.TrimSpace(rel.URL) == "" {
			return nil, fmt.Errorf("компонент %s: не указан url", id)
		}
		if !IsSHA256(rel.SHA256) {
			return nil, fmt.Errorf("компонент %s: sha256 обязателен и должен состоять из 64 hex-символов", id)
		}
	}
	return &m, nil
}

func FetchManifest(url string) (*Manifest, error) {
	url = strings.TrimSpace(url)
	if url == "" {
		return nil, errors.New("не указан URL манифеста обновлений")
	}
	if strings.HasPrefix(url, "http://") || strings.HasPrefix(url, "https://") {
		tmp := filepath.Join(os.TempDir(), fmt.Sprintf("krilvox-manifest-%d.json", os.Getpid()))
		if err := DownloadFile(url, tmp); err != nil {
			return nil, err
		}
		defer os.Remove(tmp)
		data, err := os.ReadFile(tmp)
		if err != nil {
			return nil, err
		}
		return ParseManifest(string(data))
	}
	data, err := os.ReadFile(url)
	if err != nil {
		return nil, fmt.Errorf("не читается манифест %s: %w", url, err)
	}
	return ParseManifest(string(data))
}

func findPackageRoot(staging string, required []string) string {
	stack := []string{staging}
	for len(stack) > 0 {
		dir := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		ok := true
		for _, f := range required {
			if st, err := os.Stat(filepath.Join(dir, f)); err != nil || st.IsDir() {
				ok = false
				break
			}
		}
		if ok {
			return dir
		}
		entries, _ := os.ReadDir(dir)
		for _, e := range entries {
			if e.IsDir() {
				stack = append(stack, filepath.Join(dir, e.Name()))
			}
		}
	}
	return ""
}

func extractZip(archive, dest string) error {
	r, err := zip.OpenReader(archive)
	if err != nil {
		return fmt.Errorf("не удалось открыть архив: %w", err)
	}
	defer r.Close()
	cleanDest := filepath.Clean(dest)
	for _, f := range r.File {
		name := filepath.Clean(f.Name)
		if strings.HasPrefix(name, "..") || filepath.IsAbs(name) {
			continue
		}
		outPath := filepath.Join(cleanDest, name)
		if !strings.HasPrefix(filepath.Clean(outPath), cleanDest) {
			continue
		}
		if f.FileInfo().IsDir() {
			_ = os.MkdirAll(outPath, 0o755)
			continue
		}
		if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
			return err
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		data, err := io.ReadAll(rc)
		rc.Close()
		if err != nil {
			return err
		}
		if err := os.WriteFile(outPath, data, 0o755); err != nil {
			return err
		}
	}
	return nil
}

func InstallArchive(paths store.AppPaths, component, archive, expectedSHA, version string) (InstalledEngine, error) {
	if !IsValidComponent(component) {
		return InstalledEngine{}, fmt.Errorf("неизвестный компонент движка: %s", component)
	}
	if _, err := os.Stat(archive); err != nil {
		return InstalledEngine{}, fmt.Errorf("архив не найден: %s", archive)
	}
	if expectedSHA != "" {
		actual, err := SHA256File(archive)
		if err != nil {
			return InstalledEngine{}, err
		}
		if !strings.EqualFold(actual, expectedSHA) {
			return InstalledEngine{}, fmt.Errorf("контрольная сумма не совпадает: ожидалось %s, получено %s", expectedSHA, actual)
		}
	}
	staging := filepath.Join(paths.StateDir(), fmt.Sprintf("update-%s-%d", component, os.Getpid()))
	_ = os.RemoveAll(staging)
	if err := os.MkdirAll(staging, 0o755); err != nil {
		return InstalledEngine{}, err
	}
	defer os.RemoveAll(staging)
	if err := extractZip(archive, staging); err != nil {
		return InstalledEngine{}, err
	}
	required := RequiredFiles(component)
	root := findPackageRoot(staging, required)
	if root == "" {
		return InstalledEngine{}, fmt.Errorf("в архиве не найдены обязательные файлы: %s", strings.Join(required, ", "))
	}
	target := paths.EngineDir(component)
	if err := os.MkdirAll(target, 0o755); err != nil {
		return InstalledEngine{}, err
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return InstalledEngine{}, err
	}
	copied := 0
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		data, err := os.ReadFile(filepath.Join(root, e.Name()))
		if err != nil {
			return InstalledEngine{}, err
		}
		_ = os.Remove(filepath.Join(target, e.Name()))
		if err := os.WriteFile(filepath.Join(target, e.Name()), data, 0o755); err != nil {
			return InstalledEngine{}, fmt.Errorf("не удалось установить %s: %w", e.Name(), err)
		}
		copied++
	}
	if copied == 0 {
		return InstalledEngine{}, errors.New("архив движка пуст")
	}
	if component == "xray" {
		if _, err := os.Stat(filepath.Join(target, "wintun.dll")); err != nil {
			for _, dirs := range [][]string{paths.EngineSearchDirs("awg"), paths.EngineSearchDirs("xray")} {
				found := false
				for _, d := range dirs {
					src := filepath.Join(d, "wintun.dll")
					if data, err := os.ReadFile(src); err == nil {
						_ = os.WriteFile(filepath.Join(target, "wintun.dll"), data, 0o755)
						found = true
						break
					}
				}
				if found {
					break
				}
			}
		}
	}
	ver := strings.TrimSpace(version)
	if ver == "" {
		if b, err := os.ReadFile(filepath.Join(root, "VERSION")); err == nil {
			ver = strings.TrimSpace(string(b))
		}
	}
	if ver == "" {
		ver = "установлено вручную"
	}
	_ = store.WriteFileAtomic(filepath.Join(target, "VERSION"), []byte(ver))
	inst := InstalledEngineInfo(paths, component)
	if !inst.Present {
		return inst, fmt.Errorf("после установки не хватает файлов: %s", strings.Join(required, ", "))
	}
	return inst, nil
}
