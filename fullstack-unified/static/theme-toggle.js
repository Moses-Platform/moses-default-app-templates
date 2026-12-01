// Vanilla dark/light toggle (no framework). External file: script-src 'self'.
(function () {
  var btn = document.getElementById('theme-toggle');
  if (!btn) return;
  function sync() {
    btn.textContent = (document.documentElement.getAttribute('data-theme') === 'light') ? '☾' : '☀';
  }
  sync();
  btn.addEventListener('click', function () {
    var next = (document.documentElement.getAttribute('data-theme') === 'light') ? 'dark' : 'light';
    document.documentElement.setAttribute('data-theme', next);
    try { localStorage.setItem('moses-theme', next); } catch (e) {}
    sync();
  });
})();
