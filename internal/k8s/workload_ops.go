package k8s

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"sort"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes"

	"github.com/aryanmaurya1/kluster/internal/model"
	"github.com/aryanmaurya1/kluster/internal/store"
)

const (
	defaultDiagLogLines = 100
	maxDiagLogLines     = 400
	maxDiagLogBytes     = 64 * 1024
)

// WorkloadOps provides pod diagnostics, live container log streaming, and rolling restarts
// for Kubernetes Deployments and StatefulSets backing discovered kluster apps.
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
	desired   int32
	ready     int32
	selector  *metav1.LabelSelector
}

// GetDiagnostics inspects pods, events, and recent container logs for an app.
func (o *WorkloadOps) GetDiagnostics(ctx context.Context, appID, podName, containerName string, tailLines int64) (model.AppDiagnostics, error) {
	if o.typed == nil {
		return model.AppDiagnostics{}, errors.New("kubernetes client unavailable")
	}
	app, ok := o.store.GetApp(appID)
	if !ok {
		return model.AppDiagnostics{}, fmt.Errorf("app %q not found", appID)
	}
	if app.Source == model.SourceStatic || app.Namespace == "" {
		return model.AppDiagnostics{}, errors.New("diagnostics are only available for Kubernetes workloads")
	}

	if tailLines <= 0 {
		tailLines = defaultDiagLogLines
	}
	if tailLines > maxDiagLogLines {
		tailLines = maxDiagLogLines
	}

	wl, pods, err := o.resolveWorkloadAndPods(ctx, app)
	if err != nil {
		return model.AppDiagnostics{}, err
	}

	diag := model.AppDiagnostics{
		AppID:           app.ID,
		TargetKind:      wl.kind,
		TargetNamespace: wl.namespace,
		TargetName:      wl.name,
		DesiredReplicas: wl.desired,
		ReadyReplicas:   wl.ready,
		CanRestart:      o.allowMutations && wl.kind != "" && !o.isProtected(wl.namespace),
		Pods:            make([]model.PodDiagnostic, 0, len(pods)),
		Events:          []model.EventDiagnostic{},
		LogLines:        []string{},
	}

	var chosenPod *corev1.Pod
	for i := range pods {
		p := &pods[i]
		diag.Pods = append(diag.Pods, toPodDiagnostic(p))
		if podName != "" && p.Name == podName {
			chosenPod = p
		}
	}
	if chosenPod == nil && len(pods) > 0 {
		chosenPod = &pods[0]
	}

	if chosenPod != nil {
		diag.SelectedPod = chosenPod.Name
		diag.SelectedCont = pickContainer(chosenPod, containerName)

		// Fetch recent events for the pod and its parent workload (best-effort).
		diag.Events = o.fetchEvents(ctx, wl.namespace, chosenPod.Name, wl.name)

		if diag.SelectedCont != "" {
			lines, logErr := o.fetchLogs(ctx, wl.namespace, chosenPod.Name, diag.SelectedCont, tailLines)
			if logErr != nil {
				diag.LogError = logErr.Error()
			} else {
				diag.LogLines = lines
			}
		}
	} else if wl.name != "" {
		diag.Events = o.fetchEvents(ctx, wl.namespace, "", wl.name)
	}

	return diag, nil
}

