package main

import (
	"embed"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io/fs"
	"log"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"sync/atomic"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"krilvox/internal/applog"
	"krilvox/internal/embedded"
	"krilvox/internal/model"
	"krilvox/internal/platform"
	"krilvox/internal/profiles"
	"krilvox/internal/store"
	"krilvox/internal/supervisor"
	"krilvox/internal/updater"
)

//go:embed all:frontend
var frontendAssets embed.FS

//go:embed assets/krilvox.png
var appIcon []byte

//go:embed assets/icon_64.png
var trayIcon []byte

// KVService — сервис, доступный из JS: wails.Call.ByName("main.KVService.Method", ...).
type KVService struct {
	sup *supervisor.Supervisor
	app *application.App
	win *application.WebviewWindow
}

func (t *KVService) GetState() model.BackendState { return t.sup.State() }
func (t *KVService) Select(id string)             { t.sup.Select(id) }
func (t *KVService) Refresh()                     { t.sup.Refresh() }
func (t *KVService) Connect(id string)            { t.sup.Connect(id) }
func (t *KVService) Disconnect(id string)         { t.sup.Disconnect(id) }
func (t *KVService) DisconnectAll()               { t.sup.DisconnectAll() }
func (t *KVService) ClearLogs()                   { t.sup.ClearLogs() }
func (t *KVService) DeleteProfile(id string)      { t.sup.DeleteProfile(id) }
func (t *KVService) SaveProfile(req supervisor.SaveProfileRequest) {
	t.sup.SaveProfile(req)
}
func (t *KVService) ImportContent(name, text string) { t.sup.ImportContent(name, text) }
func (t *KVService) SetSettings(killSwitch bool, manifestURL string) {
	t.sup.SetSettings(killSwitch, manifestURL)
}
func (t *KVService) SetAutoStart(enabled bool)  { t.sup.SetAutoStart(enabled) }
func (t *KVService) SetTorEnabled(enabled bool) { t.sup.SetTorEnabled(enabled) }
func (t *KVService) RefreshTor()                { t.sup.RefreshTor() }
func (t *KVService) SetUIPrefs(language, theme, accent string) {
	t.sup.SetUIPrefs(language, theme, accent)
}
func (t *KVService) CheckUpdates()                  { t.sup.CheckUpdates() }
func (t *KVService) InstallUpdate(component string) { t.sup.InstallUpdate(component) }
func (t *KVService) CheckAppUpdate()                { t.sup.CheckAppUpdate() }
func (t *KVService) Ping(id string) int             { return t.sup.Ping(id) }
func (t *KVService) RunSpeedTest()                  { t.sup.RunSpeedTest() }
func (t *KVService) InstallAppUpdate()              { t.sup.InstallAppUpdate() }
func (t *KVService) WindowMinimise() {
	if t.win != nil {
		t.win.Minimise()
	}
}
func (t *KVService) WindowToggleMaximise() {
	if t.win != nil {
		t.win.ToggleMaximise()
	}
}
func (t *KVService) WindowClose() {
	applog.Info("окно: скрываю в трей (кнопка окна)")
	if t.win != nil {
		t.win.Hide()
	}
}

// LogUIError пишет ошибку JavaScript из интерфейса в общий журнал.
func (t *KVService) LogUIError(kind, message, source, stack string) {
	applog.Error("UI-ошибка [%s]: %s (%s)\n%s", kind, message, source, stack)
}
func (t *KVService) OpenReleasePage(url string) {
	if !strings.HasPrefix(url, "https://github.com/krilvox/krilvox/") {
		return
	}
	if t.app != nil && t.app.Browser != nil {
		_ = t.app.Browser.OpenURL(url)
	}
}
func (t *KVService) CheckWSL() { t.sup.CheckWSL() }
func (t *KVService) AddSubscription(url, name string) {
	t.sup.AddSubscription(url, name)
}
func (t *KVService) RefreshSubscription(id string) { t.sup.RefreshSubscription(id) }
func (t *KVService) RefreshAllSubscriptions()      { t.sup.RefreshAllSubscriptions() }
func (t *KVService) DeleteSubscription(id string)  { t.sup.DeleteSubscription(id) }
func (t *KVService) SetSubscriptionAutoUpdate(id string, enabled bool) {
	t.sup.SetSubscriptionAutoUpdate(id, enabled)
}

