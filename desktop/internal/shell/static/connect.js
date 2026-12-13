const f = document.getElementById('f'), err = document.getElementById('error'), go = document.getElementById('go');
fetch('/desktop/api/status').then(r => r.json()).then(s => { if (s.server) f.server.value = s.server; }).catch(() => {});
f.addEventListener('submit', async (e) => {
  e.preventDefault();
  err.textContent = ''; go.disabled = true;
  const body = JSON.stringify({ server: f.server.value, token: f.token.value });
  f.token.value = '';
  try {
    const r = await fetch('/desktop/api/connect', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body });
    const s = await r.json();
    if (!r.ok) throw new Error(s.error || r.statusText);
    location.href = '/console/';
  } catch (e) { err.textContent = e.message; } finally { go.disabled = false; }
});
