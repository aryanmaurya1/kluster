package model

import "time"

// AppStatus represents the reachability state of a discovered or static app.
type AppStatus string

const (
	StatusUnknown AppStatus = "unknown"
	StatusUp      AppStatus = "up"
	StatusDown    AppStatus = "down"
)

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
	URL             string            `json:"url"`
	ProbeURL        string            `json:"-"`
	ServiceKey      string            `json:"-"`
	ExplicitEnable  bool              `json:"-"`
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
	TotalApps      int    `json:"totalApps"`
	OnlineApps     int    `json:"onlineApps"`
	OfflineApps    int    `json:"offlineApps"`
	IngressCount   int    `json:"ingressCount"`
	NodePortCount  int    `json:"nodePortCount"`
	StaticCount    int    `json:"staticCount"`
}

// DashboardState is the JSON payload returned by GET /api/dashboard.
type DashboardState struct {
	GeneratedAt time.Time       `json:"generatedAt"`
	Summary     ClusterSummary  `json:"summary"`
	Apps        []App           `json:"apps"`
	Bookmarks   []BookmarkGroup `json:"bookmarks"`
}
