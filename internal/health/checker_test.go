package health

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/aryanmaurya1/kluster/internal/config"
	"github.com/aryanmaurya1/kluster/internal/model"
	"github.com/aryanmaurya1/kluster/internal/store"
)

func TestCheckerUpdatesAppStatuses(t *testing.T) {
	upServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer upServer.Close()

	getOnlyServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodHead {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer getOnlyServer.Close()

	downServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer downServer.Close()

	st := store.New()
	st.UpsertK8sApp(model.App{ID: "app/up", Name: "Up", URL: upServer.URL, Group: "Test", Source: model.SourceIngress})
	st.UpsertK8sApp(model.App{ID: "app/getonly", Name: "GetOnly", URL: getOnlyServer.URL, Group: "Test", Source: model.SourceIngress})
	st.UpsertK8sApp(model.App{ID: "app/down", Name: "Down", URL: downServer.URL, Group: "Test", Source: model.SourceIngress})

	checker := NewChecker(st, config.HealthCheckConfig{
		Enabled:  true,
		Interval: time.Minute,
		Timeout:  2 * time.Second,
	})

	checker.CheckOnce(context.Background())

	snap := st.Snapshot()
	got := make(map[string]model.AppStatus, len(snap.Apps))
	for _, app := range snap.Apps {
		got[app.ID] = app.Status
	}

	if got["app/up"] != model.StatusUp {
		t.Fatalf("expected app/up to be up, got %q", got["app/up"])
	}
	if got["app/getonly"] != model.StatusUp {
		t.Fatalf("expected app/getonly (HEAD->GET fallback) to be up, got %q", got["app/getonly"])
	}
	if got["app/down"] != model.StatusDown {
		t.Fatalf("expected app/down to be down, got %q", got["app/down"])
	}
}
