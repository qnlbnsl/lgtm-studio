// The layout of one Architecture board: from cards and arrows to positions.
//
// This file is pure. It reads no document and measures no text, so the same board always gets the same picture.
// The picture reads in one direction, from the left to the right.
// The cards outside the focus that use it stand in columns on the left.
// The cards inside the focus stand in layers, and an arrow points from a layer to a layer further right.
// The cards outside the focus that it uses stand in columns on the right.
// A card inside the focus that no arrow of the board touches stands in a grid below the layers.
//
// The method is a small layered layout, written for this project on 2026-12-15:
// 1. Break cycles by turning the back edges of a depth-first walk around.
// 2. Give each card the layer of its longest path, pull a source next to what it uses, and cap the height of a layer.
// 3. Route an arrow that spans several layers through lanes, and let arrows with a common end share a lane.
// 4. Order each layer by the barycentre of its neighbours, and keep the order with the fewest crossings.
// 5. Place each layer as close to its neighbours as the order and the gaps allow.
// A small board that is wider than its window is arranged again with fewer layers, and the best fit is kept.

export type CardGroup = 'inside' | 'usedBy' | 'uses';

export interface LayoutOptions {
  /** The size of a card inside the focus. Heights must be even numbers. */
  cardWidth: number; cardHeight: number;
  /** The size of a card outside the focus. */
  outsideWidth: number; outsideHeight: number;
  /** The height of the lane that carries a long arrow through a layer. */
  laneHeight: number;
  /** The space between two cards of a layer. */
  rowGap: number;
  /** The smallest space between two layers. It grows with the number of arrows between them. */
  layerGap: number;
  /** The most cards in one layer inside the focus, and in one column outside it. */
  maxRows: number; maxOutsideRows: number;
  /**
   * The most layers that the longest chain of arrows may ask for. Files that use each other in many cycles would
   * otherwise stand in one long row. Beyond this number, neighbouring layers are merged, and an arrow between two
   * cards of one layer is drawn as an arc beside them.
   */
  maxDepth: number;
  /** The space between the frame of the focus and its cards, and the height of the title of the frame. */
  framePad: number; frameHead: number;
  /** The space around the whole picture. */
  margin: number;
  /** The height of the line under an outside column that says how many cards were left out. */
  noteHeight: number;
  /**
   * The space that the picture should fit, in pixels of the screen, or null when it is not known.
   * A board of at most `smallBoard` cards is arranged in fewer layers when that lets it fit the space at the zoom
   * `comfort` or closer to it. The same board in the same space always gets the same picture.
   */
  room: { width: number; height: number } | null;
  smallBoard: number;
  comfort: number;
  /** A picture that would not fit the room even at this zoom keeps its plain arrangement, because the window will scroll anyway. */
  readable: number;
}

export const LAYOUT_DEFAULTS: LayoutOptions = {
  cardWidth: 244, cardHeight: 96, outsideWidth: 188, outsideHeight: 60, laneHeight: 12, rowGap: 16, layerGap: 72,
  maxRows: 8, maxOutsideRows: 12, maxDepth: 10, framePad: 20, frameHead: 28, margin: 24, noteHeight: 24,
  room: null, smallBoard: 12, comfort: 0.85, readable: 0.4,
};

export interface LayoutInput {
  cards: readonly { id: string }[];
  usedBy: readonly { id: string }[];
  uses: readonly { id: string }[];
  links: readonly { from: string; to: string }[];
  /**
   * The item whose inside the board shows. An arrow may start or end at the focus itself, when a connection belongs
   * to the focus and to none of its cards. Such an arrow joins an outside card and the edge of the frame.
   */
  focus?: { id: string } | null | undefined;
  /** How many outside cards the board left out. A positive number reserves a line under that column. */
  moreUsedBy?: number;
  moreUses?: number;
}

export interface Point { x: number; y: number }
export interface Rect { x: number; y: number; width: number; height: number }

export interface LaidCard extends Rect {
  id: string;
  group: CardGroup;
  /** The column of the card, from zero on the left. A card of the grid below the layers has the layer -1. */
  layer: number;
  /** True for a card inside the focus that no arrow of the board touches. */
  loose: boolean;
}

export interface LaidLink {
  /** The position of the arrow in the links of the board. */
  index: number;
  from: string; to: string;
  /** The path of the arrow for the `d` attribute of a path, from its user to what it uses. */
  path: string;
  /** Where the label and the marks of the arrow belong, and the direction of the arrow there in degrees. */
  label: Point; angle: number;
  /** True when the arrow runs from the right to the left, against the reading direction. */
  backward: boolean;
}

export interface BoardLayout {
  width: number; height: number;
  /** The cards in the order of the board: inside, then the users, then the used. */
  cards: LaidCard[];
  byId: Map<string, LaidCard>;
  links: LaidLink[];
  /** The frame around the cards inside the focus. Null when the focus holds no card. */
  frame: Rect | null;
  /** The grid of the cards that no arrow touches. Null when there is none. */
  loose: Rect | null;
  /** Where the lines about cards that were left out belong. Null when nothing was left out on that side. */
  usedByNote: Rect | null; usesNote: Rect | null;
  /** The number of layers inside the focus. */
  layers: number;
}

