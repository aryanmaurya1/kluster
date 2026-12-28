package k8s

import (
	"context"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"

	"github.com/aryanmaurya1/kluster/internal/config"
	"github.com/aryanmaurya1/kluster/internal/store"
)

func TestWatcherSyncsAddUpdateDelete(t *testing.T) {
	client := fake.NewSimpleClientset(
		&networkingv1.Ingress{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "immich",
				Namespace: "default",
			},
			Spec: networkingv1.IngressSpec{
				Rules: []networkingv1.IngressRule{{Host: "immich.lab.local"}},
			},
		},
	)

	cfg := config.Config{
		DefaultNodeHost: "uno.lab.local",
		DiscoveryMode: config.DiscoveryMode{
			Ingress: true,
			Service: true,
		},
	}
	st := store.New()
	w := NewWatcher(&Clients{Typed: client}, cfg, st)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	errCh := make(chan error, 1)
	go func() {
		errCh <- w.Run(ctx)
	}()

	waitForCondition(t, 3*time.Second, func() bool {
		return w.Ready() && len(st.Snapshot().Apps) == 1
	})

	// Add a NodePort service and verify it appears.
	_, err := client.CoreV1().Services("default").Create(ctx, &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Name: "longhorn", Namespace: "default"},
		Spec: corev1.ServiceSpec{
			Type:  corev1.ServiceTypeNodePort,
			Ports: []corev1.ServicePort{{Port: 80, NodePort: 31044}},
		},
	}, metav1.CreateOptions{})
	if err != nil {
		t.Fatalf("create service: %v", err)
	}

	waitForCondition(t, 3*time.Second, func() bool {
		return len(st.Snapshot().Apps) == 2
	})

	// Update ingress with kluster.io/enable=false and verify it is removed.
	ing, err := client.NetworkingV1().Ingresses("default").Get(ctx, "immich", metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get ingress: %v", err)
	}
	ing.Annotations = map[string]string{AnnotationEnable: "false"}
	if _, err := client.NetworkingV1().Ingresses("default").Update(ctx, ing, metav1.UpdateOptions{}); err != nil {
		t.Fatalf("update ingress: %v", err)
	}

	waitForCondition(t, 3*time.Second, func() bool {
		apps := st.Snapshot().Apps
		return len(apps) == 1 && apps[0].Name == "Longhorn"
	})

	// Delete service and verify store is empty.
	if err := client.CoreV1().Services("default").Delete(ctx, "longhorn", metav1.DeleteOptions{}); err != nil {
		t.Fatalf("delete service: %v", err)
	}

	waitForCondition(t, 3*time.Second, func() bool {
		return len(st.Snapshot().Apps) == 0
	})

	cancel()
	if err := <-errCh; err != nil {
		t.Fatalf("watcher Run returned error: %v", err)
	}
}

func waitForCondition(t *testing.T, timeout time.Duration, fn func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if fn() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("timed out waiting for condition")
}
