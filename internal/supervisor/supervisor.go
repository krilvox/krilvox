// Package supervisor — фоновый координатор туннелей: запуск движков, единый план
// маршрутов/DNS, kill switch, трафик, подписки и обновления.
package supervisor

import (
	"encoding/json"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"krilvox/internal/applog"
	"krilvox/internal/engine"
	"krilvox/internal/geoip"
	"krilvox/internal/model"
	"krilvox/internal/platform"
	"krilvox/internal/profiles"
	"krilvox/internal/routing"
	"krilvox/internal/store"
	"krilvox/internal/torproxy"
	"krilvox/internal/updater"
	"krilvox/internal/wgcfg"
	"krilvox/internal/xraycfg"
)

type Running struct {
	ProfileID   string
	Engine      model.EngineKind
	Handle      *engine.Handle
	Alias       string
	IfIndex     uint32
	ExpectedIPs []netip.Prefix
	SystemDNS   []string
	Endpoints   []netip.Addr
	SocksPort   int
	Slot        int
	TunnelName  string
	StartedAt   time.Time
}

type appliedRoute struct {
	Prefix  string
	IfIndex uint32
	NextHop string
}

type trafficPrev struct {
	Rx uint64
	Tx uint64
	At time.Time
}

type Supervisor struct {
	paths  store.AppPaths
	store  *store.Store
	engine *engine.Manager

	mu     sync.Mutex
	state  model.BackendState
	cached model.BackendState

	onUpdate func(model.BackendState)
	onQuit   func()
	cmds     chan func()
	stopCh   chan struct{}
	doneCh   chan struct{}

	profiles      []*profiles.Loaded
	subscriptions []store.SubscriptionMeta
	settings      store.Settings
	running       map[string]*Running
	plan          routing.RoutePlan
	connecting    map[string]bool
	disconnecting map[string]bool
	errors        map[string]string
	missingTicks  map[string]int
	hostRoutes    map[string][]netip.Prefix
	lastHostCheck time.Time

	latencies        map[string]int
	lastLatencyProbe time.Time
	wgProbes         map[string]*wgProbeState

	appliedTunnelRoutes []appliedRoute
	appliedBypassRoutes []appliedRoute
	appliedDNSIf        uint32

	killState           platform.KillSwitchState
	killError           string
	lastPhysicalAliases []string

	// Встроенный Tor: поднимается только при VPN с полным покрытием сети.
	tor               *torproxy.Manager
	torLastTry        time.Time
	torTunLastTry     time.Time
	torReadyLogged    bool
	torTun            *torTunState
	torTunError       string
	torTunBusy        bool
	torTunPendingSlot int
	torTunAbort       atomic.Bool
	torTunStartDone   chan struct{}
	torTunResults     chan torTunStartResult

	loopBeat       atomic.Int64
	lastHangDump   atomic.Int64
	torRelayOn     atomic.Bool
	torRelayMu     sync.Mutex
	torRelayRoutes map[string]appliedRoute

	lastSnapshot   platform.NetSnapshot
	snapshotLoaded bool

	routeRecoverAt      time.Time
	routeRecoverBackoff time.Duration

	logs     []model.LogEntry
	logSeq   uint64
	toastSeq uint64

	trafficPrev    map[string]trafficPrev
	trafficSpeed   map[string][2]float64
	trafficHistory map[string][][2]float64

	fetchingSubs map[string]bool
	hwid         string
	manifest     *updater.Manifest
	lastSubCheck time.Time
	lastTick     time.Time

	latestRelease *updater.AppRelease

	// connectedWant — профили, которые должны быть подключены (сохраняется
	// между запусками, чтобы после перезагрузки ПК восстановить VPN).
	connectedWant   map[string]bool
	restoreQueue    []string
	restoreAttempts map[string]int
	restoreAt       time.Time

	// Параллельный автозапуск WG/AWG-туннелей после старта.
	restoreResults       chan restoreStartResult
	restoreVerifyResults chan restoreVerifyResult
	restoreBatchActive   bool
	restoreVerifyActive  bool
	restoreStartPending  int
	restoreVerifyPending int
	restoreStartOK       map[string]*Running
	restoreBatchProfiles map[string]*profiles.Loaded
}

