# kluster — MVP Implementation Tasks (`tasks.md`)

> Ordered implementation roadmap derived from [requirements.md](file:///root/kluster/docs/requirements.md) to take `kluster` from its current Go + Svelte scaffold to a working MVP.

---

## Dependency Order Overview

```text
Phase 1: Core Domain Models & Config
   ├──► Phase 2: Kubernetes Auto-Discovery & Annotation Engine
   ├──► Phase 3: Static Config (`static.yaml`) & Live Reload
   └──► Phase 4: HTTP API, SSE Events & Probe Endpoints
           ├──► Phase 5: Background Health Check Worker (MVP+)
           └──► Phase 6: Frontend Dashboard UI (Svelte SPA)
                   └──► Phase 7: Containerization & K8s Deployment Manifests
                           └──► Phase 8: Testing & MVP Acceptance Verification
```

---

## Phase 1: Core Domain Models & Configuration

**Goal:** Establish shared data structures, environment configuration, and in-memory state store before wiring up discovery or HTTP handlers.

- [x] **1.1 Define configuration loader** (`internal/config/`)
  - Parse environment variables with sensible defaults:
    - `LISTEN_ADDR` (default `:8080`)
    - `DEFAULT_NODE_HOST` (fallback hostname/IP for `NodePort` URLs)
    - `WATCH_NAMESPACES` (comma-separated allowlist; empty = all)
    - `IGNORE_NAMESPACES` (default `kube-system,kube-public`)
    - `DISCOVERY_MODE` (e.g., Ingress, Service, optional Gateway API `HTTPRoute` toggle)
    - `STATIC_CONFIG_PATH` (default `/config/static.yaml`)
    - Health check settings (enable/disable, interval e.g. `60s`, timeout e.g. `3s`, TLS skip-verify)
- [x] **1.2 Define normalized domain types** (`internal/model/`)
  - `App` struct matching the `/api/dashboard` contract (`id`, `name`, `url`, `displayUrl`, `group`, `icon`, `description`, `order`, `source`, `namespace`, `status`).
  - `BookmarkGroup` and `BookmarkItem` structs (`group`, `items[]` with `name`, `url`, `icon`).
  - `DashboardState` response struct (`generatedAt`, `apps`, `bookmarks`).
- [x] **1.3 Build thread-safe in-memory store** (`internal/store/`)
  - Store discovered K8s apps, static custom apps, static bookmarks, and health statuses with `sync.RWMutex`.
  - Provide deterministic sorting (by `group`, then `kluster.io/order`, then alphabetical `name`) and a snapshot method for `GET /api/dashboard`.
  - Emit change notifications (e.g., pub/sub channel) so SSE clients receive updates immediately.

---

## Phase 2: Kubernetes Auto-Discovery & Annotation Engine

**Goal:** Connect to the Kubernetes API and surface Ingresses, Services, and optional HTTPRoutes in real time using Informers.

- [x] **2.1 Add Kubernetes client dependencies** ([go.mod](file:///root/kluster/go.mod))
  - Add `k8s.io/client-go`, `k8s.io/api`, `k8s.io/apimachinery` (and `sigs.k8s.io/gateway-api` if Gateway API `HTTPRoute` is enabled).
- [x] **2.2 Implement K8s client initialization** (`internal/k8s/client.go`)
  - Attempt `rest.InClusterConfig()` first; fall back automatically to local `kubeconfig` (`~/.kube/config` or `KUBECONFIG`) for local development.
- [x] **2.3 Implement annotation & namespace filtering logic** (`internal/k8s/mapper.go`)
  - Namespace filter: enforce `WATCH_NAMESPACES` and `IGNORE_NAMESPACES`, unless the resource explicitly sets `kluster.io/enable: "true"`.
  - Annotation parser for `kluster.io/*`:
    - `kluster.io/enable` (`"true"` / `"false"`)
    - `kluster.io/name` (fallback: formatted resource name, e.g. `kubevirt-manager` → `Kubevirt Manager`)
    - `kluster.io/group` (fallback: Kubernetes `namespace`)
    - `kluster.io/icon` (slug or URL; fallback: auto-matched by app name or generic icon)
    - `kluster.io/description` (fallback: derived host/URL)
    - `kluster.io/url` (override generated URL)
    - `kluster.io/order` (numeric sort order within group)
- [x] **2.4 Implement Informer-based watchers** (`internal/k8s/watcher.go`)
  - **Ingress (`networking.k8s.io/v1`):** Extract `spec.rules[].host`, `spec.rules[].http.paths[].path`, and `spec.tls` (`https://` vs `http://`).
  - **Service (`v1`):** Watch `NodePort` and `LoadBalancer` services; build `NodePort` URLs using `DEFAULT_NODE_HOST` and `LoadBalancer` URLs from `status.loadBalancer.ingress`.
  - **HTTPRoute (`gateway.networking.k8s.io/v1`)** *(optional toggle)*: Extract `spec.hostnames[]`.
  - Wire `AddFunc`, `UpdateFunc`, and `DeleteFunc` on `SharedIndexInformer` to update the in-memory store within seconds.
  - Ensure graceful reconnect on API server restarts/watch drops and track informer cache sync status for `/readyz`.

---

## Phase 3: Static Config (`static.yaml`) & Live Reload

**Goal:** Support non-Kubernetes devices and external bookmarks via a mounted ConfigMap that reloads without restarting the pod.

- [x] **3.1 Define YAML schema & parser** (`internal/static/`)
  - Add YAML dependency (e.g., `gopkg.in/yaml.v3`).
  - Parse `customApps` (non-K8s devices like Router, NAS, Proxmox) and `bookmarks` (grouped external links like Homelab, Web, Courses & Games).
  - Gracefully handle missing `/config/static.yaml` so the app runs cleanly with zero static config.
- [x] **3.2 Implement live file-watcher** (`internal/static/watcher.go`)
  - Watch `STATIC_CONFIG_PATH` (e.g., via `fsnotify` or ConfigMap symlink-aware polling/watch) so `kubectl apply` ConfigMap updates reload automatically into the in-memory store.

---

## Phase 4: HTTP API, SSE Events & Probe Endpoints

**Goal:** Expose the normalized dashboard state, real-time update stream, and Kubernetes health probes from [internal/api/handlers.go](file:///root/kluster/internal/api/handlers.go) and [main.go](file:///root/kluster/main.go).

- [x] **4.1 Implement `GET /api/dashboard`**
  - Return normalized JSON matching the API contract (`generatedAt`, `apps`, `bookmarks`).
- [x] **4.2 Implement `GET /api/events` (SSE)**
  - Stream real-time update notifications to connected browser clients whenever K8s Informers, `static.yaml`, or health checks update the store.
- [x] **4.3 Implement `/healthz` and `/readyz` probes**
  - `/healthz`: Liveness probe returning `200 OK` when the HTTP server is alive.
  - `/readyz`: Readiness probe returning `200 OK` once initial K8s Informer caches have synced (`503` before ready).
- [x] **4.4 Wire lifecycle & graceful shutdown** ([main.go](file:///root/kluster/main.go))
  - Start config loader, in-memory store, K8s watcher, static config watcher, and optional health checker with a shared `context.Context` cancelled on `SIGINT`/`SIGTERM`.

---

## Phase 5: Lightweight Health Check Worker (Optional MVP+)

**Goal:** Periodically verify reachability of discovered apps without ever blocking initial dashboard rendering.

- [x] **5.1 Implement background probe worker** (`internal/health/`)
  - Run periodic HTTP `HEAD`/`GET` checks (e.g., every `60s`, `3s` timeout, configurable `InsecureSkipVerify`).
  - Update each app's `status` (`up`, `down`, `unknown`) in the in-memory store asynchronously.
  - Trigger store change notifications only when an app's status changes.

---

## Phase 6: Frontend Dashboard UI (Svelte SPA)

**Goal:** Build the clean, responsive dashboard in [web/](file:///root/kluster/web/) matching the requirements and [sample_mockups/](file:///root/kluster/sample_mockups/).

- [x] **6.1 Fetch & subscribe to backend state**
  - Load initial state from `GET /api/dashboard` and subscribe to `GET /api/events` (with automatic reconnect) for live updates without page reload.
- [x] **6.2 Header & Instant Search**
  - Display greeting + current date/time.
  - Implement search bar focused via `/` or `Cmd/Ctrl+K` that filters both apps and bookmarks instantaneously.
- [x] **6.3 Applications Grid**
  - Group app cards by `group` (`kluster.io/group` or namespace).
  - Render icon (Dashboard Icons / `selfh.st/icons` / Lucide with clean fallback initials), display name, subtitle/URL, and live status indicator dot (`up`/`down`/`unknown`).
  - Support configurable link opening behavior (same tab vs new tab).
- [x] **6.4 Bookmarks Section**
  - Render compact multi-column bookmark link groups below the applications grid.
- [x] **6.5 Theme & Responsive Layout**
  - Dark mode default (slate/charcoal palette) with persistent light mode toggle.
  - Verify responsive layout across desktop widescreen, laptop, and mobile viewports.
- [x] **6.6 Build & embed static assets**
  - Ensure `npm run build` outputs to `web/dist` so `//go:embed web/dist` in [main.go](file:///root/kluster/main.go) serves the SPA cleanly (including SPA fallback routing).

---

## Phase 7: Containerization & Kubernetes Deployment Manifests

**Goal:** Package `kluster` as a lightweight, non-root single container and provide least-privilege Kubernetes manifests.

- [x] **7.1 Finalize multi-stage `Dockerfile`** ([Dockerfile](file:///root/kluster/Dockerfile))
  - Stage 1: Build Svelte frontend (`web/dist`).
  - Stage 2: Build static Go binary (`CGO_ENABLED=0`).
  - Stage 3: Minimal runtime image (`distroless` or `scratch`/`alpine`) running as a **non-root user**, targeting `< 64 MB` idle RAM and `< 2s` startup.
- [x] **7.2 Organize Kubernetes manifests in `deploy/`** (split from monolithic manifest)
  - `serviceaccount.yaml`: Dedicated `ServiceAccount` (`kluster`).
  - `clusterrole.yaml` & `clusterrolebinding.yaml`: Strictly **read-only** (`get`, `list`, `watch`) on `ingresses`, `services`, `namespaces` (and optionally `httproutes`); no Secrets or write permissions.
  - `configmap.yaml`: Sample `static.yaml` for external devices (e.g., router) and bookmarks.
  - `deployment.yaml`: Single replica, non-root `securityContext`, resource requests/limits, `/healthz` & `/readyz` probes, env vars (`DEFAULT_NODE_HOST`, `IGNORE_NAMESPACES`, `DISCOVERY_MODE`), and `static.yaml` ConfigMap volume mount.
  - `service.yaml` & `ingress.yaml`: Expose dashboard (e.g., `http://dash.lab.local`).

---

## Phase 8: Testing & MVP Acceptance Verification

**Goal:** Validate all functional and non-functional requirements before calling the MVP complete.

- [x] **8.1 Unit tests**
  - Annotation parsing & defaults (`kluster.io/*` overrides, name formatting, sort order).
  - Namespace allowlist/ignorelist logic (including `kluster.io/enable: "true"` override).
  - Ingress TLS/host/path URL construction and NodePort URL construction.
  - `static.yaml` parsing and reload handling.
  - API handler JSON response & probe status codes.
- [x] **8.2 Cluster end-to-end acceptance checks**
  - `kubectl apply -f deploy/` starts `kluster` cleanly with no PVC and no manual app config.
  - Existing Ingress-backed apps appear automatically on first load.
  - Creating a new test Ingress or annotated `NodePort` Service appears in the UI within 5 seconds without pod restart.
  - Setting `kluster.io/enable: "false"` hides a service immediately; setting `kluster.io/name`, `kluster.io/group`, and `kluster.io/icon` updates the card live.
  - Deleting the test Ingress removes it from the UI automatically.
  - External devices and bookmarks render from `static.yaml` and update on ConfigMap change.
  - Search (`/` or `Cmd/Ctrl+K`) filters apps and bookmarks instantaneously.
  - Verify idle memory footprint (`< 64 MB` RAM) and startup time (`< 2s`).
