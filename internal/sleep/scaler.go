package sleep

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	autoscalingv1 "k8s.io/api/autoscaling/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes"

	"github.com/aryanmaurya1/kluster/internal/model"
)

const (
	AnnotationSleepReplicas = "kluster.io/sleep-replicas"
	defaultEstimatedMemMB   = 256
	maxLogBytes             = 16 * 1024
)

// WorkloadTarget identifies the concrete Kubernetes workload controlled for sleep/wake.
type WorkloadTarget struct {
	Kind      string // "Deployment", "StatefulSet"
	Namespace string
	Name      string
}

// String returns a human-readable identifier like "Deployment/ctnr/brave".
func (t WorkloadTarget) String() string {
	if t.Kind == "" || t.Name == "" {
		return ""
	}
	return t.Kind + "/" + t.Namespace + "/" + t.Name
}

// WorkloadState represents the live Kubernetes state of a sleep-managed workload.
type WorkloadState struct {
	DesiredReplicas int32
	ReadyReplicas   int32
	RestoreReplicas int32
	EstimatedMemMB  int64
	PodName         string
	PodPhase        string
	WakePhase       string
	Events          []string
}

// Scaler abstracts Kubernetes workload resolution, inspection, scaling, and log tailing.
type Scaler interface {
	ResolveTarget(ctx context.Context, app model.App) (WorkloadTarget, error)
	Inspect(ctx context.Context, target WorkloadTarget) (WorkloadState, error)
	ScaleUp(ctx context.Context, target WorkloadTarget, replicas int32) error
	ScaleDown(ctx context.Context, target WorkloadTarget) (int32, error)
	FetchRecentLogs(ctx context.Context, target WorkloadTarget, podName string, tailLines int64) ([]string, error)
	SetIdleAnnotation(ctx context.Context, app model.App, idleValue string) error
}

// K8sScaler implements Scaler against Kubernetes Deployments and StatefulSets (never VMs).
type K8sScaler struct {
	typed kubernetes.Interface
}

// NewK8sScaler creates a K8sScaler using kluster's typed Kubernetes client.
func NewK8sScaler(typed kubernetes.Interface) *K8sScaler {
	return &K8sScaler{
		typed: typed,
	}
}

// ParseTargetAnnotation parses kluster.io/sleep-target values such as:
// "deployment/brave", "deploy/ctnr/brave", "sts/app".
func ParseTargetAnnotation(raw, defaultNamespace string) (WorkloadTarget, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return WorkloadTarget{}, errors.New("empty sleep target")
	}
	parts := strings.Split(trimmed, "/")
	if len(parts) != 2 && len(parts) != 3 {
		return WorkloadTarget{}, fmt.Errorf("invalid kluster.io/sleep-target %q: expected kind/[namespace/]name", raw)
	}

	var kind string
	switch strings.ToLower(strings.TrimSpace(parts[0])) {
	case "deploy", "deployment", "deployments":
		kind = "Deployment"
	case "sts", "statefulset", "statefulsets":
		kind = "StatefulSet"
	default:
		return WorkloadTarget{}, fmt.Errorf("unsupported sleep target kind %q (only Deployment and StatefulSet are supported)", parts[0])
	}

	ns := strings.TrimSpace(defaultNamespace)
	var name string
	if len(parts) == 2 {
		name = strings.TrimSpace(parts[1])
	} else {
		ns = strings.TrimSpace(parts[1])
		name = strings.TrimSpace(parts[2])
	}
	if ns == "" || name == "" {
		return WorkloadTarget{}, fmt.Errorf("incomplete sleep target %q", raw)
	}
	return WorkloadTarget{Kind: kind, Namespace: ns, Name: name}, nil
}

