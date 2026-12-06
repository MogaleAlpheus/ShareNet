// Command sharenet-desktop is the native ShareNet window. It runs as the
// desktop user and asks a small root helper (started with pkexec on the first
// privileged action) to create the tunnel. Keeping WebKit and the tray in the
// user session is what makes the window work on Wayland and KDE.
package main

import (
	"context"
	"embed"
	"errors"
	"os"
	"sync"

	"github.com/MogaleAlpheus/ShareNet/linux/internal/engine"
	"github.com/MogaleAlpheus/ShareNet/linux/internal/helper"
	"github.com/MogaleAlpheus/ShareNet/linux/internal/instance"
	"github.com/MogaleAlpheus/ShareNet/linux/internal/logx"
	"github.com/MogaleAlpheus/ShareNet/linux/internal/settings"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/menu"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/runtime"
)

//go:embed all:frontend/dist
var assets embed.FS

// Version is shown in the window footer.
var Version = "0.1.0"

// errAppClosing stops a helper launch that finishes after the window closed.
var errAppClosing = errors.New("ShareNet is closing")

// App is the unprivileged half of the client.
type App struct {
	ctx      context.Context
	logger   *logx.Logger
	settings *settings.Store

	mu      sync.Mutex
	process *helper.Process
	closed  bool

	startMu sync.Mutex

	lock *instance.Lock
	tray *tray
}

// NewApp creates the application state.
func NewApp() *App {
	return &App{}
}

// startup is called by Wails when the window is ready.
func (a *App) startup(ctx context.Context) {
	a.ctx = ctx

	logger, err := logx.New(false, "")
	if err != nil {
		println("Logger error:", err.Error())
		os.Exit(1)
	}
	a.logger = logger
	a.settings = settings.Load()

	// Only one window may run. The helper keeps its own "session" lock for the
	// tunnel, so this lock is separate and held by the unprivileged UI.
	lock, err := instance.Acquire("desktop")
	if err != nil {
		logger.Error("%v", err)
		_, _ = runtime.MessageDialog(ctx, runtime.MessageDialogOptions{
			Type:    runtime.ErrorDialog,
			Title:   "ShareNet",
			Message: err.Error(),
		})
		runtime.Quit(ctx)
		return
	}
	a.lock = lock

	// The tray icon is optional: a desktop without a StatusNotifier host (for
	// example stock GNOME without the AppIndicator extension) simply has none.
	a.tray = newTray(trayCallbacks{
		Show: func() {
			runtime.WindowUnminimise(ctx)
			runtime.WindowShow(ctx)
		},
		Disconnect: func() { _ = a.Disconnect() },
		Quit:       a.Quit,
		Logf:       a.logger.Info,
	})
	a.tray.Start()
}

// shutdown is called when Wails is closing.
func (a *App) shutdown(context.Context) {
	a.stopHelper()
	if a.tray != nil {
		a.tray.Stop()
	}
	if a.lock != nil {
		a.lock.Release()
		a.lock = nil
	}
	if a.logger != nil {
		a.logger.Info("ShareNet window stopped")
		a.logger.Close()
	}
}

// beforeClose lets the helper restore networking before the window disappears.
func (a *App) beforeClose(context.Context) bool {
	a.stopHelper()
	return false
}

