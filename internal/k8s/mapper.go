package k8s

import (
	"fmt"
	"net"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/aryanmaurya1/kluster/internal/config"
	"github.com/aryanmaurya1/kluster/internal/model"
)

const (
	AnnotationEnable      = "kluster.io/enable"
	AnnotationName        = "kluster.io/name"
	AnnotationGroup       = "kluster.io/group"
	AnnotationIcon        = "kluster.io/icon"
	AnnotationDescription = "kluster.io/description"
	AnnotationURL         = "kluster.io/url"
	AnnotationOrder       = "kluster.io/order"
	AnnotationSleep       = "kluster.io/sleep"
	AnnotationSleepIdle   = "kluster.io/sleep-idle"
	AnnotationSleepTarget = "kluster.io/sleep-target"
	AnnotationSleepPin    = "kluster.io/sleep-pin"
	AnnotationSleepMemMB  = "kluster.io/sleep-memory-mb"
)

type knownAppMeta struct {
	Name  string
	Icon  string
	Group string
}

var knownApps = map[string]knownAppMeta{
	"headlamp":         {Name: "Headlamp", Icon: "headlamp", Group: "Infrastructure"},
	"longhorn":         {Name: "Longhorn", Icon: "longhorn", Group: "Infrastructure"},
	"kubevirt":         {Name: "KubeVirt Manager", Icon: "kubevirt", Group: "Infrastructure"},
	"kubevirt-manager": {Name: "KubeVirt Manager", Icon: "kubevirt", Group: "Infrastructure"},
	"trilio":           {Name: "Trilio", Icon: "trilio", Group: "Infrastructure"},
	"triliovault":      {Name: "Trilio", Icon: "trilio", Group: "Infrastructure"},
	"k8s-triliovault":  {Name: "Trilio", Icon: "trilio", Group: "Infrastructure"},
	"vmpire":           {Name: "VMpire", Icon: "vmpire", Group: "Infrastructure"},
	"pihole":           {Name: "Pi-hole", Icon: "pi-hole", Group: "Infrastructure"},
	"pi-hole":          {Name: "Pi-hole", Icon: "pi-hole", Group: "Infrastructure"},
	"proxmox":          {Name: "Proxmox", Icon: "proxmox", Group: "Infrastructure"},
	"grafana":          {Name: "Grafana", Icon: "grafana", Group: "Infrastructure"},
	"prometheus":       {Name: "Prometheus", Icon: "prometheus", Group: "Infrastructure"},
	"argocd":           {Name: "Argo CD", Icon: "argo-cd", Group: "Infrastructure"},
	"immich":           {Name: "Immich", Icon: "immich", Group: "Media & Apps"},
	"jellyfin":         {Name: "Jellyfin", Icon: "jellyfin", Group: "Media & Apps"},
	"plex":             {Name: "Plex", Icon: "plex", Group: "Media & Apps"},
	"qbittorrent":      {Name: "qBittorrent", Icon: "qbittorrent", Group: "Media & Apps"},
	"prowlarr":         {Name: "Prowlarr", Icon: "prowlarr", Group: "Media & Apps"},
	"radarr":           {Name: "Radarr", Icon: "radarr", Group: "Media & Apps"},
	"sonarr":           {Name: "Sonarr", Icon: "sonarr", Group: "Media & Apps"},
	"bazarr":           {Name: "Bazarr", Icon: "bazarr", Group: "Media & Apps"},
	"lidarr":           {Name: "Lidarr", Icon: "lidarr", Group: "Media & Apps"},
	"readarr":          {Name: "Readarr", Icon: "readarr", Group: "Media & Apps"},
	"profilarr":        {Name: "Profilarr", Icon: "profilarr", Group: "Media & Apps"},
	"qui":              {Name: "Qui", Icon: "qui", Group: "Media & Apps"},
	"overseerr":        {Name: "Overseerr", Icon: "overseerr", Group: "Media & Apps"},
	"jellyseerr":       {Name: "Jellyseerr", Icon: "jellyseerr", Group: "Media & Apps"},
	"nextcloud":        {Name: "Nextcloud", Icon: "nextcloud", Group: "Media & Apps"},
	"code-server":      {Name: "code-server", Icon: "vscode", Group: "Dev & Tools"},
	"vscode":           {Name: "code-server", Icon: "vscode", Group: "Dev & Tools"},
	"filebrowser":      {Name: "File Browser", Icon: "filebrowser", Group: "Dev & Tools"},
	"filezilla":        {Name: "FileZilla", Icon: "filezilla", Group: "Dev & Tools"},
	"storj":            {Name: "Storj", Icon: "storj", Group: "Dev & Tools"},
	"brave":            {Name: "Brave", Icon: "brave", Group: "Dev & Tools"},
	"firefox":          {Name: "Firefox", Icon: "firefox", Group: "Dev & Tools"},
	"vivaldi":          {Name: "Vivaldi", Icon: "vivaldi", Group: "Dev & Tools"},
	"chromium":         {Name: "Chromium", Icon: "chromium", Group: "Dev & Tools"},
	"flame":            {Name: "Flame", Icon: "flame", Group: "Dev & Tools"},
	"gitea":            {Name: "Gitea", Icon: "gitea", Group: "Dev & Tools"},
	"gitlab":           {Name: "GitLab", Icon: "gitlab", Group: "Dev & Tools"},
}

