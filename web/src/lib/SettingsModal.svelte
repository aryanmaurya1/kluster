<script lang="ts">
  import type { Theme } from './theme';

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

        <div class="setting-row theme-row">
          <div class="setting-copy">
            <span class="setting-label">Theme</span>
            <span class="setting-desc">Choose your preferred dashboard appearance.</span>
          </div>
          <div class="segmented" role="group" aria-label="Theme">
            <button
              type="button"
              class={`seg-btn ${theme === 'dark' ? 'active' : ''}`}
              aria-pressed={theme === 'dark'}
              onclick={() => onSetTheme('dark')}
            >
              <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8">
                <path d="M21 12.79A9 9 0 1 1 11.21 3 7 7 0 0 0 21 12.79z" />
              </svg>
              Dark
            </button>
            <button
              type="button"
              class={`seg-btn ${theme === 'light' ? 'active' : ''}`}
              aria-pressed={theme === 'light'}
              onclick={() => onSetTheme('light')}
            >
              <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8">
                <circle cx="12" cy="12" r="4" />
                <path d="M12 2v2M12 20v2M4.93 4.93l1.41 1.41M17.66 17.66l1.41 1.41M2 12h2M20 12h2M6.34 17.66l-1.41 1.41M19.07 4.93l-1.41 1.41" />
              </svg>
              Light
            </button>
          </div>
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
    padding: 14vh 16px 24px;
  }

  .settings-dialog {
    width: min(440px, 100%);
    background: var(--surface);
    border: 1px solid var(--border-strong);
    border-radius: 12px;
    box-shadow: var(--modal-shadow);
    backdrop-filter: blur(14px);
    -webkit-backdrop-filter: blur(14px);
    overflow: hidden;
    outline: none;
  }

  .dialog-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    padding: 15px 18px;
    border-bottom: 1px solid var(--border);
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
    padding: 8px 18px 16px;
    display: flex;
    flex-direction: column;
  }

  .setting-row {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 16px;
    padding: 14px 0;
    border-bottom: 1px solid var(--border);
  }
  .setting-row:last-child {
    border-bottom: none;
    padding-bottom: 4px;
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

  .segmented {
    display: inline-flex;
    padding: 3px;
    border-radius: 8px;
    background: var(--control-bg);
    border: 1px solid var(--control-border);
    flex-shrink: 0;
    gap: 2px;
  }
  .seg-btn {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    height: 26px;
    padding: 0 9px;
    border: none;
    border-radius: 6px;
    background: transparent;
    color: var(--muted);
    font-size: 12px;
    font-weight: 500;
    cursor: pointer;
    transition: background-color 0.14s ease, color 0.14s ease;
  }
  .seg-btn:hover {
    color: var(--text);
  }
  .seg-btn.active {
    background: var(--surface-elevated);
    color: var(--text);
  }
  .seg-btn svg {
    width: 13px;
    height: 13px;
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
</style>
