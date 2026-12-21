//go:build linux

package platform

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"

	"github.com/godbus/dbus/v5"

	"github.com/tai-kun/kura/internal/core/domain"
)

const (
	secretServiceDest         = "org.freedesktop.secrets"
	secretServicePath         = dbus.ObjectPath("/org/freedesktop/secrets")
	secretDefaultCollection   = dbus.ObjectPath("/org/freedesktop/secrets/aliases/default")
	secretServiceIface        = "org.freedesktop.Secret.Service"
	secretCollectionIface     = "org.freedesktop.Secret.Collection"
	secretItemIface           = "org.freedesktop.Secret.Item"
	secretSessionIface        = "org.freedesktop.Secret.Session"
	secretPromptIface         = "org.freedesktop.Secret.Prompt"
	errKeyringPromptDismissed = "keyring unlock prompt dismissed by user"
	keyringAppAttrKey         = "application"
	keyringAppAttrVal         = "app.kura.backup"
	keyringKeyAttrKey         = "key"
)

type dbusSecret struct {
	Session     dbus.ObjectPath
	Parameters  []byte
	Value       []byte
	ContentType string
}

type secretServiceBackend interface {
	Get(ctx context.Context, key string) (string, error)
	Set(ctx context.Context, key, value string) error
	Delete(ctx context.Context, key string) error
}

type secretServiceStore struct {
	dbusBackend secretServiceBackend
	cliFallback secretServiceBackend
}

//declscope:shared
func newLinuxSecretStore() *secretServiceStore {
	return &secretServiceStore{
		dbusBackend: &dbusSecretService{},
		cliFallback: &secretToolCLI{},
	}
}

func shouldSkipCLIFallback(ctx context.Context, err error) bool {
	if ctx.Err() != nil {
		return true
	}
	return err != nil && strings.Contains(err.Error(), errKeyringPromptDismissed)
}

func (s *secretServiceStore) Get(ctx context.Context, key string) (string, error) {
	if strings.TrimSpace(key) == "" || hasControlOrNewline(key) {
		return "", domain.NewCodedError(domain.ErrCodeSecretNotFound, map[string]any{"key": key})
	}
	if s.dbusBackend != nil {
		val, err := s.dbusBackend.Get(ctx, key)
		if err == nil {
			return val, nil
		}
		if isCodedSecretNotFound(err) {
			return "", err
		}
		if !shouldSkipCLIFallback(ctx, err) && s.cliFallback != nil {
			if fbVal, fbErr := s.cliFallback.Get(ctx, key); fbErr == nil {
				return fbVal, nil
			}
		}
		return "", domain.WrapCodedError(domain.ErrCodeSecretNotFound, err, map[string]any{"key": key})
	}
	if s.cliFallback != nil {
		return s.cliFallback.Get(ctx, key)
	}
	return "", domain.NewCodedError(domain.ErrCodeSecretNotFound, map[string]any{"key": key})
}

func (s *secretServiceStore) Set(ctx context.Context, key, value string) error {
	if strings.TrimSpace(key) == "" || hasControlOrNewline(key) {
		return domain.InvalidField("password_keyring_key", "invalid keyring key")
	}
	if s.dbusBackend != nil {
		err := s.dbusBackend.Set(ctx, key, value)
		if err == nil {
			return nil
		}
		if !shouldSkipCLIFallback(ctx, err) && s.cliFallback != nil {
			if fbErr := s.cliFallback.Set(ctx, key, value); fbErr == nil {
				return nil
			}
		}
		return err
	}
	if s.cliFallback != nil {
		return s.cliFallback.Set(ctx, key, value)
	}
	return fmt.Errorf("linux Secret Service backend is not configured")
}

func (s *secretServiceStore) Delete(ctx context.Context, key string) error {
	if strings.TrimSpace(key) == "" || hasControlOrNewline(key) {
		return domain.InvalidField("password_keyring_key", "invalid keyring key")
	}
	if s.dbusBackend != nil {
		err := s.dbusBackend.Delete(ctx, key)
		if err == nil {
			return nil
		}
		if !shouldSkipCLIFallback(ctx, err) && s.cliFallback != nil {
			if fbErr := s.cliFallback.Delete(ctx, key); fbErr == nil {
				return nil
			}
		}
		return err
	}
	if s.cliFallback != nil {
		return s.cliFallback.Delete(ctx, key)
	}
	return fmt.Errorf("linux Secret Service backend is not configured")
}

func isCodedSecretNotFound(err error) bool {
	var ce *domain.CodedError
	return errors.As(err, &ce) && ce.Code == domain.ErrCodeSecretNotFound
}

type dbusSecretService struct{}

