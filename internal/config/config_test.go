package config

import (
	"slices"
	"testing"
	"time"
)

func TestLoadDefaults(t *testing.T) {
	for _, key := range []string{
		"LISTEN_ADDR",
		"CLUSTER_NAME",
		"DEFAULT_NODE_HOST",
		"WATCH_NAMESPACES",
		"IGNORE_NAMESPACES",
		"DISCOVERY_MODE",
		"STATIC_CONFIG_PATH",
		"HEALTH_CHECK_ENABLED",
		"HEALTH_CHECK_INTERVAL",
		"HEALTH_CHECK_TIMEOUT",
		"HEALTH_CHECK_INSECURE_SKIP_VERIFY",
	} {
		t.Setenv(key, "")
	}
	cfg := Load()

	if cfg.ListenAddr != ":8080" {
		t.Fatalf("expected ListenAddr :8080, got %q", cfg.ListenAddr)
	}
	if cfg.ClusterName != "homelab" {
		t.Fatalf("expected ClusterName homelab, got %q", cfg.ClusterName)
	}
	if cfg.StaticConfigPath != "/config/static.yaml" {
		t.Fatalf("expected StaticConfigPath /config/static.yaml, got %q", cfg.StaticConfigPath)
	}
	if !cfg.DiscoveryMode.Ingress || !cfg.DiscoveryMode.Service || cfg.DiscoveryMode.HTTPRoute {
		t.Fatalf("unexpected default DiscoveryMode: %+v", cfg.DiscoveryMode)
	}
	if !cfg.HealthCheck.Enabled || cfg.HealthCheck.Interval != 30*time.Second || cfg.HealthCheck.Timeout != 3*time.Second || !cfg.HealthCheck.InsecureSkipVerify {
		t.Fatalf("unexpected default HealthCheck: %+v", cfg.HealthCheck)
	}
	if len(cfg.IgnoreNamespaces) != 0 {
		t.Fatalf("expected empty IgnoreNamespaces when explicitly set to empty string, got %v", cfg.IgnoreNamespaces)
	}
}

func TestLoadOverrides(t *testing.T) {
	t.Setenv("LISTEN_ADDR", ":9090")
	t.Setenv("CLUSTER_NAME", "lab-k8s")
	t.Setenv("DEFAULT_NODE_HOST", "uno.lab.local")
	t.Setenv("WATCH_NAMESPACES", "default, media , dev")
	t.Setenv("IGNORE_NAMESPACES", "kube-public,kube-node-lease")
	t.Setenv("DISCOVERY_MODE", "ingress,httproute")
	t.Setenv("STATIC_CONFIG_PATH", "/tmp/static.yaml")
	t.Setenv("HEALTH_CHECK_ENABLED", "false")
	t.Setenv("HEALTH_CHECK_INTERVAL", "45s")
	t.Setenv("HEALTH_CHECK_TIMEOUT", "5s")
	t.Setenv("HEALTH_CHECK_INSECURE_SKIP_VERIFY", "false")

	cfg := Load()

	if cfg.ListenAddr != ":9090" {
		t.Fatalf("expected :9090, got %q", cfg.ListenAddr)
	}
	if cfg.ClusterName != "lab-k8s" {
		t.Fatalf("expected lab-k8s, got %q", cfg.ClusterName)
	}
	if cfg.DefaultNodeHost != "uno.lab.local" {
		t.Fatalf("expected uno.lab.local, got %q", cfg.DefaultNodeHost)
	}
	if !slices.Equal(cfg.WatchNamespaces, []string{"default", "media", "dev"}) {
		t.Fatalf("unexpected WatchNamespaces: %v", cfg.WatchNamespaces)
	}
	if !slices.Equal(cfg.IgnoreNamespaces, []string{"kube-public", "kube-node-lease"}) {
		t.Fatalf("unexpected IgnoreNamespaces: %v", cfg.IgnoreNamespaces)
	}
	if !cfg.DiscoveryMode.Ingress || cfg.DiscoveryMode.Service || !cfg.DiscoveryMode.HTTPRoute {
		t.Fatalf("unexpected DiscoveryMode: %+v", cfg.DiscoveryMode)
	}
	if cfg.StaticConfigPath != "/tmp/static.yaml" {
		t.Fatalf("expected /tmp/static.yaml, got %q", cfg.StaticConfigPath)
	}
	if cfg.HealthCheck.Enabled || cfg.HealthCheck.Interval != 45*time.Second || cfg.HealthCheck.Timeout != 5*time.Second || cfg.HealthCheck.InsecureSkipVerify {
		t.Fatalf("unexpected HealthCheck: %+v", cfg.HealthCheck)
	}
}
