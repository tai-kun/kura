//declscope:namespace backup

package usecase

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tai-kun/kura/internal/adapter/destination"
	"github.com/tai-kun/kura/internal/core/config"
	"github.com/tai-kun/kura/internal/core/domain"
	"github.com/tai-kun/kura/internal/core/port"
	"github.com/tai-kun/kura/internal/core/resilience"
)

func TestProperty_RedactDiagnosticText_StripsArbitraryEmbeddedSecrets(t *testing.T) {
	// Arrange
	rng := rand.New(rand.NewPCG(12, 2026))
	const alnum = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	randToken := func(n int) string {
		var b strings.Builder
		for range n {
			b.WriteByte(alnum[rng.IntN(len(alnum))])
		}
		return b.String()
	}
	checkedCount := 0

	// Act
	for i := range 500 {
		sec := "SEC" + randToken(16)
		var line string
		switch i % 8 {
		case 0:
			line = fmt.Sprintf(`{"password":"%s","ok":true}`, sec)
		case 1:
			line = fmt.Sprintf(`{\"access_token\":\"%s\"}`, sec)
		case 2:
			line = fmt.Sprintf("https://user:%s@example.com/repo", sec)
		case 3:
			line = fmt.Sprintf("Authorization: Bearer %s", sec)
		case 4:
			line = fmt.Sprintf("Cookie: sid=%s", sec)
		case 5:
			line = fmt.Sprintf("X-API-Key: %s", sec)
		case 6:
			line = fmt.Sprintf("-----BEGIN PRIVATE KEY-----\n%s\n-----END PRIVATE KEY-----", sec)
		default:
			line = fmt.Sprintf("token=ya29.%s ghp_%s", sec, randToken(24))
		}
		out := RedactDiagnosticText("prefix line\n"+line+"\nsuffix line", false, "", "")
		if strings.Contains(out, sec) {
			t.Fatalf("secret %q leaked in redacted output:\n%s", sec, out)
		}
		checkedCount++
	}

	// Assert
	if checkedCount != 500 {
		t.Fatalf("expected 500 redaction checks, got %d", checkedCount)
	}
}

func TestProperty_ComputeBackoff_NeverOverflowsOrBecomesNegative(t *testing.T) {
	// Arrange
	rng := rand.New(rand.NewPCG(99, 1024))
	const maxAllowed = 5*time.Minute + (5*time.Minute)/4
	checked := 0

	// Act
	for i := range 500 {
		var attempt int
		switch i % 4 {
		case 0:
			attempt = 1024 + rng.IntN(5000)
		case 1:
			attempt = -rng.IntN(100)
		default:
			attempt = rng.IntN(40)
		}
		base := time.Duration(rng.IntN(3600)) * time.Second
		d := computeBackoff(base, attempt)
		if d <= 0 || d > maxAllowed {
			t.Fatalf("computeBackoff(%v, %d) out of bounds: %v", base, attempt, d)
		}
		checked++
	}

	// Assert
	if checked != 500 {
		t.Fatalf("expected 500 backoff checks, got %d", checked)
	}
}