// MapIngress converts a Kubernetes Ingress into one or more normalized Apps (one per distinct host/service rule).
func MapIngress(ing *networkingv1.Ingress, cfg config.Config) []model.App {
	if ing == nil || !shouldIncludeResource(ing.Namespace, ing.Annotations, cfg) {
		return nil
	}

	explicitEnable := isExplicitlyEnabled(ing.Annotations)

	// Skip internal Nginx mergeable minion ingresses unless explicitly opted in.
	if !explicitEnable && strings.EqualFold(strings.TrimSpace(ing.Annotations["nginx.org/mergeable-ingress-type"]), "minion") {
		return nil
	}

	klusterAnns := extractKlusterAnnotations(ing.Annotations)
	var discoveredAt *time.Time
	if !ing.CreationTimestamp.IsZero() {
		t := ing.CreationTimestamp.Time.UTC()
		discoveredAt = &t
	}

	// If kluster.io/url override is explicitly set on the Ingress, emit a single overridden entry.
	if overrideURL := strings.TrimSpace(ing.Annotations[AnnotationURL]); overrideURL != "" {
		app := buildSingleApp(singleAppParams{
			ID:              "ingress/" + ing.Namespace + "/" + ing.Name,
			CandidateKey:    ing.Name,
			FallbackKey:     ing.Name,
			ResourceName:    ing.Name,
			Namespace:       ing.Namespace,
			RawURL:          overrideURL,
			Source:          model.SourceIngress,
			SourceDetail:    "Ingress",
			Annotations:     ing.Annotations,
			KlusterAnns:     klusterAnns,
			ExplicitEnable:  explicitEnable,
			AllowNameAnn:    true,
			DiscoveryReason: fmt.Sprintf("Matched kluster.io/url override on Ingress %s/%s", ing.Namespace, ing.Name),
			DiscoveredAt:    discoveredAt,
		})
		return []model.App{app}
	}

	lbEndpoint := firstIngressLoadBalancerEndpoint(ing)
	multiRule := countHostsInRules(ing.Spec.Rules) > 1

	var out []model.App
	seenURLs := make(map[string]struct{})

	for _, rule := range ing.Spec.Rules {
		host := strings.TrimSpace(rule.Host)
		if host == "" {
			continue
		}

		// Skip unexposed .internal cluster-local hosts when no external LB is assigned, unless explicitly enabled.
		if !explicitEnable && strings.HasSuffix(strings.ToLower(host), ".internal") && lbEndpoint == "" {
			continue
		}

		scheme := "http"
		if ingressHasTLSForHost(ing, host) || strings.EqualFold(strings.TrimSpace(ing.Annotations["traefik.ingress.kubernetes.io/router.tls"]), "true") {
			scheme = "https"
		}

		type pathTarget struct {
			path        string
			serviceName string
			servicePort string
			portNum     int32
		}

		var targets []pathTarget
		if rule.HTTP == nil || len(rule.HTTP.Paths) == 0 {
			targets = append(targets, pathTarget{path: ""})
		} else {
			seenSvcOnHost := make(map[string]struct{})
			for _, p := range rule.HTTP.Paths {
				svcName, svcPort, portNum := extractIngressBackend(p.Backend)
				svcDedupeKey := svcName
				if svcDedupeKey == "" {
					svcDedupeKey = p.Path
				}
				if _, dup := seenSvcOnHost[svcDedupeKey]; dup {
					continue
				}
				seenSvcOnHost[svcDedupeKey] = struct{}{}

				cleanPath := normalizeRulePath(p.Path)
				targets = append(targets, pathTarget{
					path:        cleanPath,
					serviceName: svcName,
					servicePort: svcPort,
					portNum:     portNum,
				})
			}
		}

		for _, tgt := range targets {
			rawURL := scheme + "://" + host + tgt.path
			if _, dup := seenURLs[rawURL]; dup {
				continue
			}
			seenURLs[rawURL] = struct{}{}

			subLabel := firstHostLabel(host)
			candidateKey := subLabel
			if isGenericSubdomain(candidateKey) && tgt.serviceName != "" {
				candidateKey = tgt.serviceName
			}
			fallbackKey := tgt.serviceName
			if fallbackKey == "" {
				fallbackKey = ing.Name
			}

			appID := "ingress/" + ing.Namespace + "/" + ing.Name
			if multiRule || len(targets) > 1 {
				slug := defaultIconSlug(host + tgt.path)
				appID = fmt.Sprintf("ingress/%s/%s/%s", ing.Namespace, ing.Name, slug)
			}

			var targetSvc, serviceKey string
			if tgt.serviceName != "" {
				serviceKey = ing.Namespace + "/" + tgt.serviceName
				if tgt.servicePort != "" {
					targetSvc = tgt.serviceName + ":" + tgt.servicePort
				} else {
					targetSvc = tgt.serviceName
				}
			}

			probeURL := buildIngressProbeURL(scheme, lbEndpoint, tgt.path, ing.Namespace, tgt.serviceName, tgt.portNum)
			internalProbeURL := buildServiceProbeURL(ing.Namespace, tgt.serviceName, tgt.portNum, tgt.path)

			reason := fmt.Sprintf("Discovered via Ingress %s/%s (host %s)", ing.Namespace, ing.Name, host)
			if targetSvc != "" {
				reason = fmt.Sprintf("Discovered via Ingress %s/%s (%s → %s)", ing.Namespace, ing.Name, host, targetSvc)
			}
			if explicitEnable {
				reason = fmt.Sprintf("Matched kluster.io/enable: true on Ingress %s/%s (%s)", ing.Namespace, ing.Name, host)
			}

			app := buildSingleApp(singleAppParams{
				ID:               appID,
				CandidateKey:     candidateKey,
				FallbackKey:      fallbackKey,
				ResourceName:     ing.Name,
				Namespace:        ing.Namespace,
				RawURL:           rawURL,
				ProbeURL:         probeURL,
				InternalProbeURL: internalProbeURL,
				ServiceKey:       serviceKey,
				TargetService:   targetSvc,
				Source:          model.SourceIngress,
				SourceDetail:    "Ingress",
				Annotations:     ing.Annotations,
				KlusterAnns:     klusterAnns,
				ExplicitEnable:  explicitEnable,
				AllowNameAnn:    !multiRule && len(targets) == 1,
				DiscoveryReason: reason,
				DiscoveredAt:    discoveredAt,
			})
			out = append(out, app)
		}
	}

	return out
}

