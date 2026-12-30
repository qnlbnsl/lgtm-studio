import{r as e}from"./rolldown-runtime.js";var t=e({renderPage:()=>o}),n=()=>({shell:`<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta http-equiv="Content-Security-Policy" content="{{.Policy}}">
<meta name="referrer" content="no-referrer">
<title>{{.Title}}</title>
<style>{{.Style}}</style>
</head>
<body>
<div id="app"></div>
<svg id="architecture-svg" hidden aria-hidden="true"></svg>
<script type="application/json" id="architecture-data">{{.Data}}<\/script>
<script>{{.Script}}<\/script>
</body>
</html>
`,style:`:root {
  --bg: #f7f7f5; --panel: #ffffff; --ink: #1d1d1b; --muted: #5d5d58; --line: #d8d8d2; --accent: #2f5fb3;
  --accent-soft: #e4ecfa; --cross: #b4562a; --warn: #9a6a00; --bad: #b3261e; --mark: #fff2c2;
  color-scheme: light dark;
}
@media (prefers-color-scheme: dark) {
  :root {
    --bg: #161615; --panel: #1f1f1d; --ink: #ecece8; --muted: #a5a59d; --line: #3a3a36; --accent: #8fb0ef;
    --accent-soft: #23304a; --cross: #e6946b; --warn: #e2b54a; --bad: #f08a82; --mark: #4a4120;
  }
}
* { box-sizing: border-box; }
html, body { margin: 0; background: var(--bg); color: var(--ink); }
body { font: 15px/1.5 system-ui, -apple-system, "Segoe UI", Roboto, sans-serif; }
button { font: inherit; color: inherit; }
h1, h2, h3 { line-height: 1.25; margin: 0; }
h1 { font-size: 1.35rem; }
h2 { font-size: 1.05rem; }
h3 { font-size: .95rem; }
ul, ol { margin: 0; padding: 0; list-style: none; }
code, .path { font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace; font-size: .85em; overflow-wrap: anywhere; }
.muted { color: var(--muted); }
.btn { border: 1px solid var(--line); background: var(--panel); border-radius: 6px; padding: 4px 10px; cursor: pointer; }
.btn:hover { border-color: var(--accent); }
.btn[aria-pressed="true"] { background: var(--accent-soft); border-color: var(--accent); }
.btn:disabled { opacity: .5; cursor: default; }
:focus-visible { outline: 2px solid var(--accent); outline-offset: 2px; }

.top { display: flex; flex-wrap: wrap; gap: 8px 16px; align-items: flex-start; justify-content: space-between; padding: 12px 16px; border-bottom: 1px solid var(--line); background: var(--panel); }
.top-text { min-width: 0; flex: 1 1 320px; }
.top-text p { margin: 2px 0 0; }
.top-tools { display: flex; flex-wrap: wrap; gap: 8px; align-items: center; }
.search { position: relative; }
.search input { width: min(320px, 80vw); padding: 5px 10px; border: 1px solid var(--line); border-radius: 6px; background: var(--bg); color: var(--ink); font: inherit; }
.hits { position: absolute; right: 0; top: calc(100% + 4px); z-index: 5; width: min(420px, 92vw); max-height: 60vh; overflow: auto; background: var(--panel); border: 1px solid var(--line); border-radius: 8px; box-shadow: 0 6px 24px rgba(0,0,0,.18); }
.hits button { display: block; width: 100%; text-align: left; border: 0; background: none; padding: 6px 10px; cursor: pointer; }
.hits button:hover, .hits button:focus-visible { background: var(--accent-soft); }
.hits small { display: block; color: var(--muted); }
.hits p { margin: 0; padding: 8px 10px; }

.layout { display: grid; grid-template-columns: minmax(0, 1fr) minmax(260px, 340px); gap: 0; min-height: calc(100vh - 70px); }
@media (max-width: 760px) { .layout { grid-template-columns: minmax(0, 1fr); } }
.main { padding: 12px 16px; min-width: 0; }
.side { border-left: 1px solid var(--line); background: var(--panel); padding: 12px 16px; display: flex; flex-direction: column; gap: 16px; min-width: 0; }
@media (max-width: 760px) { .side { border-left: 0; border-top: 1px solid var(--line); } }

.crumbs { display: flex; flex-wrap: wrap; gap: 4px; align-items: center; margin-bottom: 10px; }
.crumbs button { border: 0; background: none; padding: 2px 4px; cursor: pointer; color: var(--accent); }
.crumbs button[aria-current="page"] { color: var(--ink); font-weight: 600; cursor: default; }
.crumbs span[aria-hidden] { color: var(--muted); }

.player { border: 1px solid var(--accent); background: var(--accent-soft); border-radius: 8px; padding: 10px 12px; margin-bottom: 12px; }
.player-head { display: flex; flex-wrap: wrap; gap: 8px; align-items: center; justify-content: space-between; }
.player-tools { display: flex; gap: 6px; }
.player p { margin: 6px 0 0; }
.player .cross { color: var(--cross); font-weight: 600; }
.player ul { margin-top: 4px; }

.board-tools { display: flex; flex-wrap: wrap; gap: 8px; align-items: center; justify-content: space-between; margin-bottom: 8px; }
.zoom { display: flex; gap: 4px; align-items: center; }
.zoom .num { min-width: 3.2em; text-align: center; font-variant-numeric: tabular-nums; color: var(--muted); font-size: .9rem; }
.filter { position: relative; }
.filter .count { margin-left: 6px; background: var(--accent); color: var(--panel); border-radius: 9px; padding: 0 6px; font-size: .75rem; }
.filter-pop { position: absolute; right: 0; top: calc(100% + 4px); z-index: 6; width: min(300px, 86vw); max-height: 70vh; overflow: auto; background: var(--panel); border: 1px solid var(--line); border-radius: 8px; padding: 8px 12px; box-shadow: 0 6px 24px rgba(0,0,0,.18); }
.filter-pop[hidden] { display: none; }
.filter-pop fieldset { border: 0; margin: 0 0 8px; padding: 0; }
.filter-pop legend { font-size: .8rem; text-transform: uppercase; letter-spacing: .04em; color: var(--muted); padding: 0; margin-bottom: 2px; }
.filter-pop label { display: flex; gap: 8px; align-items: center; padding: 2px 0; cursor: pointer; }

.viewport { position: relative; overflow: hidden; height: clamp(300px, 64vh, 760px); border: 1px solid var(--line); border-radius: 8px; background: var(--bg); touch-action: none; cursor: grab; }
.viewport[data-dragging] { cursor: grabbing; }
.viewport[data-dragging] .card { pointer-events: none; }
.world { position: absolute; left: 0; top: 0; transform-origin: 0 0; }
.world > svg { position: absolute; left: 0; top: 0; color: var(--muted); pointer-events: none; overflow: visible; }
.world .group-label, .world .empty { position: absolute; margin: 0; white-space: nowrap; }
.group-label { font-size: .8rem; text-transform: uppercase; letter-spacing: .04em; color: var(--muted); margin: 14px 0 6px; }
.section-label { font-size: .8rem; text-transform: uppercase; letter-spacing: .04em; color: var(--muted); margin: 14px 0 6px; }
.card { position: absolute; z-index: 1; background: var(--panel); border: 1px solid var(--line); border-radius: 8px; padding: 6px 10px; display: flex; flex-direction: column; gap: 2px; overflow: hidden; }
.card[data-group="before"], .card[data-group="after"] { border-style: dashed; }
.card[data-selected="true"] { border-color: var(--accent); box-shadow: 0 0 0 2px var(--accent-soft); }
.card[data-mark="current"] { background: var(--mark); border-color: var(--accent); }
.card-head { display: flex; gap: 6px; align-items: flex-start; min-width: 0; }
.card-main { flex: 1 1 auto; border: 0; background: none; padding: 0; text-align: left; cursor: pointer; min-width: 0; }
.card-label { display: block; font-weight: 600; font-size: .9rem; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
.card-kind { font-size: .72rem; color: var(--muted); white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
.card-summary { font-size: .78rem; color: var(--muted); display: -webkit-box; -webkit-line-clamp: 2; -webkit-box-orient: vertical; overflow: hidden; }
.card-open { flex: 0 0 auto; font-size: .72rem; padding: 1px 6px; }
.world[data-detail="compact"] .card-summary { display: none; }
.world[data-detail="label"] .card-summary, .world[data-detail="label"] .card-kind { display: none; }
.world[data-detail="label"] .card-label { font-size: 1.2rem; white-space: normal; }
.link { stroke: var(--muted); stroke-width: 1.4; fill: none; opacity: .75; }
.link[data-crosses="true"] { stroke: var(--cross); stroke-width: 2; opacity: .9; }
.link[data-basis="inferred"] { stroke-dasharray: 5 4; }
.link[data-near="true"] { stroke: var(--accent); opacity: 1; }
.link[data-selected="true"] { stroke: var(--accent); stroke-width: 3; opacity: 1; }
.link-hit { stroke: transparent; stroke-width: 14; fill: none; pointer-events: stroke; cursor: pointer; }
.world .group-label.clip { overflow: hidden; text-overflow: ellipsis; }
.card-flag { color: var(--cross); font-weight: 600; }
.card[data-changed] { border-left: 3px solid var(--cross); }
.card-note { color: var(--ink); }
.links .link-row { border: 0; background: none; padding: 0; text-align: left; cursor: pointer; width: 100%; }
.links .link-row[aria-pressed="true"] { color: var(--accent); font-weight: 600; }
.status { margin: 4px 0 0; font-size: .85rem; min-height: 1.2em; }
.menu { position: fixed; z-index: 20; min-width: 180px; background: var(--panel); border: 1px solid var(--line); border-radius: 8px; padding: 4px; box-shadow: 0 6px 24px rgba(0,0,0,.2); display: flex; flex-direction: column; }
.menu-item { border: 0; background: none; text-align: left; padding: 6px 10px; border-radius: 6px; cursor: pointer; }
.menu-item:hover, .menu-item:focus-visible { background: var(--accent-soft); }
.copy-area { position: fixed; left: -9999px; top: 0; width: 1px; height: 1px; opacity: 0; }
.recent-tools { display: flex; flex-wrap: wrap; gap: 8px 12px; align-items: center; }
.switch-row { display: inline-flex; gap: 8px; align-items: center; }
.switch { position: relative; width: 34px; height: 20px; border-radius: 10px; border: 1px solid var(--line); background: var(--bg); padding: 0; cursor: pointer; flex: 0 0 auto; }
.switch::after { content: ""; position: absolute; top: 2px; left: 2px; width: 14px; height: 14px; border-radius: 50%; background: var(--muted); }
.switch[aria-checked="true"] { background: var(--accent); border-color: var(--accent); }
.switch[aria-checked="true"]::after { left: 16px; background: var(--panel); }
.work { border-left: 3px solid var(--line); padding-left: 8px; margin-top: 8px; }
.work h3 { margin: 0 0 2px; font-size: .9rem; }
.work-line { margin: 2px 0 0; font-size: .88rem; }
.details .singles li { padding: 3px 0; border-bottom: 1px solid var(--line); font-size: .88rem; }
.details .singles small { display: block; color: var(--muted); }
.details .change-note { border-left: 3px solid var(--cross); padding-left: 8px; }
.details .technical { border-left: 3px solid var(--line); padding-left: 8px; }
.links { margin-top: 6px; }
.links li { padding: 3px 0; border-bottom: 1px solid var(--line); font-size: .9rem; }
.links li .cross { color: var(--cross); }
.empty { color: var(--muted); padding: 12px 0; }

.details dl { margin: 8px 0 0; display: grid; grid-template-columns: auto minmax(0, 1fr); gap: 2px 10px; font-size: .9rem; }
.details dt { color: var(--muted); }
.details dd { margin: 0; overflow-wrap: anywhere; }
.details p { margin: 6px 0 0; }
.details h3 { margin: 10px 0 4px; }
.details .notes li { border-left: 3px solid var(--accent); padding-left: 8px; margin-top: 6px; }
.section summary { cursor: pointer; list-style-position: inside; }
.section summary h2 { display: inline; }
.list { display: flex; flex-direction: column; gap: 4px; margin-top: 6px; }
.list button { text-align: left; border: 1px solid var(--line); background: var(--bg); border-radius: 6px; padding: 5px 8px; cursor: pointer; width: 100%; }
.list button:hover { border-color: var(--accent); }
.list small { display: block; color: var(--muted); }
.finding { border-left: 3px solid var(--warn); padding: 2px 0 2px 8px; }
.finding[data-severity="3"] { border-left-color: var(--bad); }
.finding p { margin: 2px 0 0; font-size: .9rem; }
@media (prefers-reduced-motion: no-preference) { .card { transition: background-color .15s, border-color .15s; } }
@media (max-width: 760px) { .viewport { height: clamp(280px, 58vh, 560px); } }
.list .recent-tools .btn { width: auto; }
.list .switch { width: 34px; padding: 0; border-radius: 10px; background: var(--bg); }
.list .switch[aria-checked="true"] { background: var(--accent); }
`,script:`// The viewer of an exported Architecture map. It reads the data of the page and draws the boards on a
// canvas that pans and zooms, with the filters, the switch for technical detail, the definitions of
// a file, the search, the details, the tour and the flows. When the page holds the recent work, it
// groups the changed files by task, opens the Recent work board, and has the switch of the
// highlights. An arrow can be chosen to read its connections, the arrow keys move between the
// cards, and a context menu offers the actions that need no server. It keeps the place of the
// person in the fragment of the address, so a reload or a copy of the address opens the same place.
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

  // The recent work: the tasks, and the changes grouped under their task as the board groups them, with
  // the changes that no task explains last. changed counts the changes inside each item.
  var work = data.work || [];
  var changed = items.map(function () { return 0; });
  var groups = [];
  if (contents.recent) {
    var other = { w: null, changes: [] };
    groups = work.map(function (w) { return { w: w, changes: [] }; });
    (data.changes || []).forEach(function (c) {
      ((c.w && groups[c.w - 1]) || other).changes.push(c);
      if (c.i >= 0 && c.i < items.length) for (var x = c.i; x >= 0; x = items[x].p) changed[x]++;
    });
    groups = groups.filter(function (g) { return g.changes.length; }).concat(other.changes.length ? [other] : []);
  }
  var RECENT_CARDS = 48;

  // board is the item whose board is drawn, and recent is true while the Recent work board stands in
  // its place. link is the chosen arrow, as the numbers of its two cards. cursor is the card that
  // the arrow keys move from.
  var state = { board: 0, selected: -1, link: null, cursor: -1, recent: false, highlights: true, play: null, hits: null, hiddenKinds: [], hiddenStatuses: [], technical: false, reveal: false };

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
  function groupTitle(g) { return g.w ? 'Task ' + g.w.l + (g.w.t ? ': ' + g.w.t : '') : 'Other changes'; }
  // The change note of a card, its own sentence about its change, while the highlights are on.
  function noteOf(i) { return contents.recent && state.highlights && items[i].w ? items[i].cn || '' : ''; }
  function taskOf(i) { var w = items[i].w; return w && work[w - 1] ? work[w - 1].id : ''; }
  function recentIds() {
    var seen = {}, out = [];
    groups.forEach(function (g) { g.changes.forEach(function (c) { if (c.i > 0 && c.i < items.length && !seen[c.i]) { seen[c.i] = true; out.push(c.i); } }); });
    return out.slice(0, RECENT_CARDS);
  }
  // A card stays on the board while its status is shown, or while it is chosen or the current step.
  function cardShown(i) { return state.hiddenStatuses.indexOf(statusOf(i)) < 0 || i === state.selected || i === currentStep(); }

  // ---- places ----
  function goTo(i, keepPlay) {
    if (i < 0 || i >= items.length) return;
    var board = kids[i].length && (state.board === i || i === 0) ? i : Math.max(0, items[i].p);
    if (board !== state.board || state.recent) { state.board = board; state.recent = false; held = false; }
    state.selected = i === 0 ? -1 : i;
    state.link = null;
    state.reveal = true;
    if (!keepPlay) state.play = null;
    render();
  }
  function openBoard(i) {
    state.board = i; state.selected = -1; state.link = null; state.recent = false; held = false;
    render();
  }
  function openRecent(on) {
    state.recent = on; state.selected = -1; state.link = null; held = false;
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
    if (board !== state.board || state.recent) { state.board = board; state.recent = false; held = false; }
    state.selected = step.i > 0 ? step.i : -1;
    state.link = null;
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
    if (state.recent) q.set('rw', '1');
    if (state.selected >= 0) q.set('item', items[state.selected].id);
    if (state.link) { q.set('lf', items[state.link.from].id); q.set('lt', items[state.link.to].id); }
    if (!state.highlights) q.set('hc', '0');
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
    var lf = byId[q.get('lf') || ''], lt = byId[q.get('lt') || ''];
    state.link = lf !== undefined && lt !== undefined && lf !== lt ? { from: lf, to: lt } : null;
    if (state.link) state.selected = -1;
    state.recent = q.get('rw') === '1' && contents.recent && recentIds().length > 0;
    state.highlights = q.get('hc') !== '0';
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
  var recentBox = el('div');
  // A statement after an action of the context menu, such as a copied name.
  var statusLine = el('p', { class: 'status muted', role: 'status', 'aria-live': 'polite' });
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
  main.appendChild(recentBox);
  main.appendChild(toolbar);
  main.appendChild(viewport);
  main.appendChild(statusLine);
  main.appendChild(linksBox);

  // ---- drawing ----
  function render() {
    // The card with the focus keeps it, although the board is drawn again.
    var active = document.activeElement, focusId = null;
    if (active && active.classList && active.classList.contains('card-main') && world.contains(active)) focusId = active.closest('.card').getAttribute('data-id');
    closeMenu(false);
    crumbsBox.textContent = '';
    playerBox.textContent = '';
    recentBox.textContent = '';
    side.textContent = '';
    drawCrumbs();
    if (state.play) drawPlayer();
    if (state.recent) drawRecentStrip();
    drawFilters();
    drawBoard();
    drawDetails();
    drawLists();
    writePlace();
    if (focusId !== null && byId[focusId] !== undefined) focusCard(byId[focusId]);
  }

  function drawRecentStrip() {
    var count = recentIds().length;
    recentBox.appendChild(el('section', { class: 'player recent-strip', role: 'region', 'aria-label': 'Recent work board' }, [
      el('div', { class: 'player-head' }, [
        el('h2', { text: 'Recent work board' }),
        el('div', { class: 'player-tools' }, [el('button', { type: 'button', class: 'btn', text: 'Close', on: { click: function () { openRecent(false); } } })]),
      ]),
      el('p', { text: 'Recent work: ' + plural(count, 'changed file') + ', grouped by task.' }),
    ]));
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

  // gathers one link of the data into the arrow between two cards.
  function addPair(pairs, a, c, l, n) {
    if (a < 0 || c < 0 || a === c) return;
    var key = a + '>' + c;
    var pair = pairs[key] || (pairs[key] = { from: a, to: c, kinds: {}, crosses: false, inferred: true, links: [] });
    pair.kinds[l[2]] = (pair.kinds[l[2]] || 0) + (l[3] || 1);
    pair.links.push(n);
    if (l[4]) pair.crosses = true;
    if (!l[5]) pair.inferred = false;
  }

  // The Recent work board holds the changed files together, grouped by the task that explains them,
  // with the arrows between them.
  function composeRecent() {
    var ids = recentIds().filter(cardShown), on = {}, pairs = {};
    ids.forEach(function (i) { on[i] = true; });
    function card(x) { for (; x >= 0; x = items[x].p) if (on[x]) return x; return -1; }
    links.forEach(function (l, n) { if (kindShown(l[2])) addPair(pairs, card(l[0]), card(l[1]), l, n); });
    var placed = {}, columns = [];
    groups.forEach(function (g) {
      var list = [];
      g.changes.forEach(function (c) { if (on[c.i] && !placed[c.i]) { placed[c.i] = true; list.push(c.i); } });
      if (list.length) columns.push({ title: groupTitle(g), ids: list });
    });
    return { inner: ids, before: [], after: [], pairs: Object.keys(pairs).map(function (k) { return pairs[k]; }), groups: columns };
  }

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
    links.forEach(function (l, n) {
      if (!kindShown(l[2])) return;
      var a = cardOf(l[0], b), c = cardOf(l[1], b);
      if (b > 0) {
        if (a >= 0 && c < 0 && !inside(l[1], b)) { c = neighbour(l[1]); if (c >= 0) uses[c] = (uses[c] || 0) + (l[3] || 1); }
        else if (c >= 0 && a < 0 && !inside(l[0], b)) { a = neighbour(l[0]); if (a >= 0) usedBy[a] = (usedBy[a] || 0) + (l[3] || 1); }
      }
      addPair(pairs, a, c, l, n);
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
    if (view.groups) return arrangeGroups(view.groups);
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

  // The Recent work board: one column for each task, in the order of the list, and a long group goes
  // on in the next column.
  function arrangeGroups(list) {
    var out = { pos: {}, labels: [], width: 0, height: 0 }, x = MARGIN, top = MARGIN + HEAD, rows = 0;
    list.forEach(function (g) {
      var cols = Math.ceil(g.ids.length / MAX_ROWS);
      out.labels.push({ x: x, w: cols * (CARD_W + LAYER_GAP) - LAYER_GAP, text: g.title });
      g.ids.forEach(function (i, n) {
        out.pos[i] = { x: x + Math.floor(n / MAX_ROWS) * (CARD_W + LAYER_GAP), y: top + (n % MAX_ROWS) * (CARD_H + ROW_GAP), w: CARD_W, h: CARD_H, group: 'inner' };
      });
      rows = Math.max(rows, Math.min(MAX_ROWS, g.ids.length));
      x += cols * (CARD_W + LAYER_GAP);
    });
    out.width = Math.max(x - LAYER_GAP + MARGIN, MARGIN * 2 + CARD_W);
    out.height = top + Math.max(1, rows) * (CARD_H + ROW_GAP) - ROW_GAP + MARGIN;
    return out;
  }

  function drawCard(i, box, tabStop) {
    var it = items[i];
    var mark = currentStep() === i ? 'current' : null;
    var summary = it.s, mono = false;
    if (state.technical) { if (it.t) summary = it.t; else if (it.f) { summary = it.f + (it.n ? ':' + it.n : ''); mono = true; } }
    var note = noteOf(i), count = contents.recent && state.highlights ? changed[i] : 0;
    var summaryNode = state.recent && note
      ? el('span', { class: 'card-summary card-note', 'data-change-note': '', text: note })
      : summary && box.group === 'inner' ? el('span', { class: 'card-summary' + (mono ? ' path' : ''), 'data-technical': state.technical && it.t ? 'true' : null, text: summary }) : null;
    var card = el('div', {
      class: 'card', 'data-id': it.id, 'data-kind': it.k, 'data-status': statusOf(i), 'data-group': box.group,
      'data-selected': state.selected === i ? 'true' : null, 'data-mark': mark, 'data-changed': count ? String(count) : null,
      'data-change-task': note ? taskOf(i) : null,
    }, [
      el('div', { class: 'card-head' }, [
        el('button', { type: 'button', class: 'card-main', tabindex: i === tabStop ? '0' : '-1', 'aria-pressed': state.selected === i ? 'true' : 'false',
          title: note ? 'Change: ' + note : null, on: {
            click: function () { state.selected = i; state.link = null; state.cursor = i; render(); },
            dblclick: function () { if (kids[i].length) openBoard(i); },
            focus: function () { state.cursor = i; },
          } }, [el('span', { class: 'card-label', text: it.l })]),
        kids[i].length ? el('button', { type: 'button', class: 'btn card-open', tabindex: '-1', 'aria-label': 'Open ' + it.l, text: 'Open (' + kids[i].length + ')', on: { click: function () { openBoard(i); } } }) : null,
      ]),
      el('span', { class: 'card-kind' }, [
        [kindWord(it), it.pr, it.st ? STATUSES[it.st] || it.st : ''].filter(Boolean).join(' · '),
        count ? el('span', { class: 'card-flag', title: plural(count, 'recent change'), text: ' · ' + count + ' changed' }) : null,
      ]),
      summaryNode,
    ]);
    place(card, box.x, box.y, box.w, box.h);
    return card;
  }

  // The routes of the arrows of a board. Each arrow leaves one side of a card and reaches a side of
  // another. The ends on one side of a card are spread along it in the order of the cards at their
  // other ends, so that several arrows that leave or reach one card fan out. The two arrows of a
  // reciprocal pair, A to B and B to A, take two lanes: between two columns, one bends to each side of
  // the line between the cards, and inside one column, one bends further out than the other.
  var LANE = 20, BEND = 44, OUTER_BEND = 80;
  function routeArrows(pairs, pos) {
    var both = {}, sides = {};
    pairs.forEach(function (p) { both[p.from + '>' + p.to] = true; });
    function end(card, side, other, route, role, seq) {
      var box = pos[card], list = sides[card + side] || (sides[card + side] = { box: box, ends: [] });
      var oy = other.y + other.h / 2, below = oy > box.y + box.h / 2;
      // Inside one column, the outer lane takes the outer end on both cards.
      var order = route.kind === 'column' ? route.lane * (below ? -1 : 1) : route.lane;
      list.ends.push({ oy: oy, order: order, seq: seq, route: route, role: role });
    }
    var routes = pairs.map(function (p, n) {
      var a = pos[p.from], c = pos[p.to];
      if (!a || !c) return null;
      var kind = c.x >= a.x + a.w ? 'right' : c.x + c.w <= a.x ? 'left' : 'column';
      var route = { a: a, c: c, kind: kind, lane: both[p.to + '>' + p.from] ? (p.from < p.to ? -1 : 1) : 0, sy: 0, ey: 0 };
      end(p.from, kind === 'left' ? 'l' : 'r', c, route, 'sy', n);
      end(p.to, kind === 'right' ? 'l' : 'r', a, route, 'ey', n);
      return route;
    });
    Object.keys(sides).forEach(function (key) {
      var side = sides[key], list = side.ends;
      list.sort(function (x, y) { return x.oy - y.oy || x.order - y.order || x.seq - y.seq; });
      list.forEach(function (e, n) { e.route[e.role] = side.box.y + side.box.h * (n + 0.5) / list.length; });
    });
    return routes;
  }

  // The path of an arrow along its route, from the side of one card to the side of the other.
  function arrowPath(r) {
    var a = r.a, c = r.c, sy = r.sy, ey = r.ey, sx, ex;
    function at(x, y) { return Math.round(x * 10) / 10 + ',' + Math.round(y * 10) / 10; }
    if (r.kind === 'column') {
      // The two cards stand in one column: the arrow bends out on the right.
      var bend = r.lane > 0 ? OUTER_BEND : BEND;
      sx = a.x + a.w; ex = c.x + c.w;
      return 'M' + at(sx, sy) + ' C' + at(sx + bend, sy) + ' ' + at(ex + bend, ey) + ' ' + at(ex, ey);
    }
    if (r.kind === 'right') { sx = a.x + a.w; ex = c.x; } else { sx = a.x; ex = c.x + c.w; }
    var mid = (sx + ex) / 2, ox = 0, oy = 0;
    if (r.lane) {
      // A lane moves the middle of the curve across the line between its ends, downwards for the lane +1.
      var dx = ex - sx, dy = ey - sy, len = Math.sqrt(dx * dx + dy * dy) || 1;
      ox = r.lane * LANE * (dx < 0 ? dy : -dy) / len;
      oy = r.lane * LANE * Math.abs(dx) / len;
    }
    return 'M' + at(sx, sy) + ' C' + at(mid + ox, sy + oy) + ' ' + at(mid + ox, ey + oy) + ' ' + at(ex, ey);
  }

  // pairOf is the arrow between two cards of the drawn board, or null.
  function pairOf(link) {
    if (!link || !shown) return null;
    for (var n = 0; n < shown.pairs.length; n++) if (shown.pairs[n].from === link.from && shown.pairs[n].to === link.to) return shown.pairs[n];
    return null;
  }
  function chooseLink(p) { state.link = { from: p.from, to: p.to }; state.selected = -1; render(); }
  function linkTitle(p) { return label(p.from) + ' → ' + label(p.to); }

  var shown = null;
  function drawBoard() {
    var b = state.board, view = state.recent ? composeRecent() : compose(b), before = laid;
    shown = view;
    laid = arrange(view);
    if (state.link && !pairOf(state.link)) state.link = null;
    var order = view.before.concat(view.inner, view.after);
    var tabStop = [state.cursor, state.selected].filter(function (i) { return laid.pos[i]; })[0];
    if (tabStop === undefined) tabStop = order.length ? order[0] : -1;
    world.textContent = '';
    world.style.width = laid.width + 'px';
    world.style.height = laid.height + 'px';
    var drawing = svg('svg', { 'aria-hidden': 'true', width: laid.width, height: laid.height, viewBox: '0 0 ' + laid.width + ' ' + laid.height });
    var defs = svg('defs', {});
    var head = svg('marker', { id: 'arrow', viewBox: '0 0 10 10', refX: 9, refY: 5, markerWidth: 7, markerHeight: 7, orient: 'auto-start-reverse' });
    head.appendChild(svg('path', { d: 'M0,0 L10,5 L0,10 z', fill: 'currentColor' }));
    defs.appendChild(head); drawing.appendChild(defs);
    world.appendChild(drawing);
    // Each arrow has a wider line under it that a pointer can choose. The arrows of the chosen card
    // and the chosen arrow stand out.
    var drawn = view.pairs.slice(0, 600), routes = routeArrows(drawn, laid.pos);
    drawn.forEach(function (p, n) {
      if (!routes[n]) return;
      var d = arrowPath(routes[n]), chosen = state.link && state.link.from === p.from && state.link.to === p.to;
      var attrs = { 'data-from': items[p.from].id, 'data-to': items[p.to].id };
      var path = svg('path', {
        class: 'link', d: d, 'marker-end': 'url(#arrow)', 'data-from': attrs['data-from'], 'data-to': attrs['data-to'],
        'data-crosses': p.crosses ? 'true' : 'false', 'data-basis': p.inferred ? 'inferred' : 'observed', 'data-kinds': Object.keys(p.kinds).join(' '),
      });
      if (chosen) path.setAttribute('data-selected', 'true');
      else if (state.selected >= 0 && (p.from === state.selected || p.to === state.selected)) path.setAttribute('data-near', 'true');
      var tip = svg('title', {});
      tip.textContent = linkTitle(p) + ': ' + partsText(p.kinds);
      var hit = svg('path', { class: 'link-hit', d: d, 'data-from': attrs['data-from'], 'data-to': attrs['data-to'] });
      hit.appendChild(tip);
      hit.addEventListener('click', function () { chooseLink(p); });
      drawing.appendChild(path);
      drawing.appendChild(hit);
    });
    laid.labels.forEach(function (l) {
      var h = el('h2', { class: 'group-label' + (l.w ? ' clip' : ''), text: l.text, title: l.w ? l.text : null });
      place(h, l.x, MARGIN, l.w);
      world.appendChild(h);
    });
    if (!view.inner.length && !view.after.length) {
      var empty = el('p', { class: 'empty', text: state.recent || kids[b].length ? 'The filters hide every card.' : 'Nothing inside.' });
      place(empty, MARGIN, MARGIN + HEAD);
      world.appendChild(empty);
    }
    var cardGroups = view.groups ? view.groups.map(function (g) { return ['inner', g.ids, g.title]; }) : [
      ['before', view.before, 'Outside, using ' + label(b)],
      ['inner', view.inner, 'Inside ' + label(b)],
      ['after', view.after, 'Outside, used by ' + label(b)],
    ];
    cardGroups.forEach(function (g) {
      if (!g[1].length) return;
      world.appendChild(el('div', { class: 'cards', role: 'group', 'aria-label': g[2] }, g[1].map(function (i) { return drawCard(i, laid.pos[i], tabStop); })));
    });

    // The connections of this board as a list, for a reader who does not see the arrows.
    linksBox.textContent = '';
    if (view.pairs.length) {
      var list = el('ul', { class: 'links', 'aria-label': 'Connections on this board' });
      view.pairs.slice(0, 300).forEach(function (p) {
        var chosen = state.link && state.link.from === p.from && state.link.to === p.to;
        list.appendChild(el('li', { 'data-from': items[p.from].id, 'data-to': items[p.to].id }, [
          el('button', { type: 'button', class: 'link-row', 'aria-pressed': chosen ? 'true' : 'false', on: { click: function () { chooseLink(p); } } }, [
            linkTitle(p) + ': ' + partsText(p.kinds) + (p.inferred ? ', inferred' : ''),
            p.crosses ? el('span', { class: 'cross', text: ', crosses a process boundary' }) : null,
          ]),
        ]));
      });
      linksBox.appendChild(el('h2', { class: 'section-label', text: 'Connections' }));
      linksBox.appendChild(list);
    }

    // The camera: a new board opens, and a picture of a new size that the person did not move opens
    // again. Otherwise the camera stays where it is.
    var sameSize = before && before.width === laid.width && before.height === laid.height;
    if (askedCam) { cam = keepInside(askedCam); askedCam = null; }
    else if (laidBoard !== (state.recent ? -2 : b) || (!held && !sameSize)) opening();
    else cam = keepInside(cam);
    laidBoard = state.recent ? -2 : b;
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

  // The details of the chosen arrow: its two ends, how it is known, and each connection that it gathers.
  function drawLinkDetails(p) {
    var title = linkTitle(p);
    var box = el('aside', { class: 'details', 'aria-label': 'Connection ' + title });
    box.appendChild(el('h2', { text: title }));
    var facts = el('dl');
    function fact(name, value) { if (value) { facts.appendChild(el('dt', { text: name })); facts.appendChild(el('dd', { text: value })); } }
    var total = 0;
    Object.keys(p.kinds).forEach(function (k) { total += p.kinds[k]; });
    fact('Connections', String(total));
    fact('Kinds', partsText(p.kinds));
    fact('Basis', p.inferred ? 'Inferred: stated by the agent or a person' : 'Observed in the source');
    fact('Processes', p.crosses ? 'Crosses a process boundary' : '');
    box.appendChild(facts);
    box.appendChild(el('div', { class: 'list ends', role: 'list', 'aria-label': 'Ends' }, [['From', p.from], ['To', p.to]].map(function (end) {
      return el('div', { role: 'listitem' }, [el('button', { type: 'button', on: { click: function () { goTo(end[1]); } } }, [
        el('span', { text: label(end[1]) }), el('small', { text: end[0] + ' · ' + kindWord(items[end[1]]) }),
      ])]);
    })));
    box.appendChild(el('h3', { text: 'Single connections (' + p.links.length + ')' }));
    box.appendChild(el('ol', { class: 'singles', 'aria-label': 'Single connections' }, p.links.slice(0, 100).map(function (n) {
      var l = links[n];
      return el('li', {}, [
        el('span', { text: label(l[0]) + ' → ' + label(l[1]) }),
        el('small', { text: [linkName(l[2]), l[3] > 1 ? l[3] + ' times' : '', l[5] ? 'inferred' : 'observed', l[4] ? 'crosses a process boundary' : ''].filter(Boolean).join(' · ') }),
      ]);
    })));
    if (p.links.length > 100) box.appendChild(el('p', { class: 'muted', text: (p.links.length - 100) + ' more' }));
    box.appendChild(el('p', {}, [el('button', { type: 'button', class: 'btn', text: 'Close', on: { click: function () { state.link = null; render(); } } })]));
    side.appendChild(box);
  }

  function drawDetails() {
    var chosen = pairOf(state.link);
    if (chosen) { drawLinkDetails(chosen); return; }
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
    if (noteOf(i)) box.appendChild(el('p', { class: 'change-note' }, [el('b', { text: 'Recent change:' }), ' ' + noteOf(i)]));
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
  function section(name, children, open, count) {
    var box = el('details', { class: 'section', 'aria-label': name, open: name in folded ? !folded[name] : open }, [
      el('summary', {}, [el('h2', { text: name + ' (' + (count === undefined ? children.length : count) + ')' })]), el('div', { class: 'list' }, children)]);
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
    if (contents.recent && groups.length) {
      // The changes grouped under their task, with the Recent work board and the switch of the highlights.
      var tools = el('div', { class: 'recent-tools' }, [
        el('button', { type: 'button', class: 'btn', text: 'Recent work board', disabled: !recentIds().length, 'aria-pressed': state.recent ? 'true' : 'false',
          on: { click: function () { openRecent(!state.recent); } } }),
        el('span', { class: 'switch-row' }, [
          el('button', { type: 'button', class: 'switch', role: 'switch', 'aria-checked': state.highlights ? 'true' : 'false', 'aria-labelledby': 'recent-highlight',
            on: { click: function () { state.highlights = !state.highlights; render(); } } }),
          el('span', { id: 'recent-highlight', text: 'Highlight changes' }),
        ]),
      ]);
      var total = 0;
      var regions = groups.map(function (g) {
        total += g.changes.length;
        var title = groupTitle(g);
        return el('section', { class: 'work', role: 'region', 'aria-label': title, 'data-task': g.w ? g.w.id : '' }, [
          el('h3', {}, [title, el('span', { class: 'muted', text: ' · ' + plural(g.changes.length, 'file') })]),
          g.w && g.w.a ? el('p', { class: 'work-line' }, [el('b', { text: 'Asked for' }), ' ' + g.w.a]) : null,
          g.w && g.w.d ? el('p', { class: 'work-line' }, [el('b', { text: 'Done' }), ' ' + g.w.d]) : null,
          el('div', { class: 'list' }, g.changes.slice(0, 200).map(function (c) {
            return el('button', { type: 'button', disabled: c.i < 0, on: { click: function () { if (c.i >= 0) goTo(c.i); } } }, [el('span', { class: 'path', text: c.f }), c.c ? el('small', { text: c.c }) : null]);
          })),
        ]);
      });
      section('Recent work', [tools].concat(regions), total <= 8, total);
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

  // ---- the cards by keyboard ----
  // One card of the board is in the order of the Tab key. The arrow keys move the focus to the nearest
  // card in their direction, and the camera follows.
  function cardButton(i) {
    var all = world.querySelectorAll('.card');
    for (var n = 0; n < all.length; n++) if (all[n].getAttribute('data-id') === items[i].id) return all[n].querySelector('.card-main');
    return null;
  }
  function focusCard(i) {
    var button = cardButton(i);
    if (!button) return;
    var all = world.querySelectorAll('.card-main');
    for (var n = 0; n < all.length; n++) all[n].setAttribute('tabindex', all[n] === button ? '0' : '-1');
    state.cursor = i;
    button.focus({ preventScroll: true });
    reveal(i);
    apply();
  }
  function nearestCard(from, key) {
    var a = laid.pos[from], best = -1, bestScore = Infinity;
    if (!a) return -1;
    var ax = a.x + a.w / 2, ay = a.y + a.h / 2;
    Object.keys(laid.pos).forEach(function (k) {
      var i = Number(k), b = laid.pos[k];
      if (i === from) return;
      var dx = b.x + b.w / 2 - ax, dy = b.y + b.h / 2 - ay;
      var along = key === 'ArrowRight' ? dx : key === 'ArrowLeft' ? -dx : key === 'ArrowDown' ? dy : -dy;
      var across = Math.abs(key === 'ArrowLeft' || key === 'ArrowRight' ? dy : dx);
      if (along <= 0) return;
      var score = along + across * 2;
      if (score < bestScore) { bestScore = score; best = i; }
    });
    return best;
  }
  function cardOfTarget(target) {
    var card = target && target.closest ? target.closest('.card') : null;
    return card && world.contains(card) ? byId[card.getAttribute('data-id')] : undefined;
  }

  // ---- the context menu ----
  // A right click on a card or an arrow, or the context-menu key on a card, opens a menu of the actions
  // that need no server. The arrow keys move in it, Enter runs an action, and Escape closes it.
  var menu = null, menuOrigin = null;
  function closeMenu(back) {
    if (!menu) return;
    menu.parentNode.removeChild(menu);
    menu = null;
    if (back && menuOrigin && document.contains(menuOrigin)) menuOrigin.focus({ preventScroll: true });
    menuOrigin = null;
  }
  function openMenu(x, y, name, actions, origin) {
    closeMenu(false);
    menuOrigin = origin || null;
    var buttons = actions.map(function (a) {
      return el('button', { type: 'button', role: 'menuitem', tabindex: '-1', class: 'menu-item', text: a[0], on: { click: function () { closeMenu(true); a[1](); } } });
    });
    menu = el('div', { class: 'menu', role: 'menu', 'aria-label': name }, buttons);
    menu.addEventListener('keydown', function (e) {
      e.stopPropagation();
      var at = buttons.indexOf(document.activeElement), last = buttons.length - 1;
      if (e.key === 'ArrowDown') buttons[at >= last ? 0 : at + 1].focus();
      else if (e.key === 'ArrowUp') buttons[at <= 0 ? last : at - 1].focus();
      else if (e.key === 'Home') buttons[0].focus();
      else if (e.key === 'End') buttons[last].focus();
      else if (e.key === 'Escape') closeMenu(true);
      else if (e.key === 'Tab') closeMenu(false);
      else return;
      e.preventDefault();
    });
    document.body.appendChild(menu);
    var box = menu.getBoundingClientRect();
    menu.style.left = clamp(x, 8, Math.max(8, window.innerWidth - box.width - 8)) + 'px';
    menu.style.top = clamp(y, 8, Math.max(8, window.innerHeight - box.height - 8)) + 'px';
    buttons[0].focus({ preventScroll: true });
  }
  document.addEventListener('pointerdown', function (e) { if (menu && !menu.contains(e.target)) closeMenu(false); }, true);
  window.addEventListener('blur', function () { closeMenu(false); });

  function say(text) { statusLine.textContent = text; }
  function copyText(text) {
    var done = function () { say('Copied “' + text + '”.'); };
    function byCommand() {
      var area = el('textarea', { class: 'copy-area', readonly: true, 'aria-hidden': 'true', tabindex: '-1' });
      area.value = text;
      document.body.appendChild(area);
      area.select();
      var ok = false;
      try { ok = document.execCommand('copy'); } catch (err) { ok = false; }
      document.body.removeChild(area);
      if (ok) done(); else say('The name was not copied.');
    }
    try {
      if (navigator.clipboard && window.isSecureContext) { navigator.clipboard.writeText(text).then(done, byCommand); return; }
    } catch (err) { /* The clipboard of the browser is not there. */ }
    byCommand();
  }
  // Brings a part of the picture to the middle of the window at a readable zoom.
  function focusBox(x, y, w, h) {
    var v = viewSize();
    var k = clamp(Math.min(1, (v.w - PAD * 2) / w, (v.h - PAD * 2) / h), MIN_ZOOM, MAX_ZOOM);
    held = true;
    cam = keepInside({ k: k, x: v.w / 2 - (x + w / 2) * k, y: v.h / 2 - (y + h / 2) * k });
    apply();
  }
  function cardActions(i) {
    var it = items[i], box = laid.pos[i];
    return [
      kids[i].length ? ['Open', function () { openBoard(i); }] : null,
      ['Show connections', function () { state.selected = i; state.link = null; state.cursor = i; render(); }],
      ['Copy the name', function () { copyText(it.l); }],
      ['Focus', function () { state.selected = i; state.link = null; state.cursor = i; render(); if (laid.pos[i]) { box = laid.pos[i]; focusBox(box.x, box.y, box.w, box.h); } focusCard(i); }],
    ].filter(Boolean);
  }
  function linkActions(p) {
    return [
      ['Show connections', function () { chooseLink(p); }],
      ['Copy the name', function () { copyText(linkTitle(p)); }],
      ['Focus', function () {
        chooseLink(p);
        var a = laid.pos[p.from], c = laid.pos[p.to];
        if (!a || !c) return;
        var x = Math.min(a.x, c.x), y = Math.min(a.y, c.y);
        focusBox(x, y, Math.max(a.x + a.w, c.x + c.w) - x, Math.max(a.y + a.h, c.y + c.h) - y);
      }],
    ];
  }
  viewport.addEventListener('contextmenu', function (e) {
    var i = cardOfTarget(e.target);
    if (i !== undefined) {
      e.preventDefault();
      openMenu(e.clientX, e.clientY, 'Actions of ' + items[i].l, cardActions(i), cardButton(i));
      return;
    }
    var hit = e.target && e.target.closest ? e.target.closest('.link-hit') : null;
    if (!hit) return;
    var p = pairOf({ from: byId[hit.getAttribute('data-from')], to: byId[hit.getAttribute('data-to')] });
    if (!p) return;
    e.preventDefault();
    openMenu(e.clientX, e.clientY, 'Actions of ' + linkTitle(p), linkActions(p), viewport);
  });

  document.addEventListener('keydown', function (e) {
    var typing = e.target instanceof HTMLInputElement || e.target instanceof HTMLTextAreaElement;
    if (e.key === '/' && !typing) { e.preventDefault(); searchField.focus(); return; }
    if (typing || e.ctrlKey || e.metaKey || e.altKey) return;
    var onMap = viewport.contains(e.target);
    var onCard = onMap ? cardOfTarget(e.target) : undefined;
    if (onCard !== undefined && (e.key === 'ContextMenu' || (e.key === 'F10' && e.shiftKey))) {
      e.preventDefault();
      var r = e.target.getBoundingClientRect();
      openMenu(r.left + 8, r.top + Math.min(r.height, 32), 'Actions of ' + items[onCard].l, cardActions(onCard), e.target);
      return;
    }
    if (onCard !== undefined && /^Arrow/.test(e.key) && !e.shiftKey) {
      e.preventDefault();
      var next = nearestCard(onCard, e.key);
      if (next >= 0) focusCard(next);
      return;
    }
    if ((e.key === 'ArrowRight' || e.key === 'ArrowLeft') && state.play) { e.preventDefault(); stepBy(e.key === 'ArrowRight' ? 1 : -1); }
    else if (onMap && /^Arrow/.test(e.key)) {
      e.preventDefault();
      pan(e.key === 'ArrowLeft' ? 64 : e.key === 'ArrowRight' ? -64 : 0, e.key === 'ArrowUp' ? 64 : e.key === 'ArrowDown' ? -64 : 0);
    }
    else if (e.key === '+' || e.key === '=') { e.preventDefault(); stepZoom(1); }
    else if (e.key === '-' || e.key === '_') { e.preventDefault(); stepZoom(-1); }
    else if (e.key === '0') { e.preventDefault(); fit(); }
    else if (e.key === 'Escape') {
      if (state.play) stopPlay();
      else if (state.link) { state.link = null; render(); }
      else if (state.selected >= 0) { state.selected = -1; render(); }
      else if (state.recent) openRecent(false);
    }
    else if (e.key === 'Backspace' && state.recent) { e.preventDefault(); openRecent(false); }
    else if (e.key === 'Backspace' && state.board > 0) { e.preventDefault(); openBoard(Math.max(0, items[state.board].p)); }
  });
  // A new size of the window fits a board that the person did not move, and keeps the camera of one that they did.
  var waiting = 0;
  window.addEventListener('resize', function () {
    closeMenu(false);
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
`}),r=()=>`'unsafe-inline'`,i=e=>e.replace(/[&<>"']/g,e=>({"&":`&amp;`,"<":`&lt;`,">":`&gt;`,'"':`&#34;`,"'":`&#39;`})[e]),a=e=>e.replace(RegExp(`[<>&\u2028\u2029]`,`g`),e=>`\\u`+e.charCodeAt(0).toString(16).padStart(4,`0`));function o(e){let{shell:t,style:o,script:s}=n(),c={Policy:i(`default-src 'none'; script-src ${r(s)}; style-src ${r(o)}; img-src data:; base-uri 'none'; form-action 'none'`),Title:i(`Architecture of `+e.title),Style:o,Script:s,Data:a(JSON.stringify(e))};return new TextEncoder().encode(t.replace(/\{\{\.(\w+)\}\}/g,(e,t)=>c[t]??``))}export{o as n,t};