func New(paths store.AppPaths) *Supervisor {
	st := store.New(paths)
	s := &Supervisor{
		paths:                paths,
		store:                st,
		engine:               engine.NewManager(paths),
		tor:                  torproxy.New(paths),
		cmds:                 make(chan func(), 64),
		stopCh:               make(chan struct{}),
		doneCh:               make(chan struct{}),
		running:              map[string]*Running{},
		connecting:           map[string]bool{},
		disconnecting:        map[string]bool{},
		errors:               map[string]string{},
		missingTicks:         map[string]int{},
		hostRoutes:           map[string][]netip.Prefix{},
		latencies:            map[string]int{},
		wgProbes:             map[string]*wgProbeState{},
		trafficPrev:          map[string]trafficPrev{},
		trafficSpeed:         map[string][2]float64{},
		trafficHistory:       map[string][][2]float64{},
		fetchingSubs:         map[string]bool{},
		connectedWant:        map[string]bool{},
		restoreAttempts:      map[string]int{},
		restoreResults:       make(chan restoreStartResult, 32),
		restoreVerifyResults: make(chan restoreVerifyResult, 32),
		torTunResults:        make(chan torTunStartResult, 4),
	}
	s.initialize()
	return s
}

func (s *Supervisor) OnUpdate(fn func(model.BackendState)) { s.onUpdate = fn }

// SetOnQuit задаёт колбэк завершения приложения (для самообновления).
func (s *Supervisor) SetOnQuit(fn func()) { s.onQuit = fn }

// State возвращает последний опубликованный снимок состояния для UI.
// Сам s.state меняет только цикл супервизора, поэтому чтение идёт из кэша.
func (s *Supervisor) State() model.BackendState {
	s.mu.Lock()
	defer s.mu.Unlock()
	cp := s.cached
	cp.Profiles = append([]model.ProfileView(nil), s.cached.Profiles...)
	cp.Logs = append([]model.LogEntry(nil), s.cached.Logs...)
	cp.Subscriptions = append([]model.SubscriptionView(nil), s.cached.Subscriptions...)
	return cp
}

func cloneState(st model.BackendState) model.BackendState {
	cp := st
	cp.Profiles = append([]model.ProfileView(nil), st.Profiles...)
	cp.Logs = append([]model.LogEntry(nil), st.Logs...)
	cp.Subscriptions = append([]model.SubscriptionView(nil), st.Subscriptions...)
	if st.Toast != nil {
		t := *st.Toast
		cp.Toast = &t
	}
	return cp
}

func (s *Supervisor) publish() {
	cp := cloneState(s.state)
	s.mu.Lock()
	s.cached = cp
	s.mu.Unlock()
	if s.onUpdate != nil {
		s.onUpdate(cloneState(cp))
	}
}

func (s *Supervisor) log(level, text string) {
	s.logSeq++
	entry := model.LogEntry{
		Seq: s.logSeq, Level: level, Time: time.Now().Format("15:04:05"), Text: text,
	}
	s.logs = append(s.logs, entry)
	if len(s.logs) > 2000 {
		s.logs = s.logs[len(s.logs)-2000:]
	}
	s.state.Logs = append([]model.LogEntry(nil), s.logs...)
	// Дублируем в файлы журнала (основной и пользовательскую копию),
	// запись потокобезопасна и не блокирует цикл супервизора.
	applog.Write(level, text)
}

func (s *Supervisor) toast(kind, text string) {
	s.toastSeq++
	t := model.Toast{ID: s.toastSeq, Kind: kind, Text: text}
	s.state.Toast = &t
	s.publish()
}

func (s *Supervisor) setBusy(text string) {
	s.state.Busy = text
	s.publish()
}

func (s *Supervisor) initialize() {
	_ = s.store.EnsureDirs()
	s.hwid = s.loadHWID()
	s.settings = s.store.LoadSettings()
	if data, err := os.ReadFile(s.paths.StateFile("killswitch.json")); err == nil {
		_ = json.Unmarshal(data, &s.killState)
	}
	report := s.store.LoadAll()
	s.profiles = report.Profiles
	for _, p := range report.Problems {
		s.log("warn", "профиль пропущен: "+p)
	}
	s.subscriptions = s.store.LoadSubscriptions()
	for i := range s.subscriptions {
		if s.subscriptions[i].ProfileIDs == nil {
			s.subscriptions[i].ProfileIDs = []string{}
		}
	}
	s.engine.Refresh()
	s.state.Supported = platform.IsSupported()
	s.state.PlatformNote = ""
	if !platform.IsSupported() {
		s.state.PlatformNote = "Сетевые функции доступны только в Windows 10/11. Здесь работает только просмотр и редактирование профилей."
	}
	s.state.KillSwitchSetting = s.settings.KillSwitch
	s.state.AutoStartSetting = s.settings.AutoStart
	s.state.ManifestURL = s.settings.ManifestURL
	s.state.AppVersion = model.AppVersion
	s.state.SelectedID = s.settings.SelectedID
	s.state.Language = s.settings.Language
	s.state.Theme = s.settings.Theme
	s.state.Accent = s.settings.Accent
	s.loadConnectedState()
	s.refreshView()
}

