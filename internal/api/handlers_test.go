package api

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aryanmaurya1/kluster/internal/model"
	"github.com/aryanmaurya1/kluster/internal/store"
)

func TestHealthzAndReadyzProbes(t *testing.T) {
	var ready atomic.Bool
	srv := NewServer(store.New(), ready.Load)
	mux := http.NewServeMux()
	srv.RegisterRoutes(mux)

	// /healthz should always return 200.
	req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected /healthz 200, got %d", rec.Code)
	}

	// /readyz should return 503 before synced.
	req = httptest.NewRequest(http.MethodGet, "/readyz", nil)
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected /readyz 503 before ready, got %d", rec.Code)
	}

	// /readyz should return 200 once synced.
	ready.Store(true)
	req = httptest.NewRequest(http.MethodGet, "/readyz", nil)
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected /readyz 200 after ready, got %d", rec.Code)
	}
}

func TestDashboardEndpoint(t *testing.T) {
	st := store.New()
	st.UpsertK8sApp(model.App{
		ID:         "ingress/default/immich",
		Name:       "Immich",
		URL:        "https://immich.lab.local",
		DisplayURL: "immich.lab.local",
		Group:      "Media",
		Icon:       "immich",
		Source:     model.SourceIngress,
		Namespace:  "default",
		Status:     model.StatusUp,
	})
	st.SetStaticConfig(nil, []model.BookmarkGroup{
		{
			Group: "Homelab",
			Items: []model.BookmarkItem{
				{Name: "Kubernetes docs", URL: "https://kubernetes.io/docs/", Icon: "kubernetes"},
			},
		},
	})

	srv := NewServer(st, nil)
	mux := http.NewServeMux()
	srv.RegisterRoutes(mux)

	req := httptest.NewRequest(http.MethodGet, "/api/dashboard", nil)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected /api/dashboard 200, got %d", rec.Code)
	}

	var got model.DashboardState
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode dashboard response: %v", err)
	}
	if len(got.Apps) != 1 || got.Apps[0].Name != "Immich" {
		t.Fatalf("unexpected apps: %+v", got.Apps)
	}
	if len(got.Bookmarks) != 1 || got.Bookmarks[0].Group != "Homelab" {
		t.Fatalf("unexpected bookmarks: %+v", got.Bookmarks)
	}
}

func TestEventsSSEStream(t *testing.T) {
	st := store.New()
	srv := NewServer(st, nil)
	mux := http.NewServeMux()
	srv.RegisterRoutes(mux)

	ts := httptest.NewServer(mux)
	defer ts.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, ts.URL+"/api/events", nil)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("connect SSE: %v", err)
	}
	defer resp.Body.Close()

	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		t.Fatalf("expected text/event-stream, got %q", ct)
	}

	reader := bufio.NewReader(resp.Body)
	firstEvent := readNextSSEData(t, reader)
	var initial model.DashboardState
	if err := json.Unmarshal([]byte(firstEvent), &initial); err != nil {
		t.Fatalf("parse initial SSE data: %v", err)
	}
	if len(initial.Apps) != 0 {
		t.Fatalf("expected 0 initial apps, got %d", len(initial.Apps))
	}

	st.UpsertK8sApp(model.App{
		ID:     "ingress/default/jellyfin",
		Name:   "Jellyfin",
		URL:    "https://jellyfin.lab.local",
		Group:  "Media",
		Source: model.SourceIngress,
	})

	secondEvent := readNextSSEData(t, reader)
	var updated model.DashboardState
	if err := json.Unmarshal([]byte(secondEvent), &updated); err != nil {
		t.Fatalf("parse updated SSE data: %v", err)
	}
	if len(updated.Apps) != 1 || updated.Apps[0].Name != "Jellyfin" {
		t.Fatalf("expected updated Jellyfin app in SSE, got %+v", updated.Apps)
	}
}

func readNextSSEData(t *testing.T, reader *bufio.Reader) string {
	t.Helper()
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			t.Fatalf("read SSE line: %v", err)
		}
		if strings.HasPrefix(line, "data: ") {
			return strings.TrimSpace(strings.TrimPrefix(line, "data: "))
		}
	}
}
