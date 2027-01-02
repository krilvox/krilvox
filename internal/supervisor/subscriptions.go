package supervisor

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"krilvox/internal/applog"
	"krilvox/internal/model"
	"krilvox/internal/profiles"
	"krilvox/internal/store"
	"krilvox/internal/sub"
	"krilvox/internal/xraycfg"
)

const subscriptionRefreshSecs = 6 * 3600

func newSubscriptionID() string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return "s-" + hex.EncodeToString(b[:])
}

func normalizeSubscriptionURL(raw string) (urlStr string, isLocal bool, err error) {
	u := strings.TrimSpace(raw)
	if u == "" {
		return "", false, fmt.Errorf("укажите URL подписки")
	}
	low := strings.ToLower(u)
	if strings.HasPrefix(low, "http://") || strings.HasPrefix(low, "https://") {
		return u, false, nil
	}
	path := strings.TrimPrefix(u, "file://")
	if st, e := os.Stat(path); e == nil && !st.IsDir() {
		return u, true, nil
	}
	return "", false, fmt.Errorf("URL подписки должен начинаться с http:// или https:// (либо это путь к локальному файлу)")
}

func inferSubscriptionName(u string) string {
	if strings.HasPrefix(u, "http://") || strings.HasPrefix(u, "https://") {
		if parsed, err := url.Parse(u); err == nil && parsed.Hostname() != "" {
			return parsed.Hostname()
		}
	}
	base := filepath.Base(strings.TrimPrefix(u, "file://"))
	ext := filepath.Ext(base)
	if ext != "" {
		base = strings.TrimSuffix(base, ext)
	}
	if strings.TrimSpace(base) == "" {
		return "Подписка"
	}
	return base
}

// loadHWID возвращает стабильный идентификатор устройства для заголовка x-hwid
// (многие панели отдают подписку только клиентам Happ с этими заголовками).
func (s *Supervisor) loadHWID() string {
	path := s.paths.StateFile("hwid.txt")
	if b, err := os.ReadFile(path); err == nil {
		if v := strings.TrimSpace(string(b)); len(v) >= 16 {
			return v
		}
	}
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	id := fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
	_ = os.MkdirAll(filepath.Dir(path), 0o700)
	_ = os.WriteFile(path, []byte(id), 0o600)
	return id
}

