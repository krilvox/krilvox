package supervisor

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"krilvox/internal/model"
	"krilvox/internal/platform"
	"krilvox/internal/profiles"
	"krilvox/internal/store"
	"krilvox/internal/sub"
	"krilvox/internal/wgcfg"
)

type SaveProfileRequest struct {
	ID            string   `json:"id"`
	Name          string   `json:"name"`
	Engine        string   `json:"engine"`
	Raw           string   `json:"raw"`
	Priority      int      `json:"priority"`
	RouteOverride []string `json:"routeOverride"`
	DNSOverride   []string `json:"dnsOverride"`
	DNSDomains    []string `json:"dnsDomains"`
	HostMasks     []string `json:"hostMasks"`
}

func (s *Supervisor) Select(id string) {
	s.do(func() {
		if _, ok := s.findProfile(id); !ok {
			return
		}
		s.state.SelectedID = id
		s.settings.SelectedID = id
		_ = s.store.SaveSettings(s.settings)
		s.publish()
	})
}

func (s *Supervisor) Refresh() {
	s.do(func() { s.refreshSnapshotAndView() })
}

func (s *Supervisor) Connect(id string) {
	s.do(func() { s.connectProfile(id) })
}

func (s *Supervisor) Disconnect(id string) {
	s.do(func() { s.disconnectProfile(id) })
}

func (s *Supervisor) DisconnectAll() {
	s.do(func() {
		ids := make([]string, 0, len(s.running))
		for id := range s.running {
			ids = append(ids, id)
		}
		for _, id := range ids {
			s.disconnectProfile(id)
		}
	})
}

func (s *Supervisor) ClearLogs() {
	s.do(func() {
		s.logs = nil
		s.state.Logs = nil
		s.publish()
	})
}

func (s *Supervisor) SaveProfile(req SaveProfileRequest) {
	s.do(func() {
		if err := s.saveProfile(req); err != nil {
			s.log("error", err.Error())
			s.toast("error", err.Error())
			s.refreshView()
		}
	})
}

func (s *Supervisor) nextPriority() int {
	max := 0
	for _, p := range s.profiles {
		if p.Meta.Priority > max {
			max = p.Meta.Priority
		}
	}
	if max >= 250 {
		max = 249
	}
	return max + 1
}

func sanitizeDomains(in []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, d := range in {
		d = strings.ToLower(strings.TrimSpace(d))
		d = strings.Trim(d, ".")
		if d == "" || seen[d] {
			continue
		}
		seen[d] = true
		out = append(out, d)
	}
	return out
}

func (s *Supervisor) saveProfile(req SaveProfileRequest) error {
	name := strings.TrimSpace(req.Name)
	if name == "" {
		return fmt.Errorf("укажите имя туннеля")
	}
	engine := model.ParseEngine(req.Engine)
	priority := req.Priority
	if priority < 1 {
		priority = 1
	}
	if priority > 250 {
		priority = 250
	}
	loaded, err := profiles.ParseForEngine(engine, req.Raw)
	if err != nil {
		return fmt.Errorf("конфигурация не принята: %w", err)
	}
	raw := loaded.Raw
	routeOverride := wgcfg.NormalizeRoutes(req.RouteOverride)
	dnsOK, dnsBad := wgcfg.SplitDNS(req.DNSOverride)
	if len(dnsBad) > 0 {
		return fmt.Errorf("некорректный DNS: %s", strings.Join(dnsBad, ", "))
	}
	domains := sanitizeDomains(req.DNSDomains)
	hostMasks, badMasks := profiles.NormalizeHostMasks(req.HostMasks)
	if len(badMasks) > 0 {
		return fmt.Errorf("некорректная маска хоста: %s", strings.Join(badMasks, ", "))
	}

	existingIdx := -1
	for i, p := range s.profiles {
		if p.Meta.ID == req.ID {
			existingIdx = i
			break
		}
	}
	var meta model.ProfileMeta
	if existingIdx >= 0 {
		old := s.profiles[existingIdx].Meta
		meta = old
		if _, running := s.running[meta.ID]; running {
			s.disconnectProfile(meta.ID)
		}
	} else {
		meta = model.ProfileMeta{ID: profiles.NewID(), CreatedAt: store.NowUnix()}
	}
	meta.Name = name
	meta.Engine = engine
	meta.Priority = priority
	meta.RouteOverride = routeOverride
	meta.DNSOverride = dnsOK
	meta.DNSDomains = domains
	meta.HostMasks = hostMasks
	meta.UpdatedAt = store.NowUnix()
	if err := s.store.SaveProfile(meta, raw); err != nil {
		return fmt.Errorf("не удалось сохранить профиль: %w", err)
	}
	loaded.Meta = meta
	if existingIdx >= 0 {
		s.profiles[existingIdx] = loaded
	} else {
		s.profiles = append(s.profiles, loaded)
	}
	delete(s.hostRoutes, meta.ID)
	s.errors[meta.ID] = ""
	delete(s.errors, meta.ID)
	s.log("info", fmt.Sprintf("профиль сохранён: %s", name))
	s.refreshView()
	return nil
}