type connectedState struct {
	IDs []string `json:"ids"`
}

// loadConnectedState читает список профилей, подключённых до перезагрузки.
func (s *Supervisor) loadConnectedState() {
	data, err := os.ReadFile(s.paths.StateFile("connected.json"))
	if err != nil {
		return
	}
	var st connectedState
	if err := json.Unmarshal(data, &st); err != nil {
		return
	}
	for _, id := range st.IDs {
		if id == "" {
			continue
		}
		if _, ok := s.findProfile(id); !ok {
			continue
		}
		s.connectedWant[id] = true
		s.restoreQueue = append(s.restoreQueue, id)
	}
}

// persistConnected сохраняет список профилей, которые должны быть подключены.
func (s *Supervisor) persistConnected() {
	st := connectedState{IDs: sortedKeysSet(s.connectedWant)}
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return
	}
	_ = store.WriteFileAtomic(s.paths.StateFile("connected.json"), data)
}

// StartBackground выполняет медленную инициализацию и запускает цикл событий.
func (s *Supervisor) StartBackground() {
	// Восстановление после прошлого запуска (маршруты/firewall).
	hadState := s.killState.Active()
	if err := platform.CleanupStale(ptrKillState(hadState, &s.killState)); err != nil {
		s.log("warn", "очистка прошлого состояния: "+err.Error())
	} else if hadState {
		s.log("warn", "обнаружено незавершённое состояние kill switch — маршруты и правила восстановлены")
	}
	s.killState = platform.KillSwitchState{}
	_ = os.Remove(s.paths.StateFile("killswitch.json"))

	if snap, err := platform.Snapshot(); err == nil {
		s.lastSnapshot = snap
		s.snapshotLoaded = true
	} else {
		s.log("warn", "сетевой снимок недоступен: "+err.Error())
	}
	s.state.Wsl = platform.ProbeWSL()
	s.updateWslHostIP()
	if platform.IsSupported() {
		// Синхронизируем автозапуск при каждом старте: так старая запись в
		// реестре заменяется задачей планировщика, а при выключенной
		// настройке лишние записи удаляются.
		if err := platform.SetAutoStart(s.settings.AutoStart); err != nil {
			s.log("warn", "автозапуск: "+err.Error())
		}
	}
	s.log("info", fmt.Sprintf("Krilvox %s запущен: профилей — %d, движок AWG/WG — amneziawg, Xray — встроенный движок", model.AppVersion,
		len(s.profiles)))
	s.refreshView()
	s.refreshStaleSubscriptions()
	s.checkAppUpdate(true)
	if len(s.restoreQueue) > 0 {
		s.restoreAt = time.Now().Add(2 * time.Second)
	}
	go s.loop()
}

// tryRestore подключает сохранённые профили после запуска/перезагрузки ПК.
// WG/AWG-туннели стартуют параллельно, остальные (Xray) — по очереди.
// Вызывается в цикле супервизора; ошибки не показываются тостами.
func (s *Supervisor) tryRestore() {
	if s.restoreBatchActive || s.restoreVerifyActive {
		return
	}
	if len(s.restoreQueue) == 0 {
		return
	}
	if !platform.IsSupported() {
		s.restoreQueue = nil
		return
	}
	if s.snapshotLoaded && !s.lastSnapshot.Admin {
		s.log("warn", "автоподключение пропущено: нужны права администратора")
		s.restoreQueue = nil
		return
	}
	var wgJobs []*profiles.Loaded
	var remaining []string
	for _, id := range s.restoreQueue {
		if !s.connectedWant[id] {
			continue
		}
		if _, ok := s.running[id]; ok {
			delete(s.restoreAttempts, id)
			continue
		}
		if s.connecting[id] {
			remaining = append(remaining, id)
			continue
		}
		p, ok := s.findProfile(id)
		if !ok {
			delete(s.connectedWant, id)
			s.persistConnected()
			continue
		}
		if p.WG != nil {
			wgJobs = append(wgJobs, p)
			continue
		}
		remaining = append(remaining, id)
	}
	s.restoreQueue = remaining
	if len(wgJobs) > 0 {
		s.startRestoreBatch(wgJobs)
		return
	}
	if len(s.restoreQueue) == 0 {
		return
	}
	id := s.restoreQueue[0]
	s.restoreQueue = s.restoreQueue[1:]
	p, ok := s.findProfile(id)
	if !ok {
		delete(s.connectedWant, id)
		s.persistConnected()
		return
	}
	if err := s.connectProfileMode(id, true); err != nil {
		s.restoreAttempts[id]++
		if s.restoreAttempts[id] < 6 {
			s.restoreQueue = append([]string{id}, s.restoreQueue...)
			s.restoreAt = time.Now().Add(4 * time.Second)
			return
		}
		s.log("warn", fmt.Sprintf("автоподключение «%s» не удалось: %v", p.Meta.Name, err))
	}
	delete(s.restoreAttempts, id)
	s.restoreAt = time.Now().Add(500 * time.Millisecond)
}