func (s *Supervisor) fetchSubscriptionBody(u string) (string, error) {
	const maxBytes = 8 * 1024 * 1024
	if strings.HasPrefix(u, "http://") || strings.HasPrefix(u, "https://") {
		req, err := http.NewRequest(http.MethodGet, u, nil)
		if err != nil {
			return "", err
		}
		// Заголовки клиента Happ: панели по ним отдают список серверов
		// (JSON-массив Xray-конфигов), а без них — заглушку «Приложение не
		// поддерживается».
		req.Header.Set("User-Agent", "Happ/2.9.1")
		req.Header.Set("Accept", "*/*")
		req.Header.Set("x-hwid", s.hwid)
		req.Header.Set("x-device-os", "Windows")
		req.Header.Set("x-ver-os", "11")
		req.Header.Set("x-device-model", "PC")
		req.Header.Set("x-ver-core", "2.9.1")
		client := &http.Client{Timeout: 30 * time.Second}
		resp, err := client.Do(req)
		if err != nil {
			return "", err
		}
		defer resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return "", fmt.Errorf("сервер подписки вернул HTTP %d", resp.StatusCode)
		}
		data, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
		if err != nil {
			return "", err
		}
		if len(data) > maxBytes {
			return "", fmt.Errorf("ответ подписки слишком большой")
		}
		return string(data), nil
	}
	path := strings.TrimPrefix(u, "file://")
	st, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	if st.Size() > maxBytes {
		return "", fmt.Errorf("файл подписки слишком большой")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

func (s *Supervisor) AddSubscription(rawURL, name string) {
	s.do(func() {
		urlStr, isLocal, err := normalizeSubscriptionURL(rawURL)
		if err != nil {
			s.log("error", "подписка: "+err.Error())
			s.toast("error", err.Error())
			return
		}
		for _, sub := range s.subscriptions {
			if sub.URL == urlStr {
				s.toast("info", "Такая подписка уже добавлена")
				return
			}
		}
		s.addSubscription(urlStr, name, !isLocal)
	})
}

func (s *Supervisor) addSubscription(urlStr, name string, autoUpdate bool) {
	urlStr = strings.TrimSpace(urlStr)
	if _, _, err := normalizeSubscriptionURL(urlStr); err != nil {
		s.log("error", "подписка: "+err.Error())
		s.toast("error", err.Error())
		return
	}
	name = strings.TrimSpace(name)
	if name == "" {
		name = inferSubscriptionName(urlStr)
	}
	id := newSubscriptionID()
	s.subscriptions = append(s.subscriptions, store.SubscriptionMeta{
		ID: id, Name: name, URL: urlStr, ProfileIDs: []string{},
		AutoUpdate: autoUpdate,
	})
	if err := s.store.SaveSubscriptions(s.subscriptions); err != nil {
		s.log("error", fmt.Sprintf("не удалось сохранить подписку: %v", err))
	}
	s.log("info", fmt.Sprintf("добавлена подписка «%s»: %s", name, urlStr))
	s.startSubscriptionFetch(id, name, urlStr)
	s.refreshView()
}

func (s *Supervisor) startSubscriptionFetch(id, name, urlStr string) {
	if s.fetchingSubs[id] {
		return
	}
	s.fetchingSubs[id] = true
	s.refreshView()
	go func() {
		var body string
		err := applog.Run("subscription.fetch", func() error {
			var err error
			body, err = s.fetchSubscriptionBody(urlStr)
			return err
		})
		s.do(func() { s.finishSubscriptionFetch(id, name, urlStr, body, err) })
	}()
}

func (s *Supervisor) finishSubscriptionFetch(id, name, urlStr, body string, fetchErr error) {
	delete(s.fetchingSubs, id)
	idx := -1
	for i := range s.subscriptions {
		if s.subscriptions[i].ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		s.refreshView()
		return
	}
	if fetchErr != nil {
		s.subscriptions[idx].LastError = fetchErr.Error()
		_ = s.store.SaveSubscriptions(s.subscriptions)
		s.log("error", fmt.Sprintf("подписка «%s»: %v", name, fetchErr))
		s.toast("error", fmt.Sprintf("Подписка «%s»: %v", name, fetchErr))
		s.refreshView()
		return
	}
	entries, err := sub.ParseSubscription(body)
	if err != nil {
		s.subscriptions[idx].LastError = err.Error()
		_ = s.store.SaveSubscriptions(s.subscriptions)
		s.log("error", fmt.Sprintf("подписка «%s»: %v", name, err))
		s.toast("error", fmt.Sprintf("Подписка «%s»: %v", name, err))
		s.refreshView()
		return
	}
	// Существующие профили этой подписки по ключу.
	existing := map[string]*profiles.Loaded{}
	for _, p := range s.profiles {
		if p.Meta.SubscriptionID == id {
			existing[p.Meta.SubscriptionKey] = p
		}
	}
	matchedKeys := map[string]bool{}
	var toDisconnect []string
	var keep []*profiles.Loaded
	// Оставляем профили других подписок и обычные.
	for _, p := range s.profiles {
		if p.Meta.SubscriptionID == id {
			continue
		}
		keep = append(keep, p)
	}
	now := store.NowUnix()
	nextPrio := s.nextPriority()
	var added, updated int
	for _, e := range entries {
		pretty, _ := xraycfg.MarshalPretty(e.Config)
		raw := string(pretty)
		if old, ok := existing[e.Key]; ok {
			matchedKeys[e.Key] = true
			if old.Raw != raw {
				if _, running := s.running[old.Meta.ID]; running {
					toDisconnect = append(toDisconnect, old.Meta.ID)
				}
				old.Raw = raw
				old.Xray = e.Config
				old.Meta.UpdatedAt = now
				_ = s.store.SaveProfile(old.Meta, raw)
				updated++
			}
			keep = append(keep, old)
			continue
		}
		meta := model.ProfileMeta{
			ID: profiles.NewID(), Name: e.Name, Engine: model.EngineXray, Priority: nextPrio,
			SubscriptionID: id, SubscriptionKey: e.Key, CreatedAt: now, UpdatedAt: now,
		}
		nextPrio++
		loaded := &profiles.Loaded{Meta: meta, Raw: raw, Xray: e.Config}
		if err := s.store.SaveProfile(meta, raw); err != nil {
			s.log("error", fmt.Sprintf("не удалось сохранить %s: %v", e.Name, err))
			continue
		}
		keep = append(keep, loaded)
		added++
	}
	// Удаляем исчезнувшие серверы.
	var stale []string
	for key, old := range existing {
		if !matchedKeys[key] {
			stale = append(stale, old.Meta.ID)
		}
	}
	sort.Strings(stale)
	sort.Strings(toDisconnect)
	for _, pid := range append(toDisconnect, stale...) {
		if _, running := s.running[pid]; running {
			s.disconnectProfile(pid)
		}
	}
	for _, pid := range stale {
		_ = s.store.DeleteProfile(pid)
		delete(s.errors, pid)
		delete(s.trafficPrev, pid)
		delete(s.trafficSpeed, pid)
		delete(s.trafficHistory, pid)
	}
	if len(stale) > 0 {
		filtered := keep[:0]
		for _, p := range keep {
			if !contains(stale, p.Meta.ID) {
				filtered = append(filtered, p)
			}
		}
		keep = filtered
	}
	sort.SliceStable(keep, func(i, j int) bool {
		if keep[i].Meta.Priority != keep[j].Meta.Priority {
			return keep[i].Meta.Priority < keep[j].Meta.Priority
		}
		return keep[i].Meta.Name < keep[j].Meta.Name
	})
	s.profiles = keep
	var ids []string
	for _, p := range keep {
		if p.Meta.SubscriptionID == id {
			ids = append(ids, p.Meta.ID)
		}
	}
	for i := range s.subscriptions {
		if s.subscriptions[i].ID == id {
			s.subscriptions[i].ProfileIDs = ids
			s.subscriptions[i].LastUpdated = now
			s.subscriptions[i].LastError = ""
		}
	}
	_ = s.store.SaveSubscriptions(s.subscriptions)
	s.log("info", fmt.Sprintf("подписка «%s» обновлена: серверов — %d (+%d, изменено %d, удалено %d)",
		name, len(entries), added, updated, len(stale)))
	s.toast("success", fmt.Sprintf("Подписка «%s»: серверов — %d", name, len(entries)))
	s.refreshView()
}

func (s *Supervisor) RefreshSubscription(id string) {
	s.do(func() {
		for _, sub := range s.subscriptions {
			if sub.ID == id {
				s.startSubscriptionFetch(sub.ID, sub.Name, sub.URL)
				return
			}
		}
	})
}

func (s *Supervisor) RefreshAllSubscriptions() {
	s.do(func() {
		for _, sub := range s.subscriptions {
			s.startSubscriptionFetch(sub.ID, sub.Name, sub.URL)
		}
	})
}

func (s *Supervisor) DeleteSubscription(id string) {
	s.do(func() {
		idx := -1
		for i := range s.subscriptions {
			if s.subscriptions[i].ID == id {
				idx = i
				break
			}
		}
		if idx < 0 {
			return
		}
		name := s.subscriptions[idx].Name
		var keep []*profiles.Loaded
		for _, p := range s.profiles {
			if p.Meta.SubscriptionID == id {
				if _, running := s.running[p.Meta.ID]; running {
					s.disconnectProfile(p.Meta.ID)
				}
				_ = s.store.DeleteProfile(p.Meta.ID)
				delete(s.errors, p.Meta.ID)
				delete(s.trafficPrev, p.Meta.ID)
				delete(s.trafficSpeed, p.Meta.ID)
				delete(s.trafficHistory, p.Meta.ID)
				continue
			}
			keep = append(keep, p)
		}
		s.profiles = keep
		s.subscriptions = append(s.subscriptions[:idx], s.subscriptions[idx+1:]...)
		_ = s.store.SaveSubscriptions(s.subscriptions)
		s.log("info", fmt.Sprintf("подписка «%s» удалена", name))
		s.refreshView()
	})
}

func (s *Supervisor) SetSubscriptionAutoUpdate(id string, enabled bool) {
	s.do(func() {
		for i := range s.subscriptions {
			if s.subscriptions[i].ID == id {
				s.subscriptions[i].AutoUpdate = enabled
				_ = s.store.SaveSubscriptions(s.subscriptions)
				s.refreshView()
				return
			}
		}
	})
}

func (s *Supervisor) refreshStaleSubscriptions() {
	if len(s.subscriptions) == 0 {
		return
	}
	now := time.Now().Unix()
	for _, sub := range s.subscriptions {
		if !sub.AutoUpdate {
			continue
		}
		if sub.LastUpdated != 0 && now-sub.LastUpdated <= subscriptionRefreshSecs {
			continue
		}
		s.startSubscriptionFetch(sub.ID, sub.Name, sub.URL)
	}
}
