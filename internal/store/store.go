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

type sleepOverlay struct {
	info           *model.SleepInfo
	overrideStatus model.AppStatus
}

type workloadEntry struct {
	namespace string
	name      string
	replicas  int32
	podLabels map[string]string
}

// Store holds the normalized in-memory dashboard state and notifies subscribers on changes.
type Store struct {
	mu               sync.RWMutex
	clusterName      string
	nodeCount        int
	sleepEnabled     bool
	k8sApps          map[string]model.App
	resourceApps     map[string][]string
	serviceAnns      map[string]map[string]string
	serviceSelectors map[string]map[string]string
	workloads        map[string]workloadEntry
	staticApps       []model.App
	bookmarks        []model.BookmarkGroup
	health           map[string]healthState
	sleep            map[string]sleepOverlay
	nodes            []model.NodeMetric
	appMetrics       map[string]model.AppMetrics
	lastMeasuredMem  map[string]int64
	subscribers      map[uint64]chan struct{}
	nextSubID        uint64
}

// New creates an initialized empty Store.
func New() *Store {
	return &Store{
		clusterName:      "homelab",
		k8sApps:          make(map[string]model.App),
		resourceApps:     make(map[string][]string),
		serviceAnns:      make(map[string]map[string]string),
		serviceSelectors: make(map[string]map[string]string),
		workloads:        make(map[string]workloadEntry),
		health:           make(map[string]healthState),
		sleep:            make(map[string]sleepOverlay),
		appMetrics:       make(map[string]model.AppMetrics),
		lastMeasuredMem:  make(map[string]int64),
		subscribers:      make(map[uint64]chan struct{}),
	}
}

// SetNodeMetrics updates live cluster node telemetry and notifies subscribers on change.
func (s *Store) SetNodeMetrics(nodes []model.NodeMetric) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if nodeMetricsEqual(s.nodes, nodes) {
		return
	}
	s.nodes = cloneNodeMetrics(nodes)
	if len(nodes) > 0 {
		s.nodeCount = len(nodes)
	}
	s.notifyLocked()
}

func cloneNodeMetrics(in []model.NodeMetric) []model.NodeMetric {
	if len(in) == 0 {
		return nil
	}
	out := make([]model.NodeMetric, len(in))
	for i, n := range in {
		n.Pressure = slices.Clone(n.Pressure)
		out[i] = n
	}
	return out
}

func nodeMetricsEqual(a, b []model.NodeMetric) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Name != b[i].Name ||
			a[i].Ready != b[i].Ready ||
			a[i].IP != b[i].IP ||
			a[i].KubeletVersion != b[i].KubeletVersion ||
			a[i].CPUMillis != b[i].CPUMillis ||
			a[i].CPUCapacityMillis != b[i].CPUCapacityMillis ||
			a[i].CPUPercent != b[i].CPUPercent ||
			a[i].MemUsedMB != b[i].MemUsedMB ||
			a[i].MemCapacityMB != b[i].MemCapacityMB ||
			a[i].MemPercent != b[i].MemPercent ||
			a[i].PodCount != b[i].PodCount ||
			a[i].PodCapacity != b[i].PodCapacity ||
			!slices.Equal(a[i].Pressure, b[i].Pressure) {
			return false
		}
	}
	return true
}

// SetAppMetrics replaces live per-app pod resource telemetry and remembers last measured memory
// for accurate RAM-saved estimates when sleep-managed workloads scale to 0.
func (s *Store) SetAppMetrics(metrics map[string]model.AppMetrics) {
	s.mu.Lock()
	defer s.mu.Unlock()

	changed := false
	for id, m := range metrics {
		if m.MemoryMB > 0 {
			s.lastMeasuredMem[id] = m.MemoryMB
		}
		if prev, ok := s.appMetrics[id]; !ok || prev != m {
			changed = true
		}
	}
	if len(metrics) != len(s.appMetrics) {
		changed = true
	}
	s.appMetrics = maps.Clone(metrics)
	if s.appMetrics == nil {
		s.appMetrics = make(map[string]model.AppMetrics)
	}
	if changed {
		s.notifyLocked()
	}
}

