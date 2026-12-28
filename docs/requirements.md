# kluster — MVP Requirements Document (`requirements.md`)

> A lightweight, Kubernetes-native homelab dashboard that **automatically discovers** services running in your cluster—eliminating manual YAML editing whenever you deploy a new app.

---

## 1. Product Vision & Problem Statement

**Current Pain Point:** Dashboards like Flame require manually adding and maintaining every application entry (URL, name, icon, category). In a fast-moving homelab Kubernetes cluster running apps like Headlamp, Longhorn, KubeVirt Manager, Trilio, Pi-hole, Immich, Jellyfin, qBittorrent, and code-server, entries quickly go stale or get forgotten.

**Goal:** Build a self-hosted, single-binary/container dashboard deployed inside Kubernetes that watches the cluster API in real time, automatically surfaces exposed web applications, and still supports optional overrides (custom names, icons, grouping) via standard Kubernetes annotations plus a small static list for external bookmarks (e.g., Router, GitHub, YouTube).

---

## 2. Target User & Context

- **User:** Homelab operator / Kubernetes engineer running a local cluster (e.g., `*.lab.local` domains and NodePort services like `uno.lab.local:30677`).
- **Deployment Target:** Always hosted inside Kubernetes (single Deployment + Service + Ingress/HTTPRoute + read-only RBAC).
- **Vibe-Coding Priority:** Clean architecture, minimal dependencies, fast local iteration, and clear separation between cluster discovery and UI rendering.

---

## 3. Core MVP Scope (Must-Haves)

### 3.1 Kubernetes Auto-Discovery Engine
The backend must connect to the Kubernetes API using **in-cluster config** (with automatic fallback to local `kubeconfig` for dev/vibe coding) and watch the following resources:

1. **Ingress (`networking.k8s.io/v1`)** — Primary discovery source
   - Extract hostnames (`spec.rules[].host`) and paths (`spec.rules[].http.paths[].path`).
   - Detect TLS status (`spec.tls`) to build the correct `https://` vs `http://` URL.
2. **Gateway API HTTPRoute (`gateway.networking.k8s.io/v1`)** *(optional toggle)*
   - Extract `spec.hostnames[]` if Gateway API is used alongside or instead of Ingress.
3. **Services (`v1`) with `NodePort` or `LoadBalancer`**
   - Surface apps exposed directly via NodePort (e.g., Headlamp on `:30677`, Longhorn on `:31044`, KubeVirt Manager on `:30465`, Trilio on `:30215`).
   - Allow configuring a default node hostname/IP fallback via environment variable (e.g., `DEFAULT_NODE_HOST=uno.lab.local`) for NodePort URL construction.

**Real-Time Updates:**
- Use Kubernetes **Informers / Watch API** so new, updated, or deleted services appear/disappear on the dashboard within seconds—without polling loops or restarting the pod.

### 3.2 Annotation-Based Customization & Filtering
Applications should work **out of the box with zero configuration**, while allowing opt-in/opt-out and polish via standard Kubernetes annotations:

| Annotation Key | Purpose | Default Behavior |
|---|---|---|
| `kluster.io/enable` | `"true"` or `"false"` — explicitly show or hide a resource | Auto-include all Ingresses & labeled NodePorts (or configurable default) |
| `kluster.io/name` | Human-readable display title | Formatted resource name (e.g., `kubevirt-manager` → `Kubevirt Manager`) |
| `kluster.io/group` | Category/section header (e.g., `Infrastructure`, `Media`, `Dev`) | Kubernetes `namespace` name |
| `kluster.io/icon` | Icon slug (e.g., `mdi:jellyfin`, `selfhst:immich`, or URL) | Generic app icon or auto-matched by app name |
| `kluster.io/description` | Short subtitle shown under the app name | Derived URL/host (e.g., `immich.lab.local`) |
| `kluster.io/url` | Override generated URL | Auto-generated from Ingress/Service |
| `kluster.io/order` | Numeric sort order within a group | Alphabetical by display name |

**Namespace Filtering:**
- Support environment variables `WATCH_NAMESPACES` (comma-separated allowlist, empty = all) and `IGNORE_NAMESPACES` (e.g., `kube-system,kube-public` by default, unless explicitly annotated with `kluster.io/enable: "true"`).

### 3.3 Static / External Config (Bookmarks & Non-K8s Devices)
Since some items live outside the cluster (e.g., D-Link Router at `dlinkrouter.local`, or web bookmarks like GitHub, DuckDuckGo, YouTube, Coursera):
- Mount a single **ConfigMap** (e.g., `/config/static.yaml`) containing:
  - **Custom Apps:** Non-Kubernetes local services (Router, NAS, Proxmox).
  - **Bookmarks:** Grouped external links (Homelab, Web, Courses & Games).
- Reload `static.yaml` automatically on file change (no pod restart required).

### 3.4 Dashboard UI & UX
- **Header:** Greeting + current date/time + instant keyboard-focused search bar (`/` or `Cmd/Ctrl+K` to filter apps and bookmarks live).
- **Applications Grid:**
  - Grouped by category (`kluster.io/group` or namespace) with clean cards showing: icon, app name, URL/subtitle, and subtle live health indicator dot (green/red/unknown).
  - Clicking a card opens the app (configurable: same tab vs new tab).
