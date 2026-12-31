package sleep

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/aryanmaurya1/kluster/internal/config"
	"github.com/aryanmaurya1/kluster/internal/model"
	"github.com/aryanmaurya1/kluster/internal/store"
)

// WakeCheckResult is returned by CheckAndWakeForHost for Traefik ForwardAuth decisions.
type WakeCheckResult struct {
	Managed bool
	Awake   bool
	App     model.App
}

// WakeProgress is streamed over SSE to the WakeSplash page while an app is waking up.
type WakeProgress struct {
	AppID      string          `json:"appId"`
	AppName    string          `json:"appName"`
	AppIcon    string          `json:"appIcon,omitempty"`
	TargetURL  string          `json:"targetUrl"`
	TargetKind string          `json:"targetKind,omitempty"`
	TargetRef  string          `json:"targetRef,omitempty"`
	Status     model.AppStatus `json:"status"`
	Ready      bool            `json:"ready"`
	Phase      string          `json:"phase"`
	PodName    string          `json:"podName,omitempty"`
	PodPhase   string          `json:"podPhase,omitempty"`
	Events     []string        `json:"events,omitempty"`
	LogLines   []string        `json:"logLines,omitempty"`
	ElapsedSec int64           `json:"elapsedSec"`
	Error      string          `json:"error,omitempty"`
}

type managedEntry struct {
	app                 model.App
	host                string
	pathPrefix          string
	serviceNamespace    string
	serviceName         string
	servicePort         string
	targetAnn           string
	target              WorkloadTarget
	targetResolved      bool
	idleTimeout         time.Duration
	idleExplicit        bool
	sleepSchedule       string
	pinned              bool
	pinnedExplicit      bool // user toggled pin at runtime; overrides annotation until cleared
	pinnedUntil         *time.Time
	memOverrideMB       int64
	state               WorkloadState
	status              model.AppStatus
	lastActiveAt        time.Time
	sleepingSince       *time.Time
	wakingSince         *time.Time
	wakeError           string
	wakingLoopActive    bool
	wakeCancel          context.CancelFunc
	lastTraefikRequests float64
	hasTraefikBaseline  bool
	openConnections     float64
	latestProgress      WakeProgress
	wakeSubs            map[uint64]chan WakeProgress
	nextWakeSubID       uint64
}

// Controller manages Wake-on-HTTP and Auto-Sleep for opted-in kluster apps.
type Controller struct {
	cfg         config.SleepConfig
	store       *store.Store
	scaler      Scaler
	scraper     MetricsScraper
	nowFn       func() time.Time
	probeClient *http.Client
	probeFn     func(ctx context.Context, probeURL string) bool

	mu      sync.RWMutex
	runCtx  context.Context
	entries map[string]*managedEntry
}

// NewController constructs a sleep/wake Controller.
func NewController(cfg config.SleepConfig, st *store.Store, scaler Scaler, scraper MetricsScraper) *Controller {
	if cfg.DefaultIdle <= 0 {
		cfg.DefaultIdle = 20 * time.Minute
	}
	if cfg.PollInterval <= 0 {
		cfg.PollInterval = 15 * time.Second
	}
	if cfg.WakeTimeout <= 0 {
		cfg.WakeTimeout = 3 * time.Minute
	}
	probeClient := &http.Client{
		Timeout: 2 * time.Second,
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{
				InsecureSkipVerify: true, //nolint:gosec // internal cluster probe for homelab self-signed backends
			},
		},
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	c := &Controller{
		cfg:         cfg,
		store:       st,
		scaler:      scaler,
		scraper:     scraper,
		nowFn:       func() time.Time { return time.Now().UTC() },
		probeClient: probeClient,
		runCtx:      context.Background(),
		entries:     make(map[string]*managedEntry),
	}
	c.probeFn = c.probeInternalHTTP
	return c
}

// PublicURL returns the configured external URL for kluster (used when building ForwardAuth wake redirects).
func (c *Controller) PublicURL() string {
	return c.cfg.PublicURL
}

