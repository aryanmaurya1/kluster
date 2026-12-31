<script lang="ts">
  import AppIcon from './AppIcon.svelte';
  import type { App } from './api';
  import { copyToClipboard } from './clipboard';

  interface Props {
    app: App | null;
    openInNewTab: boolean;
    onClose: () => void;
  }

  let { app, openInNewTab, onClose }: Props = $props();
  let copiedYaml = $state(false);
  let copyTimer: ReturnType<typeof setTimeout> | null = null;

  $effect(() => {
    void app?.id;
    copiedYaml = false;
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
    return `metadata:\n  annotations:\n    kluster.io/name: "${app.name}"\n    kluster.io/group: "${app.group}"\n    kluster.io/icon: "${app.icon ?? ''}"`;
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
            {:else if app.status === 'down'}
              Offline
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
        href={app.url}
        target={openInNewTab ? '_blank' : '_self'}
        rel={openInNewTab ? 'noopener noreferrer' : undefined}
      >
        <span>Open {app.displayUrl}</span>
        <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8">
          <path d="M7 17L17 7M9 7h8v8" />
        </svg>
      </a>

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
    width: min(380px, 100vw);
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
    padding: 20px 22px;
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
  .close-btn {
    width: 30px;
    height: 30px;
    padding: 0;
    border: none;
    background: transparent;
    color: var(--muted);
  }
  .close-btn:hover {
    color: var(--text);
  }
  .close-btn svg {
    width: 16px;
    height: 16px;
  }

  .drawer-body {
    padding: 20px 22px;
    overflow-y: auto;
    display: flex;
    flex-direction: column;
    gap: 22px;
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
