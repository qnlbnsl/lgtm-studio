// The parts the three "Extras" variations share: the selection, the explanation of each capability and the combined estimate.
window.X = (function () {
  const { ic, COMPONENTS, cx, dur, pct, combine } = W;
  const sel = {};
  const fromHash = /sel=([^&]+)/.exec(location.hash);
  (fromHash ? fromHash[1].split(',') : []).forEach(k => sel[k] = true);

  const CAP = {
    tests: { t: 'Tests', i: 'test-tube-diagonal',
      creates: 'Test workflows for each component, and an index of which tests cover which files.',
      during: 'Studio runs the relevant checks as agents change covered files, so a regression shows before review.',
      upkeep: 'Each change waits for its checks. The index is refreshed as coverage changes.',
      later: 'Agents still run any test you ask for. <span class="mono">/import</span> adds the index and workflows later.' },
    ui: { t: 'User interface', i: 'palette',
      creates: 'The design file in OpenPencil: components, every selected screen and state, and the flows between them.',
      during: 'Agents compare new work with that baseline and flag differences nobody asked for.',
      upkeep: 'Interactive previews take longer to prepare and are refreshed after an intended design change.',
      later: 'Screens can be imported one area at a time, such as only sign-in and what it depends on.' },
  };

  const explain = (k, c) => {
    const x = CAP[k];
    const o = c && c[k];
    return `<div class="col" style="gap:10px">
      <div class="row">${ic(x.i, 16)}<b class="h2">${x.t}${c ? ` · ${c.t}` : ''}</b></div>
      ${o ? `<div class="muted" style="font-size:var(--text-sm)">Found: ${o.what}</div>` : ''}
      <dl class="explain">
        <dt>${ic('plus', 13)}Creates</dt><dd>${x.creates}</dd>
        <dt>${ic('shield-check', 13)}While you work</dt><dd>${x.during}</dd>
        <dt>${ic('wrench', 13)}Upkeep</dt><dd>${x.upkeep}</dd>
        <dt>${ic('clock', 13)}If you wait</dt><dd>${x.later}</dd>
      </dl></div>`;
  };

  // Estimates show time only (owner, 2026-12-20). Nothing about tokens or the weekly allowance.
  const allowance = () => '';

  const summary = () => {
    const r = combine(sel);
    if (!r) return `<div class="col" style="gap:8px"><div class="sec-head">Estimate</div>
      <div class="muted">No extras selected. Work can start now.</div>${allowance(null)}</div>`;
    return `<div class="col" style="gap:10px">
      <div class="sec-head">Estimate for ${r.items.length} extra${r.items.length > 1 ? 's' : ''}</div>
      <dl class="kv big">
        <dt>Complexity</dt><dd>${cx(r.score)}</dd>
        <dt>Time</dt><dd class="num"><b>${dur(r.t)}</b> <span class="muted">· ${r.agents} agent${r.agents > 1 ? 's' : ''} side by side</span></dd>
      </dl>
      <div class="col" style="gap:4px;font-size:var(--text-sm)">
        <span class="faint" style="font-size:var(--text-xs)">WHAT DRIVES IT</span>
        ${r.items.slice().sort((a, b) => b.o.t[1] - a.o.t[1]).slice(0, 3).map(x => `<span class="row"><span class="truncate">${CAP[x.k].t} · ${x.c.t}</span><span class="muted num" style="margin-left:auto">${dur(x.o.t)}</span></span>`).join('')}
        ${r.shared ? `<span class="row muted">${ic('layers', 13)}Screens reuse UI kit components, counted once</span>` : ''}
      </div>
      ${r.low.length ? `<div class="col" style="gap:4px;font-size:var(--text-sm)"><span class="faint" style="font-size:var(--text-xs)">LOW CONFIDENCE</span>
        ${r.low.slice(0, 2).map(x => `<span class="row" style="align-items:flex-start">${ic('circle-help', 13)}<span>${x.c.t} ${CAP[x.k].t.toLowerCase()}: ${x.o.why || 'few measured imports of this kind'}</span></span>`).join('')}${r.low.length > 2 ? `<span class="muted">and ${r.low.length - 2} more</span>` : ''}</div>` : ''}
    </div>`;
  };

  const css = `
    .explain { display: grid; gap: 8px; font-size: var(--text-sm); }
    .explain dt { display: flex; align-items: center; gap: 6px; font-weight: var(--weight-medium); color: var(--color-muted); font-size: var(--text-xs); text-transform: uppercase; letter-spacing: .04em; }
    .explain dd { margin: -4px 0 2px 19px; line-height: 1.5; }
    .kv.big { font-size: var(--text-md); }
    .kv.big dd { text-align: left; }
    .na { font-size: var(--text-sm); color: var(--color-faint); display: inline-flex; align-items: center; gap: 6px; }`;
  document.head.insertAdjacentHTML('beforeend', `<style>${css}</style>`);

  return { sel, CAP, explain, summary, allowance, COMPONENTS };
})();
