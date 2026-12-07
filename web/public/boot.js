// Runs before the first paint, so the page never flashes in the wrong theme. A file of its own: the CSP allows no inline script.
(function () {
  var p = {};
  try { p = JSON.parse(localStorage.getItem('ccdr.prefs') || '{}') || {}; } catch (e) {}
  var dark = p.theme === 'dark' || (p.theme !== 'light' && matchMedia('(prefers-color-scheme: dark)').matches);
  var root = document.documentElement;
  root.classList.toggle('dark', dark);
  var c = document.querySelector('meta[name=theme-color]'); if (c) c.content = dark ? '#000000' : '#ffffff';
  root.classList.add(matchMedia('(min-width: 900px)').matches ? 'd' : 'm');
  if (!window.isSecureContext) return;   // without a secure context it cannot be installed, and a manifest only offers a broken install
  var l = document.createElement('link'); l.rel = 'manifest'; l.href = '/manifest.webmanifest'; document.head.appendChild(l);
})();
