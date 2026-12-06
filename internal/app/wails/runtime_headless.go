//go:build headless

package wailsapp

import (
	"context"
	"errors"
	"io/fs"

	"github.com/tai-kun/kura/internal/core/domain"
	"github.com/tai-kun/kura/internal/core/port"
)

// EventBridge is a no-op event sink in headless-only builds.
type EventBridge struct{}

var _ port.EventSink = (*EventBridge)(nil)

func (*EventBridge) EmitBackupProgress(domain.Progress)       {}
func (*EventBridge) EmitBackupCompleted(domain.RunRecord)     {}
func (*EventBridge) EmitMountChanged([]domain.ActiveMount)    {}
func (*EventBridge) EmitUpdateAvailable(domain.ReleaseInfo)   {}
func (*EventBridge) EmitUpdateProgress(domain.UpdateProgress) {}

// Quit is a no-op in headless-only builds.
func (*EventBridge) Quit() {}

// RunGUI returns an error when invoked from a headless-only build.
func RunGUI(_ context.Context, _ fs.FS, _ Services, _ *EventBridge, _ func(context.Context), _ func()) error {
	return errors.New("GUI is disabled in headless build; invoke with a CLI subcommand")
}
