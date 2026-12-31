// Package engine управляет туннелями: встроенный Go-движок AmneziaWG/WireGuard
// (amneziawg-go) как служба Windows и встроенный Xray-core как Go-модуль.
package engine

import (
	"os"
	"path/filepath"
	"strings"
	"sync"

	"krilvox/internal/model"
	"krilvox/internal/store"
	"krilvox/internal/torproxy"
	"krilvox/internal/xraycore"
)

const (
	// BundledAWGVersion — версия встроенного amneziawg-go (совместим с AmneziaWG 3.1).
	BundledAWGVersion = "3.1.20260814"
)

type Handle struct {
	Kind        model.EngineKind
	TunnelName  string
	ServiceName string
	Pid         int
	proc        any
	job         any
	xray        any
}

type Manager struct {
	Paths store.AppPaths
	// XrayDir — необязательный каталог с geoip.dat/geosite.dat (ассеты Xray).
	XrayDir string

	mu           sync.Mutex
	svcHostVer   string
	wintunHandle any
}

func NewManager(paths store.AppPaths) *Manager {
	m := &Manager{Paths: paths}
	m.discover()
	return m
}

func (m *Manager) Refresh() { m.discover() }

func (m *Manager) discover() {
	m.XrayDir = ""
	for _, dir := range m.Paths.EngineSearchDirs("xray") {
		if fileExists(filepath.Join(dir, "geoip.dat")) || fileExists(filepath.Join(dir, "geosite.dat")) {
			m.XrayDir = dir
			return
		}
	}
}

func fileExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}

func fileSize(p string) int64 {
	st, err := os.Stat(p)
	if err != nil {
		return -1
	}
	return st.Size()
}

func copyIfChanged(src, dst string) error {
	if fileSize(src) == fileSize(dst) && fileExists(dst) {
		if si, err1 := os.Stat(src); err1 == nil {
			if di, err2 := os.Stat(dst); err2 == nil && !si.ModTime().After(di.ModTime()) {
				return nil
			}
		}
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	data, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	tmp := dst + ".tmp"
	if err := os.WriteFile(tmp, data, 0o755); err != nil {
		return err
	}
	_ = os.Remove(dst)
	return os.Rename(tmp, dst)
}

// stageRemoteEngine копирует движок с сетевого пути (например, \\wsl.localhost\...)
// в ProgramData\Krilvox\engines\<component>, потому что службы его не видят.
func stageRemoteEngine(paths store.AppPaths, component, dir string, required, optional []string) string {
	if !strings.HasPrefix(dir, `\\`) || strings.HasPrefix(dir, paths.Root) {
		return dir
	}
	for _, f := range required {
		if !fileExists(filepath.Join(dir, f)) {
			return dir
		}
	}
	target := paths.EngineDir(component)
	if err := os.MkdirAll(target, 0o755); err != nil {
		return dir
	}
	for _, f := range append(append([]string{}, required...), optional...) {
		src := filepath.Join(dir, f)
		if !fileExists(src) {
			continue
		}
		if err := copyIfChanged(src, filepath.Join(target, f)); err != nil {
			return dir
		}
	}
	return target
}

// WintunDll ищет wintun.dll в каталогах движков (локально, не с UNC).
func (m *Manager) WintunDll() string {
	for _, comp := range []string{"awg", "xray"} {
		for _, dir := range m.Paths.EngineSearchDirs(comp) {
			if strings.HasPrefix(dir, `\\`) {
				continue
			}
			p := filepath.Join(dir, "wintun.dll")
			if fileExists(p) {
				return p
			}
		}
	}
	return ""
}

// EnsureWintunFiles копирует wintun.dll с внешнего каталога движка в локальные
// ProgramData\engines\<component> и возвращает локальный путь.
func (m *Manager) EnsureWintunFiles() string {
	if w := m.WintunDll(); w != "" {
		return w
	}
	// Попробуем найти wintun.dll рядом с exe (в том числе на UNC) и скопировать в ProgramData.
	for _, comp := range []string{"awg", "xray"} {
		dir := filepath.Join(m.Paths.ExeDir, "engines", comp)
		src := filepath.Join(dir, "wintun.dll")
		if fileExists(src) {
			target := m.Paths.EngineDir(comp)
			if copyIfChanged(src, filepath.Join(target, "wintun.dll")) == nil {
				return filepath.Join(target, "wintun.dll")
			}
		}
	}
	return ""
}

// EngineViews — состояние движков для вкладки «О программе».
func (m *Manager) EngineViews() []model.EngineView {
	views := []model.EngineView{
		{
			Component: "awg", Title: "AmneziaWG",
			Ready: true, Version: BundledAWGVersion, Path: "встроен в Krilvox", Managed: false,
			Note: "Встроенный Go-движок AmneziaWG 3.1 (amneziawg-go): внешние tunnel.dll и службы не нужны.",
		},
		{
			Component: "wg", Title: "WireGuard",
			Ready: true, Version: BundledAWGVersion, Path: "встроен в Krilvox", Managed: false,
			Note: "Конфигурации WireGuard запускаются тем же встроенным движком (совместимый протокол).",
		},
		{
			Component: "xray", Title: "Xray", Ready: true, Version: xraycore.Version(),
			Path: "встроен в Krilvox", Managed: false,
			Note: "Xray-core встроен в Krilvox как Go-модуль: внешний xray.exe не нужен, TUN (Wintun) и локальный SOCKS5 на 127.0.0.1.",
		},
	}
	torBin := torproxy.FindBinary(m.Paths)
	torReady := torBin != ""
	torPath := "встроен в Krilvox"
	if torReady {
		torPath = torBin
	}
	views = append(views, model.EngineView{
		Component: "tor", Title: "Tor", Ready: torReady, Version: torproxy.BundleVersion,
		Path: torPath, Managed: false,
		Note: "Встроенный Tor: локальный SOCKS5 127.0.0.1:19050 (или следующий свободный порт) запускается автоматически при VPN с полным покрытием сети и работает только через VPN.",
	})
	return views
}