// Run starts the background reconciliation loop until ctx is cancelled.
func (c *Controller) Run(ctx context.Context) error {
	c.mu.Lock()
	c.runCtx = ctx
	c.mu.Unlock()

	c.store.SetSleepEnabled(true)

	storeCh, unsub := c.store.Subscribe()
	defer unsub()

	c.ReconcileOnce(ctx)

	ticker := time.NewTicker(c.cfg.PollInterval)
	defer ticker.Stop()

	var syncDebounce *time.Timer
	var syncDebounceCh <-chan time.Time

	for {
		select {
		case <-ctx.Done():
			if syncDebounce != nil {
				syncDebounce.Stop()
			}
			c.cancelAllWakeLoops()
			return nil
		case <-storeCh:
			if syncDebounce == nil {
				syncDebounce = time.NewTimer(300 * time.Millisecond)
				syncDebounceCh = syncDebounce.C
			}
		case <-syncDebounceCh:
			syncDebounce = nil
			syncDebounceCh = nil
			c.syncAppsFromStore(ctx)
		case <-ticker.C:
			c.ReconcileOnce(ctx)
		}
	}
}

func (c *Controller) cancelAllWakeLoops() {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, entry := range c.entries {
		if entry.wakeCancel != nil {
			entry.wakeCancel()
			entry.wakeCancel = nil
		}
		entry.wakingLoopActive = false
	}
}

// ReconcileOnce synchronizes apps, inspects workload replicas, scrapes Traefik traffic, and sleeps idle apps.
func (c *Controller) ReconcileOnce(ctx context.Context) {
	c.syncAppsFromStore(ctx)

	var metrics MetricsSnapshot
	if c.scraper != nil {
		if snap, err := c.scraper.Scrape(ctx); err == nil {
			metrics = snap
		}
	}

	c.mu.RLock()
	ids := make([]string, 0, len(c.entries))
	for id := range c.entries {
		ids = append(ids, id)
	}
	c.mu.RUnlock()

	for _, id := range ids {
		if ctx.Err() != nil {
			return
		}
		c.reconcileApp(ctx, id, metrics)
	}
}

func (c *Controller) syncAppsFromStore(ctx context.Context) {
	apps := c.store.AllAppsForProbing()
	now := c.nowFn()
	activeSleepIDs := make(map[string]struct{})

	var newlyAdded []string

	c.mu.Lock()
	for _, app := range apps {
		if !isSleepAnnotated(app.Annotations) {
			if _, existed := c.entries[app.ID]; existed {
				c.removeEntryLocked(app.ID)
				c.store.UpdateAppSleep(app.ID, nil, "")
			}
			continue
		}

		activeSleepIDs[app.ID] = struct{}{}
		entry, existed := c.entries[app.ID]
		if !existed {
			entry = &managedEntry{
				lastActiveAt: now,
				status:       model.StatusUnknown,
				wakeSubs:     make(map[uint64]chan WakeProgress),
			}
			c.entries[app.ID] = entry
			newlyAdded = append(newlyAdded, app.ID)
		}

		entry.app = app
		entry.host, entry.pathPrefix = parseHostAndPath(app.URL)
		entry.serviceNamespace, entry.serviceName, entry.servicePort = parseServiceMeta(app)
		if !entry.idleExplicit {
			entry.idleTimeout = parseIdleDuration(app.Annotations["kluster.io/sleep-idle"], c.cfg.DefaultIdle)
		}
		entry.sleepSchedule = strings.TrimSpace(app.Annotations["kluster.io/sleep-schedule"])
		entry.memOverrideMB = parsePositiveInt64(app.Annotations["kluster.io/sleep-memory-mb"])
		if !entry.pinnedExplicit {
			entry.pinned = parseTruth(app.Annotations["kluster.io/sleep-pin"])
		}
		newTargetAnn := strings.TrimSpace(app.Annotations["kluster.io/sleep-target"])
		if newTargetAnn != entry.targetAnn {
			entry.targetAnn = newTargetAnn
			entry.targetResolved = false
		}
	}

	for id := range c.entries {
		if _, keep := activeSleepIDs[id]; !keep {
			c.removeEntryLocked(id)
			c.store.UpdateAppSleep(id, nil, "")
		}
	}
	c.mu.Unlock()

	for _, id := range newlyAdded {
		c.reconcileApp(ctx, id, nil)
	}
}

func (c *Controller) removeEntryLocked(id string) {
	if entry, ok := c.entries[id]; ok {
		if entry.wakeCancel != nil {
			entry.wakeCancel()
		}
		for subID, ch := range entry.wakeSubs {
			delete(entry.wakeSubs, subID)
			close(ch)
		}
		delete(c.entries, id)
	}
}

