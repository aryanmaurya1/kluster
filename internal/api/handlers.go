package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/aryanmaurya1/kluster/internal/model"
	"github.com/aryanmaurya1/kluster/internal/sleep"
	"github.com/aryanmaurya1/kluster/internal/store"
)

// ReadinessCheck reports whether the backend has completed initial sync.
type ReadinessCheck func() bool

// SleepController defines the sleep/wake operations exposed over the HTTP API.
type SleepController interface {
	PublicURL() string
	CheckAndWakeForHost(ctx context.Context, rawHost, reqPath string) sleep.WakeCheckResult
	Wake(ctx context.Context, appID string) error
	Sleep(ctx context.Context, appID string) error
	SetPin(appID string, pinned bool, duration time.Duration) error
	SetIdleTimeout(ctx context.Context, appID string, idle time.Duration) error
	SleepGroup(ctx context.Context, group string, all bool) ([]string, []string)
	SubscribeWake(appID string) (sleep.WakeProgress, <-chan sleep.WakeProgress, func(), error)
}

// WorkloadOperator defines pod diagnostics, live log tailing, and rolling restart operations.
type WorkloadOperator interface {
	GetDiagnostics(ctx context.Context, appID, podName, containerName string, tailLines int64) (model.AppDiagnostics, error)
	StreamLogs(ctx context.Context, appID, podName, containerName string, tailLines int64, onLine func(string) error) error
	Restart(ctx context.Context, appID string) (string, error)
}

const defaultCSP = "default-src 'self'; img-src 'self' https: http: data:; base-uri 'none'; form-action 'self'; frame-ancestors 'none'; object-src 'none'"

// SecurityHeaders wraps an http.Handler to attach baseline browser security headers.
func SecurityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Content-Security-Policy", defaultCSP)
		next.ServeHTTP(w, r)
	})
}

// Server exposes HTTP API, SSE, and Kubernetes probe endpoints for kluster.
type Server struct {
	startedAt time.Time
	store     *store.Store
	readyFn   ReadinessCheck
	sleep     SleepController
	workloads WorkloadOperator
}

// NewServer creates a new API server backed by the given Store and readiness check.
func NewServer(st *store.Store, readyFn ReadinessCheck) *Server {
	if st == nil {
		st = store.New()
	}
	return &Server{
		startedAt: time.Now().UTC(),
		store:     st,
		readyFn:   readyFn,
	}
}

// SetSleepController attaches the optional Wake-on-HTTP / Auto-Sleep controller.
func (s *Server) SetSleepController(ctrl SleepController) {
	s.sleep = ctrl
}

// SetWorkloadOps attaches the optional Kubernetes pod diagnostics, log streaming, and restart operator.
func (s *Server) SetWorkloadOps(ops WorkloadOperator) {
	s.workloads = ops
}

// RegisterRoutes registers API and probe routes on the given ServeMux.
func (s *Server) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/health", s.handleHealth)
	mux.HandleFunc("GET /api/status", s.handleStatus)
	mux.HandleFunc("GET /api/dashboard", s.handleDashboard)
	mux.HandleFunc("GET /api/events", s.handleEvents)
	mux.HandleFunc("GET /api/wake-check", s.handleWakeCheck)
	mux.HandleFunc("POST /api/wake-check", s.handleWakeCheck)
	mux.HandleFunc("PUT /api/wake-check", s.handleWakeCheck)
	mux.HandleFunc("PATCH /api/wake-check", s.handleWakeCheck)
	mux.HandleFunc("DELETE /api/wake-check", s.handleWakeCheck)
	mux.HandleFunc("OPTIONS /api/wake-check", s.handleWakeCheck)
	mux.HandleFunc("POST /api/apps/wake", s.handleAppWake)
	mux.HandleFunc("POST /api/apps/sleep", s.handleAppSleep)
	mux.HandleFunc("POST /api/apps/pin", s.handleAppPin)
	mux.HandleFunc("POST /api/apps/idle", s.handleAppIdle)
	mux.HandleFunc("POST /api/apps/sleep-group", s.handleSleepGroup)
	mux.HandleFunc("GET /api/apps/diagnostics", s.handleAppDiagnostics)
	mux.HandleFunc("GET /api/apps/logs/stream", s.handleAppLogStream)
	mux.HandleFunc("POST /api/apps/restart", s.handleAppRestart)
	mux.HandleFunc("GET /api/wake/events", s.handleWakeEvents)
	mux.HandleFunc("GET /healthz", s.handleHealth)
	mux.HandleFunc("GET /readyz", s.handleReady)
}

