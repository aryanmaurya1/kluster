package k8s

import (
	"testing"

	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/aryanmaurya1/kluster/internal/config"
	"github.com/aryanmaurya1/kluster/internal/model"
)

func TestMapIngressSingleAndMultiHost(t *testing.T) {
	cfg := config.Config{
		IgnoreNamespaces: []string{"kube-public"},
	}

	single := &networkingv1.Ingress{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "kubevirt-manager",
			Namespace: "virtualization",
			Annotations: map[string]string{
				AnnotationGroup: "Infrastructure",
				AnnotationIcon:  "selfhst:kubevirt",
				AnnotationOrder: "2",
			},
		},
		Spec: networkingv1.IngressSpec{
			TLS: []networkingv1.IngressTLS{
				{Hosts: []string{"kubevirt.lab.local"}},
			},
			Rules: []networkingv1.IngressRule{
				{
					Host: "kubevirt.lab.local",
					IngressRuleValue: networkingv1.IngressRuleValue{
						HTTP: &networkingv1.HTTPIngressRuleValue{
							Paths: []networkingv1.HTTPIngressPath{
								{Path: "/ui"},
							},
						},
					},
				},
			},
		},
	}

	apps := MapIngress(single, cfg)
	if len(apps) != 1 {
		t.Fatalf("expected 1 app, got %d", len(apps))
	}
	app := apps[0]
	if app.Name != "KubeVirt Manager" {
		t.Fatalf("expected 'KubeVirt Manager', got %q", app.Name)
	}
	if app.URL != "https://kubevirt.lab.local/ui" {
		t.Fatalf("expected https://kubevirt.lab.local/ui, got %q", app.URL)
	}
	if app.Group != "Infrastructure" || app.Icon != "selfhst:kubevirt" {
		t.Fatalf("unexpected group/icon: %+v", app)
	}

	// Multi-host Ingress (like arr/arr with Prowlarr, Radarr, Jellyfin, qBittorrent, Storj)
	multi := &networkingv1.Ingress{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "arr",
			Namespace: "arr",
		},
		Spec: networkingv1.IngressSpec{
			Rules: []networkingv1.IngressRule{
				{
					Host: "prowlarr.lab.local",
					IngressRuleValue: networkingv1.IngressRuleValue{
						HTTP: &networkingv1.HTTPIngressRuleValue{
							Paths: []networkingv1.HTTPIngressPath{{
								Path: "/",
								Backend: networkingv1.IngressBackend{
									Service: &networkingv1.IngressServiceBackend{
										Name: "prowlarr",
										Port: networkingv1.ServiceBackendPort{Number: 9696},
									},
								},
							}},
						},
					},
				},
				{
					Host: "qbittorrent.lab.local",
					IngressRuleValue: networkingv1.IngressRuleValue{
						HTTP: &networkingv1.HTTPIngressRuleValue{
							Paths: []networkingv1.HTTPIngressPath{{
								Path: "/",
								Backend: networkingv1.IngressBackend{
									Service: &networkingv1.IngressServiceBackend{
										Name: "qbittorrent",
										Port: networkingv1.ServiceBackendPort{Number: 8080},
									},
								},
							}},
						},
					},
				},
				{
					Host: "storj.lab.local",
					IngressRuleValue: networkingv1.IngressRuleValue{
						HTTP: &networkingv1.HTTPIngressRuleValue{
							Paths: []networkingv1.HTTPIngressPath{{
								Path: "/",
								Backend: networkingv1.IngressBackend{
									Service: &networkingv1.IngressServiceBackend{
										Name: "filebrowser",
										Port: networkingv1.ServiceBackendPort{Number: 80},
									},
								},
							}},
						},
					},
				},
			},
		},
		Status: networkingv1.IngressStatus{
			LoadBalancer: networkingv1.IngressLoadBalancerStatus{
				Ingress: []networkingv1.IngressLoadBalancerIngress{{IP: "192.168.0.137"}},
			},
		},
	}

	multiApps := MapIngress(multi, cfg)
	if len(multiApps) != 3 {
		t.Fatalf("expected 3 apps from multi-host ingress, got %d", len(multiApps))
	}
	if multiApps[0].Name != "Prowlarr" || multiApps[0].Icon != "prowlarr" || multiApps[0].TargetService != "prowlarr:9696" {
		t.Fatalf("unexpected prowlarr app: %+v", multiApps[0])
	}
	if multiApps[1].Name != "qBittorrent" || multiApps[1].Icon != "qbittorrent" {
		t.Fatalf("unexpected qbittorrent app: %+v", multiApps[1])
	}
	if multiApps[2].Name != "Storj" || multiApps[2].URL != "http://storj.lab.local" {
		t.Fatalf("unexpected storj app: %+v", multiApps[2])
	}
}