func (c *Controller) reconcileApp(ctx context.Context, id string, metrics MetricsSnapshot) {
	c.mu.RLock()
	entry, ok := c.entries[id]
	if !ok {
		c.mu.RUnlock()
		return
	}
	app := entry.app
	targetResolved := entry.targetResolved
	target := entry.target
	c.mu.RUnlock()

	if !targetResolved {
		resolved, err := c.scaler.ResolveTarget(ctx, app)
		if err != nil {
			c.mu.Lock()
			if e, ok := c.entries[id]; ok {
				e.wakeError = err.Error()
				c.pushStoreLocked(e)
			}
			c.mu.Unlock()
			return
		}
		target = resolved
		c.mu.Lock()
		if e, ok := c.entries[id]; ok {
			e.target = resolved
			e.targetResolved = true
			e.wakeError = ""
		}
		c.mu.Unlock()
	}

	state, err := c.scaler.Inspect(ctx, target)
	if err != nil {
		log.Printf("sleep: inspect %s failed: %v", target.String(), err)
		return
	}

	now := c.nowFn()
	var shouldAutoSleep bool
	var becameUp bool

	c.mu.Lock()
	entry, ok = c.entries[id]
	if !ok {
		c.mu.Unlock()
		return
	}
	entry.state = state

	// Apply Traefik metrics if available.
	if len(metrics) > 0 && entry.serviceNamespace != "" && entry.serviceName != "" {
		if traffic, matched := MatchServiceTraffic(metrics, entry.serviceNamespace, entry.serviceName, entry.servicePort); matched {
			entry.openConnections = traffic.OpenConnections
			if traffic.OpenConnections > 0 {
				entry.lastActiveAt = now
			}
			if !entry.hasTraefikBaseline {
				entry.lastTraefikRequests = traffic.RequestsTotal
				entry.hasTraefikBaseline = true
			} else if traffic.RequestsTotal > entry.lastTraefikRequests {
				entry.lastTraefikRequests = traffic.RequestsTotal
				entry.lastActiveAt = now
			} else if traffic.RequestsTotal < entry.lastTraefikRequests {
				// Traefik restarted and reset counters.
				entry.lastTraefikRequests = traffic.RequestsTotal
				if traffic.RequestsTotal > 0 {
					entry.lastActiveAt = now
				}
			}
		}
	}

	switch {
	case state.DesiredReplicas == 0:
		if !entry.wakingLoopActive {
			if entry.sleepingSince == nil {
				t := now
				entry.sleepingSince = &t
			}
			entry.wakingSince = nil
			entry.status = model.StatusSleeping
		}
	case state.ReadyReplicas > 0:
		if entry.wakingLoopActive {
			// Wait for startWakeLoop to verify the HTTP endpoint is actually serving before marking up.
			break
		}
		// Automatically expire timed pins once their deadline passes.
		if entry.pinned && entry.pinnedUntil != nil && !now.Before(*entry.pinnedUntil) {
			entry.pinned = false
			entry.pinnedUntil = nil
			entry.lastActiveAt = now
		}
		entry.sleepingSince = nil
		if entry.status != model.StatusUp {
			entry.lastActiveAt = now
			becameUp = true
		}
		entry.wakingSince = nil
		entry.wakeError = ""
		entry.status = model.StatusUp
		effectiveIdle := entry.idleTimeout
		if inQuietHours(entry.sleepSchedule, now) && effectiveIdle > 2*time.Minute {
			effectiveIdle = 2 * time.Minute
		}
		if !entry.pinned &&
			!c.isProtectedNamespace(target.Namespace) &&
			entry.openConnections <= 0 &&
			now.Sub(entry.lastActiveAt) >= effectiveIdle {
			shouldAutoSleep = true
		}
	default:
		// Desired > 0 but Ready == 0 (starting up).
		entry.sleepingSince = nil
		if entry.wakingSince == nil {
			t := now
			entry.wakingSince = &t
		}
		entry.status = model.StatusWaking
	}

	c.pushStoreLocked(entry)
	c.mu.Unlock()

	if becameUp {
		c.store.UpdateAppHealth(id, model.StatusUp, 0)
	}

	if shouldAutoSleep {
		log.Printf("sleep: auto-sleeping idle app %s (%s) after %s", id, target.String(), entry.idleTimeout)
		if err := c.Sleep(ctx, id); err != nil {
			log.Printf("sleep: auto-sleep failed for %s: %v", id, err)
		}
	}
}