// MapService converts a NodePort or LoadBalancer Service into a normalized App if it should be surfaced.
func MapService(svc *corev1.Service, cfg config.Config) (model.App, bool) {
	if svc == nil || !shouldIncludeResource(svc.Namespace, svc.Annotations, cfg) {
		return model.App{}, false
	}

	explicitEnable := isExplicitlyEnabled(svc.Annotations)
	if !explicitEnable && isInfrastructureIngressProxy(svc) {
		return model.App{}, false
	}

	rawURL := strings.TrimSpace(svc.Annotations[AnnotationURL])
	var nodePort int32
	var targetPort int32
	var targetPortScheme string
	sourceDetail := string(svc.Spec.Type)

	if rawURL == "" {
		rawURL, nodePort, targetPort, targetPortScheme = buildServiceURL(svc, cfg.DefaultNodeHost)
	}
	if rawURL == "" {
		return model.App{}, false
	}

	if nodePort > 0 {
		sourceDetail = fmt.Sprintf("NodePort: %d", nodePort)
	} else if svc.Spec.Type == corev1.ServiceTypeLoadBalancer {
		sourceDetail = "LoadBalancer"
	}

	var probeURL string
	if targetPort > 0 && svc.Name != "" && svc.Namespace != "" {
		if targetPortScheme == "" {
			targetPortScheme = "http"
		}
		probeURL = fmt.Sprintf("%s://%s.%s.svc.cluster.local:%d", targetPortScheme, svc.Name, svc.Namespace, targetPort)
	}

	var targetSvc string
	if targetPort > 0 {
		targetSvc = fmt.Sprintf("%s:%d", svc.Name, targetPort)
	} else {
		targetSvc = svc.Name
	}

	var discoveredAt *time.Time
	if !svc.CreationTimestamp.IsZero() {
		t := svc.CreationTimestamp.Time.UTC()
		discoveredAt = &t
	}

	reason := fmt.Sprintf("Discovered via %s Service %s/%s", sourceDetail, svc.Namespace, svc.Name)
	if explicitEnable {
		reason = fmt.Sprintf("Matched kluster.io/enable: true on Service %s/%s", svc.Namespace, svc.Name)
	}

	app := buildSingleApp(singleAppParams{
		ID:              "service/" + svc.Namespace + "/" + svc.Name,
		CandidateKey:    svc.Name,
		FallbackKey:     svc.Name,
		ResourceName:    svc.Name,
		Namespace:       svc.Namespace,
		RawURL:          rawURL,
		ProbeURL:        probeURL,
		ServiceKey:      svc.Namespace + "/" + svc.Name,
		TargetService:   targetSvc,
		NodePort:        nodePort,
		Source:          model.SourceService,
		SourceDetail:    sourceDetail,
		Annotations:     svc.Annotations,
		KlusterAnns:     extractKlusterAnnotations(svc.Annotations),
		ExplicitEnable:  explicitEnable,
		AllowNameAnn:    true,
		DiscoveryReason: reason,
		DiscoveredAt:    discoveredAt,
	})
	return app, true
}

