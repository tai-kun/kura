//go:build !headless

package wailsapp

import (
	"context"
	"io/fs"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"github.com/tai-kun/kura/internal/core/domain"
	"github.com/tai-kun/kura/internal/core/port"
)

func init() {
	application.RegisterEvent[domain.Progress]("backup:progress")
	application.RegisterEvent[domain.RunRecord]("backup:completed")
	application.RegisterEvent[[]domain.ActiveMount]("mount:changed")
	application.RegisterEvent[domain.ReleaseInfo]("update:available")
	application.RegisterEvent[domain.UpdateProgress]("update:progress")
}

// EventBridge forwards core domain events to the Wails v3 typed event bus.
type EventBridge struct {
	app *application.App
}

var _ port.EventSink = (*EventBridge)(nil)

func (b *EventBridge) EmitBackupProgress(p domain.Progress) {
	if b.app != nil {
		b.app.Event.Emit("backup:progress", p)
	}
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

// RunGUI launches the Wails v3 desktop application with typed services, events, and shutdown hooks.
func RunGUI(
	ctx context.Context,
	assets fs.FS,
	services Services,
	bridge *EventBridge,
	onStartup func(context.Context),
	onShutdown func(),
) error {
	app := application.New(application.Options{
		Name:        "Kura",
		Description: "Local-first encrypted desktop backup",
		Services: []application.Service{
			application.NewService(services.Profile),
			application.NewService(services.Backup),
			application.NewService(services.Restore),
			application.NewService(services.System),
			application.NewService(services.Update),
		},
		Assets: application.AssetOptions{
			Handler: application.AssetFileServerFS(assets),
		},
	})

	if bridge != nil {
		bridge.app = app
	}

	win := app.Window.NewWithOptions(application.WebviewWindowOptions{
		Name:      "main",
		Title:     "Kura",
		Width:     1200,
		Height:    800,
		MinWidth:  900,
		MinHeight: 620,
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
