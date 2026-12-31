package api

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/aryanmaurya1/kluster/internal/model"
	"github.com/aryanmaurya1/kluster/internal/sleep"
	"github.com/aryanmaurya1/kluster/internal/store"
)

type stubSleepController struct {
	publicURL    string
	awake        bool
	managed      bool
	app          model.App
	wokeIDs      []string
	sleptIDs     []string
	pinned       map[string]bool
	pinDur       map[string]time.Duration
	idleUpdated  map[string]time.Duration
	sleptGroup   string
	sleptAll     bool
}

func (s *stubSleepController) PublicURL() string { return s.publicURL }

func (s *stubSleepController) CheckAndWakeForHost(_ context.Context, _, _ string) sleep.WakeCheckResult {
	return sleep.WakeCheckResult{
		Managed: s.managed,
		Awake:   s.awake,
		App:     s.app,
	}
}

func (s *stubSleepController) Wake(_ context.Context, appID string) error {
	s.wokeIDs = append(s.wokeIDs, appID)
	return nil
}

func (s *stubSleepController) Sleep(_ context.Context, appID string) error {
	s.sleptIDs = append(s.sleptIDs, appID)
	return nil
}

func (s *stubSleepController) SetPin(appID string, pinned bool, duration time.Duration) error {
	if s.pinned == nil {
		s.pinned = make(map[string]bool)
	}
	if s.pinDur == nil {
		s.pinDur = make(map[string]time.Duration)
	}
	s.pinned[appID] = pinned
	s.pinDur[appID] = duration
	return nil
}

func (s *stubSleepController) SetIdleTimeout(_ context.Context, appID string, idle time.Duration) error {
	if s.idleUpdated == nil {
		s.idleUpdated = make(map[string]time.Duration)
	}
	s.idleUpdated[appID] = idle
	return nil
}

func (s *stubSleepController) SleepGroup(_ context.Context, group string, all bool) ([]string, []string) {
	s.sleptGroup = group
	s.sleptAll = all
	return []string{s.app.ID}, nil
}

func (s *stubSleepController) SubscribeWake(appID string) (sleep.WakeProgress, <-chan sleep.WakeProgress, func(), error) {
	ch := make(chan sleep.WakeProgress, 1)
	prog := sleep.WakeProgress{
		AppID:     appID,
		AppName:   s.app.Name,
		TargetURL: s.app.URL,
		Status:    model.StatusWaking,
		Phase:     "Creating container",
	}
	return prog, ch, func() { close(ch) }, nil
}

func TestWakeCheckForwardAuth(t *testing.T) {
	st := store.New()
	stub := &stubSleepController{
		publicURL: "http://kluster.lab.local",
		managed:   true,
		awake:     false,
		app: model.App{
			ID:   "ingress/ctnr/ctnr/brave-lab-local",
			Name: "Brave",
			URL:  "http://brave.lab.local",
		},
	}

	mux := http.NewServeMux()
	srv := NewServer(st, nil)
	srv.SetSleepController(stub)
	srv.RegisterRoutes(mux)

	// 1. Browser navigation while sleeping -> 307 redirect to kluster /wake splash.
	req := httptest.NewRequest(http.MethodGet, "/api/wake-check", nil)
	req.Header.Set("X-Forwarded-Host", "brave.lab.local")
	req.Header.Set("X-Forwarded-Proto", "http")
	req.Header.Set("X-Forwarded-Uri", "/session?tab=1")
	req.Header.Set("Accept", "text/html,application/xhtml+xml")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusTemporaryRedirect {
		t.Fatalf("expected 307 redirect for browser wake-check, got %d", rec.Code)
	}
	loc := rec.Header().Get("Location")
	parsed, err := url.Parse(loc)
	if err != nil {
		t.Fatalf("invalid redirect Location %q: %v", loc, err)
	}
	if parsed.Host != "kluster.lab.local" || parsed.Path != "/wake" {
		t.Fatalf("unexpected redirect target: %s", loc)
	}
	if parsed.Query().Get("app") != stub.app.ID {
		t.Fatalf("unexpected app query param: %q", parsed.Query().Get("app"))
	}
	if parsed.Query().Get("return") != "http://brave.lab.local/session?tab=1" {
		t.Fatalf("unexpected return query param: %q", parsed.Query().Get("return"))
	}

	// 2. Non-browser API client while sleeping -> 503 JSON with Retry-After.
	apiReq := httptest.NewRequest(http.MethodGet, "/api/wake-check", nil)
	apiReq.Header.Set("X-Forwarded-Host", "brave.lab.local")
	apiReq.Header.Set("Accept", "application/json")
	apiRec := httptest.NewRecorder()
	mux.ServeHTTP(apiRec, apiReq)

	if apiRec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 for non-browser wake-check, got %d", apiRec.Code)
	}
	if apiRec.Header().Get("Retry-After") != "5" {
		t.Fatalf("expected Retry-After: 5, got %q", apiRec.Header().Get("Retry-After"))
	}

	// 3. Awake app -> 200 OK.
	stub.awake = true
	okReq := httptest.NewRequest(http.MethodGet, "/api/wake-check", nil)
	okReq.Header.Set("X-Forwarded-Host", "brave.lab.local")
	okRec := httptest.NewRecorder()
	mux.ServeHTTP(okRec, okReq)

	if okRec.Code != http.StatusOK {
		t.Fatalf("expected 200 OK for awake app, got %d", okRec.Code)
	}
}

