//go:build windows

package engine

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"hash"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"

	"krilvox/internal/model"
	"krilvox/internal/platform"
)

func tailSuffix(logPath string) string {
	data, err := os.ReadFile(logPath)
	if err != nil || len(data) == 0 {
		return ""
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) > 4 {
		lines = lines[len(lines)-4:]
	}
	var out []string
	for _, l := range lines {
		l = strings.TrimSpace(l)
		if l != "" {
			out = append(out, l)
		}
	}
	if len(out) == 0 {
		return ""
	}
	return ": " + strings.Join(out, " | ")
}

func hashFile(h hash.Hash, path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = io.Copy(h, f)
	return err
}

// serviceHostVersion — короткий хэш содержимого exe и wintun.dll. Службы
// запускаются из отдельного каталога service\<хэш>, поэтому обновление
// Krilvox не пытается перезаписать exe, занятый работающей службой.
func (m *Manager) serviceHostVersion(self, wintun string) string {
	h := sha256.New()
	_, _ = io.WriteString(h, BundledAWGVersion+"|")
	_ = hashFile(h, self)
	_ = hashFile(h, wintun)
	return hex.EncodeToString(h.Sum(nil))[:16]
}

func copyFileAtomic(src, dst string) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp := dst + ".tmp"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, dst); err != nil {
		_ = os.Remove(tmp)
		if fileExists(dst) && fileSize(dst) == fileSize(src) {
			return nil
		}
		return err
	}
	return nil
}

func (m *Manager) prepareServiceHost() (string, error) {
	self, err := os.Executable()
	if err != nil {
		return "", err
	}
	wintun := m.EnsureWintunFiles()
	if wintun == "" {
		return "", fmt.Errorf("wintun.dll не найден: положите его в engines\\awg или engines\\xray")
	}
	root := m.Paths.ServiceDir()
	ver := m.svcHostVer
	if ver == "" {
		ver = m.serviceHostVersion(self, wintun)
		m.svcHostVer = ver
	}
	dir := filepath.Join(root, ver)
	target := filepath.Join(dir, "Krilvox.exe")
	dstWintun := filepath.Join(dir, "wintun.dll")
	needExe := !fileExists(target) || fileSize(target) != fileSize(self)
	needDll := !fileExists(dstWintun) || fileSize(dstWintun) != fileSize(wintun)
	if needExe || needDll {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return "", fmt.Errorf("не создаётся каталог службы: %w", err)
		}
		if needExe {
			if err := copyFileAtomic(self, target); err != nil {
				// Каталог с тем же хэшем занят (запущенная служба) — уходим в уникальный.
				dir = filepath.Join(root, fmt.Sprintf("%s-%d", ver, time.Now().UnixNano()))
				target = filepath.Join(dir, "Krilvox.exe")
				dstWintun = filepath.Join(dir, "wintun.dll")
				if err2 := copyFileAtomic(self, target); err2 != nil {
					return "", fmt.Errorf("не удалось скопировать Krilvox.exe для службы: %w", err2)
				}
				needDll = true
			}
		}
		if needDll {
			if err := copyFileAtomic(wintun, dstWintun); err != nil {
				return "", fmt.Errorf("не удалось скопировать wintun.dll для службы: %w", err)
			}
		}
	}
	m.cleanupServiceDirs(root, filepath.Base(dir))
	return target, nil
}

// cleanupServiceDirs удаляет каталоги старых версий службы и файлы прежней
// раскладки; занятые работающими службами каталоги остаются (ошибка игнорируется).
func (m *Manager) cleanupServiceDirs(root, current string) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return
	}
	for _, e := range entries {
		if e.Name() == current {
			continue
		}
		if e.IsDir() {
			_ = os.RemoveAll(filepath.Join(root, e.Name()))
		} else if strings.HasSuffix(e.Name(), ".tmp") || e.Name() == "Krilvox.exe" || e.Name() == "TunnelDeck.exe" || e.Name() == "wintun.dll" {
			_ = os.Remove(filepath.Join(root, e.Name()))
		}
	}
}