func TestRetryLiveness_TerminatesOnFiniteAttemptsAndContextCancel(t *testing.T) {
	// Arrange
	uc := NewBackupUseCase(BackupDeps{})
	uc.sleepFn = func(ctx context.Context, _ time.Duration) error {
		return ctx.Err()
	}

	// Act
	attempts := 0
	err := uc.executeWithRecovery(
		context.Background(),
		port.RepoSpec{URI: "/tmp/liveness-finite"},
		nil,
		domain.RecoveryConfig{RetryMaxAttempts: 5, RetryInitialDelaySec: 1},
		func(context.Context) error {
			attempts++
			return domain.NewCodedError(domain.ErrCodeEngineTransient, map[string]any{"detail": "transient"})
		},
	)

	ctx, cancel := context.WithCancel(context.Background())
	uc.sleepFn = func(sCtx context.Context, _ time.Duration) error {
		cancel()
		return sCtx.Err()
	}
	cancelAttempts := 0
	cancelErr := uc.executeWithRecovery(
		ctx,
		port.RepoSpec{URI: "/tmp/liveness-cancel"},
		nil,
		domain.RecoveryConfig{RetryMaxAttempts: 50, RetryInitialDelaySec: 10},
		func(context.Context) error {
			cancelAttempts++
			return domain.NewCodedError(domain.ErrCodeEngineTransient, map[string]any{"detail": "transient"})
		},
	)

	// Assert
	if err == nil || attempts == 0 || attempts > 5 {
		t.Fatalf("expected finite retry termination <=5 attempts, got attempts=%d err=%v", attempts, err)
	}
	if domain.ErrorCode(cancelErr) != domain.ErrCodeCanceled || cancelAttempts != 1 {
		t.Fatalf("expected immediate cancellation after 1 attempt, got attempts=%d err=%v", cancelAttempts, cancelErr)
	}
}

type slowProgressSink struct {
	mu       sync.Mutex
	received int
	delay    time.Duration
	gate     chan struct{}
}

func (s *slowProgressSink) EmitBackupProgress(domain.Progress) {
	if s.gate != nil {
		<-s.gate
	}
	if s.delay > 0 {
		time.Sleep(s.delay)
	}
	s.mu.Lock()
	s.received++
	s.mu.Unlock()
}
func (s *slowProgressSink) EmitBackupCompleted(domain.RunRecord)     {}
func (s *slowProgressSink) EmitMountChanged([]domain.ActiveMount)    {}
func (s *slowProgressSink) EmitUpdateAvailable(domain.ReleaseInfo)   {}
func (s *slowProgressSink) EmitUpdateProgress(domain.UpdateProgress) {}

type progressFloodEngine struct {
	mockEngine
	guardTriggered bool
	backupCalls    atomic.Int32
	pruneCalls     atomic.Int32
	restoreCalls   atomic.Int32
	progressCount  int
	onBackupDone   func()
}

func (e *progressFloodEngine) Backup(_ context.Context, _ port.RepoSpec, _ domain.BackupRequest, onProgress func(domain.Progress)) (domain.BackupResult, error) {
	e.backupCalls.Add(1)
	for i := range e.progressCount {
		if onProgress != nil {
			onProgress(domain.Progress{Percent: float64(i)})
		}
	}
	if e.onBackupDone != nil {
		e.onBackupDone()
	}
	return domain.BackupResult{SnapshotID: "abcdef12", FilesNew: 1}, nil
}

func (e *progressFloodEngine) Forget(_ context.Context, _ port.RepoSpec, _ domain.ForgetRequest) (domain.ForgetResult, error) {
	return domain.ForgetResult{GuardTriggered: e.guardTriggered}, nil
}

func (e *progressFloodEngine) Prune(_ context.Context, _ port.RepoSpec, _ []string) error {
	e.pruneCalls.Add(1)
	return nil
}

func (e *progressFloodEngine) Restore(_ context.Context, _ port.RepoSpec, _ domain.RestoreRequest, _ func(domain.Progress)) error {
	e.restoreCalls.Add(1)
	return nil
}