// SPAFileServer serves static web assets and falls back to index.html for client-side routes like /wake.
func SPAFileServer(staticFS fs.FS) http.Handler {
	fileServer := http.FileServer(http.FS(staticFS))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		clean := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		if clean == "" || clean == "." {
			fileServer.ServeHTTP(w, r)
			return
		}
		if _, err := fs.Stat(staticFS, clean); err == nil {
			fileServer.ServeHTTP(w, r)
			return
		}
		// Serve index.html for SPA routes without an extension (e.g. /wake).
		if !strings.Contains(path.Base(clean), ".") {
			r2 := r.Clone(r.Context())
			r2.URL.Path = "/"
			fileServer.ServeHTTP(w, r2)
			return
		}
		http.NotFound(w, r)
	})
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{
		"status": "ok",
	})
}

func (s *Server) handleReady(w http.ResponseWriter, r *http.Request) {
	if s.readyFn != nil && !s.readyFn() {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{
			"status": "not ready",
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{
		"status": "ready",
	})
}

func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	hostname, _ := os.Hostname()
	writeJSON(w, http.StatusOK, map[string]any{
		"name":      "kluster",
		"status":    "online",
		"hostname":  hostname,
		"goVersion": runtime.Version(),
		"startedAt": s.startedAt.Format(time.RFC3339),
		"uptimeSec": int64(time.Since(s.startedAt).Seconds()),
	})
}

func (s *Server) handleDashboard(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.store.Snapshot())
}

func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")

	ch, unsubscribe := s.store.Subscribe()
	defer unsubscribe()

	if err := s.writeSSEUpdate(w, flusher); err != nil {
		return
	}

	keepAlive := time.NewTicker(30 * time.Second)
	defer keepAlive.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case <-ch:
			if err := s.writeSSEUpdate(w, flusher); err != nil {
				return
			}
		case <-keepAlive.C:
			if _, err := fmt.Fprint(w, ": keepalive\n\n"); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}

func (s *Server) writeSSEUpdate(w http.ResponseWriter, flusher http.Flusher) error {
	payload, err := json.Marshal(s.store.Snapshot())
	if err != nil {
		return err
	}
	if _, err := fmt.Fprintf(w, "event: update\ndata: %s\n\n", payload); err != nil {
		return err
	}
	flusher.Flush()
	return nil
}

func (s *Server) handleWakeCheck(w http.ResponseWriter, r *http.Request) {
	if s.sleep == nil || r.Header.Get("X-Kluster-Probe") == "1" {
		w.WriteHeader(http.StatusOK)
		return
	}

	fwdHost := strings.TrimSpace(r.Header.Get("X-Forwarded-Host"))
	if fwdHost == "" {
		fwdHost = strings.TrimSpace(r.Host)
	}
	fwdURI := strings.TrimSpace(r.Header.Get("X-Forwarded-Uri"))
	if fwdURI == "" {
		fwdURI = "/"
	}
	fwdProto := strings.ToLower(strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")))
	if fwdProto != "http" && fwdProto != "https" {
		fwdProto = "http"
	}

	res := s.sleep.CheckAndWakeForHost(r.Context(), fwdHost, fwdURI)
	if !res.Managed || res.Awake {
		w.WriteHeader(http.StatusOK)
		return
	}

	wakeURL := s.buildWakeRedirectURL(r, res.App, fwdProto, fwdHost, fwdURI)
	w.Header().Set("Cache-Control", "no-store")

	accept := strings.ToLower(r.Header.Get("Accept"))
	fwdMethod := strings.ToUpper(strings.TrimSpace(r.Header.Get("X-Forwarded-Method")))
	isBrowserNav := strings.Contains(accept, "text/html") && (fwdMethod == "" || fwdMethod == http.MethodGet || fwdMethod == http.MethodHead)

	if isBrowserNav && wakeURL != "" {
		http.Redirect(w, r, wakeURL, http.StatusTemporaryRedirect)
		return
	}

	w.Header().Set("Retry-After", "5")
	writeJSON(w, http.StatusServiceUnavailable, map[string]any{
		"status":  "waking",
		"appId":   res.App.ID,
		"appName": res.App.Name,
		"wakeUrl": wakeURL,
	})
}

func (s *Server) buildWakeRedirectURL(r *http.Request, app model.App, fwdProto, fwdHost, fwdURI string) string {
	base := strings.TrimRight(strings.TrimSpace(s.sleep.PublicURL()), "/")
	if base == "" {
		scheme := "http"
		if r.TLS != nil {
			scheme = "https"
		}
		if r.Host != "" {
			base = scheme + "://" + r.Host
		}
	}

	returnURL := app.URL
	if sanitized := buildSafeReturnURL(fwdProto, fwdHost, fwdURI); sanitized != "" {
		returnURL = sanitized
	}

	q := url.Values{}
	q.Set("app", app.ID)
	if returnURL != "" {
		q.Set("return", returnURL)
	}
	if base == "" {
		return "/wake?" + q.Encode()
	}
	return base + "/wake?" + q.Encode()
}

func buildSafeReturnURL(proto, host, rawURI string) string {
	if proto != "http" && proto != "https" {
		return ""
	}
	host = strings.TrimSpace(host)
	if host == "" || strings.ContainsAny(host, " \t\r\n/@\\") {
		return ""
	}
	uri := strings.TrimSpace(rawURI)
	if uri == "" {
		uri = "/"
	}
	if !strings.HasPrefix(uri, "/") || strings.HasPrefix(uri, "//") || strings.ContainsAny(uri, "\r\n") {
		uri = "/"
	}
	parsed, err := url.Parse(proto + "://" + host + uri)
	if err != nil || parsed.Host != host {
		return ""
	}
	return parsed.String()
}

type appIDRequest struct {
	ID string `json:"id"`
}

type appPinRequest struct {
	ID          string `json:"id"`
	Pinned      bool   `json:"pinned"`
	DurationSec int64  `json:"durationSec,omitempty"`
}

type appIdleRequest struct {
	ID   string `json:"id"`
	Idle string `json:"idle"`
}

type sleepGroupRequest struct {
	Group string `json:"group,omitempty"`
	All   bool   `json:"all,omitempty"`
}

func (s *Server) handleAppWake(w http.ResponseWriter, r *http.Request) {
	if s.sleep == nil {
		writeJSON(w, http.StatusNotImplemented, map[string]string{"error": "sleep controller is disabled"})
		return
	}
	var req appIDRequest
	if err := decodeJSONBody(w, r, &req); err != nil || strings.TrimSpace(req.ID) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "valid app id is required"})
		return
	}
	if err := s.sleep.Wake(r.Context(), req.ID); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"status": "waking", "id": req.ID})
}

