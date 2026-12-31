export type AppStatus = 'up' | 'down' | 'unknown' | 'sleeping' | 'waking';
export type AppSource = 'ingress' | 'service' | 'httproute' | 'static';

export interface SleepInfo {
  enabled: boolean;
  targetKind?: string;
  targetNamespace?: string;
  targetName?: string;
  desiredReplicas: number;
  readyReplicas: number;
  restoreReplicas?: number;
  idleTimeoutSec: number;
  idleRemainingSec?: number;
  pinned: boolean;
  pinnedUntil?: string;
  sleepSchedule?: string;
  inQuietHours?: boolean;
  lastActiveAt?: string;
  sleepingSince?: string;
  wakingSince?: string;
  wakePhase?: string;
  wakeError?: string;
  estimatedMemMB?: number;
  measuredMemMB?: number;
}

export interface NodeMetric {
  name: string;
  ready: boolean;
  cpuMillis: number;
  cpuCapacityMillis: number;
  cpuPercent: number;
  memUsedMB: number;
  memCapacityMB: number;
  memPercent: number;
  podCount: number;
}

export interface AppMetrics {
  cpuMillis: number;
  memoryMB: number;
  podCount: number;
  readyPods: number;
  restarts: number;
  podStatus?: string;
  podName?: string;
}

export interface PodDiagnostic {
  name: string;
  phase: string;
  ready: boolean;
  restarts: number;
  waitingReason?: string;
  lastTerminatedReason?: string;
  nodeName?: string;
  startedAt?: string;
  containers: string[];
}

export interface EventDiagnostic {
  type: string;
  reason: string;
  message: string;
  count: number;
  lastSeen?: string;
}

export interface AppDiagnostics {
  appId: string;
  targetKind?: string;
  targetNamespace?: string;
  targetName?: string;
  desiredReplicas: number;
  readyReplicas: number;
  canRestart: boolean;
  selectedPod?: string;
  selectedContainer?: string;
  pods: PodDiagnostic[];
  events: EventDiagnostic[];
  logLines: string[];
  logError?: string;
}

export interface WakeProgress {
  appId: string;
  appName: string;
  appIcon?: string;
  targetUrl: string;
  targetKind?: string;
  targetRef?: string;
  status: AppStatus;
  ready: boolean;
  phase: string;
  podName?: string;
  podPhase?: string;
  events?: string[];
  logLines?: string[];
  elapsedSec: number;
  error?: string;
}

export interface App {
  id: string;
  name: string;
  url: string;
  displayUrl: string;
  group: string;
  icon?: string;
  description?: string;
  order?: number;
  source: AppSource;
  sourceDetail?: string;
  resourceName?: string;
  targetService?: string;
  nodePort?: number;
  namespace?: string;
  status: AppStatus;
  latencyMs?: number;
  annotations?: Record<string, string>;
  discoveryReason?: string;
  discoveredAt?: string;
  scaledToZero?: boolean;
  sleep?: SleepInfo;
  metrics?: AppMetrics;
}

export interface BookmarkItem {
  name: string;
  url: string;
  icon?: string;
}

export interface BookmarkGroup {
  group: string;
  items: BookmarkItem[];
}

export interface ClusterSummary {
  clusterName: string;
  nodeCount: number;
  namespaceCount: number;
  totalApps: number;
  onlineApps: number;
  offlineApps: number;
  sleepingApps: number;
  wakingApps: number;
  sleepEnabled: boolean;
  savedMemoryMB?: number;
  ingressCount: number;
  nodePortCount: number;
  staticCount: number;
}

export interface DashboardState {
  generatedAt: string;
  summary: ClusterSummary;
  nodes: NodeMetric[];
  apps: App[];
  bookmarks: BookmarkGroup[];
}