interface Node {
  id: string; real: boolean; group: CardGroup | 'lane';
  /** The column of the node, and its place in the column from the top. */
  layer: number; pos: number;
  w: number; h: number; x: number;
  /** The middle of the node from the top. */
  y: number;
  left: number[]; right: number[];
  loose: boolean;
}

interface Edge { index: number; a: number; b: number; left: number; right: number; backward: boolean; same: boolean; chain: number[]; bundle: 'left' | 'right' | 'none' }

/** Arranges one board. A small board is arranged so that it fits the room, when the options name a room. */
export function layoutBoard(input: LayoutInput, options: Partial<LayoutOptions> = {}): BoardLayout {
  const o: LayoutOptions = { ...LAYOUT_DEFAULTS, ...options };
  const first = arrange(input, o), room = o.room;
  if (!room || room.width <= 0 || room.height <= 0 || input.cards.length > o.smallBoard) return first;
  // The zoom at which a picture fits the room. A picture never needs to be larger than life.
  const fit = (l: BoardLayout) => Math.min(1, room.width / l.width, room.height / l.height);
  let best = first, bestFit = fit(first);
  // Fewer layers make the picture narrower and taller. The most layers that fit comfortably win, so the direction stays readable.
  for (let depth = first.layers - 1; depth >= 2 && bestFit < o.comfort; depth--) {
    const next = arrange(input, { ...o, maxDepth: depth }), nextFit = fit(next);
    if (nextFit > bestFit + 0.02) { best = next; bestFit = nextFit; }
  }
  return bestFit >= o.readable ? best : first;
}

