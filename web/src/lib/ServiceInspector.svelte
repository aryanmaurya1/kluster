<script lang="ts">
  import AppIcon from './AppIcon.svelte';
  import {
    buildWakePageHref,
    formatCpuMillis,
    formatDurationSec,
    formatMemoryMB,
    formatRemainingUntil,
    pinApp,
    restartApp,
    setAppIdle,
    sleepApp,
    wakeApp,
    type App,
  } from './api';
  import { copyToClipboard } from './clipboard';

  interface Props {
    app: App | null;
    sleepEnabled?: boolean;
    openInNewTab: boolean;
    onClose: () => void;
  }

  const IDLE_PRESETS = ['2m', '5m', '15m', '30m', '1h'];

  let { app, sleepEnabled = false, openInNewTab, onClose }: Props = $props();
  let copiedYaml = $state(false);
  let copyTimer: ReturnType<typeof setTimeout> | null = null;

  let sleepBusy = $state(false);
  let sleepError = $state('');
  let showPinMenu = $state(false);
  let customIdle = $state('');
  let idleSaving = $state(false);

  let confirmRestart = $state(false);
  let restartBusy = $state(false);
  let restartMsg = $state('');

  $effect(() => {
    void app?.id;
    copiedYaml = false;
    sleepBusy = false;
    sleepError = '';
    showPinMenu = false;
    customIdle = '';
    idleSaving = false;
    confirmRestart = false;
    restartBusy = false;
    restartMsg = '';

    if (copyTimer) {
      clearTimeout(copyTimer);
      copyTimer = null;
    }
    return () => {
      if (copyTimer) {
        clearTimeout(copyTimer);
        copyTimer = null;
      }
    };
  });

  async function handleWake() {
    if (!app || sleepBusy) return;
    sleepBusy = true;
    sleepError = '';
    try {
      await wakeApp(app.id);
    } catch (err) {
      sleepError = err instanceof Error ? err.message : String(err);
    } finally {
      sleepBusy = false;
    }
  }

  async function handleSleep() {
    if (!app || sleepBusy) return;
    sleepBusy = true;
    sleepError = '';
    try {
      await sleepApp(app.id);
    } catch (err) {
      sleepError = err instanceof Error ? err.message : String(err);
    } finally {
      sleepBusy = false;
    }
  }

  async function handlePin(pinned: boolean, durationSec = 0) {
    if (!app?.sleep || sleepBusy) return;
    sleepBusy = true;
    sleepError = '';
    showPinMenu = false;
    try {
      await pinApp(app.id, pinned, durationSec);
    } catch (err) {
      sleepError = err instanceof Error ? err.message : String(err);
    } finally {
      sleepBusy = false;
    }
  }

  function secondsUntilTomorrowMorning(): number {
    const now = new Date();
    const tomorrow = new Date(now);
    tomorrow.setDate(now.getDate() + 1);
    tomorrow.setHours(9, 0, 0, 0);
    return Math.max(3600, Math.floor((tomorrow.getTime() - now.getTime()) / 1000));
  }

  async function handleSaveIdle(rawIdle: string) {
    if (!app || idleSaving) return;
    const val = rawIdle.trim();
    if (!val) return;
    idleSaving = true;
    sleepError = '';
    try {
      await setAppIdle(app.id, val);
      customIdle = '';
    } catch (err) {
      sleepError = err instanceof Error ? err.message : String(err);
    } finally {
      idleSaving = false;
    }
  }

  async function handleRestart() {
    if (!app || restartBusy) return;
    if (!confirmRestart) {
      confirmRestart = true;
      return;
    }
    restartBusy = true;
    confirmRestart = false;
    restartMsg = '';
    sleepError = '';
    try {
      await restartApp(app.id);
      restartMsg = 'Rolling restart triggered.';
    } catch (err) {
      sleepError = err instanceof Error ? err.message : String(err);
    } finally {
      restartBusy = false;
    }
  }

  let openHref = $derived.by(() => {
    if (!app) return '#';
    if (app.sleep?.enabled && (app.status === 'sleeping' || app.status === 'waking')) {
      return buildWakePageHref(app);
    }
    return app.url;
  });

  function sourceLabel(a: App): string {
    switch (a.source) {
      case 'ingress':
        return 'Ingress';
      case 'service':
        return a.sourceDetail || 'Service';
      case 'httproute':
        return 'HTTPRoute';
      case 'static':
        return 'static.yaml';
    }
  }

  let yamlPreview = $derived.by(() => {
    if (!app) return '';
    if (app.source === 'static') {
      return `customApps:\n  - name: "${app.name}"\n    url: "${app.url}"\n    group: "${app.group}"\n    icon: "${app.icon ?? ''}"`;
    }
    const entries = Object.entries(app.annotations ?? {});
    if (entries.length > 0) {
      const lines = entries.map(([k, v]) => `    ${k}: "${v}"`).join('\n');
      return `metadata:\n  annotations:\n${lines}`;
    }
    return `metadata:\n  annotations:\n    kluster.io/name: "${app.name}"\n    kluster.io/group: "${app.group}"\n    kluster.io/icon: "${app.icon ?? ''}"${
      sleepEnabled ? '\n    kluster.io/sleep: "true"\n    kluster.io/sleep-idle: "20m"' : ''
    }`;
  });

  async function copyYaml() {
    if (await copyToClipboard(yamlPreview)) {
      copiedYaml = true;
      if (copyTimer) clearTimeout(copyTimer);
      copyTimer = setTimeout(() => {
        copiedYaml = false;
        copyTimer = null;
      }, 1500);
    }
  }
