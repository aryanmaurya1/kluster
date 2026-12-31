package health

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aryanmaurya1/kluster/internal/config"
	"github.com/aryanmaurya1/kluster/internal/model"
	"github.com/aryanmaurya1/kluster/internal/store"
)

func TestCheckerSkipsSleepingAndUsesInternalProbeForSleepEnabledApps(t *testing.T) {
	var traefikHits atomic.Int32
	var internalHits atomic.Int32

	traefikSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		traefikHits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer traefikSrv.Close()

	internalSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		internalHits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer internalSrv.Close()

	st := store.New()
	st.UpsertK8sApp(model.App{
		ID:               "app-sleeping",
		Name:             "Sleeping App",
		URL:              traefikSrv.URL,
		ProbeURL:         traefikSrv.URL,
		InternalProbeURL: internalSrv.URL,
		Source:           model.SourceIngress,
	})
	st.UpdateAppSleep("app-sleeping", &model.SleepInfo{Enabled: true}, model.StatusSleeping)

	st.UpsertK8sApp(model.App{
		ID:               "app-awake",
		Name:             "Awake Sleep-Enabled App",
		URL:              traefikSrv.URL,
		ProbeURL:         traefikSrv.URL,
		InternalProbeURL: internalSrv.URL,
		Source:           model.SourceIngress,
	})
	st.UpdateAppSleep("app-awake", &model.SleepInfo{Enabled: true, ReadyReplicas: 1, DesiredReplicas: 1}, "")

	st.UpsertK8sApp(model.App{
		ID:               "app-pending-reconcile",
		Name:             "Pending Sleep Reconcile",
		URL:              traefikSrv.URL,
		ProbeURL:         traefikSrv.URL,
		InternalProbeURL: internalSrv.URL,
		Source:           model.SourceIngress,
		Annotations: map[string]string{
			"kluster.io/sleep": "true",
		},
	})

	checker := NewChecker(st, config.HealthCheckConfig{
		Enabled:  true,
		Interval: time.Minute,
		Timeout:  2 * time.Second,
	})
	checker.CheckOnce(context.Background())

	if traefikHits.Load() != 0 {
		t.Fatalf("expected 0 hits to Traefik ProbeURL for sleep-enabled apps, got %d", traefikHits.Load())
	}
	if internalHits.Load() != 1 {
		t.Fatalf("expected exactly 1 hit to InternalProbeURL (only awake app), got %d", internalHits.Load())
	}

	sleepingApp, ok := st.GetApp("app-sleeping")
	if !ok || sleepingApp.Status != model.StatusSleeping {
		t.Fatalf("expected sleeping app status preserved, got %+v", sleepingApp)
	}
	awakeApp, ok := st.GetApp("app-awake")
	if !ok || awakeApp.Status != model.StatusUp {
		t.Fatalf("expected awake app status up, got %+v", awakeApp)
	}
}