function arrange(input: LayoutInput, o: LayoutOptions): BoardLayout {
  const nodes: Node[] = [];
  const ids = new Map<string, number>();
  const add = (id: string, group: CardGroup) => {
    if (ids.has(id)) return;
    ids.set(id, nodes.length);
    const inside = group === 'inside';
    nodes.push({ id, real: true, group, layer: 0, pos: 0, w: inside ? o.cardWidth : o.outsideWidth, h: inside ? o.cardHeight : o.outsideHeight, x: 0, y: 0, left: [], right: [], loose: false });
  };
  for (const c of input.cards) add(c.id, 'inside');
  for (const c of input.usedBy) add(c.id, 'usedBy');
  for (const c of input.uses) add(c.id, 'uses');
  const count = nodes.length;
  const isInside = (n: number) => nodes[n]!.group === 'inside';

  const edges: Edge[] = [];
  const linked = new Uint8Array(count);
  const focusId = input.focus?.id;
  const ownArrows: { index: number; other: number; leaves: boolean; via?: { y: number; from: number; to: number } }[] = [];
  input.links.forEach((l, index) => {
    if (focusId !== undefined && (l.from === focusId) !== (l.to === focusId)) {
      const other = ids.get(l.from === focusId ? l.to : l.from);
      if (other !== undefined && !isInside(other)) ownArrows.push({ index, other, leaves: l.from === focusId });
      return;
    }
    const a = ids.get(l.from), b = ids.get(l.to);
    if (a === undefined || b === undefined || a === b) return;
    linked[a] = 1; linked[b] = 1;
    edges.push({ index, a, b, left: a, right: b, backward: false, same: false, chain: [], bundle: 'none' });
  });

  // ---- 1. the layers inside the focus -------------------------------------------------
  const inner = layerInside(nodes, edges, count, linked, o.maxRows, o.maxDepth);
  const usedBy = nodes.filter((n) => n.group === 'usedBy'), uses = nodes.filter((n) => n.group === 'uses');
  const leftCols = Math.ceil(usedBy.length / o.maxOutsideRows), rightCols = Math.ceil(uses.length / o.maxOutsideRows);
  for (let n = 0; n < count; n++) {
    const node = nodes[n]!;
    if (!isInside(n)) continue;
    if (inner.layer[n] === 0) { node.loose = true; node.layer = -1; } else node.layer = leftCols + inner.layer[n]! - 1;
  }
  usedBy.forEach((n, i) => { n.layer = leftCols - 1 - Math.floor(i / o.maxOutsideRows); });
  uses.forEach((n, i) => { n.layer = leftCols + inner.layers + Math.floor(i / o.maxOutsideRows); });
  const layerCount = leftCols + inner.layers + rightCols;

  // ---- 2. the lanes of long arrows ---------------------------------------------------
  const longLeft = new Uint16Array(count), longRight = new Uint16Array(count);
  for (const e of edges) {
    const la = nodes[e.a]!.layer, lb = nodes[e.b]!.layer;
    if (la === lb) { e.same = true; continue; }
    if (la > lb) { e.left = e.b; e.right = e.a; e.backward = true; }
    if (Math.abs(la - lb) > 1) { longLeft[e.left]!++; longRight[e.right]!++; }
  }
  const lanes = new Map<string, number>();
  const lane = (key: string, layer: number): number => {
    let n = lanes.get(key);
    if (n === undefined) {
      n = nodes.length; lanes.set(key, n);
      nodes.push({ id: key, real: false, group: 'lane', layer, pos: 0, w: 0, h: o.laneHeight, x: 0, y: 0, left: [], right: [], loose: false });
    }
    return n;
  };
  const joined = new Set<number>();
  const join = (a: number, b: number) => {
    const key = a * 65536 + b;
    if (joined.has(key)) return;
    joined.add(key); nodes[a]!.right.push(b); nodes[b]!.left.push(a);
  };
  for (const e of edges) {
    if (e.same) continue;
    const from = nodes[e.left]!.layer, to = nodes[e.right]!.layer;
    if (to - from > 1) {
      e.bundle = longLeft[e.left]! >= longRight[e.right]! ? 'left' : 'right';
      const owner = e.bundle === 'left' ? e.left : e.right;
      for (let layer = from + 1; layer < to; layer++) e.chain.push(lane(`${e.bundle}:${owner}:${layer}:${e.backward ? 1 : 0}`, layer));
    }
    let before = e.left;
    for (const step of e.chain) { join(before, step); before = step; }
    join(before, e.right);
  }

  // ---- 3. the order inside each layer ------------------------------------------------
  const layers: number[][] = Array.from({ length: layerCount }, () => []);
  nodes.forEach((n, i) => { if (n.layer >= 0) layers[n.layer]!.push(i); });
  for (const layer of layers) layer.forEach((n, pos) => { nodes[n]!.pos = pos; });
  orderLayers(nodes, layers);
  orderWithin(nodes, layers, edges);

  // ---- 4. the place of each node from the top ----------------------------------------
  placeLayers(nodes, layers, o);

  // ---- 5. the place of each layer from the left --------------------------------------
  const between = new Uint16Array(Math.max(1, layerCount));
  for (const n of nodes) if (n.layer >= 0) between[n.layer] = between[n.layer]! + n.right.length;
  const insideFirst = leftCols, insideLast = leftCols + inner.layers - 1;
  const looseNodes = nodes.filter((n) => n.loose);
  const looseCols = looseNodes.length ? Math.max(inner.layers, Math.min(looseNodes.length, Math.ceil(Math.sqrt(looseNodes.length * 0.6)))) : 0;
  const looseStep = o.cardWidth + o.rowGap * 2;
  const looseWidth = looseCols ? looseCols * looseStep - o.rowGap * 2 : 0;
  const gapAfter = (layer: number) => o.layerGap + Math.min(72, between[layer]! * 3);
  // A focus without a card still gets a box, so that its own arrows have somewhere to start and to end.
  const hollow = ownArrows.length > 0 && !nodes.some((n) => n.group === 'inside');
  const hasBlock = inner.layers > 0 || looseWidth > 0 || hollow;
  let x = 0;
  const column = (layer: number, width: number) => {
    for (const n of layers[layer]!) { nodes[n]!.x = x; if (!nodes[n]!.real) nodes[n]!.w = width; }
    x += width;
  };
  for (let layer = 0; layer < leftCols; layer++) { column(layer, o.outsideWidth); if (layer < leftCols - 1) x += gapAfter(layer); }
  if (leftCols && hasBlock) x += gapAfter(leftCols - 1) + o.framePad * 2;
  const insideX = x;
  for (let layer = insideFirst; layer <= insideLast; layer++) { column(layer, o.cardWidth); if (layer < insideLast) x += gapAfter(layer); }
  const insideWidth = Math.max(x - insideX, looseWidth, hollow ? o.cardWidth : 0);
  x = insideX + insideWidth;
  if (rightCols && hasBlock) x += gapAfter(Math.max(0, insideLast)) + o.framePad * 2;
  else if (rightCols && leftCols) x += gapAfter(leftCols - 1);
  for (let layer = insideLast + 1; layer < layerCount; layer++) { column(layer, o.outsideWidth); if (layer < layerCount - 1) x += gapAfter(layer); }

  // ---- 6. the grid of the cards that no arrow touches -----------------------------------
  let insideTop = Infinity, insideBottom = -Infinity;
  for (const n of nodes) if (n.layer >= insideFirst && n.layer <= insideLast) { insideTop = Math.min(insideTop, n.y - n.h / 2); insideBottom = Math.max(insideBottom, n.y + n.h / 2); }
  let loose: Rect | null = null;
  if (looseNodes.length) {
    const top = insideBottom === -Infinity ? 0 : insideBottom + o.rowGap * 2 + o.frameHead;
    looseNodes.forEach((n, i) => {
      n.x = insideX + (i % looseCols) * looseStep;
      n.y = top + Math.floor(i / looseCols) * (o.cardHeight + o.rowGap) + o.cardHeight / 2;
    });
    const rows = Math.ceil(looseNodes.length / looseCols);
    loose = { x: insideX, y: top, width: looseWidth, height: rows * (o.cardHeight + o.rowGap) - o.rowGap };
    if (insideTop === Infinity) insideTop = top;
    insideBottom = top + loose.height;
  }
  if (hollow) {
    let top = Infinity, bottom = -Infinity;
    for (const n of nodes) { top = Math.min(top, n.y - n.h / 2); bottom = Math.max(bottom, n.y + n.h / 2); }
    insideTop = Math.round((top + bottom) / 2) - o.cardHeight / 2; insideBottom = insideTop + o.cardHeight;
  }
  const frame: Rect | null = insideTop === Infinity ? null : {
    x: insideX - o.framePad, y: insideTop - o.framePad - o.frameHead,
    width: insideWidth + o.framePad * 2, height: insideBottom - insideTop + o.framePad * 2 + o.frameHead,
  };

  // ---- 7. the lines under the outside columns ------------------------------------------
  const note = (more: number | undefined, column: Node[], fallbackX: number): Rect | null => {
    if (!more) return null;
    const near = column.filter((n) => n.layer === column[0]!.layer);
    const bottom = near.length ? Math.max(...near.map((n) => n.y + n.h / 2)) + o.rowGap / 2 : (frame ? frame.y : 0);
    return { x: near.length ? near[0]!.x : fallbackX, y: bottom, width: o.outsideWidth, height: o.noteHeight };
  };
  const usedByNote = note(input.moreUsedBy, usedBy, (frame ? frame.x : 0) - o.layerGap - o.outsideWidth);
  const usesNote = note(input.moreUses, uses, frame ? frame.x + frame.width + o.layerGap : o.layerGap);

  // ---- 8. one origin for everything, with the margin around it -------------------------
  let minX = Infinity, minY = Infinity, maxX = -Infinity, maxY = -Infinity;
  const grow = (r: Rect | null) => { if (!r) return; minX = Math.min(minX, r.x); minY = Math.min(minY, r.y); maxX = Math.max(maxX, r.x + r.width); maxY = Math.max(maxY, r.y + r.height); };
  for (const n of nodes) grow({ x: n.x, y: n.y - n.h / 2, width: n.w, height: n.h });
  grow(frame); grow(loose); grow(usedByNote); grow(usesNote);

  // An arrow of the focus itself to a card in a far column runs above or below the columns between them.
  for (const own of ownArrows) {
    const card = nodes[own.other]!, onLeft = card.group === 'usedBy';
    const between = (onLeft ? usedBy : uses).filter((n) => (onLeft ? n.layer > card.layer : n.layer < card.layer));
    if (!between.length) continue;
    let top = Infinity, bottom = -Infinity, from = Infinity, to = -Infinity;
    for (const n of between) { top = Math.min(top, n.y - n.h / 2); bottom = Math.max(bottom, n.y + n.h / 2); from = Math.min(from, n.x); to = Math.max(to, n.x + n.w); }
    const note = onLeft ? usedByNote : usesNote;
    if (note) bottom = Math.max(bottom, note.y + note.height);
    const above = top - o.rowGap, under = bottom + o.rowGap;
    own.via = { y: card.y - above <= under - card.y ? above : under, from, to };
    grow({ x: from, y: own.via.y - o.rowGap / 2, width: to - from, height: o.rowGap });
  }
  if (minX === Infinity) return { width: 0, height: 0, cards: [], byId: new Map(), links: [], frame: null, loose: null, usedByNote: null, usesNote: null, layers: 0 };
  const dx = o.margin - minX, dy = o.margin - minY;
  for (const n of nodes) { n.x += dx; n.y += dy; }
  const moved = <T extends Rect | null>(r: T): T => (r ? { ...r, x: r.x + dx, y: r.y + dy } : r);

  const cards: LaidCard[] = [];
  const byId = new Map<string, LaidCard>();
  for (let n = 0; n < count; n++) {
    const node = nodes[n]!;
    const card: LaidCard = { id: node.id, group: node.group as CardGroup, x: node.x, y: node.y - node.h / 2, width: node.w, height: node.h, layer: node.layer, loose: node.loose };
    cards.push(card); byId.set(card.id, card);
  }
  const links = routeLinks(nodes, edges);
  const box = moved(frame);
  if (box && focusId !== undefined) {
    for (const own of ownArrows) links.push(routeOwn(own.index, focusId, nodes[own.other]!, box, own.leaves, own.via ? { y: own.via.y + dy, from: own.via.from + dx, to: own.via.to + dx } : null));
    links.sort((a, b) => a.index - b.index);
  }
  return {
    width: maxX - minX + o.margin * 2, height: maxY - minY + o.margin * 2, cards, byId, links,
    frame: box, loose: moved(loose), usedByNote: moved(usedByNote), usesNote: moved(usesNote), layers: inner.layers,
  };
}

