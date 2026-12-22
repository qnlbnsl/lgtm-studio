import test from 'node:test';
import { decode } from './lib/png.mjs';
import { readFileSync } from 'node:fs';
import assert from 'node:assert/strict';
import { compareLocal } from './lib/compare-local.mjs';

const open = (p) => decode(readFileSync(new URL(p, import.meta.url)));
// These coordinates target the two 1280 by 800 sample captures at deef4163a.
// The tests only mutate in-memory copies. Revalidate crops if the fixtures change.
const a = open('out/browser/s-sign-in.png'),
  b = open('out/browser/s-settings.png');
for (const img of [a, b]) assert.deepEqual([img.w, img.h], [1280, 800]);
const px = (im, x, y) => 4 * (y * im.w + x);
const alter = (im, x, y, w, h, fn) => {
  const d = Buffer.from(im.data);
  for (let j = y; j < y + h; j++)
    for (let i = x; i < x + w; i++)
      d.writeUInt32BE(
        fn((u = i, v = j) => im.data.readUInt32BE(px(im, u, v)), i, j),
        px(im, i, j),
      );
  return { ...im, data: d };
};
const defects = [
  ['button removed', a, alter(a, 477, 442, 326, 34, () => 0xffffffff)],
  ['dropdown removed', b, alter(b, 808, 334, 230, 28, (g) => g(806, 333))],
  ['row line removed', b, alter(b, 504, 155, 744, 1, (g, x, y) => g(x, y - 1))],
  ['side line removed', b, alter(b, 471, 44, 1, 541, (g, x, y) => g(x + 1, y))],
  ['dot removed', a, alter(a, 476, 509, 10, 10, () => 0xffffffff)],
  ['eye removed', a, alter(a, 778, 360, 17, 17, () => 0xffffffff)],
  ['label removed', a, alter(a, 610, 450, 60, 20, () => 0xffffffff)],
  ['arrow rotated', b, alter(b, 14, 185, 16, 16, (g, x, y) => g(14 + y - 185, 185 + 15 - (x - 14)))],
  ['moved switch', b, alter(b, 803, 241, 53, 30, (g, x, y) => g(x - 4, y))],
  [
    'allow recolored',
    b,
    alter(b, 823, 754, 56, 28, (g) => (g() === b.data.readUInt32BE(px(b, 827, 765)) ? 0x3361baff : g())),
  ],
  ['extra dot', a, alter(a, 690, 510, 6, 6, () => 0x0033ffff)],
  ['doubled label', b, alter(b, 818, 340, 159, 16, (g, x, y) => Math.min(g(), g(x - 2, y)))],
];
const benign = [
  ['same', a, a],
  [
    'slight tint',
    b,
    alter(b, 0, 0, b.w, b.h, (g) => ((g() & 0xff000000) >>> 24 > 1 ? g() - 0x01000000 : g())),
  ],
  ['one pixel glyph shift', a, alter(a, 610, 450, 60, 20, (g, x, y) => g(x - 1, y))],
  // Simulate a small change in coverage only on intermediate edge pixels.
  [
    'AA variation',
    b,
    alter(b, 0, 0, b.w, b.h, (g, x, y) => {
      let c = g(),
        r = c >>> 24;
      if (x === 0 || x === b.w - 1) return c;
      let l = g(x - 1, y) >>> 24,
        h = g(x + 1, y) >>> 24;
      if (r <= Math.min(l, h) || r >= Math.max(l, h)) return c;
      let v = g(x + 1, y);
      return [24, 16, 8, 0].reduce(
        (acc, s) => acc * 256 + Math.round(0.88 * ((c >>> s) & 255) + 0.12 * ((v >>> s) & 255)),
        0,
      );
    }),
  ],
];
for (const [cases, expectReview] of [[defects, true], [benign, false]]) {
  for (const [name, source, edited] of cases) {
    test(name, () => {
      if (name !== 'same') assert.ok(!source.data.equals(edited.data), 'The edit must change the fixture.');
      const result = compareLocal(source, edited);
      assert.equal(result.review, expectReview);
      assert.deepEqual(compareLocal(edited, source), result);
    });
  }
}

test('distinguish a size mismatch from invalid pixel data', () => {
  assert.equal(compareLocal(a, { w: 1, h: 1, data: Buffer.alloc(4) }).reason, 'dimensions');
  assert.throws(() => compareLocal(a, { w: 1, h: 1, data: Buffer.alloc(3) }));
});

test('compare transparency against the selected background', () => {
  const pixel = rgba => ({ w: 1, h: 1, data: Buffer.from(rgba) });
  const white = pixel([255, 255, 255, 255]);
  const clear = pixel([0, 0, 0, 0]);
  assert.equal(compareLocal(clear, white).review, false);
  assert.equal(compareLocal(clear, white, { matte: [0, 0, 0] }).review, true);
});