// StreamLogs follows live container logs for a pod belonging to appID until ctx is cancelled.
func (o *WorkloadOps) StreamLogs(ctx context.Context, appID, podName, containerName string, tailLines int64, onLine func(string) error) error {
	if o.typed == nil {
		return errors.New("kubernetes client unavailable")
	}
	app, ok := o.store.GetApp(appID)
	if !ok {
		return fmt.Errorf("app %q not found", appID)
	}
	if app.Source == model.SourceStatic || app.Namespace == "" {
		return errors.New("logs are only available for Kubernetes workloads")
	}

	wl, pods, err := o.resolveWorkloadAndPods(ctx, app)
	if err != nil {
		return err
	}
	if len(pods) == 0 {
		return errors.New("no running pods found for this app")
	}

	var chosen *corev1.Pod
	if podName != "" {
		for i := range pods {
			if pods[i].Name == podName {
				chosen = &pods[i]
				break
			}
		}
		if chosen == nil {
			return fmt.Errorf("pod %q does not belong to app %q", podName, appID)
		}
	} else {
		chosen = &pods[0]
	}

	ctr := pickContainer(chosen, containerName)
	if tailLines <= 0 {
		tailLines = 60
	}
	if tailLines > maxDiagLogLines {
		tailLines = maxDiagLogLines
	}

	opts := &corev1.PodLogOptions{
		Container: ctr,
		TailLines: &tailLines,
		Follow:    true,
	}
	stream, err := o.typed.CoreV1().Pods(wl.namespace).GetLogs(chosen.Name, opts).Stream(ctx)
	if err != nil {
		return err
	}
	defer stream.Close()

	scanner := bufio.NewScanner(stream)
	scanner.Buffer(make([]byte, 0, 16*1024), 256*1024)
	for scanner.Scan() {
		if ctx.Err() != nil {
			return nil
		}
		if err := onLine(scanner.Text()); err != nil {
			return err
		}
	}
	return scanner.Err()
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

	wl, _, err := o.resolveWorkloadAndPods(ctx, app)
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

func (o *WorkloadOps) resolveWorkloadAndPods(ctx context.Context, app model.App) (resolvedWorkload, []corev1.Pod, error) {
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

	wl := resolvedWorkload{namespace: ns}

	// Prefer explicit sleep target if already resolved on App.
	if app.Sleep != nil && app.Sleep.TargetKind != "" && app.Sleep.TargetName != "" {
		if app.Sleep.TargetNamespace != "" {
			wl.namespace = app.Sleep.TargetNamespace
		}
		if loaded, err := o.loadWorkloadByKind(ctx, app.Sleep.TargetKind, wl.namespace, app.Sleep.TargetName); err == nil {
			wl = loaded
		}
	}

	// Resolve via Service selector against Deployments/StatefulSets.
	var svcSelector map[string]string
	if svcName != "" {
		if svc, err := o.typed.CoreV1().Services(ns).Get(ctx, svcName, metav1.GetOptions{}); err == nil && len(svc.Spec.Selector) > 0 {
			svcSelector = svc.Spec.Selector
		}
	}

	if wl.kind == "" && len(svcSelector) > 0 {
		sel := labels.SelectorFromSet(svcSelector)
		if deps, err := o.typed.AppsV1().Deployments(ns).List(ctx, metav1.ListOptions{}); err == nil {
			for _, dep := range deps.Items {
				if sel.Matches(labels.Set(dep.Spec.Template.Labels)) {
					desired := int32(1)
					if dep.Spec.Replicas != nil {
						desired = *dep.Spec.Replicas
					}
					wl = resolvedWorkload{
						kind:      "Deployment",
						namespace: ns,
						name:      dep.Name,
						desired:   desired,
						ready:     dep.Status.ReadyReplicas,
						selector:  dep.Spec.Selector,
					}
					break
				}
			}
		}
		if wl.kind == "" {
			if stss, err := o.typed.AppsV1().StatefulSets(ns).List(ctx, metav1.ListOptions{}); err == nil {
				for _, sts := range stss.Items {
					if sel.Matches(labels.Set(sts.Spec.Template.Labels)) {
						desired := int32(1)
						if sts.Spec.Replicas != nil {
							desired = *sts.Spec.Replicas
						}
						wl = resolvedWorkload{
							kind:      "StatefulSet",
							namespace: ns,
							name:      sts.Name,
							desired:   desired,
							ready:     sts.Status.ReadyReplicas,
							selector:  sts.Spec.Selector,
						}
						break
					}
				}
			}
		}
	}

	// Fallback: same-name Deployment or StatefulSet.
	if wl.kind == "" && svcName != "" {
		if loaded, err := o.loadWorkloadByKind(ctx, "Deployment", ns, svcName); err == nil {
			wl = loaded
		} else if loaded, err := o.loadWorkloadByKind(ctx, "StatefulSet", ns, svcName); err == nil {
			wl = loaded
		}
	}

	var selStr string
	if wl.selector != nil {
		selStr = metav1.FormatLabelSelector(wl.selector)
	} else if len(svcSelector) > 0 {
		selStr = labels.SelectorFromSet(svcSelector).String()
	}

	var pods []corev1.Pod
	if selStr != "" && selStr != "<none>" {
		if list, err := o.typed.CoreV1().Pods(wl.namespace).List(ctx, metav1.ListOptions{LabelSelector: selStr}); err == nil {
			pods = list.Items
		}
	}

	// Sort newest / non-terminating pods first.
	sort.Slice(pods, func(i, j int) bool {
		iDel := pods[i].DeletionTimestamp != nil
		jDel := pods[j].DeletionTimestamp != nil
		if iDel != jDel {
			return !iDel
		}
		return pods[i].CreationTimestamp.After(pods[j].CreationTimestamp.Time)
	})

	return wl, pods, nil
}

func (o *WorkloadOps) loadWorkloadByKind(ctx context.Context, kind, ns, name string) (resolvedWorkload, error) {
	switch kind {
	case "Deployment":
		dep, err := o.typed.AppsV1().Deployments(ns).Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			return resolvedWorkload{}, err
		}
		desired := int32(1)
		if dep.Spec.Replicas != nil {
			desired = *dep.Spec.Replicas
		}
		return resolvedWorkload{
			kind:      "Deployment",
			namespace: ns,
			name:      dep.Name,
			desired:   desired,
			ready:     dep.Status.ReadyReplicas,
			selector:  dep.Spec.Selector,
		}, nil
	case "StatefulSet":
		sts, err := o.typed.AppsV1().StatefulSets(ns).Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			return resolvedWorkload{}, err
		}
		desired := int32(1)
		if sts.Spec.Replicas != nil {
			desired = *sts.Spec.Replicas
		}
		return resolvedWorkload{
			kind:      "StatefulSet",
			namespace: ns,
			name:      sts.Name,
			desired:   desired,
			ready:     sts.Status.ReadyReplicas,
			selector:  sts.Spec.Selector,
		}, nil
	default:
		return resolvedWorkload{}, fmt.Errorf("unsupported kind %q", kind)
	}
}

