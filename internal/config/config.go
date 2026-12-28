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