// CheckAndWakeForHost evaluates an incoming Traefik ForwardAuth request for a host/path.
func (c *Controller) CheckAndWakeForHost(ctx context.Context, rawHost, reqPath string) WakeCheckResult {
	host := normalizeHost(rawHost)
	if host == "" {
		return WakeCheckResult{Managed: false, Awake: true}
	}

	now := c.nowFn()

	c.mu.Lock()
	var best *managedEntry
	bestPrefixLen := -1
	for _, entry := range c.entries {
		if entry.host != host {
			continue
		}
		if entry.pathPrefix != "" && !strings.HasPrefix(reqPath, entry.pathPrefix) {
			continue
		}
		if len(entry.pathPrefix) > bestPrefixLen {
			best = entry
			bestPrefixLen = len(entry.pathPrefix)
		}
	}
	if best == nil {
		c.mu.Unlock()
		return WakeCheckResult{Managed: false, Awake: true}
	}

	best.lastActiveAt = now
	appCopy := best.app
	isAwake := best.status == model.StatusUp && best.state.ReadyReplicas > 0
	if isAwake {
		c.pushStoreLocked(best)
		c.mu.Unlock()
		return WakeCheckResult{Managed: true, Awake: true, App: appCopy}
	}
	appID := best.app.ID
	c.mu.Unlock()

	// Trigger wake asynchronously so ForwardAuth returns promptly.
	go func() {
		wakeCtx, cancel := context.WithTimeout(c.backgroundCtx(), 30*time.Second)
		defer cancel()
		if err := c.Wake(wakeCtx, appID); err != nil {
			log.Printf("sleep: wake-on-http failed for %s: %v", appID, err)
		}
	}()

	return WakeCheckResult{Managed: true, Awake: false, App: appCopy}
}

// Wake scales up a sleep-managed app and starts streaming live startup progress until ready.
func (c *Controller) Wake(ctx context.Context, appID string) error {
	c.mu.Lock()
	entry, ok := c.entries[appID]
	if !ok {
		c.mu.Unlock()
		return fmt.Errorf("app %q is not sleep-enabled", appID)
	}
	app := entry.app
	targetResolved := entry.targetResolved
	target := entry.target
	restoreReplicas := entry.state.RestoreReplicas
	if restoreReplicas <= 0 {
		restoreReplicas = 1
	}
	c.mu.Unlock()

	if !targetResolved {
		resolved, err := c.scaler.ResolveTarget(ctx, app)
		if err != nil {
			c.recordWakeError(appID, err.Error())
			return err
		}
		target = resolved
		c.mu.Lock()
		if e, ok := c.entries[appID]; ok {
			e.target = resolved
			e.targetResolved = true
		}
		c.mu.Unlock()
	}

	now := c.nowFn()
	c.mu.Lock()
	entry, ok = c.entries[appID]
	if !ok {
		c.mu.Unlock()
		return fmt.Errorf("app %q removed", appID)
	}

	// Already awake? Just refresh activity and broadcast ready.
	if entry.status == model.StatusUp && entry.state.ReadyReplicas > 0 {
		entry.lastActiveAt = now
		c.broadcastProgressLocked(entry, true, "Ready", nil, nil)
		c.pushStoreLocked(entry)
		c.mu.Unlock()
		return nil
	}

	alreadyWaking := entry.wakingLoopActive
	entry.lastActiveAt = now
	entry.sleepingSince = nil
	if entry.wakingSince == nil {
		t := now
		entry.wakingSince = &t
	}
	entry.status = model.StatusWaking
	entry.wakeError = ""
	entry.state.WakePhase = "Scaling up"
	c.broadcastProgressLocked(entry, false, "Scaling up", nil, nil)
	c.pushStoreLocked(entry)
	c.mu.Unlock()

	if !alreadyWaking {
		if err := c.scaler.ScaleUp(ctx, target, restoreReplicas); err != nil {
			c.recordWakeError(appID, err.Error())
			return fmt.Errorf("scale up %s: %w", target.String(), err)
		}
		c.startWakeLoop(appID, target)
	}
	return nil
}