func (o *WorkloadOps) fetchEvents(ctx context.Context, ns, podName, workloadName string) []model.EventDiagnostic {
	evList, err := o.typed.CoreV1().Events(ns).List(ctx, metav1.ListOptions{})
	if err != nil || len(evList.Items) == 0 {
		return []model.EventDiagnostic{}
	}

	var matched []corev1.Event
	for _, ev := range evList.Items {
		objName := ev.InvolvedObject.Name
		if (podName != "" && objName == podName) || (workloadName != "" && (objName == workloadName || strings.HasPrefix(objName, workloadName+"-"))) {
			matched = append(matched, ev)
		}
	}

	sort.Slice(matched, func(i, j int) bool {
		return diagEventTime(matched[i]).After(diagEventTime(matched[j]))
	})
	if len(matched) > 20 {
		matched = matched[:20]
	}

	out := make([]model.EventDiagnostic, 0, len(matched))
	for _, ev := range matched {
		t := diagEventTime(ev).UTC()
		cnt := ev.Count
		if cnt <= 0 {
			cnt = 1
		}
		out = append(out, model.EventDiagnostic{
			Type:     ev.Type,
			Reason:   ev.Reason,
			Message:  strings.TrimSpace(ev.Message),
			Count:    cnt,
			LastSeen: &t,
		})
	}
	return out
}

func (o *WorkloadOps) fetchLogs(ctx context.Context, ns, podName, container string, tailLines int64) ([]string, error) {
	req := o.typed.CoreV1().Pods(ns).GetLogs(podName, &corev1.PodLogOptions{
		Container: container,
		TailLines: &tailLines,
	})
	stream, err := req.Stream(ctx)
	if err != nil {
		return nil, err
	}
	defer stream.Close()

	var lines []string
	scanner := bufio.NewScanner(io.LimitReader(stream, maxDiagLogBytes))
	scanner.Buffer(make([]byte, 0, 16*1024), 128*1024)
	for scanner.Scan() {
		lines = append(lines, scanner.Text())
	}
	return lines, scanner.Err()
}

func (o *WorkloadOps) isProtected(ns string) bool {
	return slices.Contains(o.protectedNamespaces, ns)
}

func toPodDiagnostic(pod *corev1.Pod) model.PodDiagnostic {
	pd := model.PodDiagnostic{
		Name:       pod.Name,
		Phase:      string(pod.Status.Phase),
		NodeName:   pod.Spec.NodeName,
		Containers: make([]string, 0, len(pod.Spec.Containers)),
	}
	if pod.Status.StartTime != nil {
		t := pod.Status.StartTime.Time.UTC()
		pd.StartedAt = &t
	}
	for _, c := range pod.Spec.Containers {
		pd.Containers = append(pd.Containers, c.Name)
	}
	for _, cond := range pod.Status.Conditions {
		if cond.Type == corev1.PodReady && cond.Status == corev1.ConditionTrue {
			pd.Ready = true
			break
		}
	}
	for _, cs := range pod.Status.ContainerStatuses {
		pd.Restarts += cs.RestartCount
		if cs.State.Waiting != nil && cs.State.Waiting.Reason != "" && pd.WaitingReason == "" {
			pd.WaitingReason = cs.State.Waiting.Reason
		}
		if cs.LastTerminationState.Terminated != nil && cs.LastTerminationState.Terminated.Reason != "" && pd.LastTerminatedReason == "" {
			pd.LastTerminatedReason = cs.LastTerminationState.Terminated.Reason
		}
	}
	return pd
}

func pickContainer(pod *corev1.Pod, requested string) string {
	if requested != "" {
		for _, c := range pod.Spec.Containers {
			if c.Name == requested {
				return c.Name
			}
		}
	}
	if len(pod.Spec.Containers) > 0 {
		return pod.Spec.Containers[0].Name
	}
	return ""
}

func diagEventTime(ev corev1.Event) time.Time {
	if !ev.LastTimestamp.IsZero() {
		return ev.LastTimestamp.Time
	}
	if !ev.EventTime.IsZero() {
		return ev.EventTime.Time
	}
	return ev.CreationTimestamp.Time
}
