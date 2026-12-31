// Package torproxy — встроенный Tor-клиент на чистом Go (github.com/cvsouth/tor-go).
// Поднимает локальный SOCKS5-прокси внутри Krilvox без внешних tor.exe.
// Запускается только по запросу пользователя и только при VPN с полным
// покрытием сети: трафик Tor идёт через VPN-интерфейс по таблице маршрутов.
package torproxy

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/cvsouth/tor-go/circpool"
	"github.com/cvsouth/tor-go/circuit"
	"github.com/cvsouth/tor-go/descriptor"
	"github.com/cvsouth/tor-go/directory"
	"github.com/cvsouth/tor-go/link"
	"github.com/cvsouth/tor-go/pathselect"
	"github.com/cvsouth/tor-go/socks"
)

const (
	// LibraryVersion — версия встроенной Go-библиотеки Tor.
	LibraryVersion = "v0.1.185"
	// DefaultPort — базовый порт локального SOCKS5-прокси Tor. Стандартный
	// 9050 часто занят другим Tor-клиентом, поэтому используется отдельный
	// диапазон; если порт занят, берётся следующий свободный.
	DefaultPort = 19050
	// PortRange — сколько портов подряд проверять начиная с DefaultPort.
	PortRange = 20
	// ListenAddr — адрес SOCKS5 по умолчанию.
	ListenAddr = "127.0.0.1:19050"
)

// Manager управляет встроенным Tor-клиентом.
type Manager struct {
	paths AppPaths
	// Addr — локальный SOCKS5-адрес; пусто — автоподбор из диапазона.
	Addr string

	mu     sync.Mutex
	run    *torRun
	addr   string
	ready  bool
	errMsg string

	relayRoute func(ip string) error

	logMu sync.Mutex
	log   *os.File
}

// CircuitHop — узел цепочки Tor.
type CircuitHop struct {
	Name string `json:"name"`
	IP   string `json:"ip"`
}

// Circuit — построенная цепочка guard → middle → exit.
type Circuit struct {
	ID   int          `json:"id"`
	Hops []CircuitHop `json:"hops"`
}

// AppPaths — минимальный набор путей, нужный Tor (журнал, состояние).
type AppPaths interface {
	StateDir() string
	LogsDir() string
}

func New(paths AppPaths) *Manager { return &Manager{paths: paths} }

// SetRelayRoute задаёт колбэк, который обязан направить трафик к IP-адресу
// relay (guard или directory authority) через VPN-интерфейс. Он вызывается до
// каждого подключения Tor, чтобы цепочки не зациклились при прозрачном
// маршруте всего трафика через Tor.
func (m *Manager) SetRelayRoute(fn func(ip string) error) {
	m.mu.Lock()
	m.relayRoute = fn
	m.mu.Unlock()
}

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

// Start запускает встроенный Tor: открывает SOCKS5-порт и в фоне загружает
// консенсус и строит цепочки. Повторный вызов при уже запущенном Tor ничего
// не делает.
func (m *Manager) Start() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.run != nil {
		return nil
	}
	addr, err := m.resolveAddr()
	if err != nil {
		m.errMsg = err.Error()
		return err
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		err = fmt.Errorf("адрес %s занят: %w", addr, err)
		m.errMsg = err.Error()
		return err
	}
	stateDir := filepath.Join(m.paths.StateDir(), "tor-go")
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		_ = ln.Close()
		err = fmt.Errorf("каталог состояния Tor: %w", err)
		m.errMsg = err.Error()
		return err
	}
	_ = os.MkdirAll(m.paths.LogsDir(), 0o755)
	m.setupLogger(filepath.Join(m.paths.LogsDir(), "tor.log"))
	// m.mu уже удерживается в Start, поэтому читаем поле напрямую: повторный
	// захват того же мьютекса приводил к вечному зависанию цикла супервизора.
	r := &torRun{cancel: make(chan struct{}), done: make(chan struct{}), listener: ln, stateDir: stateDir, relayRoute: m.relayRoute}
	m.run = r
	m.addr = addr
	m.ready = false
	m.errMsg = ""
	go r.main(m)
	return nil
}

// Stop останавливает встроенный Tor и освобождает SOCKS5-порт.
func (m *Manager) Stop() {
	m.mu.Lock()
	r := m.run
	m.run = nil
	m.addr = ""
	m.ready = false
	m.errMsg = ""
	m.mu.Unlock()
	if r != nil {
		r.shutdown()
	}
}