func openSecretDBusSession(ctx context.Context) (*dbus.Conn, dbus.ObjectPath, func(), error) {
	conn, err := dbus.SessionBusPrivate()
	if err != nil {
		return nil, "", nil, fmt.Errorf("linux Secret Service (D-Bus) is unavailable; ensure a keyring daemon (e.g. gnome-keyring or kwallet) is running: %w", err)
	}
	if err := conn.Auth(nil); err != nil {
		_ = conn.Close()
		return nil, "", nil, fmt.Errorf("dbus session auth failed: %w", err)
	}
	if err := conn.Hello(); err != nil {
		_ = conn.Close()
		return nil, "", nil, fmt.Errorf("dbus session hello failed: %w", err)
	}

	svc := conn.Object(secretServiceDest, secretServicePath)
	var output dbus.Variant
	var sessionPath dbus.ObjectPath
	call := svc.CallWithContext(ctx, secretServiceIface+".OpenSession", 0, "plain", dbus.MakeVariant(""))
	if err := call.Store(&output, &sessionPath); err != nil {
		_ = conn.Close()
		return nil, "", nil, fmt.Errorf("secret service OpenSession failed (ensure gnome-keyring or kwallet is running): %w", err)
	}
	cleanup := func() {
		_ = conn.Object(secretServiceDest, sessionPath).Call(secretSessionIface+".Close", 0).Err
		_ = conn.Close()
	}
	return conn, sessionPath, cleanup, nil
}

func unlockSecretObjects(ctx context.Context, conn *dbus.Conn, objects []dbus.ObjectPath) ([]dbus.ObjectPath, error) {
	if len(objects) == 0 {
		return nil, nil
	}
	svc := conn.Object(secretServiceDest, secretServicePath)
	var unlocked []dbus.ObjectPath
	var promptPath dbus.ObjectPath
	call := svc.CallWithContext(ctx, secretServiceIface+".Unlock", 0, objects)
	if err := call.Store(&unlocked, &promptPath); err != nil {
		return nil, fmt.Errorf("secret service Unlock failed: %w", err)
	}
	if promptPath != "" && promptPath != "/" {
		result, err := waitSecretPrompt(ctx, conn, promptPath)
		if err != nil {
			return nil, err
		}
		if paths, ok := result.Value().([]dbus.ObjectPath); ok {
			unlocked = append(unlocked, paths...)
		}
	}
	return unlocked, nil
}

func waitSecretPrompt(ctx context.Context, conn *dbus.Conn, promptPath dbus.ObjectPath) (dbus.Variant, error) {
	sigCh := make(chan *dbus.Signal, 2)
	conn.Signal(sigCh)
	defer conn.RemoveSignal(sigCh)

	matchOpts := []dbus.MatchOption{
		dbus.WithMatchObjectPath(promptPath),
		dbus.WithMatchInterface(secretPromptIface),
		dbus.WithMatchMember("Completed"),
	}
	if err := conn.AddMatchSignalContext(ctx, matchOpts...); err != nil {
		return dbus.Variant{}, fmt.Errorf("dbus prompt signal subscribe failed: %w", err)
	}
	defer func() { _ = conn.RemoveMatchSignal(matchOpts...) }()

	promptObj := conn.Object(secretServiceDest, promptPath)
	if err := promptObj.CallWithContext(ctx, secretPromptIface+".Prompt", 0, "").Err; err != nil {
		return dbus.Variant{}, fmt.Errorf("secret service Prompt failed: %w", err)
	}

	for {
		select {
		case <-ctx.Done():
			_ = promptObj.Call(secretPromptIface+".Dismiss", 0).Err
			return dbus.Variant{}, ctx.Err()
		case sig, ok := <-sigCh:
			if !ok {
				return dbus.Variant{}, fmt.Errorf("dbus signal channel closed during prompt")
			}
			if sig.Path != promptPath || sig.Name != secretPromptIface+".Completed" || len(sig.Body) < 2 {
				continue
			}
			dismissed, _ := sig.Body[0].(bool)
			if dismissed {
				return dbus.Variant{}, errors.New(errKeyringPromptDismissed)
			}
			if v, ok := sig.Body[1].(dbus.Variant); ok {
				return v, nil
			}
			return dbus.MakeVariant(sig.Body[1]), nil
		}
	}
}

func secretItemAttrs(key string) map[string]string {
	return map[string]string{
		keyringAppAttrKey: keyringAppAttrVal,
		keyringKeyAttrKey: key,
	}
}

func (d *dbusSecretService) Get(ctx context.Context, key string) (string, error) {
	conn, sessionPath, cleanup, err := openSecretDBusSession(ctx)
	if err != nil {
		return "", err
	}
	defer cleanup()

	svc := conn.Object(secretServiceDest, secretServicePath)
	var unlocked, locked []dbus.ObjectPath
	call := svc.CallWithContext(ctx, secretServiceIface+".SearchItems", 0, secretItemAttrs(key))
	if err := call.Store(&unlocked, &locked); err != nil {
		return "", fmt.Errorf("secret service SearchItems failed: %w", err)
	}
	if len(unlocked) == 0 && len(locked) > 0 {
		unlocked, err = unlockSecretObjects(ctx, conn, locked)
		if err != nil {
			return "", err
		}
	}
	if len(unlocked) == 0 {
		return "", domain.NewCodedError(domain.ErrCodeSecretNotFound, map[string]any{"key": key})
	}

	item := conn.Object(secretServiceDest, unlocked[0])
	var sec dbusSecret
	if err := item.CallWithContext(ctx, secretItemIface+".GetSecret", 0, sessionPath).Store(&sec); err != nil {
		return "", fmt.Errorf("secret service GetSecret failed: %w", err)
	}
	defer clear(sec.Value)
	return strings.TrimRight(string(sec.Value), "\r\n"), nil
}

