// @vitest-environment node
import { describe, expect, it } from 'vitest';
import { LAYOUT_DEFAULTS, layoutBoard, nearestCard, type BoardLayout, type LaidCard, type LayoutInput } from '../src/screens/architecture/board/layout';

const card = (id: string) => ({ id });
const link = (from: string, to: string) => ({ from, to });
const board = (cards: string[], links: [string, string][], usedBy: string[] = [], uses: string[] = []): LayoutInput =>
  ({ cards: cards.map(card), usedBy: usedBy.map(card), uses: uses.map(card), links: links.map(([a, b]) => link(a, b)) });

/** A small generator of the same numbers on every run. */
function numbers(seed: number) {
  return () => { seed = (seed + 0x6d2b79f5) | 0; let t = Math.imul(seed ^ (seed >>> 15), 1 | seed); t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t; return ((t ^ (t >>> 14)) >>> 0) / 4294967296; };
}

/** The largest board that the server sends: 48 cards, 24 users, 24 used, and a few hundred arrows. */
function largeBoard(seed = 7, arrows = 300): LayoutInput {
  const next = numbers(seed);
  const inside = Array.from({ length: 48 }, (_, i) => 'f:' + i), usedBy = Array.from({ length: 24 }, (_, i) => 'u:' + i), uses = Array.from({ length: 24 }, (_, i) => 'x:' + i);
  const seen = new Set<string>(), links: [string, string][] = [];
  const pick = (list: string[]) => list[Math.floor(next() * list.length)]!;
  while (links.length < arrows) {
    const roll = next();
    const pair: [string, string] = roll < 0.12 ? [pick(usedBy), pick(inside)] : roll < 0.24 ? [pick(inside), pick(uses)] : [pick(inside), pick(inside)];
    if (pair[0] === pair[1] || seen.has(pair.join('>'))) continue;
    seen.add(pair.join('>')); links.push(pair);
  }
  return board(inside, links, usedBy, uses);
}

const overlap = (a: LaidCard, b: LaidCard) => a.x < b.x + b.width && b.x < a.x + a.width && a.y < b.y + b.height && b.y < a.y + a.height;
function overlaps(layout: BoardLayout): string[] {
  const found: string[] = [];
  for (let i = 0; i < layout.cards.length; i++) for (let j = i + 1; j < layout.cards.length; j++) if (overlap(layout.cards[i]!, layout.cards[j]!)) found.push(layout.cards[i]!.id + ' and ' + layout.cards[j]!.id);
  return found;
}

/** The points of a path, sampled along each of its curves. */
function samples(path: string): { x: number; y: number }[] {
  const n = path.match(/-?\d+(\.\d+)?/g)!.map(Number);
  const out: { x: number; y: number }[] = [];
  let x = n[0]!, y = n[1]!;
  for (let i = 2; i + 5 < n.length + 1; i += 6) {
    const [x1, y1, x2, y2, x3, y3] = n.slice(i, i + 6) as [number, number, number, number, number, number];
    for (let t = 0; t <= 1.0001; t += 0.05) {
      const u = 1 - t;
      out.push({ x: u * u * u * x + 3 * u * u * t * x1 + 3 * u * t * t * x2 + t * t * t * x3, y: u * u * u * y + 3 * u * u * t * y1 + 3 * u * t * t * y2 + t * t * t * y3 });
    }
    x = x3; y = y3;
  }
  return out;
}
const ends = (path: string) => { const p = samples(path); return { start: p[0]!, end: p[p.length - 1]! }; };