func (s *Server) handleAppSleep(w http.ResponseWriter, r *http.Request) {
	if s.sleep == nil {
		writeJSON(w, http.StatusNotImplemented, map[string]string{"error": "sleep controller is disabled"})
		return
	}
	var req appIDRequest
	if err := decodeJSONBody(w, r, &req); err != nil || strings.TrimSpace(req.ID) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "valid app id is required"})
		return
	}
	if err := s.sleep.Sleep(r.Context(), req.ID); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "sleeping", "id": req.ID})
}

func (s *Server) handleAppPin(w http.ResponseWriter, r *http.Request) {
	if s.sleep == nil {
		writeJSON(w, http.StatusNotImplemented, map[string]string{"error": "sleep controller is disabled"})
		return
	}
	var req appPinRequest
	if err := decodeJSONBody(w, r, &req); err != nil || strings.TrimSpace(req.ID) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "valid app id is required"})
		return
	}
	var dur time.Duration
	if req.DurationSec > 0 {
		dur = time.Duration(req.DurationSec) * time.Second
	}
	if err := s.sleep.SetPin(req.ID, req.Pinned, dur); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": req.ID, "pinned": req.Pinned, "durationSec": req.DurationSec})
}

func (s *Server) handleAppIdle(w http.ResponseWriter, r *http.Request) {
	if s.sleep == nil {
		writeJSON(w, http.StatusNotImplemented, map[string]string{"error": "sleep controller is disabled"})
		return
	}
	var req appIdleRequest
	if err := decodeJSONBody(w, r, &req); err != nil || strings.TrimSpace(req.ID) == "" || strings.TrimSpace(req.Idle) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "valid app id and idle duration are required"})
		return
	}
	dur, err := time.ParseDuration(strings.TrimSpace(req.Idle))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid idle duration (example: 15m, 1h)"})
		return
	}
	if err := s.sleep.SetIdleTimeout(r.Context(), req.ID, dur); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": req.ID, "idle": strings.TrimSpace(req.Idle)})
}

func (s *Server) handleSleepGroup(w http.ResponseWriter, r *http.Request) {
	if s.sleep == nil {
		writeJSON(w, http.StatusNotImplemented, map[string]string{"error": "sleep controller is disabled"})
		return
	}
	var req sleepGroupRequest
	if err := decodeJSONBody(w, r, &req); err != nil || (!req.All && strings.TrimSpace(req.Group) == "") {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "specify group or all=true"})
		return
	}
	slept, skipped := s.sleep.SleepGroup(r.Context(), req.Group, req.All)
	writeJSON(w, http.StatusOK, map[string]any{
		"slept":   slept,
		"skipped": skipped,
	})
}