/**
 * Gives every card inside the focus a layer from 1, or 0 when no arrow of the board touches it.
 * An arrow between two cards inside the focus ends in a later layer than it starts in, once the cycles are broken,
 * unless the chain was pressed into fewer layers.
 */
function layerInside(nodes: Node[], edges: Edge[], count: number, linked: Uint8Array, maxRows: number, maxDepth: number): { layer: Uint16Array; layers: number } {
  const inside = (n: number) => nodes[n]!.group === 'inside';
  const out: number[][] = Array.from({ length: count }, () => []);
  for (const e of edges) if (inside(e.a) && inside(e.b)) out[e.a]!.push(e.b);

  // A depth-first walk in the order of the board. The first cards are the entry points, so they become sources.
  const state = new Uint8Array(count);
  const back = new Set<number>();
  for (let start = 0; start < count; start++) {
    if (!inside(start) || state[start]) continue;
    const stack: [number, number][] = [[start, 0]];
    state[start] = 1;
    while (stack.length) {
      const top = stack[stack.length - 1]!, u = top[0], next = out[u]![top[1]];
      if (next === undefined) { state[u] = 2; stack.pop(); continue; }
      top[1]++;
      if (state[next] === 1) back.add(u * 65536 + next);
      else if (state[next] === 0) { state[next] = 1; stack.push([next, 0]); }
    }
  }
  const succ: number[][] = Array.from({ length: count }, () => []), pred: number[][] = Array.from({ length: count }, () => []);
  const seen = new Set<number>();
  for (const e of edges) {
    if (!inside(e.a) || !inside(e.b)) continue;
    const turned = back.has(e.a * 65536 + e.b), u = turned ? e.b : e.a, v = turned ? e.a : e.b;
    if (seen.has(u * 65536 + v)) continue;
    seen.add(u * 65536 + v); succ[u]!.push(v); pred[v]!.push(u);
  }

  // The longest path from a source, in topological order.
  const layer = new Uint16Array(count), waiting = new Uint16Array(count);
  const queue: number[] = [];
  for (let n = 0; n < count; n++) if (inside(n) && linked[n]) { waiting[n] = pred[n]!.length; if (!waiting[n]) { layer[n] = 1; queue.push(n); } }
  const order: number[] = [];
  for (let at = 0; at < queue.length; at++) {
    const u = queue[at]!; order.push(u);
    for (const v of succ[u]!) { if (layer[v]! < layer[u]! + 1) layer[v] = layer[u]! + 1; if (--waiting[v]! === 0) queue.push(v); }
  }
  let deepest = 0;
  for (const n of order) deepest = Math.max(deepest, layer[n]!);

  // A source stands next to the nearest card that it uses. A card that only uses the outside stands in the last layer.
  const usesOutside = new Uint8Array(count), usedByOutside = new Uint8Array(count);
  for (const e of edges) {
    if (inside(e.a) && nodes[e.b]!.group === 'uses') usesOutside[e.a] = 1;
    if (inside(e.b) && nodes[e.a]!.group === 'usedBy') usedByOutside[e.b] = 1;
  }
  for (const n of order) {
    if (pred[n]!.length) continue;
    if (succ[n]!.length) layer[n] = Math.min(...succ[n]!.map((v) => layer[v]!)) - 1;
    else if (usesOutside[n] && !usedByOutside[n]) layer[n] = deepest;
  }

  // A chain that is longer than maxDepth is pressed into maxDepth layers.
  if (deepest > maxDepth) {
    const group = pressLayers(order, layer, succ, deepest, maxDepth);
    for (const n of order) layer[n] = group[layer[n]!]!;
  }

  // No layer holds more than maxRows cards. A card that does not fit moves to the right.
  // It stays on the right of every card that it follows from an earlier layer.
  const wished = Uint16Array.from(layer);
  const sorted = [...order].sort((a, b) => layer[a]! - layer[b]! || a - b);
  const held: number[] = [];
  for (const n of sorted) {
    let at = wished[n]!;
    for (const p of pred[n]!) if (wished[p]! < wished[n]!) at = Math.max(at, layer[p]! + 1);
    while ((held[at] ?? 0) >= maxRows) at++;
    held[at] = (held[at] ?? 0) + 1; layer[n] = at;
  }
  // Close the gaps that a moved source left behind.
  const used = [...new Set(sorted.map((n) => layer[n]!))].sort((a, b) => a - b);
  const dense = new Map(used.map((value, i) => [value, i + 1]));
  for (const n of sorted) layer[n] = dense.get(layer[n]!)!;
  return { layer, layers: used.length };
}

