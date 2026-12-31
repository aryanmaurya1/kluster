<script lang="ts">
  import AppIcon from './AppIcon.svelte';
  import { buildWakePageHref, type App, type BookmarkGroup, type BookmarkItem } from './api';

  interface Props {
    open: boolean;
    apps: App[];
    bookmarks: BookmarkGroup[];
    openInNewTab: boolean;
    onClose: () => void;
    onInspect: (app: App) => void;
  }

  let { open, apps, bookmarks, openInNewTab, onClose, onInspect }: Props = $props();
  let query = $state('');
  let selectedIdx = $state(0);
  let inputEl = $state<HTMLInputElement | null>(null);

  $effect(() => {
    if (open) {
      query = '';
      selectedIdx = 0;
      queueMicrotask(() => inputEl?.focus());
    }
  });

  let normalized = $derived(query.trim().toLowerCase());

  let matchedApps = $derived.by(() => {
    if (!normalized) return apps.slice(0, 8);
    return apps.filter((a) =>
      [a.name, a.displayUrl, a.group, a.namespace ?? '', a.sourceDetail ?? '', a.description ?? '']
        .join(' ')
        .toLowerCase()
        .includes(normalized)
    );
  });

  interface FlatBookmark {
    group: string;
    item: BookmarkItem;
    host: string;
  }

  let matchedBookmarks = $derived.by((): FlatBookmark[] => {
    const flat: FlatBookmark[] = [];
    for (const g of bookmarks) {
      for (const item of g.items) {
        let host = item.url;
        try {
          host = new URL(item.url).hostname.replace(/^www\./, '');
        } catch {
          // keep raw
        }
        if (
          !normalized ||
          item.name.toLowerCase().includes(normalized) ||
          item.url.toLowerCase().includes(normalized) ||
          g.group.toLowerCase().includes(normalized)
        ) {
          flat.push({ group: g.group, item, host });
        }
      }
    }
    return normalized ? flat : flat.slice(0, 5);
  });

  let totalResults = $derived(matchedApps.length + matchedBookmarks.length);

  $effect(() => {
    if (selectedIdx >= totalResults) {
      selectedIdx = Math.max(0, totalResults - 1);
    }
  });

  function appTargetURL(app: App): string {
    if (app.sleep?.enabled && (app.status === 'sleeping' || app.status === 'waking')) {
      return buildWakePageHref(app);
    }
    return app.url;
  }

  function openURL(url: string) {
    if (openInNewTab) {
      window.open(url, '_blank', 'noopener,noreferrer');
    } else {
      window.location.href = url;
    }
    onClose();
  }

  function handleKeydown(e: KeyboardEvent) {
    if (e.key === 'Escape') {
      e.preventDefault();
      onClose();
      return;
    }
    if (e.key === 'ArrowDown') {
      e.preventDefault();
      if (totalResults > 0) {
        selectedIdx = (selectedIdx + 1) % totalResults;
      }
      return;
    }
    if (e.key === 'ArrowUp') {
      e.preventDefault();
      if (totalResults > 0) {
        selectedIdx = (selectedIdx - 1 + totalResults) % totalResults;
      }
      return;
    }
    if (e.key === 'Enter' && totalResults > 0) {
      e.preventDefault();
      if (selectedIdx < matchedApps.length) {
        openURL(appTargetURL(matchedApps[selectedIdx]));
      } else {
        const bm = matchedBookmarks[selectedIdx - matchedApps.length];
        if (bm) openURL(bm.item.url);
      }
    }
  }
</script>

