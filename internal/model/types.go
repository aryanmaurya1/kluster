package model

import "time"

// AppStatus represents the reachability state of a discovered or static app.
type AppStatus string

const (
	StatusUnknown  AppStatus = "unknown"
	StatusUp       AppStatus = "up"
	StatusDown     AppStatus = "down"
	StatusSleeping AppStatus = "sleeping"
	StatusWaking   AppStatus = "waking"
)

// SleepInfo holds runtime Wake-on-HTTP and Auto-Sleep metadata for an app.
type SleepInfo struct {
	Enabled          bool       `json:"enabled"`
	TargetKind       string     `json:"targetKind,omitempty"`
	TargetNamespace  string     `json:"targetNamespace,omitempty"`
	TargetName       string     `json:"targetName,omitempty"`
	DesiredReplicas  int32      `json:"desiredReplicas"`
	ReadyReplicas    int32      `json:"readyReplicas"`
	RestoreReplicas  int32      `json:"restoreReplicas,omitempty"`
	IdleTimeoutSec   int64      `json:"idleTimeoutSec"`
	IdleRemainingSec int64      `json:"idleRemainingSec,omitempty"`
	Pinned           bool       `json:"pinned"`
	PinnedUntil      *time.Time `json:"pinnedUntil,omitempty"`
	SleepSchedule    string     `json:"sleepSchedule,omitempty"`
	InQuietHours     bool       `json:"inQuietHours,omitempty"`
	LastActiveAt     *time.Time `json:"lastActiveAt,omitempty"`
	SleepingSince    *time.Time `json:"sleepingSince,omitempty"`
	WakingSince      *time.Time `json:"wakingSince,omitempty"`
	WakePhase        string     `json:"wakePhase,omitempty"`
	WakeError        string     `json:"wakeError,omitempty"`
	EstimatedMemMB   int64      `json:"estimatedMemMB,omitempty"`
	MeasuredMemMB    int64      `json:"measuredMemMB,omitempty"`
}

// NodeMetric holds live CPU, memory, and pod counts for a Kubernetes node.
type NodeMetric struct {
	Name              string `json:"name"`
	Ready             bool   `json:"ready"`
	CPUMillis         int64  `json:"cpuMillis"`
	CPUCapacityMillis int64  `json:"cpuCapacityMillis"`
	CPUPercent        int    `json:"cpuPercent"`
	MemUsedMB         int64  `json:"memUsedMB"`
	MemCapacityMB     int64  `json:"memCapacityMB"`
	MemPercent        int    `json:"memPercent"`
	PodCount          int    `json:"podCount"`
}

// AppMetrics holds live pod resource usage and health telemetry for an app.
type AppMetrics struct {
	CPUMillis int64  `json:"cpuMillis"`
	MemoryMB  int64  `json:"memoryMB"`
	PodCount  int    `json:"podCount"`
	ReadyPods int    `json:"readyPods"`
	Restarts  int32  `json:"restarts"`
	PodStatus string `json:"podStatus,omitempty"`
	PodName   string `json:"podName,omitempty"`
}

// PodDiagnostic describes a single pod backing an app for the ServiceInspector Logs & Events tab.
type PodDiagnostic struct {
	Name                 string     `json:"name"`
	Phase                string     `json:"phase"`
	Ready                bool       `json:"ready"`
	Restarts             int32      `json:"restarts"`
	WaitingReason        string     `json:"waitingReason,omitempty"`
	LastTerminatedReason string     `json:"lastTerminatedReason,omitempty"`
	NodeName             string     `json:"nodeName,omitempty"`
	StartedAt            *time.Time `json:"startedAt,omitempty"`
	Containers           []string   `json:"containers"`
}

// EventDiagnostic represents a recent Kubernetes event for a pod or workload.
type EventDiagnostic struct {
	Type     string     `json:"type"`
	Reason   string     `json:"reason"`
	Message  string     `json:"message"`
	Count    int32      `json:"count"`
	LastSeen *time.Time `json:"lastSeen,omitempty"`
}

