package metrics

import (
	"context"
	"encoding/json"
	"math"
	"sort"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"

	"github.com/aryanmaurya1/kluster/internal/config"
	"github.com/aryanmaurya1/kluster/internal/model"
	"github.com/aryanmaurya1/kluster/internal/store"
)

// RawMetricsFetcher reads raw JSON payloads from metrics.k8s.io/v1beta1 endpoints.
type RawMetricsFetcher func(ctx context.Context, absPath string) ([]byte, error)

type nodeMetricsList struct {
	Items []struct {
		Metadata struct {
			Name string `json:"name"`
		} `json:"metadata"`
		Usage struct {
			CPU    string `json:"cpu"`
			Memory string `json:"memory"`
		} `json:"usage"`
	} `json:"items"`
}

type podMetricsList struct {
	Items []struct {
		Metadata struct {
			Name      string `json:"name"`
			Namespace string `json:"namespace"`
		} `json:"metadata"`
		Containers []struct {
			Name  string `json:"name"`
			Usage struct {
				CPU    string `json:"cpu"`
				Memory string `json:"memory"`
			} `json:"usage"`
		} `json:"containers"`
	} `json:"items"`
}

type usageSample struct {
	cpuMillis int64
	memMB     int64
}

// Collector periodically polls Kubernetes Nodes, Pods, and metrics-server to populate
// cluster node resource telemetry and per-app CPU/memory/restart stats.
type Collector struct {
	typed   kubernetes.Interface
	store   *store.Store
	cfg     config.MetricsConfig
	fetcher RawMetricsFetcher
}

// NewCollector creates a live metrics Collector backed by typed client + metrics.k8s.io REST calls.
func NewCollector(typed kubernetes.Interface, st *store.Store, cfg config.MetricsConfig) *Collector {
	if cfg.Interval <= 0 {
		cfg.Interval = 15 * time.Second
	}
	c := &Collector{
		typed: typed,
		store: st,
		cfg:   cfg,
	}
	if typed != nil {
		c.fetcher = func(ctx context.Context, absPath string) ([]byte, error) {
			return typed.CoreV1().RESTClient().Get().AbsPath(absPath).DoRaw(ctx)
		}
	}
	return c
}

// Run polls cluster metrics on the configured interval until ctx is cancelled.
func (c *Collector) Run(ctx context.Context) error {
	if !c.cfg.Enabled || c.typed == nil {
		<-ctx.Done()
		return nil
	}

	c.CollectOnce(ctx)

	ticker := time.NewTicker(c.cfg.Interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			c.CollectOnce(ctx)
		}
	}
}