// MapHTTPRoute converts an unstructured Gateway API HTTPRoute into one or more normalized Apps.
func MapHTTPRoute(obj *unstructured.Unstructured, cfg config.Config) []model.App {
	if obj == nil || !shouldIncludeResource(obj.GetNamespace(), obj.GetAnnotations(), cfg) {
		return nil
	}

	annotations := obj.GetAnnotations()
	explicitEnable := isExplicitlyEnabled(annotations)
	klusterAnns := extractKlusterAnnotations(annotations)
	var discoveredAt *time.Time
	if ts := obj.GetCreationTimestamp(); !ts.IsZero() {
		t := ts.Time.UTC()
		discoveredAt = &t
	}

	if overrideURL := strings.TrimSpace(annotations[AnnotationURL]); overrideURL != "" {
		app := buildSingleApp(singleAppParams{
			ID:              "httproute/" + obj.GetNamespace() + "/" + obj.GetName(),
			CandidateKey:    obj.GetName(),
			FallbackKey:     obj.GetName(),
			ResourceName:    obj.GetName(),
			Namespace:       obj.GetNamespace(),
			RawURL:          overrideURL,
			Source:          model.SourceHTTPRoute,
			SourceDetail:    "HTTPRoute",
			Annotations:     annotations,
			KlusterAnns:     klusterAnns,
			ExplicitEnable:  explicitEnable,
			AllowNameAnn:    true,
			DiscoveryReason: fmt.Sprintf("Matched kluster.io/url on HTTPRoute %s/%s", obj.GetNamespace(), obj.GetName()),
			DiscoveredAt:    discoveredAt,
		})
		return []model.App{app}
	}

	hostnames, found, err := unstructured.NestedStringSlice(obj.Object, "spec", "hostnames")
	if err != nil || !found || len(hostnames) == 0 {
		return nil
	}

	var validHosts []string
	for _, h := range hostnames {
		if trimmed := strings.TrimSpace(h); trimmed != "" {
			validHosts = append(validHosts, trimmed)
		}
	}
	if len(validHosts) == 0 {
		return nil
	}

	out := make([]model.App, 0, len(validHosts))
	for _, host := range validHosts {
		id := "httproute/" + obj.GetNamespace() + "/" + obj.GetName()
		if len(validHosts) > 1 {
			id = id + "/" + defaultIconSlug(host)
		}
		candidate := firstHostLabel(host)
		if isGenericSubdomain(candidate) {
			candidate = obj.GetName()
		}
		app := buildSingleApp(singleAppParams{
			ID:              id,
			CandidateKey:    candidate,
			FallbackKey:     obj.GetName(),
			ResourceName:    obj.GetName(),
			Namespace:       obj.GetNamespace(),
			RawURL:          "http://" + host,
			Source:          model.SourceHTTPRoute,
			SourceDetail:    "HTTPRoute",
			Annotations:     annotations,
			KlusterAnns:     klusterAnns,
			ExplicitEnable:  explicitEnable,
			AllowNameAnn:    len(validHosts) == 1,
			DiscoveryReason: fmt.Sprintf("Discovered via Gateway HTTPRoute %s/%s (%s)", obj.GetNamespace(), obj.GetName(), host),
			DiscoveredAt:    discoveredAt,
		})
		out = append(out, app)
	}
	return out
}

