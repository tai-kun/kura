//go:build !headless

package wailsapp

import (
	"context"
	_ "embed"
	"io/fs"
	"net/http"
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
	app          *application.App
	mu           sync.Mutex
	lastProgress map[string]time.Time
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
	if b.app != nil {
		b.app.Event.Emit("update:progress", p)
	}
}

func securityHeadersMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy",
			"default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; font-src 'self'; connect-src 'self'; object-src 'none'; base-uri 'none'; frame-ancestors 'none'; form-action 'none'")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		next.ServeHTTP(w, r)
	})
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
		Assets: application.AssetOptions{
			Handler:    application.AssetFileServerFS(assets),
			Middleware: securityHeadersMiddleware,
		},
	})

	if bridge != nil {
		bridge.app = app
	}

	win := app.Window.NewWithOptions(application.WebviewWindowOptions{
		Name:                       "main",
		Title:                      "Kura",
		Width:                      1360,
		Height:                     880,
		MinWidth:                   960,
		MinHeight:                  680,
		DevToolsEnabled:            false,
		DefaultContextMenuDisabled: true,
	})

	win.RegisterHook(events.Common.WindowClosing, func(_ *application.WindowEvent) {
		if onShutdown != nil {
			onShutdown()
		}
	})

	if onStartup != nil {
		go onStartup(ctx)
	}

	err := app.Run()
	if onShutdown != nil {
		onShutdown()
	}
	return err
}