// CollectOnce performs a single best-effort scrape of nodes, pods, and metrics-server.
func (c *Collector) CollectOnce(ctx context.Context) {
	if c.typed == nil || c.store == nil {
		return
	}

	nodes, nodeErr := c.typed.CoreV1().Nodes().List(ctx, metav1.ListOptions{})
	pods, podErr := c.typed.CoreV1().Pods("").List(ctx, metav1.ListOptions{})

	nodeUsage := make(map[string]usageSample)
	podUsage := make(map[string]usageSample)

	if c.fetcher != nil {
		if raw, err := c.fetcher(ctx, "/apis/metrics.k8s.io/v1beta1/nodes"); err == nil {
			parseNodeMetrics(raw, nodeUsage)
		}
		if raw, err := c.fetcher(ctx, "/apis/metrics.k8s.io/v1beta1/pods"); err == nil {
			parsePodMetrics(raw, podUsage)
		}
	}

	// Count active pods per node and group pods by namespace.
	nodePodCounts := make(map[string]int)
	podsByNS := make(map[string][]corev1.Pod)
	if podErr == nil && pods != nil {
		for _, pod := range pods.Items {
			if pod.Status.Phase != corev1.PodSucceeded && pod.Status.Phase != corev1.PodFailed {
				if pod.Spec.NodeName != "" {
					nodePodCounts[pod.Spec.NodeName]++
				}
			}
			podsByNS[pod.Namespace] = append(podsByNS[pod.Namespace], pod)
		}
	}

	if nodeErr == nil && nodes != nil {
		nodeMetrics := make([]model.NodeMetric, 0, len(nodes.Items))
		for _, n := range nodes.Items {
			allocCPU := n.Status.Allocatable.Cpu().MilliValue()
			if allocCPU <= 0 {
				allocCPU = n.Status.Capacity.Cpu().MilliValue()
			}
			allocMemMB := bytesToMB(n.Status.Allocatable.Memory().Value())
			if allocMemMB <= 0 {
				allocMemMB = bytesToMB(n.Status.Capacity.Memory().Value())
			}
			podCap := int(n.Status.Allocatable.Pods().Value())
			if podCap <= 0 {
				podCap = int(n.Status.Capacity.Pods().Value())
			}

			usage := nodeUsage[n.Name]
			cpuPct := percentInt(usage.cpuMillis, allocCPU)
			memPct := percentInt(usage.memMB, allocMemMB)

			nodeMetrics = append(nodeMetrics, model.NodeMetric{
				Name:              n.Name,
				Ready:             isNodeReady(&n),
				IP:                nodeInternalIP(&n),
				KubeletVersion:    n.Status.NodeInfo.KubeletVersion,
				CPUMillis:         usage.cpuMillis,
				CPUCapacityMillis: allocCPU,
				CPUPercent:        cpuPct,
				MemUsedMB:         usage.memMB,
				MemCapacityMB:     allocMemMB,
				MemPercent:        memPct,
				PodCount:          nodePodCounts[n.Name],
				PodCapacity:       podCap,
				Pressure:          nodePressures(&n),
			})
		}
		sort.Slice(nodeMetrics, func(i, j int) bool {
			return nodeMetrics[i].Name < nodeMetrics[j].Name
		})
		c.store.SetNodeMetrics(nodeMetrics)
	}

	if podErr == nil && pods != nil {
		apps := c.store.AllAppsForProbing()
		appMetrics := make(map[string]model.AppMetrics)
		for _, app := range apps {
			if app.Source == model.SourceStatic || app.Namespace == "" {
				continue
			}
			nsPods := podsByNS[app.Namespace]
			if len(nsPods) == 0 {
				continue
			}

			matched := c.matchAppPods(app, nsPods)
			if len(matched) == 0 {
				continue
			}

			var agg model.AppMetrics
			agg.PodCount = len(matched)
			for _, pod := range matched {
				if agg.PodName == "" {
					agg.PodName = pod.Name
				}
				if isPodReady(&pod) {
					agg.ReadyPods++
				}
				restarts, statusStr := inspectPodHealth(&pod)
				agg.Restarts += restarts
				agg.PodStatus = worsePodStatus(agg.PodStatus, statusStr)

				if u, ok := podUsage[pod.Namespace+"/"+pod.Name]; ok {
					agg.CPUMillis += u.cpuMillis
					agg.MemoryMB += u.memMB
				}
			}
			appMetrics[app.ID] = agg
		}
		c.store.SetAppMetrics(appMetrics)
	}
}

func (c *Collector) matchAppPods(app model.App, nsPods []corev1.Pod) []corev1.Pod {
	var out []corev1.Pod
	if app.ServiceKey != "" {
		if sel := c.store.ServiceSelector(app.ServiceKey); len(sel) > 0 {
			for _, p := range nsPods {
				if p.DeletionTimestamp != nil {
					continue
				}
				if labelsMatch(sel, p.Labels) {
					out = append(out, p)
				}
			}
			return out
		}
	}

	svcName := app.ResourceName
	if app.ServiceKey != "" {
		if _, name, ok := strings.Cut(app.ServiceKey, "/"); ok && name != "" {
			svcName = name
		}
	}
	if svcName == "" {
		return nil
	}
	for _, p := range nsPods {
		if p.DeletionTimestamp != nil {
			continue
		}
		if p.Labels["app"] == svcName || p.Labels["app.kubernetes.io/name"] == svcName || p.Labels["k8s-app"] == svcName {
			out = append(out, p)
		}
	}
	return out
}

func parseNodeMetrics(raw []byte, dst map[string]usageSample) {
	var list nodeMetricsList
	if err := json.Unmarshal(raw, &list); err != nil {
		return
	}
	for _, item := range list.Items {
		if item.Metadata.Name == "" {
			continue
		}
		dst[item.Metadata.Name] = usageSample{
			cpuMillis: parseCPUMillis(item.Usage.CPU),
			memMB:     parseMemoryMB(item.Usage.Memory),
		}
	}
}

