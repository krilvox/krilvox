package supervisor

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"krilvox/internal/applog"
	"krilvox/internal/engine"
	"krilvox/internal/model"
	"krilvox/internal/platform"
	"krilvox/internal/updater"
)

func (s *Supervisor) CheckWSL() {
	s.do(func() {
		s.state.Wsl = platform.ProbeWSL()
		s.updateWslHostIP()
		s.refreshView()
	})
}

func (s *Supervisor) CheckUpdates() {
	s.do(func() {
		urlStr := strings.TrimSpace(s.settings.ManifestURL)
		s.state.UpdateBusy = true
		s.state.UpdateStatus = "Проверка манифеста обновлений…"
		s.publish()
		go func() {
			var manifest *updater.Manifest
			err := applog.Run("updates.manifest", func() error {
				var err error
				manifest, err = updater.FetchManifest(urlStr)
				return err
			})
			s.do(func() { s.finishCheckUpdates(manifest, err) })
		}()
	})
}

func (s *Supervisor) finishCheckUpdates(manifest *updater.Manifest, err error) {
	s.state.UpdateBusy = false
	if err != nil {
		s.log("error", "проверка обновлений: "+err.Error())
		s.state.UpdateStatus = "Ошибка: " + err.Error()
		s.toast("error", "Обновления: "+err.Error())
		s.refreshView()
		return
	}
	var parts []string
	for _, c := range updater.Components {
		rel, ok := manifest.Components[c.ID]
		if !ok {
			continue
		}
		cur := "не установлено"
		if inst := updater.InstalledEngineInfo(s.paths, c.ID); inst.Version != "" {
			cur = inst.Version
		}
		if c.ID == "awg" || c.ID == "wg" {
			cur = engine.BundledAWGVersion + " (встроен)"
		}
		status := "актуально"
		if cur != rel.Version && !strings.Contains(cur, rel.Version) {
			status = fmt.Sprintf("доступно %s → %s", cur, rel.Version)
		}
		parts = append(parts, fmt.Sprintf("%s: %s", c.Title, status))
	}
	text := strings.Join(parts, " · ")
	if len(parts) == 0 {
		text = "В манифесте нет компонентов awg/wg/xray"
	}
	s.log("info", "обновления: "+text)
	s.state.UpdateStatus = text
	s.manifest = manifest
	s.toast("success", "Манифест обновлений получен")
	s.refreshView()
}

func (s *Supervisor) uninstallActiveFor(component string) {
	var ids []string
	for id, r := range s.running {
		if component == "xray" && r.Engine == model.EngineXray {
			ids = append(ids, id)
		}
	}
	for _, id := range ids {
		s.disconnectProfile(id)
	}
}

func (s *Supervisor) InstallUpdate(component string) {
	s.do(func() {
		if !updater.IsValidComponent(component) {
			return
		}
		var rel *updater.ComponentRelease
		if s.manifest != nil {
			if r, ok := s.manifest.Components[component]; ok {
				rel = &r
			}
		}
		if rel == nil {
			s.toast("warning", "Сначала проверьте обновления (манифест не загружен)")
			return
		}
		s.uninstallActiveFor(component)
		s.state.UpdateBusy = true
		s.state.UpdateStatus = "Установка " + updater.ComponentTitle(component) + "…"
		s.publish()
		r := *rel
		go func() {
			tmp := filepath.Join(os.TempDir(), fmt.Sprintf("krilvox-%s-%s.zip", component, r.Version))
			var inst updater.InstalledEngine
			err := applog.Run("updates.install", func() error {
				err := updater.DownloadFile(r.URL, tmp)
				if err == nil {
					inst, err = updater.InstallArchive(s.paths, component, tmp, r.SHA256, r.Version)
					_ = os.Remove(tmp)
				}
				return err
			})
			s.do(func() {
				s.state.UpdateBusy = false
				if err != nil {
					s.log("error", fmt.Sprintf("обновление %s: %v", component, err))
					s.state.UpdateStatus = "Ошибка: " + err.Error()
					s.toast("error", "Обновление: "+err.Error())
				} else {
					msg := fmt.Sprintf("%s обновлён до %s", updater.ComponentTitle(component), inst.Version)
					s.log("info", msg)
					s.state.UpdateStatus = msg
					s.toast("success", msg)
					s.engine.Refresh()
				}
				s.refreshView()
			})
		}()
	})
}

func (s *Supervisor) InstallArchive(component, path string) {
	s.do(func() {
		if !updater.IsValidComponent(component) {
			s.toast("error", "Неизвестный компонент движка")
			return
		}
		s.uninstallActiveFor(component)
		inst, err := updater.InstallArchive(s.paths, component, path, "", "")
		if err != nil {
			s.log("error", fmt.Sprintf("установка %s: %v", updater.ComponentTitle(component), err))
			s.toast("error", "Установка: "+err.Error())
		} else {
			msg := fmt.Sprintf("%s установлен: %s", updater.ComponentTitle(component), inst.Version)
			s.log("info", msg)
			s.toast("success", msg)
			s.engine.Refresh()
		}
		s.refreshView()
	})
}
