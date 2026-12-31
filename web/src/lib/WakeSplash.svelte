<script lang="ts">
  import { onMount } from 'svelte';
  import AppIcon from './AppIcon.svelte';
  import {
    isSafeHttpUrl,
    subscribeWakeEvents,
    wakeApp,
    type WakeProgress,
  } from './api';

  interface Props {
    appId: string;
    returnUrl: string;
  }

  let { appId, returnUrl }: Props = $props();

  let progress = $state<WakeProgress | null>(null);
  let streamNote = $state('');
  let actionError = $state('');
  let showLogs = $state(false);
  let redirecting = $state(false);
  let localElapsed = $state(0);

  let safeTargetUrl = $derived.by(() => {
    return isSafeHttpUrl(returnUrl) || isSafeHttpUrl(progress?.targetUrl);
  });

  let displayHost = $derived.by(() => {
    if (!safeTargetUrl) return appId;
    try {
      return new URL(safeTargetUrl).host;
    } catch {
      return safeTargetUrl;
    }
  });

  let currentStep = $derived.by(() => {
    if (!progress) return 1;
    if (progress.ready || progress.status === 'up') return 4;
    const phase = (progress.phase || '').toLowerCase();
    if (phase.includes('readiness') || phase.includes('http server') || phase.includes('starting application') || phase.includes('running')) {
      return 3;
    }
    if (phase.includes('pull') || phase.includes('creat') || phase.includes('schedul') || phase.includes('init')) {
      return 2;
    }
    return 1;
  });

  async function retryWake() {
    actionError = '';
    try {
      await wakeApp(appId);
    } catch (err) {
      actionError = err instanceof Error ? err.message : String(err);
    }
  }

  onMount(() => {
    const startedAt = Date.now();
    let redirectTimer: ReturnType<typeof setTimeout> | null = null;

    const elapsedTimer = window.setInterval(() => {
      localElapsed = Math.floor((Date.now() - startedAt) / 1000);
    }, 1000);

    const unsub = subscribeWakeEvents(
      appId,
      (next) => {
        progress = next;
        streamNote = '';
        if (next.ready && !redirecting) {
          const dest = isSafeHttpUrl(returnUrl) || isSafeHttpUrl(next.targetUrl);
          if (dest) {
            redirecting = true;
            redirectTimer = setTimeout(() => {
              window.location.replace(dest);
            }, 600);
          }
        }
      },
      (errMsg) => {
        if (!progress?.ready) {
          streamNote = errMsg;
        }
      }
    );

    return () => {
      unsub();
      window.clearInterval(elapsedTimer);
      if (redirectTimer) clearTimeout(redirectTimer);
    };
  });
</script>