// ResolveTarget determines the Deployment, StatefulSet, or KubeVirt VirtualMachine backing an App.
func (s *K8sScaler) ResolveTarget(ctx context.Context, app model.App) (WorkloadTarget, error) {
	if rawTarget := strings.TrimSpace(app.Annotations["kluster.io/sleep-target"]); rawTarget != "" {
		return ParseTargetAnnotation(rawTarget, app.Namespace)
	}

	ns, svcName := parseAppServiceRef(app)
	if ns == "" || svcName == "" {
		return WorkloadTarget{}, fmt.Errorf("cannot resolve workload target for app %s: missing namespace/service", app.ID)
	}
	if s.typed == nil {
		return WorkloadTarget{}, errors.New("kubernetes typed client unavailable")
	}

	// 1. Try matching Service.Spec.Selector against Deployments and StatefulSets in the same namespace.
	if svc, err := s.typed.CoreV1().Services(ns).Get(ctx, svcName, metav1.GetOptions{}); err == nil && len(svc.Spec.Selector) > 0 {
		sel := labels.SelectorFromSet(svc.Spec.Selector)

		if deps, err := s.typed.AppsV1().Deployments(ns).List(ctx, metav1.ListOptions{}); err == nil {
			for _, dep := range deps.Items {
				if sel.Matches(labels.Set(dep.Spec.Template.Labels)) {
					return WorkloadTarget{Kind: "Deployment", Namespace: ns, Name: dep.Name}, nil
				}
			}
		}

		if stss, err := s.typed.AppsV1().StatefulSets(ns).List(ctx, metav1.ListOptions{}); err == nil {
			for _, sts := range stss.Items {
				if sel.Matches(labels.Set(sts.Spec.Template.Labels)) {
					return WorkloadTarget{Kind: "StatefulSet", Namespace: ns, Name: sts.Name}, nil
				}
			}
		}
	}

	// 2. Fallback: look for a Deployment or StatefulSet with the same name as the Service.
	if _, err := s.typed.AppsV1().Deployments(ns).Get(ctx, svcName, metav1.GetOptions{}); err == nil {
		return WorkloadTarget{Kind: "Deployment", Namespace: ns, Name: svcName}, nil
	}
	if _, err := s.typed.AppsV1().StatefulSets(ns).Get(ctx, svcName, metav1.GetOptions{}); err == nil {
		return WorkloadTarget{Kind: "StatefulSet", Namespace: ns, Name: svcName}, nil
	}

	return WorkloadTarget{}, fmt.Errorf("no Deployment or StatefulSet found for service %s/%s", ns, svcName)
}

// Inspect returns the current replica/readiness state, estimated memory, and pod startup progress.
func (s *K8sScaler) Inspect(ctx context.Context, target WorkloadTarget) (WorkloadState, error) {
	switch target.Kind {
	case "Deployment":
		return s.inspectDeployment(ctx, target)
	case "StatefulSet":
		return s.inspectStatefulSet(ctx, target)
	default:
		return WorkloadState{}, fmt.Errorf("unsupported workload kind %q", target.Kind)
	}
}

func (s *K8sScaler) inspectDeployment(ctx context.Context, target WorkloadTarget) (WorkloadState, error) {
	dep, err := s.typed.AppsV1().Deployments(target.Namespace).Get(ctx, target.Name, metav1.GetOptions{})
	if err != nil {
		return WorkloadState{}, err
	}

	desired := int32(1)
	if dep.Spec.Replicas != nil {
		desired = *dep.Spec.Replicas
	}

	state := WorkloadState{
		DesiredReplicas: desired,
		ReadyReplicas:   dep.Status.ReadyReplicas,
		RestoreReplicas: parseRestoreReplicas(dep.Annotations, desired),
		EstimatedMemMB:  estimatePodSpecMemoryMB(dep.Spec.Template.Spec),
	}

	if desired > 0 && state.ReadyReplicas < desired {
		s.enrichPodProgress(ctx, target.Namespace, dep.Spec.Selector, &state)
	} else if desired == 0 {
		state.WakePhase = "Sleeping"
	} else {
		state.WakePhase = "Ready"
	}
	return state, nil
}

