// Applies the saved theme, density and motion preference before the first
// paint, so the console never flashes the wrong theme. Kept as a file (not
// inline) because the console's CSP allows scripts from 'self' only.
(function () {
  try {
    var p = JSON.parse(localStorage.getItem('goflow.console.prefs') || '{}');
    var root = document.documentElement;
    var theme = p.theme || 'system';
    var dark = theme === 'dark' || (theme === 'system' && window.matchMedia('(prefers-color-scheme: dark)').matches);
    root.classList.toggle('dark', dark);
    if (p.density === 'compact') root.setAttribute('data-density', 'compact');
    if (p.reduceMotion) root.setAttribute('data-reduce-motion', '');
  } catch (e) {
    /* storage unavailable: defaults apply */
  }
})();