func TestBackupUseCase_DisabledRejectionGuardWarningAndIdempotency(t *testing.T) {
	// Arrange
	srcDir := t.TempDir()
	repoDir := filepath.Join(t.TempDir(), "repo")
	p := config.NewLocalFirstProfile("work", "Work", []string{srcDir}, repoDir, "", "")
	cfg := config.DefaultAppConfig("0.1.0")
	cfg.Profiles = []domain.Profile{p}
	cfgStore := &memConfigStore{cfg: cfg}
	reg := destination.NewRegistry(destination.NewLocalProvider(nil))
	eng := &progressFloodEngine{guardTriggered: true, progressCount: 20}
	sink := &slowProgressSink{delay: 2 * time.Millisecond}

	uc := NewBackupUseCase(BackupDeps{
		ConfigStore: cfgStore,
		Registry:    reg,
		Engine:      eng,
		Events:      sink,
	})

	// Act
	rec, err := uc.RunBackupWithKey(context.Background(), "work", "local", domain.TriggerManual, "idem-b1")
	recDup, errDup := uc.RunBackupWithKey(context.Background(), "work", "local", domain.TriggerManual, "idem-b1")

	m1, mErr1 := uc.RunMaintenanceWithKey(context.Background(), "work", "local", "prune", domain.TriggerManual, "idem-m1")
	m2, mErr2 := uc.RunMaintenanceWithKey(context.Background(), "work", "local", "prune", domain.TriggerManual, "idem-m1")

	cfgStore.cfg.Profiles[0].Enabled = false
	_, disabledBackupErr := uc.RunBackup(context.Background(), "work", "local", domain.TriggerManual)
	_, disabledMaintErr := uc.RunMaintenance(context.Background(), "work", "local", "prune", domain.TriggerManual)

	cfgStore.cfg.Profiles[0].Enabled = true
	cfgStore.cfg.Profiles[0].Targets[0].Enabled = false
	_, disabledTargetMaintErr := uc.RunMaintenance(context.Background(), "work", "local", "check", domain.TriggerManual)

	restoreUC := NewRestoreUseCase(cfgStore, nil, reg, eng, nil, "kura", t.TempDir())
	restoreDest := filepath.Join(t.TempDir(), "out")
	d1, rErr1 := restoreUC.RestoreFilesWithKey(context.Background(), "work", "local", "abcdef12", restoreDest, nil, false, "idem-r1")
	d2, rErr2 := restoreUC.RestoreFilesWithKey(context.Background(), "work", "local", "abcdef12", restoreDest, nil, false, "idem-r1")

	// Assert
	if err != nil || errDup != nil {
		t.Fatalf("unexpected backup errors: %v / %v", err, errDup)
	}
	if rec.Status != domain.RunStatusWarning || rec.ErrorCode != domain.ErrCodeMinKeepGuard {
		t.Fatalf("expected warning + ErrCodeMinKeepGuard when GuardTriggered, got status=%s code=%s", rec.Status, rec.ErrorCode)
	}
	if rec.ID != recDup.ID || eng.backupCalls.Load() != 1 {
		t.Fatalf("expected RunBackupWithKey deduplication, calls=%d ids=%s/%s", eng.backupCalls.Load(), rec.ID, recDup.ID)
	}
	if mErr1 != nil || mErr2 != nil || m1.ID != m2.ID || eng.pruneCalls.Load() != 1 {
		t.Fatalf("expected RunMaintenanceWithKey deduplication, calls=%d err=%v/%v", eng.pruneCalls.Load(), mErr1, mErr2)
	}
	if domain.ErrorCode(disabledBackupErr) != domain.ErrCodeProfileDisabled {
		t.Fatalf("expected ErrCodeProfileDisabled for RunBackup, got %v", disabledBackupErr)
	}
	if domain.ErrorCode(disabledMaintErr) != domain.ErrCodeProfileDisabled {
		t.Fatalf("expected ErrCodeProfileDisabled for RunMaintenance, got %v", disabledMaintErr)
	}
	if domain.ErrorCode(disabledTargetMaintErr) != domain.ErrCodeTargetDisabled {
		t.Fatalf("expected ErrCodeTargetDisabled for RunMaintenance, got %v", disabledTargetMaintErr)
	}
	if rErr1 != nil || rErr2 != nil || d1 != d2 || eng.restoreCalls.Load() != 1 {
		t.Fatalf("expected RestoreFilesWithKey deduplication, calls=%d d1=%q d2=%q err=%v/%v", eng.restoreCalls.Load(), d1, d2, rErr1, rErr2)
	}
}

