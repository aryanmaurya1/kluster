package static

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/aryanmaurya1/kluster/internal/model"
	"github.com/aryanmaurya1/kluster/internal/store"
)

func TestLoadFileMissingReturnsEmpty(t *testing.T) {
	apps, bookmarks, err := LoadFile(filepath.Join(t.TempDir(), "missing.yaml"))
	if err != nil {
		t.Fatalf("expected nil error for missing file, got %v", err)
	}
	if len(apps) != 0 || len(bookmarks) != 0 {
		t.Fatalf("expected empty apps and bookmarks, got %d apps, %d bookmarks", len(apps), len(bookmarks))
	}
}

func TestParseStaticYAML(t *testing.T) {
	raw := []byte(`
customApps:
  - name: D-Link Router
    url: http://dlinkrouter.local
    group: Infrastructure
    icon: mdi:router-wireless
    order: 1
bookmarks:
  - group: Homelab
    items:
      - name: Kubernetes docs
        url: https://kubernetes.io/docs/
        icon: kubernetes
      - name: GitHub
        url: https://github.com
`)

	apps, bookmarks, err := Parse(raw)
	if err != nil {
		t.Fatalf("unexpected parse error: %v", err)
	}
	if len(apps) != 1 {
		t.Fatalf("expected 1 custom app, got %d", len(apps))
	}
	app := apps[0]
	if app.Name != "D-Link Router" || app.DisplayURL != "dlinkrouter.local" || app.Group != "Infrastructure" || app.Source != model.SourceStatic {
		t.Fatalf("unexpected parsed app: %+v", app)
	}
	if app.Order == nil || *app.Order != 1 {
		t.Fatalf("expected order 1, got %v", app.Order)
	}
	if len(bookmarks) != 1 || bookmarks[0].Group != "Homelab" || len(bookmarks[0].Items) != 2 {
		t.Fatalf("unexpected parsed bookmarks: %+v", bookmarks)
	}
}

func TestWatcherReloadsOnChangeAndRemoval(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "static.yaml")
	if err := os.WriteFile(path, []byte(`
customApps:
  - name: Router
    url: http://dlinkrouter.local
`), 0o600); err != nil {
		t.Fatalf("write initial static.yaml: %v", err)
	}

	st := store.New()
	ch, unsub := st.Subscribe()
	defer unsub()

	w := NewWatcher(path, st, 25*time.Millisecond)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go func() {
		_ = w.Run(ctx)
	}()

	waitNotify(t, ch)
	if apps := st.Snapshot().Apps; len(apps) != 1 || apps[0].Name != "Router" {
		t.Fatalf("expected initial Router app, got %+v", apps)
	}

	// Update file content and verify live reload.
	if err := os.WriteFile(path, []byte(`
customApps:
  - name: Proxmox
    url: https://proxmox.lab.local:8006
bookmarks:
  - group: Web
    items:
      - name: DuckDuckGo
        url: https://duckduckgo.com
`), 0o600); err != nil {
		t.Fatalf("update static.yaml: %v", err)
	}

	waitNotify(t, ch)
	snap := st.Snapshot()
	if len(snap.Apps) != 1 || snap.Apps[0].Name != "Proxmox" {
		t.Fatalf("expected reloaded Proxmox app, got %+v", snap.Apps)
	}
	if len(snap.Bookmarks) != 1 || snap.Bookmarks[0].Group != "Web" {
		t.Fatalf("expected reloaded Web bookmarks, got %+v", snap.Bookmarks)
	}

	// Remove file and verify static entries clear.
	if err := os.Remove(path); err != nil {
		t.Fatalf("remove static.yaml: %v", err)
	}
	waitNotify(t, ch)
	snap = st.Snapshot()
	if len(snap.Apps) != 0 || len(snap.Bookmarks) != 0 {
		t.Fatalf("expected empty static state after file removal, got %+v", snap)
	}
}

func waitNotify(t *testing.T, ch <-chan struct{}) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for store update notification")
	}
}
