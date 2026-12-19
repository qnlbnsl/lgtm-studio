// The viewer of an exported Architecture map. It reads the data of the page and draws the boards,
// the search, the details, the tour and the flows. It never touches a network, and it writes every
// text of the data with textContent, so no text of the data becomes markup.
(function () {
  'use strict';
  var source = document.getElementById('architecture-data');
  var data = JSON.parse(source ? source.textContent : '{}');
  var items = data.items || [];
  var links = data.links || [];
  var contents = data.contents || {};
  var app = document.getElementById('app');
  // The namespace of drawings, from the empty drawing of the page.
  var SVG = (document.getElementById('architecture-svg') || {}).namespaceURI;
  if (!items.length || !app) return;

  var kids = items.map(function () { return []; });
  items.forEach(function (it, i) { if (it.p >= 0 && it.p < items.length) kids[it.p].push(i); });
  var OUTSIDE = { store: true, external: true, endpoint: true };
  var SEVERITY = ['Note', 'Note', 'Warning', 'Problem'];
  var KINDS = { system: 'System', area: 'Area', folder: 'Folder', file: 'File', endpoint: 'Endpoint', store: 'Store', external: 'Outside service' };

  var state = { board: 0, selected: -1, play: null, hits: null };

  // ---- helpers ----
  function el(tag, attrs, children) {
    var node = document.createElement(tag);
    if (attrs) Object.keys(attrs).forEach(function (k) {
      var v = attrs[k];
      if (v === undefined || v === null || v === false) return;
      if (k === 'text') node.textContent = String(v);
      else if (k === 'on') Object.keys(v).forEach(function (e) { node.addEventListener(e, v[e]); });
      else node.setAttribute(k, v === true ? '' : String(v));
    });
    (children || []).forEach(function (c) { if (c) node.appendChild(typeof c === 'string' ? document.createTextNode(c) : c); });
    return node;
  }
  function svg(tag, attrs) {
    var node = document.createElementNS(SVG, tag);
    Object.keys(attrs).forEach(function (k) { node.setAttribute(k, String(attrs[k])); });
    return node;
  }
  function label(i) { return i >= 0 && i < items.length ? items[i].l : ''; }
  function kindWord(it) {
    if (it.k === 'endpoint' && (it.m || it.a)) return [it.m, it.a].filter(Boolean).join(' ');
    return KINDS[it.k] || it.k;
  }
  function inside(i, outer) { for (var x = i; x >= 0; x = items[x].p) if (x === outer) return true; return false; }
  // cardOf is the card of the board that stands for an item, or -1 when the item is not on the board.
  function cardOf(i, board) {
    for (var x = i; x >= 0; x = items[x].p) if (items[x].p === board) return x;
    return -1;
  }
  function chain(i) { var out = []; for (var x = i; x >= 0; x = items[x].p) out.unshift(x); return out; }
  function plural(n, word) { return n + ' ' + word + (n === 1 ? '' : 's'); }
  function linkWords(kinds) {
    return Object.keys(kinds).map(function (k) { return plural(kinds[k], k.replace(/_/g, ' ')); }).join(', ');
  }

  // ---- places ----
  function goTo(i, keepPlay) {
    if (i < 0 || i >= items.length) return;
    state.board = kids[i].length && (state.board === i || i === 0) ? i : Math.max(0, items[i].p);
    state.selected = i === 0 ? -1 : i;
    if (!keepPlay) state.play = null;
    render();
  }
  function openBoard(i) {
    state.board = i; state.selected = -1;
    render();
  }
  function play(kind, title, steps) {
    if (!steps.length) return;
    state.play = { kind: kind, title: title, steps: steps, at: 0 };
    showStep();
  }
  function showStep() {
    var step = state.play.steps[state.play.at];
    if (step.i > 0) { state.board = Math.max(0, items[step.i].p); state.selected = step.i; } else { state.board = 0; state.selected = -1; }
    render();
  }
  function stepBy(delta) {
    if (!state.play) return;
    var next = state.play.at + delta;
    if (next < 0 || next >= state.play.steps.length) return;
    state.play.at = next;
    showStep();
  }
  function stopPlay() { state.play = null; render(); }

  // ---- search ----
  function search(query) {
    var q = query.trim().toLowerCase();
    if (!q) return null;
    var found = [];
    items.forEach(function (it, i) {
      if (i === 0) return;
      var l = it.l.toLowerCase();
      var rank = l === q ? 0 : l.indexOf(q) === 0 ? 1 : (' ' + l).indexOf(' ' + q) >= 0 ? 2 : l.indexOf(q) >= 0 ? 3
        : (it.s || '').toLowerCase().indexOf(q) >= 0 || (it.f || '').toLowerCase().indexOf(q) >= 0 || (it.a || '').toLowerCase().indexOf(q) >= 0 ? 4 : -1;
      if (rank >= 0) found.push({ i: i, rank: rank });
    });
    found.sort(function (a, b) { return a.rank - b.rank || items[a.i].l.length - items[b.i].l.length || a.i - b.i; });
    return { query: query.trim(), total: found.length, hits: found.slice(0, 40).map(function (h) { return h.i; }) };
  }

  // ---- drawing ----
  var root = el('div');
  app.appendChild(root);
  var searchField = el('input', { type: 'search', 'aria-label': 'Search the map', placeholder: 'Search', autocomplete: 'off' });
  var hitsBox = el('div', { class: 'hits', role: 'region', 'aria-label': 'Search results', hidden: true });
  searchField.addEventListener('input', function () { state.hits = search(searchField.value); drawHits(); });
  searchField.addEventListener('keydown', function (e) {
    if (e.key === 'Enter' && state.hits && state.hits.hits.length) { pickHit(state.hits.hits[0]); e.preventDefault(); }
    if (e.key === 'Escape') { searchField.value = ''; state.hits = null; drawHits(); }
  });
  function pickHit(i) { searchField.value = ''; state.hits = null; drawHits(); goTo(i); }
  function drawHits() {
    hitsBox.textContent = '';
    if (!state.hits) { hitsBox.hidden = true; return; }
    hitsBox.hidden = false;
    if (!state.hits.hits.length) { hitsBox.appendChild(el('p', { text: 'Nothing matches “' + state.hits.query + '”.' })); return; }
    state.hits.hits.forEach(function (i) {
      var where = chain(items[i].p).map(label).join(' › ');
      hitsBox.appendChild(el('button', { type: 'button', 'data-id': items[i].id, on: { click: function () { pickHit(i); } } },
        [el('span', { text: items[i].l }), el('small', { text: kindWord(items[i]) + (where ? ' · ' + where : '') })]));
    });
    if (state.hits.total > state.hits.hits.length) hitsBox.appendChild(el('p', { class: 'muted', text: (state.hits.total - state.hits.hits.length) + ' more' }));
  }

  var header = el('header', { class: 'top' }, [
    el('div', { class: 'top-text' }, [
      el('h1', { text: data.title }),
      data.summary ? el('p', { text: data.summary }) : null,
      el('p', { class: 'muted', text: 'Revision ' + data.revision + (data.created ? ' · ' + data.created : '') }),
    ]),
    el('div', { class: 'top-tools' }, [
      el('div', { class: 'search' }, [searchField, hitsBox]),
      (data.tour || []).length ? el('button', { type: 'button', class: 'btn', text: 'Start here', on: { click: function () {
        play('tour', 'Tour', data.tour.map(function (s) { return { i: s.i, l: s.t, n: s.n }; }));
      } } }) : null,
    ]),
  ]);
  var main = el('main', { class: 'main' });
  var side = el('div', { class: 'side' });
  root.appendChild(header);
  root.appendChild(el('div', { class: 'layout' }, [main, side]));

  var lines = [];
  function render() {
    main.textContent = '';
    side.textContent = '';
    drawCrumbs();
    if (state.play) drawPlayer();
    drawBoard();
    drawDetails();
    drawLists();
  }

  function drawCrumbs() {
    var nav = el('nav', { class: 'crumbs', 'aria-label': 'Path from the system view' });
    chain(state.board).forEach(function (i, at, all) {
      if (at) nav.appendChild(el('span', { 'aria-hidden': 'true', text: '›' }));
      var last = at === all.length - 1;
      nav.appendChild(el('button', { type: 'button', 'aria-current': last ? 'page' : null, text: label(i), on: { click: function () { if (!last) openBoard(i); } } }));
    });
    main.appendChild(nav);
  }

  function drawPlayer() {
    var p = state.play, step = p.steps[p.at];
    var name = p.kind === 'tour' ? 'Tour' : p.kind === 'screen' ? 'Screen: ' + p.title : 'Flow: ' + p.title;
    var region = el('section', { class: 'player', role: 'region', 'aria-label': name }, [
      el('div', { class: 'player-head' }, [
        el('h2', { text: name }),
        el('div', { class: 'player-tools' }, [
          el('button', { type: 'button', class: 'btn', text: 'Back', disabled: p.at === 0, on: { click: function () { stepBy(-1); } } }),
          el('button', { type: 'button', class: 'btn', text: 'Next', disabled: p.at === p.steps.length - 1, on: { click: function () { stepBy(1); } } }),
          el('button', { type: 'button', class: 'btn', text: 'Close', on: { click: stopPlay } }),
        ]),
      ]),
      el('p', { class: 'muted', text: 'Step ' + (p.at + 1) + ' of ' + p.steps.length }),
      el('h3', { text: step.l || label(step.i) }),
      step.n ? el('p', { text: step.n }) : null,
      step.p ? el('p', { class: 'muted', text: 'In ' + step.p }) : null,
      step.x ? el('p', { class: 'cross', text: 'Crosses a process boundary' }) : null,
      step.e && step.e.length ? el('ul', { 'aria-label': 'Evidence' }, step.e.map(function (e) { return el('li', { class: 'path', text: e }); })) : null,
    ]);
    main.appendChild(region);
  }

  function drawCard(i) {
    var it = items[i];
    var mark = state.play && state.play.steps[state.play.at].i === i ? 'current' : null;
    var card = el('div', { class: 'card', 'data-id': it.id, 'data-kind': it.k, 'data-selected': state.selected === i ? 'true' : null, 'data-mark': mark }, [
      el('button', { type: 'button', class: 'card-main', 'aria-pressed': state.selected === i ? 'true' : 'false', on: {
        click: function () { state.selected = i; render(); },
        dblclick: function () { if (kids[i].length) openBoard(i); },
      } }, [
        el('span', { class: 'card-label', text: it.l }),
        el('span', { class: 'card-kind', text: [kindWord(it), it.pr, it.st].filter(Boolean).join(' · ') }),
        it.s ? el('span', { class: 'card-summary', text: it.s }) : null,
      ]),
      kids[i].length ? el('button', { type: 'button', class: 'btn card-open', 'aria-label': 'Open ' + it.l, text: 'Open (' + kids[i].length + ')', on: { click: function () { openBoard(i); } } }) : null,
    ]);
    return card;
  }

  function drawBoard() {
    var b = state.board, all = kids[b];
    var inner = b === 0 ? all.filter(function (i) { return !OUTSIDE[items[i].k]; }) : all;
    var outer = b === 0 ? all.filter(function (i) { return OUTSIDE[items[i].k]; }) : [];
    var board = el('div', { class: 'board' });
    var drawing = svg('svg', { 'aria-hidden': 'true' });
    var defs = svg('defs', {});
    var head = svg('marker', { id: 'arrow', viewBox: '0 0 10 10', refX: 9, refY: 5, markerWidth: 7, markerHeight: 7, orient: 'auto-start-reverse' });
    var tip = svg('path', { d: 'M0,0 L10,5 L0,10 z', fill: 'currentColor' });
    head.appendChild(tip); defs.appendChild(head); drawing.appendChild(defs);
    board.appendChild(drawing);
    if (!all.length) board.appendChild(el('p', { class: 'empty', text: 'Nothing inside.' }));
    if (inner.length) {
      board.appendChild(el('h2', { class: 'group-label', text: b === 0 ? 'Inside ' + label(0) : 'Inside ' + label(b) }));
      board.appendChild(el('div', { class: 'cards', role: 'group', 'aria-label': 'Inside ' + label(b) }, inner.map(drawCard)));
    }
    if (outer.length) {
      board.appendChild(el('h2', { class: 'group-label', text: 'Outside, used by ' + label(0) }));
      board.appendChild(el('div', { class: 'cards', role: 'group', 'aria-label': 'Outside, used by ' + label(0) }, outer.map(drawCard)));
    }
    main.appendChild(board);

    // The connections between the cards of this board.
    var pairs = {};
    links.forEach(function (l) {
      var a = cardOf(l[0], b), c = cardOf(l[1], b);
      if (a < 0 || c < 0 || a === c) return;
      var key = a + '>' + c;
      var pair = pairs[key] || (pairs[key] = { from: a, to: c, kinds: {}, crosses: false, inferred: true });
      pair.kinds[l[2]] = (pair.kinds[l[2]] || 0) + (l[3] || 1);
      if (l[4]) pair.crosses = true;
      if (!l[5]) pair.inferred = false;
    });
    lines = Object.keys(pairs).map(function (k) { return pairs[k]; });
    var list = el('ul', { class: 'links', 'aria-label': 'Connections on this board' });
    lines.slice(0, 300).forEach(function (p) {
      list.appendChild(el('li', { 'data-from': items[p.from].id, 'data-to': items[p.to].id }, [
        label(p.from) + ' → ' + label(p.to) + ': ' + linkWords(p.kinds) + (p.inferred ? ', inferred' : ''),
        p.crosses ? el('span', { class: 'cross', text: ', crosses a process boundary' }) : null,
      ]));
    });
    if (lines.length) { main.appendChild(el('h2', { class: 'group-label', text: 'Connections' })); main.appendChild(list); }
    drawLines(board, drawing);
  }

  function drawLines(board, drawing) {
    var at = board.getBoundingClientRect();
    Array.prototype.slice.call(drawing.querySelectorAll('line')).forEach(function (n) { n.remove(); });
    var boxes = {};
    Array.prototype.forEach.call(board.querySelectorAll('.card'), function (c) {
      var r = c.getBoundingClientRect();
      boxes[c.getAttribute('data-id')] = { x: r.left - at.left, y: r.top - at.top, w: r.width, h: r.height };
    });
    function edge(box, toward) {
      var cx = box.x + box.w / 2, cy = box.y + box.h / 2, dx = toward.x - cx, dy = toward.y - cy;
      if (!dx && !dy) return { x: cx, y: cy };
      var s = Math.min(dx ? (box.w / 2) / Math.abs(dx) : Infinity, dy ? (box.h / 2) / Math.abs(dy) : Infinity);
      return { x: cx + dx * s, y: cy + dy * s };
    }
    lines.slice(0, 300).forEach(function (p) {
      var a = boxes[items[p.from].id], c = boxes[items[p.to].id];
      if (!a || !c) return;
      var ca = { x: a.x + a.w / 2, y: a.y + a.h / 2 }, cc = { x: c.x + c.w / 2, y: c.y + c.h / 2 };
      var s = edge(a, cc), e = edge(c, ca);
      drawing.appendChild(svg('line', {
        class: 'link', x1: s.x, y1: s.y, x2: e.x, y2: e.y, 'marker-end': 'url(#arrow)',
        'data-from': items[p.from].id, 'data-to': items[p.to].id, 'data-crosses': p.crosses ? 'true' : 'false', 'data-basis': p.inferred ? 'inferred' : 'observed',
      }));
    });
  }

  function drawDetails() {
    var i = state.selected;
    if (i < 0) i = state.board;
    var it = items[i];
    var box = el('aside', { class: 'details', 'aria-label': 'Details of ' + it.l });
    box.appendChild(el('h2', { text: it.l }));
    var facts = el('dl');
    function fact(name, value, cls) { if (value) { facts.appendChild(el('dt', { text: name })); facts.appendChild(el('dd', { class: cls, text: value })); } }
    fact('Kind', kindWord(it));
    fact('Process', it.pr);
    fact('Status', it.st);
    fact('Path', it.f ? it.f + (it.n ? ':' + it.n : '') : '', 'path');
    fact('Files', it.fc && it.k !== 'file' ? String(it.fc) : '');
    box.appendChild(facts);
    if (it.s) box.appendChild(el('p', { text: it.s }));
    if (it.no && it.no.length) box.appendChild(el('ul', { class: 'notes', 'aria-label': 'Notes' }, it.no.map(function (n) { return el('li', { text: n }); })));
    if (kids[i].length && i !== state.board) box.appendChild(el('p', {}, [el('button', { type: 'button', class: 'btn', text: 'Open (' + kids[i].length + ')', on: { click: function () { openBoard(i); } } })]));
    // What the item uses and what uses it, by the cards of the system view.
    if (i > 0) {
      var uses = {}, usedBy = {};
      links.forEach(function (l) {
        var a = inside(l[0], i), c = inside(l[1], i);
        if (a && !c) uses[cardOf(l[1], items[i].p) >= 0 ? cardOf(l[1], items[i].p) : top(l[1])] = true;
        if (c && !a) usedBy[cardOf(l[0], items[i].p) >= 0 ? cardOf(l[0], items[i].p) : top(l[0])] = true;
      });
      relation('Uses', uses);
      relation('Used by', usedBy);
    }
    function top(x) { return cardOf(x, 0); }
    function relation(name, set) {
      var ids = Object.keys(set).map(Number).filter(function (x) { return x > 0; });
      if (!ids.length) return;
      box.appendChild(el('h3', { text: name }));
      box.appendChild(el('div', { class: 'list', role: 'list', 'aria-label': name }, ids.slice(0, 20).map(function (x) {
        return el('div', { role: 'listitem' }, [el('button', { type: 'button', text: items[x].l, on: { click: function () { goTo(x); } } })]);
      })));
    }
    side.appendChild(box);
  }

  // A list beside the board. A long list starts folded, and it stays as the person left it.
  var folded = {};
  function section(name, children, open) {
    var box = el('details', { class: 'section', 'aria-label': name, open: name in folded ? !folded[name] : open }, [
      el('summary', {}, [el('h2', { text: name + ' (' + children.length + ')' })]), el('div', { class: 'list' }, children)]);
    box.addEventListener('toggle', function () { folded[name] = !box.open; });
    side.appendChild(box);
  }
  function drawLists() {
    if (contents.flows && (data.flows || []).length) {
      section('Flows', data.flows.map(function (f) {
        return el('button', { type: 'button', on: { click: function () { play('flow', f.t, f.steps); } } }, [el('span', { text: f.t }), el('small', { text: plural(f.steps.length, 'step') })]);
      }), true);
    }
    if ((data.screens || []).length) {
      section('Screens', data.screens.map(function (s) {
        return el('button', { type: 'button', on: { click: function () { if (s.w && s.w.length) play('screen', s.l, s.w); else goTo(s.i); } } },
          [el('span', { text: s.l }), el('small', { class: 'path', text: [s.r, s.f].filter(Boolean).join(' · ') })]);
      }), true);
    }
    if (contents.recent && (data.changes || []).length) {
      section('Recent work', data.changes.slice(0, 200).map(function (c) {
        return el('button', { type: 'button', on: { click: function () { if (c.i >= 0) goTo(c.i); } } }, [el('span', { class: 'path', text: c.f }), c.c ? el('small', { text: c.c }) : null]);
      }), data.changes.length <= 8);
    }
    if (contents.health && (data.findings || []).length) {
      section('Health', data.findings.map(function (f) {
        return el('div', { class: 'finding', 'data-severity': f.v }, [
          el('strong', { text: (SEVERITY[Math.min(f.v || 0, 3)]) + ': ' + f.t }),
          f.d ? el('p', { text: f.d }) : null,
          (f.items || []).length ? el('p', {}, f.items.slice(0, 8).map(function (x) { return el('button', { type: 'button', class: 'btn', text: label(x), on: { click: function () { goTo(x); } } }); })) : null,
          (f.e || []).length ? el('ul', { 'aria-label': 'Evidence' }, f.e.slice(0, 6).map(function (e) { return el('li', { class: 'path', text: e }); })) : null,
        ]);
      }), data.findings.length <= 4);
    }
  }

  document.addEventListener('keydown', function (e) {
    var typing = e.target instanceof HTMLInputElement || e.target instanceof HTMLTextAreaElement;
    if (e.key === '/' && !typing) { e.preventDefault(); searchField.focus(); return; }
    if (typing) return;
    if (e.key === 'ArrowRight' && state.play) { e.preventDefault(); stepBy(1); }
    else if (e.key === 'ArrowLeft' && state.play) { e.preventDefault(); stepBy(-1); }
    else if (e.key === 'Escape') { if (state.play) stopPlay(); else if (state.selected >= 0) { state.selected = -1; render(); } }
    else if (e.key === 'Backspace' && state.board > 0) { e.preventDefault(); openBoard(Math.max(0, items[state.board].p)); }
  });
  var waiting = 0;
  window.addEventListener('resize', function () {
    cancelAnimationFrame(waiting);
    waiting = requestAnimationFrame(function () {
      var board = main.querySelector('.board'), drawing = board && board.querySelector('svg');
      if (board && drawing) drawLines(board, drawing);
    });
  });
  render();
})();