type singleAppParams struct {
	ID              string
	CandidateKey    string
	FallbackKey     string
	ResourceName    string
	Namespace       string
	RawURL           string
	ProbeURL         string
	InternalProbeURL string
	ServiceKey       string
	TargetService   string
	NodePort        int32
	Source          model.AppSource
	SourceDetail    string
	Annotations     map[string]string
	KlusterAnns     map[string]string
	ExplicitEnable  bool
	AllowNameAnn    bool
	DiscoveryReason string
	DiscoveredAt    *time.Time
}

func buildSingleApp(p singleAppParams) model.App {
	meta, hasMeta := lookupKnownApp(p.CandidateKey, p.FallbackKey, p.ResourceName)

	var name string
	if p.AllowNameAnn {
		name = strings.TrimSpace(p.Annotations[AnnotationName])
	}
	if name == "" {
		if hasMeta && (cleanAppKey(p.CandidateKey) == "" || isSameKnownFamily(p.CandidateKey, meta)) {
			name = meta.Name
		} else if trimmed := cleanResourceTitle(p.CandidateKey); trimmed != "" {
			name = formatDisplayName(trimmed)
		} else if hasMeta {
			name = meta.Name
		} else {
			name = formatDisplayName(cleanResourceTitle(p.ResourceName))
		}
	}

	group := strings.TrimSpace(p.Annotations[AnnotationGroup])
	if group == "" {
		if hasMeta && meta.Group != "" {
			group = meta.Group
		} else {
			group = inferNamespaceGroup(p.Namespace)
		}
	}

	displayURL := deriveDisplayURL(p.RawURL)

	description := strings.TrimSpace(p.Annotations[AnnotationDescription])
	if description == "" {
		description = displayURL
	}

	icon := strings.TrimSpace(p.Annotations[AnnotationIcon])
	if icon == "" {
		if hasMeta && meta.Icon != "" {
			icon = meta.Icon
		} else {
			icon = defaultIconSlug(cleanResourceTitle(p.CandidateKey))
			if icon == "" {
				icon = defaultIconSlug(cleanResourceTitle(p.FallbackKey))
			}
		}
	}

	var order *int
	if rawOrder := strings.TrimSpace(p.Annotations[AnnotationOrder]); rawOrder != "" {
		if parsed, err := strconv.Atoi(rawOrder); err == nil {
			order = &parsed
		}
	}

	return model.App{
		ID:               p.ID,
		Name:             name,
		URL:              p.RawURL,
		ProbeURL:         p.ProbeURL,
		InternalProbeURL: p.InternalProbeURL,
		ServiceKey:       p.ServiceKey,
		ExplicitEnable:  p.ExplicitEnable,
		DisplayURL:      displayURL,
		Group:           group,
		Icon:            icon,
		Description:     description,
		Order:           order,
		Source:          p.Source,
		SourceDetail:    p.SourceDetail,
		ResourceName:    p.ResourceName,
		TargetService:   p.TargetService,
		NodePort:        p.NodePort,
		Namespace:       p.Namespace,
		Status:          model.StatusUnknown,
		Annotations:     p.KlusterAnns,
		DiscoveryReason: p.DiscoveryReason,
		DiscoveredAt:    p.DiscoveredAt,
	}
}

