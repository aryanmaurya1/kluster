<script lang="ts">
  import { onMount } from 'svelte';
  import AppIcon from './lib/AppIcon.svelte';
  import CommandPalette from './lib/CommandPalette.svelte';
  import ServiceInspector from './lib/ServiceInspector.svelte';
  import SettingsModal from './lib/SettingsModal.svelte';
  import WakeSplash from './lib/WakeSplash.svelte';
  import {
    buildWakePageHref,
    fetchDashboard,
    formatMemoryMB,
    sleepGroup,
    subscribeDashboardEvents,
    type App,
    type BookmarkGroup,
    type DashboardState,
  } from './lib/api';
  import { applyTheme, getInitialTheme, type Theme } from './lib/theme';

  const isWakeRoute =
    typeof window !== 'undefined' &&
    window.location.pathname.replace(/\/+$/, '').endsWith('/wake');
  const wakeParams =
    typeof window !== 'undefined' ? new URLSearchParams(window.location.search) : null;
  const wakeAppId = wakeParams?.get('app') ?? '';
  const wakeReturnUrl = wakeParams?.get('return') ?? '';

  const NEW_TAB_KEY = 'kluster-open-new-tab';
  const HIDE_OFFLINE_KEY = 'kluster-hide-offline';

  function readStorage(key: string): string | null {
    try {
      return localStorage.getItem(key);
    } catch {
      return null;
    }
  }

  function writeStorage(key: string, value: string) {
    try {
      localStorage.setItem(key, value);
    } catch {
      // Ignore storage errors when storage is blocked or full.
    }
  }

  let theme = $state<Theme>(getInitialTheme());
  let openInNewTab = $state<boolean>(readStorage(NEW_TAB_KEY) !== 'false');
  let hideOffline = $state<boolean>(readStorage(HIDE_OFFLINE_KEY) === 'true');
  let dashboard = $state<DashboardState | null>(null);
  let loading = $state(true);
  let error = $state('');
  let sseConnected = $state(false);
  let query = $state('');
  let paletteOpen = $state(false);
  let settingsOpen = $state(false);
  let inspectedAppId = $state<string | null>(null);
  let sleepingGroup = $state<string | null>(null);
  let sleepingAll = $state(false);
  let now = $state(new Date());
  let searchInput = $state<HTMLInputElement | null>(null);

  let inspectedApp = $derived.by(() => {
    if (!inspectedAppId || !dashboard) return null;
    return dashboard.apps.find((a) => a.id === inspectedAppId) ?? null;
  });

  function setTheme(next: Theme) {
    theme = next;
    applyTheme(theme);
  }

  function toggleLinkTarget() {
    openInNewTab = !openInNewTab;
    writeStorage(NEW_TAB_KEY, String(openInNewTab));
  }

  function toggleHideOffline() {
    hideOffline = !hideOffline;
    writeStorage(HIDE_OFFLINE_KEY, String(hideOffline));
  }

  function greetingForHour(hour: number): string {
    if (hour < 12) return 'Good morning';
    if (hour < 18) return 'Good afternoon';
    return 'Good evening';
  }

  let formattedMetaDate = $derived(
    now
      .toLocaleDateString(undefined, {
        weekday: 'long',
        month: 'short',
        day: 'numeric',
      })
      .toUpperCase()
  );

  let formattedTime = $derived(
    now.toLocaleTimeString(undefined, {
      hour: '2-digit',
      minute: '2-digit',
      hour12: false,
    })
  );

  let allApps = $derived(dashboard?.apps ?? []);
  let allNodes = $derived(dashboard?.nodes ?? []);
  let allBookmarks = $derived(dashboard?.bookmarks ?? []);
  let normalizedQuery = $derived(query.trim().toLowerCase());

  let awakeSleepAppsCount = $derived(
    allApps.filter((a) => a.sleep?.enabled && a.status === 'up' && !a.sleep.pinned).length
  );

  function awakeSleepableInGroup(items: App[]): number {
    return items.filter((a) => a.sleep?.enabled && a.status === 'up' && !a.sleep.pinned).length;
  }

  async function handleSleepGroup(groupName: string) {
    if (sleepingGroup) return;
    sleepingGroup = groupName;
    try {
      await sleepGroup(groupName, false);
    } finally {
      sleepingGroup = null;
    }
  }

  async function handleSleepAll() {
    if (sleepingAll) return;
    sleepingAll = true;
    try {
      await sleepGroup('', true);
    } finally {
      sleepingAll = false;
    }
  }

  function formatCoresPair(usedMillis: number, capMillis: number): string {
    const used = (usedMillis / 1000).toFixed(2);
    const cap = capMillis >= 1000 ? (capMillis / 1000).toFixed(0) : (capMillis / 1000).toFixed(1);
    return `${used}/${cap}c`;
  }

  function shortVersion(ver: string | undefined): string {
    if (!ver) return '';
    return ver.split('+')[0];
  }

  function usageLevel(pct: number): string {
    if (pct >= 90) return 'crit';
    if (pct >= 80) return 'warn';
    return 'ok';
  }

  let filteredApps = $derived.by(() => {
    return allApps.filter((app) => {
      if (hideOffline && app.scaledToZero) return false;
      if (!normalizedQuery) return true;
      return [
        app.name,
        app.group,
        app.displayUrl,
        app.description ?? '',
        app.namespace ?? '',
      ]
        .join(' ')
        .toLowerCase()
        .includes(normalizedQuery);
    });
  });

  let groupedApps = $derived.by(() => {
    const groups = new Map<string, App[]>();
    for (const app of filteredApps) {
      const key = app.group || 'Applications';
      const list = groups.get(key);
      if (list) {
        list.push(app);
      } else {
        groups.set(key, [app]);
      }
    }
    return Array.from(groups.entries()).map(([group, items]) => ({ group, items }));
  });

  let filteredBookmarks = $derived.by((): BookmarkGroup[] => {
    if (!normalizedQuery) return allBookmarks;
    return allBookmarks
      .map((bg) => {
        const groupMatches = bg.group.toLowerCase().includes(normalizedQuery);
        const items = groupMatches
          ? bg.items
          : bg.items.filter(
              (item) =>
                item.name.toLowerCase().includes(normalizedQuery) ||
                item.url.toLowerCase().includes(normalizedQuery)
            );
        return { group: bg.group, items };
      })
      .filter((bg) => bg.items.length > 0);
  });

  async function loadInitial() {
    loading = true;
    error = '';
    try {
      dashboard = await fetchDashboard();
    } catch (err) {
      error = err instanceof Error ? err.message : String(err);
    } finally {
      loading = false;
    }
  }

  function handleGlobalKeydown(e: KeyboardEvent) {
    const target = e.target as HTMLElement | null;
    const isTyping =
      target?.tagName === 'INPUT' ||
      target?.tagName === 'TEXTAREA' ||
      target?.isContentEditable;

    if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'k') {
      e.preventDefault();
      paletteOpen = !paletteOpen;
      return;
    }
    if (e.key === '/' && !isTyping && !paletteOpen) {
      e.preventDefault();
      searchInput?.focus();
      return;
    }
    if (e.key === 'Escape') {
      if (settingsOpen) {
        settingsOpen = false;
        return;
      }
      if (inspectedAppId) {
        inspectedAppId = null;
        return;
      }
      if (document.activeElement === searchInput) {
        if (query) {
          query = '';
        } else {
          searchInput?.blur();
        }
      }
    }
  }

  function appHref(app: App): string {
    if (app.sleep?.enabled && (app.status === 'sleeping' || app.status === 'waking')) {
      return buildWakePageHref(app);
    }
    return app.url;
  }

  function statusTooltip(app: App): string {
    switch (app.status) {
      case 'up':
        return `Online${app.latencyMs ? ` · ${app.latencyMs}ms` : ''}${app.sleep?.pinned ? ' · Pinned awake' : ''}`;
      case 'sleeping':
        return `Sleeping${app.sleep?.estimatedMemMB ? ` · ~${formatMemoryMB(app.sleep.estimatedMemMB)} saved` : ''} · Click to wake`;
      case 'waking':
        return `Waking${app.sleep?.wakePhase ? ` · ${app.sleep.wakePhase}` : '...'}`;
      case 'down':
        return app.scaledToZero ? 'Scaled to 0' : 'Offline';
      default:
        return 'Checking';
    }
  }

  onMount(() => {
    applyTheme(theme);
    if (isWakeRoute) {
      return;
    }
    void loadInitial();

    const unsubSSE = subscribeDashboardEvents(
      (state) => {
        dashboard = state;
        loading = false;
        error = '';
      },
      (connected) => {
        sseConnected = connected;
      }
    );

    const clockTimer = window.setInterval(() => {
      now = new Date();
    }, 10_000);

    window.addEventListener('keydown', handleGlobalKeydown);

    return () => {
      unsubSSE();
      window.clearInterval(clockTimer);
      window.removeEventListener('keydown', handleGlobalKeydown);
    };
  });
