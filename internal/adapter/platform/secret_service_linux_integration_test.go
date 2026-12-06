//go:build linux

//declscope:namespace secretService

package platform

import (
	"bufio"
	"context"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
	"github.com/tai-kun/kura/internal/core/domain"
)

type testSecretServiceDaemon struct {
	mu    sync.Mutex
	items map[dbus.ObjectPath]*testSecretItem
}

type testSecretItem struct {
	daemon *testSecretServiceDaemon
	path   dbus.ObjectPath
	attrs  map[string]string
	value  []byte
}

func (s *testSecretServiceDaemon) OpenSession(_ string, _ dbus.Variant) (dbus.Variant, dbus.ObjectPath, *dbus.Error) {
	return dbus.MakeVariant(""), dbus.ObjectPath("/org/freedesktop/secrets/session/s1"), nil
}

func (s *testSecretServiceDaemon) Unlock(objects []dbus.ObjectPath) ([]dbus.ObjectPath, dbus.ObjectPath, *dbus.Error) {
	return objects, dbus.ObjectPath("/"), nil
}

func (s *testSecretServiceDaemon) SearchItems(attrs map[string]string) ([]dbus.ObjectPath, []dbus.ObjectPath, *dbus.Error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var matched []dbus.ObjectPath
	for p, it := range s.items {
		ok := true
		for k, v := range attrs {
			if it.attrs[k] != v {
				ok = false
				break
			}
		}
		if ok {
			matched = append(matched, p)
		}
	}
	return matched, nil, nil
}

func (s *testSecretServiceDaemon) CreateItem(
	props map[string]dbus.Variant,
	sec dbusSecret,
	replace bool,
) (dbus.ObjectPath, dbus.ObjectPath, *dbus.Error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	attrs, _ := props[secretItemIface+".Attributes"].Value().(map[string]string)
	copiedAttrs := make(map[string]string, len(attrs))
	for k, v := range attrs {
		copiedAttrs[k] = v
	}
	copiedVal := append([]byte(nil), sec.Value...)

	if replace {
		for p, it := range s.items {
			if it.attrs[keyringAppAttrKey] == copiedAttrs[keyringAppAttrKey] &&
				it.attrs[keyringKeyAttrKey] == copiedAttrs[keyringKeyAttrKey] {
				it.value = copiedVal
				return p, dbus.ObjectPath("/"), nil
			}
		}
	}

	itemPath := dbus.ObjectPath("/org/freedesktop/secrets/collection/default/i1")
	s.items[itemPath] = &testSecretItem{daemon: s, path: itemPath, attrs: copiedAttrs, value: copiedVal}
	return itemPath, dbus.ObjectPath("/"), nil
}

type testSecretSession struct{}

func (testSecretSession) Close() *dbus.Error { return nil }

func (i *testSecretItem) GetSecret(session dbus.ObjectPath) (dbusSecret, *dbus.Error) {
	i.daemon.mu.Lock()
	defer i.daemon.mu.Unlock()
	stored := i.daemon.items[i.path]
	var val []byte
	if stored != nil {
		val = append([]byte(nil), stored.value...)
	}
	return dbusSecret{
		Session:     session,
		Parameters:  []byte{},
		Value:       val,
		ContentType: "text/plain",
	}, nil
}

func (i *testSecretItem) Delete() (dbus.ObjectPath, *dbus.Error) {
	i.daemon.mu.Lock()
	defer i.daemon.mu.Unlock()
	delete(i.daemon.items, i.path)
	return dbus.ObjectPath("/"), nil
}

