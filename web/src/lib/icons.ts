const DASHBOARD_ICONS_BASE =
  'https://cdn.jsdelivr.net/gh/homarr-labs/dashboard-icons/svg';
const SELFHST_ICONS_BASE =
  'https://cdn.jsdelivr.net/gh/selfhst/icons/svg';
const MDI_ICONS_BASE =
  'https://cdn.jsdelivr.net/npm/@mdi/svg@7.4.47/svg';

// Canonical slug aliases so common K8s service names map to verified Dashboard Icons / selfh.st filenames.
const SLUG_ALIASES: Record<string, string> = {
  vscode: 'visual-studio-code',
  'code-server': 'visual-studio-code',
  pihole: 'pi-hole',
  'pi-hole': 'pi-hole',
  argocd: 'argo-cd',
  epicgames: 'epic-games',
  linuxserver: 'linuxserver-io',
};

export type BuiltinIconId =
  | 'router'
  | 'kubevirt'
  | 'trilio'
  | 'vmpire'
  | 'qui'
  | 'profilarr'
  | 'selfhst'
  | 'mit';

const BUILTIN_ICONS = new Set<BuiltinIconId>([
  'router',
  'kubevirt',
  'trilio',
  'vmpire',
  'qui',
  'profilarr',
  'selfhst',
  'mit',
]);

export function getBuiltinIcon(icon?: string, name?: string): BuiltinIconId | null {
  const candidates = [icon, name].filter(Boolean) as string[];
  for (const raw of candidates) {
    const clean = sanitizeSlug(raw.replace(/^(selfhst:|mdi:)/i, ''));
    if (clean === 'router' || clean === 'router-wireless' || clean.includes('router')) {
      return 'router';
    }
    if (clean.includes('kubevirt')) return 'kubevirt';
    if (clean.includes('trilio')) return 'trilio';
    if (clean.includes('vmpire')) return 'vmpire';
    if (clean === 'qui') return 'qui';
    if (clean === 'profilarr') return 'profilarr';
    if (clean === 'selfhst' || clean === 'selfh-st') return 'selfhst';
    if (clean === 'mit' || clean.includes('opencourseware')) return 'mit';
    if (BUILTIN_ICONS.has(clean as BuiltinIconId)) {
      return clean as BuiltinIconId;
    }
  }
  return null;
}

export function resolveIconCandidates(icon?: string, name?: string): { urls: string[]; isMdi: boolean } {
  const raw = icon?.trim() || name?.trim() || '';
  if (!raw) return { urls: [], isMdi: false };

  if (/^https?:\/\//i.test(raw) || raw.startsWith('/')) {
    return { urls: [raw], isMdi: false };
  }
  if (raw.startsWith('mdi:')) {
    const slug = sanitizeSlug(raw.slice('mdi:'.length));
    return { urls: slug ? [`${MDI_ICONS_BASE}/${slug}.svg`] : [], isMdi: true };
  }
  if (raw.startsWith('selfhst:')) {
    const slug = sanitizeSlug(raw.slice('selfhst:'.length));
    return {
      urls: slug
        ? [`${SELFHST_ICONS_BASE}/${slug}.svg`, `${DASHBOARD_ICONS_BASE}/${slug}.svg`]
        : [],
      isMdi: false,
    };
  }

  const baseSlug = sanitizeSlug(raw);
  if (!baseSlug) return { urls: [], isMdi: false };
  const aliased = SLUG_ALIASES[baseSlug] ?? baseSlug;

  const urls = [
    `${DASHBOARD_ICONS_BASE}/${aliased}.svg`,
    `${SELFHST_ICONS_BASE}/${aliased}.svg`,
  ];
  if (aliased !== baseSlug) {
    urls.push(`${DASHBOARD_ICONS_BASE}/${baseSlug}.svg`, `${SELFHST_ICONS_BASE}/${baseSlug}.svg`);
  }
  return { urls, isMdi: false };
}

const FALLBACK_EMOJIS = [
  '🚀', '⚡', '🛸', '🔮', '🧩', '🛰️', '🧰', '🦊',
  '🐙', '🔥', '💎', '🧭', '🪐', '🎛️', '📡', '🧊',
  '⚙️', '🍀', '🦄', '🦉', '📦', '🛡️', '🎯', '🌟',
  '🌀', '🧲', '🔭', '🧪', '🕹️', '🎲', '🦖', '🐝',
];

export function getFallbackEmoji(name: string, icon?: string): string {
  const seed = (icon?.trim() || name.trim()).toLowerCase();
  if (!seed) {
    return FALLBACK_EMOJIS[Math.floor(Math.random() * FALLBACK_EMOJIS.length)];
  }
  let hash = 2166136261;
  for (let i = 0; i < seed.length; i++) {
    hash ^= seed.charCodeAt(i);
    hash = Math.imul(hash, 16777619);
  }
  return FALLBACK_EMOJIS[(hash >>> 0) % FALLBACK_EMOJIS.length];
}

export function getInitials(name: string): string {
  const words = name.trim().split(/[\s\-_]+/).filter(Boolean);
  if (words.length === 0) return '?';
  if (words.length === 1) return words[0].slice(0, 2).toUpperCase();
  return (words[0][0] + words[1][0]).toUpperCase();
}

function sanitizeSlug(value: string): string {
  return value
    .trim()
    .toLowerCase()
    .replace(/[^a-z0-9-]+/g, '-')
    .replace(/^-+|-+$/g, '');
}