// Sleep scales a sleep-managed app down to 0 replicas (or stops its KubeVirt VM).
func (c *Controller) Sleep(ctx context.Context, appID string) error {
	c.mu.Lock()
	entry, ok := c.entries[appID]
	if !ok {
		c.mu.Unlock()
		return fmt.Errorf("app %q is not sleep-enabled", appID)
	}
	app := entry.app
	targetResolved := entry.targetResolved
	target := entry.target
	c.mu.Unlock()

	if !targetResolved {
		resolved, err := c.scaler.ResolveTarget(ctx, app)
		if err != nil {
			return err
		}
		target = resolved
	}

	if c.isProtectedNamespace(target.Namespace) {
		return fmt.Errorf("refusing to sleep workload in protected namespace %q", target.Namespace)
	}

	prevReplicas, err := c.scaler.ScaleDown(ctx, target)
	if err != nil {
		return fmt.Errorf("scale down %s: %w", target.String(), err)
	}

	now := c.nowFn()
	c.mu.Lock()
	if entry, ok := c.entries[appID]; ok {
		if entry.wakeCancel != nil {
			entry.wakeCancel()
			entry.wakeCancel = nil
		}
		entry.wakingLoopActive = false
		entry.target = target
		entry.targetResolved = true
		entry.state.DesiredReplicas = 0
		entry.state.ReadyReplicas = 0
		if prevReplicas > 0 {
			entry.state.RestoreReplicas = prevReplicas
		}
		entry.state.WakePhase = "Sleeping"
		entry.wakingSince = nil
		entry.wakeError = ""
		t := now
		entry.sleepingSince = &t
		entry.status = model.StatusSleeping
		c.pushStoreLocked(entry)
	}
	c.mu.Unlock()
	return nil
}

// SetPin pins or unpins a sleep-managed app to prevent/allow automatic idle sleep.
// A positive duration sets a timed pin that expires automatically; 0 pins indefinitely.
func (c *Controller) SetPin(appID string, pinned bool, duration time.Duration) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	entry, ok := c.entries[appID]
	if !ok {
		return fmt.Errorf("app %q is not sleep-enabled", appID)
	}
	now := c.nowFn()
	entry.pinned = pinned
	entry.pinnedExplicit = true
	if pinned && duration > 0 {
		until := now.Add(duration)
		entry.pinnedUntil = &until
	} else {
		entry.pinnedUntil = nil
		if !pinned {
			entry.lastActiveAt = now
		}
	}
	c.pushStoreLocked(entry)
	return nil
}

// SetIdleTimeout updates an app's idle timeout in memory and persists kluster.io/sleep-idle on its Service/Ingress.
func (c *Controller) SetIdleTimeout(ctx context.Context, appID string, idle time.Duration) error {
	if idle < 30*time.Second || idle > 24*time.Hour {
		return errors.New("idle timeout must be between 30s and 24h")
	}

	c.mu.Lock()
	entry, ok := c.entries[appID]
	if !ok {
		c.mu.Unlock()
		return fmt.Errorf("app %q is not sleep-enabled", appID)
	}
	app := entry.app
	c.mu.Unlock()

	idleStr := formatShortDuration(idle)
	if c.scaler != nil {
		if err := c.scaler.SetIdleAnnotation(ctx, app, idleStr); err != nil {
			log.Printf("sleep: warning persisting idle timeout %s on %s: %v", idleStr, appID, err)
		}
	}

	c.mu.Lock()
	if e, exists := c.entries[appID]; exists {
		e.idleTimeout = idle
		e.idleExplicit = true
		c.pushStoreLocked(e)
	}
	c.mu.Unlock()
	return nil
}

// SleepGroup sleeps all currently awake, unpinned, non-protected sleep-enabled apps in a group (or all groups if all==true).
func (c *Controller) SleepGroup(ctx context.Context, group string, all bool) ([]string, []string) {
	c.mu.RLock()
	var targets []string
	var skipped []string
	targetGroup := strings.TrimSpace(group)
	for id, entry := range c.entries {
		if !all && !strings.EqualFold(entry.app.Group, targetGroup) {
			continue
		}
		if entry.status != model.StatusUp || entry.pinned || c.isProtectedNamespace(entry.target.Namespace) {
			skipped = append(skipped, entry.app.Name)
			continue
		}
		targets = append(targets, id)
	}
	c.mu.RUnlock()

	var slept []string
	for _, id := range targets {
		if err := c.Sleep(ctx, id); err != nil {
			skipped = append(skipped, id)
		} else {
			slept = append(slept, id)
		}
	}
	return slept, skipped
}