func (s *K8sScaler) inspectStatefulSet(ctx context.Context, target WorkloadTarget) (WorkloadState, error) {
	sts, err := s.typed.AppsV1().StatefulSets(target.Namespace).Get(ctx, target.Name, metav1.GetOptions{})
	if err != nil {
		return WorkloadState{}, err
	}

	desired := int32(1)
	if sts.Spec.Replicas != nil {
		desired = *sts.Spec.Replicas
	}

	state := WorkloadState{
		DesiredReplicas: desired,
		ReadyReplicas:   sts.Status.ReadyReplicas,
		RestoreReplicas: parseRestoreReplicas(sts.Annotations, desired),
		EstimatedMemMB:  estimatePodSpecMemoryMB(sts.Spec.Template.Spec),
	}

	if desired > 0 && state.ReadyReplicas < desired {
		s.enrichPodProgress(ctx, target.Namespace, sts.Spec.Selector, &state)
	} else if desired == 0 {
		state.WakePhase = "Sleeping"
	} else {
		state.WakePhase = "Ready"
	}
	return state, nil
}

func (s *K8sScaler) enrichPodProgress(ctx context.Context, namespace string, selector *metav1.LabelSelector, state *WorkloadState) {
	if s.typed == nil || selector == nil {
		if state.WakePhase == "" {
			state.WakePhase = "Starting workload"
		}
		return
	}
	selStr := metav1.FormatLabelSelector(selector)
	if selStr == "" || selStr == "<none>" {
		return
	}

	pods, err := s.typed.CoreV1().Pods(namespace).List(ctx, metav1.ListOptions{
		LabelSelector: selStr,
	})
	if err != nil || len(pods.Items) == 0 {
		if state.WakePhase == "" {
			state.WakePhase = "Creating pod"
		}
		return
	}

	// Pick newest non-terminating pod.
	sort.Slice(pods.Items, func(i, j int) bool {
		return pods.Items[i].CreationTimestamp.After(pods.Items[j].CreationTimestamp.Time)
	})
	pod := pods.Items[0]
	for _, p := range pods.Items {
		if p.DeletionTimestamp == nil {
			pod = p
			break
		}
	}

	state.PodName = pod.Name
	state.PodPhase = string(pod.Status.Phase)
	state.WakePhase = summarizePodWakePhase(&pod)

	// Fetch recent events for the pod (best-effort; ignored if RBAC omits events).
	if evList, err := s.typed.CoreV1().Events(namespace).List(ctx, metav1.ListOptions{
		FieldSelector: "involvedObject.name=" + pod.Name,
	}); err == nil && len(evList.Items) > 0 {
		items := evList.Items
		sort.Slice(items, func(i, j int) bool {
			return eventTime(items[i]).Before(eventTime(items[j]))
		})
		start := 0
		if len(items) > 8 {
			start = len(items) - 8
		}
		for _, ev := range items[start:] {
			msg := strings.TrimSpace(ev.Message)
			if msg == "" {
				continue
			}
			line := fmt.Sprintf("[%s] %s", ev.Reason, msg)
			if !slices.Contains(state.Events, line) {
				state.Events = append(state.Events, line)
			}
		}
	}
}

// ScaleUp scales a Deployment/StatefulSet to the target replica count.
func (s *K8sScaler) ScaleUp(ctx context.Context, target WorkloadTarget, replicas int32) error {
	if replicas <= 0 {
		replicas = 1
	}

	switch target.Kind {
	case "Deployment":
		scale := &autoscalingv1.Scale{
			ObjectMeta: metav1.ObjectMeta{Name: target.Name, Namespace: target.Namespace},
			Spec:       autoscalingv1.ScaleSpec{Replicas: replicas},
		}
		_, err := s.typed.AppsV1().Deployments(target.Namespace).UpdateScale(ctx, target.Name, scale, metav1.UpdateOptions{})
		return err

	case "StatefulSet":
		scale := &autoscalingv1.Scale{
			ObjectMeta: metav1.ObjectMeta{Name: target.Name, Namespace: target.Namespace},
			Spec:       autoscalingv1.ScaleSpec{Replicas: replicas},
		}
		_, err := s.typed.AppsV1().StatefulSets(target.Namespace).UpdateScale(ctx, target.Name, scale, metav1.UpdateOptions{})
		return err

	default:
		return fmt.Errorf("unsupported workload kind %q", target.Kind)
	}
}