<main class="wake-page">
  <section class="wake-card" aria-live="polite">
    <div class="wake-top">
      <div class="brand-pill">kluster · wake-on-http</div>
      <a class="back-link" href="./">Dashboard</a>
    </div>

    <div class="hero">
      <div class={`icon-ring ${progress?.ready ? 'is-ready' : progress?.error ? 'is-error' : 'is-waking'}`}>
        <AppIcon
          class="service-icon"
          name={progress?.appName || displayHost}
          icon={progress?.appIcon}
          size="lg"
        />
      </div>

      <div class="hero-text">
        <h1>
          {#if progress?.ready}
            {progress.appName || displayHost} is ready
          {:else if progress?.error}
            Could not wake {progress?.appName || displayHost}
          {:else}
            Waking {progress?.appName || displayHost}…
          {/if}
        </h1>
        <p class="subtitle mono">
          {displayHost}
          {#if progress?.targetRef}
            <span class="sep">&middot;</span>
            {progress.targetRef}
          {/if}
        </p>
      </div>
    </div>

    <div class="steps" role="list" aria-label="Startup stages">
      <div class={`step ${currentStep >= 1 ? 'active' : ''} ${currentStep > 1 ? 'done' : ''}`} role="listitem">
        <span class="step-dot"></span>
        <span>Scaling up</span>
      </div>
      <div class={`step ${currentStep >= 2 ? 'active' : ''} ${currentStep > 2 ? 'done' : ''}`} role="listitem">
        <span class="step-dot"></span>
        <span>Starting pod</span>
      </div>
      <div class={`step ${currentStep >= 3 ? 'active' : ''} ${currentStep > 3 ? 'done' : ''}`} role="listitem">
        <span class="step-dot"></span>
        <span>Readiness</span>
      </div>
      <div class={`step ${currentStep >= 4 ? 'active done' : ''}`} role="listitem">
        <span class="step-dot"></span>
        <span>Redirect</span>
      </div>
    </div>

    <div class="status-strip">
      <span class="phase-label">
        {#if progress?.ready}
          Redirecting you now…
        {:else if progress?.phase}
          {progress.phase}
        {:else}
          Sending scale-up request…
        {/if}
      </span>
      <span class="elapsed mono">{progress?.elapsedSec ?? localElapsed}s</span>
    </div>

    {#if progress?.error || actionError}
      <div class="alert error">
        <span>{progress?.error || actionError}</span>
        <button type="button" class="retry-btn" onclick={retryWake}>Retry</button>
      </div>
    {:else if streamNote}
      <div class="alert note">{streamNote}</div>
    {/if}

    {#if progress?.events && progress.events.length > 0}
      <div class="panel">
        <div class="panel-head">
          <span>Cluster Events</span>
          {#if progress.podName}
            <span class="mono muted">{progress.podName}</span>
          {/if}
        </div>
        <ul class="events-list mono">
          {#each progress.events as ev}
            <li>{ev}</li>
          {/each}
        </ul>
      </div>
    {/if}

    {#if progress?.logLines && progress.logLines.length > 0}
      <div class="panel">
        <div class="panel-head">
          <span>Container Logs ({progress.logLines.length} lines)</span>
          <button type="button" class="toggle-btn" onclick={() => (showLogs = !showLogs)}>
            {showLogs ? 'Hide' : 'Show'}
          </button>
        </div>
        {#if showLogs}
          <pre class="logs mono">{progress.logLines.join('\n')}</pre>
        {/if}
      </div>
    {/if}

    <div class="actions">
      {#if safeTargetUrl}
        <a class={`primary-btn ${progress?.ready ? '' : 'secondary'}`} href={safeTargetUrl}>
          {progress?.ready ? 'Open now' : 'Try opening directly'}
        </a>
      {/if}
    </div>
  </section>
</main>

<style>
  .wake-page {
    min-height: 100vh;
    display: flex;
    align-items: center;
    justify-content: center;
    padding: 28px 16px;
  }

  .wake-card {
    width: min(560px, 100%);
    padding: 24px;
    border-radius: 14px;
    background: var(--surface);
    border: 1px solid var(--border-strong);
    box-shadow: var(--modal-shadow);
    backdrop-filter: blur(12px);
    -webkit-backdrop-filter: blur(12px);
    display: flex;
    flex-direction: column;
    gap: 18px;
  }

  .wake-top {
    display: flex;
    align-items: center;
    justify-content: space-between;
    font-size: 11.5px;
    color: var(--muted);
  }
  .brand-pill {
    text-transform: uppercase;
    letter-spacing: 0.7px;
    font-weight: 600;
    color: var(--section-heading);
  }
  .back-link {
    color: var(--text-secondary);
    text-decoration: none;
    font-weight: 500;
  }
  .back-link:hover {
    color: var(--text);
  }

  .hero {
    display: flex;
    align-items: center;
    gap: 16px;
  }
  .icon-ring {
    position: relative;
    padding: 4px;
    border-radius: 14px;
    border: 2px solid var(--border-strong);
    transition: border-color 0.2s ease, box-shadow 0.2s ease;
  }
  .icon-ring.is-waking {
    border-color: var(--amber);
    box-shadow: 0 0 0 4px rgba(245, 158, 11, 0.14);
    animation: pulse-ring 1.8s ease-in-out infinite;
  }
  .icon-ring.is-ready {
    border-color: var(--green);
    box-shadow: 0 0 0 4px rgba(34, 197, 94, 0.16);
  }
  .icon-ring.is-error {
    border-color: var(--red);
  }

  @keyframes pulse-ring {
    0%, 100% {
      box-shadow: 0 0 0 2px rgba(245, 158, 11, 0.12);
    }
    50% {
      box-shadow: 0 0 0 7px rgba(245, 158, 11, 0.24);
    }
  }

  .hero-text {
    min-width: 0;
  }
  .hero-text h1 {
    margin: 0;
    font-size: 19px;
    font-weight: 600;
    color: var(--heading);
    letter-spacing: -0.25px;
  }
  .subtitle {
    margin: 4px 0 0;
    font-size: 12px;
    color: var(--muted);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .sep {
    margin: 0 6px;
  }

  .steps {
    display: grid;
    grid-template-columns: repeat(4, 1fr);
    gap: 8px;
  }
  .step {
    display: flex;
    align-items: center;
    gap: 6px;
    padding: 7px 9px;
    border-radius: 8px;
    border: 1px solid var(--border);
    background: var(--control-bg);
    font-size: 11.5px;
    color: var(--muted);
  }
  .step-dot {
    width: 6px;
    height: 6px;
    border-radius: 50%;
    background: var(--dot-unknown);
    flex-shrink: 0;
  }
  .step.active {
    color: var(--text);
    border-color: var(--amber);
  }
  .step.active .step-dot {
    background: var(--amber);
  }
  .step.done {
    border-color: rgba(34, 197, 94, 0.45);
    color: var(--text);
  }
  .step.done .step-dot {
    background: var(--green);
  }

  .status-strip {
    display: flex;
    align-items: center;
    justify-content: space-between;
    padding: 10px 12px;
    border-radius: 8px;
    background: var(--control-bg);
    border: 1px solid var(--border);
    font-size: 12.5px;
  }
  .phase-label {
    color: var(--text);
    font-weight: 500;
  }
  .elapsed {
    color: var(--muted);
    font-size: 12px;
  }

  .alert {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 10px;
    padding: 10px 12px;
    border-radius: 8px;
    font-size: 12.5px;
  }
  .alert.error {
    background: rgba(239, 68, 68, 0.12);
    border: 1px solid rgba(239, 68, 68, 0.35);
    color: var(--red);
  }
  .alert.note {
    background: var(--control-bg);
    border: 1px solid var(--border);
    color: var(--text-secondary);
  }
  .retry-btn,
  .toggle-btn {
    padding: 4px 10px;
    font-size: 11.5px;
    border-radius: 6px;
    background: var(--kbd-bg);
    border: 1px solid var(--kbd-border);
    color: var(--text);
    cursor: pointer;
  }

  .panel {
    display: flex;
    flex-direction: column;
    gap: 6px;
  }
  .panel-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    font-size: 11px;
    font-weight: 600;
    text-transform: uppercase;
    letter-spacing: 0.6px;
    color: var(--section-heading);
  }
  .muted {
    text-transform: none;
    letter-spacing: 0;
    font-weight: 400;
    color: var(--muted);
  }
  .events-list {
    margin: 0;
    padding: 10px 12px;
    list-style: none;
    border-radius: 8px;
    background: var(--code-bg);
    border: 1px solid var(--border);
    color: var(--code-text);
    font-size: 11.5px;
    line-height: 1.5;
    display: flex;
    flex-direction: column;
    gap: 4px;
    max-height: 150px;
    overflow-y: auto;
  }
  .logs {
    margin: 0;
    padding: 10px 12px;
    border-radius: 8px;
    background: var(--code-bg);
    border: 1px solid var(--border);
    color: var(--code-text);
    font-size: 11px;
    line-height: 1.45;
    max-height: 190px;
    overflow: auto;
    white-space: pre-wrap;
    word-break: break-word;
  }

  .actions {
    display: flex;
    justify-content: flex-end;
    gap: 8px;
  }
  .primary-btn {
    padding: 9px 14px;
    border-radius: 8px;
    text-decoration: none;
    font-size: 13px;
    font-weight: 500;
    background: var(--green);
    color: #fff;
  }
  .primary-btn.secondary {
    background: var(--surface-elevated);
    border: 1px solid var(--border-strong);
    color: var(--text);
  }

  @media (max-width: 520px) {
    .steps {
      grid-template-columns: repeat(2, 1fr);
    }
  }
</style>
