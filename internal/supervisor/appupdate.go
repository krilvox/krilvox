package supervisor

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"krilvox/internal/applog"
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
			var rel *updater.AppRelease
			err := applog.Run("appupdate.check", func() error {
				var err error
				rel, err = updater.FetchLatestAppRelease()
				return err
			})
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
	s.latestRelease = rel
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

// updateLaunchScript возвращает PowerShell-команду, которая ждёт выхода
// приложения и запускает установщик в тихом режиме. Путь передаётся в
// одинарных кавычках, поэтому пробелы и спецсимволы не ломают запуск.
func updateLaunchScript(file string) string {
	quoted := strings.ReplaceAll(file, "'", "''")
	return fmt.Sprintf("Start-Sleep -Seconds 3; Start-Process -FilePath '%s' -ArgumentList '/S'", quoted)
}

func normalizeVersion(tag string) string {
	return strings.TrimPrefix(strings.TrimSpace(tag), "v")
}

// InstallAppUpdate скачивает и устанавливает обновление Krilvox, затем перезапускает приложение.
func (s *Supervisor) InstallAppUpdate() {
	s.do(func() {
		if s.state.AppUpdateInstalling {
			return
		}
		if !s.state.UpdateAvailable {
			s.toast("warning", "Обновление не требуется")
			return
		}
		s.state.AppUpdateInstalling = true
		s.state.AppUpdateStage = "download"
		s.state.AppUpdateProgress = 0
		s.state.AppUpdateStatus = "Загрузка обновления…"
		rel := s.latestRelease
		s.publish()
		applog.Go("appupdate.download", func() { s.downloadAndInstallApp(rel) })
	})
}

func (s *Supervisor) appUpdateProgress(progress float64, stage, status string) {
	s.do(func() {
		s.state.AppUpdateProgress = progress
		if stage != "" {
			s.state.AppUpdateStage = stage
		}
		if status != "" {
			s.state.AppUpdateStatus = status
		}
		s.publish()
	})
}

func (s *Supervisor) failAppUpdate(msg string) {
	s.do(func() {
		s.state.AppUpdateInstalling = false
		s.state.AppUpdateStage = "error"
		s.state.AppUpdateStatus = "Ошибка: " + msg
		s.toast("error", "Обновление Krilvox: "+msg)
		s.log("error", "обновление Krilvox: "+msg)
		s.publish()
	})
}

func (s *Supervisor) downloadAndInstallApp(rel *updater.AppRelease) {
	if rel == nil {
		r, err := updater.FetchLatestAppRelease()
		if err != nil {
			s.failAppUpdate(err.Error())
			return
		}
		rel = r
	}
	url := rel.AssetDownloadURL(runtime.GOOS, runtime.GOARCH)
	if url == "" {
		if runtime.GOOS == "windows" {
			url = rel.SetupDownloadURL()
		}
	}
	if url == "" || !strings.HasPrefix(url, "https://github.com/krilvox/krilvox/") {
		s.failAppUpdate("нет файла обновления для этой платформы")
		return
	}
	client := &http.Client{Timeout: 15 * time.Minute}
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		s.failAppUpdate(err.Error())
		return
	}
	req.Header.Set("User-Agent", "Krilvox/"+model.AppVersion)
	resp, err := client.Do(req)
	if err != nil {
		s.failAppUpdate(err.Error())
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		s.failAppUpdate(fmt.Sprintf("HTTP %d", resp.StatusCode))
		return
	}
	ext := filepath.Ext(strings.SplitN(url, "?", 2)[0])
	if ext == "" {
		ext = ".bin"
	}
	tmp, err := os.CreateTemp("", "krilvox-update-*"+ext)
	if err != nil {
		s.failAppUpdate(err.Error())
		return
	}
	tmpName := tmp.Name()
	total := resp.ContentLength
	buf := make([]byte, 64*1024)
	var written int64
	last := time.Now()
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			if _, werr := tmp.Write(buf[:n]); werr != nil {
				_ = tmp.Close()
				_ = os.Remove(tmpName)
				s.failAppUpdate(werr.Error())
				return
			}
			written += int64(n)
			if total > 0 && time.Since(last) > 180*time.Millisecond {
				last = time.Now()
				s.appUpdateProgress(float64(written)/float64(total), "download", "Загрузка обновления…")
			}
		}
		if rerr != nil {
			if rerr != io.EOF {
				_ = tmp.Close()
				_ = os.Remove(tmpName)
				s.failAppUpdate(rerr.Error())
				return
			}
			break
		}
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		s.failAppUpdate(err.Error())
		return
	}
	if written < 1024 {
		_ = os.Remove(tmpName)
		s.failAppUpdate("пустой файл обновления")
		return
	}
	s.installDownloadedUpdate(tmpName)
}

func (s *Supervisor) installDownloadedUpdate(file string) {
	switch runtime.GOOS {
	case "windows":
		s.appUpdateProgress(1, "install", "Установка обновления…")
		// Даём интерфейсу показать статус, затем выходим и запускаем установщик.
		if err := startHiddenPowerShell(updateLaunchScript(file)); err != nil {
			s.failAppUpdate(err.Error())
			return
		}
		if s.onQuit != nil {
			time.Sleep(700 * time.Millisecond)
			s.onQuit()
		}
	case "linux":
		exe, err := os.Executable()
		if err != nil {
			s.failAppUpdate(err.Error())
			return
		}
		if resolved, err := filepath.EvalSymlinks(exe); err == nil {
			exe = resolved
		}
		if err := os.Chmod(file, 0o755); err != nil {
			s.failAppUpdate(err.Error())
			return
		}
		if err := os.Rename(file, exe); err != nil {
			s.failAppUpdate(err.Error())
			return
		}
		s.appUpdateProgress(1, "done", "")
		if err := exec.Command(exe).Start(); err != nil {
			s.failAppUpdate(err.Error())
			return
		}
		if s.onQuit != nil {
			s.onQuit()
		}
	case "darwin":
		s.appUpdateProgress(1, "done", "")
		if err := exec.Command("open", file).Start(); err != nil {
			s.failAppUpdate(err.Error())
		}
	default:
		s.failAppUpdate("автоустановка не поддерживается на этой платформе")
	}
}