func TestSkipsMergeableMinionAndUnexposedInternalIngresses(t *testing.T) {
	cfg := config.Config{}

	minion := &networkingv1.Ingress{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "trilio-api",
			Namespace: "trilio-system",
			Annotations: map[string]string{
				"nginx.org/mergeable-ingress-type": "minion",
			},
		},
		Spec: networkingv1.IngressSpec{
			Rules: []networkingv1.IngressRule{{Host: "trilio.lab.local"}},
		},
	}
	if apps := MapIngress(minion, cfg); len(apps) != 0 {
		t.Fatalf("expected mergeable minion ingress to be skipped, got %+v", apps)
	}

	internalOnly := &networkingv1.Ingress{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "k8s-triliovault",
			Namespace: "trilio-system",
		},
		Spec: networkingv1.IngressSpec{
			Rules: []networkingv1.IngressRule{{Host: "k8s-triliovault.internal"}},
		},
	}
	if apps := MapIngress(internalOnly, cfg); len(apps) != 0 {
		t.Fatalf("expected unexposed .internal ingress to be skipped, got %+v", apps)
	}
}

func TestNamespaceFilteringAndEnableOverride(t *testing.T) {
	cfg := config.Config{
		WatchNamespaces:  []string{"default", "media"},
		IgnoreNamespaces: []string{"kube-public"},
	}

	ignoredIng := &networkingv1.Ingress{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "coredns-ui",
			Namespace: "kube-public",
		},
		Spec: networkingv1.IngressSpec{
			Rules: []networkingv1.IngressRule{{Host: "dns.lab.local"}},
		},
	}
	if apps := MapIngress(ignoredIng, cfg); len(apps) != 0 {
		t.Fatal("expected kube-public ingress to be excluded")
	}

	ignoredIng.Annotations = map[string]string{AnnotationEnable: "true"}
	if apps := MapIngress(ignoredIng, cfg); len(apps) != 1 {
		t.Fatal("expected kluster.io/enable=true to include ingress")
	}

	disabledIng := &networkingv1.Ingress{
		ObjectMeta: metav1.ObjectMeta{
			Name:        "internal-api",
			Namespace:   "default",
			Annotations: map[string]string{AnnotationEnable: "false"},
		},
		Spec: networkingv1.IngressSpec{
			Rules: []networkingv1.IngressRule{{Host: "api.lab.local"}},
		},
	}
	if apps := MapIngress(disabledIng, cfg); len(apps) != 0 {
		t.Fatal("expected kluster.io/enable=false to exclude ingress")
	}
}

func TestMapServiceNodePortAndSmartNaming(t *testing.T) {
	cfg := config.Config{
		DefaultNodeHost: "uno.lab.local",
	}

	longhornSvc := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "longhorn-frontend",
			Namespace: "longhorn-system",
		},
		Spec: corev1.ServiceSpec{
			Type: corev1.ServiceTypeNodePort,
			Ports: []corev1.ServicePort{
				{Name: "http", Port: 80, NodePort: 31044},
			},
		},
	}
	app, ok := MapService(longhornSvc, cfg)
	if !ok {
		t.Fatal("expected Longhorn NodePort service to be included")
	}
	if app.Name != "Longhorn" || app.Icon != "longhorn" || app.Group != "Infrastructure" {
		t.Fatalf("unexpected Longhorn mapping: %+v", app)
	}
	if app.URL != "http://uno.lab.local:31044" || app.SourceDetail != "NodePort: 31044" {
		t.Fatalf("unexpected Longhorn URL/detail: %+v", app)
	}

	trilioSvc := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "k8s-triliovault-ingress-nginx-controller",
			Namespace: "trilio-system",
		},
		Spec: corev1.ServiceSpec{
			Type: corev1.ServiceTypeNodePort,
			Ports: []corev1.ServicePort{
				{Name: "http", Port: 80, NodePort: 30215},
			},
		},
	}
	trilioApp, ok := MapService(trilioSvc, cfg)
	if !ok || trilioApp.Name != "Trilio" || trilioApp.Icon != "trilio" {
		t.Fatalf("expected Trilio mapping, got ok=%v app=%+v", ok, trilioApp)
	}

	traefikProxy := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "traefik",
			Namespace: "kube-system",
		},
		Spec: corev1.ServiceSpec{
			Type:  corev1.ServiceTypeLoadBalancer,
			Ports: []corev1.ServicePort{{Name: "web", Port: 80}},
		},
		Status: corev1.ServiceStatus{
			LoadBalancer: corev1.LoadBalancerStatus{
				Ingress: []corev1.LoadBalancerIngress{{IP: "192.168.0.137"}},
			},
		},
	}
	if _, ok := MapService(traefikProxy, cfg); ok {
		t.Fatal("expected raw traefik ingress proxy service to be skipped by default")
	}
}

func TestMapHTTPRoute(t *testing.T) {
	cfg := config.Config{}
	route := &unstructured.Unstructured{
		Object: map[string]any{
			"apiVersion": "gateway.networking.k8s.io/v1",
			"kind":       "HTTPRoute",
			"metadata": map[string]any{
				"name":      "immich",
				"namespace": "media",
			},
			"spec": map[string]any{
				"hostnames": []any{"immich.lab.local"},
			},
		},
	}

	apps := MapHTTPRoute(route, cfg)
	if len(apps) != 1 {
		t.Fatalf("expected 1 HTTPRoute app, got %d", len(apps))
	}
	if apps[0].URL != "http://immich.lab.local" || apps[0].Source != model.SourceHTTPRoute {
		t.Fatalf("unexpected HTTPRoute app: %+v", apps[0])
	}
}
