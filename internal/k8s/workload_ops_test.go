package k8s

import (
	"context"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"

	"github.com/aryanmaurya1/kluster/internal/model"
	"github.com/aryanmaurya1/kluster/internal/store"
)

func TestWorkloadOpsRestartAndProtection(t *testing.T) {
	replicas := int32(1)
	svc := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Name: "radarr", Namespace: "arr"},
		Spec:       corev1.ServiceSpec{Selector: map[string]string{"app": "radarr"}},
	}
	dep := &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Name: "radarr", Namespace: "arr"},
		Spec: appsv1.DeploymentSpec{
			Replicas: &replicas,
			Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"app": "radarr"}},
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{"app": "radarr"}},
				Spec:       corev1.PodSpec{Containers: []corev1.Container{{Name: "radarr"}}},
			},
		},
	}
	ksDep := &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Name: "kluster", Namespace: "kube-system"},
		Spec: appsv1.DeploymentSpec{
			Replicas: &replicas,
			Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"app": "kluster"}},
			Template: corev1.PodTemplateSpec{ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{"app": "kluster"}}},
		},
	}

	typed := fake.NewSimpleClientset(svc, dep, ksDep)
	st := store.New()
	st.UpsertK8sApp(model.App{
		ID:         "ingress/arr/arr/radarr-lab-local",
		Name:       "Radarr",
		Namespace:  "arr",
		ServiceKey: "arr/radarr",
		Source:     model.SourceIngress,
	})
	st.UpsertK8sApp(model.App{
		ID:         "ingress/kube-system/kluster",
		Name:       "kluster",
		Namespace:  "kube-system",
		ServiceKey: "kube-system/kluster",
		Source:     model.SourceIngress,
	})

	ops := NewWorkloadOps(typed, st, []string{"kube-system"}, true)

	target, err := ops.Restart(context.Background(), "ingress/arr/arr/radarr-lab-local")
	if err != nil {
		t.Fatalf("Restart failed: %v", err)
	}
	if target != "Deployment/arr/radarr" {
		t.Fatalf("unexpected restart target: %s", target)
	}
	updated, _ := typed.AppsV1().Deployments("arr").Get(context.Background(), "radarr", metav1.GetOptions{})
	if updated.Spec.Template.Annotations["kubectl.kubernetes.io/restartedAt"] == "" {
		t.Fatal("expected kubectl.kubernetes.io/restartedAt annotation to be set")
	}

	if _, err := ops.Restart(context.Background(), "ingress/kube-system/kluster"); err == nil {
		t.Fatal("expected error refusing to restart protected kube-system workload")
	}
}
