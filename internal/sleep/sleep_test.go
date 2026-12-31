package sleep

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aryanmaurya1/kluster/internal/config"
	"github.com/aryanmaurya1/kluster/internal/model"
	"github.com/aryanmaurya1/kluster/internal/store"
)

func TestParseTraefikMetricsAndMatchServiceTraffic(t *testing.T) {
	sample := `
# HELP traefik_service_requests_total How many HTTP requests processed on a service
# TYPE traefik_service_requests_total counter
traefik_service_requests_total{code="0",method="GET",protocol="websocket",service="ctnr-firefox-3000@kubernetes"} 6
traefik_service_requests_total{code="200",method="GET",protocol="http",service="ctnr-firefox-3000@kubernetes"} 25
traefik_service_requests_total{code="200",method="GET",protocol="http",service="ctnr-firefox-alt-3000@kubernetes"} 99
traefik_service_requests_total{code="200",method="HEAD",protocol="http",service="kube-system-vmpire-http@kubernetes"} 12
traefik_service_open_connections{method="GET",protocol="websocket",service="ctnr-firefox-3000@kubernetes"} 2
`
	snap := ParseTraefikMetrics(strings.NewReader(sample))

	tr, ok := MatchServiceTraffic(snap, "ctnr", "firefox", "3000")
	if !ok {
		t.Fatal("expected match for ctnr/firefox:3000")
	}
	if tr.RequestsTotal != 31 {
		t.Fatalf("expected RequestsTotal=31, got %v", tr.RequestsTotal)
	}
	if tr.OpenConnections != 2 {
		t.Fatalf("expected OpenConnections=2, got %v", tr.OpenConnections)
	}

	// Empty port must not accidentally match ctnr-firefox-alt-3000.
	trNoPort, ok := MatchServiceTraffic(snap, "ctnr", "firefox", "")
	if !ok || trNoPort.RequestsTotal != 31 {
		t.Fatalf("expected RequestsTotal=31 without matching firefox-alt, got ok=%v total=%v", ok, trNoPort.RequestsTotal)
	}

	trVM, ok := MatchServiceTraffic(snap, "kube-system", "vmpire", "http")
	if !ok || trVM.RequestsTotal != 12 {
		t.Fatalf("expected kube-system/vmpire:http total=12, got ok=%v total=%v", ok, trVM.RequestsTotal)
	}
}

func TestParseTargetAnnotation(t *testing.T) {
	tests := []struct {
		raw       string
		defaultNS string
		want      WorkloadTarget
		wantErr   bool
	}{
		{"deployment/brave", "ctnr", WorkloadTarget{Kind: "Deployment", Namespace: "ctnr", Name: "brave"}, false},
		{"deploy/arr/bazarr", "ctnr", WorkloadTarget{Kind: "Deployment", Namespace: "arr", Name: "bazarr"}, false},
		{"sts/db", "default", WorkloadTarget{Kind: "StatefulSet", Namespace: "default", Name: "db"}, false},
		{"vm/default/debian-primary", "virt", WorkloadTarget{}, true},
		{"cronjob/foo", "default", WorkloadTarget{}, true},
		{"invalid", "default", WorkloadTarget{}, true},
	}

	for _, tc := range tests {
		got, err := ParseTargetAnnotation(tc.raw, tc.defaultNS)
		if tc.wantErr {
			if err == nil {
				t.Errorf("ParseTargetAnnotation(%q): expected error, got %+v", tc.raw, got)
			}
			continue
		}
		if err != nil {
			t.Errorf("ParseTargetAnnotation(%q): unexpected error: %v", tc.raw, err)
			continue
		}
		if got != tc.want {
			t.Errorf("ParseTargetAnnotation(%q) = %+v, want %+v", tc.raw, got, tc.want)
		}
	}
}

type fakeScaler struct {
	mu          sync.Mutex
	target      WorkloadTarget
	state       WorkloadState
	scaleUpCnt  int
	scaleDnCnt  int
	readyOnWake bool
}

func (f *fakeScaler) ResolveTarget(_ context.Context, _ model.App) (WorkloadTarget, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.target, nil
}

func (f *fakeScaler) Inspect(_ context.Context, _ WorkloadTarget) (WorkloadState, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.state, nil
}

func (f *fakeScaler) ScaleUp(_ context.Context, _ WorkloadTarget, replicas int32) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.scaleUpCnt++
	f.state.DesiredReplicas = replicas
	if f.readyOnWake {
		f.state.ReadyReplicas = replicas
		f.state.WakePhase = "Ready"
	} else {
		f.state.ReadyReplicas = 0
		f.state.WakePhase = "Creating container"
	}
	return nil
}