// Circuits возвращает список построенных цепочек Tor.
func (m *Manager) Circuits() []Circuit {
	m.mu.Lock()
	r := m.run
	m.mu.Unlock()
	if r == nil {
		return nil
	}
	r.mu.Lock()
	b := r.builder
	r.mu.Unlock()
	if b == nil {
		return nil
	}
	return b.circuits()
}

// Refresh перезапускает Tor с тем же адресом и кэшем консенсуса, чтобы
// построить новые цепочки. Гарды сохраняются в каталоге состояния.
func (m *Manager) Refresh() error {
	addr := m.Addr
	if addr == "" {
		m.mu.Lock()
		addr = m.addr
		m.mu.Unlock()
	}
	m.Stop()
	if addr != "" {
		m.Addr = addr
	}
	return m.Start()
}

// ClearError сбрасывает последнюю ошибку запуска.
func (m *Manager) ClearError() {
	m.mu.Lock()
	m.errMsg = ""
	m.mu.Unlock()
}

// Status возвращает активность, готовность (консенсус загружен и прокси
// обслуживает соединения), адрес SOCKS5 и последнюю ошибку.
func (m *Manager) Status() (active bool, ready bool, addr string, errMsg string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.run != nil, m.ready && m.run != nil, m.addr, m.errMsg
}

func (m *Manager) setupLogger(path string) {
	m.logMu.Lock()
	defer m.logMu.Unlock()
	if m.log != nil {
		return
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	m.log = f
	slog.SetDefault(slog.New(slog.NewTextHandler(f, &slog.HandlerOptions{Level: slog.LevelInfo})))
}

type torRun struct {
	cancel     chan struct{}
	done       chan struct{}
	stateDir   string
	relayRoute func(ip string) error

	mu       sync.Mutex
	listener net.Listener
	proxy    *socks.Server
	pool     *circpool.Pool
	builder  *builder
	closed   bool
	once     sync.Once
}

func (r *torRun) shutdown() {
	r.once.Do(func() {
		close(r.cancel)
		// Слушатель закрываем синхронно, чтобы порт освободился сразу после
		// Stop. Закрытие SOCKS-сервера и пула цепочек может ждать сетевые
		// операции (Destroy цепочек, дозвон до guard), поэтому уводим его в фон.
		r.mu.Lock()
		ln := r.listener
		r.listener = nil
		r.mu.Unlock()
		if ln != nil {
			_ = ln.Close()
		}
		go r.closeResources()
	})
}

func (r *torRun) closeResources() {
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return
	}
	r.closed = true
	ln := r.listener
	r.listener = nil
	proxy := r.proxy
	r.proxy = nil
	pool := r.pool
	r.pool = nil
	r.mu.Unlock()
	if ln != nil {
		_ = ln.Close()
	}
	if proxy != nil {
		_ = proxy.Close()
	}
	if pool != nil {
		pool.Close()
	}
}

func (r *torRun) closedCh() <-chan struct{} {
	return r.cancel
}

// main загружает консенсус, поднимает пул цепочек и обслуживает SOCKS5, пока
// менеджер не остановит Tor.
func (r *torRun) main(m *Manager) {
	defer close(r.done)
	defer r.closeResources()
	cache := &directory.Cache{Dir: r.stateDir}
	b := &builder{guards: pathselect.Guards{Dir: r.stateDir}, relayRoute: r.relayRoute}
	b.guards.Dir = r.stateDir
	r.mu.Lock()
	r.builder = b
	r.mu.Unlock()
	b.links.OnSilent = func(relay link.Relay, opened time.Time) { b.guards.Silent(relay.Identity, relay.Addr, opened) }
	consensus, err := loadConsensus(cache, r.cancel, r.relayRoute)
	if err != nil {
		if r.stopped() {
			return
		}
		m.fail(r, fmt.Errorf("загрузка консенсуса Tor: %w", err))
		return
	}
	b.setConsensus(consensus)
	pool := circpool.NewPool(b, circpool.PoolConfig{})
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		pool.Close()
		return
	}
	r.pool = pool
	r.mu.Unlock()
	proxy := &socks.Server{Assigner: circpool.NewAssigner(pool)}
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		_ = proxy.Close()
		return
	}
	r.proxy = proxy
	ln := r.listener
	if r.closed || ln == nil {
		r.mu.Unlock()
		_ = proxy.Close()
		return
	}
	r.mu.Unlock()
	go func() { _ = proxy.Serve(ln) }()
	m.markReady(r)
	if !r.stopped() {
		go r.refreshLoop(m, cache, b)
	}
	<-r.cancel
	r.closeResources()
}