func lookupKnownApp(keys ...string) (knownAppMeta, bool) {
	for _, raw := range keys {
		cleaned := cleanAppKey(raw)
		if cleaned == "" {
			continue
		}
		if meta, ok := knownApps[cleaned]; ok {
			return meta, true
		}
		var bestMeta knownAppMeta
		bestKey := ""
		for k, meta := range knownApps {
			if len(k) >= 5 && strings.Contains(cleaned, k) {
				if len(k) > len(bestKey) || (len(k) == len(bestKey) && k < bestKey) {
					bestKey = k
					bestMeta = meta
				}
			}
		}
		if bestKey != "" {
			return bestMeta, true
		}
	}
	return knownAppMeta{}, false
}

func isSameKnownFamily(candidate string, meta knownAppMeta) bool {
	c := cleanAppKey(candidate)
	if _, exact := knownApps[c]; exact {
		return true
	}
	return strings.Contains(c, defaultIconSlug(meta.Icon)) || strings.Contains(c, defaultIconSlug(meta.Name))
}

func cleanResourceTitle(raw string) string {
	s := strings.TrimSpace(raw)
	lower := strings.ToLower(s)
	for _, suffix := range []string{
		"-ingress-nginx-controller",
		"-nginx-ingress-controller",
		"-ingress",
		"-frontend",
		"-server",
		"-service",
		"-web",
		"-ui",
		"-svc",
	} {
		if strings.HasSuffix(lower, suffix) && len(s) > len(suffix) {
			s = s[:len(s)-len(suffix)]
			break
		}
	}
	return s
}

func cleanAppKey(raw string) string {
	return defaultIconSlug(cleanResourceTitle(raw))
}

func inferNamespaceGroup(namespace string) string {
	ns := strings.ToLower(strings.TrimSpace(namespace))
	switch ns {
	case "kube-system", "longhorn-system", "trilio-system", "kubevirt", "cdi", "monitoring", "observability", "cert-manager", "networking", "infra", "infrastructure":
		return "Infrastructure"
	case "media", "arr", "immich", "downloads", "streaming":
		return "Media & Apps"
	case "ctnr", "dev", "development", "tools", "apps", "containers":
		return "Dev & Tools"
	case "", "default":
		return "Applications"
	default:
		return formatDisplayName(namespace)
	}
}