// LastMeasuredMemoryMB returns the last live metrics-server working-set memory (in MB) seen for an app.
func (s *Store) LastMeasuredMemoryMB(appID string) int64 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.lastMeasuredMem[appID]
}

// ServiceSelector returns a copy of the cached Kubernetes Service selector for "namespace/name".
func (s *Store) ServiceSelector(serviceKey string) map[string]string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return maps.Clone(s.serviceSelectors[serviceKey])
}

// SetSleepEnabled records whether the sleep controller is active.
func (s *Store) SetSleepEnabled(enabled bool) {
	s.mu.Lock()
	if s.sleepEnabled != enabled {
		s.sleepEnabled = enabled
		s.notifyLocked()
	}
	s.mu.Unlock()
}

// SetServiceAnnotations stores kluster.io/* annotations for a Kubernetes Service (key "namespace/name")
// so Ingress/HTTPRoute apps targeting that Service can inherit per-backend annotations like kluster.io/sleep.
func (s *Store) SetServiceAnnotations(serviceKey string, anns map[string]string) {
	if serviceKey == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	if len(anns) == 0 {
		if _, existed := s.serviceAnns[serviceKey]; existed {
			delete(s.serviceAnns, serviceKey)
			s.notifyLocked()
		}
		return
	}

	prev := s.serviceAnns[serviceKey]
	if maps.Equal(prev, anns) {
		return
	}
	s.serviceAnns[serviceKey] = maps.Clone(anns)
	s.notifyLocked()
}

// DeleteServiceAnnotations removes cached annotations and selector metadata for a deleted Service.
func (s *Store) DeleteServiceAnnotations(serviceKey string) {
	if serviceKey == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	changed := false
	if _, existed := s.serviceAnns[serviceKey]; existed {
		delete(s.serviceAnns, serviceKey)
		changed = true
	}
	if _, existed := s.serviceSelectors[serviceKey]; existed {
		delete(s.serviceSelectors, serviceKey)
		changed = true
	}
	if changed {
		s.notifyLocked()
	}
}

// SetServiceSelector stores a Service's pod selector (key "namespace/name") so kluster can
// match Apps to their backing Deployment or StatefulSet replica count.
func (s *Store) SetServiceSelector(serviceKey string, selector map[string]string) {
	if serviceKey == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	if len(selector) == 0 {
		if _, existed := s.serviceSelectors[serviceKey]; existed {
			delete(s.serviceSelectors, serviceKey)
			s.notifyLocked()
		}
		return
	}
	if maps.Equal(s.serviceSelectors[serviceKey], selector) {
		return
	}
	s.serviceSelectors[serviceKey] = maps.Clone(selector)
	s.notifyLocked()
}

// SetWorkloadState records a Deployment or StatefulSet's desired replica count and pod template labels.
func (s *Store) SetWorkloadState(key, namespace, name string, replicas int32, podLabels map[string]string) {
	if key == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	next := workloadEntry{
		namespace: namespace,
		name:      name,
		replicas:  replicas,
		podLabels: maps.Clone(podLabels),
	}
	if prev, ok := s.workloads[key]; ok &&
		prev.namespace == next.namespace &&
		prev.name == next.name &&
		prev.replicas == next.replicas &&
		maps.Equal(prev.podLabels, next.podLabels) {
		return
	}
	s.workloads[key] = next
	s.notifyLocked()
}

// DeleteWorkloadState removes a deleted Deployment or StatefulSet from replica tracking.
func (s *Store) DeleteWorkloadState(key string) {
	if key == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, existed := s.workloads[key]; existed {
		delete(s.workloads, key)
		s.notifyLocked()
	}
}

