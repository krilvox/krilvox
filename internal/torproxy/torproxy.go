// Package torproxy запускает встроенный Tor и поднимает локальный SOCKS5-прокси.
// Tor стартует только при активном VPN с полным покрытием сети; весь его
// трафик идёт через VPN-интерфейс, а физические адаптеры блокируются
// правилами Windows Firewall для tor.exe.
package torproxy

import (
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"krilvox/internal/store"
)

const (
	// BundleVersion — версия Tor Expert Bundle, встроенного в релизную сборку.
	BundleVersion = "16.0"
	// DefaultPort — базовый порт локального SOCKS5-прокси Tor. Стандартный
	// 9050 часто занят другим Tor-клиентом, поэтому используется отдельный
	// диапазон; если порт занят, берётся следующий свободный.
	DefaultPort = 19050
	// PortRange — сколько портов подряд проверять начиная с DefaultPort.
	PortRange = 20
	// ListenAddr — адрес SOCKS5 по умолчанию.
	ListenAddr = "127.0.0.1:19050"
)

// ListenAddr возвращает локальный SOCKS5-адрес Tor.
func (m *Manager) ListenAddr() string {
	if strings.TrimSpace(m.Addr) != "" {
		return m.Addr
	}
	return ListenAddr
}

// resolveAddr выбирает свободный локальный адрес для SOCKS5: явно заданный
// Addr, либо первый свободный порт из диапазона DefaultPort..DefaultPort+PortRange.
func (m *Manager) resolveAddr() (string, error) {
	if custom := strings.TrimSpace(m.Addr); custom != "" {
		ln, err := net.Listen("tcp", custom)
		if err != nil {
			return "", fmt.Errorf("адрес %s занят: %w", custom, err)
		}
		_ = ln.Close()
		return custom, nil
	}
	for port := DefaultPort; port < DefaultPort+PortRange; port++ {
		addr := fmt.Sprintf("127.0.0.1:%d", port)
		ln, err := net.Listen("tcp", addr)
		if err != nil {
			continue
		}
		_ = ln.Close()
		return addr, nil
	}
	return "", fmt.Errorf("нет свободного порта для Tor (%d–%d)", DefaultPort, DefaultPort+PortRange-1)
}

// Manager управляет единственным процессом Tor.
type Manager struct {
	paths store.AppPaths
	// Addr — локальный SOCKS5-адрес; пусто — ListenAddr.
	Addr string

	mu     sync.Mutex
	proc   *process
	addr   string
	errMsg string
}

func New(paths store.AppPaths) *Manager { return &Manager{paths: paths} }

// BinaryName возвращает имя исполняемого файла Tor для текущей ОС.
func BinaryName() string {
	if runtime.GOOS == "windows" {
		return "tor.exe"
	}
	return "tor"
}

// FindBinary ищет tor.exe в каталогах движка (встроенный извлекается туда при
// старте приложения).
func FindBinary(paths store.AppPaths) string {
	for _, dir := range paths.EngineSearchDirs("tor") {
		if strings.HasPrefix(dir, `\\`) {
			continue
		}
		p := filepath.Join(dir, BinaryName())
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
	}
	return ""
}

func fileExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}

// Start запускает Tor с локальным SOCKS5 на ListenAddr. Если Tor уже запущен,
// повторный вызов ничего не делает.
func (m *Manager) Start() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.proc != nil && m.proc.alive() {
		return nil
	}
	if m.proc != nil {
		m.proc.terminate()
		m.proc = nil
	}
	m.addr = ""
	bin := FindBinary(m.paths)
	if bin == "" {
		err := fmt.Errorf("встроенный %s не найден", BinaryName())
		m.errMsg = err.Error()
		return err
	}
	addr, err := m.resolveAddr()
	if err != nil {
		m.errMsg = err.Error()
		return err
	}
	dataDir := filepath.Join(m.paths.StateDir(), "tor")
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		err = fmt.Errorf("каталог данных Tor: %w", err)
		m.errMsg = err.Error()
		return err
	}
	if err := os.MkdirAll(m.paths.LogsDir(), 0o755); err != nil {
		err = fmt.Errorf("каталог журналов: %w", err)
		m.errMsg = err.Error()
		return err
	}
	logPath := filepath.Join(m.paths.LogsDir(), "tor.log")
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
	if err != nil {
		err = fmt.Errorf("журнал Tor: %w", err)
		m.errMsg = err.Error()
		return err
	}
	cmd := exec.Command(bin, buildArgs(bin, dataDir, addr)...)
	cmd.Dir = dataDir
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	applyProcAttrs(cmd)
	if err := cmd.Start(); err != nil {
		_ = logFile.Close()
		err = fmt.Errorf("запуск Tor: %w", err)
		m.errMsg = err.Error()
		return err
	}
	proc := newProcess(cmd, logFile)
	m.proc = proc
	m.addr = addr
	m.errMsg = ""
	go func() {
		waitErr := cmd.Wait()
		proc.markDone(waitErr)
		_ = logFile.Close()
		m.mu.Lock()
		if m.proc == proc {
			m.proc = nil
			m.addr = ""
			if waitErr != nil {
				m.errMsg = "Tor остановился" + tail(logPath)
			}
		}
		m.mu.Unlock()
	}()
	// Tor открывает SOCKS-порт сразу после старта, ещё до построения цепочек.
	deadline := time.Now().Add(12 * time.Second)
	for {
		if !proc.alive() {
			m.proc = nil
			m.addr = ""
			err := fmt.Errorf("Tor не запустился%s", tail(logPath))
			m.errMsg = err.Error()
			return err
		}
		conn, derr := net.DialTimeout("tcp", addr, 300*time.Millisecond)
		if derr == nil {
			_ = conn.Close()
			return nil
		}
		if time.Now().After(deadline) {
			proc.terminate()
			m.proc = nil
			m.addr = ""
			err := fmt.Errorf("Tor не открыл SOCKS5 на %s", addr)
			m.errMsg = err.Error()
			return err
		}
		time.Sleep(150 * time.Millisecond)
	}
}

// Stop останавливает Tor и очищает состояние.
func (m *Manager) Stop() {
	m.mu.Lock()
	proc := m.proc
	m.proc = nil
	m.addr = ""
	m.errMsg = ""
	m.mu.Unlock()
	if proc != nil {
		proc.terminate()
		proc.wait(3 * time.Second)
	}
}

// ClearError сбрасывает последнюю ошибку запуска.
func (m *Manager) ClearError() {
	m.mu.Lock()
	m.errMsg = ""
	m.mu.Unlock()
}

// Status возвращает активность, адрес SOCKS5 и последнюю ошибку.
func (m *Manager) Status() (active bool, addr string, errMsg string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.proc != nil && m.proc.alive(), m.addr, m.errMsg
}

func buildArgs(bin, dataDir, addr string) []string {
	args := []string{
		"--SocksPort", addr,
		"--DataDirectory", dataDir,
		"--ClientOnly", "1",
		"--AvoidDiskWrites", "1",
		"--RunAsDaemon", "0",
		"--Log", "notice stdout",
	}
	geoDir := filepath.Dir(bin)
	if geoip := filepath.Join(geoDir, "geoip"); fileExists(geoip) {
		args = append(args, "--GeoIPFile", geoip)
	}
	if geoip6 := filepath.Join(geoDir, "geoip6"); fileExists(geoip6) {
		args = append(args, "--GeoIPv6File", geoip6)
	}
	return args
}

func tail(logPath string) string {
	data, err := os.ReadFile(logPath)
	if err != nil || len(data) == 0 {
		return ""
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) > 3 {
		lines = lines[len(lines)-3:]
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
