try {
  var t = localStorage.getItem('kluster-theme');
  var lightThemes = { light: 1, 'solarized-light': 1, latte: 1 };
  var validThemes = {
    dark: 1,
    light: 1,
    nord: 1,
    dracula: 1,
    catppuccin: 1,
    tokyonight: 1,
    gruvbox: 1,
    rosepine: 1,
    'solarized-dark': 1,
    'solarized-light': 1,
    everforest: 1,
    monokai: 1,
    midnight: 1,
    latte: 1,
  };
  if (t && validThemes[t]) {
    document.documentElement.setAttribute('data-theme', t);
    document.documentElement.setAttribute('data-theme-mode', lightThemes[t] ? 'light' : 'dark');
  }
} catch {}
