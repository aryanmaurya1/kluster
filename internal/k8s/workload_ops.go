package k8s

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes"

	"github.com/aryanmaurya1/kluster/internal/model"
	"github.com/aryanmaurya1/kluster/internal/store"
)

// WorkloadOps provides rolling restarts for Kubernetes Deployments and StatefulSets
// backing discovered kluster apps.
type WorkloadOps struct {
	typed               kubernetes.Interface
	store               *store.Store
	protectedNamespaces []string
	allowMutations      bool
}

// NewWorkloadOps creates a WorkloadOps helper.
func NewWorkloadOps(typed kubernetes.Interface, st *store.Store, protectedNamespaces []string, allowMutations bool) *WorkloadOps {
	return &WorkloadOps{
		typed:               typed,
		store:               st,
		protectedNamespaces: slices.Clone(protectedNamespaces),
		allowMutations:      allowMutations,
	}
}

type resolvedWorkload struct {
	kind      string // "Deployment" or "StatefulSet"
	namespace string
	name      string
}

// Restart triggers a rolling restart on the Deployment or StatefulSet backing an app.
func (o *WorkloadOps) Restart(ctx context.Context, appID string) (string, error) {
	if o.typed == nil {
		return "", errors.New("kubernetes client unavailable")
	}
	if !o.allowMutations {
		return "", errors.New("workload restart requires SLEEP_ENABLED=true and write RBAC")
	}
	app, ok := o.store.GetApp(appID)
	if !ok {
		return "", fmt.Errorf("app %q not found", appID)
	}
	if app.Source == model.SourceStatic || app.Namespace == "" {
		return "", errors.New("restart is only available for Kubernetes workloads")
	}

	wl, err := o.resolveWorkload(ctx, app)
	if err != nil {
		return "", err
	}
	if wl.kind == "" || wl.name == "" {
		return "", fmt.Errorf("no Deployment or StatefulSet found for %s", app.Name)
	}
	if o.isProtected(wl.namespace) {
		return "", fmt.Errorf("refusing to restart workload in protected namespace %q", wl.namespace)
	}

	patchBytes, err := json.Marshal(map[string]any{
		"spec": map[string]any{
			"template": map[string]any{
				"metadata": map[string]any{
					"annotations": map[string]string{
						"kubectl.kubernetes.io/restartedAt": time.Now().UTC().Format(time.RFC3339),
					},
				},
			},
		},
	})
	if err != nil {
		return "", err
	}

	switch wl.kind {
	case "Deployment":
		_, err = o.typed.AppsV1().Deployments(wl.namespace).Patch(ctx, wl.name, types.MergePatchType, patchBytes, metav1.PatchOptions{})
	case "StatefulSet":
		_, err = o.typed.AppsV1().StatefulSets(wl.namespace).Patch(ctx, wl.name, types.MergePatchType, patchBytes, metav1.PatchOptions{})
	default:
		return "", fmt.Errorf("unsupported workload kind %q", wl.kind)
	}
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%s/%s/%s", wl.kind, wl.namespace, wl.name), nil
}

func (o *WorkloadOps) resolveWorkload(ctx context.Context, app model.App) (resolvedWorkload, error) {
	ns := app.Namespace
	svcName := app.ResourceName
	if app.ServiceKey != "" {
		if kns, ksvc, ok := strings.Cut(app.ServiceKey, "/"); ok {
			ns = kns
			svcName = ksvc
		}
	} else if app.TargetService != "" {
		tsvc, _, _ := strings.Cut(app.TargetService, ":")
		if tsvc != "" {
			svcName = tsvc
		}
	}

	if app.Sleep != nil && app.Sleep.TargetKind != "" && app.Sleep.TargetName != "" {
		targetNS := ns
		if app.Sleep.TargetNamespace != "" {
			targetNS = app.Sleep.TargetNamespace
		}
		if app.Sleep.TargetKind == "Deployment" || app.Sleep.TargetKind == "StatefulSet" {
			return resolvedWorkload{kind: app.Sleep.TargetKind, namespace: targetNS, name: app.Sleep.TargetName}, nil
		}
	}

	if svcName != "" {
		if svc, err := o.typed.CoreV1().Services(ns).Get(ctx, svcName, metav1.GetOptions{}); err == nil && len(svc.Spec.Selector) > 0 {
			sel := labels.SelectorFromSet(svc.Spec.Selector)
			if deps, err := o.typed.AppsV1().Deployments(ns).List(ctx, metav1.ListOptions{}); err == nil {
				for _, dep := range deps.Items {
					if sel.Matches(labels.Set(dep.Spec.Template.Labels)) {
						return resolvedWorkload{kind: "Deployment", namespace: ns, name: dep.Name}, nil
					}
				}
			}
			if stss, err := o.typed.AppsV1().StatefulSets(ns).List(ctx, metav1.ListOptions{}); err == nil {
				for _, sts := range stss.Items {
					if sel.Matches(labels.Set(sts.Spec.Template.Labels)) {
						return resolvedWorkload{kind: "StatefulSet", namespace: ns, name: sts.Name}, nil
					}
				}
			}
		}

		if _, err := o.typed.AppsV1().Deployments(ns).Get(ctx, svcName, metav1.GetOptions{}); err == nil {
			return resolvedWorkload{kind: "Deployment", namespace: ns, name: svcName}, nil
		}
		if _, err := o.typed.AppsV1().StatefulSets(ns).Get(ctx, svcName, metav1.GetOptions{}); err == nil {
			return resolvedWorkload{kind: "StatefulSet", namespace: ns, name: svcName}, nil
		}
	}

	return resolvedWorkload{}, fmt.Errorf("no Deployment or StatefulSet found for %s", app.Name)
}

func (o *WorkloadOps) isProtected(ns string) bool {
	return slices.Contains(o.protectedNamespaces, ns)
}