// ScaleDown remembers the previous replica count (best-effort) and scales a workload to 0.
func (s *K8sScaler) ScaleDown(ctx context.Context, target WorkloadTarget) (int32, error) {
	switch target.Kind {
	case "Deployment":
		dep, err := s.typed.AppsV1().Deployments(target.Namespace).Get(ctx, target.Name, metav1.GetOptions{})
		if err != nil {
			return 0, err
		}
		prev := int32(1)
		if dep.Spec.Replicas != nil && *dep.Spec.Replicas > 0 {
			prev = *dep.Spec.Replicas
		}
		s.saveRestoreAnnotation(ctx, target, prev)
		scale := &autoscalingv1.Scale{
			ObjectMeta: metav1.ObjectMeta{Name: target.Name, Namespace: target.Namespace},
			Spec:       autoscalingv1.ScaleSpec{Replicas: 0},
		}
		_, err = s.typed.AppsV1().Deployments(target.Namespace).UpdateScale(ctx, target.Name, scale, metav1.UpdateOptions{})
		return prev, err

	case "StatefulSet":
		sts, err := s.typed.AppsV1().StatefulSets(target.Namespace).Get(ctx, target.Name, metav1.GetOptions{})
		if err != nil {
			return 0, err
		}
		prev := int32(1)
		if sts.Spec.Replicas != nil && *sts.Spec.Replicas > 0 {
			prev = *sts.Spec.Replicas
		}
		s.saveRestoreAnnotation(ctx, target, prev)
		scale := &autoscalingv1.Scale{
			ObjectMeta: metav1.ObjectMeta{Name: target.Name, Namespace: target.Namespace},
			Spec:       autoscalingv1.ScaleSpec{Replicas: 0},
		}
		_, err = s.typed.AppsV1().StatefulSets(target.Namespace).UpdateScale(ctx, target.Name, scale, metav1.UpdateOptions{})
		return prev, err

	default:
		return 0, fmt.Errorf("unsupported workload kind %q", target.Kind)
	}
}

func (s *K8sScaler) saveRestoreAnnotation(ctx context.Context, target WorkloadTarget, replicas int32) {
	if replicas <= 0 || s.typed == nil {
		return
	}
	patchBytes, err := json.Marshal(map[string]any{
		"metadata": map[string]any{
			"annotations": map[string]string{
				AnnotationSleepReplicas: strconv.Itoa(int(replicas)),
			},
		},
	})
	if err != nil {
		return
	}
	switch target.Kind {
	case "Deployment":
		_, _ = s.typed.AppsV1().Deployments(target.Namespace).Patch(ctx, target.Name, types.MergePatchType, patchBytes, metav1.PatchOptions{})
	case "StatefulSet":
		_, _ = s.typed.AppsV1().StatefulSets(target.Namespace).Patch(ctx, target.Name, types.MergePatchType, patchBytes, metav1.PatchOptions{})
	}
}

// FetchRecentLogs tails the last N lines from a waking pod's main container (best-effort).
func (s *K8sScaler) FetchRecentLogs(ctx context.Context, target WorkloadTarget, podName string, tailLines int64) ([]string, error) {
	if s.typed == nil || podName == "" || target.Namespace == "" {
		return nil, nil
	}
	if tailLines <= 0 {
		tailLines = 25
	}
	req := s.typed.CoreV1().Pods(target.Namespace).GetLogs(podName, &corev1.PodLogOptions{
		TailLines: &tailLines,
	})
	stream, err := req.Stream(ctx)
	if err != nil {
		return nil, err
	}
	defer stream.Close()

	var lines []string
	scanner := bufio.NewScanner(io.LimitReader(stream, maxLogBytes))
	for scanner.Scan() {
		lines = append(lines, scanner.Text())
	}
	return lines, nil
}