func (f *fakeScaler) ScaleDown(_ context.Context, _ WorkloadTarget) (int32, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.scaleDnCnt++
	prev := f.state.DesiredReplicas
	if prev <= 0 {
		prev = 1
	}
	f.state.DesiredReplicas = 0
	f.state.ReadyReplicas = 0
	f.state.RestoreReplicas = prev
	f.state.WakePhase = "Sleeping"
	return prev, nil
}

func (f *fakeScaler) FetchRecentLogs(_ context.Context, _ WorkloadTarget, _ string, _ int64) ([]string, error) {
	return []string{"starting browser container..."}, nil
}

func (f *fakeScaler) SetIdleAnnotation(_ context.Context, _ model.App, _ string) error {
	return nil
}

type fakeScraper struct {
	mu   sync.Mutex
	snap MetricsSnapshot
}

func (f *fakeScraper) Scrape(_ context.Context) (MetricsSnapshot, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make(MetricsSnapshot, len(f.snap))
	for k, v := range f.snap {
		out[k] = v
	}
	return out, nil
}

func TestControllerAutoSleepPinAndWakeOnHTTP(t *testing.T) {
	st := store.New()
	st.SetSleepEnabled(true)

	// Shared Ingress app with sleep annotation inherited from its backing Service.
	appID := "ingress/ctnr/ctnr/brave-lab-local"
	st.ReplaceResourceApps("ingress/ctnr/ctnr", []model.App{
		{
			ID:               appID,
			Name:             "Brave",
			URL:              "http://brave.lab.local",
			InternalProbeURL: "https://brave.ctnr.svc.cluster.local:3001",
			ServiceKey:       "ctnr/brave",
			TargetService:    "brave:3001",
			Namespace:        "ctnr",
			Source:           model.SourceIngress,
			Status:           model.StatusUp,
		},
	})
	st.SetServiceAnnotations("ctnr/brave", map[string]string{
		"kluster.io/sleep":      "true",
		"kluster.io/sleep-idle": "5m",
	})

	scaler := &fakeScaler{
		target: WorkloadTarget{Kind: "Deployment", Namespace: "ctnr", Name: "brave"},
		state: WorkloadState{
			DesiredReplicas: 1,
			ReadyReplicas:   1,
			RestoreReplicas: 1,
			EstimatedMemMB:  512,
			WakePhase:       "Ready",
		},
		readyOnWake: true,
	}
	scraper := &fakeScraper{
		snap: MetricsSnapshot{
			"ctnr-brave-3001@kubernetes": {RequestsTotal: 10, OpenConnections: 1},
		},
	}

	now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	ctrl := NewController(config.SleepConfig{
		Enabled:             true,
		PublicURL:           "http://kluster.lab.local",
		DefaultIdle:         20 * time.Minute,
		PollInterval:        15 * time.Second,
		WakeTimeout:         30 * time.Second,
		ProtectedNamespaces: []string{"kube-system"},
	}, st, scaler, scraper)
	ctrl.nowFn = func() time.Time { return now }
	ctrl.probeFn = func(_ context.Context, _ string) bool { return true }

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Initial reconcile establishes baseline while open connection is active.
	ctrl.ReconcileOnce(ctx)

	// Advance 10m with open connection still active -> must NOT sleep.
	now = now.Add(10 * time.Minute)
	ctrl.ReconcileOnce(ctx)
	if scaler.scaleDnCnt != 0 {
		t.Fatalf("expected open connection to prevent auto-sleep, scaleDnCnt=%d", scaler.scaleDnCnt)
	}

	// Close connection, advance 6m (> 5m idle), reconcile -> must auto-sleep.
	scraper.mu.Lock()
	scraper.snap["ctnr-brave-3001@kubernetes"] = ServiceTraffic{RequestsTotal: 10, OpenConnections: 0}
	scraper.mu.Unlock()
	now = now.Add(6 * time.Minute)
	ctrl.ReconcileOnce(ctx)

	if scaler.scaleDnCnt != 1 {
		t.Fatalf("expected auto-sleep after idle timeout, scaleDnCnt=%d", scaler.scaleDnCnt)
	}

	snap := st.Snapshot()
	if snap.Summary.SleepingApps != 1 || snap.Summary.SavedMemoryMB != 512 {
		t.Fatalf("unexpected sleeping summary: %+v", snap.Summary)
	}
	if snap.Apps[0].Status != model.StatusSleeping {
		t.Fatalf("expected app status sleeping, got %q", snap.Apps[0].Status)
	}

	// Subscribe to wake events, then hit ForwardAuth CheckAndWakeForHost.
	_, ch, unsub, err := ctrl.SubscribeWake(appID)
	if err != nil {
		t.Fatalf("SubscribeWake failed: %v", err)
	}
	defer unsub()

	res := ctrl.CheckAndWakeForHost(ctx, "brave.lab.local", "/")
	if !res.Managed || res.Awake {
		t.Fatalf("expected Managed=true Awake=false for sleeping host, got %+v", res)
	}

	// Wait for wake progress event reporting ready=true.
	deadline := time.After(4 * time.Second)
	gotReady := false
	for !gotReady {
		select {
		case prog := <-ch:
			if prog.Ready {
				gotReady = true
			}
		case <-deadline:
			t.Fatal("timed out waiting for wake progress ready=true")
		}
	}

	// Now CheckAndWakeForHost must return Awake=true immediately.
	res2 := ctrl.CheckAndWakeForHost(ctx, "brave.lab.local", "/")
	if !res2.Managed || !res2.Awake {
		t.Fatalf("expected Managed=true Awake=true after wake, got %+v", res2)
	}

	// Pinning prevents future auto-sleep.
	if err := ctrl.SetPin(appID, true, 0); err != nil {
		t.Fatalf("SetPin failed: %v", err)
	}
	now = now.Add(30 * time.Minute)
	ctrl.ReconcileOnce(ctx)
	if scaler.scaleDnCnt != 1 {
		t.Fatalf("expected pinned app not to auto-sleep, scaleDnCnt=%d", scaler.scaleDnCnt)
	}
}