func isExplicitlyEnabled(annotations map[string]string) bool {
	if raw, ok := annotations[AnnotationEnable]; ok {
		switch strings.ToLower(strings.TrimSpace(raw)) {
		case "true", "1", "yes":
			return true
		}
	}
	return false
}

func shouldIncludeResource(namespace string, annotations map[string]string, cfg config.Config) bool {
	if rawEnable, ok := annotations[AnnotationEnable]; ok {
		switch strings.ToLower(strings.TrimSpace(rawEnable)) {
		case "false", "0", "no":
			return false
		case "true", "1", "yes":
			return true
		}
	}

	if len(cfg.WatchNamespaces) > 0 && !slices.Contains(cfg.WatchNamespaces, namespace) {
		return false
	}
	if slices.Contains(cfg.IgnoreNamespaces, namespace) {
		return false
	}
	return true
}

func isInfrastructureIngressProxy(svc *corev1.Service) bool {
	name := strings.ToLower(strings.TrimSpace(svc.Name))
	appLabel := strings.ToLower(strings.TrimSpace(svc.Labels["app.kubernetes.io/name"]))
	if strings.Contains(name, "trilio") {
		return false
	}
	if name == "traefik" || appLabel == "traefik" {
		return true
	}
	if (name == "ingress-nginx-controller" || appLabel == "ingress-nginx") && !strings.Contains(name, "trilio") {
		return true
	}
	return false
}

func extractKlusterAnnotations(annotations map[string]string) map[string]string {
	if len(annotations) == 0 {
		return nil
	}
	var out map[string]string
	for k, v := range annotations {
		if strings.HasPrefix(k, "kluster.io/") {
			if out == nil {
				out = make(map[string]string)
			}
			out[k] = v
		}
	}
	return out
}

func countHostsInRules(rules []networkingv1.IngressRule) int {
	count := 0
	for _, r := range rules {
		if strings.TrimSpace(r.Host) != "" {
			count++
		}
	}
	return count
}

func firstIngressLoadBalancerEndpoint(ing *networkingv1.Ingress) string {
	for _, entry := range ing.Status.LoadBalancer.Ingress {
		if ip := strings.TrimSpace(entry.IP); ip != "" {
			return ip
		}
		if host := strings.TrimSpace(entry.Hostname); host != "" {
			return host
		}
	}
	return ""
}

func extractIngressBackend(backend networkingv1.IngressBackend) (string, string, int32) {
	if backend.Service == nil {
		return "", "", 0
	}
	svcName := strings.TrimSpace(backend.Service.Name)
	if backend.Service.Port.Number > 0 {
		return svcName, strconv.Itoa(int(backend.Service.Port.Number)), backend.Service.Port.Number
	}
	if portName := strings.TrimSpace(backend.Service.Port.Name); portName != "" {
		return svcName, portName, 0
	}
	return svcName, "", 0
}

func buildIngressProbeURL(scheme, lbEndpoint, path, namespace, serviceName string, portNum int32) string {
	if lbEndpoint != "" {
		p := path
		if p == "" {
			p = "/"
		}
		return scheme + "://" + lbEndpoint + p
	}
	return buildServiceProbeURL(namespace, serviceName, portNum, path)
}

func buildServiceProbeURL(namespace, serviceName string, portNum int32, path string) string {
	if serviceName != "" && namespace != "" && portNum > 0 {
		svcScheme := "http"
		if portNum == 443 || portNum == 8443 || portNum == 3001 {
			svcScheme = "https"
		}
		return fmt.Sprintf("%s://%s.%s.svc.cluster.local:%d%s", svcScheme, serviceName, namespace, portNum, path)
	}
	return ""
}

func normalizeRulePath(rawPath string) string {
	p := strings.TrimSpace(rawPath)
	if p == "" || p == "/" {
		return ""
	}
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	return strings.TrimSuffix(p, "/")
}

