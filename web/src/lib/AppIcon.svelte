<script lang="ts">
  import { getBuiltinIcon, getFallbackEmoji, resolveIconCandidates } from './icons';

  interface Props {
    name: string;
    icon?: string;
    size?: 'lg' | 'md' | 'sm';
    class?: string;
  }

  let { name, icon, size = 'md', class: className = '' }: Props = $props();
  let candidateIdx = $state(0);

  let isExplicitUrl = $derived(
    Boolean(icon && (/^https?:\/\//i.test(icon.trim()) || icon.trim().startsWith('/')))
  );
  let builtin = $derived(isExplicitUrl ? null : getBuiltinIcon(icon, name));
  let candidates = $derived(resolveIconCandidates(icon, name));
  let currentUrl = $derived(
    candidateIdx < candidates.urls.length ? candidates.urls[candidateIdx] : null
  );

  $effect(() => {
    icon;
    name;
    candidateIdx = 0;
  });

  function handleError() {
    candidateIdx += 1;
  }
</script>

<div class={`app-icon size-${size} ${className}`.trim()} aria-hidden="true">
  {#if builtin === 'kubevirt'}
    <svg class="builtin-svg" viewBox="0 0 48 48" fill="none">
      <polygon points="24,4 42,14 42,34 24,44 6,34 6,14" fill="#0d9488" fill-opacity="0.18" stroke="#14b8a6" stroke-width="2.6" stroke-linejoin="round" />
      <path d="M15 18l7 14 7-14M25 27l5-9 4 9" stroke="#2dd4bf" stroke-width="3" stroke-linecap="round" stroke-linejoin="round" />
    </svg>
  {:else if builtin === 'trilio'}
    <svg class="builtin-svg" viewBox="0 0 48 48" fill="none">
      <rect x="7" y="9" width="34" height="30" rx="7" fill="#10b981" fill-opacity="0.15" stroke="#34d399" stroke-width="2.5" />
      <circle cx="24" cy="24" r="8" stroke="#34d399" stroke-width="2.5" />
      <circle cx="24" cy="24" r="2.5" fill="#6ee7b7" />
      <path d="M24 16v3M24 29v3M16 24h3M29 24h3" stroke="#6ee7b7" stroke-width="2.2" stroke-linecap="round" />
    </svg>
  {:else if builtin === 'router'}
    <svg class="builtin-svg" viewBox="0 0 48 48" fill="none">
      <path d="M16 17a11 11 0 0 1 16 0M19.5 21a6 6 0 0 1 9 0" stroke="#60a5fa" stroke-width="2.5" stroke-linecap="round" />
      <path d="M15 14v11M33 14v11" stroke="#60a5fa" stroke-width="2.6" stroke-linecap="round" />
      <rect x="8" y="25" width="32" height="12" rx="4" fill="#3b82f6" fill-opacity="0.18" stroke="#60a5fa" stroke-width="2.4" />
      <circle cx="15" cy="31" r="2" fill="#22c55e" />
      <circle cx="21" cy="31" r="2" fill="#60a5fa" />
      <circle cx="27" cy="31" r="2" fill="#60a5fa" />
    </svg>
  {:else if builtin === 'vmpire'}
    <svg class="builtin-svg" viewBox="0 0 48 48" fill="none">
      <rect x="6" y="8" width="36" height="32" rx="8" fill="#8b5cf6" fill-opacity="0.16" stroke="#a78bfa" stroke-width="2.4" />
      <path d="M14 17l7 15 6-11 7 11" stroke="#c4b5fd" stroke-width="3" stroke-linecap="round" stroke-linejoin="round" />
    </svg>
  {:else if builtin === 'qui'}
    <svg class="builtin-svg" viewBox="0 0 48 48" fill="none">
      <circle cx="23" cy="23" r="12" fill="#3b82f6" fill-opacity="0.18" stroke="#60a5fa" stroke-width="3" />
      <path d="M29 29l8 8" stroke="#60a5fa" stroke-width="3.2" stroke-linecap="round" />
    </svg>
  {:else if builtin === 'profilarr'}
    <svg class="builtin-svg" viewBox="0 0 48 48" fill="none">
      <rect x="8" y="8" width="32" height="32" rx="8" fill="#f59e0b" fill-opacity="0.16" stroke="#fbbf24" stroke-width="2.4" />
      <path d="M15 28h18M15 20h12M15 34h10" stroke="#fcd34d" stroke-width="2.8" stroke-linecap="round" />
      <circle cx="32" cy="20" r="3" fill="#fbbf24" />
    </svg>
  {:else if builtin === 'selfhst'}
    <svg class="builtin-svg" viewBox="0 0 48 48" fill="none">
      <rect x="8" y="10" width="32" height="11" rx="3.5" stroke="#60a5fa" stroke-width="2.4" />
      <rect x="8" y="27" width="32" height="11" rx="3.5" stroke="#60a5fa" stroke-width="2.4" />
      <circle cx="14" cy="15.5" r="2" fill="#22c55e" />
      <circle cx="14" cy="32.5" r="2" fill="#22c55e" />
    </svg>
  {:else if builtin === 'mit'}
    <svg class="builtin-svg" viewBox="0 0 48 48" fill="none">
      <rect x="6" y="10" width="36" height="28" rx="6" fill="#ef4444" fill-opacity="0.16" stroke="#f87171" stroke-width="2.4" />
      <path d="M13 17v14M19 17v9M25 17v14M31 22v9M31 17h6" stroke="#fca5a5" stroke-width="3" stroke-linecap="round" />
    </svg>
  {:else if currentUrl}
    <img
      src={currentUrl}
      alt=""
      class={candidates.isMdi ? 'mdi' : ''}
      loading="lazy"
      onerror={handleError}
    />
  {:else}
    <span class="emoji-fallback">{getFallbackEmoji(name, icon)}</span>
  {/if}
</div>

<style>
  .app-icon {
    border-radius: var(--icon-radius);
    background: var(--icon-tile);
    border: 1px solid var(--icon-border);
    display: flex;
    align-items: center;
    justify-content: center;
    flex-shrink: 0;
    overflow: hidden;
  }
  .app-icon.size-lg {
    width: 48px;
    height: 48px;
    border-radius: 12px;
  }
  .app-icon.size-md {
    width: 36px;
    height: 36px;
  }
  .app-icon.size-sm {
    width: 18px;
    height: 18px;
    border-radius: 4px;
    background: transparent;
    border-color: transparent;
  }
  .app-icon img,
  .builtin-svg {
    width: 22px;
    height: 22px;
    object-fit: contain;
    display: block;
  }
  .app-icon.size-lg img,
  .app-icon.size-lg .builtin-svg {
    width: 30px;
    height: 30px;
  }
  .app-icon.size-sm img,
  .app-icon.size-sm .builtin-svg {
    width: 15px;
    height: 15px;
  }
  .app-icon img.mdi {
    filter: invert(0.84);
  }
  :global([data-theme-mode='light']) .app-icon img.mdi {
    filter: invert(0.22);
  }
  .emoji-fallback {
    font-size: 21px;
    line-height: 1;
    display: flex;
    align-items: center;
    justify-content: center;
    user-select: none;
  }
  .app-icon.size-lg .emoji-fallback {
    font-size: 28px;
  }
  .app-icon.size-sm .emoji-fallback {
    font-size: 14px;
  }
</style>
