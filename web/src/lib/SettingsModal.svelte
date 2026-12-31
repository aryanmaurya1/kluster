<script lang="ts">
  import { THEMES, type Theme } from './theme';

  interface Props {
    open: boolean;
    hideScaledZero: boolean;
    openInNewTab: boolean;
    theme: Theme;
    sleepEnabled?: boolean;
    awakeSleepCount?: number;
    sleepingAll?: boolean;
    onToggleHideScaledZero: () => void;
    onToggleLinkTarget: () => void;
    onSetTheme: (next: Theme) => void;
    onSleepAll?: () => void;
    onClose: () => void;
  }

  let {
    open,
    hideScaledZero,
    openInNewTab,
    theme,
    sleepEnabled = false,
    awakeSleepCount = 0,
    sleepingAll = false,
    onToggleHideScaledZero,
    onToggleLinkTarget,
    onSetTheme,
    onSleepAll,
    onClose,
  }: Props = $props();

  let dialogEl = $state<HTMLDivElement | null>(null);

  $effect(() => {
    if (open) {
      queueMicrotask(() => dialogEl?.focus());
    }
  });

  function handleKeydown(e: KeyboardEvent) {
    if (e.key === 'Escape') {
      e.preventDefault();
      onClose();
    }
  }
</script>

{#if open}
  <div class="modal-backdrop" role="presentation" onclick={onClose}>
    <div
      bind:this={dialogEl}
      class="settings-dialog"
      role="dialog"
      aria-modal="true"
      aria-labelledby="settings-title"
      tabindex="-1"
      onclick={(e) => e.stopPropagation()}
      onkeydown={handleKeydown}
    >
      <div class="dialog-head">
        <h2 id="settings-title">Settings</h2>
        <button type="button" class="close-btn" onclick={onClose} aria-label="Close settings">
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8">
            <path d="M18 6L6 18M6 6l12 12" />
          </svg>
        </button>
      </div>

      <div class="dialog-body">
        <div class="setting-row">
          <div class="setting-copy">
            <span class="setting-label">Hide scaled-to-0 services</span>
            <span class="setting-desc">Hide deployments scaled to 0 by user. Sleeping Wake-on-HTTP apps stay visible.</span>
          </div>
          <button
            type="button"
            role="switch"
            aria-checked={hideScaledZero}
            aria-label="Hide scaled-to-0 services"
            class={`switch ${hideScaledZero ? 'on' : ''}`}
            onclick={onToggleHideScaledZero}
          >
            <span class="thumb"></span>
          </button>
        </div>

        <div class="setting-row">
          <div class="setting-copy">
            <span class="setting-label">Open in same tab</span>
            <span class="setting-desc">Open service and bookmark links in the current browser tab.</span>
          </div>
          <button
            type="button"
            role="switch"
            aria-checked={!openInNewTab}
            aria-label="Open links in same tab"
            class={`switch ${!openInNewTab ? 'on' : ''}`}
            onclick={onToggleLinkTarget}
          >
            <span class="thumb"></span>
          </button>
        </div>

        {#if sleepEnabled && onSleepAll}
          <div class="setting-row">
            <div class="setting-copy">
              <span class="setting-label">Auto-Sleep Actions</span>
              <span class="setting-desc">
                {#if awakeSleepCount > 0}
                  {awakeSleepCount} sleep-managed {awakeSleepCount === 1 ? 'app is' : 'apps are'} currently awake.
                {:else}
                  All unpinned sleep-managed apps are asleep.
                {/if}
              </span>
            </div>
            <button
              type="button"
              class="action-btn"
              disabled={awakeSleepCount === 0 || sleepingAll}
              onclick={onSleepAll}
            >
              {sleepingAll ? 'Sleeping...' : 'Sleep all'}
            </button>
          </div>
        {/if}

        <div class="theme-section">
          <div class="setting-copy">
            <span class="setting-label">Theme ({THEMES.length})</span>
            <span class="setting-desc">Pick a color palette for your dashboard.</span>
          </div>
          <div class="theme-grid" role="radiogroup" aria-label="Dashboard theme">
            {#each THEMES as item (item.id)}
              <button
                type="button"
                role="radio"
                aria-checked={theme === item.id}
                class={`theme-card ${theme === item.id ? 'active' : ''}`}
                onclick={() => onSetTheme(item.id)}
              >
                <span class="swatches" aria-hidden="true">
                  <span class="swatch" style={`background:${item.swatches[0]}`}></span>
                  <span class="swatch" style={`background:${item.swatches[1]}`}></span>
                  <span class="swatch" style={`background:${item.swatches[2]}`}></span>
                </span>
                <span class="theme-name">{item.label}</span>
              </button>
            {/each}
          </div>
        </div>
      </div>
    </div>
  </div>
{/if}

<style>
  .modal-backdrop {
    position: fixed;
    inset: 0;
    background: var(--backdrop);
    backdrop-filter: blur(4px);
    -webkit-backdrop-filter: blur(4px);
    z-index: 80;
    display: flex;
    align-items: flex-start;
    justify-content: center;
    padding: 8vh 16px 24px;
    overflow-y: auto;
  }

  .settings-dialog {
    width: min(500px, 100%);
    max-height: 84vh;
    background: var(--surface);
    border: 1px solid var(--border-strong);
    border-radius: 12px;
    box-shadow: var(--modal-shadow);
    backdrop-filter: blur(14px);
    -webkit-backdrop-filter: blur(14px);
    display: flex;
    flex-direction: column;
    overflow: hidden;
    outline: none;
  }

  .dialog-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    padding: 15px 18px;
    border-bottom: 1px solid var(--border);
    flex-shrink: 0;
  }
  .dialog-head h2 {
    margin: 0;
    font-size: 15px;
    font-weight: 600;
    color: var(--heading);
  }
  .close-btn {
    width: 28px;
    height: 28px;
    padding: 0;
    border: none;
    border-radius: 6px;
    background: transparent;
    color: var(--muted);
    display: flex;
    align-items: center;
    justify-content: center;
    cursor: pointer;
  }
  .close-btn:hover {
    color: var(--text);
    background: var(--surface-elevated);
  }
  .close-btn svg {
    width: 15px;
    height: 15px;
  }

  .dialog-body {
    padding: 6px 18px 18px;
    display: flex;
    flex-direction: column;
    overflow-y: auto;
  }

  .setting-row {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 16px;
    padding: 13px 0;
    border-bottom: 1px solid var(--border);
  }

  .setting-copy {
    display: flex;
    flex-direction: column;
    gap: 3px;
    min-width: 0;
  }
  .setting-label {
    font-size: 13.5px;
    font-weight: 500;
    color: var(--text);
  }
  .setting-desc {
    font-size: 12px;
    line-height: 1.4;
    color: var(--muted);
  }

  .switch {
    position: relative;
    width: 40px;
    height: 22px;
    padding: 0;
    border-radius: 999px;
    border: 1px solid var(--control-border);
    background: var(--control-bg);
    flex-shrink: 0;
    cursor: pointer;
    transition: background-color 0.16s ease, border-color 0.16s ease;
  }
  .switch.on {
    background: var(--blue);
    border-color: var(--blue);
  }
  .thumb {
    position: absolute;
    top: 2px;
    left: 2px;
    width: 16px;
    height: 16px;
    border-radius: 50%;
    background: var(--text);
    transition: transform 0.16s ease, background-color 0.16s ease;
  }
  .switch.on .thumb {
    transform: translateX(18px);
    background: #ffffff;
  }

  .action-btn {
    height: 30px;
    padding: 0 12px;
    border-radius: 7px;
    border: 1px solid var(--border-strong);
    background: var(--surface-elevated);
    color: var(--text);
    font-size: 12px;
    font-weight: 500;
    cursor: pointer;
    flex-shrink: 0;
  }
  .action-btn:hover:not(:disabled) {
    border-color: var(--control-border-hover);
  }
  .action-btn:disabled {
    opacity: 0.5;
    cursor: not-allowed;
  }

  .theme-section {
    display: flex;
    flex-direction: column;
    gap: 10px;
    padding-top: 13px;
  }

  .theme-grid {
    display: grid;
    grid-template-columns: repeat(2, minmax(0, 1fr));
    gap: 7px;
  }

  .theme-card {
    display: flex;
    align-items: center;
    justify-content: flex-start;
    gap: 9px;
    padding: 8px 10px;
    border-radius: 8px;
    border: 1px solid var(--control-border);
    background: var(--control-bg);
    color: var(--text-secondary);
    font-size: 12.5px;
    font-weight: 500;
    text-align: left;
    cursor: pointer;
    transition: border-color 0.14s ease, background-color 0.14s ease, color 0.14s ease;
  }
  .theme-card:hover {
    color: var(--text);
    background: var(--control-hover-bg);
    border-color: var(--control-border-hover);
  }
  .theme-card.active {
    color: var(--text);
    background: var(--surface-elevated);
    border-color: var(--blue);
    box-shadow: 0 0 0 1px var(--blue);
  }

  .swatches {
    display: inline-flex;
    align-items: center;
    gap: 3px;
    flex-shrink: 0;
  }
  .swatch {
    width: 11px;
    height: 11px;
    border-radius: 50%;
    border: 1px solid rgba(128, 128, 128, 0.35);
  }

  .theme-name {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
</style>
