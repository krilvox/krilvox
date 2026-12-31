package main

import (
	"embed"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"krilvox/internal/embedded"
	"krilvox/internal/model"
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
	if t.win != nil {
		t.win.Hide()
	}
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
		fmt.Println("Krilvox " + model.AppVersion + " (Go, Wails v3)")
		return
	}
	if hasArg(args, "--selftest") {
		fmt.Println(`{"ok":true,"engine":"go-amneziawg","ui":"wails-v3"}`)
		return
	}
	paths := store.Discover()
	if err := embedded.Extract(paths); err != nil {
		fmt.Fprintln(os.Stderr, "Krilvox: не удалось распаковать встроенные движки:", err)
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
		fmt.Fprintln(os.Stderr, "Krilvox:", err)
		os.Exit(1)
	}
	svc := &KVService{sup: sup}
	var mainWin *application.WebviewWindow
	app := application.New(application.Options{
		Name:        "Krilvox",
		Description: "WireGuard, AmneziaWG 3.1 и Xray в одном окне",
		Icon:        appIcon,
		Windows: application.WindowsOptions{
			// Закрытие окна сворачивает приложение в трей; выход — из меню трея.
			DisableQuitOnLastWindowClosed: true,
		},
		SingleInstance: &application.SingleInstanceOptions{
			// Второй экземпляр не должен трогать службы и адаптеры первого.
			UniqueID: "ru.krilvox.app",
			OnSecondInstanceLaunch: func(application.SecondInstanceData) {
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
		quitting.Store(true)
		app.Quit()
	})
	// Крестик окна прячет окно: туннели и супервизор продолжают работать в фоне.
	win.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) {
		if quitting.Load() {
			return
		}
		win.Hide()
		e.Cancel()
	})

	tray := app.SystemTray.New()
	tray.SetIcon(trayIcon)
	tray.SetTooltip("Krilvox")
	trayMenu := app.NewMenu()
	trayMenu.Add("Открыть Krilvox").OnClick(func(*application.Context) {
		win.Show()
		win.Focus()
	})
	trayMenu.AddSeparator()
	trayMenu.Add("Выход").OnClick(func(*application.Context) {
		quitting.Store(true)
		app.Quit()
	})
	tray.SetMenu(trayMenu)
	showWindow := func() {
		win.Show()
		win.Focus()
	}
	tray.OnClick(showWindow)
	tray.OnDoubleClick(showWindow)

	win.Show()
	sup.StartBackground()
	if err := app.Run(); err != nil {
		fmt.Fprintln(os.Stderr, "Krilvox:", err)
		os.Exit(1)
	}
	sup.Shutdown()
}

func hasArg(args []string, want string) bool {
	for _, a := range args {
		if a == want {
			return true
		}
	}
	return false
}
