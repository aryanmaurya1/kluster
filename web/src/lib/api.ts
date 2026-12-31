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
  lastActiveAt?: string;
  sleepingSince?: string;
  wakingSince?: string;
  wakePhase?: string;
  wakeError?: string;
  estimatedMemMB?: number;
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

export async function pinApp(id: string, pinned: boolean): Promise<void> {
  await postJSON('api/apps/pin', { id, pinned });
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
  if (!mb || mb <= 0) return '';
  if (mb >= 1024) {
    const gb = mb / 1024;
    return `${gb >= 10 ? gb.toFixed(0) : gb.toFixed(1)} GB`;
  }
  return `${Math.round(mb)} MB`;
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
