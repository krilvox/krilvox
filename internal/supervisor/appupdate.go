package supervisor

import (
	"fmt"
	"strings"

	"krilvox/internal/model"
	"krilvox/internal/updater"
)

// CheckAppUpdate запускает ручную проверку обновления Krilvox.
func (s *Supervisor) CheckAppUpdate() { s.checkAppUpdate(false) }

func (s *Supervisor) checkAppUpdate(silent bool) {
	s.do(func() {
		if !silent || s.state.AppUpdateBusy {
			s.state.AppUpdateBusy = true
			s.state.AppUpdateStatus = "Проверка обновлений Krilvox…"
			s.publish()
		}
		go func() {
			rel, err := updater.FetchLatestAppRelease()
			s.do(func() { s.finishAppUpdate(rel, err, silent) })
		}()
	})
}

func (s *Supervisor) finishAppUpdate(rel *updater.AppRelease, err error, silent bool) {
	s.state.AppUpdateBusy = false
	if err != nil {
		if !silent {
			s.log("error", "проверка обновлений Krilvox: "+err.Error())
			s.state.AppUpdateStatus = "Ошибка: " + err.Error()
			s.toast("error", "Обновление Krilvox: "+err.Error())
			s.refreshView()
		}
		return
	}
	latest := normalizeVersion(rel.TagName)
	s.state.LatestVersion = latest
	s.state.ReleaseURL = rel.HTMLURL
	s.state.ReleaseDownloadURL = rel.SetupDownloadURL()
	s.state.UpdateAvailable = updater.IsNewerVersion(model.AppVersion, latest)
	if s.state.UpdateAvailable {
		s.state.AppUpdateStatus = fmt.Sprintf("Доступна версия %s", latest)
		msg := fmt.Sprintf("доступно обновление Krilvox %s (установлена %s)", latest, model.AppVersion)
		s.log("info", msg)
		if !silent {
			s.toast("info", fmt.Sprintf("Доступно обновление Krilvox %s", latest))
		}
	} else {
		s.state.AppUpdateStatus = fmt.Sprintf("Установлена последняя версия (%s)", model.AppVersion)
		if !silent {
			s.log("info", "обновления Krilvox: установлена последняя версия ("+model.AppVersion+")")
			s.toast("success", "Установлена последняя версия Krilvox")
		}
	}
	s.refreshView()
}

func normalizeVersion(tag string) string {
	return strings.TrimPrefix(strings.TrimSpace(tag), "v")
}