func (s *Server) handleAppDiagnostics(w http.ResponseWriter, r *http.Request) {
	if s.workloads == nil {
		writeJSON(w, http.StatusNotImplemented, map[string]string{"error": "kubernetes diagnostics unavailable"})
		return
	}
	appID := strings.TrimSpace(r.URL.Query().Get("id"))
	if appID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "missing id parameter"})
		return
	}
	podName := strings.TrimSpace(r.URL.Query().Get("pod"))
	containerName := strings.TrimSpace(r.URL.Query().Get("container"))
	var tail int64 = 100
	if rawTail := strings.TrimSpace(r.URL.Query().Get("tail")); rawTail != "" {
		if parsed, err := strconv.ParseInt(rawTail, 10, 64); err == nil && parsed > 0 {
			tail = parsed
		}
	}

	diag, err := s.workloads.GetDiagnostics(r.Context(), appID, podName, containerName, tail)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, diag)
}

func (s *Server) handleAppLogStream(w http.ResponseWriter, r *http.Request) {
	if s.workloads == nil {
		writeJSON(w, http.StatusNotImplemented, map[string]string{"error": "kubernetes log streaming unavailable"})
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}

	appID := strings.TrimSpace(r.URL.Query().Get("id"))
	if appID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "missing id parameter"})
		return
	}
	podName := strings.TrimSpace(r.URL.Query().Get("pod"))
	containerName := strings.TrimSpace(r.URL.Query().Get("container"))
	var tail int64 = 60
	if rawTail := strings.TrimSpace(r.URL.Query().Get("tail")); rawTail != "" {
		if parsed, err := strconv.ParseInt(rawTail, 10, 64); err == nil && parsed > 0 {
			tail = parsed
		}
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	_, _ = fmt.Fprint(w, ": connected\n\n")
	flusher.Flush()

	err := s.workloads.StreamLogs(r.Context(), appID, podName, containerName, tail, func(line string) error {
		payload, err := json.Marshal(map[string]string{"line": line})
		if err != nil {
			return err
		}
		if _, err := fmt.Fprintf(w, "event: log\ndata: %s\n\n", payload); err != nil {
			return err
		}
		flusher.Flush()
		return nil
	})
	if err != nil && r.Context().Err() == nil {
		payload, _ := json.Marshal(map[string]string{"error": err.Error()})
		_, _ = fmt.Fprintf(w, "event: logerror\ndata: %s\n\n", payload)
		flusher.Flush()
	}
}

func (s *Server) handleAppRestart(w http.ResponseWriter, r *http.Request) {
	if s.workloads == nil {
		writeJSON(w, http.StatusNotImplemented, map[string]string{"error": "kubernetes workload control unavailable"})
		return
	}
	var req appIDRequest
	if err := decodeJSONBody(w, r, &req); err != nil || strings.TrimSpace(req.ID) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "valid app id is required"})
		return
	}
	targetRef, err := s.workloads.Restart(r.Context(), req.ID)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "restarting", "id": req.ID, "target": targetRef})
}

func (s *Server) handleWakeEvents(w http.ResponseWriter, r *http.Request) {
	if s.sleep == nil {
		writeJSON(w, http.StatusNotImplemented, map[string]string{"error": "sleep controller is disabled"})
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}

	appID := strings.TrimSpace(r.URL.Query().Get("id"))
	if appID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "missing id parameter"})
		return
	}

	initial, ch, unsub, err := s.sleep.SubscribeWake(appID)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
		return
	}
	defer unsub()

	// If user landed directly on /wake?app=... while app is sleeping, kick off wake automatically.
	if !initial.Ready && initial.Status != model.StatusWaking {
		_ = s.sleep.Wake(r.Context(), appID)
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")

	if err := writeWakeSSE(w, flusher, initial); err != nil {
		return
	}

	keepAlive := time.NewTicker(15 * time.Second)
	defer keepAlive.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case prog, open := <-ch:
			if !open {
				return
			}
			if err := writeWakeSSE(w, flusher, prog); err != nil {
				return
			}
		case <-keepAlive.C:
			if _, err := fmt.Fprint(w, ": keepalive\n\n"); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}

func writeWakeSSE(w http.ResponseWriter, flusher http.Flusher, prog sleep.WakeProgress) error {
	payload, err := json.Marshal(prog)
	if err != nil {
		return err
	}
	if _, err := fmt.Fprintf(w, "event: progress\ndata: %s\n\n", payload); err != nil {
		return err
	}
	flusher.Flush()
	return nil
}

func decodeJSONBody(w http.ResponseWriter, r *http.Request, dst any) error {
	r.Body = http.MaxBytesReader(w, r.Body, 16*1024)
	defer r.Body.Close()
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	return dec.Decode(dst)
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}