</script>

{#if isWakeRoute}
  <WakeSplash appId={wakeAppId} returnUrl={wakeReturnUrl} />
{:else}
<main class="page">
  <header class="header">
    <div class="header-left">
      <div class="eyebrow">
        <span>{formattedMetaDate} &middot; {formattedTime}</span>
        {#if dashboard}
          <span class="sep">&middot;</span>
          <span class="cluster-status" title={sseConnected ? 'Live auto-discovery active' : 'Reconnecting...'}>
            <span class={`live-dot ${sseConnected ? 'ok' : ''}`}></span>
            {dashboard.summary.onlineApps}/{dashboard.summary.totalApps} online
          </span>
          {#if dashboard.summary.sleepingApps > 0}
            <span class="sep">&middot;</span>
            <span class="sleep-summary" title="Sleeping workloads scaled to zero">
              {dashboard.summary.sleepingApps} sleeping{#if dashboard.summary.savedMemoryMB} (~{formatMemoryMB(dashboard.summary.savedMemoryMB)} saved){/if}
            </span>
          {/if}
        {/if}
      </div>
      <h1>{greetingForHour(now.getHours())}</h1>
    </div>

    <div class="header-right">
      <div class="search-box">
        <svg class="search-ico" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8">
          <circle cx="11" cy="11" r="7" />
          <path d="M21 21l-4.35-4.35" />
        </svg>
        <input
          bind:this={searchInput}
          bind:value={query}
          type="search"
          placeholder="Search..."
          aria-label="Filter applications and bookmarks"
        />
        <button
          type="button"
          class="kbd-trigger"
          onclick={() => (paletteOpen = true)}
          title="Command Palette (Cmd/Ctrl+K)"
        >
          ⌘K
        </button>
      </div>

      <div class="toolbar">
        <button
          type="button"
          class={`tool-btn ${settingsOpen ? 'is-on' : ''}`}
          onclick={() => (settingsOpen = true)}
          aria-label="Open settings"
          title="Settings"
        >
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
            <circle cx="12" cy="12" r="3" />
            <path d="M19.4 15a1.65 1.65 0 0 0 .33 1.82l.06.06a2 2 0 1 1-2.83 2.83l-.06-.06a1.65 1.65 0 0 0-1.82-.33 1.65 1.65 0 0 0-1 1.51V21a2 2 0 0 1-4 0v-.09A1.65 1.65 0 0 0 9 19.4a1.65 1.65 0 0 0-1.82.33l-.06.06a2 2 0 1 1-2.83-2.83l.06-.06a1.65 1.65 0 0 0 .33-1.82 1.65 1.65 0 0 0-1.51-1H3a2 2 0 0 1 0-4h.09A1.65 1.65 0 0 0 4.6 9a1.65 1.65 0 0 0-.33-1.82l-.06-.06a2 2 0 1 1 2.83-2.83l.06.06a1.65 1.65 0 0 0 1.82.33H9a1.65 1.65 0 0 0 1-1.51V3a2 2 0 0 1 4 0v.09a1.65 1.65 0 0 0 1 1.51 1.65 1.65 0 0 0 1.82-.33l.06-.06a2 2 0 1 1 2.83 2.83l-.06.06a1.65 1.65 0 0 0-.33 1.82V9c.26.6.85 1 1.51 1H21a2 2 0 0 1 0 4h-.09a1.65 1.65 0 0 0-1.51 1z" />
          </svg>
        </button>
      </div>
    </div>
  </header>

  {#if allNodes.length > 0}
    <section class="nodes-grid" aria-label="Cluster node usage">
      {#each allNodes as node (node.name)}
        <div class={`node-card service-card ${node.ready ? '' : 'not-ready'}`}>
          <div class="node-top">
            <div class="node-id">
              <span class={`node-dot ${node.ready ? 'ok' : 'bad'}`}></span>
              <span class="node-name mono">{node.name}</span>
              {#if node.ip}
                <span class="node-meta mono">{node.ip}</span>
              {/if}
            </div>
            <div class="node-badges mono">
              {#if node.kubeletVersion}
                <span class="node-badge">{shortVersion(node.kubeletVersion)}</span>
              {/if}
              <span class="node-badge">
                {node.podCount}{node.podCapacity ? `/${node.podCapacity}` : ''} pods
              </span>
              {#if node.pressure && node.pressure.length > 0}
                <span class="node-badge pressure">{node.pressure.join(', ')}</span>
              {/if}
            </div>
          </div>

          <div class="node-bars">
            <div class="bar-group">
              <div class="bar-head">
                <span class="bar-label">CPU</span>
                <span class={`bar-val mono lvl-${usageLevel(node.cpuPercent)}`}>
                  {node.cpuPercent}% <span class="bar-detail">({formatCoresPair(node.cpuMillis, node.cpuCapacityMillis)})</span>
                </span>
              </div>
              <div class="bar-track" role="progressbar" aria-valuenow={node.cpuPercent} aria-valuemin={0} aria-valuemax={100} aria-label={`${node.name} CPU usage`}>
                <div class={`bar-fill cpu lvl-${usageLevel(node.cpuPercent)}`} style={`width:${Math.min(100, Math.max(2, node.cpuPercent))}%`}></div>
              </div>
            </div>

            <div class="bar-group">
              <div class="bar-head">
                <span class="bar-label">RAM</span>
                <span class={`bar-val mono lvl-${usageLevel(node.memPercent)}`}>
                  {node.memPercent}% <span class="bar-detail">({formatMemoryMB(node.memUsedMB)}/{formatMemoryMB(node.memCapacityMB)})</span>
                </span>
              </div>
              <div class="bar-track" role="progressbar" aria-valuenow={node.memPercent} aria-valuemin={0} aria-valuemax={100} aria-label={`${node.name} RAM usage`}>
                <div class={`bar-fill mem lvl-${usageLevel(node.memPercent)}`} style={`width:${Math.min(100, Math.max(2, node.memPercent))}%`}></div>
              </div>
            </div>
          </div>
        </div>
      {/each}
    </section>
  {/if}

  {#if error}
    <div class="notice error">{error}</div>
  {:else if loading && !dashboard}
    <div class="notice">Loading services...</div>
  {:else}
    {#if groupedApps.length === 0 && filteredBookmarks.length === 0}
      <div class="notice">
        {#if normalizedQuery}
          No matches for "{query}".
        {:else if hideOffline && allApps.length > 0}
          No active services ({allApps.length} scaled to 0 hidden).
        {:else}
          No services discovered yet.
        {/if}
      </div>
    {/if}

    {#if groupedApps.length > 0}
      <div class="sections">
        {#each groupedApps as group (group.group)}
          <section class="group">
            <div class="section-head">
              <h2 class="section-title">{group.group}</h2>
              {#if dashboard?.summary.sleepEnabled && awakeSleepableInGroup(group.items) > 0}
                <button
                  type="button"
                  class="group-sleep-btn"
                  disabled={sleepingGroup === group.group}
                  onclick={() => handleSleepGroup(group.group)}
                  title={`Sleep ${awakeSleepableInGroup(group.items)} awake app(s) in ${group.group}`}
                >
                  {sleepingGroup === group.group ? 'Sleeping...' : `Sleep group (${awakeSleepableInGroup(group.items)})`}
                </button>
              {/if}
            </div>
            <div class="apps-grid">
              {#each group.items as app (app.id)}
                <div
                  class={`app-item service-card ${app.status === 'down' ? 'offline' : ''} ${app.status === 'sleeping' ? 'sleeping' : ''}`}
                >
                  <a
                    class="app-link"
                    href={appHref(app)}
                    target={openInNewTab ? '_blank' : '_self'}
                    rel={openInNewTab ? 'noopener noreferrer' : undefined}
                  >
                    <AppIcon class="service-icon" name={app.name} icon={app.icon} size="md" />
                    <div class="app-text">
                      <span class="app-name">{app.name}</span>
                      <span class="app-host">
                        {#if app.status === 'sleeping'}
                          Sleeping · click to wake
                        {:else if app.status === 'waking'}
                          {app.sleep?.wakePhase || 'Waking up...'}
                        {:else if app.status === 'down' && app.metrics?.podStatus && app.metrics.podStatus !== 'Running'}
                          {app.metrics.podStatus}
                        {:else}
                          {app.description || app.displayUrl}
                        {/if}
                      </span>
                    </div>
                    <span
                      class={`dot status-${app.status}`}
                      title={statusTooltip(app)}
                    ></span>
                  </a>

                  <button
                    type="button"
                    class="info-btn"
                    title={`Inspect ${app.name}`}
                    aria-label={`Inspect ${app.name}`}
                    onclick={() => (inspectedAppId = app.id)}
                  >
                    <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9">
                      <circle cx="12" cy="12" r="9" />
                      <line x1="12" y1="16" x2="12" y2="12" />
                      <line x1="12" y1="8" x2="12.01" y2="8" />
                    </svg>
                  </button>
                </div>
              {/each}
            </div>
          </section>
        {/each}
      </div>
    {/if}

    {#if filteredBookmarks.length > 0}
      <section class="bookmarks">
        <h2 class="section-title">Bookmarks</h2>
        <div class="bookmarks-cols">
          {#each filteredBookmarks as bg (bg.group)}
            <div class="bm-col">
              <h3 class="bm-group-title">{bg.group}</h3>
              <ul class="bm-list">
                {#each bg.items as item (item.url + item.name)}
                  <li>
                    <a
                      class="bookmark-link"
                      href={item.url}
                      target={openInNewTab ? '_blank' : '_self'}
                      rel={openInNewTab ? 'noopener noreferrer' : undefined}
                    >
                      <AppIcon class="bookmark-icon" name={item.name} icon={item.icon} size="sm" />
                      <span>{item.name}</span>
                    </a>
                  </li>
                {/each}
              </ul>
            </div>
          {/each}
        </div>
      </section>
    {/if}
  {/if}
</main>

<CommandPalette
  open={paletteOpen}
  apps={allApps}
  bookmarks={allBookmarks}
  {openInNewTab}
  onClose={() => (paletteOpen = false)}
  onInspect={(app) => (inspectedAppId = app.id)}
/>

<ServiceInspector
  app={inspectedApp}
  sleepEnabled={dashboard?.summary.sleepEnabled ?? false}
  {openInNewTab}
  onClose={() => (inspectedAppId = null)}
/>

<SettingsModal
  open={settingsOpen}
  hideScaledZero={hideOffline}
  {openInNewTab}
  {theme}
  sleepEnabled={dashboard?.summary.sleepEnabled ?? false}
  awakeSleepCount={awakeSleepAppsCount}
  {sleepingAll}
  onToggleHideScaledZero={toggleHideOffline}
  onToggleLinkTarget={toggleLinkTarget}
  onSetTheme={setTheme}
  onSleepAll={handleSleepAll}
  onClose={() => (settingsOpen = false)}
/>
{/if}

<style>
  .page {
    max-width: 1120px;
    margin: 0 auto;
    padding: 44px 28px 72px;
  }

  .header {
    display: flex;
    align-items: flex-end;
    justify-content: space-between;
    gap: 20px;
    flex-wrap: wrap;
    margin-bottom: 24px;
  }
  .eyebrow {
    display: flex;
    align-items: center;
    gap: 7px;
    font-size: 11.5px;
    font-weight: 500;
    letter-spacing: 0.7px;
    color: var(--eyebrow-text);
    margin-bottom: 6px;
  }
  .cluster-status {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    text-transform: lowercase;
    letter-spacing: 0.2px;
  }
  .sleep-summary {
    color: var(--indigo);
    text-transform: lowercase;
    letter-spacing: 0.2px;
  }
  .live-dot {
    width: 6px;
    height: 6px;
    border-radius: 50%;
    background: var(--amber);
  }
  .live-dot.ok {
    background: var(--green);
  }
  h1 {
    margin: 0;
    font-size: 26px;
    font-weight: 600;
    letter-spacing: -0.5px;
    line-height: 1.15;
    color: var(--heading);
  }

  .nodes-grid {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(290px, 1fr));
    gap: 10px;
    margin-bottom: 30px;
  }
  .node-card {
    padding: 12px 14px;
    border-radius: 10px;
    background: var(--surface);
    border: 1px solid var(--border);
    display: flex;
    flex-direction: column;
    gap: 10px;
  }
  .node-card.not-ready {
    border-color: rgba(239, 68, 68, 0.45);
  }
  .node-top {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 10px;
    flex-wrap: wrap;
  }
  .node-id {
    display: inline-flex;
    align-items: center;
    gap: 7px;
  }
  .node-dot {
    width: 7px;
    height: 7px;
    border-radius: 50%;
    background: var(--green);
    flex-shrink: 0;
  }
  .node-dot.bad {
    background: var(--red);
  }
  .node-name {
    color: var(--heading);
    font-size: 13px;
    font-weight: 600;
  }
  .node-meta {
    font-size: 11px;
    color: var(--muted);
  }
  .node-badges {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    flex-wrap: wrap;
  }
  .node-badge {
    padding: 2px 6px;
    border-radius: 5px;
    background: var(--kbd-bg);
    border: 1px solid var(--kbd-border);
    color: var(--text-secondary);
    font-size: 10.5px;
  }
  .node-badge.pressure {
    color: var(--red);
    border-color: rgba(239, 68, 68, 0.45);
  }
  .node-bars {
    display: grid;
    grid-template-columns: repeat(2, minmax(0, 1fr));
    gap: 12px;
  }
  .bar-group {
    display: flex;
    flex-direction: column;
    gap: 5px;
  }
  .bar-head {
    display: flex;
    align-items: baseline;
    justify-content: space-between;
    gap: 6px;
  }
  .bar-label {
    font-size: 10.5px;
    font-weight: 600;
    letter-spacing: 0.5px;
    color: var(--section-heading);
  }
  .bar-val {
    font-size: 11px;
    color: var(--text);
  }
  .bar-val.lvl-warn {
    color: var(--amber);
  }
  .bar-val.lvl-crit {
    color: var(--red);
    font-weight: 600;
  }
  .bar-detail {
    color: var(--muted);
    font-weight: 400;
  }
  .bar-track {
    height: 5px;
    border-radius: 999px;
    background: var(--kbd-bg);
    overflow: hidden;
  }
  .bar-fill {
    height: 100%;
    border-radius: 999px;
    transition: width 0.35s ease;
  }
  .bar-fill.cpu {
    background: var(--blue);
  }
  .bar-fill.mem {
    background: var(--indigo);
  }
  .bar-fill.lvl-warn {
    background: var(--amber);
  }
  .bar-fill.lvl-crit {
    background: var(--red);
  }

  .header-right {
    display: flex;
    align-items: center;
    gap: 8px;
  }
  .search-box {
    position: relative;
    width: 240px;
    display: flex;
    align-items: center;
  }
  .search-ico {
    position: absolute;
    left: 10px;
    width: 14px;
    height: 14px;
    color: var(--muted);
    pointer-events: none;
  }
  .search-box input {
    width: 100%;
    height: 34px;
    padding: 0 44px 0 31px;
    border-radius: 8px;
    background: var(--control-bg);
    border: 1px solid var(--control-border);
    box-shadow: var(--control-shadow);
    font-size: 13px;
  }
  .search-box input:hover {
    border-color: var(--control-hover-border);
  }
  .search-box input:focus {
    outline: none;
    background: var(--control-focus-bg);
    border-color: var(--control-border-hover);
    box-shadow: var(--control-focus-shadow);
  }
  .kbd-trigger {
    position: absolute;
    right: 5px;
    height: 22px;
    padding: 0 6px;
    font-size: 10.5px;
    font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
    border-radius: 5px;
    background: var(--kbd-bg);
    border: 1px solid var(--kbd-border);
    color: var(--kbd-text);
  }
  .kbd-trigger:hover {
    color: var(--text);
    border-color: var(--control-border-hover);
  }

  .toolbar {
    display: flex;
    align-items: center;
    gap: 6px;
  }
  .tool-btn {
    width: 34px;
    height: 34px;
    padding: 0;
    border-radius: 8px;
    color: var(--tool-icon);
    background: var(--control-bg);
    border: 1px solid var(--control-border);
  }
  .tool-btn:hover {
    color: var(--text);
    background: var(--control-hover-bg);
    border-color: var(--control-border-hover);
  }
  .tool-btn.is-on {
    color: var(--text);
    background: var(--control-active-bg);
    border-color: var(--control-border-hover);
  }
  .tool-btn svg {
    width: 15px;
    height: 15px;
  }

  .notice {
    padding: 28px 16px;
    border-radius: 10px;
    border: 1px solid var(--border);
    background: var(--surface);
    color: var(--muted);
    text-align: center;
    font-size: 13px;
  }
  .notice.error {
    color: var(--red);
  }

  .sections {
    display: flex;
    flex-direction: column;
    gap: 32px;
  }
  .section-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 12px;
    margin-bottom: 12px;
  }
  .section-title {
    margin: 0;
    font-size: 11px;
    font-weight: 600;
    text-transform: uppercase;
    letter-spacing: 0.9px;
    color: var(--section-heading);
  }
  .bookmarks .section-title {
    margin-bottom: 12px;
  }
  .group-sleep-btn {
    padding: 3px 8px;
    border-radius: 6px;
    border: 1px solid var(--control-border);
    background: var(--control-bg);
    color: var(--text-secondary);
    font-size: 11px;
    cursor: pointer;
  }
  .group-sleep-btn:hover:not(:disabled) {
    color: var(--text);
    border-color: var(--control-border-hover);
  }
  .group-sleep-btn:disabled {
    opacity: 0.55;
    cursor: not-allowed;
  }

  .apps-grid {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(236px, 1fr));
    gap: 10px;
  }
  .app-item {
    position: relative;
    border-radius: 10px;
    background: var(--surface);
    border: 1px solid var(--border);
    transition: background-color 0.14s ease, border-color 0.14s ease, box-shadow 0.14s ease,
      opacity 0.14s ease;
  }
  .app-item:hover {
    background: var(--surface-hover);
    border-color: var(--border-strong);
    box-shadow: var(--card-hover-shadow);
  }
  .app-item.offline {
    background: var(--surface-offline);
    border-color: var(--border-offline);
    opacity: var(--offline-opacity);
  }
  .app-item.offline:hover {
    background: var(--surface-hover);
    border-color: var(--border-strong);
    opacity: var(--offline-hover-opacity);
  }
  .app-item.offline .app-name {
    color: var(--offline-title);
  }
  .app-item.offline .app-host {
    color: var(--offline-subtitle);
  }
  .app-item.sleeping {
    border-color: rgba(129, 140, 248, 0.22);
    opacity: 0.84;
  }
  .app-item.sleeping:hover {
    border-color: rgba(129, 140, 248, 0.48);
    opacity: 1;
  }
  .app-link {
    display: flex;
    align-items: center;
    gap: 12px;
    padding: 11px 13px;
    text-decoration: none;
    color: inherit;
    min-width: 0;
  }
  .app-text {
    flex: 1;
    min-width: 0;
    display: flex;
    flex-direction: column;
    gap: 1px;
  }
  .app-name {
    font-size: 13.5px;
    font-weight: 500;
    color: var(--card-title);
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .app-host {
    font-size: 11.5px;
    color: var(--muted);
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .dot {
    width: 6px;
    height: 6px;
    border-radius: 50%;
    flex-shrink: 0;
    background: var(--dot-unknown);
    opacity: var(--dot-unknown-opacity);
    transition: opacity 0.14s ease;
  }
  .dot.status-up {
    background: var(--green);
    opacity: var(--dot-up-opacity);
  }
  .dot.status-down {
    background: var(--dot-down);
    opacity: var(--dot-down-opacity);
  }
  .dot.status-sleeping {
    background: var(--dot-sleeping);
    opacity: 0.9;
  }
  .dot.status-waking {
    background: var(--dot-waking);
    opacity: 0.95;
    animation: dot-pulse 1.4s ease-in-out infinite;
  }
  @keyframes dot-pulse {
    0%, 100% {
      transform: scale(1);
      opacity: 0.95;
    }
    50% {
      transform: scale(1.35);
      opacity: 0.55;
    }
  }
  .app-item:hover .dot {
    opacity: 0;
  }

  .info-btn {
    position: absolute;
    right: 8px;
    top: 50%;
    transform: translateY(-50%);
    width: 24px;
    height: 24px;
    padding: 0;
    border-radius: 6px;
    border: none;
    background: transparent;
    color: var(--muted);
    opacity: 0;
    pointer-events: none;
    transition: opacity 0.14s ease, color 0.14s ease, background-color 0.14s ease;
  }
  .app-item:hover .info-btn,
  .info-btn:focus-visible {
    opacity: 1;
    pointer-events: auto;
  }
  .info-btn:hover {
    color: var(--text);
    background: var(--surface-elevated);
  }
  .info-btn svg {
    width: 13.5px;
    height: 13.5px;
  }

  .bookmarks {
    margin-top: 44px;
    padding-top: 32px;
    border-top: 1px solid var(--border);
  }
  .bookmarks-cols {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(210px, 1fr));
    gap: 28px;
  }
  .bm-group-title {
    margin: 0 0 10px 0;
    font-size: 12.5px;
    font-weight: 500;
    color: var(--card-title);
  }
  .bm-list {
    list-style: none;
    margin: 0;
    padding: 0;
    display: flex;
    flex-direction: column;
    gap: 3px;
  }
  .bm-list a {
    display: inline-flex;
    align-items: center;
    gap: 8px;
    padding: 5px 6px;
    margin-left: -6px;
    border-radius: 6px;
    text-decoration: none;
    color: var(--bookmark-text);
    font-size: 13px;
    transition: color 0.12s ease, background-color 0.12s ease;
  }
  .bm-list a:hover {
    color: var(--bookmark-hover-text);
    background: var(--bookmark-hover-bg);
  }

  @media (max-width: 640px) {
    .page {
      padding: 24px 16px 48px;
    }
    .header {
      align-items: stretch;
      margin-bottom: 28px;
    }
    .header-right {
      width: 100%;
    }
    .search-box {
      flex: 1;
      width: auto;
    }
    .apps-grid {
      grid-template-columns: 1fr;
    }
  }
</style>
