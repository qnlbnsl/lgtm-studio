// Shared parts of the import wizard mockups: icons, the app shell, the sample monorepo, its map and the estimates.
// Every figure here is illustrative.
window.W = (function () {
  const ic = (name, size = 16, cls = '') => `<svg class="icon ${cls}" width="${size}" height="${size}" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">${(window.ICONS || {})[name] || ''}</svg>`;

  // ---- the app shell, as the website draws a project: the repository tree, the row of views,
  // the conversation with the Repository agent on the left and the view on the right ----
  // tree: the state word beside the Import project, and the agents under it.
  const shell = ({ steps, end = '', body, talk = '', state = 'Discovering', agents = [], leadState = '', repoState = '', agentPage = false }) => `
  <div class="shell">
    <nav class="side">
      <div class="brand"><span class="mark">LG</span>LGTM Studio<span class="side-ico">${ic('panel-left', 15)}</span></div>
      <div class="nav-item">${ic('house', 15)}Home<span class="count tag">3</span></div>
      <div class="nav-item">${ic('search', 15)}Find project or agent<kbd>Ctrl K</kbd></div>
      <div class="nav-item">${ic('square-terminal', 15)}Terminal<kbd>Ctrl \`</kbd></div>
      <div class="nav-head">Repositories<span class="nav-acts">${ic('filter', 13)}${ic('plus', 13)}</span></div>
      <div class="tree-row repo"><span class="twist">${ic('chevron-down', 13)}</span>${ic('folder-git-2', 14)}<span class="label">orbit-notes</span></div>
      <div class="tree-children">
        <div class="tree-row agent l1 ${agentPage ? 'on' : ''}"><span class="twist none"></span>${ic('bot', 14)}<span class="label">Repository agent</span><span class="state ${/notice/i.test(repoState) ? 'warn' : ''}">${repoState}</span></div>
        <div class="tree-row project l1 ${agentPage ? '' : 'on'}"><span class="twist">${ic(agentPage ? 'chevron-right' : 'chevron-down', 13)}</span>${ic('layers', 14)}<span class="label">Import</span><span class="state ${/answer|date/i.test(state) ? 'warn' : ''}">${state}</span></div>
        ${agentPage ? '' : `<div class="tree-children l2"><div class="tree-row agent l2"><span class="twist none"></span>${ic('crown', 14)}<span class="label">Import lead</span><span class="state ${/question/i.test(leadState) ? 'warn' : ''}">${leadState}</span></div>${agents.map(([n, i, st, w]) => `<div class="tree-row agent l2"><span class="twist none"></span>${ic(i, 14)}<span class="label">${n}</span><span class="state ${w ? 'warn' : ''}">${st}</span></div>`).join('')}</div>`}
      </div>
      <div class="tree-row repo"><span class="twist">${ic('chevron-right', 13)}</span>${ic('folder-git-2', 14)}<span class="label">docs-site</span><span class="state">1</span></div>
      <div class="tree-row repo"><span class="twist">${ic('chevron-right', 13)}</span>${ic('folder-git-2', 14)}<span class="label">billing-service</span></div>
      <div class="side-foot">
        <div class="nav-item">${ic('gauge', 15)}Usage</div>
        <span class="row">${ic('wifi', 13)}Connected to studio.example.com</span>
      </div>
    </nav>
    <main class="main">
      <header class="topbar">
        <div class="crumbs"><span class="repo">orbit-notes</span><span class="sep">${ic('chevron-right', 13)}</span><b>${agentPage ? 'Repository agent' : 'Import'}</b></div>
        <div class="end">${end}<span class="bell">${ic('bell', 16)}</span><span class="live"><i></i>Live</span></div>
      </header>
      ${agentPage ? '' : `<div class="tabrow">
        <button class="tab-start ${talk ? 'on' : ''}">${ic('message-square', 14)}Import lead</button>
        <span class="tab on">${ic('layers', 14)}Import center</span><span class="tab">Board</span>
        <span class="tab">Map</span>
        <span class="tab">Questions<span class="tag">4</span></span>
        <span class="tab">Files</span><span class="tab">Git</span><span class="tab">Settings</span>
        <div class="tab-end">${steps !== undefined ? stepper(steps) : ''}</div>
      </div>`}
      ${talk ? `<div class="pj"><section class="talk">${talk}</section><div class="pane">${body}</div></div>` : body}
    </main>
  </div>`;

  // The conversation with the Repository agent, drawn as the website draws a thread.
  // rows: ['day', text] | ['me', text, time] | ['agent', html, time] | ['html', html]
  const thread = (rows, composer, who = 'Import lead') => `<div class="thread"><div class="thread-col">${rows.map(r =>
    r[0] === 'day' ? `<div class="day">${r[1]}</div>` :
    r[0] === 'me' ? `<div class="me"><div class="bubble">${r[1]}</div><time>${r[2]}</time></div>` :
    r[0] === 'agent' ? `<div class="said"><div class="who">${ic(who === 'Import lead' ? 'crown' : 'bot', 14)}<b>${who}</b><time>${r[2]}</time></div><div class="prose">${r[1]}</div></div>` :
    r[1]).join('')}</div></div>
    <div class="composer-box">${composer || ''}<div class="composer"><span>Message the ${who.toLowerCase()}…</span>
      <div class="composer-bar">${ic('at-sign', 14)}${ic('paperclip', 14)}<span>Claude Code ${ic('chevron-down', 11)}</span><span>Opus 5.5 ${ic('chevron-down', 11)}</span><span style="margin-left:auto" class="send">${ic('arrow-up', 14)}</span></div></div></div>`;

  const STEPS = ['Discover', 'Products', 'Extras', 'Import'];
  const stepper = (at) => `<div class="steps">${STEPS.map((s, i) =>
    `${i ? '<span class="step-sep"></span>' : ''}<span class="step ${i < at ? 'done' : i === at ? 'on' : ''}"><span class="dot">${i < at ? ic('check', 11) : i + 1}</span>${s}</span>`).join('')}</div>`;

  const illus = `<span class="illus" title="The figures on this page are illustrative">${ic('info', 12)}Illustrative figures</span>`;

  // ---- the sample monorepo: a website, an iOS app, an API server and a published library ----
  // Each node: id, title, path, icon, kind, x, y, frame, product ids it belongs to, state.
  const NODES = [
    { id: 'web', t: 'Website', p: 'apps/web', i: 'monitor', k: 'Entry point', tags: ['Vite', 'Preact'], x: 40, y: 64, prod: ['web'] },
    { id: 'ios', t: 'iOS app', p: 'apps/ios', i: 'smartphone', k: 'Entry point', tags: ['SwiftUI'], x: 40, y: 250, prod: ['ios'] },
    { id: 'ui', t: 'UI kit', p: 'packages/ui', i: 'component', k: 'Shared', tags: ['46 components'], x: 300, y: 64, prod: ['web'] },
    { id: 'sdk', t: 'SDK', p: 'packages/sdk', i: 'package', k: 'Library', tags: ['@orbit/sdk', 'published'], x: 300, y: 196, prod: ['web', 'sdk'] },
    { id: 'legacy', t: 'legacy-admin', p: 'packages/legacy-admin', i: 'archive', k: 'Unused?', tags: [], x: 300, y: 330, prod: [], unsure: true },
    { id: 'api', t: 'API server', p: 'services/api', i: 'server', k: 'Entry point', tags: ['Go', 'OpenAPI'], x: 560, y: 120, prod: ['web', 'ios', 'sdk'] },
    { id: 'worker', t: 'Worker', p: 'services/worker', i: 'cpu', k: 'Entry point', tags: ['Go'], x: 560, y: 270, prod: ['web', 'ios'] },
    { id: 'pg', t: 'PostgreSQL', p: 'compose.yaml', i: 'database', k: 'Data store', tags: ['16'], x: 820, y: 120, prod: ['web', 'ios', 'sdk'] },
    { id: 'redis', t: 'Redis', p: 'env names only', i: 'database', k: 'Data store', tags: [], x: 820, y: 270, prod: ['web', 'ios'], unsure: true },
  ];
  const FRAMES = [
    { t: 'apps', x: 20, y: 30, w: 216, h: 360 },
    { t: 'packages', x: 280, y: 30, w: 216, h: 400 },
    { t: 'services', x: 540, y: 86, w: 216, h: 290 },
    { t: 'infrastructure', x: 800, y: 86, w: 216, h: 290 },
  ];
  // observed: seen in the source. inferred: guessed from configuration or names.
  const EDGES = [
    ['web', 'ui', 'observed'], ['web', 'sdk', 'observed'], ['sdk', 'api', 'observed'], ['ios', 'api', 'inferred'],
    ['api', 'pg', 'observed'], ['worker', 'pg', 'observed'], ['worker', 'redis', 'inferred'], ['api', 'worker', 'inferred'],
  ];
  const NODE_W = 176, NODE_H = 78;

  const tagFor = (n) => n.unsure ? `<span class="tag outline">${ic('circle-help', 11)}${n.k}</span>` :
    `<span class="tag ${n.k === 'Entry point' ? 'accent' : n.k === 'Shared' || n.k === 'Library' ? 'info' : ''}">${n.k}</span>`;

  // Draw the map. state(n) returns extra classes for a node; edgeState(a, b) for an edge.
  function drawMap(el, { state = () => '', edgeState = () => '', legend = true, pad = 16 } = {}) {
    const world = document.createElement('div');
    world.className = 'map-world';
    world.style.width = '1040px'; world.style.height = '450px';
    const pos = Object.fromEntries(NODES.map(n => [n.id, n]));
    const path = (a, b) => {
      const A = pos[a], B = pos[b];
      let x1, y1, x2, y2;
      if (Math.abs(A.x - B.x) < 20) { x1 = A.x + NODE_W / 2; y1 = A.y + NODE_H; x2 = B.x + NODE_W / 2; y2 = B.y; return `M${x1},${y1} C${x1},${y1 + 30} ${x2},${y2 - 30} ${x2},${y2}`; }
      const fw = B.x > A.x;
      x1 = fw ? A.x + NODE_W : A.x; y1 = A.y + NODE_H / 2; x2 = fw ? B.x : B.x + NODE_W; y2 = B.y + NODE_H / 2;
      const mx = (x1 + x2) / 2;
      return `M${x1},${y1} C${mx},${y1} ${mx},${y2} ${x2},${y2}`;
    };
    world.innerHTML = FRAMES.map(f => `<div class="frame" style="left:${f.x}px;top:${f.y}px;width:${f.w}px;height:${f.h}px"><span class="frame-title">${ic('folder', 12)}${f.t}</span></div>`).join('') +
      `<svg class="lines" width="1040" height="450"><defs><marker id="ah" viewBox="0 0 8 8" refX="7" refY="4" markerWidth="7" markerHeight="7" orient="auto"><path d="M0,0 L8,4 L0,8 z" fill="var(--color-line-strong)"/></marker></defs>` +
      EDGES.map(([a, b, k]) => `<path data-e="${a}-${b}" class="edge ${k} ${edgeState(a, b)}" d="${path(a, b)}" marker-end="url(#ah)"/>`).join('') + `</svg>` +
      NODES.map(n => `<div data-n="${n.id}" class="node ${n.unsure ? 'unsure' : ''} ${state(n)}" style="left:${n.x}px;top:${n.y}px">
        <div class="t">${ic(n.i, 14)}<span class="truncate">${n.t}</span></div>
        <div class="p truncate">${n.p}</div>
        <div class="m">${tagFor(n)}${n.tags.map(t => `<span class="tag">${t}</span>`).join('')}</div></div>`).join('');
    el.appendChild(world);
    if (legend) el.insertAdjacentHTML('beforeend', `<div class="legend">
      <span><svg width="26" height="6"><line x1="0" y1="3" x2="26" y2="3" stroke="var(--color-line-strong)" stroke-width="1.5"/></svg> Seen in the code</span>
      <span><svg width="26" height="6"><line x1="0" y1="3" x2="26" y2="3" stroke="var(--color-line-strong)" stroke-width="1.5" stroke-dasharray="5 4"/></svg> Inferred</span>
      <span class="row" style="gap:4px"><span style="width:14px;height:10px;border:1px dashed var(--color-line-strong);border-radius:3px"></span> Uncertain</span></div>`);
    const fit = () => {
      const r = el.getBoundingClientRect();
      const k = Math.min((r.width - pad * 2) / 1040, (r.height - pad * 2 - (legend ? 40 : 0)) / 450, 1.15);
      world.style.transform = `translate(${Math.max(pad, (r.width - 1040 * k) / 2)}px, ${Math.max(pad, (r.height - (legend ? 40 : 0) - 450 * k) / 2)}px) scale(${k})`;
    };
    fit(); addEventListener('resize', fit);
    return world;
  }

  // ---- products ----
  const PRODUCTS = [
    { id: 'web', t: 'Website', i: 'monitor', parts: [['Frontend', 'apps/web'], ['API server', 'services/api'], ['Worker', 'services/worker'], ['UI kit', 'packages/ui'], ['SDK', 'packages/sdk']] },
    { id: 'ios', t: 'iOS app', i: 'smartphone', parts: [['App', 'apps/ios'], ['API server', 'services/api'], ['Worker', 'services/worker']] },
    { id: 'sdk', t: 'SDK library', i: 'package', parts: [['Library', 'packages/sdk'], ['API server', 'services/api']] },
  ];

  // ---- the extras each component offers. score 1..5, time in minutes, share of the weekly Claude allowance in percent ----
  const SCALE = ['', 'Trivial', 'Small', 'Moderate', 'Large', 'Very large'];
  const COMPONENTS = [
    { id: 'web', t: 'Frontend', p: 'apps/web', i: 'monitor', found: '38 screens · 214 unit tests · 18 browser specs',
      tests: { s: 2, t: [25, 40], u: [3, 5], what: '214 unit tests and 18 browser specs', conf: 'high' },
      ui: { s: 4, t: [120, 180], u: [12, 18], what: '38 screens, about 4 states each', conf: 'low', why: '6 screens sit behind sign-in and were not reached yet' } },
    { id: 'api', t: 'API server', p: 'services/api', i: 'server', found: '162 tests · needs PostgreSQL',
      tests: { s: 3, t: [40, 70], u: [4, 7], what: '162 Go tests that need a PostgreSQL database', conf: 'medium', why: 'tests need a disposable database' },
      ui: null, noui: 'No screens' },
    { id: 'ui', t: 'UI kit', p: 'packages/ui', i: 'component', shared: 'Website', found: '46 components · 61 tests',
      tests: { s: 1, t: [10, 20], u: [1, 2], what: '61 component tests', conf: 'high' },
      ui: { s: 2, t: [30, 50], u: [3, 5], what: '46 components', conf: 'medium' } },
    { id: 'sdk', t: 'SDK', p: 'packages/sdk', i: 'package', shared: 'Website and SDK library', found: 'Library · 88 tests',
      tests: { s: 1, t: [10, 20], u: [1, 2], what: '88 tests', conf: 'high' },
      ui: null, noui: 'A library without screens' },
  ];

  const cx = (s) => `<span class="cx" title="Complexity ${s} of 5"><span class="seg">${[1, 2, 3, 4, 5].map(i => `<i class="${i <= s ? 'on' : ''}"></i>`).join('')}</span><b class="num">${s}</b><span class="muted">${SCALE[s]}</span></span>`;
  const dur = ([a, b]) => { const h = m => String(Math.round(m / 6) / 10).replace(/\.0$/, ''); return b <= 90 ? `${a}–${b} min` : `${h(a)}–${h(b)} h`; };
  const pct = ([a, b]) => a === b ? `${a}%` : `${a}–${b}%`;

  // Combine the selected extras. Agents run side by side, so the elapsed time is the longest piece plus a share of the rest.
  // Screens reuse the UI kit's components, so recording both counts the components once.
  function combine(sel) {
    const items = [];
    COMPONENTS.forEach(c => ['tests', 'ui'].forEach(k => { if (c[k] && sel[c.id + ':' + k]) items.push({ c, k, o: c[k] }); }));
    if (!items.length) return null;
    const lows = items.map(x => x.o.t[0]), highs = items.map(x => x.o.t[1]);
    const par = (xs) => { const m = Math.max(...xs); return Math.round((m + 0.3 * (xs.reduce((a, b) => a + b, 0) - m)) / 5) * 5; };
    let u = [items.reduce((a, x) => a + x.o.u[0], 0), items.reduce((a, x) => a + x.o.u[1], 0)];
    const shared = sel['web:ui'] && sel['ui:ui'];
    if (shared) u = [u[0] - 2, u[1] - 3];
    const score = Math.min(5, Math.max(...items.map(x => x.o.s)) + (items.length > 3 ? 1 : 0));
    const low = items.filter(x => x.o.conf !== 'high');
    return { items, t: [par(lows), par(highs)], u, score, shared, agents: Math.min(items.length, 4), low };
  }

  return { ic, shell, thread, stepper, illus, NODES, EDGES, PRODUCTS, COMPONENTS, SCALE, drawMap, cx, dur, pct, combine };
})();