/**
 * Merges neighbouring layers until `depth` layers are left, and returns the new layer of every old one.
 * An arrow between two merged layers no longer points to the right, so the merge with the fewest such arrows wins.
 * Among equal merges, the one with the most even layers wins.
 */
function pressLayers(order: number[], layer: Uint16Array, succ: number[][], deepest: number, depth: number): Uint16Array {
  const cards = new Uint16Array(deepest + 1);
  const arrows: Uint16Array[] = Array.from({ length: deepest + 1 }, () => new Uint16Array(deepest + 1));
  for (const u of order) {
    cards[layer[u]!]!++;
    for (const v of succ[u]!) if (layer[v]! > layer[u]!) arrows[layer[u]!]![layer[v]!]!++;
  }
  // The cost of one new layer made of the old layers from a to b.
  const cost: Float64Array[] = Array.from({ length: deepest + 2 }, () => new Float64Array(deepest + 1));
  for (let a = 1; a <= deepest; a++) {
    let within = 0, held = 0;
    for (let b = a; b <= deepest; b++) {
      for (let i = a; i < b; i++) within += arrows[i]![b]!;
      held += cards[b]!;
      cost[a]![b] = within * 1000 + held * held;
    }
  }
  // best[k][b] is the lowest cost of the old layers 1 to b in k new layers, and from[k][b] is where its last layer starts.
  const best: Float64Array[] = Array.from({ length: depth + 1 }, () => new Float64Array(deepest + 1).fill(Infinity));
  const from: Uint16Array[] = Array.from({ length: depth + 1 }, () => new Uint16Array(deepest + 1));
  for (let b = 1; b <= deepest; b++) { best[1]![b] = cost[1]![b]!; from[1]![b] = 1; }
  for (let k = 2; k <= depth; k++) {
    for (let b = k; b <= deepest; b++) {
      for (let a = k; a <= b; a++) {
        const total = best[k - 1]![a - 1]! + cost[a]![b]!;
        if (total < best[k]![b]!) { best[k]![b] = total; from[k]![b] = a; }
      }
    }
  }
  const group = new Uint16Array(deepest + 1);
  for (let k = depth, b = deepest; k >= 1; k--) {
    const a = from[k]![b]!;
    for (let i = a; i <= b; i++) group[i] = k;
    b = a - 1;
  }
  return group;
}