describe('the layout of an Architecture board', () => {
  it('places the layers along the direction of the arrows', () => {
    const layout = layoutBoard(board(['a', 'b', 'c', 'd'], [['a', 'b'], ['b', 'c'], ['a', 'd'], ['d', 'c']]));
    const x = (id: string) => layout.byId.get(id)!.x;
    expect(x('a')).toBeLessThan(x('b'));
    expect(x('b')).toBeLessThan(x('c'));
    expect(x('d')).toBe(x('b'));
    expect(layout.layers).toBe(3);
    expect(layout.links.every((l) => !l.backward)).toBe(true);
    for (const l of layout.links) {
      const from = layout.byId.get(l.from)!, to = layout.byId.get(l.to)!, { start, end } = ends(l.path);
      expect(start.x).toBeCloseTo(from.x + from.width, 0);
      expect(end.x).toBeCloseTo(to.x, 0);
      expect(start.y).toBeGreaterThan(from.y); expect(start.y).toBeLessThan(from.y + from.height);
      expect(end.y).toBeGreaterThan(to.y); expect(end.y).toBeLessThan(to.y + to.height);
    }
  });

  it('puts the users on the left of the focus and the used on the right', () => {
    const layout = layoutBoard(board(['a', 'b'], [['u1', 'a'], ['u2', 'b'], ['a', 'b'], ['b', 'x1'], ['a', 'x2']], ['u1', 'u2'], ['x1', 'x2']));
    const inside = layout.cards.filter((c) => c.group === 'inside'), frame = layout.frame!;
    for (const c of layout.cards.filter((c) => c.group === 'usedBy')) expect(c.x + c.width).toBeLessThan(frame.x);
    for (const c of layout.cards.filter((c) => c.group === 'uses')) expect(c.x).toBeGreaterThan(frame.x + frame.width);
    for (const c of inside) {
      expect(c.x).toBeGreaterThanOrEqual(frame.x); expect(c.x + c.width).toBeLessThanOrEqual(frame.x + frame.width);
      expect(c.y).toBeGreaterThanOrEqual(frame.y); expect(c.y + c.height).toBeLessThanOrEqual(frame.y + frame.height);
    }
    expect(layout.links.every((l) => !l.backward)).toBe(true);
  });

  it('draws a cycle with one arrow against the reading direction', () => {
    const layout = layoutBoard(board(['a', 'b', 'c'], [['a', 'b'], ['b', 'c'], ['c', 'a']]));
    expect(layout.links.filter((l) => l.backward).map((l) => l.from + '>' + l.to)).toEqual(['c>a']);
    const back = layout.links.find((l) => l.backward)!, { start, end } = ends(back.path);
    expect(start.x).toBeCloseTo(layout.byId.get('c')!.x, 0);
    expect(end.x).toBeCloseTo(layout.byId.get('a')!.x + layout.byId.get('a')!.width, 0);
    expect(overlaps(layout)).toEqual([]);
  });

  it('gives two arrows between the same two cards their own paths', () => {
    const layout = layoutBoard(board(['a', 'b'], [['a', 'b'], ['b', 'a']]));
    expect(layout.links).toHaveLength(2);
    expect(layout.links[0]!.path).not.toBe(layout.links[1]!.path);
    expect(layout.links.map((l) => l.backward)).toEqual([false, true]);
  });

  it('ignores an arrow to a card that the board does not hold, and an arrow from a card to itself', () => {
    const layout = layoutBoard(board(['a', 'b'], [['a', 'gone'], ['a', 'a'], ['a', 'b']]));
    expect(layout.links.map((l) => l.index)).toEqual([2]);
  });

  it('returns an empty picture for an empty board', () => {
    const layout = layoutBoard(board([], []));
    expect(layout).toMatchObject({ width: 0, height: 0, cards: [], links: [], frame: null });
  });

  it('never lets two cards overlap, on boards of many shapes', () => {
    for (let seed = 1; seed <= 12; seed++) {
      const layout = layoutBoard(largeBoard(seed, 40 + seed * 30));
      expect(overlaps(layout), 'seed ' + seed).toEqual([]);
      for (const c of layout.cards) {
        expect(c.x).toBeGreaterThanOrEqual(0); expect(c.y).toBeGreaterThanOrEqual(0);
        expect(c.x + c.width).toBeLessThanOrEqual(layout.width); expect(c.y + c.height).toBeLessThanOrEqual(layout.height);
      }
    }
  });

  it('routes a long arrow around the cards between its ends', () => {
    const layout = layoutBoard(largeBoard(3, 160));
    for (const l of layout.links) {
      for (const p of samples(l.path)) {
        const inside = layout.cards.find((c) => c.id !== l.from && c.id !== l.to && p.x > c.x + 1 && p.x < c.x + c.width - 1 && p.y > c.y + 1 && p.y < c.y + c.height - 1);
        expect(inside?.id, `the arrow ${l.from} to ${l.to}`).toBeUndefined();
      }
    }
  });

  it('gives the same picture for the same board', () => {
    const a = layoutBoard(largeBoard(5)), b = layoutBoard(largeBoard(5));
    expect(b.cards).toEqual(a.cards);
    expect(b.links).toEqual(a.links);
    expect([b.width, b.height, b.frame]).toEqual([a.width, a.height, a.frame]);
  });

  it('keeps every layer within the limit of rows', () => {
    const leaves = Array.from({ length: 40 }, (_, i) => 'leaf' + i);
    const layout = layoutBoard(board(['hub', ...leaves], leaves.map((l) => ['hub', l] as [string, string])));
    const perLayer = new Map<number, number>();
    for (const c of layout.cards) perLayer.set(c.layer, (perLayer.get(c.layer) ?? 0) + 1);
    expect(Math.max(...perLayer.values())).toBeLessThanOrEqual(LAYOUT_DEFAULTS.maxRows);
    expect(layout.layers).toBe(6);
    expect(overlaps(layout)).toEqual([]);
    const big = layoutBoard(largeBoard(9));
    const rows = new Map<number, number>();
    for (const c of big.cards) if (!c.loose) rows.set(c.layer, (rows.get(c.layer) ?? 0) + 1);
    expect(Math.max(...rows.values())).toBeLessThanOrEqual(LAYOUT_DEFAULTS.maxOutsideRows);
  });

  it('presses a long chain into the limit of layers, and draws an arrow inside one layer as an arc beside it', () => {
    const chain = Array.from({ length: 30 }, (_, i) => 'c' + i);
    const steps = chain.slice(1).map((id, i) => [chain[i]!, id] as [string, string]);
    const layout = layoutBoard(board(chain, steps));
    expect(layout.layers).toBe(LAYOUT_DEFAULTS.maxDepth);
    expect(overlaps(layout)).toEqual([]);
    expect(layout.links).toHaveLength(29);
    // No step of the chain runs against the reading direction.
    for (const [from, to] of steps) expect(layout.byId.get(to)!.layer).toBeGreaterThanOrEqual(layout.byId.get(from)!.layer);
    const inOneLayer = layout.links.filter((l) => layout.byId.get(l.from)!.layer === layout.byId.get(l.to)!.layer);
    expect(inOneLayer.length).toBeGreaterThan(0);
    for (const l of inOneLayer) {
      const from = layout.byId.get(l.from)!, to = layout.byId.get(l.to)!, { start, end } = ends(l.path);
      expect(start.x).toBeCloseTo(from.x + from.width, 0);
      expect(end.x).toBeCloseTo(to.x + to.width, 0);
      // The arc stays in the gap on the right of the layer.
      for (const p of samples(l.path)) { expect(p.x).toBeGreaterThanOrEqual(from.x + from.width - 0.5); expect(p.x).toBeLessThan(from.x + from.width + LAYOUT_DEFAULTS.layerGap); }
    }
    // A short chain keeps one layer for each card.
    expect(layoutBoard(board(chain.slice(0, 6), steps.slice(0, 5))).layers).toBe(6);
  });

  // Nine areas whose longest chain has five steps, like the system view of a product with a website, a server and a worker.
  const system = () => board(
    ['web', 'deploy', 'tests', 'legacy', 'server', 'contract', 'worker', 'adapters', 'store'],
    [['web', 'tests'], ['web', 'server'], ['web', 'contract'], ['deploy', 'tests'], ['deploy', 'legacy'], ['tests', 'server'], ['legacy', 'store'], ['legacy', 'adapters'],
      ['server', 'contract'], ['server', 'worker'], ['server', 'store'], ['worker', 'adapters'], ['worker', 'store'], ['adapters', 'store'], ['store', 'db']],
    [], ['db'],
  );

  it('arranges a small board in fewer layers when that makes it fit its window', () => {
    const plain = layoutBoard(system());
    expect(plain.layers).toBe(6);
    const room = { width: 1112, height: 600 };
    const fitted = layoutBoard(system(), { room });
    expect(fitted.layers).toBeLessThan(plain.layers);
    expect(fitted.layers).toBeGreaterThanOrEqual(2);
    expect(fitted.width).toBeLessThan(plain.width);
    // It fits at the comfortable zoom, where the plain picture needed a much smaller one.
    const fit = (l: BoardLayout) => Math.min(1, room.width / l.width, room.height / l.height);
    expect(fit(plain)).toBeLessThan(0.7);
    expect(fit(fitted)).toBeGreaterThanOrEqual(LAYOUT_DEFAULTS.comfort);
    expect(overlaps(fitted)).toEqual([]);
    expect(fitted.links).toHaveLength(15);
    // The direction stays readable: no arrow runs to the left, and an arrow inside one layer points down.
    for (const l of fitted.links) {
      const from = fitted.byId.get(l.from)!, to = fitted.byId.get(l.to)!;
      expect(to.layer, `${l.from} to ${l.to}`).toBeGreaterThanOrEqual(from.layer);
      if (to.layer === from.layer) expect(to.y, `${l.from} to ${l.to}`).toBeGreaterThan(from.y);
    }
    // The same board in the same room gets the same picture.
    expect(layoutBoard(system(), { room })).toEqual(fitted);
    // A room with space to spare, and a board that is not small, keep the plain arrangement.
    expect(layoutBoard(system(), { room: { width: 4000, height: 2000 } })).toEqual(plain);
    const large = largeBoard(4, 120);
    expect(layoutBoard(large, { room })).toEqual(layoutBoard(large));
  });

  it('leads an arrow of the focus itself around the columns between its card and the frame', () => {
    const users = Array.from({ length: 16 }, (_, i) => 'u' + i);
    const input: LayoutInput = { ...board(['a', 'b'], [['a', 'b'], ...users.map((u) => [u, 'a'] as [string, string])], users, []), focus: { id: 'focus' },
      links: [{ from: 'a', to: 'b' }, ...users.map((u) => ({ from: u, to: 'focus' }))] };
    const layout = layoutBoard(input);
    const columns = new Set(users.map((u) => layout.byId.get(u)!.x));
    expect(columns.size).toBe(2);
    expect(layout.links).toHaveLength(17);
    for (const l of layout.links) {
      if (l.to !== 'focus') continue;
      const { start, end } = ends(l.path), from = layout.byId.get(l.from)!;
      expect(start.x).toBeCloseTo(from.x + from.width, 0);
      expect(end.x).toBeCloseTo(layout.frame!.x, 0);
      for (const p of samples(l.path)) {
        expect(p.y).toBeGreaterThanOrEqual(0);
        expect(p.y).toBeLessThanOrEqual(layout.height);
        const behind = layout.cards.find((c) => c.id !== l.from && p.x > c.x + 1 && p.x < c.x + c.width - 1 && p.y > c.y + 1 && p.y < c.y + c.height - 1);
        expect(behind?.id, `the arrow from ${l.from}`).toBeUndefined();
      }
    }
  });

  it('arranges cards without arrows as a grid below the layers', () => {
    const none = layoutBoard(board(Array.from({ length: 48 }, (_, i) => 'f' + i), []));
    expect(none.cards.every((c) => c.loose)).toBe(true);
    expect(overlaps(none)).toEqual([]);
    expect(none.width / none.height).toBeGreaterThan(1);
    expect(none.width / none.height).toBeLessThan(3.2);
    const mixed = layoutBoard(board(['a', 'b', 'alone'], [['a', 'b']]));
    const alone = mixed.byId.get('alone')!;
    expect(alone.loose).toBe(true);
    expect(alone.y).toBeGreaterThan(mixed.byId.get('a')!.y + mixed.byId.get('a')!.height);
    expect(mixed.loose).not.toBeNull();
  });

  it('keeps the other cards in place when a card without arrows is added, and in their layers when a leaf is added', () => {
    const base = board(['a', 'b', 'c', 'd'], [['a', 'b'], ['b', 'c'], ['a', 'd']]);
    const before = layoutBoard(base);
    const withLoose = layoutBoard({ ...base, cards: [...base.cards, card('new')] });
    for (const c of before.cards) expect(withLoose.byId.get(c.id)).toMatchObject({ x: c.x, y: c.y });
    const withLeaf = layoutBoard({ ...base, cards: [...base.cards, card('leaf')], links: [...base.links, link('c', 'leaf')] });
    for (const c of before.cards) expect(withLeaf.byId.get(c.id)!.layer).toBe(c.layer);
    expect(withLeaf.byId.get('leaf')!.layer).toBe(before.byId.get('c')!.layer + 1);
  });

  it('reserves a line under a column for the cards that the board left out', () => {
    const layout = layoutBoard({ ...board(['a'], [['u', 'a'], ['a', 'x']], ['u'], ['x']), moreUsedBy: 5, moreUses: 0 });
    expect(layout.usesNote).toBeNull();
    const note = layout.usedByNote!, user = layout.byId.get('u')!;
    expect(note.x).toBe(user.x);
    expect(note.y).toBeGreaterThanOrEqual(user.y + user.height);
    expect(note.y + note.height).toBeLessThanOrEqual(layout.height);
  });

  it('arranges the largest board in a few milliseconds', () => {
    const input = largeBoard(11, 320);
    for (let i = 0; i < 5; i++) layoutBoard(input);
    const times: number[] = [];
    for (let i = 0; i < 15; i++) { const start = performance.now(); layoutBoard(input); times.push(performance.now() - start); }
    times.sort((a, b) => a - b);
    const median = times[7]!;
    console.log('layout of 96 cards and 320 arrows: median ' + median.toFixed(2) + ' ms, slowest ' + times[14]!.toFixed(2) + ' ms');
    expect(median).toBeLessThan(25);
  });

  it('finds the nearest card in each direction for the arrow keys', () => {
    const layout = layoutBoard(board(['a', 'b', 'c', 'd'], [['a', 'b'], ['a', 'c'], ['b', 'd'], ['c', 'd']]));
    const [b, c] = [layout.byId.get('b')!, layout.byId.get('c')!];
    const [upper, lower] = b.y < c.y ? ['b', 'c'] : ['c', 'b'];
    expect(['b', 'c']).toContain(nearestCard(layout, 'a', 'right'));
    expect(nearestCard(layout, upper!, 'down')).toBe(lower);
    expect(nearestCard(layout, lower!, 'up')).toBe(upper);
    expect(nearestCard(layout, 'd', 'right')).toBeNull();
    expect(nearestCard(layout, 'b', 'left')).toBe('a');
    expect(nearestCard(layout, 'missing', 'left')).toBe('a');
  });
});
