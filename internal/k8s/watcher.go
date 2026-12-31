package k8s

import (
	"context"
	"log"
	"sync/atomic"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic/dynamicinformer"
	"k8s.io/client-go/informers"
	"k8s.io/client-go/tools/cache"

	"github.com/aryanmaurya1/kluster/internal/config"
	"github.com/aryanmaurya1/kluster/internal/model"
	"github.com/aryanmaurya1/kluster/internal/store"
)

var httpRouteGVR = schema.GroupVersionResource{
	Group:    "gateway.networking.k8s.io",
	Version:  "v1",
	Resource: "httproutes",
}

// Watcher runs Kubernetes SharedIndexInformers and synchronizes discovered apps into the Store.
type Watcher struct {
	clients *Clients
	cfg     config.Config
	store   *store.Store
	ready   atomic.Bool
}

// NewWatcher creates a new Kubernetes resource Watcher.
func NewWatcher(clients *Clients, cfg config.Config, st *store.Store) *Watcher {
	return &Watcher{
		clients: clients,
		cfg:     cfg,
		store:   st,
	}
}

// Ready reports whether initial Kubernetes informer caches have synced.
func (w *Watcher) Ready() bool {
	return w.ready.Load()
}

// Run starts configured informers, waits for initial cache sync, and blocks until ctx is cancelled.
func (w *Watcher) Run(ctx context.Context) error {
	var syncFuncs []cache.InformerSynced

	var typedFactory informers.SharedInformerFactory
	watchServices := w.cfg.DiscoveryMode.Service || w.cfg.Sleep.Enabled
	if w.cfg.DiscoveryMode.Ingress || watchServices {
		typedFactory = informers.NewSharedInformerFactory(w.clients.Typed, 0)
	}

	if w.cfg.DiscoveryMode.Ingress {
		ingInformer := typedFactory.Networking().V1().Ingresses().Informer()
		if _, err := ingInformer.AddEventHandler(cache.ResourceEventHandlerFuncs{
			AddFunc:    func(obj any) { w.handleIngress(obj) },
			UpdateFunc: func(_, newObj any) { w.handleIngress(newObj) },
			DeleteFunc: func(obj any) { w.handleIngressDelete(obj) },
		}); err != nil {
			return err
		}
		syncFuncs = append(syncFuncs, ingInformer.HasSynced)
	}

	if watchServices {
		svcInformer := typedFactory.Core().V1().Services().Informer()
		if _, err := svcInformer.AddEventHandler(cache.ResourceEventHandlerFuncs{
			AddFunc:    func(obj any) { w.handleService(obj) },
			UpdateFunc: func(_, newObj any) { w.handleService(newObj) },
			DeleteFunc: func(obj any) { w.handleServiceDelete(obj) },
		}); err != nil {
			return err
		}
		syncFuncs = append(syncFuncs, svcInformer.HasSynced)
	}

	// Best-effort watch of Deployments & StatefulSets to detect user scaled-to-zero workloads.
	// Skipped cleanly if RBAC omits apps/deployments read permission.
	if typedFactory != nil {
		if _, err := w.clients.Typed.AppsV1().Deployments("").List(ctx, metav1.ListOptions{Limit: 1}); err == nil {
			depInformer := typedFactory.Apps().V1().Deployments().Informer()
			if _, err := depInformer.AddEventHandler(cache.ResourceEventHandlerFuncs{
				AddFunc:    func(obj any) { w.handleDeployment(obj) },
				UpdateFunc: func(_, newObj any) { w.handleDeployment(newObj) },
				DeleteFunc: func(obj any) { w.handleDeploymentDelete(obj) },
			}); err != nil {
				return err
			}
			syncFuncs = append(syncFuncs, depInformer.HasSynced)
		} else {
			log.Printf("info: skipping deployment replica watch (%v)", err)
		}

		if _, err := w.clients.Typed.AppsV1().StatefulSets("").List(ctx, metav1.ListOptions{Limit: 1}); err == nil {
			stsInformer := typedFactory.Apps().V1().StatefulSets().Informer()
			if _, err := stsInformer.AddEventHandler(cache.ResourceEventHandlerFuncs{
				AddFunc:    func(obj any) { w.handleStatefulSet(obj) },
				UpdateFunc: func(_, newObj any) { w.handleStatefulSet(newObj) },
				DeleteFunc: func(obj any) { w.handleStatefulSetDelete(obj) },
			}); err != nil {
				return err
			}
			syncFuncs = append(syncFuncs, stsInformer.HasSynced)
		}
	}

	var dynFactory dynamicinformer.DynamicSharedInformerFactory
	if w.cfg.DiscoveryMode.HTTPRoute && w.clients.Dynamic != nil {
		dynFactory = dynamicinformer.NewDynamicSharedInformerFactory(w.clients.Dynamic, 0)
		routeInformer := dynFactory.ForResource(httpRouteGVR).Informer()
		if _, err := routeInformer.AddEventHandler(cache.ResourceEventHandlerFuncs{
			AddFunc:    func(obj any) { w.handleHTTPRoute(obj) },
			UpdateFunc: func(_, newObj any) { w.handleHTTPRoute(newObj) },
			DeleteFunc: func(obj any) { w.handleHTTPRouteDelete(obj) },
		}); err != nil {
			return err
		}
		syncFuncs = append(syncFuncs, routeInformer.HasSynced)
	}

	if typedFactory != nil {
		typedFactory.Start(ctx.Done())
	}
	if dynFactory != nil {
		dynFactory.Start(ctx.Done())
	}

	if len(syncFuncs) > 0 {
		if !cache.WaitForCacheSync(ctx.Done(), syncFuncs...) {
			return ctx.Err()
		}
	}

	// Best-effort node count lookup (strictly optional; silently ignored if RBAC omits nodes).
	if nodes, err := w.clients.Typed.CoreV1().Nodes().List(ctx, metav1.ListOptions{}); err == nil {
		w.store.SetNodeCount(len(nodes.Items))
	}

	w.ready.Store(true)
	log.Printf("kubernetes informers synced")

	<-ctx.Done()
	if typedFactory != nil {
		typedFactory.Shutdown()
	}
	if dynFactory != nil {
		dynFactory.Shutdown()
	}
	return nil
}