func TestBackupUseCase_BackpressureRecordsDroppedProgressInDetailLog(t *testing.T) {
	// Arrange
	srcDir := t.TempDir()
	repoDir := filepath.Join(t.TempDir(), "repo")
	p := config.NewLocalFirstProfile("work", "Work", []string{srcDir}, repoDir, "", "")
	cfg := config.DefaultAppConfig("0.1.0")
	cfg.Profiles = []domain.Profile{p}
	cfgStore := &memConfigStore{cfg: cfg}
	reg := destination.NewRegistry(destination.NewLocalProvider(nil))
	gate := make(chan struct{})
	sink := &slowProgressSink{gate: gate}
	var closeOnce sync.Once
	eng := &progressFloodEngine{
		progressCount: progressSinkCapacity + 6,
		onBackupDone:  func() { closeOnce.Do(func() { close(gate) }) },
	}
	uc := NewBackupUseCase(BackupDeps{
		ConfigStore: cfgStore,
		Registry:    reg,
		Engine:      eng,
		Events:      sink,
	})

	// Act
	rec, err := uc.RunBackup(context.Background(), "work", "local", domain.TriggerManual)

	// Assert
	if err != nil {
		t.Fatalf("expected backup to succeed despite progress drops, got %v", err)
	}
	if !strings.Contains(rec.DetailLog, "backpressure: dropped ") {
		t.Fatalf("expected backpressure drop record in DetailLog, got %q", rec.DetailLog)
	}
}

type failingRestoreEngine struct {
	mockEngine
	err   error
	calls atomic.Int32
}

func (e *failingRestoreEngine) Snapshots(context.Context, port.RepoSpec, []string, []string) ([]domain.SnapshotInfo, error) {
	e.calls.Add(1)
	return nil, e.err
}

func (e *failingRestoreEngine) ListFiles(context.Context, port.RepoSpec, []string, string) ([]domain.FileEntry, error) {
	e.calls.Add(1)
	return nil, e.err
}

func (e *failingRestoreEngine) Diff(context.Context, port.RepoSpec, []string, string, string) ([]domain.DiffEntry, error) {
	e.calls.Add(1)
	return nil, e.err
}

func (e *failingRestoreEngine) Restore(context.Context, port.RepoSpec, domain.RestoreRequest, func(domain.Progress)) error {
	e.calls.Add(1)
	return e.err
}

func (e *failingRestoreEngine) Mount(context.Context, port.RepoSpec, []string, string) (func() error, error) {
	e.calls.Add(1)
	return nil, e.err
}