const DEFAULT_SUMMARY: ClusterSummary = {
  clusterName: 'homelab',
  nodeCount: 0,
  namespaceCount: 0,
  totalApps: 0,
  onlineApps: 0,
  offlineApps: 0,
  sleepingApps: 0,
  wakingApps: 0,
  sleepEnabled: false,
  savedMemoryMB: 0,
  ingressCount: 0,
  nodePortCount: 0,
  staticCount: 0,
};

function normalizeState(data: Partial<DashboardState>): DashboardState {
  return {
    generatedAt: data.generatedAt ?? new Date().toISOString(),
    summary: { ...DEFAULT_SUMMARY, ...(data.summary ?? {}) },
    nodes: data.nodes ?? [],
    apps: data.apps ?? [],
    bookmarks: data.bookmarks ?? [],
  };
}

export async function fetchDashboard(): Promise<DashboardState> {
  const res = await fetch('api/dashboard');
  const text = await res.text();
  let data: Partial<DashboardState> & { error?: string };
  try {
    data = JSON.parse(text);
  } catch {
    throw new Error(`HTTP ${res.status}: ${text || res.statusText}`);
  }
  if (!res.ok) {
    throw new Error(data.error || `HTTP ${res.status}`);
  }
  return normalizeState(data);
}

export function subscribeDashboardEvents(
  onUpdate: (state: DashboardState) => void,
  onStatusChange?: (connected: boolean) => void
): () => void {
  const source = new EventSource('api/events');

  source.addEventListener('open', () => {
    onStatusChange?.(true);
  });

  source.addEventListener('update', (event) => {
    try {
      const parsed = JSON.parse((event as MessageEvent).data) as Partial<DashboardState>;
      onUpdate(normalizeState(parsed));
      onStatusChange?.(true);
    } catch {
      // Ignore malformed SSE payloads and keep stream alive.
    }
  });

  source.addEventListener('error', () => {
    onStatusChange?.(false);
  });

  return () => {
    source.close();
  };
}

async function postJSON<T>(url: string, body: unknown): Promise<T> {
  const res = await fetch(url, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(body),
  });
  const text = await res.text();
  let parsed: (T & { error?: string }) | null = null;
  try {
    parsed = JSON.parse(text) as T & { error?: string };
  } catch {
    if (!res.ok) {
      throw new Error(`HTTP ${res.status}: ${text || res.statusText}`);
    }
  }
  if (!res.ok) {
    throw new Error(parsed?.error || `HTTP ${res.status}`);
  }
  return (parsed ?? ({} as T)) as T;
}

export async function wakeApp(id: string): Promise<void> {
  await postJSON('api/apps/wake', { id });
}

export async function sleepApp(id: string): Promise<void> {
  await postJSON('api/apps/sleep', { id });
}

export async function pinApp(id: string, pinned: boolean, durationSec = 0): Promise<void> {
  await postJSON('api/apps/pin', { id, pinned, durationSec });
}

export async function setAppIdle(id: string, idle: string): Promise<void> {
  await postJSON('api/apps/idle', { id, idle });
}

export async function sleepGroup(group?: string, all = false): Promise<{ slept: string[]; skipped: string[] }> {
  return postJSON('api/apps/sleep-group', { group: group ?? '', all });
}

export async function restartApp(id: string): Promise<{ target?: string }> {
  return postJSON('api/apps/restart', { id });
}

export async function fetchAppDiagnostics(
  id: string,
  pod = '',
  container = '',
  tail = 100
): Promise<AppDiagnostics> {
  const params = new URLSearchParams({ id, tail: String(tail) });
  if (pod) params.set('pod', pod);
  if (container) params.set('container', container);
  const res = await fetch(`api/apps/diagnostics?${params.toString()}`);
  const text = await res.text();
  let parsed: (AppDiagnostics & { error?: string }) | null = null;
  try {
    parsed = JSON.parse(text) as AppDiagnostics & { error?: string };
  } catch {
    throw new Error(`HTTP ${res.status}: ${text || res.statusText}`);
  }
  if (!res.ok || !parsed) {
    throw new Error(parsed?.error || `HTTP ${res.status}`);
  }
  return {
    ...parsed,
    pods: parsed.pods ?? [],
    events: parsed.events ?? [],
    logLines: parsed.logLines ?? [],
  };
}