// GetState is polled by the window every 500 ms.
func (a *App) GetState() map[string]any {
	saved := a.settings.Current()

	result := map[string]any{
		"state":     "Stopped",
		"status":    "Ready",
		"transport": "",
		"traffic": map[string]any{
			"download":     0,
			"upload":       0,
			"downloadRate": 0.0,
			"uploadRate":   0.0,
			"peakDownload": 0.0,
			"peakUpload":   0.0,
			"duration":     0.0,
			"history":      []any{},
		},
		"settings": map[string]any{
			"mode":        saved.Mode,
			"wifiHost":    saved.WifiHost,
			"adapterName": saved.AdapterName,
			"lastSerial":  saved.LastSerial,
			"hotspot":     saved.Hotspot,
		},
		"logs":        []any{},
		"version":     Version,
		"root":        false,
		"engine":      false,
		"hotspot":     saved.Hotspot,
		"passwordSet": saved.Password != "",
		"helper":      false,
	}

	process := a.currentProcess()
	if process == nil {
		return result
	}

	status, err := process.Client().Status()
	if err != nil {
		a.noteHelperError(process, err)
		result["status"] = "The administrator helper stopped. Press Connect to start it again."
		return result
	}

	result["state"] = status.State
	result["status"] = status.Status
	result["transport"] = status.Transport
	result["traffic"] = map[string]any{
		"download":     status.Traffic.Download,
		"upload":       status.Traffic.Upload,
		"downloadRate": status.Traffic.DownloadRate,
		"uploadRate":   status.Traffic.UploadRate,
		"peakDownload": status.Traffic.PeakDownload,
		"peakUpload":   status.Traffic.PeakUpload,
		"duration":     status.Traffic.Duration,
		"history":      status.Traffic.History,
	}
	result["logs"] = status.Logs
	result["root"] = status.Root
	result["engine"] = status.Engine
	result["helper"] = true
	if status.Error != "" {
		result["error"] = status.Error
	}
	return result
}

// ConnectUSB connects through adb. The first call starts the root helper and
// shows the polkit password prompt.
func (a *App) ConnectUSB(serial string) error {
	process, err := a.ensureHelper()
	if err != nil {
		return err
	}
	if err := process.Client().ConnectUSB(serial); err != nil {
		a.noteHelperError(process, err)
		return err
	}
	_ = a.settings.Update(func(next *settings.Settings) {
		next.Mode = "usb"
		if serial != "" {
			next.LastSerial = serial
		}
	})
	return nil
}

// ConnectWiFi connects over Wi-Fi.
func (a *App) ConnectWiFi(host, password, adapter string, find, hotspot bool) error {
	process, err := a.ensureHelper()
	if err != nil {
		return err
	}
	if err := process.Client().ConnectWiFi(host, password, adapter, find, hotspot); err != nil {
		a.noteHelperError(process, err)
		return err
	}
	_ = a.settings.Update(func(next *settings.Settings) {
		next.Mode = "wifi"
		next.WifiHost = host
		next.AdapterName = adapter
		next.Hotspot = hotspot
		if password != "" {
			next.Password = password
		}
	})
	return nil
}

// Disconnect restores this computer's networking.
func (a *App) Disconnect() error {
	process := a.currentProcess()
	if process == nil {
		return nil
	}
	if err := process.Client().Disconnect(); err != nil {
		a.noteHelperError(process, err)
		return err
	}
	return nil
}

// GetDevices lists phones attached over USB.
func (a *App) GetDevices() ([]helper.Device, error) {
	process, err := a.ensureHelper()
	if err != nil {
		return nil, err
	}
	devices, err := process.Client().Devices()
	if err != nil {
		a.noteHelperError(process, err)
		return nil, err
	}
	return devices, nil
}

// GetAdapters lists network interfaces.
func (a *App) GetAdapters() ([]helper.Adapter, error) {
	process, err := a.ensureHelper()
	if err != nil {
		return nil, err
	}
	adapters, err := process.Client().Adapters()
	if err != nil {
		a.noteHelperError(process, err)
		return nil, err
	}
	return adapters, nil
}

// FindPhones searches the network for the phone.
func (a *App) FindPhones(adapter string) ([]helper.Phone, error) {
	process, err := a.ensureHelper()
	if err != nil {
		return nil, err
	}
	phones, err := process.Client().Discover(adapter)
	if err != nil {
		a.noteHelperError(process, err)
		return nil, err
	}
	return phones, nil
}

// SaveSettings stores the choices that should survive a restart.
func (a *App) SaveSettings(values map[string]any) error {
	if a.settings == nil {
		return nil
	}
	return a.settings.Update(func(next *settings.Settings) {
		if mode, ok := values["mode"].(string); ok && (mode == "usb" || mode == "wifi") {
			next.Mode = mode
		}
		if host, ok := values["wifiHost"].(string); ok {
			next.WifiHost = host
		}
		if adapter, ok := values["adapterName"].(string); ok {
			next.AdapterName = adapter
		}
		if serial, ok := values["lastSerial"].(string); ok && serial != "" {
			next.LastSerial = serial
		}
		if hotspot, ok := values["hotspot"].(bool); ok {
			next.Hotspot = hotspot
		}
	})
}