func (s *Supervisor) deleteProfile(id string) {
	if _, running := s.running[id]; running {
		s.disconnectProfile(id)
	}
	if err := s.store.DeleteProfile(id); err != nil {
		s.log("error", fmt.Sprintf("не удалось удалить профиль: %v", err))
	}
	for i, p := range s.profiles {
		if p.Meta.ID == id {
			s.profiles = append(s.profiles[:i], s.profiles[i+1:]...)
			break
		}
	}
	delete(s.connecting, id)
	delete(s.disconnecting, id)
	delete(s.errors, id)
	if s.connectedWant[id] {
		delete(s.connectedWant, id)
		s.persistConnected()
	}
	delete(s.trafficPrev, id)
	delete(s.trafficSpeed, id)
	delete(s.trafficHistory, id)
	if s.state.SelectedID == id {
		s.state.SelectedID = ""
	}
	// Убрать из подписок
	changedSubs := false
	for i := range s.subscriptions {
		ids := s.subscriptions[i].ProfileIDs
		for j, pid := range ids {
			if pid == id {
				s.subscriptions[i].ProfileIDs = append(ids[:j], ids[j+1:]...)
				changedSubs = true
				break
			}
		}
	}
	if changedSubs {
		_ = s.store.SaveSubscriptions(s.subscriptions)
	}
	s.log("info", "профиль удалён")
	s.refreshView()
}

func (s *Supervisor) ImportFile(path, engineHint string) {
	s.do(func() {
		data, err := os.ReadFile(path)
		if err != nil {
			s.log("error", fmt.Sprintf("не читается %s: %v", path, err))
			return
		}
		text := strings.TrimSpace(strings.TrimPrefix(string(data), "\ufeff"))
		base := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
		lower := strings.ToLower(text)
		// Список share-ссылок — локальная подписка без автообновления.
		if !strings.Contains(lower, "[interface]") && !strings.HasPrefix(text, "{") {
			if entries, err := sub.ParseSubscription(text); err == nil && len(entries) > 0 {
				s.addSubscription(path, base, false)
				return
			}
		}
		engine := model.ParseEngine(engineHint)
		if engineHint == "" {
			if strings.HasPrefix(text, "{") {
				engine = model.EngineXray
			} else if lowerHasAWG(lower) {
				engine = model.EngineAmneziaWG
			} else {
				engine = model.EngineWireGuard
			}
		}
		req := SaveProfileRequest{Name: base, Engine: string(engine), Raw: text, Priority: s.nextPriority()}
		if err := s.saveProfile(req); err != nil {
			s.log("error", fmt.Sprintf("%s: %v", base, err))
			s.toast("error", err.Error())
			s.refreshView()
			return
		}
		s.toast("success", fmt.Sprintf("Импортирован «%s»", base))
	})
}

func lowerHasAWG(lower string) bool {
	for _, k := range []string{"jc =", "jmin =", "jmax =", "s1 =", "s2 =", "h1 =", "i1 =", "headerprotectionkey"} {
		if strings.Contains(lower, k) {
			return true
		}
	}
	return false
}