{#if open}
  <div class="modal-backdrop" role="presentation" onclick={onClose}>
    <div
      class="palette"
      role="dialog"
      aria-modal="true"
      aria-label="Search applications and bookmarks"
      tabindex="-1"
      onclick={(e) => e.stopPropagation()}
      onkeydown={handleKeydown}
    >
      <div class="palette-input-row">
        <svg class="search-ico" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8">
          <circle cx="11" cy="11" r="7" />
          <path d="M21 21l-4.35-4.35" />
        </svg>
        <input
          bind:this={inputEl}
          bind:value={query}
          type="text"
          placeholder="Jump to service or bookmark..."
          aria-label="Search services and bookmarks"
        />
        <button type="button" class="esc-key" onclick={onClose}>esc</button>
      </div>

      <div class="palette-results">
        {#if totalResults === 0}
          <div class="no-results">No matches for "{query}".</div>
        {/if}

        {#if matchedApps.length > 0}
          <div class="group-label">Services</div>
          {#each matchedApps as app, idx (app.id)}
            <div
              class={`result-row ${selectedIdx === idx ? 'selected' : ''}`}
              role="button"
              tabindex="0"
              onmouseenter={() => (selectedIdx = idx)}
              onclick={() => openURL(appTargetURL(app))}
              onkeydown={(e) => e.key === 'Enter' && openURL(appTargetURL(app))}
            >
              <AppIcon class="service-icon" name={app.name} icon={app.icon} size="sm" />
              <span class="row-title">{app.name}</span>
              <span class="row-url">{app.displayUrl}</span>
              <div class="row-right">
                <button
                  type="button"
                  class="inspect-mini"
                  onclick={(e) => {
                    e.stopPropagation();
                    onClose();
                    onInspect(app);
                  }}
                >
                  Info
                </button>
                <span class={`status-dot status-${app.status}`}></span>
              </div>
            </div>
          {/each}
        {/if}

        {#if matchedBookmarks.length > 0}
          <div class="group-label">Bookmarks</div>
          {#each matchedBookmarks as bm, bIdx (bm.group + bm.item.url + bm.item.name)}
            <div
              class={`result-row ${selectedIdx === matchedApps.length + bIdx ? 'selected' : ''}`}
              role="button"
              tabindex="0"
              onmouseenter={() => (selectedIdx = matchedApps.length + bIdx)}
              onclick={() => openURL(bm.item.url)}
              onkeydown={(e) => e.key === 'Enter' && openURL(bm.item.url)}
            >
              <AppIcon class="bookmark-icon" name={bm.item.name} icon={bm.item.icon} size="sm" />
              <span class="row-title">{bm.item.name}</span>
              <span class="row-url">{bm.host}</span>
              <span class="row-group">{bm.group}</span>
            </div>
          {/each}
        {/if}
      </div>

      <div class="palette-footer">
        <span>↑↓ navigate &middot; ↵ open &middot; esc close</span>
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
    z-index: 80;
    display: flex;
    align-items: flex-start;
    justify-content: center;
    padding: 12vh 16px 24px;
  }
  .palette {
    width: min(560px, 100%);
    max-height: 70vh;
    background: var(--surface);
    border: 1px solid var(--border-strong);
    border-radius: 12px;
    box-shadow: var(--modal-shadow);
    display: flex;
    flex-direction: column;
    overflow: hidden;
  }
  .palette-input-row {
    display: flex;
    align-items: center;
    gap: 10px;
    padding: 13px 16px;
    border-bottom: 1px solid var(--border);
  }
  .search-ico {
    width: 16px;
    height: 16px;
    color: var(--muted);
    flex-shrink: 0;
  }
  .palette-input-row input {
    flex: 1;
    border: none;
    background: transparent;
    font-size: 14.5px;
    padding: 2px 0;
    color: var(--text);
  }
  .palette-input-row input:focus {
    outline: none;
  }
  .esc-key {
    font-size: 11px;
    padding: 2px 7px;
    border-radius: 5px;
    background: var(--kbd-bg);
    border: 1px solid var(--kbd-border);
    color: var(--kbd-text);
  }
  .palette-results {
    overflow-y: auto;
    padding: 8px;
    display: flex;
    flex-direction: column;
    gap: 2px;
  }
  .no-results {
    padding: 24px 16px;
    text-align: center;
    color: var(--muted);
    font-size: 13px;
  }
  .group-label {
    font-size: 10.5px;
    font-weight: 600;
    text-transform: uppercase;
    letter-spacing: 0.8px;
    color: var(--section-heading);
    padding: 8px 10px 4px;
  }
  .result-row {
    display: flex;
    align-items: center;
    gap: 10px;
    padding: 8px 10px;
    border-radius: 8px;
    cursor: pointer;
  }
  .result-row.selected {
    background: var(--surface-elevated);
  }
  .result-row.selected .row-url,
  .result-row.selected .row-group {
    color: var(--text-secondary);
  }
  .row-title {
    font-weight: 500;
    font-size: 13.5px;
    white-space: nowrap;
  }
  .row-url {
    flex: 1;
    color: var(--muted);
    font-size: 12px;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .row-right {
    display: flex;
    align-items: center;
    gap: 8px;
  }
  .inspect-mini {
    font-size: 11px;
    padding: 2px 7px;
    border-radius: 5px;
    background: transparent;
    color: var(--muted);
  }
  .inspect-mini:hover {
    color: var(--text);
  }
  .row-group {
    font-size: 11px;
    color: var(--muted);
  }
  .status-dot {
    width: 6px;
    height: 6px;
    border-radius: 50%;
    background: var(--dot-unknown);
    opacity: var(--dot-unknown-opacity);
  }
  .status-dot.status-up {
    background: var(--green);
    opacity: var(--dot-up-opacity);
  }
  .status-dot.status-down {
    background: var(--dot-down);
    opacity: var(--dot-down-opacity);
  }
  .status-dot.status-sleeping {
    background: var(--dot-sleeping);
    opacity: 0.9;
  }
  .status-dot.status-waking {
    background: var(--dot-waking);
    opacity: 0.95;
  }
  .palette-footer {
    padding: 8px 16px;
    border-top: 1px solid var(--border);
    font-size: 11px;
    color: var(--muted);
  }
</style>