// InstallArchiveData принимает ZIP движка из <input type=file> (base64).
func (t *KVService) InstallArchiveData(component, fileName, base64Data string) {
	if !updater.IsValidComponent(component) {
		return
	}
	data, err := base64.StdEncoding.DecodeString(base64Data)
	if err != nil {
		return
	}
	clean := filepath.Base(strings.ReplaceAll(fileName, `\`, "/"))
	if clean == "" || clean == "." || clean == "/" {
		clean = component + ".zip"
	}
	dest := filepath.Join(os.TempDir(), "krilvox-upload-"+clean)
	if err := os.WriteFile(dest, data, 0o600); err != nil {
		return
	}
	t.sup.InstallArchive(component, dest)
}

// InstallArchivePath — установка ZIP по локальному пути.
func (t *KVService) InstallArchivePath(component, path string) {
	t.sup.InstallArchive(component, strings.Trim(strings.TrimSpace(path), `"`))
}

// ImportFile импортирует конфиг или подписку из файла по пути.
func (t *KVService) ImportFile(path, engineHint string) {
	path = strings.Trim(strings.TrimSpace(path), `"`)
	t.sup.ImportFile(path, engineHint)
}

// PreviewProfile разбирает конфиг для предпросмотра в редакторе.
func (t *KVService) PreviewProfile(engine, raw string) string {
	kind := model.ParseEngine(engine)
	lower := strings.ToLower(raw)
	if engine == "" || engine == "auto" {
		switch {
		case strings.HasPrefix(strings.TrimSpace(raw), "{"):
			kind = model.EngineXray
		case strings.Contains(lower, "jc =") || strings.Contains(lower, "jmin =") || strings.Contains(lower, "s1 =") || strings.Contains(lower, "h1 ="):
			kind = model.EngineAmneziaWG
		default:
			kind = model.EngineWireGuard
		}
	}
	res := map[string]any{"ok": false, "engine": string(kind)}
	loaded, err := profiles.ParseForEngine(kind, raw)
	if err != nil {
		res["error"] = err.Error()
	} else {
		res["ok"] = true
		res["summary"] = loaded.SummaryLine()
		res["warnings"] = loaded.Warnings()
	}
	data, _ := json.Marshal(res)
	return string(data)
}

func (t *KVService) ReadLocalFile(path string) string {
	data, err := os.ReadFile(strings.Trim(strings.TrimSpace(path), `"`))
	if err != nil {
		return ""
	}
	return string(data)
}

func main() {
	args := os.Args[1:]
	for i, a := range args {
		if a == "--tunnel-service" {
			os.Exit(runTunnelService(args[i+1:]))
		}
	}
	if hasArg(args, "--version") || hasArg(args, "-V") {
		fmt.Println("Krilvox " + model.AppVersion)
		return
	}
	if hasArg(args, "--selftest") {
		fmt.Println(`{"ok":true,"engine":"go-amneziawg","ui":"wails-v3"}`)
		return
	}
	code := runApp(args)
	if code != 0 {
		applog.Write("ERROR", fmt.Sprintf("процесс завершён с кодом %d", code))
	}
	applog.Close()
	if code != 0 {
		os.Exit(code)
	}
}

func userLogDir() string {
	if cache, err := os.UserCacheDir(); err == nil && cache != "" {
		return filepath.Join(cache, "Krilvox", "logs")
	}
	return ""
}

// initLogging открывает основной журнал и пользовательскую копию, включает
// запись необработанных паник в crash.log. Возвращает каталог копии.
func initLogging(paths store.AppPaths) (primary, mirror, crash string) {
	primary = filepath.Join(paths.LogsDir(), "krilvox.log")
	var logs []string
	logs = append(logs, primary)
	if dir := userLogDir(); dir != "" && filepath.Clean(dir) != filepath.Clean(paths.LogsDir()) {
		mirror = filepath.Join(dir, "krilvox.log")
		logs = append(logs, mirror)
		crash = filepath.Join(dir, "crash.log")
	} else {
		crash = filepath.Join(paths.LogsDir(), "crash.log")
	}
	if err := applog.Init(logs...); err != nil {
		fmt.Fprintln(os.Stderr, "Krilvox: журнал недоступен:", err)
	}
	log.SetFlags(0)
	log.SetOutput(applog.Writer("std"))
	if err := applog.EnableCrashOutput(crash); err != nil {
		applog.Warn("не удалось включить запись аварийного вывода: %v", err)
	}
	return primary, mirror, crash
}

func runApp(args []string) (code int) {
	defer func() {
		if r := recover(); r != nil {
			applog.Error("ПАНИКА в main: %v\n%s", r, debug.Stack())
			code = 1
		}
	}()
	paths := store.Discover()
	primaryLog, mirrorLog, crashLog := initLogging(paths)
	exe, _ := os.Executable()
	applog.Info("===== Krilvox %s: старт (pid %d, %s/%s, права администратора=%v) =====",
		model.AppVersion, os.Getpid(), runtime.GOOS, runtime.GOARCH, platform.IsAdmin())
	applog.Info("исполняемый файл: %s; аргументы: %q", exe, args)
	applog.Info("данные: %s; журнал: %s; копия: %s; аварии: %s", paths.Root, primaryLog, mirrorLog, crashLog)
	if err := embedded.Extract(paths); err != nil {
		applog.Error("не удалось распаковать встроенные движки: %v", err)
	}
	sup := supervisor.New(paths)
	uiSettings := store.New(paths).LoadSettings()
	winTheme := application.Light
	winBg := application.NewRGB(244, 245, 247)
	if uiSettings.Theme == "dark" {
		winTheme = application.Dark
		winBg = application.NewRGB(15, 18, 22)
	}

	webFS, err := fs.Sub(frontendAssets, "frontend")
	if err != nil {
		applog.Error("интерфейс недоступен: %v", err)
		return 1
	}
	svc := &KVService{sup: sup}
	var mainWin *application.WebviewWindow
	app := application.New(application.Options{
		Name:        "Krilvox",
		Description: "WireGuard, AmneziaWG 3.1 и Xray в одном окне",
		Icon:        appIcon,
		Logger:      applog.Slog(),
		LogLevel:    slog.LevelInfo,
		Windows: application.WindowsOptions{
			// Закрытие окна сворачивает приложение в трей; выход — из меню трея.
			DisableQuitOnLastWindowClosed: true,
		},
		SingleInstance: &application.SingleInstanceOptions{
			// Второй экземпляр не должен трогать службы и адаптеры первого.
			UniqueID: "ru.krilvox.app",
			OnSecondInstanceLaunch: func(application.SecondInstanceData) {
				applog.Info("запущен второй экземпляр — показываю окно")
				if mainWin != nil {
					mainWin.Show()
					mainWin.Focus()
				}
			},
		},
		Services: []application.Service{
			application.NewService(svc),
		},
		Assets: application.AssetOptions{
			Handler: application.AssetFileServerFS(webFS),
		},
	})
	app.Event.OnApplicationEvent(events.Common.ApplicationStarted, func(*application.ApplicationEvent) {
		applog.Info("UI: приложение запущено")
	})
	app.Event.OnApplicationEvent(events.Windows.APMSuspend, func(*application.ApplicationEvent) {
		applog.Info("система: переход в сон")
	})
	app.Event.OnApplicationEvent(events.Windows.APMResumeSuspend, func(*application.ApplicationEvent) {
		applog.Info("система: выход из сна")
	})
	app.Event.OnApplicationEvent(events.Windows.APMResumeAutomatic, func(*application.ApplicationEvent) {
		applog.Info("система: автоматическое пробуждение")
	})
	svc.app = app
	sup.OnUpdate(func(st model.BackendState) {
		app.Event.Emit("state", st)
	})
	win := app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title:              "Krilvox",
		Width:              920,
		Height:             700,
		MinWidth:           600,
		MinHeight:          480,
		BackgroundColour:   winBg,
		ZoomControlEnabled: false,
		DevToolsEnabled:    false,
		Frameless:          true,
		Windows: application.WindowsWindow{
			Theme: winTheme,
		},
	})

	mainWin = win
	svc.win = win
	var quitting atomic.Bool
	sup.SetOnQuit(func() {
		applog.Info("самообновление: закрываю приложение для перезапуска")
		quitting.Store(true)
		app.Quit()
	})
	// Крестик окна прячет окно: туннели и супервизор продолжают работать в фоне.
	win.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) {
		if quitting.Load() {
			applog.Info("окно: закрытие при выходе")
			return
		}
		applog.Info("окно: нажато закрытие — скрываю в трей")
		win.Hide()
		e.Cancel()
	})
	win.RegisterHook(events.Common.WindowShow, func(*application.WindowEvent) {
		applog.Info("окно: показано")
	})
	win.RegisterHook(events.Common.WindowHide, func(*application.WindowEvent) {
		applog.Info("окно: скрыто")
	})
	win.RegisterHook(events.Common.WindowMinimise, func(*application.WindowEvent) {
		applog.Info("окно: свёрнуто")
	})
	win.RegisterHook(events.Common.WindowUnMinimise, func(*application.WindowEvent) {
		applog.Info("окно: восстановлено")
	})

	tray := app.SystemTray.New()
	tray.SetIcon(trayIcon)
	tray.SetTooltip("Krilvox")
	trayMenu := app.NewMenu()
	trayMenu.Add("Открыть Krilvox").OnClick(func(*application.Context) {
		applog.Info("трей: «Открыть Krilvox»")
		win.Show()
		win.Focus()
	})
	trayMenu.AddSeparator()
	trayMenu.Add("Выход").OnClick(func(*application.Context) {
		applog.Info("трей: «Выход» — завершаю приложение")
		quitting.Store(true)
		app.Quit()
	})
	tray.SetMenu(trayMenu)
	showWindow := func() {
		applog.Info("трей: клик по значку — показываю окно")
		win.Show()
		win.Focus()
	}
	tray.OnClick(showWindow)
	tray.OnDoubleClick(showWindow)

	win.Show()
	sup.StartBackground()
	applog.Info("UI: запускаю цикл приложения")
	if err := app.Run(); err != nil {
		applog.Error("UI: цикл приложения завершился с ошибкой: %v", err)
		return 1
	}
	applog.Info("UI: цикл приложения завершён — останавливаю супервизор")
	sup.Shutdown()
	applog.Info("===== Krilvox %s: штатное завершение =====", model.AppVersion)
	return 0
}

func hasArg(args []string, want string) bool {
	for _, a := range args {
		if a == want {
			return true
		}
	}
	return false
}
