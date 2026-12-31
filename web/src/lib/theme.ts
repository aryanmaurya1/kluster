export type Theme =
  | 'dark'
  | 'light'
  | 'nord'
  | 'dracula'
  | 'catppuccin'
  | 'tokyonight'
  | 'gruvbox'
  | 'rosepine'
  | 'solarized-dark'
  | 'solarized-light'
  | 'everforest'
  | 'monokai'
  | 'midnight'
  | 'latte';

export interface ThemeMeta {
  id: Theme;
  label: string;
  mode: 'dark' | 'light';
  swatches: [string, string, string];
}

export const THEMES: ThemeMeta[] = [
  { id: 'dark', label: 'Slate', mode: 'dark', swatches: ['#0b0f19', '#1e293b', '#60a5fa'] },
  { id: 'light', label: 'Daylight', mode: 'light', swatches: ['#f1f5f9', '#ffffff', '#2563eb'] },
  { id: 'nord', label: 'Nord', mode: 'dark', swatches: ['#2e3440', '#3b4252', '#88c0d0'] },
  { id: 'dracula', label: 'Dracula', mode: 'dark', swatches: ['#282a36', '#44475a', '#bd93f9'] },
  { id: 'catppuccin', label: 'Mocha', mode: 'dark', swatches: ['#1e1e2e', '#313244', '#cba6f7'] },
  { id: 'tokyonight', label: 'Tokyo Night', mode: 'dark', swatches: ['#1a1b26', '#24283b', '#7aa2f7'] },
  { id: 'gruvbox', label: 'Gruvbox', mode: 'dark', swatches: ['#282828', '#3c3836', '#fabd2f'] },
  { id: 'rosepine', label: 'Rosé Pine', mode: 'dark', swatches: ['#191724', '#26233a', '#ebbcba'] },
  { id: 'solarized-dark', label: 'Solarized Dark', mode: 'dark', swatches: ['#002b36', '#073642', '#2aa198'] },
  { id: 'solarized-light', label: 'Solarized Light', mode: 'light', swatches: ['#fdf6e3', '#eee8d5', '#268bd2'] },
  { id: 'everforest', label: 'Everforest', mode: 'dark', swatches: ['#2d353b', '#343f44', '#a7c080'] },
  { id: 'monokai', label: 'Monokai Pro', mode: 'dark', swatches: ['#2d2a2e', '#403e41', '#ff6188'] },
  { id: 'midnight', label: 'OLED Midnight', mode: 'dark', swatches: ['#000000', '#111318', '#38bdf8'] },
  { id: 'latte', label: 'Catppuccin Latte', mode: 'light', swatches: ['#eff1f5', '#ffffff', '#7287fd'] },
];

const THEME_MAP = new Map<string, ThemeMeta>(THEMES.map((t) => [t.id, t]));
const STORAGE_KEY = 'kluster-theme';

export function getInitialTheme(): Theme {
  try {
    const saved = localStorage.getItem(STORAGE_KEY);
    if (saved && THEME_MAP.has(saved)) {
      return saved as Theme;
    }
  } catch {
    // Storage may be blocked in strict privacy / embedded contexts.
  }
  return 'dark';
}

export function applyTheme(theme: Theme): void {
  const meta = THEME_MAP.get(theme) ?? THEMES[0];
  document.documentElement.setAttribute('data-theme', meta.id);
  document.documentElement.setAttribute('data-theme-mode', meta.mode);
  try {
    localStorage.setItem(STORAGE_KEY, meta.id);
  } catch {
    // Ignore storage write errors when storage is unavailable or full.
  }
}