func (m *Manager) markReady(r *torRun) {
	m.mu.Lock()
	if m.run == r {
		m.ready = true
		m.errMsg = ""
	}
	m.mu.Unlock()
}

func (m *Manager) fail(r *torRun, err error) {
	m.mu.Lock()
	if m.run == r {
		m.run = nil
		m.addr = ""
		m.ready = false
		m.errMsg = err.Error()
	}
	m.mu.Unlock()
	r.closeResources()
}

func (r *torRun) stopped() bool {
	select {
	case <-r.cancel:
		return true
	default:
		return false
	}
}

// refreshLoop периодически обновляет консенсус (он действителен около 3 часов).
func (r *torRun) refreshLoop(m *Manager, cache *directory.Cache, b *builder) {
	ticker := time.NewTicker(25 * time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-r.cancel:
			return
		case <-ticker.C:
		}
		if c, err := loadConsensus(cache, r.cancel, r.relayRoute); err == nil {
			b.setConsensus(c)
		} else if !r.stopped() {
			slog.Warn("не удалось обновить консенсус Tor", "err", err)
		}
	}
}

// builder строит цепочки для пула SOCKS5.
type builder struct {
	mu         sync.RWMutex
	consensus  *directory.Consensus
	guards     pathselect.Guards
	links      link.Links
	relayRoute func(ip string) error

	cmu    sync.Mutex
	nextID int
	active map[*circuit.Circuit]Circuit
}

func (b *builder) currentConsensus() *directory.Consensus {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return b.consensus
}

func (b *builder) setConsensus(c *directory.Consensus) {
	b.mu.Lock()
	b.consensus = c
	b.mu.Unlock()
	b.links.SetParams(c.Params)
}

func (b *builder) HasExit(port uint16) bool {
	c := b.currentConsensus()
	if c == nil {
		return false
	}
	if port == 0 {
		_, err := pathselect.SelectExit(c)
		return err == nil
	}
	_, err := pathselect.SelectExitForPort(c, port)
	return err == nil
}

func (b *builder) Build() (*circuit.Circuit, io.Closer, error) {
	circ, closer, _, err := b.BuildExit(0)
	return circ, closer, err
}

func (b *builder) BuildExit(port uint16) (*circuit.Circuit, io.Closer, func(uint16) bool, error) {
	c := b.currentConsensus()
	if c == nil {
		return nil, nil, nil, errors.New("консенсус Tor ещё не загружен")
	}
	guard, err := b.guards.Select(c, nil)
	if err != nil {
		return nil, nil, nil, err
	}
	var exit *directory.Relay
	if port == 0 {
		exit, err = pathselect.SelectExit(c, guard.Relay)
	} else {
		exit, err = pathselect.SelectExitForPort(c, port, guard.Relay)
	}
	if err != nil {
		return nil, nil, nil, err
	}
	middle, err := pathselect.SelectMiddle(c, guard.Relay, exit)
	if err != nil {
		return nil, nil, nil, err
	}
	circ, share, err := b.connect(guard)
	if err != nil {
		return nil, nil, nil, err
	}
	closer := closerFunc(func() error {
		b.unregister(circ)
		defer share.Release()
		return circ.Destroy()
	})
	if !b.guards.Succeeded(guard) {
		return nil, nil, nil, errors.Join(errors.New("a better guard may work again"), closer.Close())
	}
	circ.ExtendByEd25519ID = c.ExtendByEd25519ID()
	circ.ExitAllowsIPv6 = exit.AllowsIPv6Port
	for _, relay := range []*directory.Relay{middle, exit} {
		if err := circ.Extend(relayInfo(relay), nil); err != nil {
			return nil, nil, nil, errors.Join(err, closer.Close())
		}
	}
	circ.StartReadLoop()
	b.register(circ, []*directory.Relay{guard.Relay, middle, exit})
	allows := func(other uint16) bool {
		return port != 0 && other == port || pathselect.SuitsPort(exit, other)
	}
	return circ, closer, allows, nil
}