</script>

{#if app}
  <div class="backdrop" role="presentation" onclick={onClose}></div>

  <aside class="drawer" aria-label="Service details">
    <div class="drawer-head">
      <div class="title-block">
        <AppIcon class="service-icon" name={app.name} icon={app.icon} size="lg" />
        <div>
          <h2>{app.name}</h2>
          <div class="sub">
            <span class={`dot status-${app.status}`}></span>
            {#if app.status === 'up'}
              Online{app.latencyMs ? ` · ${app.latencyMs}ms` : ''}
            {:else if app.status === 'sleeping'}
              Sleeping{app.sleep?.estimatedMemMB ? ` · ~${formatMemoryMB(app.sleep.estimatedMemMB)} saved` : ''}
            {:else if app.status === 'waking'}
              Waking{app.sleep?.wakePhase ? ` · ${app.sleep.wakePhase}` : '...'}
            {:else if app.status === 'down'}
              {app.scaledToZero ? 'Scaled to 0' : 'Offline'}
            {:else}
              Checking
            {/if}
          </div>
        </div>
      </div>

      <button type="button" class="close-btn" onclick={onClose} aria-label="Close">
        <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8">
          <path d="M18 6L6 18M6 6l12 12" />
        </svg>
      </button>
    </div>

    <div class="drawer-body">
      <a
        class="open-btn"
        href={openHref}
        target={openInNewTab ? '_blank' : '_self'}
        rel={openInNewTab ? 'noopener noreferrer' : undefined}
      >
        <span>
          {#if app.sleep?.enabled && (app.status === 'sleeping' || app.status === 'waking')}
            Wake &amp; Open {app.displayUrl}
          {:else}
            Open {app.displayUrl}
          {/if}
        </span>
        <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8">
          <path d="M7 17L17 7M9 7h8v8" />
        </svg>
      </a>

      {#if app.metrics}
        <section class="metrics-strip" aria-label="Live workload telemetry">
          <div class="metric-cell">
            <span class="m-label">CPU</span>
            <span class="m-val mono">{formatCpuMillis(app.metrics.cpuMillis)}</span>
          </div>
          <div class="metric-cell">
            <span class="m-label">Memory</span>
            <span class="m-val mono">{formatMemoryMB(app.metrics.memoryMB)}</span>
          </div>
          <div class="metric-cell">
            <span class="m-label">Pods</span>
            <span class="m-val mono">{app.metrics.readyPods}/{app.metrics.podCount}</span>
          </div>
          <div class="metric-cell">
            <span class="m-label">Restarts</span>
            <span class={`m-val mono ${app.metrics.restarts > 0 ? 'warn' : ''}`}>
              {app.metrics.restarts}
            </span>
          </div>
        </section>
      {/if}

      {#if app.sleep?.enabled}
        <section class="sleep-box" aria-label="Power and auto-sleep controls">
          <div class="sleep-head">
            <span>Auto-Sleep</span>
            <span class={`sleep-pill state-${app.status}`}>
              {#if app.sleep.pinned}
                Pinned{app.sleep.pinnedUntil ? ` · ${formatRemainingUntil(app.sleep.pinnedUntil)}` : ' Awake'}
              {:else if app.status === 'sleeping'}
                Sleeping
              {:else if app.status === 'waking'}
                Waking
              {:else if app.sleep.inQuietHours}
                Quiet Hours
              {:else}
                Idle {formatDurationSec(app.sleep.idleTimeoutSec)}
              {/if}
            </span>
          </div>

          <div class="sleep-meta">
            {#if app.sleep.targetKind && app.sleep.targetName}
              <div class="kv">
                <dt>Workload</dt>
                <dd class="mono">{app.sleep.targetKind} {app.sleep.targetNamespace}/{app.sleep.targetName}</dd>
              </div>
            {/if}
            <div class="kv">
              <dt>Replicas</dt>
              <dd class="mono">{app.sleep.readyReplicas}/{app.sleep.desiredReplicas}</dd>
            </div>
            {#if app.sleep.estimatedMemMB}
              <div class="kv">
                <dt>{app.sleep.measuredMemMB ? 'Measured RAM' : 'Est. Memory'}</dt>
                <dd class="mono">~{formatMemoryMB(app.sleep.estimatedMemMB)}</dd>
              </div>
            {/if}
            {#if app.status === 'up' && !app.sleep.pinned && app.sleep.idleRemainingSec}
              <div class="kv">
                <dt>Sleeps In</dt>
                <dd class="mono">{formatDurationSec(app.sleep.idleRemainingSec)}</dd>
              </div>
            {/if}
            {#if app.sleep.sleepSchedule}
              <div class="kv">
                <dt>Quiet Hours</dt>
                <dd class="mono">{app.sleep.sleepSchedule}</dd>
              </div>
            {/if}
          </div>

          {#if sleepError || app.sleep.wakeError}
            <div class="sleep-err">{sleepError || app.sleep.wakeError}</div>
          {/if}

          <div class="sleep-actions">
            {#if app.status === 'sleeping' || app.status === 'down'}
              <button type="button" class="sleep-btn primary" disabled={sleepBusy} onclick={handleWake}>
                {sleepBusy ? 'Waking...' : 'Wake Now'}
              </button>
            {:else}
              <button type="button" class="sleep-btn" disabled={sleepBusy} onclick={handleSleep}>
                {sleepBusy ? 'Sleeping...' : 'Sleep Now'}
              </button>
            {/if}

            {#if app.sleep.pinned}
              <button
                type="button"
                class="sleep-btn pinned"
                disabled={sleepBusy}
                onclick={() => handlePin(false, 0)}
              >
                Unpin
              </button>
            {:else}
              <button
                type="button"
                class="sleep-btn"
                disabled={sleepBusy}
                onclick={() => (showPinMenu = !showPinMenu)}
              >
                Pin Awake ▾
              </button>
            {/if}
          </div>

          {#if showPinMenu && !app.sleep.pinned}
            <div class="pin-presets">
              <button type="button" class="chip-btn" onclick={() => handlePin(true, 3600)}>1 hour</button>
              <button type="button" class="chip-btn" onclick={() => handlePin(true, 14400)}>4 hours</button>
              <button type="button" class="chip-btn" onclick={() => handlePin(true, secondsUntilTomorrowMorning())}>Until 9am</button>
              <button type="button" class="chip-btn" onclick={() => handlePin(true, 0)}>Forever</button>
            </div>
          {/if}

          <div class="idle-editor">
            <span class="idle-title">Idle timeout</span>
            <div class="idle-chips">
              {#each IDLE_PRESETS as preset}
                <button
                  type="button"
                  class={`chip-btn ${formatDurationSec(app.sleep.idleTimeoutSec) === preset ? 'active' : ''}`}
                  disabled={idleSaving}
                  onclick={() => handleSaveIdle(preset)}
                >
                  {preset}
                </button>
              {/each}
            </div>
            <form
              class="idle-custom"
              onsubmit={(e) => {
                e.preventDefault();
                void handleSaveIdle(customIdle);
              }}
            >
              <input
                type="text"
                bind:value={customIdle}
                placeholder="Custom (e.g. 10m, 2h)"
                aria-label="Custom idle timeout"
              />
              <button type="submit" class="chip-btn" disabled={idleSaving || !customIdle.trim()}>
                {idleSaving ? '...' : 'Set'}
              </button>
            </form>
          </div>
        </section>
      {/if}

      {#if app.source !== 'static' && sleepEnabled}
        <div class="restart-row">
          <button
            type="button"
            class={`restart-btn ${confirmRestart ? 'danger' : ''}`}
            disabled={restartBusy}
            onclick={handleRestart}
            onblur={() => (confirmRestart = false)}
          >
            {#if restartBusy}
              Restarting...
            {:else if confirmRestart}
              Click again to confirm restart
            {:else}
              Restart Workload
            {/if}
          </button>
          {#if restartMsg}
            <span class="restart-msg">{restartMsg}</span>
          {/if}
          {#if !app.sleep?.enabled && sleepError}
            <span class="sleep-err">{sleepError}</span>
          {/if}
        </div>
      {/if}

      <dl class="kv-list">
        <div class="kv">
          <dt>Source</dt>
          <dd>{sourceLabel(app)}</dd>
        </div>
        <div class="kv">
          <dt>Group</dt>
          <dd>{app.group}</dd>
        </div>
        {#if app.namespace}
          <div class="kv">
            <dt>Namespace</dt>
            <dd class="mono">{app.namespace}</dd>
          </div>
        {/if}
        {#if app.targetService}
          <div class="kv">
            <dt>Target</dt>
            <dd class="mono">{app.targetService}</dd>
          </div>
        {/if}
        {#if app.resourceName}
          <div class="kv">
            <dt>Resource</dt>
            <dd class="mono">{app.resourceName}</dd>
          </div>
        {/if}
      </dl>

      <div class="code-wrap">
        <div class="code-bar">
          <span>Annotations</span>
          <button type="button" class="copy-btn" onclick={copyYaml}>
            {copiedYaml ? 'Copied' : 'Copy'}
          </button>
        </div>
        <pre class="mono">{yamlPreview}</pre>
      </div>
    </div>
  </aside>
{/if}

<style>
  .backdrop {
    position: fixed;
    inset: 0;
    background: var(--backdrop);
    backdrop-filter: blur(3px);
    z-index: 60;
  }
  .drawer {
    position: fixed;
    top: 0;
    right: 0;
    bottom: 0;
    width: min(400px, 100vw);
    background: var(--surface);
    border-left: 1px solid var(--border-strong);
    box-shadow: var(--drawer-shadow);
    z-index: 70;
    display: flex;
    flex-direction: column;
  }
  .drawer-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    padding: 18px 20px;
    border-bottom: 1px solid var(--border);
  }
  .title-block {
    display: flex;
    align-items: center;
    gap: 13px;
  }
  .title-block h2 {
    margin: 0;
    font-size: 16px;
    font-weight: 600;
  }
  .sub {
    display: flex;
    align-items: center;
    gap: 6px;
    font-size: 12px;
    color: var(--muted);
    margin-top: 2px;
  }
  .dot {
    width: 6px;
    height: 6px;
    border-radius: 50%;
    background: var(--dot-unknown);
    opacity: var(--dot-unknown-opacity);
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
  }
  .close-btn {
    width: 30px;
    height: 30px;
    padding: 0;
    border: none;
    background: transparent;
    color: var(--muted);
    cursor: pointer;
  }
  .close-btn:hover {
    color: var(--text);
  }
  .close-btn svg {
    width: 16px;
    height: 16px;
  }

  .drawer-body {
    padding: 18px 20px;
    overflow-y: auto;
    display: flex;
    flex-direction: column;
    gap: 18px;
    flex: 1;
  }
  .open-btn {
    display: flex;
    align-items: center;
    justify-content: space-between;
    padding: 10px 13px;
    border-radius: 8px;
    background: var(--surface-elevated);
    border: 1px solid var(--border);
    text-decoration: none;
    color: var(--text);
    font-size: 13px;
    font-weight: 500;
  }
  .open-btn:hover {
    border-color: var(--border-strong);
  }
  .open-btn svg {
    width: 15px;
    height: 15px;
    color: var(--text-secondary);
  }

  .metrics-strip {
    display: grid;
    grid-template-columns: repeat(4, 1fr);
    gap: 8px;
  }
  .metric-cell {
    display: flex;
    flex-direction: column;
    gap: 2px;
    padding: 8px 10px;
    border-radius: 8px;
    background: var(--control-bg);
    border: 1px solid var(--border);
  }
  .m-label {
    font-size: 10px;
    text-transform: uppercase;
    letter-spacing: 0.5px;
    color: var(--muted);
  }
  .m-val {
    font-size: 12.5px;
    font-weight: 600;
    color: var(--text);
  }
  .warn {
    color: var(--amber);
  }

  .sleep-box {
    display: flex;
    flex-direction: column;
    gap: 12px;
    padding: 13px 14px;
    border-radius: 10px;
    background: var(--control-bg);
    border: 1px solid var(--border);
  }
  .sleep-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    font-size: 11px;
    font-weight: 600;
    text-transform: uppercase;
    letter-spacing: 0.7px;
    color: var(--section-heading);
  }
  .sleep-pill {
    padding: 2px 8px;
    border-radius: 999px;
    font-size: 10.5px;
    text-transform: none;
    letter-spacing: 0;
    background: var(--kbd-bg);
    border: 1px solid var(--kbd-border);
    color: var(--text);
  }
  .sleep-pill.state-sleeping {
    color: var(--indigo);
    border-color: rgba(129, 140, 248, 0.35);
  }
  .sleep-pill.state-waking {
    color: var(--amber);
    border-color: rgba(245, 158, 11, 0.35);
  }
  .sleep-meta {
    display: flex;
    flex-direction: column;
    gap: 7px;
  }
  .sleep-err {
    font-size: 12px;
    color: var(--red);
    line-height: 1.4;
  }
  .sleep-actions {
    display: flex;
    gap: 8px;
  }
  .sleep-btn {
    flex: 1;
    padding: 7px 10px;
    border-radius: 7px;
    font-size: 12.5px;
    font-weight: 500;
    background: var(--surface-elevated);
    border: 1px solid var(--border-strong);
    color: var(--text);
    cursor: pointer;
  }
  .sleep-btn:hover:not(:disabled) {
    border-color: var(--control-border-hover);
  }
  .sleep-btn:disabled {
    opacity: 0.6;
    cursor: not-allowed;
  }
  .sleep-btn.primary {
    background: var(--indigo);
    border-color: var(--indigo);
    color: #fff;
  }
  .sleep-btn.pinned {
    border-color: var(--amber);
    color: var(--amber);
  }

  .pin-presets,
  .idle-chips {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
  }
  .chip-btn {
    padding: 4px 8px;
    border-radius: 6px;
    border: 1px solid var(--kbd-border);
    background: var(--kbd-bg);
    color: var(--text-secondary);
    font-size: 11.5px;
    cursor: pointer;
  }
  .chip-btn:hover:not(:disabled) {
    color: var(--text);
    border-color: var(--control-border-hover);
  }
  .chip-btn.active {
    color: var(--text);
    border-color: var(--blue);
    background: var(--surface-elevated);
  }
  .chip-btn:disabled {
    opacity: 0.5;
    cursor: not-allowed;
  }

  .idle-editor {
    display: flex;
    flex-direction: column;
    gap: 7px;
    padding-top: 8px;
    border-top: 1px solid var(--border);
  }
  .idle-title {
    font-size: 11px;
    color: var(--muted);
  }
  .idle-custom {
    display: flex;
    gap: 6px;
  }
  .idle-custom input {
    flex: 1;
    height: 28px;
    padding: 0 9px;
    border-radius: 6px;
    border: 1px solid var(--control-border);
    background: var(--surface);
    color: var(--text);
    font-size: 12px;
  }

  .restart-row {
    display: flex;
    flex-direction: column;
    gap: 6px;
  }
  .restart-btn {
    width: 100%;
    padding: 8px 12px;
    border-radius: 8px;
    border: 1px solid var(--border-strong);
    background: var(--control-bg);
    color: var(--text-secondary);
    font-size: 12.5px;
    font-weight: 500;
    cursor: pointer;
  }
  .restart-btn:hover:not(:disabled) {
    color: var(--text);
    border-color: var(--control-border-hover);
  }
  .restart-btn.danger {
    color: var(--amber);
    border-color: var(--amber);
  }
  .restart-msg {
    font-size: 12px;
    color: var(--green);
  }

  .kv-list {
    margin: 0;
    display: flex;
    flex-direction: column;
    gap: 10px;
  }
  .kv {
    display: flex;
    align-items: baseline;
    justify-content: space-between;
    gap: 12px;
    font-size: 13px;
  }
  .kv dt {
    color: var(--muted);
  }
  .kv dd {
    margin: 0;
    color: var(--text);
    text-align: right;
    overflow: hidden;
    text-overflow: ellipsis;
  }

  .code-wrap {
    display: flex;
    flex-direction: column;
    gap: 6px;
  }
  .code-bar {
    display: flex;
    align-items: center;
    justify-content: space-between;
    font-size: 11px;
    font-weight: 600;
    text-transform: uppercase;
    letter-spacing: 0.7px;
    color: var(--section-heading);
  }
  .copy-btn {
    font-size: 11px;
    padding: 2px 7px;
    border-radius: 5px;
    background: var(--kbd-bg);
    border: 1px solid var(--kbd-border);
    color: var(--kbd-text);
    cursor: pointer;
  }
  .copy-btn:hover {
    color: var(--text);
    border-color: var(--control-border-hover);
  }
  pre {
    margin: 0;
    padding: 12px 13px;
    border-radius: 8px;
    background: var(--code-bg);
    color: var(--code-text);
    border: 1px solid var(--border);
    overflow-x: auto;
    line-height: 1.55;
    font-size: 12px;
  }
</style>
