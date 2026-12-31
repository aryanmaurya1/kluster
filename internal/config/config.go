package config

import (
	"os"
	"strconv"
	"strings"
	"time"
)

// Config holds runtime configuration loaded from environment variables.
type Config struct {
	ListenAddr       string
	ClusterName      string
	DefaultNodeHost  string
	WatchNamespaces  []string
	IgnoreNamespaces []string
	DiscoveryMode    DiscoveryMode
	StaticConfigPath string
	HealthCheck      HealthCheckConfig
	Metrics          MetricsConfig
	Sleep            SleepConfig
}

// MetricsConfig controls live node and pod telemetry polling from metrics-server.
type MetricsConfig struct {
	Enabled  bool
	Interval time.Duration
}

// SleepConfig controls the optional Wake-on-HTTP & Auto-Sleep controller.
type SleepConfig struct {
	Enabled             bool
	PublicURL           string
	DefaultIdle         time.Duration
	PollInterval        time.Duration
	WakeTimeout         time.Duration
	TraefikMetricsURLs  []string
	TraefikNamespace    string
	TraefikPodSelector  string
	TraefikMetricsPort  int
	ProtectedNamespaces []string
}

// DiscoveryMode controls which Kubernetes resource types are watched.
type DiscoveryMode struct {
	Ingress   bool
	Service   bool
	HTTPRoute bool
}

// HealthCheckConfig controls the optional background app health probe worker.
type HealthCheckConfig struct {
	Enabled            bool
	Interval           time.Duration
	Timeout            time.Duration
	InsecureSkipVerify bool
}

// Load reads configuration from environment variables, applying sensible defaults.
func Load() Config {
	return Config{
		ListenAddr:       getEnvOrDefault("LISTEN_ADDR", ":8080"),
		ClusterName:      getEnvOrDefault("CLUSTER_NAME", "homelab"),
		DefaultNodeHost:  strings.TrimSpace(os.Getenv("DEFAULT_NODE_HOST")),
		WatchNamespaces:  parseCSV(os.Getenv("WATCH_NAMESPACES")),
		IgnoreNamespaces: parseCSVEnvOrDefault("IGNORE_NAMESPACES", []string{"kube-public", "kube-node-lease"}),
		DiscoveryMode:    parseDiscoveryMode(os.Getenv("DISCOVERY_MODE")),
		StaticConfigPath: getEnvOrDefault("STATIC_CONFIG_PATH", "/config/static.yaml"),
		HealthCheck: HealthCheckConfig{
			Enabled:            parseBoolOrDefault(os.Getenv("HEALTH_CHECK_ENABLED"), true),
			Interval:           parseDurationOrDefault(os.Getenv("HEALTH_CHECK_INTERVAL"), 30*time.Second),
			Timeout:            parseDurationOrDefault(os.Getenv("HEALTH_CHECK_TIMEOUT"), 3*time.Second),
			InsecureSkipVerify: parseBoolOrDefault(os.Getenv("HEALTH_CHECK_INSECURE_SKIP_VERIFY"), true),
		},
		Metrics: MetricsConfig{
			Enabled:  parseBoolOrDefault(os.Getenv("METRICS_ENABLED"), true),
			Interval: parseDurationOrDefault(os.Getenv("METRICS_INTERVAL"), 15*time.Second),
		},
		Sleep: SleepConfig{
			Enabled:            parseBoolOrDefault(os.Getenv("SLEEP_ENABLED"), false),
			PublicURL:          strings.TrimRight(strings.TrimSpace(os.Getenv("SLEEP_PUBLIC_URL")), "/"),
			DefaultIdle:        parseDurationOrDefault(os.Getenv("SLEEP_DEFAULT_IDLE"), 20*time.Minute),
			PollInterval:       parseDurationOrDefault(os.Getenv("SLEEP_POLL_INTERVAL"), 15*time.Second),
			WakeTimeout:        parseDurationOrDefault(os.Getenv("SLEEP_WAKE_TIMEOUT"), 3*time.Minute),
			TraefikMetricsURLs: parseCSV(os.Getenv("TRAEFIK_METRICS_URL")),
			TraefikNamespace:   getEnvOrDefault("TRAEFIK_NAMESPACE", "kube-system"),
			TraefikPodSelector: getEnvOrDefault("TRAEFIK_POD_SELECTOR", "app.kubernetes.io/name=traefik"),
			TraefikMetricsPort: parseIntOrDefault(os.Getenv("TRAEFIK_METRICS_PORT"), 9100),
			ProtectedNamespaces: parseCSVEnvOrDefault("SLEEP_PROTECTED_NAMESPACES", []string{
				"kube-system", "kube-public", "kube-node-lease",
				"longhorn-system", "kubevirt", "cdi", "trilio-system",
			}),
		},
	}
}

func getEnvOrDefault(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func parseCSV(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if trimmed := strings.TrimSpace(p); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func parseCSVEnvOrDefault(key string, fallback []string) []string {
	raw, ok := os.LookupEnv(key)
	if !ok {
		out := make([]string, len(fallback))
		copy(out, fallback)
		return out
	}
	return parseCSV(raw)
}

func parseDiscoveryMode(raw string) DiscoveryMode {
	trimmed := strings.TrimSpace(strings.ToLower(raw))
	if trimmed == "" || trimmed == "all" {
		return DiscoveryMode{
			Ingress:   true,
			Service:   true,
			HTTPRoute: false,
		}
	}

	mode := DiscoveryMode{}
	for _, item := range strings.Split(trimmed, ",") {
		switch strings.TrimSpace(item) {
		case "ingress", "ingresses":
			mode.Ingress = true
		case "service", "services":
			mode.Service = true
		case "httproute", "httproutes", "gateway":
			mode.HTTPRoute = true
		}
	}
	return mode
}

func parseBoolOrDefault(raw string, fallback bool) bool {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return fallback
	}
	b, err := strconv.ParseBool(trimmed)
	if err != nil {
		return fallback
	}
	return b
}

func parseDurationOrDefault(raw string, fallback time.Duration) time.Duration {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return fallback
	}
	d, err := time.ParseDuration(trimmed)
	if err != nil || d <= 0 {
		return fallback
	}
	return d
}

func parseIntOrDefault(raw string, fallback int) int {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return fallback
	}
	n, err := strconv.Atoi(trimmed)
	if err != nil || n <= 0 {
		return fallback
	}
	return n
}
