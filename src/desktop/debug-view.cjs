// This sandboxed preload renders only screened records in its own local window.
const { ipcRenderer } = require('electron');
window.addEventListener('DOMContentLoaded', () => {
  const byId = id => document.getElementById(id);
  const list = document.querySelector('main');
  const search = byId('search'), source = byId('source'), level = byId('level'), pause = byId('pause');
  let rows = [], revision = -1, paused = false, busy = false, clearing = false;
  function render(reset = false) {
    const follow = reset || list.scrollHeight - list.scrollTop - list.clientHeight < 30;
    const term = search.value.trim().toLowerCase();
    const matches = rows.filter(row => (!level.value || level.value === row.level) &&
      (!source.value || source.value === row.source) && row.message.toLowerCase().includes(term));
    const fragment = document.createDocumentFragment();
    function add(parent, tag, text) {
      const node = document.createElement(tag);
      node.textContent = text;
      parent.append(node);
      return node;
    }
    for (const row of matches) {
      const line = document.createElement('article');
      line.dataset.level = row.level;
      add(line, 'time', new Date(row.time).toISOString().slice(11, 23)).title = row.time;
      add(line, 'span', row.source === 'renderer' ? 'website' : row.source);
      add(line, 'strong', row.level);
      add(line, 'pre', row.message.trimEnd());
      fragment.append(line);
    }
    if (!matches.length) add(fragment, 'p', rows.length ? 'No matching entries. Try another filter.' : 'Waiting for new logs…');
    list.replaceChildren(fragment);
    byId('count').textContent = matches.length + ' of ' + rows.length + ' entries · UTC';
    if (follow) list.scrollTop = list.scrollHeight;
  }
  async function refresh() {
    if (busy || (paused && !clearing)) return;
    busy = true;
    try {
      const clear = clearing;
      clearing = false;
      const result = await ipcRenderer.invoke('studio:log-view', revision, clear);
      if (!result || (paused && !clear)) return;
      const lost = result.removed + result.missed;
      byId('state').textContent = [result.error || result.status, result.remote && result.address,
        lost && lost + ' omitted from view', result.drops && result.drops + ' dropped'].filter(Boolean).join(' · ');
      if (result.rows) { rows = result.rows; revision = result.revision; render(); }
    } catch { byId('state').textContent = 'Log viewer disconnected'; }
    finally { busy = false; }
  }
  for (const field of [search, source, level]) field.addEventListener('input', () => render(true));
  pause.onclick = () => {
    paused = !paused;
    pause.textContent = paused ? 'Resume' : 'Pause';
    pause.setAttribute('aria-pressed', String(paused));
    if (!paused) void refresh();
  };
  byId('clear').onclick = () => { clearing = true; void refresh(); };
  void refresh();
  setInterval(refresh, 500);
});
