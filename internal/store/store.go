package store

import (
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/aryanmaurya1/kluster/internal/model"
)

type healthState struct {
	status    model.AppStatus
	latencyMs int64
}

// Store holds the normalized in-memory dashboard state and notifies subscribers on changes.
type Store struct {
	mu           sync.RWMutex
	clusterName  string
	nodeCount    int
	k8sApps      map[string]model.App
	resourceApps map[string][]string
	staticApps   []model.App
	bookmarks    []model.BookmarkGroup
	health       map[string]healthState
	subscribers  map[uint64]chan struct{}
	nextSubID    uint64
}

// New creates an initialized empty Store.
func New() *Store {
	return &Store{
		clusterName:  "homelab",
		k8sApps:      make(map[string]model.App),
		resourceApps: make(map[string][]string),
		health:       make(map[string]healthState),
		subscribers:  make(map[uint64]chan struct{}),
	}
}

// SetClusterName configures the cluster display name included in snapshots.
func (s *Store) SetClusterName(name string) {
	if trimmed := strings.TrimSpace(name); trimmed != "" {
		s.mu.Lock()
		s.clusterName = trimmed
		s.mu.Unlock()
	}
}

// SetNodeCount updates the discovered Kubernetes node count and notifies subscribers on change.
func (s *Store) SetNodeCount(count int) {
	s.mu.Lock()
	if s.nodeCount != count {
		s.nodeCount = count
		s.notifyLocked()
	}
	s.mu.Unlock()
}

// UpsertK8sApp inserts or updates a single Kubernetes-discovered app under its own ID as resource key.
func (s *Store) UpsertK8sApp(app model.App) {
	s.ReplaceResourceApps(app.ID, []model.App{app})
}

// DeleteK8sApp removes a single Kubernetes-discovered app by ID/resource key.
func (s *Store) DeleteK8sApp(id string) {
	s.DeleteResourceApps(id)
}

// ReplaceResourceApps atomically replaces all apps produced by a single Kubernetes resource
// (for example, a multi-host Ingress producing 9 separate App entries).
func (s *Store) ReplaceResourceApps(resourceKey string, apps []model.App) {
	s.mu.Lock()
	defer s.mu.Unlock()

	newIDs := make([]string, 0, len(apps))
	newSet := make(map[string]struct{}, len(apps))
	for _, app := range apps {
		newIDs = append(newIDs, app.ID)
		newSet[app.ID] = struct{}{}
	}

	for _, oldID := range s.resourceApps[resourceKey] {
		if _, keep := newSet[oldID]; !keep {
			delete(s.k8sApps, oldID)
			delete(s.health, oldID)
		}
	}

	if len(apps) == 0 {
		if _, existed := s.resourceApps[resourceKey]; existed {
			delete(s.resourceApps, resourceKey)
			s.notifyLocked()
		}
		return
	}

	for _, app := range apps {
		app = s.applyStoredHealthLocked(app)
		s.k8sApps[app.ID] = app
	}
	s.resourceApps[resourceKey] = newIDs
	s.notifyLocked()
}

// DeleteResourceApps removes all apps associated with a Kubernetes resource key.
func (s *Store) DeleteResourceApps(resourceKey string) {
	s.mu.Lock()
	defer s.mu.Unlock()

	ids, existed := s.resourceApps[resourceKey]
	if !existed {
		if _, single := s.k8sApps[resourceKey]; single {
			delete(s.k8sApps, resourceKey)
			delete(s.health, resourceKey)
			s.notifyLocked()
		}
		return
	}

	for _, id := range ids {
		delete(s.k8sApps, id)
		delete(s.health, id)
	}
	delete(s.resourceApps, resourceKey)
	s.notifyLocked()
}

// SetStaticConfig replaces the static custom apps and bookmark groups and notifies subscribers.
func (s *Store) SetStaticConfig(apps []model.App, bookmarks []model.BookmarkGroup) {
	s.mu.Lock()
	s.staticApps = make([]model.App, len(apps))
	for i, app := range apps {
		if app.Source == "" {
			app.Source = model.SourceStatic
		}
		if app.SourceDetail == "" {
			app.SourceDetail = "External LAN"
		}
		s.staticApps[i] = s.applyStoredHealthLocked(app)
	}

	s.bookmarks = cloneBookmarks(bookmarks)
	s.notifyLocked()
	s.mu.Unlock()
}

// UpdateAppStatus updates the health status for an app ID without latency metadata.
func (s *Store) UpdateAppStatus(id string, status model.AppStatus) bool {
	return s.UpdateAppHealth(id, status, 0)
}