// GetEnginePath reports the engine found beside this program, if any. The
// helper does the authoritative check because it runs from the install prefix.
func (a *App) GetEnginePath() (string, error) {
	return engine.Find("")
}

// IsRoot reports whether the privileged helper is connected.
func (a *App) IsRoot() bool {
	return a.currentProcess() != nil
}

// Quit disconnects and closes the window.
func (a *App) Quit() {
	a.stopHelper()
	runtime.Quit(a.ctx)
}

func (a *App) currentProcess() *helper.Process {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.process == nil || !a.process.Alive() {
		return nil
	}
	return a.process
}

func (a *App) ensureHelper() (*helper.Process, error) {
	// Serialise launches, but do not hold mu: the polkit prompt can stay open
	// for minutes and status polling must keep working while it does.
	a.startMu.Lock()
	defer a.startMu.Unlock()

	a.mu.Lock()
	if a.closed {
		a.mu.Unlock()
		return nil, errAppClosing
	}
	if a.process != nil && a.process.Alive() {
		process := a.process
		a.mu.Unlock()
		return process, nil
	}
	stale := a.process
	a.process = nil
	a.mu.Unlock()
	if stale != nil {
		stale.Stop()
	}

	executable, err := helper.FindExecutable()
	if err != nil {
		return nil, err
	}

	process, err := helper.Start(helper.StartOptions{
		Executable: executable,
		Args:       []string{"helper"},
	})
	if err != nil {
		return nil, err
	}

	a.mu.Lock()
	if a.closed {
		a.mu.Unlock()
		process.Stop()
		return nil, errAppClosing
	}
	a.process = process
	a.mu.Unlock()

	if a.logger != nil {
		a.logger.Info("Administrator helper started from %s", executable)
	}
	return process, nil
}

func (a *App) noteHelperError(process *helper.Process, err error) {
	if process == nil || process.Alive() {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.process == process {
		a.process = nil
	}
}

func (a *App) stopHelper() {
	a.mu.Lock()
	a.closed = true
	process := a.process
	a.process = nil
	a.mu.Unlock()
	if process != nil {
		process.Stop()
	}
}

func main() {
	app := NewApp()

	err := wails.Run(&options.App{
		Title:     "ShareNet",
		Width:     1000,
		Height:    700,
		MinWidth:  900,
		MinHeight: 620,
		AssetServer: &assetserver.Options{
			Assets: assets,
		},
		BackgroundColour:         &options.RGBA{R: 11, G: 14, B: 20, A: 1},
		OnStartup:                app.startup,
		OnShutdown:               app.shutdown,
		OnBeforeClose:            app.beforeClose,
		EnableDefaultContextMenu: true,
		Menu:                     app.buildMenu(),
		Bind: []interface{}{
			app,
		},
	})
	if err != nil {
		println("Error:", err.Error())
		os.Exit(1)
	}
}

// buildMenu adds a native GTK menu bar on Linux, the equivalent of the Windows
// menu strip.
func (a *App) buildMenu() *menu.Menu {
	main := menu.NewMenu()

	file := main.AddSubmenu("File")
	file.AddText("Connect over USB", nil, func(*menu.CallbackData) {
		go func() { _ = a.ConnectUSB(a.settings.Current().LastSerial) }()
	})
	file.AddText("Disconnect", nil, func(*menu.CallbackData) {
		go func() { _ = a.Disconnect() }()
	})
	file.AddSeparator()
	file.AddText("Quit", nil, func(*menu.CallbackData) {
		go a.Quit()
	})

	view := main.AddSubmenu("View")
	view.AddText("Reload", nil, func(*menu.CallbackData) {
		runtime.WindowReload(a.ctx)
	})

	help := main.AddSubmenu("Help")
	help.AddText("About ShareNet", nil, func(*menu.CallbackData) {
		_, _ = runtime.MessageDialog(a.ctx, runtime.MessageDialogOptions{
			Type:    runtime.InfoDialog,
			Title:   "ShareNet",
			Message: "ShareNet " + Version + "\nShare your phone's VPN with this computer.",
		})
	})

	return main
}
