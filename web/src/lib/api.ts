export type AppStatus = 'up' | 'down' | 'unknown';
export type AppSource = 'ingress' | 'service' | 'httproute' | 'static';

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