func (s *Supervisor) SetSettings(killSwitch bool, manifestURL string) {
	s.do(func() {
		s.settings.KillSwitch = killSwitch
		s.settings.ManifestURL = strings.TrimSpace(manifestURL)
		if err := s.store.SaveSettings(s.settings); err != nil {
			s.log("error", fmt.Sprintf("не удалось сохранить настройки: %v", err))
		}
		if len(s.running) > 0 {
			snap := s.lastSnapshot
			if fresh, err := platform.Snapshot(); err == nil {
				snap = fresh
				s.lastSnapshot = fresh
			}
			_ = s.syncBypassRoutes(&snap)
			if err := s.replanAndApplyWith(true, snap); err != nil {
				s.log("error", fmt.Sprintf("применение настроек: %v", err))
			}
		} else if !killSwitch && s.killState.Active() {
			s.restoreKillSwitchOnExit()
		}
		s.refreshView()
	})
}

// SetAutoStart включает/выключает автозапуск при входе в систему.
func (s *Supervisor) SetAutoStart(enabled bool) {
	s.do(func() {
		if err := platform.SetAutoStart(enabled); err != nil {
			s.log("error", "автозапуск: "+err.Error())
			s.toast("error", "Автозапуск: "+err.Error())
			s.refreshView()
			return
		}
		s.settings.AutoStart = enabled
		if err := s.store.SaveSettings(s.settings); err != nil {
			s.log("error", "не удалось сохранить настройки: "+err.Error())
		}
		if enabled {
			s.log("info", "автозапуск при входе в Windows включён")
		} else {
			s.log("info", "автозапуск при входе в Windows выключен")
		}
		s.state.AutoStartSetting = enabled
		// Уведомление об успехе не показываем: настройка сохраняется вместе с
		// остальными, единый тост «Настройки сохранены» показывает интерфейс.
		s.refreshView()
	})
}

// RefreshTor перезапускает встроенный Tor, чтобы построить новые цепочки.
func (s *Supervisor) RefreshTor() {
	s.do(func() {
		want, _ := s.torWanted()
		if !s.settings.TorEnabled || !want {
			s.refreshView()
			return
		}
		s.log("info", "обновление цепочек Tor")
		if err := s.tor.Refresh(); err != nil {
			s.log("warn", "Tor: "+err.Error())
			s.toast("warning", "Tor: "+err.Error())
		}
		s.torLastTry = time.Time{}
		s.torReadyLogged = false
		s.refreshView()
	})
}

// SetTorEnabled включает или выключает встроенный Tor-прокси.
func (s *Supervisor) SetTorEnabled(enabled bool) {
	s.do(func() {
		s.settings.TorEnabled = enabled
		if err := s.store.SaveSettings(s.settings); err != nil {
			s.log("error", "не удалось сохранить настройки: "+err.Error())
		}
		s.torLastTry = time.Time{}
		s.syncTor()
		s.refreshView()
	})
}

// SetUIPrefs сохраняет язык интерфейса, тему и акцентный цвет.
func (s *Supervisor) SetUIPrefs(language, theme, accent string) {
	s.do(func() {
		next := s.settings
		next.Language = language
		next.Theme = theme
		next.Accent = accent
		s.settings = store.NormalizeSettings(next)
		if err := s.store.SaveSettings(s.settings); err != nil {
			s.log("error", fmt.Sprintf("не удалось сохранить настройки: %v", err))
		}
		s.refreshView()
	})
}

func (s *Supervisor) DeleteProfile(id string) {
	s.do(func() { s.deleteProfile(id) })
}

// ImportContent импортирует вставленный текст: конфиг WG/AWG, JSON Xray или одну share-ссылку.
func (s *Supervisor) ImportContent(name, text string) {
	s.do(func() {
		text = strings.TrimSpace(strings.TrimPrefix(text, "\ufeff"))
		if text == "" {
			s.toast("error", "Пустой конфиг")
			return
		}
		name = strings.TrimSpace(name)
		if name == "" {
			name = "Новый туннель"
		}
		engine := model.EngineXray
		if !(strings.HasPrefix(text, "{") || sub.IsShareURI(strings.SplitN(text, "\n", 2)[0])) {
			if lowerHasAWG(strings.ToLower(text)) {
				engine = model.EngineAmneziaWG
			} else {
				engine = model.EngineWireGuard
			}
		}
		req := SaveProfileRequest{Name: name, Engine: string(engine), Raw: text, Priority: s.nextPriority()}
		if err := s.saveProfile(req); err != nil {
			s.log("error", fmt.Sprintf("%s: %v", name, err))
			s.toast("error", err.Error())
			s.refreshView()
			return
		}
		s.toast("success", fmt.Sprintf("Сохранён «%s»", name))
	})
}
