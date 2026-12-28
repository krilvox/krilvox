// Package engine управляет туннелями: встроенный Go-движок AmneziaWG/WireGuard
// (amneziawg-go) как служба Windows и внешний процесс Xray-core.
package engine

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"krilvox/internal/model"
	"krilvox/internal/store"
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
}

type Manager struct {
	Paths   store.AppPaths
	XrayExe string
	XrayDir string

	svcHostVer string
}

func NewManager(paths store.AppPaths) *Manager {
	m := &Manager{Paths: paths}
	m.discover()
	return m
}

func (m *Manager) Refresh() { m.discover() }

func (m *Manager) discover() {
	m.XrayExe = ""
	m.XrayDir = ""
	for _, dir := range m.Paths.EngineSearchDirs("xray") {
		exe := filepath.Join(dir, "xray.exe")
		if fileExists(exe) {
			dir = stageRemoteEngine(m.Paths, "xray", dir,
				[]string{"xray.exe", "wintun.dll"},
				[]string{"geoip.dat", "geosite.dat", "VERSION", "LICENSE", "LICENSE-Wintun"})
			m.XrayExe = filepath.Join(dir, "xray.exe")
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

// EnsureXrayWintun кладёт wintun.dll рядом с xray.exe (Xray загружает его из своего каталога).
func (m *Manager) EnsureXrayWintun() error {
	if m.XrayDir == "" {
		return fmt.Errorf("xray.exe не найден: положите движок Xray в engines\\xray")
	}
	dst := filepath.Join(m.XrayDir, "wintun.dll")
	if fileExists(dst) {
		return nil
	}
	src := m.EnsureWintunFiles()
	if src == "" {
		return fmt.Errorf("wintun.dll не найден: положите его в engines\\xray (или в engines\\awg)")
	}
	return copyIfChanged(src, dst)
}

func (m *Manager) xrayVersion() string {
	if m.XrayDir == "" {
		return ""
	}
	data, err := os.ReadFile(filepath.Join(m.XrayDir, "VERSION"))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}

// EngineViews — состояние движков для окна «Движки и обновления».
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
	}
	xv := model.EngineView{Component: "xray", Title: "Xray", Version: m.xrayVersion()}
	if m.XrayExe != "" {
		xv.Ready = true
		xv.Path = m.XrayExe
		xv.Note = "Xray-core с нативным TUN (Wintun): системный трафик идёт в TUN, плюс локальный SOCKS5 на 127.0.0.1."
	} else {
		xv.Note = "Не найден. Нужны xray.exe + wintun.dll в engines\\xray (подписки работают только с ним)."
	}
	views = append(views, xv)
	return views
}
