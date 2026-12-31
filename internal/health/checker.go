package health

import (
	"context"
	"crypto/tls"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/aryanmaurya1/kluster/internal/config"
	"github.com/aryanmaurya1/kluster/internal/model"
	"github.com/aryanmaurya1/kluster/internal/store"
)

const maxConcurrentProbes = 12

// Checker periodically probes discovered and static app URLs in the background.
type Checker struct {
	store  *store.Store
	cfg    config.HealthCheckConfig
	client *http.Client
}

// NewChecker creates a background health Checker.
func NewChecker(st *store.Store, cfg config.HealthCheckConfig) *Checker {
	if cfg.Interval <= 0 {
		cfg.Interval = 30 * time.Second
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = 3 * time.Second
	}

	transport := &http.Transport{
		TLSClientConfig: &tls.Config{
			InsecureSkipVerify: cfg.InsecureSkipVerify, //nolint:gosec // user-configurable for homelab self-signed certs
		},
	}

	return &Checker{
		store: st,
		cfg:   cfg,
		client: &http.Client{
			Timeout:   cfg.Timeout,
			Transport: transport,
			CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
				// A 301/302/307 redirect from an app login page already proves the app is online;
				// don't follow external redirect chains that might fail in-cluster DNS.
				return http.ErrUseLastResponse
			},
		},
	}
}

// Run performs periodic health checks and also triggers an immediate debounced check
// whenever newly discovered apps enter the Store with StatusUnknown.
func (c *Checker) Run(ctx context.Context) error {
	if !c.cfg.Enabled {
		<-ctx.Done()
		return nil
	}

	storeCh, unsub := c.store.Subscribe()
	defer unsub()

	c.CheckOnce(ctx)

	ticker := time.NewTicker(c.cfg.Interval)
	defer ticker.Stop()

	var debounce *time.Timer
	var debounceCh <-chan time.Time

	for {
		select {
		case <-ctx.Done():
			if debounce != nil {
				debounce.Stop()
			}
			return nil
		case <-storeCh:
			if c.hasUnknownApps() && debounce == nil {
				debounce = time.NewTimer(350 * time.Millisecond)
				debounceCh = debounce.C
			}
		case <-debounceCh:
			debounce = nil
			debounceCh = nil
			c.CheckUnknownOnce(ctx)
		case <-ticker.C:
			c.CheckOnce(ctx)
		}
	}
}

func (c *Checker) hasUnknownApps() bool {
	for _, app := range c.store.AllAppsForProbing() {
		if app.Status == "" || app.Status == model.StatusUnknown {
			return true
		}
	}
	return false
}

// CheckUnknownOnce probes only apps currently in StatusUnknown state.
func (c *Checker) CheckUnknownOnce(ctx context.Context) {
	all := c.store.AllAppsForProbing()
	var targets []model.App
	for _, app := range all {
		if app.Status == "" || app.Status == model.StatusUnknown {
			targets = append(targets, app)
		}
	}
	c.probeBatch(ctx, targets)
}

// CheckOnce probes all current apps in the Store concurrently (bounded).
func (c *Checker) CheckOnce(ctx context.Context) {
	c.probeBatch(ctx, c.store.AllAppsForProbing())
}

func (c *Checker) probeBatch(ctx context.Context, apps []model.App) {
	if len(apps) == 0 {
		return
	}

	sem := make(chan struct{}, maxConcurrentProbes)
	var wg sync.WaitGroup

	for _, app := range apps {
		if app.Status == model.StatusSleeping || app.Status == model.StatusWaking {
			continue
		}
		if isSleepManaged(app) && app.Sleep == nil {
			// Wait for the sleep controller's initial reconcile before probing so startup never
			// sends traffic through Traefik or probes a scaled-to-zero workload.
			continue
		}
		if !isHTTPURL(app.URL) && !isHTTPURL(app.ProbeURL) && !isHTTPURL(app.InternalProbeURL) {
			continue
		}
		if ctx.Err() != nil {
			break
		}

		wg.Add(1)
		go func(target model.App) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				return
			}

			status, latencyMs := c.probeApp(ctx, target)
			c.store.UpdateAppHealth(target.ID, status, latencyMs)
		}(app)
	}

	wg.Wait()
}

func (c *Checker) probeApp(ctx context.Context, app model.App) (model.AppStatus, int64) {
	// For sleep-managed apps, probe the internal Service directly so probes bypass Traefik
	// (preventing false ForwardAuth wakes and avoiding Traefik request counter inflation).
	if isSleepManaged(app) {
		if isHTTPURL(app.InternalProbeURL) {
			status, latency, err := c.probeSingleURL(ctx, app.InternalProbeURL, "")
			if err == nil {
				return status, latency
			}
		}
		return model.StatusDown, 0
	}

	var hostOverride string
	if parsed, err := url.Parse(app.URL); err == nil && parsed.Host != "" {
		hostOverride = parsed.Host
	}

	if isHTTPURL(app.ProbeURL) {
		override := ""
		if app.Source == model.SourceIngress {
			override = hostOverride
		}
		status, latency, err := c.probeSingleURL(ctx, app.ProbeURL, override)
		if err == nil {
			return status, latency
		}
	}

	if isHTTPURL(app.URL) {
		status, latency, err := c.probeSingleURL(ctx, app.URL, "")
		if err == nil {
			return status, latency
		}
	}

	return model.StatusDown, 0
}

func (c *Checker) probeSingleURL(ctx context.Context, rawURL, hostHeader string) (model.AppStatus, int64, error) {
	start := time.Now()
	statusCode, err := c.doRequest(ctx, http.MethodHead, rawURL, hostHeader)
	if err == nil && (statusCode == http.StatusMethodNotAllowed || statusCode == http.StatusNotImplemented || statusCode == http.StatusBadRequest) {
		start = time.Now()
		statusCode, err = c.doRequest(ctx, http.MethodGet, rawURL, hostHeader)
	}
	if err != nil {
		return model.StatusDown, 0, err
	}
	latency := time.Since(start).Milliseconds()
	if latency < 1 {
		latency = 1
	}
	if statusCode >= http.StatusInternalServerError {
		return model.StatusDown, latency, nil
	}
	return model.StatusUp, latency, nil
}

func (c *Checker) doRequest(ctx context.Context, method, rawURL, hostHeader string) (int, error) {
	reqCtx, cancel := context.WithTimeout(ctx, c.cfg.Timeout)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, method, rawURL, nil)
	if err != nil {
		return 0, err
	}
	if hostHeader != "" {
		req.Host = hostHeader
	}
	req.Header.Set("X-Kluster-Probe", "1")

	resp, err := c.client.Do(req)
	if err != nil {
		return 0, err
	}
	_ = resp.Body.Close()
	return resp.StatusCode, nil
}

func isHTTPURL(rawURL string) bool {
	lower := strings.ToLower(strings.TrimSpace(rawURL))
	return strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://")
}

func isSleepManaged(app model.App) bool {
	if app.Sleep != nil && app.Sleep.Enabled {
		return true
	}
	switch strings.ToLower(strings.TrimSpace(app.Annotations["kluster.io/sleep"])) {
	case "true", "1", "yes", "on":
		return true
	default:
		return false
	}
}