func ptrKillState(active bool, st *platform.KillSwitchState) *platform.KillSwitchState {
	if active {
		return st
	}
	return nil
}

func (s *Supervisor) xrayStatus() string {
	return "встроенный"
}

// logLater пишет запись в журнал через цикл супервизора — безопасно
// вызывать из фоновых горутин (сам s.log меняет состояние только в цикле).
func (s *Supervisor) logLater(level, text string) {
	s.do(func() { s.log(level, text) })
}

// Shutdown останавливает все туннели и восстанавливает сеть.
func (s *Supervisor) Shutdown() {
	select {
	case <-s.stopCh:
		return
	default:
	}
	applog.Info("supervisor: остановка — начинаю снятие туннелей и маршрутов")
	close(s.stopCh)
	<-s.doneCh
	applog.Info("supervisor: остановка завершена")
}

func (s *Supervisor) shutdownInternal() {
	// Tor гасим первым, до снятия маршрутов VPN.
	s.stopTor("")
	ids := make([]string, 0, len(s.running))
	for id := range s.running {
		ids = append(ids, id)
	}
	for _, id := range ids {
		if r := s.running[id]; r != nil {
			_ = s.engine.StopTunnel(r.Handle)
			delete(s.running, id)
		}
	}
	s.restoreKillSwitchOnExit()
	_ = s.syncBypassRoutes(&s.lastSnapshot)
	s.replanAndApply(false)
	// При выходе удаляем все службы, процессы и интерфейсы Krilvox, чтобы в
	// системе не осталось висящих адаптеров и маршрутов.
	if platform.IsSupported() {
		s.engine.CleanupOrphans()
	}
	if s.settings.SelectedID != s.state.SelectedID {
		s.settings.SelectedID = s.state.SelectedID
		_ = s.store.SaveSettings(s.settings)
	}
}

func (s *Supervisor) restoreKillSwitchOnExit() {
	if !s.killState.Active() {
		return
	}
	_ = platform.KillSwitchRemoveRules()
	if len(s.killState.RemovedDefaults) > 0 {
		_ = platform.RestoreDefaults(s.killState.RemovedDefaults)
	}
	s.killState = platform.KillSwitchState{}
	_ = os.Remove(s.paths.StateFile("killswitch.json"))
}

func (s *Supervisor) loop() {
	defer close(s.doneCh)
	applog.Info("supervisor: цикл запущен")
	// Убираем службы/адаптеры/процессы, оставшиеся от прошлого запуска или сбоя.
	if platform.IsSupported() {
		s.engine.CleanupOrphans()
	}
	ticker := time.NewTicker(700 * time.Millisecond)
	defer ticker.Stop()
	applog.Go("watchdog", s.watchdog)
	for {
		s.loopBeat.Store(time.Now().UnixNano())
		select {
		case <-s.stopCh:
			s.shutdownInternal()
			return
		case fn := <-s.cmds:
			fn()
		case res := <-s.restoreResults:
			s.handleRestoreStartResult(res)
		case res := <-s.restoreVerifyResults:
			s.handleRestoreVerifyResult(res)
		case res := <-s.torTunResults:
			s.handleTorTunResult(res)
		case <-ticker.C:
			for {
				select {
				case fn := <-s.cmds:
					fn()
				default:
					goto drained
				}
			}
		drained:
			interval := 5 * time.Second
			if len(s.running) > 0 || s.killState.Active() {
				interval = 2 * time.Second
			}
			if time.Since(s.lastTick) >= interval {
				s.lastTick = time.Now()
				s.healthTick()
			}
			if time.Since(s.lastSubCheck) >= 10*time.Minute {
				s.lastSubCheck = time.Now()
				s.refreshStaleSubscriptions()
			}
			if len(s.restoreQueue) > 0 && !s.restoreBatchActive && !s.restoreVerifyActive && time.Now().After(s.restoreAt) {
				s.tryRestore()
			}
			if time.Since(s.lastLatencyProbe) >= 45*time.Second {
				s.lastLatencyProbe = time.Now()
				s.probeLatencies()
			}
		}
	}
}

