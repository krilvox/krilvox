package supervisor

import (
	"fmt"
	"net/netip"
	"os"
	"strings"
	"time"

	"krilvox/internal/applog"
	"krilvox/internal/platform"
	"krilvox/internal/profiles"
	"krilvox/internal/store"
)

type restoreStartJob struct {
	p         *profiles.Loaded
	endpoints []netip.Addr
}

type restoreStartResult struct {
	id      string
	running *Running
	err     error
}

type restoreVerifyResult struct {
	id  string
	ms  int
	err error
}

// startRestoreBatch запускает движки всех сохранённых WG/AWG-профилей
// одновременно: подготовка (маски хостов, конфликты, адреса серверов) идёт в
// цикле супервизора, а медленный старт службы и ожидание интерфейса — в
// отдельных горутинах.
func (s *Supervisor) startRestoreBatch(jobs []*profiles.Loaded) {
	var ready []restoreStartJob
	var accepted []*profiles.Loaded
	for _, p := range jobs {
		id := p.Meta.ID
		s.cancelWGProbe(id, 2*time.Second)
		delete(s.errors, id)
		if len(p.Meta.HostMasks) > 0 {
			prefixes, failed, err := resolveHostMasks(p.Meta.HostMasks, lookupIPAddr)
			if err != nil {
				s.retryRestore(id, p, err.Error())
				continue
			}
			if len(failed) > 0 {
				s.log("warn", fmt.Sprintf("«%s»: не разрешились маски хостов: %s", p.Meta.Name, strings.Join(failed, ", ")))
			}
			s.hostRoutes[id] = prefixes
		}
		if err := s.checkRouteConflictsWith(p, accepted); err != nil {
			delete(s.hostRoutes, id)
			s.retryRestore(id, p, err.Error())
			continue
		}
		endpoints, err := s.resolveEndpoints(p)
		if err != nil {
			delete(s.hostRoutes, id)
			s.retryRestore(id, p, err.Error())
			continue
		}
		s.connecting[id] = true
		s.log("info", fmt.Sprintf("подключение «%s» (%s)", p.Meta.Name, p.Meta.Engine.Label()))
		ready = append(ready, restoreStartJob{p: p, endpoints: endpoints})
		accepted = append(accepted, p)
	}
	if len(ready) == 0 {
		s.refreshView()
		return
	}
	s.restoreBatchActive = true
	s.restoreStartPending = len(ready)
	s.restoreStartOK = map[string]*Running{}
	s.restoreBatchProfiles = map[string]*profiles.Loaded{}
	for _, job := range ready {
		s.restoreBatchProfiles[job.p.Meta.ID] = job.p
		go func(job restoreStartJob) {
			var r *Running
			err := applog.Run("restore.start", func() error {
				var err error
				r, err = s.startRestoreWG(job.p, job.endpoints)
				return err
			})
			s.restoreResults <- restoreStartResult{id: job.p.Meta.ID, running: r, err: err}
		}(job)
	}
	s.refreshView()
}

// startRestoreWG — медленная часть подключения WG/AWG, выполняется вне цикла
// супервизора и не меняет его состояние.
func (s *Supervisor) startRestoreWG(p *profiles.Loaded, endpoints []netip.Addr) (*Running, error) {
	id := p.Meta.ID
	tunnelName := profiles.TunnelName(p.Meta.Name, id)
	runtimeDir := s.paths.RuntimeDir(id)
	if err := os.MkdirAll(runtimeDir, 0o700); err != nil {
		return nil, fmt.Errorf("не создаётся %s: %w", runtimeDir, err)
	}
	cfgPath := runtimeDir + "/" + tunnelName + ".conf"
	if err := store.WriteFileAtomic(cfgPath, []byte(p.WG.RuntimeConfig())); err != nil {
		return nil, fmt.Errorf("не записан runtime-конфиг: %w", err)
	}
	handle, err := s.engine.StartTunnel(p.Meta.Engine, tunnelName, cfgPath)
	if err != nil {
		return nil, err
	}
	expected := append([]netip.Prefix(nil), p.WG.Interface.Addresses...)
	running := &Running{
		ProfileID: id, Engine: p.Meta.Engine, Handle: handle, Alias: tunnelName,
		ExpectedIPs: expected, SystemDNS: p.DNSServers(), Endpoints: endpoints,
		TunnelName: tunnelName, StartedAt: time.Now(),
	}
	ifIndex, err := s.waitForInterface(running, 25*time.Second)
	if err != nil {
		_ = s.engine.StopTunnel(handle)
		return nil, err
	}
	running.IfIndex = ifIndex
	return running, nil
}

func (s *Supervisor) handleRestoreStartResult(res restoreStartResult) {
	s.restoreStartPending--
	p := s.restoreBatchProfiles[res.id]
	if res.err != nil {
		s.retryRestore(res.id, p, res.err.Error())
	} else {
		s.restoreStartOK[res.id] = res.running
	}
	if s.restoreStartPending == 0 {
		s.finishRestoreStart()
	}
}