// UpdateAppHealth updates the health status and latency for an app ID.
// It notifies subscribers whenever the status changes (or initial latency is recorded).
func (s *Store) UpdateAppHealth(id string, status model.AppStatus, latencyMs int64) bool {
	if status == "" {
		status = model.StatusUnknown
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	prev, hasPrev := s.health[id]
	statusChanged := !hasPrev || prev.status != status
	s.health[id] = healthState{status: status, latencyMs: latencyMs}

	if app, ok := s.k8sApps[id]; ok {
		app.Status = status
		app.LatencyMs = latencyMs
		s.k8sApps[id] = app
	}
	for i := range s.staticApps {
		if s.staticApps[i].ID == id {
			s.staticApps[i].Status = status
			s.staticApps[i].LatencyMs = latencyMs
		}
	}

	if statusChanged {
		s.notifyLocked()
		return true
	}
	return false
}

// AllAppsForProbing returns all active apps (including internal ProbeURL fields) for health checking.
func (s *Store) AllAppsForProbing() []model.App {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.collectVisibleAppsLocked()
}

// Snapshot returns a deterministically sorted copy of the current dashboard state.
func (s *Store) Snapshot() model.DashboardState {
	s.mu.RLock()
	defer s.mu.RUnlock()

	apps := s.collectVisibleAppsLocked()
	slices.SortFunc(apps, compareApps)

	namespaces := make(map[string]struct{})
	var summary model.ClusterSummary
	summary.ClusterName = s.clusterName
	summary.NodeCount = s.nodeCount
	summary.TotalApps = len(apps)

	for _, app := range apps {
		if app.Namespace != "" {
			namespaces[app.Namespace] = struct{}{}
		}
		switch app.Status {
		case model.StatusUp:
			summary.OnlineApps++
		case model.StatusDown:
			summary.OfflineApps++
		}
		switch app.Source {
		case model.SourceIngress, model.SourceHTTPRoute:
			summary.IngressCount++
		case model.SourceService:
			summary.NodePortCount++
		case model.SourceStatic:
			summary.StaticCount++
		}
	}
	summary.NamespaceCount = len(namespaces)

	return model.DashboardState{
		GeneratedAt: time.Now().UTC(),
		Summary:     summary,
		Apps:        apps,
		Bookmarks:   cloneBookmarks(s.bookmarks),
	}
}

func (s *Store) collectVisibleAppsLocked() []model.App {
	// Collect namespace/service keys already covered by an Ingress or HTTPRoute so
	// a backing Service that also happens to use NodePort isn't shown twice unless opted in.
	coveredServices := make(map[string]struct{})
	for _, app := range s.k8sApps {
		if (app.Source == model.SourceIngress || app.Source == model.SourceHTTPRoute) && app.ServiceKey != "" {
			coveredServices[app.ServiceKey] = struct{}{}
		}
	}

	apps := make([]model.App, 0, len(s.k8sApps)+len(s.staticApps))
	for _, app := range s.k8sApps {
		if app.Source == model.SourceService && !app.ExplicitEnable && app.ServiceKey != "" {
			if _, covered := coveredServices[app.ServiceKey]; covered {
				continue
			}
		}
		apps = append(apps, cloneApp(s.withEffectiveHealthLocked(app)))
	}
	for _, app := range s.staticApps {
		apps = append(apps, cloneApp(s.withEffectiveHealthLocked(app)))
	}
	return apps
}

// Subscribe registers a listener channel that receives a signal when store state changes.
func (s *Store) Subscribe() (<-chan struct{}, func()) {
	s.mu.Lock()
	defer s.mu.Unlock()

	id := s.nextSubID
	s.nextSubID++
	ch := make(chan struct{}, 1)
	s.subscribers[id] = ch

	unsubscribe := func() {
		s.mu.Lock()
		if sub, ok := s.subscribers[id]; ok {
			delete(s.subscribers, id)
			close(sub)
		}
		s.mu.Unlock()
	}

	return ch, unsubscribe
}

func (s *Store) applyStoredHealthLocked(app model.App) model.App {
	if h, ok := s.health[app.ID]; ok {
		app.Status = h.status
		app.LatencyMs = h.latencyMs
	} else if app.Status == "" {
		app.Status = model.StatusUnknown
	}
	return app
}

func (s *Store) withEffectiveHealthLocked(app model.App) model.App {
	if h, ok := s.health[app.ID]; ok {
		app.Status = h.status
		app.LatencyMs = h.latencyMs
	} else if app.Status == "" {
		app.Status = model.StatusUnknown
	}
	return app
}

func cloneApp(app model.App) model.App {
	if len(app.Annotations) > 0 {
		app.Annotations = maps.Clone(app.Annotations)
	}
	return app
}

func (s *Store) notifyLocked() {
	for _, ch := range s.subscribers {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

func compareApps(a, b model.App) int {
	if cmp := compareGroupPriority(a.Group, b.Group); cmp != 0 {
		return cmp
	}
	if cmp := compareOrder(a.Order, b.Order); cmp != 0 {
		return cmp
	}
	if cmp := compareCaseInsensitive(a.Name, b.Name); cmp != 0 {
		return cmp
	}
	return strings.Compare(a.ID, b.ID)
}

func compareGroupPriority(a, b string) int {
	pa, pb := groupRank(a), groupRank(b)
	if pa != pb {
		return pa - pb
	}
	return compareCaseInsensitive(a, b)
}

func groupRank(group string) int {
	switch strings.ToLower(strings.TrimSpace(group)) {
	case "infrastructure", "cluster & infrastructure", "core & network":
		return 1
	case "media & apps", "media":
		return 2
	case "dev & tools", "development", "web tools":
		return 3
	default:
		return 10
	}
}

func compareCaseInsensitive(a, b string) int {
	if cmp := strings.Compare(strings.ToLower(a), strings.ToLower(b)); cmp != 0 {
		return cmp
	}
	return strings.Compare(a, b)
}

func compareOrder(a, b *int) int {
	switch {
	case a == nil && b == nil:
		return 0
	case a == nil:
		return 1
	case b == nil:
		return -1
	case *a < *b:
		return -1
	case *a > *b:
		return 1
	default:
		return 0
	}
}

func cloneBookmarks(groups []model.BookmarkGroup) []model.BookmarkGroup {
	out := make([]model.BookmarkGroup, len(groups))
	for i, g := range groups {
		items := make([]model.BookmarkItem, len(g.Items))
		copy(items, g.Items)
		out[i] = model.BookmarkGroup{
			Group: g.Group,
			Items: items,
		}
	}
	return out
}