// watchdog следит за циклом супервизора: если он не сделал ни одной итерации
// дольше 45 секунд, сохраняет дамп всех горутин в файлы hang.txt (в logs,
// temp и C:\Users\Public\krilvox-hang.txt), чтобы найти место зависания.
// Раз в 5 минут пишет в журнал число горутин и объём памяти.
func (s *Supervisor) watchdog() {
	t := time.NewTicker(10 * time.Second)
	defer t.Stop()
	started := time.Now()
	lastStats := time.Now()
	for {
		select {
		case <-s.stopCh:
			return
		case <-t.C:
		}
		if time.Since(lastStats) >= 5*time.Minute {
			lastStats = time.Now()
			var ms runtime.MemStats
			runtime.ReadMemStats(&ms)
			applog.Info("supervisor: uptime=%s задач=%d heap=%.1fMB sys=%.1fMB gc=%d",
				time.Since(started).Round(time.Second), runtime.NumGoroutine(),
				float64(ms.HeapAlloc)/(1<<20), float64(ms.Sys)/(1<<20), ms.NumGC)
		}
		beat := s.loopBeat.Load()
		if beat == 0 {
			continue
		}
		stuck := time.Since(time.Unix(0, beat))
		if stuck < 45*time.Second {
			continue
		}
		if last := s.lastHangDump.Load(); last != 0 && time.Since(time.Unix(0, last)) < 2*time.Minute {
			continue
		}
		s.lastHangDump.Store(time.Now().UnixNano())
		s.dumpHang(stuck)
	}
}

func (s *Supervisor) dumpHang(stuck time.Duration) {
	buf := make([]byte, 4<<20)
	n := runtime.Stack(buf, true)
	st := s.State()
	var b strings.Builder
	fmt.Fprintf(&b, "Krilvox %s hang dump: loop silent for %s, busy=%q, torEnabled=%v\n", model.AppVersion, stuck.Round(time.Second), st.Busy, st.TorEnabled)
	for _, p := range st.Profiles {
		if p.Status != model.StatusDisconnected {
			fmt.Fprintf(&b, "profile %s (%s): status=%s error=%q\n", p.Name, p.ID, p.Status, p.Error)
		}
	}
	b.WriteString("--- logs ---\n")
	for _, l := range st.Logs {
		fmt.Fprintf(&b, "%s %s %s\n", l.Time, l.Level, l.Text)
	}
	b.WriteString("--- goroutines ---\n")
	b.Write(buf[:n])
	data := []byte(b.String())
	_ = os.WriteFile(filepath.Join(s.paths.LogsDir(), "hang.txt"), data, 0o644)
	_ = os.WriteFile(filepath.Join(os.TempDir(), "krilvox-hang.txt"), data, 0o644)
	if pub := os.Getenv("PUBLIC"); pub != "" {
		_ = os.WriteFile(filepath.Join(pub, "krilvox-hang.txt"), data, 0o644)
	}
	applog.Warn("watchdog: цикл супервизора молчит %s — дамп горутин записан (busy=%q, torEnabled=%v)",
		stuck.Round(time.Second), st.Busy, st.TorEnabled)
}

func (s *Supervisor) do(fn func()) {
	select {
	case s.cmds <- fn:
	case <-s.stopCh:
	}
}

// refreshSnapshotAndView снимает сеть и пересобирает состояние UI.
func (s *Supervisor) refreshSnapshotAndView() {
	if snap, err := platform.Snapshot(); err == nil {
		s.lastSnapshot = snap
		s.snapshotLoaded = true
		s.updateTraffic(&snap)
	} else {
		s.log("warn", "сетевой снимок недоступен: "+err.Error())
	}
	s.engine.Refresh()
	s.updateWslHostIP()
	s.refreshView()
}

func (s *Supervisor) updateWslHostIP() {
	if s.state.Wsl.Adapter == "" {
		return
	}
	if ip, ok := s.lastSnapshot.IPForAlias(s.state.Wsl.Adapter); ok {
		s.state.Wsl.HostIP = ip
	}
}

