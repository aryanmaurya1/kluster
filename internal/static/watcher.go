package static

import (
	"context"
	"crypto/sha256"
	"errors"
	"log"
	"os"
	"strings"
	"time"

	"github.com/aryanmaurya1/kluster/internal/store"
)

const defaultWatchInterval = 2 * time.Second

// Watcher monitors static.yaml (including Kubernetes ConfigMap symlink updates)
// and reloads changes into the Store without restarting the process.
type Watcher struct {
	path        string
	store       *store.Store
	interval    time.Duration
	lastHash    [32]byte
	hasLoaded   bool
	lastMissing bool
}

// NewWatcher creates a Watcher for static.yaml at path.
func NewWatcher(path string, st *store.Store, interval time.Duration) *Watcher {
	if interval <= 0 {
		interval = defaultWatchInterval
	}
	return &Watcher{
		path:     strings.TrimSpace(path),
		store:    st,
		interval: interval,
	}
}

// ReloadOnce checks static.yaml and updates the Store if the file changed or was removed.
func (w *Watcher) ReloadOnce() error {
	if w.path == "" {
		return nil
	}

	data, err := os.ReadFile(w.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			if !w.hasLoaded || !w.lastMissing {
				w.store.SetStaticConfig(nil, nil)
				w.hasLoaded = true
				w.lastMissing = true
				w.lastHash = [32]byte{}
			}
			return nil
		}
		return err
	}

	sum := sha256.Sum256(data)
	if w.hasLoaded && !w.lastMissing && sum == w.lastHash {
		return nil
	}

	apps, bookmarks, err := Parse(data)
	if err != nil {
		return err
	}

	w.store.SetStaticConfig(apps, bookmarks)
	w.lastHash = sum
	w.hasLoaded = true
	w.lastMissing = false
	log.Printf("loaded static config from %s (%d apps, %d bookmark groups)", w.path, len(apps), len(bookmarks))
	return nil
}

// Run performs an initial load and watches for changes until ctx is cancelled.
func (w *Watcher) Run(ctx context.Context) error {
	if err := w.ReloadOnce(); err != nil {
		log.Printf("static config initial load error: %v", err)
	}

	if w.path == "" {
		<-ctx.Done()
		return nil
	}

	ticker := time.NewTicker(w.interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			if err := w.ReloadOnce(); err != nil {
				log.Printf("static config reload error: %v", err)
			}
		}
	}
}
