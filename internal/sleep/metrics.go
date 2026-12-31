package sleep

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

const maxMetricsBodyBytes = 4 << 20 // 4 MiB

// ServiceTraffic aggregates Prometheus traffic metrics for a single Traefik backend service.
type ServiceTraffic struct {
	RequestsTotal   float64
	OpenConnections float64
}

// MetricsSnapshot maps Traefik service labels (e.g. "ctnr-firefox-3000@kubernetes") to traffic totals.
type MetricsSnapshot map[string]ServiceTraffic

// MetricsScraper fetches Traefik Prometheus metrics for idle/active traffic detection.
type MetricsScraper interface {
	Scrape(ctx context.Context) (MetricsSnapshot, error)
}

// TraefikScraper scrapes one or more Traefik Prometheus endpoints (explicit URLs or auto-discovered pods).
type TraefikScraper struct {
	typed       kubernetes.Interface
	urls        []string
	namespace   string
	podSelector string
	metricsPort int
	client      *http.Client
}

// NewTraefikScraper creates a Traefik Prometheus metrics scraper.
func NewTraefikScraper(typed kubernetes.Interface, urls []string, namespace, podSelector string, metricsPort int) *TraefikScraper {
	if namespace == "" {
		namespace = "kube-system"
	}
	if podSelector == "" {
		podSelector = "app.kubernetes.io/name=traefik"
	}
	if metricsPort <= 0 {
		metricsPort = 9100
	}
	return &TraefikScraper{
		typed:       typed,
		urls:        urls,
		namespace:   namespace,
		podSelector: podSelector,
		metricsPort: metricsPort,
		client: &http.Client{
			Timeout: 3 * time.Second,
		},
	}
}

// Scrape retrieves and aggregates traffic counters across all discovered or configured Traefik endpoints.
func (s *TraefikScraper) Scrape(ctx context.Context) (MetricsSnapshot, error) {
	endpoints, err := s.resolveEndpoints(ctx)
	if err != nil {
		return nil, err
	}
	if len(endpoints) == 0 {
		return MetricsSnapshot{}, nil
	}

	combined := make(MetricsSnapshot)
	var firstErr error
	scraped := 0

	for _, endpoint := range endpoints {
		snap, scrapeErr := s.scrapeEndpoint(ctx, endpoint)
		if scrapeErr != nil {
			if firstErr == nil {
				firstErr = scrapeErr
			}
			continue
		}
		scraped++
		for svc, val := range snap {
			cur := combined[svc]
			cur.RequestsTotal += val.RequestsTotal
			cur.OpenConnections += val.OpenConnections
			combined[svc] = cur
		}
	}

	if scraped == 0 && firstErr != nil {
		return nil, firstErr
	}
	return combined, nil
}

func (s *TraefikScraper) resolveEndpoints(ctx context.Context) ([]string, error) {
	if len(s.urls) > 0 {
		return s.urls, nil
	}
	if s.typed == nil {
		return nil, nil
	}

	pods, err := s.typed.CoreV1().Pods(s.namespace).List(ctx, metav1.ListOptions{
		LabelSelector: s.podSelector,
	})
	if err != nil {
		return nil, fmt.Errorf("list traefik pods: %w", err)
	}

	out := make([]string, 0, len(pods.Items))
	for _, pod := range pods.Items {
		if pod.Status.Phase != corev1.PodRunning || pod.Status.PodIP == "" {
			continue
		}
		out = append(out, fmt.Sprintf("http://%s:%d/metrics", pod.Status.PodIP, s.metricsPort))
	}
	return out, nil
}

func (s *TraefikScraper) scrapeEndpoint(ctx context.Context, endpoint string) (MetricsSnapshot, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("traefik metrics %s returned HTTP %d", endpoint, resp.StatusCode)
	}

	return ParseTraefikMetrics(io.LimitReader(resp.Body, maxMetricsBodyBytes)), nil
}

// ParseTraefikMetrics parses Prometheus text exposition output for Traefik service traffic counters.
func ParseTraefikMetrics(r io.Reader) MetricsSnapshot {
	snap := make(MetricsSnapshot)
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, 64*1024), 512*1024)

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || line[0] == '#' {
			continue
		}

		var isRequests, isOpenConns bool
		switch {
		case strings.HasPrefix(line, "traefik_service_requests_total{"):
			isRequests = true
		case strings.HasPrefix(line, "traefik_service_open_connections{"):
			isOpenConns = true
		default:
			continue
		}

		openBrace := strings.IndexByte(line, '{')
		closeBrace := strings.LastIndexByte(line, '}')
		if openBrace < 0 || closeBrace <= openBrace {
			continue
		}

		labelsPart := line[openBrace+1 : closeBrace]
		rest := strings.TrimSpace(line[closeBrace+1:])
		if rest == "" {
			continue
		}
		valueField := strings.Fields(rest)[0]
		val, err := strconv.ParseFloat(valueField, 64)
		if err != nil {
			continue
		}

		svcLabel := extractPromLabel(labelsPart, "service")
		if svcLabel == "" {
			continue
		}

		entry := snap[svcLabel]
		if isRequests {
			entry.RequestsTotal += val
		} else if isOpenConns {
			entry.OpenConnections += val
		}
		snap[svcLabel] = entry
	}

	return snap
}

// MatchServiceTraffic aggregates Traefik metrics matching a Kubernetes (namespace, serviceName, port) tuple.
// Traefik names Kubernetes backend services as "<namespace>-<service>-<port>@kubernetes" (or "@kubernetescrd").
func MatchServiceTraffic(snap MetricsSnapshot, namespace, serviceName, targetPort string) (ServiceTraffic, bool) {
	if len(snap) == 0 || namespace == "" || serviceName == "" {
		return ServiceTraffic{}, false
	}

	prefix := strings.ToLower(namespace + "-" + serviceName + "-")
	exactPort := strings.ToLower(strings.TrimSpace(targetPort))

	var total ServiceTraffic
	matched := false

	for label, val := range snap {
		lower := strings.ToLower(label)
		atIdx := strings.LastIndexByte(lower, '@')
		if atIdx <= 0 {
			continue
		}
		provider := lower[atIdx+1:]
		if provider != "kubernetes" && provider != "kubernetescrd" && provider != "kubernetesgateway" {
			continue
		}
		base := lower[:atIdx]
		if !strings.HasPrefix(base, prefix) {
			continue
		}
		portSuffix := base[len(prefix):]
		if portSuffix == "" {
			continue
		}
		if exactPort != "" {
			if portSuffix != exactPort {
				continue
			}
		} else if strings.Contains(portSuffix, "-") {
			// Avoid matching service "foo-bar" when looking for service "foo" unless exactPort matched.
			continue
		}

		total.RequestsTotal += val.RequestsTotal
		total.OpenConnections += val.OpenConnections
		matched = true
	}

	return total, matched
}

func extractPromLabel(labels, key string) string {
	needle := key + `="`
	idx := strings.Index(labels, needle)
	if idx < 0 {
		return ""
	}
	// Ensure we matched a full label key boundary.
	if idx > 0 && labels[idx-1] != ',' && labels[idx-1] != ' ' {
		return ""
	}
	start := idx + len(needle)
	var b strings.Builder
	for i := start; i < len(labels); i++ {
		c := labels[i]
		if c == '\\' && i+1 < len(labels) {
			i++
			b.WriteByte(labels[i])
			continue
		}
		if c == '"' {
			return b.String()
		}
		b.WriteByte(c)
	}
	return ""
}