func (s *Supervisor) updateTraffic(snap *platform.NetSnapshot) {
	now := time.Now()
	for id, r := range s.running {
		rx, tx, ok := snap.StatsForAlias(r.Alias)
		if !ok {
			continue
		}
		if prev, ok := s.trafficPrev[id]; ok {
			dt := now.Sub(prev.At).Seconds()
			if dt > 0.2 && rx >= prev.Rx && tx >= prev.Tx {
				rxBps := float64(rx-prev.Rx) * 8 / dt
				txBps := float64(tx-prev.Tx) * 8 / dt
				s.trafficSpeed[id] = [2]float64{rxBps, txBps}
				h := append(s.trafficHistory[id], [2]float64{rxBps, txBps})
				if len(h) > 48 {
					h = h[len(h)-48:]
				}
				s.trafficHistory[id] = h
			}
		}
		s.trafficPrev[id] = trafficPrev{Rx: rx, Tx: tx, At: now}
	}
}

// refreshView пересобирает model.BackendState по текущим данным и публикует его.
func (s *Supervisor) refreshView() {
	s.engine.Refresh()
	views := make([]model.ProfileView, 0, len(s.profiles))
	for _, p := range s.profiles {
		id := p.Meta.ID
		status := model.StatusDisconnected
		if s.connecting[id] {
			status = model.StatusConnecting
		} else if s.disconnecting[id] {
			status = model.StatusDisconnecting
		} else if _, ok := s.running[id]; ok {
			status = model.StatusConnected
		} else if _, ok := s.errors[id]; ok {
			status = model.StatusError
		}
		effective := p.EffectiveRoutes()
		if len(p.Meta.HostMasks) > 0 {
			effective = nil
			if _, ok := s.running[id]; ok {
				for _, pref := range s.hostRoutes[id] {
					effective = append(effective, pref.String())
				}
			}
		}
		var assigned []string
		for _, r := range s.plan.RoutesFor(id) {
			assigned = append(assigned, r.Prefix.String())
		}
		var conflicts []string
		for _, c := range s.plan.ConflictsFor(id) {
			if c.LoserID == id {
				conflicts = append(conflicts, fmt.Sprintf("%s перекрыт профилем «%s» (выше приоритет)", c.Prefix, c.WinnerName))
			} else {
				conflicts = append(conflicts, fmt.Sprintf("%s перекрывает профиль «%s»", c.Prefix, c.LoserName))
			}
		}
		var warnings []string
		if p.WG != nil {
			warnings = append(warnings, p.WG.Warnings...)
			if len(p.Meta.RouteOverride) > 0 {
				allowed := p.WG.AllowedIPs()
				for _, rs := range p.Meta.RouteOverride {
					rp, err := netip.ParsePrefix(rs)
					if err != nil {
						continue
					}
					covered := false
					for _, a := range allowed {
						if a.Addr().Is6() == rp.Addr().Is6() && a.Bits() <= rp.Bits() && a.Contains(rp.Addr()) {
							covered = true
							break
						}
					}
					if !covered && len(allowed) > 0 {
						warnings = append(warnings, fmt.Sprintf("маршрут %s не входит в AllowedIPs — WireGuard не примет такой трафик", rp))
					}
				}
			}
		}
		isIdle := contains(s.plan.Idle, id)
		if isIdle {
			warnings = append(warnings, "все маршруты перекрыты более приоритетными профилями — туннель не получит трафик")
		}
		eps := p.EndpointStrings()
		socksPort := 0
		configPath := ""
		var uptime int64
		if r, ok := s.running[id]; ok {
			socksPort = r.SocksPort
			configPath = s.paths.RuntimeDir(id)
			if !r.StartedAt.IsZero() {
				uptime = int64(time.Since(r.StartedAt).Seconds())
				if uptime < 0 {
					uptime = 0
				}
			}
		}
		var hist [][2]float64
		if h, ok := s.trafficHistory[id]; ok {
			hist = append([][2]float64(nil), h...)
		}
		var rxRate, txRate float64
		if sp, ok := s.trafficSpeed[id]; ok {
			rxRate, txRate = sp[0], sp[1]
		}
		var rxBytes, txBytes uint64
		if tp, ok := s.trafficPrev[id]; ok {
			rxBytes, txBytes = tp.Rx, tp.Tx
		}
		_, trafficUpdated := s.trafficPrev[id]
		view := model.ProfileView{
			ID: id, Name: p.Meta.Name, Engine: p.Meta.Engine, EngineLabel: p.Meta.Engine.Label(),
			Priority: p.Meta.Priority, Status: status, Summary: p.SummaryLine(), Raw: p.Raw,
			EffectiveRoutes: effective, AssignedRoutes: assigned, ConflictNotes: conflicts,
			IsIdle: isIdle, IsPrimary: s.plan.Primary() == id, Warnings: warnings,
			RouteOverride: nonNil(p.Meta.RouteOverride), DNSOverride: nonNil(p.Meta.DNSOverride),
			DNSDomains: nonNil(p.Meta.DNSDomains),
			HostMasks:  nonNil(p.Meta.HostMasks),
			TunnelName: profiles.TunnelName(p.Meta.Name, id),
			Error:      s.errors[id], SocksPort: socksPort, Endpoints: eps, ConfigPath: configPath,
			RxBytes: rxBytes, TxBytes: txBytes, RxRateBps: rxRate, TxRateBps: txRate,
			LatencyMs: s.latencies[id], UptimeSec: uptime,
			TrafficHistory: hist, TrafficUpdated: trafficUpdated,
			SubscriptionID: p.Meta.SubscriptionID,
			Details:        profileDetails(p, socksPort),
		}
		if p.WG != nil && p.WG.IsAWG() {
			view.AwgVersionHint = p.WG.AWGVersionHint()
		}
		views = append(views, view)
	}
	s.state.Profiles = views

	nameOf := func(id string) string {
		for _, p := range s.profiles {
			if p.Meta.ID == id {
				return p.Meta.Name
			}
		}
		return id
	}
	engineOf := func(id string) model.EngineKind {
		for _, p := range s.profiles {
			if p.Meta.ID == id {
				return p.Meta.Engine
			}
		}
		return model.EngineWireGuard
	}
	var rows []model.PlanRow
	for _, r := range s.plan.Routes {
		rows = append(rows, model.PlanRow{
			Prefix: r.Prefix.String(), ProfileID: r.ProfileID, ProfileName: nameOf(r.ProfileID),
			Engine: engineOf(r.ProfileID), Rank: r.Rank, IsDefault: r.Prefix.Bits() == 0,
		})
	}
	var conflicts []model.PlanConflictView
	for _, c := range s.plan.Conflicts {
		conflicts = append(conflicts, model.PlanConflictView{Prefix: c.Prefix.String(), WinnerName: c.WinnerName, LoserName: c.LoserName})
	}
	primaryID := s.plan.Primary()
	idleNames := make([]string, 0, len(s.plan.Idle))
	for _, id := range s.plan.Idle {
		idleNames = append(idleNames, nameOf(id))
	}
	s.state.Plan = model.PlanView{
		Rows: rows, Conflicts: conflicts, PrimaryID: primaryID, PrimaryName: nameOf(primaryID),
		FullCover: s.plan.CoversDefault(), Idle: idleNames,
	}
	if _, ok := s.findProfile(s.state.SelectedID); !ok {
		s.state.SelectedID = ""
		if len(s.profiles) > 0 {
			s.state.SelectedID = s.profiles[0].Meta.ID
		}
	}
	s.state.ConnectedAny = len(s.running) > 0
	s.state.PrimaryName = s.state.Plan.PrimaryName
	s.state.DNS = s.primaryDNSDisplay()
	s.state.KillSwitchSetting = s.settings.KillSwitch
	s.state.KillSwitchActive = s.killState.Active()
	s.state.KillSwitchError = s.killError
	torActive, torReady, torAddr, torErr := s.tor.Status()
	s.state.TorEnabled = s.settings.TorEnabled
	s.state.TorActive = torActive
	s.state.TorReady = torReady
	s.state.TorAddr = torAddr
	s.state.TorError = torErr
	s.state.TorCircuits = s.torCircuitViews()
	s.state.TorTransparent = s.torTun != nil
	s.state.TorTunError = s.torTunError
	s.state.Admin = s.lastSnapshot.Admin
	s.state.Supported = platform.IsSupported()
	s.state.Engines = s.engineViews()
	s.state.ManifestURL = s.settings.ManifestURL
	s.state.Language = s.settings.Language
	s.state.Theme = s.settings.Theme
	s.state.Accent = s.settings.Accent
	subs := make([]model.SubscriptionView, 0, len(s.subscriptions))
	for _, sub := range s.subscriptions {
		count := 0
		for _, p := range s.profiles {
			if p.Meta.SubscriptionID == sub.ID {
				count++
			}
		}
		subs = append(subs, model.SubscriptionView{
			ID: sub.ID, Name: sub.Name, URL: sub.URL, Count: count,
			LastUpdated: sub.LastUpdated, LastError: sub.LastError,
			AutoUpdate: sub.AutoUpdate, Fetching: s.fetchingSubs[sub.ID],
		})
	}
	s.state.Subscriptions = subs
	s.state.SubscriptionBusy = len(s.fetchingSubs) > 0
	s.state.Logs = append([]model.LogEntry(nil), s.logs...)
	s.publish()
}

