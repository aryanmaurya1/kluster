# kluster

<p align="left">
  <img src="web/public/icon.svg" alt="kluster logo" width="64" height="64">
</p>

A lightweight, Kubernetes-native homelab dashboard that **automatically discovers** applications running in your cluster and serves an embedded Svelte web UI from a single binary—no database or manual app YAML required.

---

## Features

- **Kubernetes Auto-Discovery:** Watches `Ingress` (`networking.k8s.io/v1`), `NodePort` / `LoadBalancer` `Service` (`v1`), and optional Gateway API `HTTPRoute` (`gateway.networking.k8s.io/v1`) resources using `SharedIndexInformer` (in-cluster config with automatic local `kubeconfig` fallback).
- **Real-Time UI Updates:** Streams state changes over Server-Sent Events (`GET /api/events`) so newly deployed, updated, or deleted apps appear/disappear within seconds without page reloads or pod restarts.
- **Annotation-Based Customization:** Works out of the box with zero configuration, with optional `kluster.io/*` annotations to override names, groups, icons, descriptions, URLs, sort order, or visibility.
- **Static Apps & Bookmarks (`static.yaml`):** Mount a `ConfigMap` for non-Kubernetes devices (router, NAS, Proxmox) and grouped external bookmarks, with automatic live reload when `static.yaml` changes.
- **Background Health Checks:** Optional non-blocking `HEAD`/`GET` probe worker shows live `up` / `down` / `unknown` status dots on app cards.
- **Fast, Responsive UI:** Dark mode by default with light mode toggle, `/` or `Cmd/Ctrl+K` instant search across apps and bookmarks, same-tab/new-tab link toggle, and icon support (`selfhst:`, `mdi:`, Dashboard Icons, direct URL, or initials fallback).
- **Least-Privilege & Lightweight:** Runs as a non-root user (`10001`) with a strictly read-only `ClusterRole`, zero database/PVC, and `/healthz` + `/readyz` Kubernetes probes.

---

## Requirements

- Go `1.27+`
- Node.js `22+` and `npm`

---

## Configuration

| Variable | Default | Description |
| --- | --- | --- |
| `LISTEN_ADDR` | `:8080` | HTTP listen address |
| `DEFAULT_NODE_HOST` | `""` | Hostname or IP used to construct `NodePort` service URLs (e.g. `uno.lab.local`) |
| `WATCH_NAMESPACES` | `""` (all) | Comma-separated namespace allowlist |
| `IGNORE_NAMESPACES` | `kube-system,kube-public` | Comma-separated namespaces to exclude unless `kluster.io/enable: "true"` is set |
| `DISCOVERY_MODE` | `ingress,service` | Comma-separated resources to watch (`ingress`, `service`, `httproute`, or `all`) |
| `STATIC_CONFIG_PATH` | `/config/static.yaml` | Path to optional static apps and bookmarks YAML file |
| `HEALTH_CHECK_ENABLED` | `true` | Enable background HTTP health checks |
| `HEALTH_CHECK_INTERVAL` | `60s` | Interval between background health check sweeps |
| `HEALTH_CHECK_TIMEOUT` | `3s` | Per-app HTTP probe timeout |
| `HEALTH_CHECK_INSECURE_SKIP_VERIFY` | `false` | Skip TLS certificate verification for self-signed homelab HTTPS apps |

---

## Kubernetes Annotations

| Annotation | Purpose | Default Behavior |
| --- | --- | --- |
| `kluster.io/enable` | `"true"` or `"false"` to force-include or hide a resource | Included unless filtered by namespace rules |
| `kluster.io/name` | Custom card title | Formatted resource name (e.g. `kubevirt-manager` → `Kubevirt Manager`) |
| `kluster.io/group` | Category/section header | Kubernetes `namespace` |
| `kluster.io/icon` | Icon slug (`immich`, `selfhst:kubevirt`, `mdi:router-wireless`) or URL | Derived from resource name with initials fallback |
| `kluster.io/description` | Subtitle shown under the app name | Derived host/path (`displayUrl`) |
| `kluster.io/url` | Override generated URL | Auto-built from Ingress/Service/HTTPRoute |
| `kluster.io/order` | Numeric sort order within a group | Alphabetical by display name |