// finishRestoreStart применяет маршруты для всех поднятых интерфейсов одним
// планом и запускает параллельную проверку рукопожатий WireGuard.
func (s *Supervisor) finishRestoreStart() {
	s.restoreBatchActive = false
	profs := s.restoreBatchProfiles
	okRunning := s.restoreStartOK
	s.restoreStartOK = nil

	var added []string
	for id, r := range okRunning {
		s.running[id] = r
		delete(s.errors, id)
		delete(s.trafficPrev, id)
		delete(s.trafficSpeed, id)
		delete(s.trafficHistory, id)
		added = append(added, id)
	}
	fail := func(id string, err error) {
		delete(s.connecting, id)
		s.rollbackRun(id)
		s.retryRestore(id, profs[id], err.Error())
	}
	if len(added) > 0 {
		snap, err := platform.Snapshot()
		if err != nil {
			for _, id := range added {
				fail(id, err)
			}
			s.refreshView()
			return
		}
		s.lastSnapshot = snap
		s.snapshotLoaded = true
		if err := s.syncBypassRoutes(&snap); err != nil {
			for _, id := range added {
				fail(id, err)
			}
			s.refreshView()
			return
		}
		if err := s.replanAndApplyWith(true, snap); err != nil {
			for _, id := range added {
				fail(id, err)
			}
			s.refreshView()
			return
		}
		if fresh, err := platform.Snapshot(); err == nil {
			s.lastSnapshot = fresh
			s.snapshotLoaded = true
			for _, id := range added {
				if s.running[id] == nil {
					continue
				}
				if pref, missing := s.missingProfileRoute(fresh, id); missing {
					fail(id, fmt.Errorf("маршрут %s через интерфейс %s не добавился в таблицу маршрутизации", pref, s.running[id].TunnelName))
				}
			}
		}
	}

	var verifyIDs []string
	for _, id := range added {
		if s.running[id] == nil {
			continue
		}
		p := profs[id]
		if p != nil && p.WG != nil {
			verifyIDs = append(verifyIDs, id)
			continue
		}
		s.finalizeRestored(id, p, 0)
	}
	if len(verifyIDs) == 0 {
		s.restoreBatchProfiles = nil
		s.syncTor()
		if len(s.restoreQueue) > 0 {
			s.restoreAt = time.Now().Add(500 * time.Millisecond)
		}
		s.refreshView()
		return
	}
	s.restoreVerifyActive = true
	s.restoreVerifyPending = len(verifyIDs)
	for _, id := range verifyIDs {
		p := profs[id]
		tunnelName := s.running[id].TunnelName
		go func(id string, p *profiles.Loaded, tunnelName string) {
			var ms int
			err := applog.Run("restore.verify", func() error {
				var err error
				ms, err = s.verifyWGHandshakeResult(p, tunnelName)
				return err
			})
			s.restoreVerifyResults <- restoreVerifyResult{id: id, ms: ms, err: err}
		}(id, p, tunnelName)
	}
	s.refreshView()
}

func (s *Supervisor) handleRestoreVerifyResult(res restoreVerifyResult) {
	s.restoreVerifyPending--
	p := s.restoreBatchProfiles[res.id]
	if res.err != nil {
		delete(s.connecting, res.id)
		s.rollbackRun(res.id)
		s.retryRestore(res.id, p, res.err.Error())
	} else {
		s.finalizeRestored(res.id, p, res.ms)
	}
	if s.restoreVerifyPending == 0 {
		s.restoreVerifyActive = false
		s.restoreBatchProfiles = nil
		s.syncTor()
		if len(s.restoreQueue) > 0 {
			s.restoreAt = time.Now().Add(500 * time.Millisecond)
		}
		s.refreshView()
	}
}

func (s *Supervisor) finalizeRestored(id string, p *profiles.Loaded, ms int) {
	delete(s.connecting, id)
	delete(s.errors, id)
	delete(s.restoreAttempts, id)
	if ms > 0 {
		s.latencies[id] = ms
		if p != nil {
			s.log("info", fmt.Sprintf("«%s»: рукопожатие WireGuard установлено за %d мс", p.Meta.Name, ms))
		}
	}
	s.connectedWant[id] = true
	s.persistConnected()
	if p != nil {
		s.log("info", fmt.Sprintf("«%s» подключён", p.Meta.Name))
	}
}

// retryRestore фиксирует ошибку автоподключения и ставит профиль в очередь на
// повтор с паузой (до 6 попыток).
func (s *Supervisor) retryRestore(id string, p *profiles.Loaded, errText string) {
	delete(s.connecting, id)
	delete(s.hostRoutes, id)
	s.errors[id] = errText
	name := id
	if p != nil {
		name = p.Meta.Name
	}
	s.log("error", fmt.Sprintf("«%s»: %s", name, errText))
	s.restoreAttempts[id]++
	if s.restoreAttempts[id] < 6 {
		s.restoreQueue = append(s.restoreQueue, id)
		s.restoreAt = time.Now().Add(4 * time.Second)
		return
	}
	delete(s.restoreAttempts, id)
	s.log("warn", fmt.Sprintf("автоподключение «%s» не удалось: %s", name, errText))
}

// missingProfileRoute проверяет, что все маршруты профиля из текущего плана
// присутствуют в таблице маршрутизации.
func (s *Supervisor) missingProfileRoute(snap platform.NetSnapshot, id string) (string, bool) {
	r := s.running[id]
	if r == nil || r.IfIndex == 0 {
		return "", false
	}
	for _, route := range s.plan.RoutesFor(id) {
		nextHop := "0.0.0.0"
		if route.Prefix.Addr().Is6() {
			nextHop = "::"
		}
		if !snap.HasRoute(route.Prefix.String(), r.IfIndex, nextHop) {
			return route.Prefix.String(), true
		}
	}
	return "", false
}