func TestControllerProtectsCriticalNamespaces(t *testing.T) {
	st := store.New()
	appID := "ingress/kube-system/kluster"
	st.ReplaceResourceApps(appID, []model.App{
		{
			ID:        appID,
			Name:      "kluster",
			URL:       "http://kluster.lab.local",
			Namespace: "kube-system",
			Source:    model.SourceIngress,
			Annotations: map[string]string{
				"kluster.io/sleep": "true",
			},
		},
	})

	scaler := &fakeScaler{
		target: WorkloadTarget{Kind: "Deployment", Namespace: "kube-system", Name: "kluster"},
		state:  WorkloadState{DesiredReplicas: 1, ReadyReplicas: 1},
	}
	ctrl := NewController(config.SleepConfig{
		Enabled:             true,
		ProtectedNamespaces: []string{"kube-system"},
	}, st, scaler, nil)

	ctrl.ReconcileOnce(context.Background())
	if err := ctrl.Sleep(context.Background(), appID); err == nil {
		t.Fatal("expected error refusing to sleep workload in protected namespace kube-system")
	}
}

func TestControllerWaitsForHTTPReadinessBeforeCompletingWake(t *testing.T) {
	var httpReady atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if !httpReady.Load() {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	st := store.New()
	appID := "ingress/ctnr/ctnr-firefox-vivaldi/firefox-lab-local"
	st.ReplaceResourceApps("ingress/ctnr/ctnr-firefox-vivaldi", []model.App{
		{
			ID:               appID,
			Name:             "Firefox",
			URL:              "https://firefox.lab.local",
			InternalProbeURL: srv.URL,
			ServiceKey:       "ctnr/firefox",
			TargetService:    "firefox:3000",
			Namespace:        "ctnr",
			Source:           model.SourceIngress,
			Annotations: map[string]string{
				"kluster.io/sleep": "true",
			},
		},
	})

	// Simulate a pod without a Kubernetes readinessProbe (ReadyReplicas becomes 1 immediately,
	// before the app's HTTP/WebSocket server finishes starting).
	scaler := &fakeScaler{
		target:      WorkloadTarget{Kind: "Deployment", Namespace: "ctnr", Name: "firefox"},
		state:       WorkloadState{DesiredReplicas: 0, ReadyReplicas: 0, RestoreReplicas: 1},
		readyOnWake: true,
	}

	ctrl := NewController(config.SleepConfig{
		Enabled:     true,
		WakeTimeout: 10 * time.Second,
	}, st, scaler, nil)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ctrl.ReconcileOnce(ctx)

	_, ch, unsub, err := ctrl.SubscribeWake(appID)
	if err != nil {
		t.Fatalf("SubscribeWake failed: %v", err)
	}
	defer unsub()

	if err := ctrl.Wake(ctx, appID); err != nil {
		t.Fatalf("Wake failed: %v", err)
	}

	// First progress after ReadyReplicas==1 must wait for HTTP server, NOT report Ready=true.
	sawWaitingHTTP := false
	deadline := time.After(3 * time.Second)
	for !sawWaitingHTTP {
		select {
		case prog := <-ch:
			if prog.Ready {
				t.Fatalf("expected controller to wait for HTTP readiness, got premature Ready=true: %+v", prog)
			}
			if prog.Phase == "Waiting for HTTP server" {
				sawWaitingHTTP = true
			}
		case <-deadline:
			t.Fatal("timed out waiting for 'Waiting for HTTP server' phase")
		}
	}

	// Now simulate Selkies binding port 3000 and returning HTTP 200.
	httpReady.Store(true)
	readyDeadline := time.After(3 * time.Second)
	for {
		select {
		case prog := <-ch:
			if prog.Ready {
				return
			}
		case <-readyDeadline:
			t.Fatal("timed out waiting for Ready=true once HTTP returned 200")
		}
	}
}

func TestTimedPinQuietHoursGroupSleepAndIdleEdit(t *testing.T) {
	// Test quiet hours helper for both same-day and midnight-wrapping schedules.
	t0300 := time.Date(2027, 1, 1, 3, 0, 0, 0, time.UTC)
	t1400 := time.Date(2027, 1, 1, 14, 0, 0, 0, time.UTC)
	if !inQuietHours("00:00-08:00@UTC", t0300) {
		t.Fatal("expected 03:00 UTC to be in 00:00-08:00@UTC")
	}
	if inQuietHours("00:00-08:00@UTC", t1400) {
		t.Fatal("expected 14:00 UTC not to be in 00:00-08:00@UTC")
	}
	if !inQuietHours("23:00-07:00@UTC", t0300) {
		t.Fatal("expected 03:00 UTC to be in midnight-wrapping 23:00-07:00@UTC")
	}

	st := store.New()
	appID := "ingress/ctnr/ctnr/brave-lab-local"
	st.ReplaceResourceApps("ingress/ctnr/ctnr", []model.App{
		{
			ID:        appID,
			Name:      "Brave",
			Group:     "Dev & Tools",
			URL:       "http://brave.lab.local",
			Namespace: "ctnr",
			Source:    model.SourceIngress,
			Annotations: map[string]string{
				"kluster.io/sleep":      "true",
				"kluster.io/sleep-idle": "30m",
			},
		},
	})
	// Record real measured memory from metrics-server.
	st.SetAppMetrics(map[string]model.AppMetrics{
		appID: {MemoryMB: 780, CPUMillis: 120, PodCount: 1, ReadyPods: 1},
	})

	scaler := &fakeScaler{
		target: WorkloadTarget{Kind: "Deployment", Namespace: "ctnr", Name: "brave"},
		state:  WorkloadState{DesiredReplicas: 1, ReadyReplicas: 1, EstimatedMemMB: 256},
	}

	now := time.Date(2027, 1, 1, 10, 0, 0, 0, time.UTC)
	ctrl := NewController(config.SleepConfig{Enabled: true, DefaultIdle: 20 * time.Minute}, st, scaler, nil)
	ctrl.nowFn = func() time.Time { return now }
	ctrl.ReconcileOnce(context.Background())

	// Verify measured memory overrides static 256 MB estimate.
	app, _ := st.GetApp(appID)
	if app.Sleep == nil || app.Sleep.EstimatedMemMB != 780 || app.Sleep.MeasuredMemMB != 780 {
		t.Fatalf("expected measured 780MB to override 256MB estimate, got %+v", app.Sleep)
	}

	// Timed pin for 1h prevents sleep at +45m, then expires at +65m.
	if err := ctrl.SetPin(appID, true, time.Hour); err != nil {
		t.Fatalf("SetPin(1h) failed: %v", err)
	}
	now = now.Add(45 * time.Minute)
	ctrl.ReconcileOnce(context.Background())
	if scaler.scaleDnCnt != 0 {
		t.Fatalf("expected timed pin to keep app awake at +45m")
	}

	// Update idle timeout to 5m via SetIdleTimeout.
	if err := ctrl.SetIdleTimeout(context.Background(), appID, 5*time.Minute); err != nil {
		t.Fatalf("SetIdleTimeout failed: %v", err)
	}
	// Advance past 1h pin expiration -> pin clears; advance another 6m -> auto-sleeps!
	now = now.Add(20 * time.Minute)
	ctrl.ReconcileOnce(context.Background())
	app, _ = st.GetApp(appID)
	if app.Sleep.Pinned {
		t.Fatal("expected timed pin to expire after 1h")
	}

	// Test SleepGroup sleeps awake unpinned apps in group.
	slept, _ := ctrl.SleepGroup(context.Background(), "Dev & Tools", false)
	if len(slept) != 1 || slept[0] != appID {
		t.Fatalf("expected SleepGroup to sleep brave, got slept=%v", slept)
	}
}
