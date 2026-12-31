package metrics

import (
	"context"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"

	"github.com/aryanmaurya1/kluster/internal/config"
	"github.com/aryanmaurya1/kluster/internal/model"
	"github.com/aryanmaurya1/kluster/internal/store"
)

func TestCollectorNodesAndAppMetricsAndMeasuredRAM(t *testing.T) {
	node := &corev1.Node{
		ObjectMeta: metav1.ObjectMeta{Name: "uno"},
		Status: corev1.NodeStatus{
			Conditions: []corev1.NodeCondition{{Type: corev1.NodeReady, Status: corev1.ConditionTrue}},
			Allocatable: corev1.ResourceList{
				corev1.ResourceCPU:    resource.MustParse("4"),
				corev1.ResourceMemory: resource.MustParse("16Gi"),
			},
		},
	}
	pod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "firefox-abc",
			Namespace: "ctnr",
			Labels:    map[string]string{"app": "firefox"},
		},
		Spec: corev1.PodSpec{NodeName: "uno"},
		Status: corev1.PodStatus{
			Phase:      corev1.PodRunning,
			Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}},
			ContainerStatuses: []corev1.ContainerStatus{
				{Name: "firefox", Ready: true, RestartCount: 2},
			},
		},
	}

	typed := fake.NewSimpleClientset(node, pod)
	st := store.New()
	appID := "ingress/ctnr/ctnr-firefox-vivaldi/firefox-lab-local"
	st.UpsertK8sApp(model.App{
		ID:         appID,
		Name:       "Firefox",
		Namespace:  "ctnr",
		ServiceKey: "ctnr/firefox",
		Source:     model.SourceIngress,
	})
	st.SetServiceSelector("ctnr/firefox", map[string]string{"app": "firefox"})

	col := NewCollector(typed, st, config.MetricsConfig{Enabled: true, Interval: time.Minute})
	col.fetcher = func(_ context.Context, absPath string) ([]byte, error) {
		switch absPath {
		case "/apis/metrics.k8s.io/v1beta1/nodes":
			return []byte(`{"items":[{"metadata":{"name":"uno"},"usage":{"cpu":"1000m","memory":"8Gi"}}]}`), nil
		case "/apis/metrics.k8s.io/v1beta1/pods":
			return []byte(`{"items":[{"metadata":{"name":"firefox-abc","namespace":"ctnr"},"containers":[{"name":"firefox","usage":{"cpu":"250m","memory":"640Mi"}}]}]}`), nil
		default:
			return []byte(`{"items":[]}`), nil
		}
	}

	col.CollectOnce(context.Background())

	snap := st.Snapshot()
	if len(snap.Nodes) != 1 {
		t.Fatalf("expected 1 node metric, got %d", len(snap.Nodes))
	}
	if snap.Nodes[0].CPUPercent != 25 || snap.Nodes[0].MemPercent != 50 || snap.Nodes[0].PodCount != 1 {
		t.Fatalf("unexpected node metrics: %+v", snap.Nodes[0])
	}

	app, ok := st.GetApp(appID)
	if !ok || app.Metrics == nil {
		t.Fatalf("expected app metrics populated, got ok=%v app=%+v", ok, app)
	}
	if app.Metrics.CPUMillis != 250 || app.Metrics.MemoryMB != 640 || app.Metrics.Restarts != 2 {
		t.Fatalf("unexpected app metrics: %+v", app.Metrics)
	}
	if got := st.LastMeasuredMemoryMB(appID); got != 640 {
		t.Fatalf("expected LastMeasuredMemoryMB=640, got %d", got)
	}
}