func (d *dbusSecretService) Set(ctx context.Context, key, value string) error {
	conn, sessionPath, cleanup, err := openSecretDBusSession(ctx)
	if err != nil {
		return err
	}
	defer cleanup()

	if _, err := unlockSecretObjects(ctx, conn, []dbus.ObjectPath{secretDefaultCollection}); err != nil {
		return err
	}

	valBytes := []byte(value)
	defer clear(valBytes)
	sec := dbusSecret{
		Session:     sessionPath,
		Parameters:  []byte{},
		Value:       valBytes,
		ContentType: "text/plain",
	}
	props := map[string]dbus.Variant{
		secretItemIface + ".Label":      dbus.MakeVariant("Kura: " + key),
		secretItemIface + ".Attributes": dbus.MakeVariant(secretItemAttrs(key)),
	}

	col := conn.Object(secretServiceDest, secretDefaultCollection)
	var itemPath, promptPath dbus.ObjectPath
	call := col.CallWithContext(ctx, secretCollectionIface+".CreateItem", 0, props, sec, true)
	if err := call.Store(&itemPath, &promptPath); err != nil {
		return fmt.Errorf("secret service CreateItem failed: %w", err)
	}
	if promptPath != "" && promptPath != "/" {
		if _, err := waitSecretPrompt(ctx, conn, promptPath); err != nil {
			return err
		}
	}
	return nil
}

func (d *dbusSecretService) Delete(ctx context.Context, key string) error {
	conn, _, cleanup, err := openSecretDBusSession(ctx)
	if err != nil {
		return err
	}
	defer cleanup()

	svc := conn.Object(secretServiceDest, secretServicePath)
	var unlocked, locked []dbus.ObjectPath
	call := svc.CallWithContext(ctx, secretServiceIface+".SearchItems", 0, secretItemAttrs(key))
	if err := call.Store(&unlocked, &locked); err != nil {
		return fmt.Errorf("secret service SearchItems failed: %w", err)
	}
	all := make([]dbus.ObjectPath, 0, len(unlocked)+len(locked))
	all = append(all, unlocked...)
	all = append(all, locked...)
	for _, p := range all {
		var promptPath dbus.ObjectPath
		if err := conn.Object(secretServiceDest, p).CallWithContext(ctx, secretItemIface+".Delete", 0).Store(&promptPath); err != nil {
			return fmt.Errorf("secret service Delete failed: %w", err)
		}
		if promptPath != "" && promptPath != "/" {
			if _, err := waitSecretPrompt(ctx, conn, promptPath); err != nil {
				return err
			}
		}
	}
	return nil
}

type secretToolCLI struct{}

func (s *secretToolCLI) Get(ctx context.Context, key string) (string, error) {
	bin, err := resolveSystemBin("/usr/bin/secret-tool", "/bin/secret-tool")
	if err != nil {
		return "", domain.WrapCodedError(domain.ErrCodeSecretNotFound, err, map[string]any{"key": key})
	}
	cmd := exec.CommandContext(ctx, bin, "lookup", "--", keyringAppAttrKey, keyringAppAttrVal, keyringKeyAttrKey, key) //nolint:gosec // fixed system secret-tool with -- separator
	out, err := cmd.Output()
	if err != nil {
		return "", domain.WrapCodedError(domain.ErrCodeSecretNotFound, err, map[string]any{"key": key})
	}
	defer clear(out)
	return strings.TrimRight(string(out), "\r\n"), nil
}

func (s *secretToolCLI) Set(ctx context.Context, key, value string) error {
	bin, err := resolveSystemBin("/usr/bin/secret-tool", "/bin/secret-tool")
	if err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, bin, "store", "--label=Kura: "+key, "--", keyringAppAttrKey, keyringAppAttrVal, keyringKeyAttrKey, key) //nolint:gosec // fixed system secret-tool with stdin secret and -- separator
	valBytes := []byte(value)
	defer clear(valBytes)
	cmd.Stdin = bytes.NewReader(valBytes)
	return cmd.Run()
}

func (s *secretToolCLI) Delete(ctx context.Context, key string) error {
	bin, err := resolveSystemBin("/usr/bin/secret-tool", "/bin/secret-tool")
	if err != nil {
		return err
	}
	return exec.CommandContext(ctx, bin, "clear", "--", keyringAppAttrKey, keyringAppAttrVal, keyringKeyAttrKey, key).Run() //nolint:gosec // fixed system secret-tool with -- separator
}