func TestAppSleepWakePinAndSSEEndpoints(t *testing.T) {
	st := store.New()
	stub := &stubSleepController{
		publicURL: "http://kluster.lab.local",
		app: model.App{
			ID:   "ingress/ctnr/ctnr/brave-lab-local",
			Name: "Brave",
			URL:  "http://brave.lab.local",
		},
	}

	mux := http.NewServeMux()
	srv := NewServer(st, nil)
	srv.SetSleepController(stub)
	srv.RegisterRoutes(mux)

	// POST /api/apps/wake
	wakeRec := httptest.NewRecorder()
	wakeReq := httptest.NewRequest(http.MethodPost, "/api/apps/wake", bytes.NewBufferString(`{"id":"ingress/ctnr/ctnr/brave-lab-local"}`))
	mux.ServeHTTP(wakeRec, wakeReq)
	if wakeRec.Code != http.StatusAccepted || len(stub.wokeIDs) != 1 {
		t.Fatalf("unexpected wake response: code=%d woke=%v", wakeRec.Code, stub.wokeIDs)
	}

	// POST /api/apps/sleep
	sleepRec := httptest.NewRecorder()
	sleepReq := httptest.NewRequest(http.MethodPost, "/api/apps/sleep", bytes.NewBufferString(`{"id":"ingress/ctnr/ctnr/brave-lab-local"}`))
	mux.ServeHTTP(sleepRec, sleepReq)
	if sleepRec.Code != http.StatusOK || len(stub.sleptIDs) != 1 {
		t.Fatalf("unexpected sleep response: code=%d slept=%v", sleepRec.Code, stub.sleptIDs)
	}

	// POST /api/apps/pin
	pinRec := httptest.NewRecorder()
	pinReq := httptest.NewRequest(http.MethodPost, "/api/apps/pin", bytes.NewBufferString(`{"id":"ingress/ctnr/ctnr/brave-lab-local","pinned":true}`))
	mux.ServeHTTP(pinRec, pinReq)
	if pinRec.Code != http.StatusOK || !stub.pinned["ingress/ctnr/ctnr/brave-lab-local"] {
		t.Fatalf("unexpected pin response: code=%d pinned=%v", pinRec.Code, stub.pinned)
	}

	// GET /api/wake/events SSE initial frame.
	ts := httptest.NewServer(mux)
	defer ts.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sseReq, _ := http.NewRequestWithContext(ctx, http.MethodGet, ts.URL+"/api/wake/events?id="+url.QueryEscape(stub.app.ID), nil)
	resp, err := http.DefaultClient.Do(sseReq)
	if err != nil {
		t.Fatalf("wake SSE request failed: %v", err)
	}
	defer resp.Body.Close()

	scanner := bufio.NewScanner(resp.Body)
	var dataLine string
	for scanner.Scan() {
		line := scanner.Text()
		if strings.HasPrefix(line, "data: ") {
			dataLine = strings.TrimPrefix(line, "data: ")
			break
		}
	}
	if dataLine == "" {
		t.Fatal("expected initial SSE progress data frame")
	}
	var prog sleep.WakeProgress
	if err := json.Unmarshal([]byte(dataLine), &prog); err != nil {
		t.Fatalf("unmarshal SSE progress: %v", err)
	}
	if prog.AppName != "Brave" || prog.Phase != "Creating container" {
		t.Fatalf("unexpected wake progress payload: %+v", prog)
	}
}

func TestSPAFileServerWakeFallback(t *testing.T) {
	fsys := fstest.MapFS{
		"index.html":    &fstest.MapFile{Data: []byte("<html>kluster</html>")},
		"theme-init.js": &fstest.MapFile{Data: []byte("/* theme */")},
	}
	handler := SPAFileServer(fsys)

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/wake?app=foo", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "kluster") {
		t.Fatalf("expected /wake to serve index.html, got code=%d body=%q", rec.Code, rec.Body.String())
	}

	missingAsset := httptest.NewRecorder()
	handler.ServeHTTP(missingAsset, httptest.NewRequest(http.MethodGet, "/missing.js", nil))
	if missingAsset.Code != http.StatusNotFound {
		t.Fatalf("expected /missing.js to return 404, got %d", missingAsset.Code)
	}
}