func parsePodMetrics(raw []byte, dst map[string]usageSample) {
	var list podMetricsList
	if err := json.Unmarshal(raw, &list); err != nil {
		return
	}
	for _, item := range list.Items {
		if item.Metadata.Namespace == "" || item.Metadata.Name == "" {
			continue
		}
		var cpu, mem int64
		for _, ctr := range item.Containers {
			cpu += parseCPUMillis(ctr.Usage.CPU)
			mem += parseMemoryMB(ctr.Usage.Memory)
		}
		dst[item.Metadata.Namespace+"/"+item.Metadata.Name] = usageSample{
			cpuMillis: cpu,
			memMB:     mem,
		}
	}
}

func parseCPUMillis(raw string) int64 {
	q, err := resource.ParseQuantity(strings.TrimSpace(raw))
	if err != nil {
		return 0
	}
	return q.MilliValue()
}

func parseMemoryMB(raw string) int64 {
	q, err := resource.ParseQuantity(strings.TrimSpace(raw))
	if err != nil {
		return 0
	}
	return bytesToMB(q.Value())
}

func bytesToMB(b int64) int64 {
	if b <= 0 {
		return 0
	}
	return int64(math.Round(float64(b) / (1024 * 1024)))
}

func percentInt(used, capVal int64) int {
	if capVal <= 0 || used <= 0 {
		return 0
	}
	pct := int(math.Round(float64(used) * 100 / float64(capVal)))
	if pct > 100 {
		return 100
	}
	return pct
}

func isNodeReady(node *corev1.Node) bool {
	for _, cond := range node.Status.Conditions {
		if cond.Type == corev1.NodeReady {
			return cond.Status == corev1.ConditionTrue
		}
	}
	return false
}

func nodeInternalIP(node *corev1.Node) string {
	for _, addr := range node.Status.Addresses {
		if addr.Type == corev1.NodeInternalIP && addr.Address != "" {
			return addr.Address
		}
	}
	return ""
}

func nodePressures(node *corev1.Node) []string {
	var out []string
	for _, cond := range node.Status.Conditions {
		if cond.Status != corev1.ConditionTrue {
			continue
		}
		switch cond.Type {
		case corev1.NodeMemoryPressure:
			out = append(out, "MemoryPressure")
		case corev1.NodeDiskPressure:
			out = append(out, "DiskPressure")
		case corev1.NodePIDPressure:
			out = append(out, "PIDPressure")
		}
	}
	return out
}

func isPodReady(pod *corev1.Pod) bool {
	for _, cond := range pod.Status.Conditions {
		if cond.Type == corev1.PodReady {
			return cond.Status == corev1.ConditionTrue
		}
	}
	return false
}

func inspectPodHealth(pod *corev1.Pod) (int32, string) {
	var restarts int32
	status := string(pod.Status.Phase)
	for _, cs := range pod.Status.ContainerStatuses {
		restarts += cs.RestartCount
		if cs.State.Waiting != nil && cs.State.Waiting.Reason != "" {
			status = cs.State.Waiting.Reason
		} else if cs.LastTerminationState.Terminated != nil && cs.LastTerminationState.Terminated.Reason == "OOMKilled" && !cs.Ready {
			status = "OOMKilled"
		}
	}
	return restarts, status
}

func worsePodStatus(cur, next string) string {
	if cur == "" {
		return next
	}
	if statusSeverity(next) > statusSeverity(cur) {
		return next
	}
	return cur
}

func statusSeverity(status string) int {
	switch status {
	case "CrashLoopBackOff", "OOMKilled", "ErrImagePull", "ImagePullBackOff", "Failed":
		return 4
	case "Pending", "ContainerCreating", "PodInitializing":
		return 3
	case "Running":
		return 1
	default:
		return 2
	}
}

func labelsMatch(sel, lbls map[string]string) bool {
	if len(sel) == 0 || len(lbls) < len(sel) {
		return false
	}
	for k, v := range sel {
		if lbls[k] != v {
			return false
		}
	}
	return true
}