// SubscribeWake subscribes to live SSE progress updates for a waking app.
func (c *Controller) SubscribeWake(appID string) (WakeProgress, <-chan WakeProgress, func(), error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	entry, ok := c.entries[appID]
	if !ok {
		return WakeProgress{}, nil, nil, fmt.Errorf("app %q is not sleep-enabled", appID)
	}

	subID := entry.nextWakeSubID
	entry.nextWakeSubID++
	ch := make(chan WakeProgress, 4)
	entry.wakeSubs[subID] = ch

	initial := c.buildProgressLocked(entry)

	unsub := func() {
		c.mu.Lock()
		if e, exists := c.entries[appID]; exists {
			if sub, ok := e.wakeSubs[subID]; ok {
				delete(e.wakeSubs, subID)
				close(sub)
			}
		}
		c.mu.Unlock()
	}

	return initial, ch, unsub, nil
}

func (c *Controller) startWakeLoop(appID string, target WorkloadTarget) {
	c.mu.Lock()
	entry, ok := c.entries[appID]
	if !ok || entry.wakingLoopActive {
		c.mu.Unlock()
		return
	}
	baseCtx := c.runCtx
	if baseCtx == nil {
		baseCtx = context.Background()
	}
	internalProbeURL := entry.app.InternalProbeURL
	loopCtx, cancel := context.WithTimeout(baseCtx, c.cfg.WakeTimeout)
	entry.wakingLoopActive = true
	entry.wakeCancel = cancel
	c.mu.Unlock()

	go func() {
		defer func() {
			cancel()
			c.mu.Lock()
			if e, ok := c.entries[appID]; ok {
				e.wakingLoopActive = false
				e.wakeCancel = nil
			}
			c.mu.Unlock()
		}()

		ticker := time.NewTicker(1 * time.Second)
		defer ticker.Stop()

		for {
			state, err := c.scaler.Inspect(loopCtx, target)
			if err == nil {
				var logLines []string
				if state.PodName != "" && state.ReadyReplicas == 0 {
					logLines, _ = c.scaler.FetchRecentLogs(loopCtx, target, state.PodName, 30)
				}

				endpointReady := false
				if state.ReadyReplicas > 0 {
					if internalProbeURL == "" || c.probeFn == nil || c.probeFn(loopCtx, internalProbeURL) {
						endpointReady = true
					} else {
						state.WakePhase = "Waiting for HTTP server"
					}
				}

				now := c.nowFn()
				c.mu.Lock()
				e, exists := c.entries[appID]
				if !exists {
					c.mu.Unlock()
					return
				}
				e.state = state
				if endpointReady {
					e.status = model.StatusUp
					e.wakingSince = nil
					e.sleepingSince = nil
					e.lastActiveAt = now
					e.wakeError = ""
					c.broadcastProgressLocked(e, true, "Ready", state.Events, logLines)
					c.pushStoreLocked(e)
					c.mu.Unlock()
					c.store.UpdateAppHealth(appID, model.StatusUp, 0)
					return
				}
				e.status = model.StatusWaking
				c.broadcastProgressLocked(e, false, state.WakePhase, state.Events, logLines)
				c.pushStoreLocked(e)
				c.mu.Unlock()
			}

			select {
			case <-loopCtx.Done():
				if errors.Is(loopCtx.Err(), context.DeadlineExceeded) {
					c.recordWakeError(appID, fmt.Sprintf("Timed out after %s waiting for readiness", c.cfg.WakeTimeout))
				}
				return
			case <-ticker.C:
			}
		}
	}()
}

func (c *Controller) recordWakeError(appID, errMsg string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, ok := c.entries[appID]
	if !ok {
		return
	}
	entry.wakeError = errMsg
	c.broadcastProgressLocked(entry, false, "Wake failed", entry.state.Events, nil)
	c.pushStoreLocked(entry)
}

func (c *Controller) buildProgressLocked(entry *managedEntry) WakeProgress {
	var elapsed int64
	if entry.wakingSince != nil {
		elapsed = int64(c.nowFn().Sub(*entry.wakingSince).Seconds())
		if elapsed < 0 {
			elapsed = 0
		}
	}
	phase := entry.state.WakePhase
	if phase == "" {
		if entry.status == model.StatusUp {
			phase = "Ready"
		} else {
			phase = "Scaling up"
		}
	}
	if entry.latestProgress.AppID == entry.app.ID {
		p := entry.latestProgress
		p.ElapsedSec = elapsed
		p.Status = entry.status
		p.Ready = entry.status == model.StatusUp && entry.state.ReadyReplicas > 0
		p.Error = entry.wakeError
		return p
	}
	return WakeProgress{
		AppID:      entry.app.ID,
		AppName:    entry.app.Name,
		AppIcon:    entry.app.Icon,
		TargetURL:  entry.app.URL,
		TargetKind: entry.target.Kind,
		TargetRef:  entry.target.String(),
		Status:     entry.status,
		Ready:      entry.status == model.StatusUp && entry.state.ReadyReplicas > 0,
		Phase:      phase,
		PodName:    entry.state.PodName,
		PodPhase:   entry.state.PodPhase,
		Events:     slices.Clone(entry.state.Events),
		ElapsedSec: elapsed,
		Error:      entry.wakeError,
	}
}