// UpdateAppSleep sets or clears SleepInfo and optional status override (sleeping/waking) for an app.
func (s *Store) UpdateAppSleep(id string, info *model.SleepInfo, overrideStatus model.AppStatus) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if info == nil && overrideStatus == "" {
		if _, existed := s.sleep[id]; existed {
			delete(s.sleep, id)
			s.notifyLocked()
		}
		return
	}

	next := sleepOverlay{
		info:           cloneSleepInfo(info),
		overrideStatus: overrideStatus,
	}
	if prev, ok := s.sleep[id]; ok && sleepOverlayEqual(prev, next) {
		return
	}
	s.sleep[id] = next
	s.notifyLocked()
}

// GetApp returns a single visible app by ID (with effective health, sleep info, and merged service annotations).
func (s *Store) GetApp(id string) (model.App, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	if app, ok := s.k8sApps[id]; ok {
		return cloneApp(s.withEffectiveStateLocked(app)), true
	}
	for _, app := range s.staticApps {
		if app.ID == id {
			return cloneApp(s.withEffectiveStateLocked(app)), true
		}
	}
	return model.App{}, false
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
			delete(s.sleep, oldID)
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
			delete(s.sleep, resourceKey)
			s.notifyLocked()
		}
		return
	}

	for _, id := range ids {
		delete(s.k8sApps, id)
		delete(s.health, id)
		delete(s.sleep, id)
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
	summary.SleepEnabled = s.sleepEnabled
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
		case model.StatusSleeping:
			summary.SleepingApps++
			if app.Sleep != nil && app.Sleep.EstimatedMemMB > 0 {
				summary.SavedMemoryMB += app.Sleep.EstimatedMemMB
			}
		case model.StatusWaking:
			summary.WakingApps++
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
		Nodes:       cloneNodeMetrics(s.nodes),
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
		apps = append(apps, cloneApp(s.withEffectiveStateLocked(app)))
	}
	for _, app := range s.staticApps {
		apps = append(apps, cloneApp(s.withEffectiveStateLocked(app)))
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

func (s *Store) withEffectiveStateLocked(app model.App) model.App {
	if h, ok := s.health[app.ID]; ok {
		app.Status = h.status
		app.LatencyMs = h.latencyMs
	} else if app.Status == "" {
		app.Status = model.StatusUnknown
	}

	if app.ServiceKey != "" {
		if svcAnns := s.serviceAnns[app.ServiceKey]; len(svcAnns) > 0 {
			merged := maps.Clone(app.Annotations)
			if merged == nil {
				merged = make(map[string]string, len(svcAnns))
			}
			for k, v := range svcAnns {
				if strings.HasPrefix(k, "kluster.io/sleep") {
					merged[k] = v
				}
			}
			app.Annotations = merged
		}
	}

	if ov, ok := s.sleep[app.ID]; ok {
		app.Sleep = cloneSleepInfo(ov.info)
		if ov.overrideStatus != "" {
			app.Status = ov.overrideStatus
			app.LatencyMs = 0
		}
	}

	if m, ok := s.appMetrics[app.ID]; ok {
		cp := m
		app.Metrics = &cp
	}

	app.ScaledToZero = s.isUserScaledToZeroLocked(app)
	return app
}

// isUserScaledToZeroLocked reports true when a non-sleep-managed Kubernetes app's
// backing Deployment or StatefulSet has desired spec.replicas == 0.
func (s *Store) isUserScaledToZeroLocked(app model.App) bool {
	if app.Source == model.SourceStatic {
		return false
	}
	if app.Sleep != nil && app.Sleep.Enabled {
		return false
	}
	if strings.EqualFold(strings.TrimSpace(app.Annotations["kluster.io/sleep"]), "true") {
		return false
	}
	if len(s.workloads) == 0 {
		return false
	}

	ns := app.Namespace
	var svcName string
	if app.ServiceKey != "" {
		if kns, ksvc, ok := strings.Cut(app.ServiceKey, "/"); ok {
			ns = kns
			svcName = ksvc
		}
	}
	if ns == "" {
		return false
	}

	// 1. Match via Service.Spec.Selector against workload pod template labels.
	if app.ServiceKey != "" {
		if sel := s.serviceSelectors[app.ServiceKey]; len(sel) > 0 {
			matchedAny := false
			for _, w := range s.workloads {
				if w.namespace != ns {
					continue
				}
				if selectorMatchesLabels(sel, w.podLabels) {
					matchedAny = true
					if w.replicas > 0 {
						return false
					}
				}
			}
			if matchedAny {
				return true
			}
		}
	}

	// 2. Fallback: exact-name Deployment or StatefulSet matching the target Service.
	if svcName == "" {
		svcName = app.ResourceName
	}
	if svcName != "" {
		matchedAny := false
		for _, w := range s.workloads {
			if w.namespace == ns && w.name == svcName {
				matchedAny = true
				if w.replicas > 0 {
					return false
				}
			}
		}
		if matchedAny {
			return true
		}
	}
	return false
}

func selectorMatchesLabels(selector, lbls map[string]string) bool {
	if len(selector) == 0 || len(lbls) < len(selector) {
		return false
	}
	for k, v := range selector {
		if lbls[k] != v {
			return false
		}
	}
	return true
}

func cloneApp(app model.App) model.App {
	if len(app.Annotations) > 0 {
		app.Annotations = maps.Clone(app.Annotations)
	}
	if app.Sleep != nil {
		app.Sleep = cloneSleepInfo(app.Sleep)
	}
	if app.Metrics != nil {
		cp := *app.Metrics
		app.Metrics = &cp
	}
	return app
}

func cloneSleepInfo(in *model.SleepInfo) *model.SleepInfo {
	if in == nil {
		return nil
	}
	cp := *in
	if in.PinnedUntil != nil {
		t := *in.PinnedUntil
		cp.PinnedUntil = &t
	}
	if in.LastActiveAt != nil {
		t := *in.LastActiveAt
		cp.LastActiveAt = &t
	}
	if in.SleepingSince != nil {
		t := *in.SleepingSince
		cp.SleepingSince = &t
	}
	if in.WakingSince != nil {
		t := *in.WakingSince
		cp.WakingSince = &t
	}
	return &cp
}

func sleepOverlayEqual(a, b sleepOverlay) bool {
	if a.overrideStatus != b.overrideStatus {
		return false
	}
	if a.info == nil && b.info == nil {
		return true
	}
	if a.info == nil || b.info == nil {
		return false
	}
	ai, bi := a.info, b.info
	return ai.Enabled == bi.Enabled &&
		ai.TargetKind == bi.TargetKind &&
		ai.TargetNamespace == bi.TargetNamespace &&
		ai.TargetName == bi.TargetName &&
		ai.DesiredReplicas == bi.DesiredReplicas &&
		ai.ReadyReplicas == bi.ReadyReplicas &&
		ai.RestoreReplicas == bi.RestoreReplicas &&
		ai.IdleTimeoutSec == bi.IdleTimeoutSec &&
		ai.IdleRemainingSec == bi.IdleRemainingSec &&
		ai.Pinned == bi.Pinned &&
		ai.SleepSchedule == bi.SleepSchedule &&
		ai.InQuietHours == bi.InQuietHours &&
		ai.WakePhase == bi.WakePhase &&
		ai.WakeError == bi.WakeError &&
		ai.EstimatedMemMB == bi.EstimatedMemMB &&
		ai.MeasuredMemMB == bi.MeasuredMemMB &&
		timePtrEqual(ai.PinnedUntil, bi.PinnedUntil) &&
		timePtrEqual(ai.LastActiveAt, bi.LastActiveAt) &&
		timePtrEqual(ai.SleepingSince, bi.SleepingSince) &&
		timePtrEqual(ai.WakingSince, bi.WakingSince)
}

func timePtrEqual(a, b *time.Time) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return a.Equal(*b)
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