export function subscribeAppLogStream(
  id: string,
  pod: string,
  container: string,
  onLine: (line: string) => void,
  onError?: (err: string) => void
): () => void {
  const params = new URLSearchParams({ id, tail: '60' });
  if (pod) params.set('pod', pod);
  if (container) params.set('container', container);

  const source = new EventSource(`api/apps/logs/stream?${params.toString()}`);

  source.addEventListener('log', (event) => {
    try {
      const parsed = JSON.parse((event as MessageEvent).data) as { line?: string };
      if (typeof parsed.line === 'string') {
        onLine(parsed.line);
      }
    } catch {
      // Ignore malformed SSE lines.
    }
  });

  source.addEventListener('logerror', (event) => {
    try {
      const parsed = JSON.parse((event as MessageEvent).data) as { error?: string };
      if (parsed.error) onError?.(parsed.error);
    } catch {
      onError?.('Log stream error');
    }
  });

  source.addEventListener('error', () => {
    onError?.('Log stream disconnected');
  });

  return () => {
    source.close();
  };
}

export function subscribeWakeEvents(
  appId: string,
  onProgress: (progress: WakeProgress) => void,
  onError?: (err: string) => void
): () => void {
  const source = new EventSource(`api/wake/events?id=${encodeURIComponent(appId)}`);

  source.addEventListener('progress', (event) => {
    try {
      const parsed = JSON.parse((event as MessageEvent).data) as WakeProgress;
      onProgress(parsed);
    } catch {
      // Ignore malformed payloads.
    }
  });

  source.addEventListener('error', () => {
    onError?.('Connection to kluster interrupted; retrying...');
  });

  return () => {
    source.close();
  };
}

export function buildWakePageHref(app: App): string {
  const params = new URLSearchParams();
  params.set('app', app.id);
  if (app.url) {
    params.set('return', app.url);
  }
  return `wake?${params.toString()}`;
}

export function isSafeHttpUrl(raw: string | null | undefined): string {
  if (!raw) return '';
  try {
    const parsed = new URL(raw);
    if (parsed.protocol === 'http:' || parsed.protocol === 'https:') {
      return parsed.toString();
    }
  } catch {
    // Reject malformed URLs.
  }
  return '';
}

export function formatMemoryMB(mb: number | undefined): string {
  if (!mb || mb <= 0) return '0 MB';
  if (mb >= 1024) {
    const gb = mb / 1024;
    return `${gb >= 10 ? gb.toFixed(0) : gb.toFixed(1)} GB`;
  }
  return `${Math.round(mb)} MB`;
}

export function formatCpuMillis(millis: number | undefined): string {
  if (!millis || millis <= 0) return '0m';
  if (millis >= 1000) {
    return `${(millis / 1000).toFixed(2)} cores`;
  }
  return `${Math.round(millis)}m`;
}

export function formatDurationSec(sec: number | undefined): string {
  if (!sec || sec <= 0) return '<1m';
  const totalMin = Math.floor(sec / 60);
  if (totalMin < 1) return `${sec}s`;
  if (totalMin < 60) return `${totalMin}m`;
  const hrs = Math.floor(totalMin / 60);
  const remMin = totalMin % 60;
  return remMin > 0 ? `${hrs}h ${remMin}m` : `${hrs}h`;
}

export function formatRemainingUntil(iso: string | undefined): string {
  if (!iso) return '';
  const diffSec = Math.floor((Date.parse(iso) - Date.now()) / 1000);
  if (Number.isNaN(diffSec) || diffSec <= 0) return 'expiring';
  return `${formatDurationSec(diffSec)} left`;
}