func (c *Controller) broadcastProgressLocked(entry *managedEntry, ready bool, phase string, events, logLines []string) {
	var elapsed int64
	if entry.wakingSince != nil {
		elapsed = int64(c.nowFn().Sub(*entry.wakingSince).Seconds())
		if elapsed < 0 {
			elapsed = 0
		}
	}
	prog := WakeProgress{
		AppID:      entry.app.ID,
		AppName:    entry.app.Name,
		AppIcon:    entry.app.Icon,
		TargetURL:  entry.app.URL,
		TargetKind: entry.target.Kind,
		TargetRef:  entry.target.String(),
		Status:     entry.status,
		Ready:      ready,
		Phase:      phase,
		PodName:    entry.state.PodName,
		PodPhase:   entry.state.PodPhase,
		Events:     slices.Clone(events),
		LogLines:   slices.Clone(logLines),
		ElapsedSec: elapsed,
		Error:      entry.wakeError,
	}
	entry.latestProgress = prog

	for _, ch := range entry.wakeSubs {
		select {
		case ch <- prog:
		default:
			// Drop oldest queued progress if subscriber is slow, then push latest.
			select {
			case <-ch:
			default:
			}
			select {
			case ch <- prog:
			default:
			}
		}
	}
}

func (c *Controller) pushStoreLocked(entry *managedEntry) {
	now := c.nowFn()
	measuredMem := c.store.LastMeasuredMemoryMB(entry.app.ID)
	estMem := entry.state.EstimatedMemMB
	if measuredMem > 0 {
		estMem = measuredMem
	}
	if entry.memOverrideMB > 0 {
		estMem = entry.memOverrideMB
	}

	quiet := inQuietHours(entry.sleepSchedule, now)
	effectiveIdle := entry.idleTimeout
	if quiet && effectiveIdle > 2*time.Minute {
		effectiveIdle = 2 * time.Minute
	}

	var idleRem int64
	if entry.status == model.StatusUp && !entry.pinned && entry.openConnections <= 0 {
		rem := effectiveIdle - now.Sub(entry.lastActiveAt)
		if rem > 0 {
			idleRem = int64(rem.Seconds())
		}
	}

	lastActive := entry.lastActiveAt
	info := &model.SleepInfo{
		Enabled:          true,
		TargetKind:       entry.target.Kind,
		TargetNamespace:  entry.target.Namespace,
		TargetName:       entry.target.Name,
		DesiredReplicas:  entry.state.DesiredReplicas,
		ReadyReplicas:    entry.state.ReadyReplicas,
		RestoreReplicas:  entry.state.RestoreReplicas,
		IdleTimeoutSec:   int64(entry.idleTimeout.Seconds()),
		IdleRemainingSec: idleRem,
		Pinned:           entry.pinned,
		PinnedUntil:      entry.pinnedUntil,
		SleepSchedule:    entry.sleepSchedule,
		InQuietHours:     quiet,
		LastActiveAt:     &lastActive,
		SleepingSince:    entry.sleepingSince,
		WakingSince:      entry.wakingSince,
		WakePhase:        entry.state.WakePhase,
		WakeError:        entry.wakeError,
		EstimatedMemMB:   estMem,
		MeasuredMemMB:    measuredMem,
	}

	var override model.AppStatus
	if entry.status == model.StatusSleeping || entry.status == model.StatusWaking {
		override = entry.status
	}
	c.store.UpdateAppSleep(entry.app.ID, info, override)
}

func (c *Controller) isProtectedNamespace(ns string) bool {
	return slices.Contains(c.cfg.ProtectedNamespaces, ns)
}