/** Counts the crossings between every two neighbouring layers. */
function crossings(nodes: Node[], layers: number[][]): number {
  let total = 0;
  for (let l = 0; l + 1 < layers.length; l++) {
    const size = layers[l + 1]!.length;
    if (!size) continue;
    const tree = new Int32Array(size + 1);
    // Walk the segments by their left end, then by their right end, and count the right ends that came later.
    let seenSoFar = 0;
    for (const n of layers[l]!) {
      const ends = nodes[n]!.right.map((r) => nodes[r]!.pos).sort((a, b) => a - b);
      for (const end of ends) {
        let smallerOrEqual = 0;
        for (let i = end + 1; i > 0; i -= i & -i) smallerOrEqual += tree[i]!;
        total += seenSoFar - smallerOrEqual;
      }
      for (const end of ends) { for (let i = end + 1; i <= size; i += i & -i) tree[i]!++; seenSoFar++; }
    }
  }
  return total;
}

/** Orders every layer by the barycentre of the neighbouring layer, a few times in each direction, and keeps the best order. */
function orderLayers(nodes: Node[], layers: number[][]): void {
  const sweep = (layer: number[], side: 'left' | 'right') => {
    const key = new Map<number, number>();
    for (const n of layer) {
      const near = nodes[n]![side];
      let sum = 0;
      for (const m of near) sum += nodes[m]!.pos;
      key.set(n, near.length ? sum / near.length : nodes[n]!.pos);
    }
    layer.sort((a, b) => key.get(a)! - key.get(b)! || nodes[a]!.pos - nodes[b]!.pos);
    layer.forEach((n, pos) => { nodes[n]!.pos = pos; });
  };
  let best = crossings(nodes, layers), saved = layers.map((layer) => [...layer]);
  for (let round = 0; round < 4 && best > 0; round++) {
    for (let l = 1; l < layers.length; l++) sweep(layers[l]!, 'left');
    for (let l = layers.length - 2; l >= 0; l--) sweep(layers[l]!, 'right');
    const now = crossings(nodes, layers);
    if (now < best) { best = now; saved = layers.map((layer) => [...layer]); }
  }
  saved.forEach((layer, l) => { layers[l] = layer; layer.forEach((n, pos) => { nodes[n]!.pos = pos; }); });
}

/**
 * Puts the start of an arrow inside one layer above its end, so that such an arrow points down.
 * The other nodes keep their order. Arrows that run in a circle inside a layer keep the order that they had.
 */
function orderWithin(nodes: Node[], layers: number[][], edges: Edge[]): void {
  const below = new Map<number, number[]>(), waits = new Map<number, number>();
  for (const e of edges) {
    if (!e.same) continue;
    const list = below.get(e.a);
    if (list) list.push(e.b); else below.set(e.a, [e.b]);
    waits.set(e.b, (waits.get(e.b) ?? 0) + 1);
  }
  if (!below.size) return;
  layers.forEach((layer, l) => {
    if (!layer.some((n) => below.has(n))) return;
    const left = new Set(layer), out: number[] = [];
    while (left.size) {
      let pick = -1, fallback = -1;
      for (const n of layer) {
        if (!left.has(n)) continue;
        if (fallback < 0) fallback = n;
        if (!waits.get(n)) { pick = n; break; }
      }
      if (pick < 0) pick = fallback;
      left.delete(pick); out.push(pick);
      for (const m of below.get(pick) ?? []) waits.set(m, waits.get(m)! - 1);
    }
    layers[l] = out;
    out.forEach((n, pos) => { nodes[n]!.pos = pos; });
  });
}

/**
 * Places the nodes of one layer as near to their wished places as the order and the gaps allow.
 * It is the pool adjacent violators method on the places minus the room that the nodes above need.
 */