- **Bookmarks Section:** Compact multi-column link groups below the applications grid (matching Flame's clean layout).
- **Theme:** Dark mode by default (sleek slate/charcoal palette) with optional light mode toggle.
- **Responsive:** Clean layout on desktop widescreen, laptop, and mobile.

### 3.5 Lightweight Health Check (Optional in MVP+)
- Background worker performs periodic HTTP `HEAD`/`GET` checks (e.g., every 60s, short 3s timeout, TLS verify configurable) on discovered URLs to show an online/offline status dot.
- Must **never** block initial dashboard rendering.

---

## 4. Non-Functional Requirements

- **Security (Least Privilege):**
  - Strictly **read-only** Kubernetes `ClusterRole` (`get`, `list`, `watch` on `ingresses`, `services`, `namespaces`, and optionally `httproutes`).
  - No write access, no Secrets access, no Exec access.
- **Performance & Footprint:**
  - Low memory footprint (target **< 64 MB RAM** idle) and fast startup (**< 2 seconds**).
  - Single container image running as a non-root user.
- **Zero Database:**
  - All state lives in memory (synced from K8s Watch API) + one optional ConfigMap (`static.yaml`). No Postgres, SQLite, or PersistentVolumeClaim required.
- **Resilience:**
  - Graceful reconnect if the Kubernetes API server temporarily restarts or drops the watch stream.
  - Expose `/healthz` and `/readyz` endpoints for Kubernetes liveness/readiness probes.

---

## 5. Suggested Architecture (Vibe-Coding Friendly)

Pick a stack that compiles to a single lightweight container:

- **Backend (Recommended):** **Go** using `k8s.io/client-go` (SharedIndexInformer) + `net/http`.
- **Frontend:**
  - Minimal embedded SPA compiled to static assets and served directly by the backend binary via `embed.FS`.
  - Fetches normalized state from a single JSON endpoint: `GET /api/dashboard` (and optionally Server-Sent Events `GET /api/events` for instant UI updates).
- **Icons:** Use a lightweight icon CDN or bundled icon pack (e.g., Dashboard Icons / `selfh.st/icons` / Lucide icons) with clean fallback initials.

### Minimal API Contract

`GET /api/dashboard`

```json
{
  "generatedAt": "2026-12-25T18:30:00Z",
  "apps": [
    {
      "id": "default/immich",
      "name": "Immich",
      "url": "https://immich.lab.local",
      "displayUrl": "immich.lab.local",
      "group": "Media",
      "icon": "immich",
      "source": "ingress",
      "namespace": "default",
      "status": "up"
    }
  ],
  "bookmarks": [
    {
      "group": "Homelab",
      "items": [
        { "name": "Kubernetes docs", "url": "https://kubernetes.io/docs/", "icon": "kubernetes" }
      ]
    }
  ]
}
```

---

## 6. Kubernetes Deployment Manifests Needed

The repository should include a `deploy/` folder (and optionally a Helm chart later) with:

- `serviceaccount.yaml` — Dedicated `ServiceAccount` (`kluster`).
- `clusterrole.yaml` & `clusterrolebinding.yaml` — Read-only permissions for `services`, `ingresses`, `namespaces` (and `httproutes`).
- `configmap.yaml` — Optional `static.yaml` for bookmarks and external devices (e.g., router).
- `deployment.yaml` — Single replica, resource limits, `/healthz` & `/readyz` probes, env vars (`DEFAULT_NODE_HOST`, `IGNORE_NAMESPACES`, `DISCOVERY_MODE`).
- `service.yaml` & `ingress.yaml` — Expose at `http://dash.lab.local` (or replace `flame.lab.local`).

---

## 7. Explicit Out-of-Scope (Not in MVP)

- Authentication / user login / multi-user profiles (rely on Ingress/Tailscale/Twingate/Authelia if needed).
- Editing Kubernetes resources or editing bookmarks through the web UI.
- Built-in widgets (CPU/RAM graphs, weather, RSS feeds, Pi-hole live stats) — save for v2.
- Multi-cluster aggregation (single cluster only for MVP).

---

## 8. MVP Acceptance Criteria

- Running `kubectl apply -f deploy/` starts the dashboard with no manual app configuration and no PVC.
- All existing Ingress-backed apps (e.g., Immich, Jellyfin, qBittorrent, code-server, Pi-hole) appear automatically on first load.
- Deploying a new test Ingress or annotated NodePort Service causes it to appear in the UI automatically within 5 seconds without restarting the dashboard.
- Adding `kluster.io/enable: "false"` hides a service immediately.
- Adding `kluster.io/name`, `kluster.io/group`, and `kluster.io/icon` updates the card live.
- Deleting the test Ingress removes it from the UI automatically.
- Non-cluster links (e.g., Router, GitHub, YouTube) render cleanly from the mounted `static.yaml` ConfigMap.
- Typing in the search bar filters both discovered apps and bookmarks instantaneously.
