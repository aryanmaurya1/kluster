try {
  const t = localStorage.getItem('kluster-theme');
  if (t === 'light' || t === 'dark') {
    document.documentElement.setAttribute('data-theme', t);
  }
} catch {}
