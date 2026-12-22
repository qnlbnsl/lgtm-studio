// What each extra does, written for that one piece: how Studio imports it, what changes in the repository,
// what it gives while you work, its upkeep and what happens if you wait. Every figure is illustrative.
window.D = (function () {
  const { ic, cx, dur, pct, COMPONENTS } = W;
  const m = (s) => `<span class="mono">${s}</span>`;
  const DETAIL = {
    'web:tests': {
      how: [`Builder 1 runs the 214 Vitest tests once on Workstation with coverage on.`,
            `It maps each test to the source files it covers.`,
            `It runs the 18 Playwright specs against a preview build and times each one.`,
            `It writes two workflows: unit tests for changed files, and browser specs before review.`],
      repo: `One pull request into ${m('dev')} adds the two workflows and the test index. No test or source file changes.`,
      gain: `When an agent edits ${m('checkout/retry.ts')}, the 9 tests that cover it run within a minute, instead of all 214 at review.`,
      upkeep: `Each change waits about 40 seconds for its checks. A pull request that adds or moves a test updates the index in the same pull request.`,
      later: `Agents still run ${m('pnpm test')} when asked, which runs all 214 tests in about 3 minutes. A regression shows at review instead of during the task.`,
      conf: `High. Measured on 31 imports that used Vitest.` },
    'web:ui': {
      how: [`Studio starts a preview of the website on Workstation with sample data.`,
            `A capture program copies each of the 38 screens and its states into the design file in OpenPencil, built from the UI kit's components.`,
            `An agent writes a short script per page that names the components and states. It links the screens into flows.`,
            `Four comparators check each component and screen against the browser. An agent decides only where they disagree.`,
            `6 screens sit behind sign-in. Studio asks you once for a test account.`],
      repo: `One pull request adds the design file and the preview settings. No source file changes.`,
      gain: `Design work starts in OpenPencil from the real screens. A mockup built from an approved design is compared with its frames automatically.`,
      upkeep: `A pull request that changes a screen on purpose updates its frames in place. Edits made in OpenPencil since the last import are kept.`,
      later: `Agents still build and change screens, with no design to start from or compare against. You can import one area later, such as only sign-in and what it depends on.`,
      conf: `Low. 6 screens sit behind sign-in and were not reached, so their states are guessed from the routes.` },
    'api:tests': {
      how: [`Studio starts a disposable PostgreSQL 16 on Workstation from ${m('compose.yaml')}.`,
            `Builder 1 runs the 162 Go tests once with coverage on and maps each test to the packages it covers.`,
            `It writes a workflow that starts a database, runs the tests of the changed packages and removes the database.`],
      repo: `One pull request adds the workflow and the test index. Your own databases are not touched.`,
      gain: `A change to ${m('services/api/billing')} runs its 23 tests against a fresh database before review.`,
      upkeep: `Each run starts a database, which adds about 20 seconds.`,
      later: `Agents can run ${m('go test')} when you ask. Each time, they ask you for a database first.`,
      conf: `Medium. The first run time depends on how quickly the database starts on Workstation.` },
    'ui:tests': {
      how: [`Builder 1 runs the 61 component tests once with coverage on.`,
            `It maps each test to the component it covers.`],
      repo: `The test index gains 61 entries in the same pull request as the Website tests, or in its own pull request.`,
      gain: `A change to ${m('Button.tsx')} runs its 4 tests, plus the website tests of every screen that uses it.`,
      upkeep: `Negligible. The tests take 6 seconds in total.`,
      later: `The website tests still cover the UI kit indirectly, through the screens.`,
      conf: `High. A small, fast suite.` },
    'ui:ui': {
      how: [`An agent lists the 46 components from the UI kit's source.`,
            `The capture program draws each one as an OpenPencil component, with a variant for each state it can force, such as hover, focus and disabled.`,
            `The comparators check each variant against the browser's render.`],
      repo: `The design file gains a component library. No source file changes.`,
      gain: `The screens in the design file are built from these components, so a change to a component shows on every screen that uses it.`,
      upkeep: `A pull request that changes a component on purpose updates the component in place.`,
      later: `Screens are still drawn, but their parts are plain frames instead of components.`,
      conf: `Medium. 9 components have no stories, so their variants are read from their props.`,
      shared: `The website's screens use these components. With both selected, the components are drawn once.` },
    'sdk:tests': {
      how: [`Builder 1 runs the 88 tests once with coverage on.`,
            `It maps each test to the exported function it covers.`],
      repo: `The test index gains 88 entries. No source file changes.`,
      gain: `A change to the SDK runs its tests, and the website tests of every screen that calls the changed function.`,
      upkeep: `Negligible. The tests take 11 seconds in total.`,
      later: `The website tests still exercise the SDK through the screens that call it.`,
      conf: `High. A small, fast suite.`,
      shared: `The Website and the published SDK library both use it. Its work is counted once.` },
  };
  const NONE = {
    'api:ui': `The API server serves JSON only. Its endpoints are covered by its tests.`,
    'sdk:ui': `A library without screens. Its exported functions are covered by its tests.`,
  };
  // Commits that reached dev without a Studio pull request, and the records they made stale.
  const COMMITS = {
    a91f3c2: ['Rename the checkout tests', 'Maya Okafor', '15 Dec'],
    '5be07d1': ['Add an error icon to TextField', 'Maya Okafor', '16 Dec'],
    c3d4e18: ['Add the notify service', 'Maya Okafor', '17 Dec'],
  };
  const OUTSIDE = {
    'web:tests': { s: 1, t: [5, 10], u: [1, 1], what: '3 tests renamed or added outside Studio', commits: ['a91f3c2'],
      affects: `The index still points at ${m('checkout.test.ts')}, which is now ${m('checkout-retry.test.ts')}. 2 new tests are not in the index, so changes to the retry code do not run them.`,
      how: ['Builder 1 runs the 3 tests once with coverage on.', 'It updates their entries in the index.'],
      repo: 'One pull request updates 3 entries in the test index.' },
    'ui:ui': { s: 1, t: [10, 15], u: [1, 2], what: 'TextField changed outside Studio', commits: ['5be07d1'],
      affects: 'The TextField component has no error icon, and the code now draws one. Sign in, Checkout and Settings use it, so the Reviewer would flag the icon on those screens as an unasked change.',
      how: ['The capture program draws TextField again in its 6 variants and updates the component in place.', 'The 3 screens that use it are compared again.'],
      repo: 'One pull request updates the TextField component in the design file.' },
  };
  const NEW = { id: 'notify', t: 'Notify service', p: 'services/notify', i: 'megaphone', isNew: true, commits: ['c3d4e18'],
    tests: { s: 1, t: [10, 20], u: [1, 2], what: '24 Go tests', conf: 'high' }, ui: null, noui: 'No screens' };
  DETAIL['notify:tests'] = {
    how: ['Builder 1 runs the 24 tests once with coverage on.', 'It maps each test to the package it covers and adds the service to the API workflow.'],
    repo: 'One pull request adds 24 entries to the test index and extends the API server workflow.',
    gain: `A change to ${m('services/notify')} runs its tests before review, like the API server's.`,
    upkeep: 'Negligible. The tests take 8 seconds in total.',
    later: 'The service still works with agents. Changes to it run no tests unless an agent is asked to.',
    conf: 'High. Same toolchain as the API server.' };
  NONE['notify:ui'] = 'A service without screens. The website reaches it through the API server.';

  // What earlier imports kept, for the page opened with /import.
  const KEPT = {
    'web:tests': { when: '12 Dec', by: 'Pull request 212, Checkout retry fix, yesterday', note: 'added 3 tests to the index' },
    'api:tests': { when: '12 Dec', by: 'Pull request 207, Billing export, 3 days ago', note: 'moved 2 tests' },
    'ui:ui': { when: '12 Dec', by: 'Pull request 212, Checkout retry fix, yesterday', note: 'updated the TextField component' },
    'web:ui': { when: '12 Dec', part: [34, 38], by: 'Pull request 212, Checkout retry fix, yesterday', note: 'updated the Checkout screens',
      rest: { what: '4 sign-in screens, 12 states', t: [25, 40], u: [2, 4], s: 2,
        list: ['Sign in · 3 states', 'Sign up · 4 states', 'Reset password · 3 states', 'Two-step code · 2 states'],
        deps: `With what they depend on: AuthForm, TextField and Button, already in the design file, and the ${m('/v1/sessions')} endpoint.` } },
  };

  const sec = (icon, title, body) => `<section class="d-sec"><h4>${ic(icon, 13)}${title}</h4>${body}</section>`;
  // The side panel for one cell. on: selected. kept: what an earlier import left.
  function detail(c, k, on, kept) {
    const cap = k === 'tests' ? ['Tests', 'test-tube-diagonal'] : ['User interface', 'palette'];
    const head = `<div class="d-head">${ic(c.i, 16)}<b>${c.t}</b><span class="faint">·</span><span>${cap[0]}</span></div>
      <div class="mono muted d-path">${c.p}</div>`;
    const o = c[k];
    if (!o) return `<div class="d">${head}<p class="d-none">${ic('minus', 14)}${NONE[c.id + ':' + k]}</p></div>`;
    const d = DETAIL[c.id + ':' + k];
    if (kept && !kept.part) return `<div class="d">${head}
      <div class="row"><span class="tag ok">${ic('circle-check', 12)}Imported ${kept.when}</span><span class="tag">${ic('refresh-cw', 11)}Current</span></div>
      ${sec('git-pull-request', 'Kept current by your work', `<p>Every pull request from a project updates the design file and test index for the files it changes. Nothing is imported twice.</p>
        <p class="muted">Last update: ${kept.by}, which ${kept.note}.</p>`)}
      ${sec('shield-check', 'What it does now', `<p>${d.gain}</p>`)}
      ${sec('wrench', 'Upkeep', `<p>${d.upkeep}</p>`)}</div>`;
    if (kept && kept.part) { const r = kept.rest; return `<div class="d">${head}
      <div class="row"><span class="tag ok">${ic('circle-check', 12)}${kept.part[0]} of ${kept.part[1]} screens imported</span><span class="tag">${ic('refresh-cw', 11)}Current</span></div>
      <div class="d-est">${cx(r.s)}<span>${ic('timer', 12)}<b>${dur(r.t)}</b></span></div>
      ${sec('list-checks', 'Not imported yet', `<ul class="d-list">${r.list.map(x => `<li>${ic('monitor', 13)}${x}</li>`).join('')}</ul><p class="muted">${r.deps}</p>`)}
      ${sec('route', 'How Studio imports them', `<ol class="d-steps"><li>The preview signs in with the test account you give once.</li><li>The capture program copies the 4 screens and their 12 states into the design file, from the 3 components already there.</li><li>The comparators check them against the browser.</li></ol>`)}
      ${sec('git-pull-request', 'What changes in orbit-notes', `<p>One pull request adds 4 screens to the design file. The 34 screens already there stay as they are.</p>`)}
      ${sec('git-pull-request', 'Kept current by your work', `<p class="muted">Last update to the 34: ${kept.by}, which ${kept.note}.</p>`)}
      <button class="btn ${on ? '' : 'primary'} d-btn">${on ? `${ic('minus', 14)}Remove from this import` : `${ic('plus', 14)}Import the 4 sign-in screens`}</button></div>`; }
    return `<div class="d">${head}
      <div class="row">${on ? `<span class="tag accent">${ic('check', 12)}In this import</span>` : `<span class="tag outline">Not selected</span>`}${c.shared ? `<span class="tag info">${ic('layers', 11)}Shared</span>` : ''}</div>
      <div class="d-est">${cx(o.s)}<span>${ic('timer', 12)}<b>${dur(o.t)}</b></span></div>
      ${sec('route', 'How Studio imports it', `<ol class="d-steps">${d.how.map(x => `<li>${x}</li>`).join('')}</ol>`)}
      ${sec('git-pull-request', 'What changes in orbit-notes', `<p>${d.repo}</p>`)}
      ${sec('shield-check', 'What you get while you work', `<p>${d.gain}</p>`)}
      ${sec('wrench', 'Upkeep', `<p>${d.upkeep}</p>`)}
      ${sec('clock', 'If you wait', `<p>${d.later}</p>`)}
      ${d.shared ? sec('layers', 'Shared', `<p>${d.shared}</p>`) : ''}
      ${sec(o.conf === 'high' ? 'circle-check' : 'circle-help', 'How sure the estimate is', `<p class="${o.conf === 'high' ? 'muted' : ''}">${d.conf}</p>`)}
      <button class="btn ${on ? '' : 'primary'} d-btn">${on ? `${ic('minus', 14)}Remove from this import` : `${ic('plus', 14)}Add to this import`}</button></div>`;
  }
  const css = `
    .d { display: grid; gap: 12px; align-content: start; }
    .d-head { display: flex; align-items: center; gap: 8px; font-size: var(--text-lg); } .d-head b { font-weight: var(--weight-strong); }
    .d-path { margin-top: -8px; font-size: var(--text-xs); }
    .d-est { display: flex; gap: 14px; flex-wrap: wrap; align-items: center; font-size: var(--text-sm); color: var(--color-muted); padding: 8px 10px; border: 1px solid var(--color-line); border-radius: var(--radius-sm); }
    .d-est > span { display: inline-flex; align-items: center; gap: 5px; } .d-est b { color: var(--color-text); font-weight: var(--weight-medium); }
    .d-sec { display: grid; gap: 6px; font-size: var(--text-sm); line-height: 1.5; padding-top: 10px; border-top: 1px solid var(--color-line); }
    .d-sec h4 { display: flex; align-items: center; gap: 6px; font-size: var(--text-xs); font-weight: var(--weight-strong); letter-spacing: .04em; text-transform: uppercase; color: var(--color-muted); }
    .d-steps { list-style: decimal; padding-left: 20px; display: grid; gap: 4px; }
    .d-steps li::marker { color: var(--color-faint); font-variant-numeric: tabular-nums; }
    .d-list { display: grid; gap: 4px; } .d-list li { display: flex; gap: 8px; align-items: center; } .d-list .icon { color: var(--color-muted); }
    .d-none { display: flex; gap: 8px; color: var(--color-muted); font-size: var(--text-sm); }
    .d-btn { justify-self: start; margin-top: 4px; }`;
  document.head.insertAdjacentHTML('beforeend', `<style>${css}</style>`);
  const commitList = (ids) => `<ul class="d-commits">${ids.map(id => { const [msg, who, when] = COMMITS[id];
    return `<li>${ic('git-commit-horizontal', 13)}<span class="mono">${id}</span><span class="truncate">${msg}</span><span class="faint">${who} · ${when}</span></li>`; }).join('')}</ul>`;
  // A record that a commit pushed outside Studio made stale.
  function staleDetail(c, k, on, st, kp) {
    const cap = k === 'tests' ? 'Tests' : 'User interface';
    return `<div class="d"><div class="d-head">${ic(c.i, 16)}<b>${c.t}</b><span class="faint">·</span><span>${cap}</span></div>
      <div class="mono muted d-path">${c.p}</div>
      <div class="row"><span class="tag ok">${ic('circle-check', 12)}Imported ${kp.when}</span><span class="tag warn">${ic('triangle-alert', 11)}Changed outside Studio</span></div>
      <div class="d-est">${cx(st.s)}<span>${ic('timer', 12)}<b>${dur(st.t)}</b></span></div>
      ${sec('git-commit-horizontal', 'Pushed to dev without a Studio pull request', commitList(st.commits))}
      ${sec('triangle-alert', 'What is out of date', `<p>${st.affects}</p>`)}
      ${sec('route', 'How Studio updates it', `<ol class="d-steps">${st.how.map(x => `<li>${x}</li>`).join('')}</ol>`)}
      ${sec('git-pull-request', 'What changes in orbit-notes', `<p>${st.repo}</p>`)}
      ${sec('clock', 'If you wait', `<p>The rest of the record stays in use. Only the parts named above are out of date.</p>`)}
      <button class="btn ${on ? '' : 'primary'} d-btn">${on ? `${ic('minus', 14)}Remove from this import` : `${ic('refresh-cw', 14)}Update this record`}</button></div>`;
  }
  document.head.insertAdjacentHTML('beforeend', `<style>
    .d-commits { display: grid; gap: 6px; } .d-commits li { display: grid; grid-template-columns: 14px auto minmax(0, 1fr); gap: 2px 8px; align-items: center; }
    .d-commits .icon { color: var(--color-muted); } .d-commits .faint { grid-column: 2 / -1; font-size: var(--text-xs); }</style>`);
  return { detail, staleDetail, KEPT, DETAIL, OUTSIDE, NEW, COMMITS, commitList };
})();