// StartTunnel запускает AmneziaWG/WireGuard как службу SCM (встроенный Go-движок)
// или Xray как дочерний процесс.
func (m *Manager) StartTunnel(kind model.EngineKind, tunnelName, configPath string) (*Handle, error) {
	if kind == model.EngineXray {
		return m.startXray(configPath)
	}
	logPath := filepath.Join(m.Paths.LogsDir(), "tunnel-"+tunnelName+".log")
	_ = os.MkdirAll(m.Paths.LogsDir(), 0o755)
	_ = os.Remove(logPath)
	// Сначала останавливаем прежнюю службу с этим именем (могла остаться от
	// прошлого запуска и держать файлы), затем готовим хост-копию.
	_ = stopService(tunnelName, 6*time.Second)
	host, err := m.prepareServiceHost()
	if err != nil {
		return nil, err
	}

	conn, err := mgr.Connect()
	if err != nil {
		return nil, fmt.Errorf("OpenSCManager: %w (нужны права администратора)", err)
	}
	defer conn.Disconnect()
	s, err := conn.CreateService(
		tunnelName, host,
		mgr.Config{
			DisplayName: "Krilvox: " + tunnelName,
			Description: "Krilvox AmneziaWG/WireGuard tunnel",
			StartType:   mgr.StartManual,
			// Службе нужен собственный SID: WFP-правила движка (firewall.EnableFirewall)
			// привязываются к группе SERVICE SID из токена службы.
			SidType: windows.SERVICE_SID_TYPE_UNRESTRICTED,
		},
		"--tunnel-service", configPath, tunnelName, logPath,
	)
	if err != nil {
		return nil, fmt.Errorf("CreateService(%s): %w", tunnelName, err)
	}
	defer s.Close()
	if err := s.Start(); err != nil {
		_ = s.Delete()
		return nil, fmt.Errorf("StartService(%s): %w%s", tunnelName, err, tailSuffix(logPath))
	}
	deadline := time.Now().Add(20 * time.Second)
	for {
		st, qerr := s.Query()
		if qerr == nil {
			if st.State == svc.Running {
				return &Handle{Kind: kind, TunnelName: tunnelName, ServiceName: tunnelName}, nil
			}
			if st.State == svc.Stopped {
				_, _ = s.Control(svc.Stop)
				_ = s.Delete()
				return nil, fmt.Errorf("служба %s остановилась при запуске%s", tunnelName, tailSuffix(logPath))
			}
		}
		if time.Now().After(deadline) {
			_, _ = s.Control(svc.Stop)
			_ = s.Delete()
			return nil, fmt.Errorf("служба %s не перешла в RUNNING за 20 с%s", tunnelName, tailSuffix(logPath))
		}
		time.Sleep(150 * time.Millisecond)
	}
}

func stopService(name string, wait time.Duration) error {
	conn, err := mgr.Connect()
	if err != nil {
		return err
	}
	defer conn.Disconnect()
	s, err := conn.OpenService(name)
	if err != nil {
		return nil
	}
	if st, qerr := s.Query(); qerr == nil && st.State != svc.Stopped {
		_, _ = s.Control(svc.Stop)
	}
	deadline := time.Now().Add(wait)
	for time.Now().Before(deadline) {
		if st, qerr := s.Query(); qerr != nil || st.State == svc.Stopped {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	_ = s.Delete()
	s.Close()
	deadline = time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		if probe, err := conn.OpenService(name); err != nil {
			return nil
		} else {
			probe.Close()
		}
		time.Sleep(150 * time.Millisecond)
	}
	return fmt.Errorf("служба %s не удалена (marked for delete)", name)
}

func (m *Manager) startXray(configPath string) (*Handle, error) {
	if m.XrayExe == "" {
		return nil, fmt.Errorf("xray.exe не найден: положите движок Xray в engines\\xray")
	}
	if err := m.EnsureXrayWintun(); err != nil {
		return nil, err
	}
	cmd := exec.Command(m.XrayExe, "run", "-c", configPath)
	cmd.Dir = m.XrayDir
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("не запускается xray.exe: %w", err)
	}
	h := &Handle{Kind: model.EngineXray, Pid: cmd.Process.Pid, proc: cmd}
	// Job Object с KILL_ON_JOB_CLOSE: при любом завершении Krilvox (включая
	// аварийное) xray будет остановлен, а его TUN-интерфейс освобождён.
	if job, jerr := newKillOnCloseJob(); jerr == nil {
		if assignToJob(job, h.Pid) == nil {
			h.job = job
		} else {
			_ = windows.CloseHandle(job)
		}
	}
	go func() { _ = cmd.Wait() }()
	return h, nil
}