func (s *Supervisor) findProfile(id string) (*profiles.Loaded, bool) {
	for _, p := range s.profiles {
		if p.Meta.ID == id {
			return p, true
		}
	}
	return nil, false
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

func nonNil(v []string) []string {
	if v == nil {
		return []string{}
	}
	return append([]string(nil), v...)
}

func (s *Supervisor) primaryDNSDisplay() []string {
	primary := s.plan.Primary()
	if primary == "" {
		return nil
	}
	if _, ok := s.running[primary]; !ok {
		return nil
	}
	return s.systemDNSForPrimary(primary, &s.plan)
}

func (s *Supervisor) systemDNSForPrimary(primary string, plan *routing.RoutePlan) []string {
	r := s.running[primary]
	if r == nil {
		return nil
	}
	var out []string
	if plan.PrimaryV4 == primary {
		var v4 []string
		for _, d := range r.SystemDNS {
			if ip, err := netip.ParseAddr(d); err == nil && ip.Is4() {
				v4 = append(v4, d)
			}
		}
		if len(v4) == 0 {
			out = append(out, "1.1.1.1")
		} else {
			out = append(out, v4...)
		}
	}
	if plan.PrimaryV6 == primary {
		var v6 []string
		for _, d := range r.SystemDNS {
			if ip, err := netip.ParseAddr(d); err == nil && ip.Is6() {
				v6 = append(v6, d)
			}
		}
		if len(v6) == 0 {
			out = append(out, "2606:4700:4700::1111")
		} else {
			out = append(out, v6...)
		}
	}
	return out
}

func profileDetails(p *profiles.Loaded, socksPort int) model.ProfileDetails {
	if p.WG != nil {
		wg := p.WG
		pub, _ := wgcfg.DerivePublicKey(wg.Interface.PrivateKey)
		listen := "—"
		if wg.Interface.ListenPort != nil {
			listen = fmt.Sprintf("%d", *wg.Interface.ListenPort)
		}
		var addrs []string
		for _, a := range wg.Interface.Addresses {
			addrs = append(addrs, a.String())
		}
		d := model.ProfileDetails{PublicKey: pub, ListenPort: listen, Addresses: addrs}
		if len(wg.Peers) > 0 {
			peer := wg.Peers[0]
			pd := &model.PeerDetails{
				PublicKey: peer.PublicKey, Preshared: peer.PresharedKey != "",
				Keepalive: 0,
			}
			for _, a := range peer.AllowedIPs {
				pd.AllowedIPs = append(pd.AllowedIPs, a.String())
			}
			if peer.Endpoint != nil {
				pd.Endpoint = peer.Endpoint.String()
			}
			if peer.PersistentKeepalive != nil {
				pd.Keepalive = int(*peer.PersistentKeepalive)
			}
			d.Peer = pd
		}
		return d
	}
	d := model.ProfileDetails{Addresses: []string{}}
	if xd := xraycfg.ExtractDetails(p.Xray); xd != nil {
		d.Xray = &model.XrayDetails{
			Protocol: xd.Protocol, Server: xd.Server, Port: xd.Port, Transport: xd.Transport,
			Security: xd.Security, SNI: xd.SNI, Flow: xd.Flow, SocksPort: socksPort,
		}
	}
	return d
}

func (s *Supervisor) engineViews() []model.EngineView {
	views := s.engine.EngineViews()
	// managed-флаг для Xray по VERSION/каталогу ProgramData
	for i := range views {
		if views[i].Component == "xray" && views[i].Ready {
			inst := updater.InstalledEngineInfo(s.paths, "xray")
			if inst.Version != "" && views[i].Version == "" {
				views[i].Version = inst.Version
			}
			views[i].Managed = inst.Managed
		}
	}
	return views
}

func sortedKeysSet(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func (s *Supervisor) torCircuitViews() []model.TorCircuitView {
	circs := s.tor.Circuits()
	if len(circs) == 0 {
		return nil
	}
	out := make([]model.TorCircuitView, 0, len(circs))
	for _, c := range circs {
		hops := make([]model.TorCircuitHop, 0, len(c.Hops))
		for _, h := range c.Hops {
			hops = append(hops, model.TorCircuitHop{Name: h.Name, IP: h.IP, Country: geoip.Country(h.IP)})
		}
		out = append(out, model.TorCircuitView{ID: c.ID, Hops: hops})
	}
	return out
}