Example `Ingress` with optional annotations:

```yaml
apiVersion: networking.k8s.io/v1
kind: Ingress
metadata:
  name: immich-web
  namespace: media
  annotations:
    kluster.io/name: "Immich"
    kluster.io/group: "Media"
    kluster.io/icon: "immich"
    kluster.io/order: "1"
spec:
  rules:
    - host: immich.lab.local
      http:
        paths:
          - path: /
            pathType: Prefix
            backend:
              service:
                name: immich
                port:
                  number: 2283
```

---

## Static Configuration (`static.yaml`)

Use `static.yaml` (mounted via [deploy/configmap.yaml](deploy/configmap.yaml)) for external homelab devices and bookmarks:

```yaml
customApps:
  - name: Router
    url: http://dlinkrouter.local
    group: Infrastructure
    icon: mdi:router-wireless
    description: D-Link Router
    order: 1
bookmarks:
  - group: Homelab
    items:
      - name: Kubernetes Docs
        url: https://kubernetes.io/docs/
        icon: kubernetes
  - group: Web
    items:
      - name: GitHub
        url: https://github.com
        icon: github
```

Updates to the `ConfigMap` are picked up automatically without restarting the pod.

---

## Kubernetes Deployment

1. Build and push the container image using the multi-stage [Dockerfile](Dockerfile):

   ```bash
   docker build -t aryanmaurya1/kluster:latest .
   docker push aryanmaurya1/kluster:latest
   ```

2. Review [deploy/deployment.yaml](deploy/deployment.yaml), [deploy/configmap.yaml](deploy/configmap.yaml), and [deploy/ingress.yaml](deploy/ingress.yaml) (e.g. `DEFAULT_NODE_HOST` and ingress hostname), then apply the manifests:

   ```bash
   kubectl apply -f deploy/
   ```

   This creates:
   - [deploy/serviceaccount.yaml](deploy/serviceaccount.yaml) — `kluster` ServiceAccount
   - [deploy/clusterrole.yaml](deploy/clusterrole.yaml) & [deploy/clusterrolebinding.yaml](deploy/clusterrolebinding.yaml) — strictly read-only RBAC (`get`, `list`, `watch` on `services`, `namespaces`, `ingresses`, `httproutes`)
   - [deploy/configmap.yaml](deploy/configmap.yaml) — optional `static.yaml`
   - [deploy/deployment.yaml](deploy/deployment.yaml) — non-root Deployment with `/healthz` and `/readyz` probes
   - [deploy/service.yaml](deploy/service.yaml) & [deploy/ingress.yaml](deploy/ingress.yaml) — ClusterIP Service and Ingress

---

## Local Development & Build

### Build Single Binary

```bash
npm --prefix web install
npm --prefix web run build
go build -o kluster .
./kluster
```

Then open `http://localhost:8080`. If you have a local `kubeconfig`, `kluster` automatically discovers services from that cluster; otherwise it runs in static-only mode using `STATIC_CONFIG_PATH`.

### Dev Servers

Run the Go backend:

```bash
STATIC_CONFIG_PATH=./static.yaml go run .
```

In another terminal, run the Vite dev server (proxies `/api` to `127.0.0.1:8080`):

```bash
npm --prefix web install
npm --prefix web run dev
```

### Tests & Checks

```bash
npm --prefix web run check
go test ./...
```

---

## API & Probe Endpoints

- `GET /api/dashboard` — Normalized JSON snapshot (`generatedAt`, `apps`, `bookmarks`)
- `GET /api/events` — Server-Sent Events (`event: update`) stream for real-time UI updates
- `GET /healthz` / `GET /api/health` — Liveness probe (`200 OK`)
- `GET /readyz` — Readiness probe (`200 OK` after initial Kubernetes informer cache sync, `503` before)
- `GET /api/status` — Server runtime metadata