function settle(nodes: Node[], layer: number[], wish: number[], gap: number): void {
  const size = layer.length;
  if (!size) return;
  const room = new Float64Array(size);
  for (let i = 1; i < size; i++) {
    const a = nodes[layer[i - 1]!]!, b = nodes[layer[i]!]!;
    room[i] = room[i - 1]! + (a.h + b.h) / 2 + (a.real && b.real ? gap : gap / 2);
  }
  const sum: number[] = [], weight: number[] = [], length: number[] = [];
  for (let i = 0; i < size; i++) {
    // A lane is pulled four times as hard as a card, so that a long arrow runs straight.
    const w = nodes[layer[i]!]!.real ? 1 : 4;
    sum.push(w * (wish[i]! - room[i]!)); weight.push(w); length.push(1);
    while (sum.length > 1 && sum[sum.length - 2]! / weight[weight.length - 2]! > sum[sum.length - 1]! / weight[weight.length - 1]!) {
      const s = sum.pop()!, w2 = weight.pop()!, l = length.pop()!;
      sum[sum.length - 1] = sum[sum.length - 1]! + s; weight[weight.length - 1] = weight[weight.length - 1]! + w2; length[length.length - 1] = length[length.length - 1]! + l;
    }
  }
  let i = 0;
  for (let block = 0; block < sum.length; block++) {
    const base = Math.round(sum[block]! / weight[block]!);
    for (let k = 0; k < length[block]!; k++, i++) nodes[layer[i]!]!.y = base + room[i]!;
  }
}

function placeLayers(nodes: Node[], layers: number[][], o: LayoutOptions): void {
  for (const layer of layers) settle(nodes, layer, layer.map(() => 0), o.rowGap);
  const mean = (near: number[], fallback: number) => {
    if (!near.length) return fallback;
    let sum = 0;
    for (const m of near) sum += nodes[m]!.y;
    return sum / near.length;
  };
  const pass = (layer: number[], sides: ('left' | 'right')[]) => {
    settle(nodes, layer, layer.map((n) => {
      const node = nodes[n]!;
      return mean(sides.length === 2 ? [...node.left, ...node.right] : node[sides[0]!], node.y);
    }), o.rowGap);
  };
  for (let round = 0; round < 3; round++) {
    for (let l = 1; l < layers.length; l++) pass(layers[l]!, ['left']);
    for (let l = layers.length - 2; l >= 0; l--) pass(layers[l]!, ['right']);
  }
  for (let l = 0; l < layers.length; l++) pass(layers[l]!, ['left', 'right']);
  for (let l = layers.length - 1; l >= 0; l--) pass(layers[l]!, ['left', 'right']);
}

/** Draws every arrow as a path through its lanes, with its own port on each card. */
function routeLinks(nodes: Node[], edges: Edge[]): LaidLink[] {
  // A port is one place on a side of a card. Arrows that share their next lane share a port.
  const ports = new Map<string, number>();
  const sides = new Map<string, { key: string; y: number; index: number }[]>();
  const ask = (node: number, side: 'l' | 'r', key: string, y: number, index: number) => {
    const name = node + side;
    const list = sides.get(name) ?? [];
    if (!sides.has(name)) sides.set(name, list);
    if (!list.some((p) => p.key === key)) list.push({ key, y, index });
  };
  for (const e of edges) {
    const dir = e.backward ? '<' : '>';
    if (e.same) { ask(e.a, 'r', 's' + e.index, nodes[e.b]!.y, e.index); ask(e.b, 'r', 's' + e.index, nodes[e.a]!.y, e.index); continue; }
    const first = e.chain[0], last = e.chain[e.chain.length - 1];
    ask(e.left, 'r', (first === undefined ? 'n' + e.right : 'd' + first) + dir, nodes[first ?? e.right]!.y, e.index);
    ask(e.right, 'l', (last === undefined ? 'n' + e.left : 'd' + last) + dir, nodes[last ?? e.left]!.y, e.index);
  }
  for (const [name, list] of sides) {
    const node = nodes[parseInt(name, 10)]!;
    list.sort((a, b) => a.y - b.y || a.index - b.index);
    const step = list.length > 1 ? Math.min(10, (node.h - 16) / (list.length - 1)) : 0;
    list.forEach((p, i) => ports.set(name + p.key, node.y + (i - (list.length - 1) / 2) * step));
  }
  const fixed = (n: number) => Math.round(n * 10) / 10;
  // A curve that leaves and arrives level, as the commands of a path.
  const curve = (a: Point, b: Point) => { const c = (b.x - a.x) / 2; return ['C', fixed(a.x + c), fixed(a.y), fixed(b.x - c), fixed(b.y), fixed(b.x), fixed(b.y)]; };
  const out: LaidLink[] = [];
  for (const e of edges) {
    const dir = e.backward ? '<' : '>';
    if (e.same) {
      const a = nodes[e.a]!, b = nodes[e.b]!;
      const start = { x: a.x + a.w, y: ports.get(e.a + 'r' + 's' + e.index)! }, end = { x: b.x + b.w, y: ports.get(e.b + 'r' + 's' + e.index)! };
      const reach = Math.min(64, 24 + Math.abs(end.y - start.y) / 4);
      out.push({
        index: e.index, from: a.id, to: b.id, backward: false,
        path: ['M', fixed(start.x), fixed(start.y), 'C', fixed(start.x + reach), fixed(start.y), fixed(end.x + reach), fixed(end.y), fixed(end.x), fixed(end.y)].join(' '),
        label: { x: fixed((start.x + end.x) / 2 + reach * 0.75), y: fixed((start.y + end.y) / 2) }, angle: end.y >= start.y ? 90 : -90,
      });
      continue;
    }
    const left = nodes[e.left]!, right = nodes[e.right]!;
    const first = e.chain[0], last = e.chain[e.chain.length - 1];
    const points: Point[] = [{ x: left.x + left.w, y: ports.get(e.left + 'r' + (first === undefined ? 'n' + e.right : 'd' + first) + dir)! }];
    for (const step of e.chain) { const lane = nodes[step]!; points.push({ x: lane.x, y: lane.y }, { x: lane.x + lane.w, y: lane.y }); }
    points.push({ x: right.x, y: ports.get(e.right + 'l' + (last === undefined ? 'n' + e.left : 'd' + last) + dir)! });
    // The label sits on the stretch that the arrow shares with no other arrow.
    const stretch = e.bundle === 'right' ? 0 : points.length - 2;
    const p = points[stretch]!, q = points[stretch + 1]!;
    const label = { x: fixed((p.x + q.x) / 2), y: fixed((p.y + q.y) / 2) };
    // The slope of the curve at its middle is one and a half times the slope of the straight line.
    const slope = Math.atan2((q.y - p.y) * 1.5, q.x - p.x) * 180 / Math.PI;
    if (e.backward) points.reverse();
    const commands: (string | number)[] = ['M', fixed(points[0]!.x), fixed(points[0]!.y)];
    for (let i = 1; i < points.length; i++) commands.push(...curve(points[i - 1]!, points[i]!));
    out.push({ index: e.index, from: nodes[e.a]!.id, to: nodes[e.b]!.id, path: commands.join(' '), label, angle: fixed(e.backward ? slope + 180 : slope), backward: e.backward });
  }
  return out;
}