func TestRestoreUseCase_CircuitBreakerOpensAfterThreeFailuresAndIgnoresCancel(t *testing.T) {
	// Arrange
	srcDir := t.TempDir()
	repoDir := filepath.Join(t.TempDir(), "repo")
	p := config.NewLocalFirstProfile("work", "Work", []string{srcDir}, repoDir, "", "")
	cfg := config.DefaultAppConfig("0.1.0")
	cfg.Profiles = []domain.Profile{p}
	cfgStore := &memConfigStore{cfg: cfg}
	reg := destination.NewRegistry(destination.NewLocalProvider(nil))
	eng := &failingRestoreEngine{err: context.Canceled}
	restoreUC := NewRestoreUseCase(cfgStore, nil, reg, eng, nil, "kura", filepath.Join(t.TempDir(), "mounts"))
	ctx := context.Background()

	// Act
	for range 5 {
		_, err := restoreUC.ListSnapshots(ctx, "work", "local")
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled to pass through without tripping breaker, got %v", err)
		}
	}
	callsAfterCancel := eng.calls.Load()

	eng.err = domain.NewCodedError(domain.ErrCodeEngineFailed, map[string]any{"detail": "backend down"})
	for range 3 {
		_, _ = restoreUC.ListSnapshots(ctx, "work", "local")
	}
	callsAtTrip := eng.calls.Load()

	_, snapErr := restoreUC.ListSnapshots(ctx, "work", "local")
	_, filesErr := restoreUC.ListFiles(ctx, "work", "local", "a1b2c3d4")
	_, diffErr := restoreUC.DiffSnapshots(ctx, "work", "local", "a1b2c3d4", "e5f60718")
	_, restoreErr := restoreUC.RestoreFiles(ctx, "work", "local", "a1b2c3d4", filepath.Join(t.TempDir(), "out"), nil, false)
	_, mountErr := restoreUC.MountSnapshot(ctx, "work", "local")
	callsAfterOpen := eng.calls.Load()

	// Assert
	if callsAfterCancel != 5 {
		t.Fatalf("expected 5 engine calls for canceled requests, got %d", callsAfterCancel)
	}
	if callsAtTrip != 8 || callsAfterOpen != 8 {
		t.Fatalf("expected open circuit breaker to short-circuit without calling engine, calls=%d/%d", callsAtTrip, callsAfterOpen)
	}
	for name, err := range map[string]error{
		"ListSnapshots": snapErr,
		"ListFiles":     filesErr,
		"DiffSnapshots": diffErr,
		"RestoreFiles":  restoreErr,
		"MountSnapshot": mountErr,
	} {
		if domain.ErrorCode(err) != domain.ErrCodeCircuitOpen {
			t.Fatalf("%s: expected ErrCodeCircuitOpen, got %v", name, err)
		}
	}
}

func TestProductionLocks_ConcurrentRankOrderAndDeadlockFreedom(t *testing.T) {
	// Arrange
	backupUC := NewBackupUseCase(BackupDeps{})
	restoreUC := NewRestoreUseCase(nil, nil, nil, nil, nil, "kura", t.TempDir())
	swr := resilience.NewSWRCache[int](time.Minute, time.Minute, 16)
	breaker := backupUC.breakers.Get("repo-a")

	restoreLocks := restoreUC.OrderedLocks()
	orderedChain := []*resilience.OrderedMutex{
		backupUC.targetMu,
		backupUC.runMu,
		backupUC.backupIdem.OrderedLock(),
		swr.OrderedLock(),
		restoreLocks[1],
		backupUC.breakers.OrderedLock(),
		breaker.OrderedLock(),
	}

	// Act
	scope := resilience.NewLockScope()
	releases := make([]func(), 0, len(orderedChain))
	for _, m := range orderedChain {
		rel, err := scope.Acquire(m)
		if err != nil {
			t.Fatalf("production lock hierarchy violated at %s(rank=%d): %v", m.Name(), m.Rank(), err)
		}
		releases = append(releases, rel)
	}
	_, inversionErr := scope.Acquire(backupUC.targetMu)
	for i := len(releases) - 1; i >= 0; i-- {
		releases[i]()
	}

	var completed atomic.Int64
	var wg sync.WaitGroup
	for g := range 16 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for range 40 {
				var rel func()
				switch id % 3 {
				case 0:
					rel = resilience.AcquireOrdered(orderedChain[6], orderedChain[4], orderedChain[2], orderedChain[0])
				case 1:
					rel = resilience.AcquireOrdered(orderedChain[0], orderedChain[1], orderedChain[3], orderedChain[5], orderedChain[6])
				default:
					rel = resilience.AcquireOrdered(orderedChain[5], orderedChain[3], orderedChain[1], orderedChain[0])
				}
				completed.Add(1)
				rel()
			}
		}(g)
	}
	wg.Wait()

	// Assert
	if !errors.Is(inversionErr, resilience.ErrLockOrderViolation) {
		t.Fatalf("expected ErrLockOrderViolation on reverse rank lock, got %v", inversionErr)
	}
	if completed.Load() != 16*40 {
		t.Fatalf("expected %d concurrent lock cycles, got %d", 16*40, completed.Load())
	}
}