func (c *Controller) probeInternalHTTP(ctx context.Context, probeURL string) bool {
	if probeURL == "" || c.probeClient == nil {
		return true
	}
	for _, method := range []string{http.MethodHead, http.MethodGet} {
		reqCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		req, err := http.NewRequestWithContext(reqCtx, method, probeURL, nil)
		if err != nil {
			cancel()
			return false
		}
		req.Header.Set("X-Kluster-Probe", "1")
		resp, err := c.probeClient.Do(req)
		cancel()
		if err != nil {
			return false
		}
		_ = resp.Body.Close()
		if method == http.MethodHead && (resp.StatusCode == http.StatusMethodNotAllowed || resp.StatusCode == http.StatusNotImplemented || resp.StatusCode == http.StatusBadRequest) {
			continue
		}
		return resp.StatusCode < http.StatusInternalServerError
	}
	return false
}

func (c *Controller) backgroundCtx() context.Context {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.runCtx != nil {
		return c.runCtx
	}
	return context.Background()
}

func isSleepAnnotated(anns map[string]string) bool {
	return parseTruth(anns["kluster.io/sleep"])
}

func parseTruth(raw string) bool {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "true", "1", "yes", "on":
		return true
	default:
		return false
	}
}

func parseIdleDuration(raw string, fallback time.Duration) time.Duration {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return fallback
	}
	d, err := time.ParseDuration(trimmed)
	if err != nil || d < 30*time.Second {
		return fallback
	}
	return d
}

func parsePositiveInt64(raw string) int64 {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return 0
	}
	n, err := strconv.ParseInt(trimmed, 10, 64)
	if err != nil || n <= 0 {
		return 0
	}
	return n
}

func parseHostAndPath(rawURL string) (string, string) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.Host == "" {
		return "", ""
	}
	path := strings.TrimSuffix(u.Path, "/")
	return normalizeHost(u.Host), path
}

func normalizeHost(raw string) string {
	h := strings.TrimSpace(strings.ToLower(raw))
	if idx := strings.LastIndexByte(h, ':'); idx > 0 && !strings.Contains(h[idx:], "]") {
		h = h[:idx]
	}
	return h
}

func parseServiceMeta(app model.App) (string, string, string) {
	ns := app.Namespace
	var svcName, port string
	if app.ServiceKey != "" {
		if kns, ksvc, ok := strings.Cut(app.ServiceKey, "/"); ok {
			ns = kns
			svcName = ksvc
		}
	}
	if app.TargetService != "" {
		tsvc, tport, _ := strings.Cut(app.TargetService, ":")
		if svcName == "" {
			svcName = tsvc
		}
		port = tport
	}
	return ns, svcName, port
}

// inQuietHours checks whether now falls inside a "HH:MM-HH:MM" (or "HH:MM-HH:MM@TZ") daily quiet window.
func inQuietHours(schedule string, now time.Time) bool {
	trimmed := strings.TrimSpace(schedule)
	if trimmed == "" {
		return false
	}

	loc := time.Local
	if win, tz, hasTZ := strings.Cut(trimmed, "@"); hasTZ {
		trimmed = strings.TrimSpace(win)
		if loaded, err := time.LoadLocation(strings.TrimSpace(tz)); err == nil {
			loc = loaded
		}
	}

	startStr, endStr, ok := strings.Cut(trimmed, "-")
	if !ok {
		return false
	}
	startMin, ok1 := parseClockMinutes(startStr)
	endMin, ok2 := parseClockMinutes(endStr)
	if !ok1 || !ok2 || startMin == endMin {
		return false
	}

	localNow := now.In(loc)
	curMin := localNow.Hour()*60 + localNow.Minute()
	if startMin < endMin {
		return curMin >= startMin && curMin < endMin
	}
	// Midnight-wrapping window (e.g. 23:00-07:00).
	return curMin >= startMin || curMin < endMin
}

func parseClockMinutes(raw string) (int, bool) {
	hStr, mStr, ok := strings.Cut(strings.TrimSpace(raw), ":")
	if !ok {
		return 0, false
	}
	h, err1 := strconv.Atoi(hStr)
	m, err2 := strconv.Atoi(mStr)
	if err1 != nil || err2 != nil || h < 0 || h > 23 || m < 0 || m > 59 {
		return 0, false
	}
	return h*60 + m, true
}

func formatShortDuration(d time.Duration) string {
	sec := int64(d.Seconds())
	if sec%3600 == 0 {
		return fmt.Sprintf("%dh", sec/3600)
	}
	if sec%60 == 0 {
		return fmt.Sprintf("%dm", sec/60)
	}
	return fmt.Sprintf("%ds", sec)
}