/**
 * Draws an arrow of the focus itself, between an outside card and the edge of the frame.
 * `via` is a level stretch above or below the columns that stand between the card and the frame.
 */
function routeOwn(index: number, focusId: string, card: Node, frame: Rect, leaves: boolean, via: { y: number; from: number; to: number } | null): LaidLink {
  const onLeft = card.x < frame.x;
  const level = (y: number) => Math.max(frame.y + 12, Math.min(frame.y + frame.height - 12, y));
  const atCard = { x: onLeft ? card.x + card.w : card.x, y: card.y }, atFrame = { x: onLeft ? frame.x : frame.x + frame.width, y: level(via ? via.y : card.y) };
  // The points from the card to the frame.
  const points: Point[] = [atCard];
  if (via) points.push({ x: onLeft ? via.from : via.to, y: via.y }, { x: onLeft ? via.to : via.from, y: via.y });
  points.push(atFrame);
  // The mark of the arrow sits on its last stretch, next to the frame.
  const p = points[points.length - 2]!, q = atFrame;
  if (leaves) points.reverse();
  const commands: (string | number)[] = ['M', points[0]!.x, points[0]!.y];
  for (let i = 1; i < points.length; i++) {
    const a = points[i - 1]!, b = points[i]!, c = (b.x - a.x) / 2;
    commands.push('C', a.x + c, a.y, b.x - c, b.y, b.x, b.y);
  }
  const start = points[0]!, end = points[points.length - 1]!;
  const slope = Math.atan2((q.y - p.y) * 1.5, q.x - p.x) * 180 / Math.PI;
  return {
    index, from: leaves ? focusId : card.id, to: leaves ? card.id : focusId, backward: end.x < start.x, path: commands.join(' '),
    label: { x: (p.x + q.x) / 2, y: (p.y + q.y) / 2 }, angle: Math.round((leaves ? slope + 180 : slope) * 10) / 10,
  };
}

export type Direction = 'left' | 'right' | 'up' | 'down';

/** The nearest card in one direction from a card, for the arrow keys. Null when there is none. */
export function nearestCard(layout: BoardLayout, from: string, direction: Direction): string | null {
  const a = layout.byId.get(from);
  if (!a) return layout.cards[0]?.id ?? null;
  const ax = a.x + a.width / 2, ay = a.y + a.height / 2;
  let best: string | null = null, bestScore = Infinity;
  for (const b of layout.cards) {
    if (b === a) continue;
    const dx = b.x + b.width / 2 - ax, dy = b.y + b.height / 2 - ay;
    const along = direction === 'right' ? dx : direction === 'left' ? -dx : direction === 'down' ? dy : -dy;
    const across = Math.abs(direction === 'left' || direction === 'right' ? dy : dx);
    if (along <= 0) continue;
    const score = along + across * 2;
    if (score < bestScore) { bestScore = score; best = b.id; }
  }
  return best;
}