func firstHostLabel(host string) string {
	h := strings.TrimSpace(host)
	if idx := strings.IndexByte(h, ':'); idx > 0 {
		h = h[:idx]
	}
	if net.ParseIP(h) != nil {
		return ""
	}
	parts := strings.Split(h, ".")
	if len(parts) > 0 {
		return parts[0]
	}
	return h
}

func isGenericSubdomain(sub string) bool {
	switch strings.ToLower(strings.TrimSpace(sub)) {
	case "", "www", "app", "ui", "web", "dash", "dashboard", "portal":
		return true
	default:
		return false
	}
}

func ingressHasTLSForHost(ing *networkingv1.Ingress, host string) bool {
	if len(ing.Spec.TLS) == 0 {
		return false
	}
	for _, tls := range ing.Spec.TLS {
		if len(tls.Hosts) == 0 || slices.Contains(tls.Hosts, host) {
			return true
		}
	}
	return false
}

func buildServiceURL(svc *corev1.Service, defaultNodeHost string) (string, int32, int32, string) {
	switch svc.Spec.Type {
	case corev1.ServiceTypeNodePort:
		host := strings.TrimSpace(defaultNodeHost)
		if host == "" || len(svc.Spec.Ports) == 0 {
			return "", 0, 0, ""
		}
		for _, p := range svc.Spec.Ports {
			if p.NodePort > 0 {
				scheme := inferScheme(p.Name, p.Port)
				return fmt.Sprintf("%s://%s", scheme, net.JoinHostPort(host, strconv.Itoa(int(p.NodePort)))), p.NodePort, p.Port, scheme
			}
		}
	case corev1.ServiceTypeLoadBalancer:
		if len(svc.Status.LoadBalancer.Ingress) == 0 || len(svc.Spec.Ports) == 0 {
			return "", 0, 0, ""
		}
		ing := svc.Status.LoadBalancer.Ingress[0]
		host := strings.TrimSpace(ing.Hostname)
		if host == "" {
			host = strings.TrimSpace(ing.IP)
		}
		if host == "" {
			return "", 0, 0, ""
		}
		p := svc.Spec.Ports[0]
		scheme := inferScheme(p.Name, p.Port)
		if (scheme == "http" && p.Port == 80) || (scheme == "https" && p.Port == 443) {
			return scheme + "://" + host, 0, p.Port, scheme
		}
		return fmt.Sprintf("%s://%s", scheme, net.JoinHostPort(host, strconv.Itoa(int(p.Port)))), 0, p.Port, scheme
	}
	return "", 0, 0, ""
}

func inferScheme(portName string, port int32) string {
	lowerName := strings.ToLower(portName)
	if port == 443 || strings.Contains(lowerName, "https") {
		return "https"
	}
	return "http"
}

func formatDisplayName(raw string) string {
	parts := strings.FieldsFunc(raw, func(r rune) bool {
		return r == '-' || r == '_' || unicode.IsSpace(r)
	})
	if len(parts) == 0 {
		return raw
	}
	for i, part := range parts {
		runes := []rune(strings.ToLower(part))
		if len(runes) > 0 {
			runes[0] = unicode.ToUpper(runes[0])
		}
		parts[i] = string(runes)
	}
	return strings.Join(parts, " ")
}

func deriveDisplayURL(rawURL string) string {
	parsed, err := url.Parse(rawURL)
	if err != nil || parsed.Host == "" {
		return strings.TrimSuffix(rawURL, "/")
	}
	path := strings.TrimSuffix(parsed.Path, "/")
	return parsed.Host + path
}

func defaultIconSlug(resourceName string) string {
	var b strings.Builder
	lastDash := false
	for _, r := range strings.ToLower(resourceName) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			lastDash = false
		} else if !lastDash && b.Len() > 0 {
			b.WriteByte('-')
			lastDash = true
		}
	}
	return strings.Trim(b.String(), "-")
}