func (w *Watcher) handleIngress(obj any) {
	ing, ok := obj.(*networkingv1.Ingress)
	if !ok {
		return
	}
	resourceKey := "ingress/" + ing.Namespace + "/" + ing.Name
	apps := MapIngress(ing, w.cfg)
	if len(apps) > 0 {
		w.store.ReplaceResourceApps(resourceKey, apps)
	} else {
		w.store.DeleteResourceApps(resourceKey)
	}
}

func (w *Watcher) handleIngressDelete(obj any) {
	ing, ok := unwrapObject[*networkingv1.Ingress](obj)
	if !ok {
		return
	}
	w.store.DeleteResourceApps("ingress/" + ing.Namespace + "/" + ing.Name)
}

func (w *Watcher) handleService(obj any) {
	svc, ok := obj.(*corev1.Service)
	if !ok {
		return
	}
	serviceKey := svc.Namespace + "/" + svc.Name
	w.store.SetServiceAnnotations(serviceKey, extractKlusterAnnotations(svc.Annotations))
	w.store.SetServiceSelector(serviceKey, svc.Spec.Selector)

	if !w.cfg.DiscoveryMode.Service {
		return
	}
	resourceKey := "service/" + svc.Namespace + "/" + svc.Name
	if app, include := MapService(svc, w.cfg); include {
		w.store.ReplaceResourceApps(resourceKey, []model.App{app})
	} else {
		w.store.DeleteResourceApps(resourceKey)
	}
}

func (w *Watcher) handleDeployment(obj any) {
	dep, ok := obj.(*appsv1.Deployment)
	if !ok {
		return
	}
	replicas := int32(1)
	if dep.Spec.Replicas != nil {
		replicas = *dep.Spec.Replicas
	}
	w.store.SetWorkloadState("deployment/"+dep.Namespace+"/"+dep.Name, dep.Namespace, dep.Name, replicas, dep.Spec.Template.Labels)
}

func (w *Watcher) handleDeploymentDelete(obj any) {
	dep, ok := unwrapObject[*appsv1.Deployment](obj)
	if !ok {
		return
	}
	w.store.DeleteWorkloadState("deployment/" + dep.Namespace + "/" + dep.Name)
}

func (w *Watcher) handleStatefulSet(obj any) {
	sts, ok := obj.(*appsv1.StatefulSet)
	if !ok {
		return
	}
	replicas := int32(1)
	if sts.Spec.Replicas != nil {
		replicas = *sts.Spec.Replicas
	}
	w.store.SetWorkloadState("statefulset/"+sts.Namespace+"/"+sts.Name, sts.Namespace, sts.Name, replicas, sts.Spec.Template.Labels)
}

func (w *Watcher) handleStatefulSetDelete(obj any) {
	sts, ok := unwrapObject[*appsv1.StatefulSet](obj)
	if !ok {
		return
	}
	w.store.DeleteWorkloadState("statefulset/" + sts.Namespace + "/" + sts.Name)
}

func (w *Watcher) handleServiceDelete(obj any) {
	svc, ok := unwrapObject[*corev1.Service](obj)
	if !ok {
		return
	}
	w.store.DeleteServiceAnnotations(svc.Namespace + "/" + svc.Name)
	if w.cfg.DiscoveryMode.Service {
		w.store.DeleteResourceApps("service/" + svc.Namespace + "/" + svc.Name)
	}
}

func (w *Watcher) handleHTTPRoute(obj any) {
	route, ok := obj.(*unstructured.Unstructured)
	if !ok {
		return
	}
	resourceKey := "httproute/" + route.GetNamespace() + "/" + route.GetName()
	apps := MapHTTPRoute(route, w.cfg)
	if len(apps) > 0 {
		w.store.ReplaceResourceApps(resourceKey, apps)
	} else {
		w.store.DeleteResourceApps(resourceKey)
	}
}

func (w *Watcher) handleHTTPRouteDelete(obj any) {
	route, ok := unwrapObject[*unstructured.Unstructured](obj)
	if !ok {
		return
	}
	w.store.DeleteResourceApps("httproute/" + route.GetNamespace() + "/" + route.GetName())
}

func unwrapObject[T any](obj any) (T, bool) {
	if typed, ok := obj.(T); ok {
		return typed, true
	}
	if tombstone, ok := obj.(cache.DeletedFinalStateUnknown); ok {
		if typed, ok := tombstone.Obj.(T); ok {
			return typed, true
		}
	}
	var zero T
	return zero, false
}