// AppDiagnostics is returned by GET /api/apps/diagnostics.
type AppDiagnostics struct {
	AppID           string            `json:"appId"`
	TargetKind      string            `json:"targetKind,omitempty"`
	TargetNamespace string            `json:"targetNamespace,omitempty"`
	TargetName      string            `json:"targetName,omitempty"`
	DesiredReplicas int32             `json:"desiredReplicas"`
	ReadyReplicas   int32             `json:"readyReplicas"`
	CanRestart      bool              `json:"canRestart"`
	SelectedPod     string            `json:"selectedPod,omitempty"`
	SelectedCont    string            `json:"selectedContainer,omitempty"`
	Pods            []PodDiagnostic   `json:"pods"`
	Events          []EventDiagnostic `json:"events"`
	LogLines        []string          `json:"logLines"`
	LogError        string            `json:"logError,omitempty"`
}

// AppSource identifies where an app entry originated.
type AppSource string

const (
	SourceIngress   AppSource = "ingress"
	SourceService   AppSource = "service"
	SourceHTTPRoute AppSource = "httproute"
	SourceStatic    AppSource = "static"
)

// App represents a normalized application card rendered on the dashboard.
type App struct {
	ID              string            `json:"id"`
	Name            string            `json:"name"`
	URL              string            `json:"url"`
	ProbeURL         string            `json:"-"`
	InternalProbeURL string            `json:"-"`
	ServiceKey       string            `json:"-"`
	ExplicitEnable   bool              `json:"-"`
	DisplayURL      string            `json:"displayUrl"`
	Group           string            `json:"group"`
	Icon            string            `json:"icon,omitempty"`
	Description     string            `json:"description,omitempty"`
	Order           *int              `json:"order,omitempty"`
	Source          AppSource         `json:"source"`
	SourceDetail    string            `json:"sourceDetail,omitempty"`
	ResourceName    string            `json:"resourceName,omitempty"`
	TargetService   string            `json:"targetService,omitempty"`
	NodePort        int32             `json:"nodePort,omitempty"`
	Namespace       string            `json:"namespace,omitempty"`
	Status          AppStatus         `json:"status"`
	LatencyMs       int64             `json:"latencyMs,omitempty"`
	Annotations     map[string]string `json:"annotations,omitempty"`
	DiscoveryReason string            `json:"discoveryReason,omitempty"`
	DiscoveredAt    *time.Time        `json:"discoveredAt,omitempty"`
	ScaledToZero    bool              `json:"scaledToZero,omitempty"`
	Sleep           *SleepInfo        `json:"sleep,omitempty"`
	Metrics         *AppMetrics       `json:"metrics,omitempty"`
}

// BookmarkItem represents an external bookmark link.
type BookmarkItem struct {
	Name string `json:"name"`
	URL  string `json:"url"`
	Icon string `json:"icon,omitempty"`
}

// BookmarkGroup groups related external bookmarks under a section heading.
type BookmarkGroup struct {
	Group string         `json:"group"`
	Items []BookmarkItem `json:"items"`
}

// ClusterSummary provides top-level cluster and discovery metrics for the UI header.
type ClusterSummary struct {
	ClusterName    string `json:"clusterName"`
	NodeCount      int    `json:"nodeCount"`
	NamespaceCount int    `json:"namespaceCount"`
	TotalApps      int   `json:"totalApps"`
	OnlineApps     int   `json:"onlineApps"`
	OfflineApps    int   `json:"offlineApps"`
	SleepingApps   int   `json:"sleepingApps"`
	WakingApps     int   `json:"wakingApps"`
	SleepEnabled   bool  `json:"sleepEnabled"`
	SavedMemoryMB  int64 `json:"savedMemoryMB,omitempty"`
	IngressCount   int   `json:"ingressCount"`
	NodePortCount  int    `json:"nodePortCount"`
	StaticCount    int    `json:"staticCount"`
}

// DashboardState is the JSON payload returned by GET /api/dashboard.
type DashboardState struct {
	GeneratedAt time.Time       `json:"generatedAt"`
	Summary     ClusterSummary  `json:"summary"`
	Nodes       []NodeMetric    `json:"nodes,omitempty"`
	Apps        []App           `json:"apps"`
	Bookmarks   []BookmarkGroup `json:"bookmarks"`
}