func newKillOnCloseJob() (windows.Handle, error) {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return 0, err
	}
	info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	_, err = windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info)))
	if err != nil {
		_ = windows.CloseHandle(job)
		return 0, err
	}
	return job, nil
}

func assignToJob(job windows.Handle, pid int) error {
	h, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(pid))
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)
	return windows.AssignProcessToJobObject(job, h)
}

func processAlive(pid int) bool {
	const processQueryLimited = 0x1000
	h, err := windows.OpenProcess(processQueryLimited, false, uint32(pid))
	if err != nil {
		return false
	}
	defer windows.CloseHandle(h)
	var code uint32
	if err := windows.GetExitCodeProcess(h, &code); err != nil {
		return false
	}
	const stillActive = 259
	return code == stillActive
}

func killPid(pid int) error {
	const processTerminate = 0x0001
	h, err := windows.OpenProcess(processTerminate, false, uint32(pid))
	if err != nil {
		return nil
	}
	defer windows.CloseHandle(h)
	_ = windows.TerminateProcess(h, 1)
	time.Sleep(150 * time.Millisecond)
	return nil
}

func (m *Manager) StopTunnel(h *Handle) error {
	if h == nil {
		return nil
	}
	if h.Kind == model.EngineXray {
		err := killPid(h.Pid)
		if job, ok := h.job.(windows.Handle); ok && job != 0 {
			_ = windows.CloseHandle(job)
			h.job = nil
		}
		return err
	}
	return stopService(h.ServiceName, 10*time.Second)
}

// CleanupOrphans убирает всё, что могло остаться от прошлого запуска или
// аварийного завершения: службы kr-* (и td-* прежнего имени TunnelDeck),
// зависшие xray.exe из каталога движков и сетевые интерфейсы kr-*/krx*
// (а также td-*/tdx*). Используется при старте и при выходе.
func (m *Manager) CleanupOrphans() {
	if conn, err := mgr.Connect(); err == nil {
		if names, err := conn.ListServices(); err == nil {
			for _, name := range names {
				lower := strings.ToLower(name)
				if strings.HasPrefix(lower, "kr-") || strings.HasPrefix(lower, "td-") {
					_ = stopService(name, 5*time.Second)
				}
			}
		}
		conn.Disconnect()
	}
	if m.XrayDir != "" {
		platform.KillOrphanXray(m.XrayDir)
	}
	// Дать Windows снять Wintun-устройства остановленных служб и процессов.
	time.Sleep(250 * time.Millisecond)
	_ = platform.RemoveTunnelAdapters()
}

func (m *Manager) Alive(h *Handle) bool {
	if h == nil {
		return false
	}
	if h.Kind == model.EngineXray {
		return processAlive(h.Pid)
	}
	conn, err := mgr.Connect()
	if err != nil {
		return false
	}
	defer conn.Disconnect()
	s, err := conn.OpenService(h.ServiceName)
	if err != nil {
		return false
	}
	defer s.Close()
	st, err := s.Query()
	if err != nil {
		return false
	}
	return st.State != svc.Stopped
}