// SetIdleAnnotation persists kluster.io/sleep-idle on the app's backing Service (or Ingress fallback).
func (s *K8sScaler) SetIdleAnnotation(ctx context.Context, app model.App, idleValue string) error {
	if s.typed == nil {
		return errors.New("kubernetes client unavailable")
	}
	patchBytes, err := json.Marshal(map[string]any{
		"metadata": map[string]any{
			"annotations": map[string]string{
				"kluster.io/sleep-idle": idleValue,
			},
		},
	})
	if err != nil {
		return err
	}

	if ns, svcName := parseAppServiceRef(app); ns != "" && svcName != "" {
		if _, err := s.typed.CoreV1().Services(ns).Patch(ctx, svcName, types.MergePatchType, patchBytes, metav1.PatchOptions{}); err == nil {
			return nil
		}
	}
	if app.Source == model.SourceIngress && app.Namespace != "" && app.ResourceName != "" {
		_, err := s.typed.NetworkingV1().Ingresses(app.Namespace).Patch(ctx, app.ResourceName, types.MergePatchType, patchBytes, metav1.PatchOptions{})
		return err
	}
	return fmt.Errorf("cannot persist idle timeout for %s", app.ID)
}

func parseAppServiceRef(app model.App) (string, string) {
	if app.ServiceKey != "" {
		if ns, name, ok := strings.Cut(app.ServiceKey, "/"); ok && ns != "" && name != "" {
			return ns, name
		}
	}
	if app.Namespace != "" && app.TargetService != "" {
		svcName, _, _ := strings.Cut(app.TargetService, ":")
		if svcName != "" {
			return app.Namespace, svcName
		}
	}
	return app.Namespace, app.ResourceName
}

func parseRestoreReplicas(anns map[string]string, currentDesired int32) int32 {
	if raw := strings.TrimSpace(anns[AnnotationSleepReplicas]); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			return int32(n)
		}
	}
	if currentDesired > 0 {
		return currentDesired
	}
	return 1
}

func summarizePodWakePhase(pod *corev1.Pod) string {
	for _, cs := range pod.Status.InitContainerStatuses {
		if cs.State.Waiting != nil && cs.State.Waiting.Reason != "" {
			return "Init: " + cs.State.Waiting.Reason
		}
		if cs.State.Running != nil {
			return "Running init container"
		}
	}
	for _, cs := range pod.Status.ContainerStatuses {
		if cs.State.Waiting != nil && cs.State.Waiting.Reason != "" {
			switch cs.State.Waiting.Reason {
			case "ContainerCreating":
				return "Creating container"
			case "PodInitializing":
				return "Initializing pod"
			default:
				return cs.State.Waiting.Reason
			}
		}
		if cs.State.Running != nil && !cs.Ready {
			return "Waiting for readiness probe"
		}
	}
	switch pod.Status.Phase {
	case corev1.PodPending:
		return "Scheduling pod"
	case corev1.PodRunning:
		return "Starting application"
	default:
		return string(pod.Status.Phase)
	}
}

func estimatePodSpecMemoryMB(spec corev1.PodSpec) int64 {
	var totalBytes int64
	for _, c := range spec.Containers {
		if q, ok := c.Resources.Requests[corev1.ResourceMemory]; ok && q.Value() > 0 {
			totalBytes += q.Value()
			continue
		}
		if q, ok := c.Resources.Limits[corev1.ResourceMemory]; ok && q.Value() > 0 {
			totalBytes += q.Value()
		}
	}
	if totalBytes <= 0 {
		return defaultEstimatedMemMB
	}
	mb := totalBytes / (1024 * 1024)
	if mb < 1 {
		return 1
	}
	return mb
}

func eventTime(ev corev1.Event) time.Time {
	if !ev.LastTimestamp.IsZero() {
		return ev.LastTimestamp.Time
	}
	if !ev.EventTime.IsZero() {
		return ev.EventTime.Time
	}
	return ev.CreationTimestamp.Time
}

// Keep unused appsv1 reference clean when needed.
var _ = (*appsv1.Deployment)(nil)
