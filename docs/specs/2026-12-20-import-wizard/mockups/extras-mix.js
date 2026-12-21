// The Extras step with a choice in each cell: Now, As you go or Skip (owner, 2026-12-21).
// Shared by extras-mix-a.html to extras-mix-d.html. Each variant draws only its grid; this file draws the
// page around it, the side panel for the focused cell, the estimate card and the footer.
window.M = (function () {
  const { ic, shell, cx, dur, illus, COMPONENTS, combine } = W;
  const { sel } = X;
  const { detail } = D;

  const KINDS = [{ k: 'tests', t: 'Tests', i: 'test-tube-diagonal' }, { k: 'ui', t: 'User interface', i: 'palette' }];
  const V = {
    now: { t: 'Now', i: 'download' },
    go: { t: 'As you go', i: 'refresh-cw' },
    skip: { t: 'Skip', i: 'x' },
  };
  const ORDER = ['now', 'go', 'skip'];
  // Import as you go, per extra: what happens and what it costs the first task that touches a part.
  const GO = {
    tests: { cost: '2–6 min', per: 'per suite, the first time', when: 'When an agent runs or asks for a test, Studio maps it to the files it covers and adds it to the workflows, in the pull request of that work.' },
    ui: { cost: '3–6 min', per: 'per screen, the first time', when: 'When an agent changes a screen or a component, Studio records it before the change, so the review compares against the screen as it was.' },
  };

  // The owner's example of 2026-12-21: tests now for Frontend and API server, not for UI kit and SDK;
  // the UI kit's interface now; the Frontend's interface as you go.
  const val = { 'web:tests': 'now', 'api:tests': 'now', 'ui:tests': 'skip', 'sdk:tests': 'skip', 'ui:ui': 'now', 'web:ui': 'go' };

  const comp = (id) => COMPONENTS.find(c => c.id === id);
  const kind = (k) => KINDS.find(x => x.k === k);
  const cells = () => COMPONENTS.flatMap(c => KINDS.filter(x => c[x.k]).map(x => ({ c, k: x.k, key: c.id + ':' + x.k, o: c[x.k] })));
  const rowKeys = (id) => cells().filter(x => x.c.id === id).map(x => x.key);
  const colKeys = (k) => cells().filter(x => x.k === k).map(x => x.key);
  const allKeys = () => cells().map(x => x.key);
  const groupValue = (keys) => { const vs = new Set(keys.map(k => val[k])); return vs.size === 1 ? [...vs][0] : 'mixed'; };
  const count = (v) => allKeys().filter(k => val[k] === v).length;

  // A value as a small labelled chip. The colour never stands alone: icon and word go with it.
  const chip = (v, n) => `<span class="vchip v-${v}">${ic(V[v].i, 12)}${V[v].t}${n !== undefined ? `<b class="num">${n}</b>` : ''}</span>`;
  const est = (o, v) => `<span class="m-est ${v === 'now' ? '' : 'off'}">${ic('timer', 12)}<b>${dur(o.t)}</b></span>`;
  const na = (c) => `<span class="na">${ic('minus', 13)}${c.noui}</span>`;

  let focus = ['web', 'ui'];
  let drawGrid = () => '';
  let onRefresh = () => {};

  function set(keys, v) { keys.forEach(k => { val[k] = v; }); update(); }

  function syncSel() { Object.keys(sel).forEach(k => delete sel[k]); allKeys().forEach(k => { if (val[k] === 'now') sel[k] = true; }); }

  // The side panel for one cell: the three choices first, then what extras.js and detail.js say about it.
  function panel() {
    const [id, k] = focus, c = comp(id), key = focus.join(':'), o = c[k], v = val[key];
    expl.innerHTML = detail(c, k, v === 'now', null);
    if (!o) return;
    const d = expl.querySelector('.d');
    d.querySelector(':scope > .d-btn')?.remove();
    const tags = d.querySelector(':scope > .row');
    const line = { now: `${dur(o.t)} elapsed, in this import`, go: `${GO[k].cost} ${GO[k].per}`, skip: `Not imported. <span class="mono">/import</span> adds it later.` };
    tags.outerHTML = `<div class="ch" role="radiogroup" aria-label="${c.t} ${kind(k).t.toLowerCase()}">${ORDER.map(x => `
      <button class="ch-opt v-${x} ${v === x ? 'on' : ''}" role="radio" aria-checked="${v === x}" data-pv="${x}">
        <span class="ch-dot"></span>${ic(V[x].i, 14)}<b>${V[x].t}</b><span class="muted">${line[x]}</span></button>`).join('')}
      ${c.shared ? `<span class="row"><span class="tag info">${ic('layers', 11)}Shared by the ${c.shared}</span></span>` : ''}</div>
      ${v === 'go' ? `<section class="d-sec"><h4>${ic('refresh-cw', 13)}As you go</h4><p>${GO[k].when}</p></section>` : ''}`;
    d.querySelectorAll('[data-pv]').forEach(b => b.onclick = () => set([key], b.dataset.pv));
  }

  function summary() {
    syncSel();
    const r = combine(sel);
    const list = (v) => cells().filter(x => val[x.key] === v);
    const go = list('go'), skip = list('skip');
    const lines = (xs, right) => xs.map(x => `<span class="row"><span class="truncate">${kind(x.k).t} · ${x.c.t}</span><span class="muted num" style="margin-left:auto">${right(x)}</span></span>`).join('');
    return (r ? X.summary() : `<div class="col" style="gap:8px"><div class="sec-head">Estimate</div><div class="muted">Nothing is imported now. Work can start now.</div></div>`) +
      `<div class="sum-more">
        ${go.length ? `<div class="col" style="gap:4px"><span class="sum-h">${ic('refresh-cw', 12)}As you go</span>${lines(go, x => `${GO[x.k].cost} ${GO[x.k].per}`)}</div>` : ''}
        ${skip.length ? `<div class="col" style="gap:4px"><span class="sum-h">${ic('x', 12)}Skipped</span>${lines(skip, () => '')}</div>` : ''}
      </div>`;
  }

  function footer() {
    const r = combine(sel), n = count('now'), g = count('go'), s = count('skip');
    const label = n ? `Import ${n} now and start work` : g ? 'Start work and import as you go' : 'Start work without extras';
    act.innerHTML = `<div class="tot">${chip('now', n)}${r ? `${cx(r.score)}<span>${ic('timer', 12)} <b>${dur(r.t)}</b></span>` : '<span>Nothing up front</span>'}</div>
      <div class="tot">${chip('go', g)}${chip('skip', s)}</div>
      <button class="btn primary lg">${label}</button>
      <div class="foot-row"><button class="btn ghost sm" id="skipall">Skip all extras</button></div>`;
    skipall.onclick = () => set(allKeys(), 'skip');
  }

  // Redraw. grid: false keeps the grid's elements, for a variant that updates them in place.
  function update({ grid = true } = {}) {
    if (grid) mgrid.innerHTML = drawGrid();
    markFocus();
    const cn = document.getElementById('counts'); if (cn) cn.innerHTML = ORDER.map(v => chip(v, count(v))).join('');
    sum.innerHTML = summary();
    footer();
    panel();
    onRefresh();
  }

  function markFocus() { mgrid.querySelectorAll('[data-k]').forEach(el => el.classList.toggle('focus', el.dataset.k === focus.join(':'))); }
  function setFocus(key) { if (key === focus.join(':')) return; focus = key.split(':'); markFocus(); panel(); }

  const css = `
    .body.mx { grid-template-columns: minmax(0, 1fr) 360px; }
    .wrap { padding: 20px 24px 28px; display: grid; gap: 18px; align-content: start; }
    .done { display: flex; align-items: center; gap: 14px; padding: 14px 16px; }
    .done .big { width: 36px; height: 36px; border-radius: 50%; background: var(--color-success-soft); color: var(--color-success); display: grid; place-items: center; flex: none; }
    .done .have { display: flex; gap: 14px; flex-wrap: wrap; font-size: var(--text-sm); color: var(--color-muted); }
    .done .have span { display: inline-flex; gap: 5px; align-items: center; } .done .have .icon { color: var(--color-success); }
    .im-head { display: flex; align-items: center; gap: 14px; flex-wrap: wrap; }
    .im-head .counts { display: inline-flex; gap: 6px; margin-left: auto; }
    .panel .scroll { flex: 1; padding: 16px 18px; }
    .side-foot2 { padding: 12px 16px 14px; display: grid; gap: 8px; border-top: 1px solid var(--color-line); background: var(--color-surface); }
    .tot { display: flex; gap: 12px; align-items: center; font-size: var(--text-sm); color: var(--color-muted); flex-wrap: wrap; }
    .tot b { color: var(--color-text); font-weight: var(--weight-medium); }
    .sumcard { padding: 14px 16px; max-width: 560px; display: grid; gap: 12px; }
    .sum-more { display: grid; gap: 10px; font-size: var(--text-sm); } .sum-more:empty { display: none; }
    .sum-h { display: inline-flex; align-items: center; gap: 5px; font-size: var(--text-xs); color: var(--color-faint); text-transform: uppercase; letter-spacing: .04em; }
    .foot-row { display: flex; align-items: center; } .foot-row .btn { margin-left: auto; }
    .seg { display: inline-flex; padding: 3px; gap: 2px; border-radius: var(--radius-md); background: var(--color-raised); }
    .seg button { display: inline-flex; align-items: center; gap: 6px; height: 28px; padding: 0 12px; border-radius: var(--radius-sm); color: var(--color-muted); font-weight: var(--weight-medium); }
    .seg button.on { background: var(--color-surface); color: var(--color-text); box-shadow: 0 0 0 1px var(--color-line-strong); }

    /* the three values: Now is the primary colour, As you go is blue, Skip is faint and dashed */
    .v-now { --v: var(--color-primary); --v-soft: var(--color-primary-soft); --v-line: var(--color-primary); }
    .v-go { --v: var(--color-info); --v-soft: var(--color-info-soft); --v-line: var(--color-info); }
    .v-skip { --v: var(--color-muted); --v-soft: transparent; --v-line: var(--color-line-strong); }
    .vchip { display: inline-flex; align-items: center; gap: 5px; height: 22px; padding: 0 8px; border-radius: var(--radius-pill); background: var(--v-soft); color: var(--v); font-size: var(--text-sm); font-weight: var(--weight-medium); white-space: nowrap; border: 1px solid transparent; }
    .vchip.v-skip { border: 1px dashed var(--color-line-strong); }
    .vchip b { font-weight: var(--weight-strong); }
    .m-est { display: inline-flex; align-items: center; gap: 4px; font-size: var(--text-sm); color: var(--color-muted); white-space: nowrap; }
    .m-est b { color: var(--color-text); font-weight: var(--weight-medium); }
    .m-est.off, .m-est.off b { color: var(--color-faint); font-weight: var(--weight-body); }
    .na { font-size: var(--text-sm); color: var(--color-faint); display: inline-flex; align-items: center; gap: 6px; }

    /* the choice in the side panel */
    .ch { display: grid; gap: 4px; }
    .ch-opt { display: grid; grid-template-columns: 14px 14px auto minmax(0, 1fr); gap: 8px; align-items: center; text-align: left; padding: 7px 10px; border: 1px solid var(--color-line); border-radius: var(--radius-sm); font-size: var(--text-sm); }
    .ch-opt .icon { color: var(--v); } .ch-opt b { font-weight: var(--weight-medium); }
    .ch-opt .muted { font-size: var(--text-xs); }
    .ch-opt:hover { background: var(--color-raised); }
    .ch-opt.on { border-color: var(--v-line); background: color-mix(in srgb, var(--v-soft) 70%, transparent); }
    .ch-dot { width: 14px; height: 14px; border-radius: 50%; border: 1px solid var(--color-line-strong); }
    .ch-opt.on .ch-dot { border: 4px solid var(--v); }
    .ch .row { margin-top: 4px; }
    /* the shell's row of views is wider than 1280 px with the stepper; tighten it below 1400 px */
    @media (max-width: 1400px) { .tabrow .tab { padding: 0 6px; } .tab-start { margin-right: 4px; } .steps { gap: 2px; } .step-sep { width: 6px; } .step { padding: 0 6px 0 3px; } }`;

  // Draw the page. head: what sits beside "Import more"; grid: the variant's grid; refresh: after each update.
  function mount({ head = '', counts = true, grid, refresh, css: own = '' }) {
    drawGrid = grid; onRefresh = refresh || onRefresh;
    document.head.insertAdjacentHTML('beforeend', `<style>${css}${own}</style>`);
    root.innerHTML = shell({
      steps: 2, state: 'Choosing extras', end: illus,
      body: `<div class="body mx">
        <section class="scroll"><div class="wrap">
          <div class="card done"><span class="big">${ic('check', 20)}</span>
            <div class="col" style="gap:4px"><b class="h2">Basic import complete. You can start work now.</b>
              <div class="have"><span>${ic('circle-check', 13)}Architecture map</span><span>${ic('circle-check', 13)}Repository guide</span><span>${ic('circle-check', 13)}Workspace on Buildserver</span><span>${ic('circle-check', 13)}Website and SDK library</span></div></div></div>
          <div class="im-head"><div class="h2">Import more</div>${head}${counts ? '<span class="counts" id="counts"></span>' : ''}</div>
          <div id="mgrid"></div>
          <div class="card sumcard" id="sum"></div>
        </div></section>
        <aside class="panel"><div class="scroll" id="expl"></div><div class="side-foot2" id="act"></div></aside>
      </div>`,
    });
    mgrid.addEventListener('mouseover', (e) => { const el = e.target.closest('[data-k]'); if (el && mgrid.contains(el)) setFocus(el.dataset.k); });
    update();
  }

  return { KINDS, V, ORDER, GO, val, comp, kind, cells, rowKeys, colKeys, allKeys, groupValue, count, chip, est, na, set, update, mount, setFocus, get focus() { return focus; } };
})();