func TestSecretServiceStore_RealDBusDaemonRoundTrip(t *testing.T) {
	dbusDaemon, err := exec.LookPath("dbus-daemon")
	if err != nil {
		t.Skip("dbus-daemon not found in PATH")
	}

	// Arrange: start an isolated real session dbus-daemon and read its printed socket address.
	busCtx, stopBus := context.WithCancel(context.Background())
	cmd := exec.CommandContext(busCtx, dbusDaemon, "--session", "--nofork", "--nopidfile", "--print-address") //nolint:gosec // isolated test session dbus-daemon
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		stopBus()
		t.Fatalf("dbus-daemon stdout pipe: %v", err)
	}
	if err := cmd.Start(); err != nil {
		stopBus()
		t.Fatalf("start dbus-daemon: %v", err)
	}
	t.Cleanup(func() {
		stopBus()
		_ = cmd.Wait()
	})
	addrLine, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil {
		t.Fatalf("read dbus-daemon address: %v", err)
	}
	busAddr := strings.TrimSpace(addrLine)

	var srvConn *dbus.Conn
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		c, dialErr := dbus.Dial(busAddr)
		if dialErr == nil {
			if err := c.Auth(nil); err == nil {
				if err := c.Hello(); err == nil {
					srvConn = c
					break
				}
			}
			_ = c.Close()
		}
		time.Sleep(25 * time.Millisecond)
	}
	if srvConn == nil {
		t.Fatal("timed out connecting to isolated dbus-daemon")
	}
	t.Cleanup(func() { _ = srvConn.Close() })

	reply, err := srvConn.RequestName(secretServiceDest, dbus.NameFlagDoNotQueue)
	if err != nil || reply != dbus.RequestNameReplyPrimaryOwner {
		t.Fatalf("RequestName(%s): reply=%v err=%v", secretServiceDest, reply, err)
	}
	daemon := &testSecretServiceDaemon{items: map[dbus.ObjectPath]*testSecretItem{}}
	if err := srvConn.Export(daemon, secretServicePath, secretServiceIface); err != nil {
		t.Fatalf("export service: %v", err)
	}
	if err := srvConn.Export(daemon, secretDefaultCollection, secretCollectionIface); err != nil {
		t.Fatalf("export collection: %v", err)
	}
	if err := srvConn.Export(testSecretSession{}, dbus.ObjectPath("/org/freedesktop/secrets/session/s1"), secretSessionIface); err != nil {
		t.Fatalf("export session: %v", err)
	}
	itemPath := dbus.ObjectPath("/org/freedesktop/secrets/collection/default/i1")
	if err := srvConn.Export(&testSecretItem{daemon: daemon, path: itemPath}, itemPath, secretItemIface); err != nil {
		t.Fatalf("export item: %v", err)
	}

	t.Setenv("DBUS_SESSION_BUS_ADDRESS", busAddr)
	store := &secretServiceStore{dbusBackend: &dbusSecretService{}}
	ctx := context.Background()
	key := "kura:profile:dbus-integ:local"
	multilinePw := "line1-secret\nline2-secret\nline3-pqc-2026"

	// Act & Assert: Set -> Get (multiline preserved) -> Overwrite -> Delete -> NotFound
	if err := store.Set(ctx, key, multilinePw); err != nil {
		t.Fatalf("Set multiline password over real D-Bus: %v", err)
	}
	got, err := store.Get(ctx, key)
	if err != nil {
		t.Fatalf("Get multiline password over real D-Bus: %v", err)
	}
	if got != multilinePw {
		t.Fatalf("multiline password mismatch: got %q, want %q", got, multilinePw)
	}

	if err := store.Set(ctx, key, "updated-secret-value"); err != nil {
		t.Fatalf("overwrite Set over real D-Bus: %v", err)
	}
	gotUpdated, err := store.Get(ctx, key)
	if err != nil || gotUpdated != "updated-secret-value" {
		t.Fatalf("Get updated secret: got=%q err=%v", gotUpdated, err)
	}

	if err := store.Delete(ctx, key); err != nil {
		t.Fatalf("Delete over real D-Bus: %v", err)
	}
	if _, err := store.Get(ctx, key); domain.ErrorCode(err) != domain.ErrCodeSecretNotFound {
		t.Fatalf("expected ErrCodeSecretNotFound after Delete, got %v", err)
	}
}
