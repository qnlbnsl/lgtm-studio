// The viewer of an exported Architecture map. It reads the data of the page and draws the boards on a
// canvas that pans and zooms, with the filters, the switch for technical detail, the definitions of
// a file, the search, the details, the tour and the flows. It keeps the place of the person in the
// fragment of the address, so a reload or a copy of the address opens the same place.
//
// It never touches a network, and it writes every text of the data with textContent, so no text of
// the data becomes markup. Positions and the camera are set through the style object of an element,
// which the policy of the page allows, and never through a style attribute.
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
  var byId = {};
  items.forEach(function (it, i) {
    byId[it.id] = i;
    if (it.p >= 0 && it.p < items.length) kids[it.p].push(i);
  });
  var OUTSIDE = { store: true, external: true, endpoint: true };
  var SEVERITY = ['Note', 'Note', 'Warning', 'Problem'];
  var KINDS = { system: 'System', area: 'Area', folder: 'Folder', 'file': 'File', symbol: 'Definition', endpoint: 'Endpoint', store: 'Store', external: 'Outside service' };
  // The names of the kinds of connection, in plain words and in developer terms, as the board names them.
  var LINK_PLAIN = { import: 'Imports', call: 'Calls', http: 'Web requests', rpc: 'Remote calls', message: 'Messages', store_read: 'Store reads', store_write: 'Store writes', queue: 'Queue', external: 'External use', other: 'Other' };
  var LINK_TECH = { import: 'Module imports', call: 'Function calls', http: 'HTTP requests', rpc: 'RPC calls', message: 'Pub/sub messages', store_read: 'Database reads', store_write: 'Database writes', queue: 'Queue jobs', external: 'External API calls', other: 'Other' };
  var STATUSES = { shipped: 'Shipped', test: 'Test', generated: 'Generated', vendored: 'Vendored', legacy: 'Legacy', experiment: 'Experiment', documentation: 'Documentation', tooling: 'Tooling' };

  // The kinds of connection and the statuses that this map holds. The filters offer only these.
  var presentKinds = Object.keys(LINK_PLAIN).filter(function (k) { return links.some(function (l) { return l[2] === k; }); });
  var presentStatuses = Object.keys(STATUSES).filter(function (s) { return items.some(function (it, i) { return i > 0 && statusOf(i) === s; }); });

  var state = { board: 0, selected: -1, play: null, hits: null, hiddenKinds: [], hiddenStatuses: [], technical: false, reveal: false };

  // ---- the canvas: sizes, limits and the camera ----
  var CARD_W = 220, CARD_H = 92, OUT_W = 190, OUT_H = 64, ROW_GAP = 18, LAYER_GAP = 84, MARGIN = 24, HEAD = 30;
  var MAX_ROWS = 8, MAX_OUT_ROWS = 12, MAX_DEPTH = 10, MAX_NEIGHBOURS = 12;
  var MIN_ZOOM = 0.15, MAX_ZOOM = 2, READABLE_ZOOM = 0.4, OPEN_ZOOM = 0.6, PAD = 24, KEEP = 96, DRAG_START = 4;
  var STEPS = [0.15, 0.2, 0.3, 0.4, 0.5, 0.6, 0.7, 0.85, 1, 1.25, 1.5, 2];
  // A point of the picture at (wx, wy) stands at (x + wx * k, y + wy * k) in the window.
  var cam = { x: 0, y: 0, k: 1 };
  // True once the person moved or zoomed the picture. Until then, the picture follows the window.
  var held = false;
  // A camera that the address asked for, applied when the board is drawn.
  var askedCam = null;
  var laid = null, laidBoard = -1;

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
  function place(node, x, y, w, h) {
    node.style.left = x + 'px'; node.style.top = y + 'px';
    if (w) node.style.width = w + 'px';
    if (h) node.style.height = h + 'px';
  }
  function clamp(v, lo, hi) { return Math.min(hi, Math.max(lo, v)); }
  function label(i) { return i >= 0 && i < items.length ? items[i].l : ''; }
  function statusOf(i) { return items[i].st || 'shipped'; }
  function kindShown(kind) { return state.hiddenKinds.indexOf(kind) < 0; }
  function linkName(kind) { return (state.technical ? LINK_TECH : LINK_PLAIN)[kind] || kind.replace(/_/g, ' '); }
  function kindWord(it) {
    if (it.k === 'endpoint' && (it.m || it.a)) return [it.m, it.a].filter(Boolean).join(' ');
    if (it.d && (it.k === 'symbol' || it.k === 'store' || it.k === 'external')) return KINDS[it.k] + ': ' + it.d;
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
  function partsText(kinds) {
    return Object.keys(kinds).map(function (k) { return linkName(k) + ' ' + kinds[k]; }).join(', ');
  }
  function currentStep() { return state.play ? state.play.steps[state.play.at].i : -1; }
  // A card stays on the board while its status is shown, or while it is chosen or the current step.
  function cardShown(i) { return state.hiddenStatuses.indexOf(statusOf(i)) < 0 || i === state.selected || i === currentStep(); }

  // ---- places ----
  function goTo(i, keepPlay) {
    if (i < 0 || i >= items.length) return;
    var board = kids[i].length && (state.board === i || i === 0) ? i : Math.max(0, items[i].p);
    if (board !== state.board) { state.board = board; held = false; }
    state.selected = i === 0 ? -1 : i;
    state.reveal = true;
    if (!keepPlay) state.play = null;
    render();
  }
  function openBoard(i) {
    state.board = i; state.selected = -1; held = false;
    render();
  }
  function play(kind, title, steps, index) {
    if (!steps.length) return;
    state.play = { kind: kind, title: title, steps: steps, at: 0, index: index };
    showStep();
  }
  function stepPlace() {
    var step = state.play.steps[state.play.at];
    var board = step.i > 0 ? Math.max(0, items[step.i].p) : 0;
    if (board !== state.board) { state.board = board; held = false; }
    state.selected = step.i > 0 ? step.i : -1;
    state.reveal = true;
  }
  function showStep() { stepPlace(); render(); }
  function stepBy(delta) {
    if (!state.play) return;
    var next = state.play.at + delta;
    if (next < 0 || next >= state.play.steps.length) return;
    state.play.at = next;
    showStep();
  }
  function stopPlay() { state.play = null; render(); }
  function tourSteps() { return (data.tour || []).map(function (s) { return { i: s.i, l: s.t, n: s.n }; }); }

  // ---- the place in the address ----
  // The fragment holds the board, the chosen item, the playing tour or flow and its step, the
  // filters, the switch for technical detail, and the camera once the person moved it. A fragment
  // never reaches a network, also not on a reload.
  var written = null, writeTimer = 0;
  function placeText() {
    var q = new URLSearchParams();
    if (state.board > 0) q.set('at', items[state.board].id);
    if (state.selected >= 0) q.set('item', items[state.selected].id);
    if (state.play) {
      if (state.play.kind === 'tour') q.set('tour', String(state.play.at + 1));
      else { q.set(state.play.kind, String(state.play.index + 1)); q.set('step', String(state.play.at + 1)); }
    }
    if (state.hiddenKinds.length) q.set('hk', state.hiddenKinds.join('.'));
    if (state.hiddenStatuses.length) q.set('hs', state.hiddenStatuses.join('.'));
    if (state.technical) q.set('tech', '1');
    if (held) q.set('v', [Math.round(cam.x), Math.round(cam.y), Math.round(cam.k * 1000) / 1000].join(','));
    return q.toString();
  }
  function writePlace() {
    clearTimeout(writeTimer); writeTimer = 0;
    var text = placeText();
    if (text === written) return;
    written = text;
    try { history.replaceState(null, '', '#' + text); } catch (e) {
      try { location.replace('#' + text); } catch (e2) { /* The address cannot change here, and the page still works. */ }
    }
  }
  function writePlaceSoon() { clearTimeout(writeTimer); writeTimer = setTimeout(writePlace, 150); }
  function readPlace(text) {
    var q = new URLSearchParams(text.charAt(0) === '#' ? text.slice(1) : text);
    var number = function (key) { var n = Number(q.get(key)); return Number.isInteger(n) && n > 0 ? n : 0; };
    state.play = null;
    if (q.has('tour') && (data.tour || []).length) {
      state.play = { kind: 'tour', title: 'Tour', steps: tourSteps(), at: 0, index: 0 };
      state.play.at = clamp(number('tour') - 1, 0, state.play.steps.length - 1);
    } else if (contents.flows && number('flow') && (data.flows || [])[number('flow') - 1]) {
      var f = data.flows[number('flow') - 1];
      if (f.steps.length) state.play = { kind: 'flow', title: f.t, steps: f.steps, at: 0, index: number('flow') - 1 };
    } else if (number('screen') && (data.screens || [])[number('screen') - 1]) {
      var s = data.screens[number('screen') - 1];
      if (s.w && s.w.length) state.play = { kind: 'screen', title: s.l, steps: s.w, at: 0, index: number('screen') - 1 };
    }
    if (state.play && state.play.kind !== 'tour') state.play.at = clamp(number('step') - 1, 0, state.play.steps.length - 1);
    var at = byId[q.get('at') || ''], item = byId[q.get('item') || ''];
    state.board = at !== undefined && kids[at].length ? at : 0;
    state.selected = item !== undefined && item > 0 ? item : -1;
    if (state.play && !q.has('at') && !q.has('item')) stepPlace();
    state.hiddenKinds = (q.get('hk') || '').split('.').filter(function (k) { return k in LINK_PLAIN; });
    state.hiddenStatuses = (q.get('hs') || '').split('.').filter(function (s) { return s in STATUSES; });
    state.technical = q.get('tech') === '1';
    var v = (q.get('v') || '').split(',').map(Number);
    askedCam = v.length === 3 && v.every(isFinite) && v[2] > 0 ? { x: v[0], y: v[1], k: clamp(v[2], MIN_ZOOM, MAX_ZOOM) } : null;
    held = !!askedCam;
    state.reveal = !askedCam && state.selected >= 0;
    laidBoard = -1;
  }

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

  // ---- the frame of the page ----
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
        play('tour', 'Tour', tourSteps(), 0);
      } } }) : null,
    ]),
  ]);
  var main = el('main', { class: 'main' });
  var side = el('div', { class: 'side' });
  root.appendChild(header);
  root.appendChild(el('div', { class: 'layout' }, [main, side]));

  var crumbsBox = el('div');
  var playerBox = el('div');
  var zoomText = el('span', { class: 'num', 'aria-live': 'polite' });
  var filterButton = el('button', { type: 'button', class: 'btn', 'aria-expanded': 'false', 'aria-controls': 'filters' });
  var filterPop = el('div', { class: 'filter-pop', id: 'filters', role: 'group', 'aria-label': 'Filters of the map', hidden: true });
  var filterBox = el('div', { class: 'filter' }, [filterButton, filterPop]);
  var toolbar = el('div', { class: 'board-tools' }, [
    el('div', { class: 'zoom', role: 'group', 'aria-label': 'Zoom' }, [
      el('button', { type: 'button', class: 'btn', 'aria-label': 'Zoom out', title: 'Zoom out', text: '−', on: { click: function () { stepZoom(-1); } } }),
      zoomText,
      el('button', { type: 'button', class: 'btn', 'aria-label': 'Zoom in', title: 'Zoom in', text: '+', on: { click: function () { stepZoom(1); } } }),
      el('button', { type: 'button', class: 'btn', text: 'Fit', on: { click: function () { fit(); } } }),
    ]),
    filterBox,
  ]);
  var world = el('div', { class: 'world' });
  var viewport = el('div', { class: 'viewport', tabindex: '0', role: 'region', 'aria-label': 'Map' }, [world]);
  var linksBox = el('div');
  main.appendChild(crumbsBox);
  main.appendChild(playerBox);
  main.appendChild(toolbar);
  main.appendChild(viewport);
  main.appendChild(linksBox);

  // ---- drawing ----
  function render() {
    crumbsBox.textContent = '';
    playerBox.textContent = '';
    side.textContent = '';
    drawCrumbs();
    if (state.play) drawPlayer();
    drawFilters();
    drawBoard();
    drawDetails();
    drawLists();
    writePlace();
  }

  function drawCrumbs() {
    var nav = el('nav', { class: 'crumbs', 'aria-label': 'Path from the system view' });
    chain(state.board).forEach(function (i, at, all) {
      if (at) nav.appendChild(el('span', { 'aria-hidden': 'true', text: '›' }));
      var last = at === all.length - 1;
      nav.appendChild(el('button', { type: 'button', 'aria-current': last ? 'page' : null, text: label(i), on: { click: function () { if (!last) openBoard(i); } } }));
    });
    crumbsBox.appendChild(nav);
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
    playerBox.appendChild(region);
  }

  // The filters: the switch for technical detail, the kinds of link, and the statuses of cards.
  function drawFilters() {
    var hidden = state.hiddenKinds.length + state.hiddenStatuses.length;
    filterButton.textContent = '';
    filterButton.appendChild(el('span', { text: 'Filters' }));
    if (hidden) filterButton.appendChild(el('span', { class: 'count', 'aria-label': hidden + ' hidden', text: String(hidden) }));
    filterPop.textContent = '';
    if (filterPop.hidden) return;
    function box(name, value, checked, change) {
      return el('label', {}, [el('input', { type: 'checkbox', value: value, checked: checked, on: { change: function (e) { change(e.target.checked); changed(value); } } }), el('span', { text: name })]);
    }
    function flip(list, value, shown) {
      var rest = list.filter(function (v) { return v !== value; });
      return shown ? rest : rest.concat([value]);
    }
    // The popover is drawn again, and the box that the person changed keeps the focus.
    function changed(value) {
      render();
      var again = filterPop.querySelector('input[value="' + value + '"]');
      if (again) again.focus();
    }
    filterPop.appendChild(el('fieldset', {}, [el('legend', { text: 'Words' }), box('Technical detail', 'technical', state.technical, function (on) { state.technical = on; })]));
    if (presentKinds.length) filterPop.appendChild(el('fieldset', {}, [el('legend', { text: 'Kinds of link' })].concat(presentKinds.map(function (k) {
      return box(linkName(k), k, kindShown(k), function (on) { state.hiddenKinds = flip(state.hiddenKinds, k, on); });
    }))));
    if (presentStatuses.length) filterPop.appendChild(el('fieldset', {}, [el('legend', { text: 'Cards by status' })].concat(presentStatuses.map(function (s) {
      return box(STATUSES[s], s, state.hiddenStatuses.indexOf(s) < 0, function (on) { state.hiddenStatuses = flip(state.hiddenStatuses, s, on); });
    }))));
    filterPop.appendChild(el('button', { type: 'button', class: 'btn', text: 'Show everything', disabled: !hidden, on: { click: function () {
      state.hiddenKinds = []; state.hiddenStatuses = []; render();
    } } }));
  }
  function openFilters(open) {
    filterPop.hidden = !open;
    filterButton.setAttribute('aria-expanded', open ? 'true' : 'false');
    drawFilters();
  }
  filterButton.addEventListener('click', function () { openFilters(filterPop.hidden); });
  filterBox.addEventListener('keydown', function (e) {
    if (e.key === 'Escape' && !filterPop.hidden) { e.preventDefault(); e.stopPropagation(); openFilters(false); filterButton.focus(); }
  });
  document.addEventListener('pointerdown', function (e) { if (!filterPop.hidden && !filterBox.contains(e.target)) openFilters(false); });

  // What the board holds: the cards inside it, and the cards outside it that use it or that it uses.
  // On the system view, the stores, the outside services and the endpoints stand outside on the right.
  function compose(b) {
    var all = kids[b].filter(cardShown);
    var view = { inner: [], before: [], after: [], pairs: [] };
    if (b === 0) {
      view.inner = all.filter(function (i) { return !OUTSIDE[items[i].k]; });
      view.after = all.filter(function (i) { return OUTSIDE[items[i].k]; });
    } else view.inner = all;
    var onBoard = {};
    view.inner.concat(view.after).forEach(function (i) { onBoard[i] = true; });
    // The card that stands for an item outside the board: its card on the nearest board above.
    function neighbour(x) {
      for (var up = items[b].p; up >= 0; up = items[up].p) {
        var c = cardOf(x, up);
        if (c >= 0) return inside(b, c) || !cardShown(c) ? -1 : c;
      }
      return -1;
    }
    var uses = {}, usedBy = {}, pairs = {};
    links.forEach(function (l) {
      if (!kindShown(l[2])) return;
      var a = cardOf(l[0], b), c = cardOf(l[1], b);
      if (b > 0) {
        if (a >= 0 && c < 0 && !inside(l[1], b)) { c = neighbour(l[1]); if (c >= 0) uses[c] = (uses[c] || 0) + (l[3] || 1); }
        else if (c >= 0 && a < 0 && !inside(l[0], b)) { a = neighbour(l[0]); if (a >= 0) usedBy[a] = (usedBy[a] || 0) + (l[3] || 1); }
      }
      if (a < 0 || c < 0 || a === c) return;
      var key = a + '>' + c;
      var pair = pairs[key] || (pairs[key] = { from: a, to: c, kinds: {}, crosses: false, inferred: true });
      pair.kinds[l[2]] = (pair.kinds[l[2]] || 0) + (l[3] || 1);
      if (l[4]) pair.crosses = true;
      if (!l[5]) pair.inferred = false;
    });
    function most(set) {
      return Object.keys(set).map(Number).sort(function (x, y) { return set[y] - set[x] || x - y; }).slice(0, MAX_NEIGHBOURS);
    }
    if (b > 0) {
      view.before = most(usedBy);
      view.after = most(uses).filter(function (i) { return view.before.indexOf(i) < 0; });
      view.before.concat(view.after).forEach(function (i) { onBoard[i] = true; });
    }
    view.pairs = Object.keys(pairs).map(function (k) { return pairs[k]; }).filter(function (p) { return onBoard[p.from] && onBoard[p.to]; });
    return view;
  }

  // A small layered layout, written for this page: the picture reads from the left to the right.
  // 1. Cycles are broken by leaving out the edges back to a card on the path of a depth-first walk.
  // 2. Each card gets the layer of its longest path, and a source moves next to what it uses.
  // 3. Each layer is ordered by the middle of its neighbours, and a long layer is split into columns.
  // A card that no arrow touches stands in a grid below the layers.
  function arrange(view) {
    var out = { pos: {}, labels: [], width: 0, height: 0 };
    var innerSet = {}, next = {}, near = {}, touched = {};
    view.inner.forEach(function (i) { innerSet[i] = true; next[i] = []; near[i] = []; });
    view.pairs.forEach(function (p) {
      if (innerSet[p.from] && innerSet[p.to]) { next[p.from].push(p.to); near[p.from].push(p.to); near[p.to].push(p.from); }
      if (innerSet[p.from]) touched[p.from] = true;
      if (innerSet[p.to]) touched[p.to] = true;
    });
    var linked = view.inner.filter(function (i) { return touched[i]; });
    var loose = view.inner.filter(function (i) { return !touched[i]; });

    var mark = {}, keep = {};
    linked.forEach(function (i) { keep[i] = []; });
    function walk(i) {
      mark[i] = 1;
      next[i].forEach(function (j) { if (mark[j] === 1) return; keep[i].push(j); if (!mark[j]) walk(j); });
      mark[i] = 2;
    }
    linked.forEach(function (i) { if (!mark[i]) walk(i); });
    var indeg = {}, layer = {};
    linked.forEach(function (i) { indeg[i] = 0; layer[i] = 0; });
    linked.forEach(function (i) { keep[i].forEach(function (j) { indeg[j]++; }); });
    var queue = linked.filter(function (i) { return !indeg[i]; }), sources = queue.slice();
    for (var q = 0; q < queue.length; q++) {
      keep[queue[q]].forEach(function (j) { layer[j] = Math.max(layer[j], layer[queue[q]] + 1); if (--indeg[j] === 0) queue.push(j); });
    }
    sources.forEach(function (i) {
      if (keep[i].length) layer[i] = Math.max(0, Math.min.apply(null, keep[i].map(function (j) { return layer[j]; })) - 1);
    });
    var depth = 0;
    linked.forEach(function (i) { depth = Math.max(depth, layer[i] + 1); });
    if (depth > MAX_DEPTH) linked.forEach(function (i) { layer[i] = Math.floor(layer[i] * MAX_DEPTH / depth); });
    var layers = [];
    linked.forEach(function (i) { (layers[layer[i]] = layers[layer[i]] || []).push(i); });
    layers = layers.filter(Boolean);
    var where = {};
    layers.forEach(function (m, L) { m.forEach(function (i) { where[i] = L; }); });
    var row = {};
    for (var sweep = 0; sweep < 4; sweep++) {
      layers.forEach(function (m) { m.forEach(function (i, r) { row[i] = (r + 0.5) / m.length; }); });
      layers.forEach(function (m, L) {
        var mid = {};
        m.forEach(function (i) {
          var sum = 0, n = 0;
          near[i].forEach(function (j) { if (where[j] !== L) { sum += row[j]; n++; } });
          mid[i] = n ? sum / n : row[i];
        });
        m.sort(function (a, c) { return mid[a] - mid[c] || a - c; });
      });
    }
    var columns = [];
    layers.forEach(function (m) { for (var s = 0; s < m.length; s += MAX_ROWS) columns.push(m.slice(s, s + MAX_ROWS)); });

    // The columns of outside cards.
    function stack(list) { var cols = []; for (var s = 0; s < list.length; s += MAX_OUT_ROWS) cols.push(list.slice(s, s + MAX_OUT_ROWS)); return cols; }
    var beforeCols = stack(view.before), afterCols = stack(view.after);
    var top = MARGIN + HEAD;
    var colHeight = function (n, h) { return n ? n * (h + ROW_GAP) - ROW_GAP : 0; };
    var layersHeight = 0;
    columns.forEach(function (c) { layersHeight = Math.max(layersHeight, colHeight(c.length, CARD_H)); });
    var perRow = Math.max(columns.length, Math.min(loose.length, 4));
    var gridRows = loose.length ? Math.ceil(loose.length / perRow) : 0;
    var innerHeight = layersHeight + (layersHeight && gridRows ? LAYER_GAP / 2 : 0) + colHeight(gridRows, CARD_H);
    var outsideHeight = 0;
    beforeCols.concat(afterCols).forEach(function (c) { outsideHeight = Math.max(outsideHeight, colHeight(c.length, OUT_H)); });
    var height = Math.max(innerHeight, outsideHeight, CARD_H);

    var x = MARGIN;
    function outside(cols, group) {
      cols.forEach(function (c) {
        var y = top + (height - colHeight(c.length, OUT_H)) / 2;
        c.forEach(function (i, r) { out.pos[i] = { x: x, y: y + r * (OUT_H + ROW_GAP), w: OUT_W, h: OUT_H, group: group }; });
        x += OUT_W + ROW_GAP;
      });
      x += LAYER_GAP - ROW_GAP;
    }
    if (beforeCols.length) { out.labels.push({ x: MARGIN, text: 'Outside, using ' + label(state.board) }); outside(beforeCols, 'before'); }
    var innerX = x;
    if (view.inner.length) out.labels.push({ x: innerX, text: 'Inside ' + label(state.board) });
    var layersTop = top + (height - innerHeight) / 2;
    columns.forEach(function (c, at) {
      var cx = innerX + at * (CARD_W + LAYER_GAP), y = layersTop + (layersHeight - colHeight(c.length, CARD_H)) / 2;
      c.forEach(function (i, r) { out.pos[i] = { x: cx, y: y + r * (CARD_H + ROW_GAP), w: CARD_W, h: CARD_H, group: 'inner' }; });
    });
    var gridTop = layersTop + layersHeight + (layersHeight && gridRows ? LAYER_GAP / 2 : 0);
    loose.forEach(function (i, n) {
      out.pos[i] = { x: innerX + (n % perRow) * (CARD_W + LAYER_GAP), y: gridTop + Math.floor(n / perRow) * (CARD_H + ROW_GAP), w: CARD_W, h: CARD_H, group: 'inner' };
    });
    var innerWidth = Math.max(columns.length, loose.length ? perRow : 0);
    x = innerX + (innerWidth ? innerWidth * (CARD_W + LAYER_GAP) : 0);
    if (afterCols.length) {
      out.labels.push({ x: x, text: state.board === 0 ? 'Outside, used by ' + label(0) : 'Outside, used by ' + label(state.board) });
      outside(afterCols, 'after');
    }
    x += MARGIN - LAYER_GAP;
    out.width = Math.max(x, MARGIN * 2 + CARD_W);
    out.height = top + height + MARGIN;
    return out;
  }

  function drawCard(i, box) {
    var it = items[i];
    var mark = currentStep() === i ? 'current' : null;
    var summary = it.s, mono = false;
    if (state.technical) { if (it.t) summary = it.t; else if (it.f) { summary = it.f + (it.n ? ':' + it.n : ''); mono = true; } }
    var card = el('div', {
      class: 'card', 'data-id': it.id, 'data-kind': it.k, 'data-status': statusOf(i), 'data-group': box.group,
      'data-selected': state.selected === i ? 'true' : null, 'data-mark': mark,
    }, [
      el('div', { class: 'card-head' }, [
        el('button', { type: 'button', class: 'card-main', 'aria-pressed': state.selected === i ? 'true' : 'false', on: {
          click: function () { state.selected = i; render(); },
          dblclick: function () { if (kids[i].length) openBoard(i); },
        } }, [el('span', { class: 'card-label', text: it.l })]),
        kids[i].length ? el('button', { type: 'button', class: 'btn card-open', 'aria-label': 'Open ' + it.l, text: 'Open (' + kids[i].length + ')', on: { click: function () { openBoard(i); } } }) : null,
      ]),
      el('span', { class: 'card-kind', text: [kindWord(it), it.pr, it.st ? STATUSES[it.st] || it.st : ''].filter(Boolean).join(' · ') }),
      summary && box.group === 'inner' ? el('span', { class: 'card-summary' + (mono ? ' path' : ''), 'data-technical': state.technical && it.t ? 'true' : null, text: summary }) : null,
    ]);
    place(card, box.x, box.y, box.w, box.h);
    return card;
  }

  // The path of an arrow between two cards, from the side of one to the side of the other.
  function arrowPath(a, c) {
    var ay = a.y + a.h / 2, cy = c.y + c.h / 2, sx, ex, bend;
    if (c.x >= a.x + a.w) { sx = a.x + a.w; ex = c.x; }
    else if (c.x + c.w <= a.x) { sx = a.x; ex = c.x + c.w; }
    else {
      // The two cards stand in one column: the arrow bends out on the right.
      sx = a.x + a.w; ex = c.x + c.w; bend = 48;
      return 'M' + sx + ',' + ay + ' C' + (sx + bend) + ',' + ay + ' ' + (ex + bend) + ',' + cy + ' ' + ex + ',' + cy;
    }
    var mid = (sx + ex) / 2;
    return 'M' + sx + ',' + ay + ' C' + mid + ',' + ay + ' ' + mid + ',' + cy + ' ' + ex + ',' + cy;
  }

  function drawBoard() {
    var b = state.board, view = compose(b), before = laid;
    laid = arrange(view);
    world.textContent = '';
    world.style.width = laid.width + 'px';
    world.style.height = laid.height + 'px';
    var drawing = svg('svg', { 'aria-hidden': 'true', width: laid.width, height: laid.height, viewBox: '0 0 ' + laid.width + ' ' + laid.height });
    var defs = svg('defs', {});
    var head = svg('marker', { id: 'arrow', viewBox: '0 0 10 10', refX: 9, refY: 5, markerWidth: 7, markerHeight: 7, orient: 'auto-start-reverse' });
    head.appendChild(svg('path', { d: 'M0,0 L10,5 L0,10 z', fill: 'currentColor' }));
    defs.appendChild(head); drawing.appendChild(defs);
    world.appendChild(drawing);
    view.pairs.slice(0, 600).forEach(function (p) {
      var a = laid.pos[p.from], c = laid.pos[p.to];
      if (!a || !c) return;
      var path = svg('path', {
        class: 'link', d: arrowPath(a, c), 'marker-end': 'url(#arrow)', 'data-from': items[p.from].id, 'data-to': items[p.to].id,
        'data-crosses': p.crosses ? 'true' : 'false', 'data-basis': p.inferred ? 'inferred' : 'observed', 'data-kinds': Object.keys(p.kinds).join(' '),
      });
      var tip = svg('title', {});
      tip.textContent = label(p.from) + ' → ' + label(p.to) + ': ' + partsText(p.kinds);
      path.appendChild(tip);
      drawing.appendChild(path);
    });
    laid.labels.forEach(function (l) {
      var h = el('h2', { class: 'group-label', text: l.text });
      place(h, l.x, MARGIN);
      world.appendChild(h);
    });
    if (!view.inner.length && !view.after.length) {
      var empty = el('p', { class: 'empty', text: kids[b].length ? 'The filters hide every card.' : 'Nothing inside.' });
      place(empty, MARGIN, MARGIN + HEAD);
      world.appendChild(empty);
    }
    var groups = [
      ['before', view.before, 'Outside, using ' + label(b)],
      ['inner', view.inner, 'Inside ' + label(b)],
      ['after', view.after, 'Outside, used by ' + label(b)],
    ];
    groups.forEach(function (g) {
      if (!g[1].length) return;
      world.appendChild(el('div', { class: 'cards', role: 'group', 'aria-label': g[2] }, g[1].map(function (i) { return drawCard(i, laid.pos[i]); })));
    });

    // The connections of this board as a list, for a reader who does not see the arrows.
    linksBox.textContent = '';
    if (view.pairs.length) {
      var list = el('ul', { class: 'links', 'aria-label': 'Connections on this board' });
      view.pairs.slice(0, 300).forEach(function (p) {
        list.appendChild(el('li', { 'data-from': items[p.from].id, 'data-to': items[p.to].id }, [
          label(p.from) + ' → ' + label(p.to) + ': ' + partsText(p.kinds) + (p.inferred ? ', inferred' : ''),
          p.crosses ? el('span', { class: 'cross', text: ', crosses a process boundary' }) : null,
        ]));
      });
      linksBox.appendChild(el('h2', { class: 'section-label', text: 'Connections' }));
      linksBox.appendChild(list);
    }

    // The camera: a new board opens, and a picture of a new size that the person did not move opens
    // again. Otherwise the camera stays where it is.
    var sameSize = before && before.width === laid.width && before.height === laid.height;
    if (askedCam) { cam = keepInside(askedCam); askedCam = null; }
    else if (laidBoard !== b || (!held && !sameSize)) opening();
    else cam = keepInside(cam);
    laidBoard = b;
    if (state.reveal) { state.reveal = false; reveal(state.selected); }
    apply();
  }

  // ---- the camera ----
  function viewSize() { return { w: viewport.clientWidth, h: viewport.clientHeight }; }
  function wholeZoom(v) {
    if (!v.w || !v.h) return 1;
    return Math.max(0.01, Math.min(1, (v.w - PAD * 2) / laid.width, (v.h - PAD * 2) / laid.height));
  }
  // A board opens whole when its labels stay readable, and otherwise on its left side, where the
  // cards that start the chains of arrows stand.
  function opening() {
    var v = viewSize(), k = wholeZoom(v);
    if (k >= READABLE_ZOOM) cam = { k: k, x: (v.w - laid.width * k) / 2, y: (v.h - laid.height * k) / 2 };
    else { k = OPEN_ZOOM; cam = { k: k, x: PAD, y: Math.max(PAD, (v.h - laid.height * k) / 2) }; }
    held = false;
  }
  function fit() {
    var v = viewSize(), k = clamp(wholeZoom(v), MIN_ZOOM, 1);
    cam = { k: k, x: (v.w - laid.width * k) / 2, y: (v.h - laid.height * k) / 2 };
    held = false;
    apply();
  }
  // Keeps a part of the picture in the window, so that a drag or a wheel cannot lose it.
  function keepInside(c) {
    var v = viewSize();
    if (!v.w || !v.h || !laid) return c;
    function axis(at, size, win) { var k = Math.min(KEEP, size, win); return clamp(at, k - size, win - k); }
    return { k: c.k, x: axis(c.x, laid.width * c.k, v.w), y: axis(c.y, laid.height * c.k, v.h) };
  }
  function apply() {
    world.style.transform = 'translate(' + Math.round(cam.x) + 'px, ' + Math.round(cam.y) + 'px) scale(' + cam.k + ')';
    world.setAttribute('data-detail', cam.k >= 0.8 ? 'full' : cam.k >= 0.55 ? 'compact' : 'label');
    zoomText.textContent = Math.round(cam.k * 100) + '%';
    viewport.setAttribute('data-zoom', String(Math.round(cam.k * 1000) / 1000));
    writePlaceSoon();
  }
  function pan(dx, dy) {
    if (!dx && !dy) return;
    held = true;
    cam = keepInside({ k: cam.k, x: cam.x + dx, y: cam.y + dy });
    apply();
  }
  function zoomAt(k, sx, sy) {
    var v = viewSize();
    k = clamp(k, MIN_ZOOM, MAX_ZOOM);
    if (k === cam.k) return;
    if (sx === undefined) { sx = v.w / 2; sy = v.h / 2; }
    var wx = (sx - cam.x) / cam.k, wy = (sy - cam.y) / cam.k;
    held = true;
    cam = keepInside({ k: k, x: sx - wx * k, y: sy - wy * k });
    apply();
  }
  function stepZoom(direction) {
    var k = cam.k, to = null;
    STEPS.forEach(function (s) {
      if (direction > 0 && s > k + 1e-6 && to === null) to = s;
      if (direction < 0 && s < k - 1e-6) to = s;
    });
    if (to !== null) zoomAt(to);
  }
  // Brings a card into the window without a change of the zoom.
  function reveal(i) {
    var box = laid && laid.pos[i];
    if (!box) return;
    var v = viewSize(), room = 24;
    function axis(at, win, start, length) {
      var s = at + start * cam.k, l = length * cam.k, r = Math.max(0, Math.min(room, (win - l) / 2));
      if (s < r) return at + r - s;
      if (s + l > win - r) return at - (s + l - win + r);
      return at;
    }
    cam = { k: cam.k, x: axis(cam.x, v.w, box.x, box.w), y: axis(cam.y, v.h, box.y, box.h) };
  }

  // The gestures of the canvas. A drag pans from anywhere, also from a card. A wheel pans, and a
  // wheel with the Control key zooms around the pointer, which is also what a pinch on a trackpad
  // sends. One finger pans, and two fingers pinch around their middle.
  var gesture = null, swallow = false;
  function point(x, y) { var r = viewport.getBoundingClientRect(); return { x: x - r.left - viewport.clientLeft, y: y - r.top - viewport.clientTop }; }
  function pinchFrom(g) {
    var ps = Object.keys(g.pointers).map(function (k) { return g.pointers[k]; }), a = ps[0], b = ps[1];
    var mid = point((a.x + b.x) / 2, (a.y + b.y) / 2);
    g.pinch = { distance: Math.hypot(a.x - b.x, a.y - b.y) || 1, k: cam.k, wx: (mid.x - cam.x) / cam.k, wy: (mid.y - cam.y) / cam.k };
  }
  viewport.addEventListener('pointerdown', function (e) {
    swallow = false;
    if (e.pointerType === 'mouse' && e.button !== 0) return;
    if (gesture && e.pointerType === 'touch' && Object.keys(gesture.pointers).length === 1) {
      gesture.pointers[e.pointerId] = { x: e.clientX, y: e.clientY };
      gesture.moved = true;
      pinchFrom(gesture);
      return;
    }
    gesture = { pointers: {}, start: { x: e.clientX, y: e.clientY }, moved: false, pinch: null, id: e.pointerId };
    gesture.pointers[e.pointerId] = { x: e.clientX, y: e.clientY };
  });
  viewport.addEventListener('pointermove', function (e) {
    var g = gesture, was = g && g.pointers[e.pointerId];
    if (!g || !was) return;
    if (e.pointerType === 'mouse' && !(e.buttons & 1)) { gesture = null; return; }
    var at = { x: e.clientX, y: e.clientY };
    if (g.pinch && Object.keys(g.pointers).length === 2) {
      g.pointers[e.pointerId] = at;
      var ps = Object.keys(g.pointers).map(function (k) { return g.pointers[k]; });
      var mid = point((ps[0].x + ps[1].x) / 2, (ps[0].y + ps[1].y) / 2);
      var k = clamp(g.pinch.k * Math.hypot(ps[0].x - ps[1].x, ps[0].y - ps[1].y) / g.pinch.distance, MIN_ZOOM, MAX_ZOOM);
      held = true;
      cam = keepInside({ k: k, x: mid.x - g.pinch.wx * k, y: mid.y - g.pinch.wy * k });
      apply();
      return;
    }
    if (!g.moved) {
      if (Math.hypot(at.x - g.start.x, at.y - g.start.y) < DRAG_START) return;
      g.moved = true;
      viewport.setAttribute('data-dragging', 'true');
      try { viewport.setPointerCapture(e.pointerId); } catch (err) { /* The pointer is gone. */ }
      pan(at.x - g.start.x, at.y - g.start.y);
    } else pan(at.x - was.x, at.y - was.y);
    g.pointers[e.pointerId] = at;
  });
  function release(e) {
    var g = gesture;
    if (!g || !g.pointers[e.pointerId]) return;
    delete g.pointers[e.pointerId];
    if (Object.keys(g.pointers).length) { g.pinch = null; return; }
    gesture = null;
    viewport.removeAttribute('data-dragging');
    // A drag ends with a click on what is under the pointer. That click is not a choice of the person.
    if (g.moved) { swallow = true; setTimeout(function () { swallow = false; }, 300); writePlace(); }
  }
  viewport.addEventListener('pointerup', release);
  viewport.addEventListener('pointercancel', release);
  viewport.addEventListener('click', function (e) { if (swallow) { swallow = false; e.preventDefault(); e.stopPropagation(); } }, true);
  viewport.addEventListener('dblclick', function (e) { if (swallow) { e.preventDefault(); e.stopPropagation(); } }, true);
  viewport.addEventListener('wheel', function (e) {
    e.preventDefault();
    if (e.ctrlKey || e.metaKey) {
      var at = point(e.clientX, e.clientY);
      zoomAt(cam.k * Math.exp(-e.deltaY * (e.deltaMode ? 0.05 : 0.0015)), at.x, at.y);
      return;
    }
    var unit = e.deltaMode === 1 ? 16 : e.deltaMode === 2 ? viewport.clientHeight : 1;
    var dx = e.deltaX * unit, dy = e.deltaY * unit;
    if (e.shiftKey && !dx) { dx = dy; dy = 0; }
    pan(-dx, -dy);
  }, { passive: false });
  // The browser still scrolls a hidden overflow to show a card that gets the focus. That scroll
  // becomes a move of the camera.
  viewport.addEventListener('scroll', function () {
    var dx = viewport.scrollLeft, dy = viewport.scrollTop;
    if (!dx && !dy) return;
    viewport.scrollLeft = 0; viewport.scrollTop = 0;
    pan(-dx, -dy);
  });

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
    fact('Status', it.st ? STATUSES[it.st] || it.st : '');
    fact('Path', it.f ? it.f + (it.n ? ':' + it.n : '') : '', 'path');
    fact('Files', it.fc && it.k !== 'file' && it.k !== 'symbol' ? String(it.fc) : '');
    box.appendChild(facts);
    if (it.s) box.appendChild(el('p', { text: it.s }));
    if (state.technical && it.t) box.appendChild(el('p', { class: 'technical' }, [el('b', { text: 'In developer terms:' }), ' ' + it.t]));
    if (it.no && it.no.length) box.appendChild(el('ul', { class: 'notes', 'aria-label': 'Notes' }, it.no.map(function (n) { return el('li', { text: n }); })));
    var defs = it.k === 'file' ? kids[i].filter(function (x) { return items[x].k === 'symbol'; }) : [];
    if (kids[i].length && i !== state.board) box.appendChild(el('p', {}, [el('button', { type: 'button', class: 'btn', text: 'Open (' + kids[i].length + ')', on: { click: function () { openBoard(i); } } })]));
    if (defs.length) {
      box.appendChild(el('h3', { text: 'Definitions (' + defs.length + ')' }));
      box.appendChild(el('div', { class: 'list', role: 'list', 'aria-label': 'Definitions' }, defs.slice(0, 60).map(function (x) {
        var d = items[x];
        return el('div', { role: 'listitem' }, [el('button', { type: 'button', on: { click: function () { goTo(x); } } }, [
          el('span', { text: d.l }), el('small', { text: [d.d || KINDS.symbol, d.n ? 'line ' + d.n : ''].filter(Boolean).join(' · ') }),
        ])]);
      })));
    }
    // What the item uses and what uses it, each by its card on the nearest board above the item.
    if (i > 0) {
      var uses = {}, usedBy = {};
      links.forEach(function (l) {
        if (!kindShown(l[2])) return;
        var a = inside(l[0], i), c = inside(l[1], i);
        if (a && !c) uses[near(l[1])] = true;
        if (c && !a) usedBy[near(l[0])] = true;
      });
      relation('Uses', uses);
      relation('Used by', usedBy);
    }
    function near(x) {
      for (var up = items[i].p; up >= 0; up = items[up].p) {
        var c = cardOf(x, up);
        if (c >= 0) return inside(i, c) ? -1 : c;
      }
      return -1;
    }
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
      section('Flows', data.flows.map(function (f, at) {
        return el('button', { type: 'button', on: { click: function () { play('flow', f.t, f.steps, at); } } }, [el('span', { text: f.t }), el('small', { text: plural(f.steps.length, 'step') })]);
      }), true);
    }
    if ((data.screens || []).length) {
      section('Screens', data.screens.map(function (s, at) {
        return el('button', { type: 'button', on: { click: function () { if (s.w && s.w.length) play('screen', s.l, s.w, at); else goTo(s.i); } } },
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
    if (typing || e.ctrlKey || e.metaKey || e.altKey) return;
    var onMap = viewport.contains(e.target);
    if ((e.key === 'ArrowRight' || e.key === 'ArrowLeft') && state.play) { e.preventDefault(); stepBy(e.key === 'ArrowRight' ? 1 : -1); }
    else if (onMap && /^Arrow/.test(e.key)) {
      e.preventDefault();
      pan(e.key === 'ArrowLeft' ? 64 : e.key === 'ArrowRight' ? -64 : 0, e.key === 'ArrowUp' ? 64 : e.key === 'ArrowDown' ? -64 : 0);
    }
    else if (e.key === '+' || e.key === '=') { e.preventDefault(); stepZoom(1); }
    else if (e.key === '-' || e.key === '_') { e.preventDefault(); stepZoom(-1); }
    else if (e.key === '0') { e.preventDefault(); fit(); }
    else if (e.key === 'Escape') { if (state.play) stopPlay(); else if (state.selected >= 0) { state.selected = -1; render(); } }
    else if (e.key === 'Backspace' && state.board > 0) { e.preventDefault(); openBoard(Math.max(0, items[state.board].p)); }
  });
  // A new size of the window fits a board that the person did not move, and keeps the camera of one that they did.
  var waiting = 0;
  window.addEventListener('resize', function () {
    cancelAnimationFrame(waiting);
    waiting = requestAnimationFrame(function () {
      if (!laid) return;
      if (held) cam = keepInside(cam); else opening();
      apply();
    });
  });
  // An address that another place was pasted into, or a step back in the history, opens that place.
  window.addEventListener('hashchange', function () {
    if (location.hash.slice(1) === written) return;
    readPlace(location.hash);
    render();
  });
  readPlace(location.hash);
  render();
})();
