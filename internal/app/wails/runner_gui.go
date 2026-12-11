//go:build !headless

package wailsapp

import (
	"context"
	_ "embed"
	"io/fs"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"github.com/tai-kun/kura/internal/core/domain"
	"github.com/tai-kun/kura/internal/core/port"
)

//go:embed assets/appicon.png
var appIconPNG []byte

func init() {
	application.RegisterEvent[domain.Progress]("backup:progress")
	application.RegisterEvent[domain.RunRecord]("backup:completed")
	application.RegisterEvent[[]domain.ActiveMount]("mount:changed")
	application.RegisterEvent[domain.ReleaseInfo]("update:available")
	application.RegisterEvent[domain.UpdateProgress]("update:progress")
}

// EventBridge forwards core domain events to the Wails v3 typed event bus.
type EventBridge struct {
	app             *application.App
	mu              sync.Mutex
	lastProgress    map[string]time.Time
	lastUpdateTime  time.Time
	lastUpdateStage string
}

var _ port.EventSink = (*EventBridge)(nil)

func (b *EventBridge) EmitBackupProgress(p domain.Progress) {
	if b.app == nil {
		return
	}
	// Apply 100ms per-run backpressure throttle so rapid engine status lines never flood the WebView.
	key := p.ProfileID + ":" + p.TargetID
	now := time.Now()
	b.mu.Lock()
	if b.lastProgress == nil {
		b.lastProgress = make(map[string]time.Time)
	}
	if prev, ok := b.lastProgress[key]; ok && p.Percent < 100 && now.Sub(prev) < 100*time.Millisecond {
		b.mu.Unlock()
		return
	}
	b.lastProgress[key] = now
	b.mu.Unlock()
	b.app.Event.Emit("backup:progress", p)
}

func (b *EventBridge) EmitBackupCompleted(rec domain.RunRecord) {
	if b.app != nil {
		b.app.Event.Emit("backup:completed", rec)
	}
}

func (b *EventBridge) EmitMountChanged(mounts []domain.ActiveMount) {
	if b.app != nil {
		b.app.Event.Emit("mount:changed", mounts)
	}
}

func (b *EventBridge) EmitUpdateAvailable(info domain.ReleaseInfo) {
	if b.app != nil {
		b.app.Event.Emit("update:available", info)
	}
}

func (b *EventBridge) EmitUpdateProgress(p domain.UpdateProgress) {
	if b.app == nil {
		return
	}
	now := time.Now()
	b.mu.Lock()
	if p.Stage == b.lastUpdateStage && p.Percent < 100 && now.Sub(b.lastUpdateTime) < 100*time.Millisecond {
		b.mu.Unlock()
		return
	}
	b.lastUpdateTime = now
	b.lastUpdateStage = p.Stage
	b.mu.Unlock()
	b.app.Event.Emit("update:progress", p)
}

// Quit gracefully terminates the running Wails desktop application.
func (b *EventBridge) Quit() {
	if b.app != nil {
		b.app.Quit()
	}
}

// RunGUI launches the Wails v3 desktop application with typed services, events, and shutdown hooks.
func RunGUI(
	ctx context.Context,
	assets fs.FS,
	services Services,
	bridge *EventBridge,
	onStartup func(context.Context),
	onShutdown func(),
) error {
	ensureLinuxDesktopIcon(appIconPNG)

	app := application.New(application.Options{
		Name:        "Kura",
		Description: "Local-first encrypted desktop backup",
		Icon:        appIconPNG,
		Linux: application.LinuxOptions{
			ApplicationID: "app.kura.backup",
			ProgramName:   "app.kura.backup",
		},
		Services: []application.Service{
			application.NewService(services.Profile),
			application.NewService(services.Backup),
			application.NewService(services.Restore),
			application.NewService(services.System),
			application.NewService(services.Update),
		},
		MarshalError: MarshalWailsError,
		Assets: application.AssetOptions{
			Handler:    application.BundledAssetFileServer(assets),
			Middleware: SecurityHeadersMiddleware,
		},
	})

	if bridge != nil {
		bridge.app = app
	}

	win := app.Window.NewWithOptions(application.WebviewWindowOptions{
		Name:                       "main",
		Title:                      "Kura",
		Width:                      1360,
		Height:                     1360,
		MinWidth:                   960,
		MinHeight:                  680,
		DevToolsEnabled:            false,
		DefaultContextMenuDisabled: true,
	})

	guiCtx, cancelGUI := context.WithCancel(ctx)
	if services.Backup != nil {
		services.Backup.SetAppContext(guiCtx)
	}
	if services.Restore != nil {
		services.Restore.SetAppContext(guiCtx)
	}

	var shutdownOnce sync.Once
	shutdown := func() {
		shutdownOnce.Do(func() {
			cancelGUI()
			if onShutdown != nil {
				onShutdown()
			}
		})
	}

	win.RegisterHook(events.Common.WindowClosing, func(_ *application.WindowEvent) {
		shutdown()
	})

	if onStartup != nil {
		go onStartup(guiCtx)
	}

	err := app.Run()
	shutdown()
	return err
}