func (b *builder) connect(guard *pathselect.FirstHop) (*circuit.Circuit, *link.Share, error) {
	began := time.Now()
	if b.relayRoute != nil {
		if err := b.relayRoute(guard.Addr.Addr().String()); err != nil {
			return nil, nil, fmt.Errorf("маршрут к guard %s через VPN: %w", guard.Addr.Addr(), err)
		}
	}
	share, err := b.links.Get(link.Relay{
		Addr:      guard.Addr.String(),
		Identity:  guard.Identity,
		Ed25519ID: guard.Ed25519ID,
	}, nil)
	if err != nil {
		b.guards.Failed(guard, began)
		return nil, nil, err
	}
	circ, err := circuit.Create(share.Link, relayInfo(guard.Relay), nil)
	if err != nil {
		if share.CreateFailed() {
			b.guards.Failed(guard, began)
		}
		share.Release()
		return nil, nil, err
	}
	share.Created()
	return circ, share, nil
}

func (b *builder) register(c *circuit.Circuit, relays []*directory.Relay) {
	hops := make([]CircuitHop, 0, len(relays))
	for _, rel := range relays {
		if rel == nil {
			continue
		}
		hops = append(hops, CircuitHop{Name: rel.Nickname, IP: rel.Address})
	}
	b.cmu.Lock()
	if b.active == nil {
		b.active = map[*circuit.Circuit]Circuit{}
	}
	b.nextID++
	b.active[c] = Circuit{ID: b.nextID, Hops: hops}
	b.cmu.Unlock()
}

func (b *builder) unregister(c *circuit.Circuit) {
	b.cmu.Lock()
	delete(b.active, c)
	b.cmu.Unlock()
}

func (b *builder) circuits() []Circuit {
	b.cmu.Lock()
	out := make([]Circuit, 0, len(b.active))
	for _, c := range b.active {
		out = append(out, c)
	}
	b.cmu.Unlock()
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func relayInfo(relay *directory.Relay) *descriptor.RelayInfo {
	return &descriptor.RelayInfo{
		NodeID:       relay.Identity,
		NtorOnionKey: relay.NtorOnionKey,
		Address:      relay.Address,
		ORPort:       relay.ORPort,
		Ed25519ID:    relay.Ed25519ID,
	}
}

type closerFunc func() error

func (f closerFunc) Close() error { return f() }

// loadConsensus возвращает проверенный свежий консенсус из кэша или загружает
// его с директорий Tor.
func loadConsensus(cache *directory.Cache, cancel <-chan struct{}, relayRoute func(string) error) (*directory.Consensus, error) {
	text, _ := cache.LoadConsensus()
	certs, _ := cache.LoadKeyCerts()
	if consensus, err := checkConsensus(text, certs); err == nil {
		cache.LoadMicrodescriptors(consensus.Relays)
		if directory.PathFraction(consensus) >= consensus.MinPathFraction() {
			return consensus, nil
		}
	}
	select {
	case <-cancel:
		return nil, errors.New("остановлено")
	default:
	}
	authority := directory.DirAuthorities[rand.N(len(directory.DirAuthorities))]
	if relayRoute != nil {
		if err := relayRoute(authority.Address); err != nil {
			return nil, fmt.Errorf("маршрут к directory authority %s через VPN: %w", authority.Address, err)
		}
	}
	circ, l, err := directory.BootstrapCircuit(&authority, false, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _, _ = circ.Destroy(), l.Close() }()
	if text, err = directory.FetchConsensus(circ); err != nil {
		return nil, err
	}
	if certs, err = directory.FetchKeyCerts(circ); err != nil {
		return nil, err
	}
	consensus, err := checkConsensus(text, certs)
	if err != nil {
		return nil, err
	}
	if err := directory.UpdateRelaysWithMicrodescriptors(circ, consensus.Relays); err != nil {
		return nil, err
	}
	if directory.PathFraction(consensus) < consensus.MinPathFraction() {
		return nil, errors.New("директории оставили слишком мало relay")
	}
	return consensus, errors.Join(
		cache.SaveConsensus(text, consensus.FreshUntil, consensus.ValidUntil),
		cache.SaveKeyCerts(certs),
		cache.SaveMicrodescriptors(consensus.Relays),
	)
}

func checkConsensus(text string, certs []directory.KeyCert) (*directory.Consensus, error) {
	if err := directory.ValidateSignatures(text, certs); err != nil {
		return nil, err
	}
	consensus, err := directory.ParseConsensus(text)
	if err != nil {
		return nil, err
	}
	return consensus, directory.ValidateFreshness(consensus)
}
