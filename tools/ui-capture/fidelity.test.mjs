// A faithful drawing of an ordinary component passes without a person, and a drawing with a fault does
// not. The samples are captured, drawn, exported and compared with the production code.
//
//   LGTM_UI_EDITOR_IMAGE=lgtm-editor:local node --test tools/ui-capture/fidelity.test.mjs
//
// The test needs Docker and an editor image of this checkout, built from deploy/editor.Dockerfile.
import test from 'node:test';
import assert from 'node:assert/strict';
import { pool, replay, table } from './replay.mjs';
import { captureSample, samples } from './samples.mjs';

const jobs = Number(process.env.LGTM_UI_TEST_JOBS) || 8;
const all = spec => [spec, ...(spec.children ?? []).flatMap(all)];
const layer = (spec, name) => all(spec).find(n => n.name === name) ?? assert.fail(`The sample has no layer "${name}".`);
const text = (spec, start) => all(spec).find(n => n.text?.startsWith(start)) ?? assert.fail(`The sample has no text "${start}".`);
const parent = (spec, child) => all(spec).find(n => n.children?.includes(child));
const drop = (spec, child) => { const from = parent(spec, child).children; from.splice(from.indexOf(child), 1); };
// Without its automatic layout a frame keeps every child in its place, also when one of them is gone.
const fixed = spec => { for (const n of all(spec)) { n.layout = null; if (n !== spec) n.absolute = true; } };

// [what is wrong, sample, state, how the drawing gets the fault, whether a layer is missing or elsewhere]
const faults = [
  ['a radio control is missing', 'form', 'default', s => drop(s, layer(s, 'input')), true],
  ['a button is missing', 'composer', 'default', s => drop(s, layer(s, 'button.main')), true],
  ['an icon is missing', 'button-main', 'default', s => drop(s, layer(s, 'icon')), true],
  ['a status dot is missing', 'face', 'default', s => drop(s, layer(s, 'i')), true],
  ['the line of a pseudo-element is missing', 'tab', 'default', s => drop(s, layer(s, 'pseudo::after')), true],
  ['a focus ring is missing', 'composer', 'focused', s => drop(s, layer(s, 'ring')), true],
  ['a label is missing', 'toast', 'default', s => drop(s, all(s).filter(n => n.t === 'text').at(-1)), true],
  ['text moved by two pixels', 'button', 'default', s => { text(s, 'Save').x += 2; }, true],
  ['text moved down by two pixels', 'card', 'default', s => { text(s, 'Three').y += 2; }, true],
  ['a switch is in the other position', 'switch', 'default', s => { layer(s, 'pseudo::before').x = 3; }, true],
  ['text moved by one pixel', 'button', 'default', s => { text(s, 'Save').x += 1; }],
  ['a main button has another blue', 'button-main', 'default', s => { s.bg = s.border.color = '#2f62de'; }],
  ['a status is red', 'badge', 'default', s => { layer(s, 'i').bg = '#b3261e'; }],
  ['text is black instead of grey', 'card', 'default', s => { text(s, 'Three').color = '#1d2433'; }],
  ['an icon has another colour', 'icon', 'default', s => { s.markup = s.markup.replaceAll('#5b6475', '#2457d6').replaceAll('rgb(91, 100, 117)', '#2457d6'); }],
  ['a panel has the colour of the page', 'dialog', 'default', s => { s.bg = null; }],
  ['a panel is a little darker', 'notice', 'default', s => { s.bg = '#f9f9f9'; }],
  // The smallest difference of a whole area that the comparison marks. One or two steps of 255 never counted.
  ['a panel is three steps of colour darker', 'notice', 'default', s => { s.bg = '#fcfcfc'; }],
  ['code is drawn in the text font', 'code', 'default', s => { all(s).find(n => n.t === 'text').font = 'Inter'; }],
  ['a heading has the weight of the text', 'card', 'default', s => { text(s, 'Weekly').weight = 400; }],
  ['a label is half a pixel smaller', 'button', 'default', s => { text(s, 'Save').size = 12.5; }],
  ['a number has its other digits', 'table', 'default', s => { text(s, '18').features = null; }],
  ['a link has no line', 'prose', 'default', s => { text(s, 'planning').deco = null; }],
  ['a gauge is full instead of an arc', 'gauge', 'default', s => { s.markup = s.markup.replace(/<circle [^>]*>(<\/circle>)?/, m => m + m.replace('#d5dae3', '#2457d6')).replace(/<path [^>]*>(<\/path>)?/, ''); }],
  ['a gauge is a disc instead of a ring', 'gauge', 'default', s => { s.markup = s.markup.replace(/<circle [^>]*>/, m => m.replace('fill="none"', 'fill="#d5dae3"')); }],
  ['a dialog has no shadow', 'dialog', 'default', s => { s.shadow = null; }],
  ['a soft shadow is half as strong', 'dialog', 'default', s => { s.shadow = s.shadow.replace('0.22', '0.11'); }],
  ['a soft shadow is a quarter weaker', 'dialog', 'default', s => { s.shadow = s.shadow.replace('0.22', '0.165'); }],
  ['a border is missing', 'card', 'default', s => { s.border = null; }],
  ['the corners are square', 'card', 'default', s => { s.radius = null; }],
];

test('faithful drawings pass and faulty drawings do not', async t => {
  const right = await pool(samples, jobs, captureSample);
  const wrong = faults.map(([fault, component, state, spoil]) => {
    const { capture } = right.find(i => i.component === component && i.state === state);
    const spec = structuredClone(capture.spec);
    fixed(spec);
    const before = JSON.stringify(spec);
    spoil(spec);
    assert.notEqual(JSON.stringify(spec), before, `"${fault}" changes nothing.`);
    return { component, state: fault, capture, spec };
  });
  const items = [...right, ...wrong], rows = await replay(items, { jobs });
  t.diagnostic('\n' + table(rows, items));
  for (const row of rows.slice(0, right.length)) {
    await t.test(`${row.component} ${row.state} is drawn faithfully`, () => {
      assert.equal(row.error, undefined);
      assert.equal(row.placement, true, row.problem);
      // The editor does not have a font that the page took from the machine. Only a person can accept another one.
      assert.equal(row.regions.length > 0, row.component === 'native', JSON.stringify(row.regions.map(r => [r.x, r.y, r.w, r.h, r.scores, r.element])));
    });
  }
  for (const [i, [fault, , , , moved]] of faults.entries()) {
    await t.test(`it is found that ${fault}`, () => {
      const row = rows[right.length + i];
      assert.equal(row.error, undefined);
      // The picture alone shows every fault. A missing or moved layer also fails the placement.
      assert.ok(row.regions.length > 0, 'The pictures are taken for the same.');
      if (moved) assert.equal(row.placement, false);
    });
  }
});
