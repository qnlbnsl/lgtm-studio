// A faithful drawing of an ordinary component passes without a person, and a drawing with a fault does
// not. The samples are captured, drawn, exported and compared with the production code.
//
//   LGTM_UI_EDITOR_IMAGE=lgtm-editor:local node --test tools/ui-capture/fidelity.test.mjs
//
// The test needs Docker and an editor image of this checkout, built from deploy/editor.Dockerfile.
import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { chromium } from '@playwright/test';
import { decode } from './lib/png.mjs';
import { draw, pool, replay, studio, table } from './replay.mjs';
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
  ['a focus ring is missing', 'composer', 'focused', s => { s.shadow = null; }],
  ['a badge has no ring', 'badges', 'default', s => { layer(s, 'b').shadow = null; }],
  ['a translucent ring is twice as strong', 'rings', 'default', s => { layer(s, 'div.cut').shadow = '0 0 0 4 #000000bf'; }],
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
  ['a list number has its other digits', 'numbers', 'default', s => { text(s, '111').features = null; }, true],
  ['a list number is missing', 'letters', 'default', s => drop(s, text(s, 'ab.')), true],
  ['a line of code lost its spaces', 'code-line', 'default', s => { const n = text(s, ' garden'); n.text = n.text.trim(); }, true],
  ['a link has no line', 'prose', 'default', s => { text(s, 'planning').deco = null; }],
  ['a gauge is full instead of an arc', 'gauge', 'default', s => { s.markup = s.markup.replace(/<circle [^>]*>(<\/circle>)?/, m => m + m.replace('#d5dae3', '#2457d6')).replace(/<path [^>]*>(<\/path>)?/, ''); }],
  ['a gauge is a disc instead of a ring', 'gauge', 'default', s => { s.markup = s.markup.replace(/<circle [^>]*>/, m => m.replace('fill="none"', 'fill="#d5dae3"')); }],
  ['a dialog has no shadow', 'dialog', 'default', s => { s.shadow = null; }],
  ['a soft shadow is half as strong', 'dialog', 'default', s => { s.shadow = s.shadow.replace('0.22', '0.11'); }],
  ['a soft shadow is a quarter weaker', 'dialog', 'default', s => { s.shadow = s.shadow.replace('0.22', '0.165'); }],
  ['a border is missing', 'card', 'default', s => { s.border = null; }],
  ['the corners are square', 'card', 'default', s => { s.radius = null; }],
  // Faults that a picture of the drawing could hide.
  ['a radial tint is missing from a gradient', 'glow', 'default', s => { s.gradients.pop(); }, true],
  ['a red box on a gradient has no fill', 'gradient', 'default', s => { layer(s, 'i').bg = null; }, true],
  ['the upper edge of a focus ring outside the component is missing', 'search', 'focused', s => { layer(s, 'outline').border.w.t = 0; }],
  ['a label that hangs out of the component is missing', 'spill', 'default', s => drop(s, layer(s, 'b')), true],
  ['a badge of ::after that hangs out of the component is missing', 'corner', 'default', s => drop(s, layer(s, 'pseudo::after')), true],
  ['a white card has no fill on a white page', 'white-card', 'default', s => { s.bg = null; }, true],
  ['a white card is half transparent on a white page', 'white-card', 'default', s => { s.bg = '#ffffff80'; }, true],
  ['a coloured body has no fill', 'body', 'default', s => { s.bg = null; }, true],
  ['a tint has another opacity', 'translucent', 'default', s => { s.bg = 'rgba(36,87,214,0.2)'; }, true],
  ['a dashed border is solid', 'dash-list', 'default', s => { delete layer(s, 'border').border.dash; }],
  ['the triangle of a closed part is missing', 'triangles', 'default', s => drop(s, layer(s, 'marker')), true],
  ['a dotted border has long dashes', 'dots', 'default', s => { s.children[0].border.dash = [12, 12]; }],
  ['a dashed border has very long dashes', 'dash-list', 'default', s => { layer(s, 'border').border.dash = [20, 1]; }],
  ['the dots of a border are missing', 'dots', 'default', s => { delete s.children[1].border; }],
  // What the browser, a script or another document paints.
  ['a page inside the page is empty', 'frames', 'default', s => { delete layer(s, 'The new design').image; }],
  ['the border around a page inside the page is missing', 'frames', 'default', s => { for (const n of all(s)) if (n.edges) n.markup = n.markup.replace(/fill="[^"]+"/g, 'fill="none"'); }, true],
  ['a small copy of a page has the corners of the large one', 'zoomed', 'default', s => { layer(s, 'div.small').radius = [40, 40, 40, 40]; }],
  ['a transparent time is black', 'times', 'default', s => { text(s, '08:55').color = '#000000'; }, true],
  ['a cut table has no border', 'cut', 'default', s => drop(s, layer(s, 'border')), true],
  ['a window that a scrolled list opened is missing', 'floating-page', 'default', s => drop(s, layer(s, 'div.scrim')), true],
  ['a canvas is empty', 'canvas', 'default', s => { delete layer(s, 'Usage').image; }],
  ['a button has the thick black border of its style', 'buttons', 'default', s => { Object.assign(layer(s, 'button'), { border: { w: { t: 2, r: 2, b: 2, l: 2 }, color: '#000000' }, radius: null }); }],
  ['a raised border has one colour', 'raised', 'default', s => { for (const n of all(s)) if (n.edges) n.markup = n.markup.replace(/fill="[^"]+"/g, 'fill="#5b6475"'); }, true],
  ['a ring has one colour', 'spinner', 'default', s => { for (const n of all(s)) if (n.edges && n.gradients) n.gradients = n.gradients.map(() => ({ color: '#2457d6' })); }, true],
  ['the lines of a picture are black instead of a gradient', 'waves', 'default', s => { const n = layer(s, 'icon'); n.markup = n.markup.replace(/#00000\d/g, '#000000'); delete n.gradients; }],
  ['a heading in a font of the machine has the weight of the text', 'machine', 'default', s => { text(s, 'Studio').weight = 400; }],
  ['a log line is drawn in the font of the text', 'log', 'default', s => { text(s, '09:00:00.120').font = 'system-ui'; }],
];
// The drawing has no true equal for these, so a person decides on the difference that the check reports.
const forPerson = {
  'frame-only': 'A picture supplies 100% of this: Only a frame',
  bar: 'A picture supplies 100% of this: bar',
  date: 'A picture supplies 100% of this: date',
  progress: 'A picture supplies 100% of this: progress',
};
// The design tool has no word spacing, and a property of a component is one text, in which spaces keep the room
// of a picture. The capture spreads the rest over the letters, so the text keeps its width and its place,
// and a person decides on letters that are a part of a pixel off.
const spread = ['words-wide', 'signs-label', 'signs-placed'];

test('an instance keeps the separate lines beside a link and inline code', async () => {
  const item = await captureSample({ component: 'story', state: 'default',
    masters: { message: { route: '/instances', selector: '#message' } },
    script: { route: '/instances', selector: '#story', instances: [{ key: 'message', selector: '#story section' }] } });
  const boxes = item.capture.spec.children[0].boxes;
  const lines = boxes.slice(2, 5);
  assert.deepEqual(lines.map(b => b.text), ['for a detailed', 'example of how to run the', 'command in']);
  assert.ok(lines[0].x > lines[1].x && lines[1].y < lines[2].y);
  const [result] = await replay([item], { jobs: 1 });
  assert.equal(result.placement, true, result.problem ?? result.error);
  assert.deepEqual(result.regions.map(r => r.element), []);
});

test('the page draws a dialog of a placed component when the component cuts it off, and only then', async () => {
  const names = async (key, selector) => {
    const { capture } = await captureSample({ component: 'dialogs', state: 'default', masters: { [key]: { route: '/dialogs', selector } }, script: { route: '/dialogs', instances: [{ key, selector }] } });
    return (JSON.stringify(capture.spec).match(/"name":"(first|second|div\.menu|div\.hint)"/g) ?? []).map(n => n.slice(8, -1)).sort();
  };
  assert.deepEqual(await names('list', '.list'), ['div.hint', 'div.menu', 'first', 'second']);
  assert.deepEqual(await names('card', '.card'), ['div.menu', 'first', 'second']);
});

test('a placed component may hold a label that only a screen reader says, and wrap at another width', async () => {
  const item = await captureSample({ component: 'spoken-story', state: 'default',
    masters: { message: { route: '/instances', selector: '#spoken-message' } },
    script: { route: '/instances', selector: '#spoken-story', instances: [{ key: 'message', selector: '#spoken-story section' }] } });
  const [result] = await replay([item], { jobs: 1 });
  assert.equal(result.placement, true, result.problem ?? result.error);
});

test('the corners of a box with a picture and a border have the pixels of the browser', async () => {
  const item = await captureSample(samples.find(s => s.component === 'arrows')), [{ renders }] = await draw([item], { jobs: 1 });
  const browser = decode(Buffer.from(item.capture.browser, 'base64')), design = decode(Buffer.from(renders[0], 'base64'));
  const { picture, children } = item.capture.spec;
  for (const box of children.filter(n => n.image)) {
    const [left, right] = [box.x, box.x + box.w].map(v => Math.round(v + picture.x)), [top, bottom] = [box.y, box.y + box.h].map(v => Math.round(v + picture.y));
    for (const x of [left, right - 6]) for (const y of [top, bottom - 6]) for (let v = y; v < y + 6; v++) for (let u = x; u < x + 6; u++) {
      const at = (v * browser.w + u) * 4, off = Math.max(...[0, 1, 2].map(c => Math.abs(browser.data[at + c] - design.data[at + c])));
      assert.ok(off <= 12, `The pixel ${u},${v} is ${off} steps of colour off.`);
    }
  }
});

test('the parts of a card leave its round border as the browser shows it', async () => {
  // A heading with round corners of its own is cut twice by the browser, which leaves its corner a little lighter.
  const items = await pool(samples.filter(s => /^cards?-/.test(s.component) && !/fit|accent|low/.test(s.component)), jobs, captureSample), drawn = await draw(items, { jobs });
  for (const [i, { component, capture }] of items.entries()) {
    const browser = decode(Buffer.from(capture.browser, 'base64')), design = decode(Buffer.from(drawn[i].renders[0], 'base64'));
    const [card] = capture.spec.children, { picture } = capture.spec;
    for (const x of [card.x, card.x + card.w - 10]) for (const y of [card.y, card.y + card.h - 10]) for (let v = 0; v < 10; v++) for (let u = 0; u < 10; u++) {
      const at = ((Math.round(y + picture.y) + v) * browser.w + Math.round(x + picture.x) + u) * 4, off = Math.max(...[0, 1, 2].map(c => Math.abs(browser.data[at + c] - design.data[at + c])));
      assert.ok(off <= 12, `The pixel ${u},${v} of ${component} is ${off} steps of colour off.`);
    }
  }
});

test('the straight accent of a heading stays straight in a card with round corners', async () => {
  const item = await captureSample(samples.find(s => s.component === 'card-accent')), [{ renders }] = await draw([item], { jobs: 1 });
  const browser = decode(Buffer.from(item.capture.browser, 'base64')), design = decode(Buffer.from(renders[0], 'base64'));
  const { picture, children: [card] } = item.capture.spec, x = Math.round(card.x + picture.x), y = Math.round(card.y + picture.y);
  // Beside the accent, below the arc of the border.
  for (let v = 2; v < 12; v++) for (let u = 6; u < 14; u++) {
    const at = ((y + v) * browser.w + x + u) * 4, off = Math.max(...[0, 1, 2].map(c => Math.abs(browser.data[at + c] - design.data[at + c])));
    assert.ok(off <= 12, `The pixel ${u},${v} is ${off} steps of colour off.`);
  }
});

test('a linked control follows its longer, shorter, empty and wrapped labels', async () => {
  const tabs = ['first', 'count1', 'second', 'count2'];
  const props = (names, values) => names.map((property, i) => ({ property, value: values[i] }));
  const master = (selector, names, values) => ({ route: '/instances', selector, defaults: props(names, values) });
  const place = (key, selector, names, values) => ({ key, selector, overrides: props(names, values) });
  const sample = { component: 'instances', state: 'default', masters: {
    tabs: master('#tabs', tabs, ['Files', '1', 'Open requests', '123']),
    row: master('#row', ['title', 'time'], ['Title', '12:34 PM']),
    field: master('#field', ['value'], ['Sample']),
  }, script: { route: '/instances', selector: '#placed', instances: [
    place('tabs', '#placed nav:first-child', tabs, ['Review changes', '105', 'All', '3']),
    place('tabs', '#placed nav:nth-child(2)', tabs, ['', '4', 'Archive', '24']),
    place('row', '#placed article', ['title', 'time'], ['New notes for the planning meeting', '9:05']),
    place('field', '#placed input', ['value'], ['Ready for review']),
  ] } };
  const item = await captureSample(sample);
  const [long, empty, row, input] = item.capture.spec.children;
  assert.ok(long.boxes[0].w > empty.boxes[0].w);
  assert.equal(row.boxes[0].wrapped, 'New notes for the\nplanning meeting');
  assert.equal(input.boxes[0].align, 'right');
  const spec = structuredClone(item.capture.spec);
  // Move only the first text, leaving its characters and both containing boxes intact.
  spec.children[0].boxes[0].children[0].x += 3;
  const [correct, shifted] = await replay([item, { ...item, spec }], { jobs: 2 });
  assert.equal(correct.placement, true, correct.problem ?? correct.error);
  assert.deepEqual(correct.regions.map(r => r.element), []);
  assert.equal(shifted.placement, false, shifted.error);
  assert.match(shifted.problem, /Files.*instead of/);
});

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
  await t.test('a reserved text name draws the same letters, and placement catches a stale value', async () => {
    const sample = structuredClone(samples.find(item => item.component === 'signs-placed'));
    sample.masters.word.defaults[0].property = 'label';
    for (const instance of sample.script.instances) {
      if (instance.key === 'word') instance.overrides[0].property = 'label';
    }
    const item = await captureSample(sample);
    const spec = structuredClone(item.capture.spec);
    const words = all(spec).filter(n => n.t === 'instance' && n.of === 'word');
    // A stale list is repaired from the browser. A stale drawing must still fail.
    words[1].text = words[0].text;
    const listed = structuredClone(spec);
    words[1].boxes[0].text = words[0].text.label;
    const [correct, repaired, stale] = await draw([item, { ...item, spec: listed }, { ...item, spec }], { jobs: 2 });
    assert.equal(repaired.placement, true, repaired.problem ?? repaired.error);
    assert.deepEqual(repaired.renders, correct.renders);
    assert.equal(correct.placement, true, correct.problem ?? correct.error);
    assert.deepEqual(correct.renders, rows[right.findIndex(i => i.component === sample.component)].renders);
    assert.equal(stale.placement, false, stale.error);
    assert.match(stale.problem, /label.*Shut.*🚀 up/);
  });
  await t.test('a neighbouring font subset never replaces a sign or leaves an empty box', async () => {
    const signs = right.filter(item => ['signs', 'signs-entry', 'signs-words', 'japanese', 'signs-label', 'native', 'machine', 'log', 'buttons'].includes(item.component));
    const subsets = signs.flatMap(i => i.capture.fonts).filter(f => f.from && f.data);
    assert.ok(subsets.some(a => subsets.some(b => a.from === b.from && a.data !== b.data)));
    const cases = [signs, [...signs].reverse()];
    const batches = cases.map(items => {
      const fonts = [...new Map(items.flatMap(i => i.capture.fonts).map(f => [JSON.stringify(f), f])).values()];
      return { group: items.map((item, i) => ({ ...item, capture: { ...item.capture, fonts: i ? null : fonts } })) };
    });
    const answers = await draw(batches, { jobs: 1 });
    for (const [i, items] of cases.entries()) {
      assert.equal(answers[i].error, undefined);
      for (const [n, item] of items.entries()) {
        const single = rows[right.indexOf(item)], together = answers[i].checks[n];
        assert.equal(together.placement, true, item.component);
        assert.deepEqual(together.renders, single.renders, item.component);
      }
    }
  });
  await t.test('a background has two editable paints while hard stops and opaque mixed colours stay pictures', () => {
    const spec = right.find(i => i.component === 'glow').capture.spec;
    assert.deepEqual(spec.gradients.map(g => g.linear), [true, false]);
    assert.deepEqual(spec.gradients[1].points, [[240, -24], [580, -24], [240, 136]]);
    assert.deepEqual(spec.picture.pictures, []);
    assert.ok(!spec.image);
    assert.ok(right.find(i => i.component === 'bar').capture.spec.image);
    assert.ok(right.find(i => i.component === 'mixed').capture.spec.children[0].image);
  });
  await t.test('a wider copy has its own gradient axes, including on a nested frame', () => {
    for (const name of ['diagonal-copy', 'circular-copy', 'nested-copy']) {
      const { capture, masters } = right.find(i => i.component === name);
      const copy = capture.spec.children[0], master = masters[copy.of].spec;
      const a = master.gradients ?? master.children[0].gradients, b = copy.gradients ?? copy.boxes[0].gradients;
      assert.notDeepEqual(b[0].points, a[0].points);
    }
  });
  await t.test('the clamp keeps the original value and draws a separate mark on the second line', () => {
    const spec = right.find(i => i.component === 'clamped').capture.spec;
    const words = text(spec, 'Paper'), mark = text(spec, '…');
    assert.equal(words.value, 'Paper lanterns outdoors');
    assert.equal(words.text, 'Paper\nlanterns');
    assert.ok(Math.abs(mark.y - words.y - words.lh) < 0.001);
  });
  await t.test('a block keeps the third line and a clamped blank line starts with the mark', () => {
    const block = right.find(i => i.component === 'unclamped').capture.spec;
    assert.match(text(block, 'A quiet').text, /\nsandy beach$/);
    const empty = right.find(i => i.component === 'empty-line').capture.spec;
    assert.equal(text(empty, '…').x, text(empty, 'First').x);
  });
  await t.test('the capture keeps nothing of the page that the element covers', () => {
    const { spec: { picture } } = right.find(i => i.component === 'panel').capture, { w, h, data } = decode(Buffer.from(picture.backdrop, 'base64'));
    for (let y = 8; y < h - 8; y++) for (let x = 8; x < w - 8; x++) assert.ok([0, 255].includes(data[(y * w + x) * 4]), `${x},${y}`);
  });
  await t.test('a label on two lines and the one after it keep their properties', () => {
    const texts = [];
    (function visit(n) { if (n.t === 'text') texts.push([n.prop, n.text.replace('\n', ' ')]); n.children?.forEach(visit); })(right.find(i => i.component === 'wrapped').capture.spec);
    assert.deepEqual(texts, [['Label', 'Alpha Bravo'], ['Action', 'Go']]);
  });
  // The fonts of the machine decide which of the two ways a character takes, and it must take one of them.
  for (const [component, text] of [['signs', '❯✓▲'], ['signs-words', '✓▲'], ['japanese', '東京'], ['emoji', '🚀'], ['signs-entry', '❯🚀'],
    ['signs-marks', '🚀'], ['sign-only', '🚀'], ['signs-only', '🚀🎉'], ['signs-placed', '🚀🎉']]) {
    await t.test(`${component} has a font or a named picture for every character that its font lacks`, () => {
      const { fonts, spec } = right.find(i => i.component === component).capture;
      const known = fonts.map(f => f.characters ?? '').join('') + spec.picture.pictures.map(p => p.name).join('');
      for (const c of text) assert.ok(known.includes(c), `"${c}" is in none of ${JSON.stringify(known)}`);
    });
  }
  for (const row of rows.slice(0, right.length)) {
    await t.test(`${row.component} ${row.state} is drawn faithfully`, () => {
      assert.equal(row.error, undefined);
      assert.equal(row.placement, true, row.problem);
      if (forPerson[row.component]) {
        assert.ok(row.regions.length && row.regions.every(r => r.verdict === 'review' && r.element.includes(forPerson[row.component])), JSON.stringify(row.regions.map(r => r.element)));
      } else if (spread.includes(row.component)) {
        assert.ok(row.regions.every(r => r.verdict === 'review'), JSON.stringify(row.regions.map(r => [r.verdict, r.element])));
      } else assert.deepEqual(row.regions, [], JSON.stringify(row.regions.map(r => [r.x, r.y, r.w, r.h, r.scores, r.element])));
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

test('a font that forbids a copy in a document is not used', async () => {
  const browser = await chromium.launch();
  try {
    const context = await browser.newContext(), origin = 'https://studio.invalid';
    await context.route('**/*', route => route.fulfill({ status: 200, contentType: 'text/html', body: '' }));
    await context.grantPermissions(['local-fonts'], { origin });
    const page = await context.newPage();
    await page.goto(origin);
    await page.evaluate(readFileSync(new URL('lib/capture.js', import.meta.url), 'utf8'));
    const session = await context.newCDPSession(page);
    const { result } = await session.send('Runtime.evaluate', { userGesture: true, awaitPromise: true, returnByValue: true, expression: `(async () => {
      for (const font of await queryLocalFonts()) {
        const file = await (await font.blob()).arrayBuffer(), d = new DataView(file), subset = () => window.uiCapture.subset(file, font.postscriptName, 'Az', false, false)?.length ?? 0;
        if (d.getUint32(0) !== 0x10000) continue;
        let at = 0;
        for (let i = 0; i < d.getUint16(4); i++) if (d.getUint32(12 + i * 16) === 0x4f532f32) at = d.getUint32(20 + i * 16) + 8;
        if (!at) continue;
        const sizes = [0, 8, 2, 4, 0x100, 0x200].map(flag => { d.setUint16(at, flag); return subset(); });
        if (sizes[0]) return { file: file.byteLength, sizes };
      }
    })()` });
    const { file, sizes: [free, editable, ...forbidden] } = result.value;
    assert.ok(free > 0 && free < file && editable === free, JSON.stringify(result.value));
    assert.deepEqual(forbidden, [0, 0, 0, 0]);
  } finally { await browser.close(); }
});

test('a component that is larger than the server takes is refused before its picture', async () => {
  await assert.rejects(captureSample({ component: 'huge', state: 'default', script: { selector: '#huge', route: '/plain#huge' } }), /"tooLarge":true/);
});

test('a character that must be a picture can lie outside the page', async () => {
  const html = '<!doctype html><meta charset="utf-8"><style>body,ul{margin:0;padding:0}li::marker{content:"🚀 "}</style><ul><li>Order</ul>' +
    '<div style="overflow:hidden;white-space:nowrap;width:200px">Ship <span style="padding-left:3000px">🚀 far</span><b style="position:absolute;left:-5px">🚀 near</b></div>';
  const { spec } = await studio({ capture: { route: '/' } }, () => ({ status: 200, headers: { 'content-type': 'text/html' }, body: Buffer.from(html).toString('base64') }));
  assert.deepEqual(spec.picture.pictures.map(p => p.name).sort(), ['🚀', '🚀', '🚀']);
});

test('a blocked frame leaves the rest of the screen in the capture', async () => {
  const html = '<h1>Toolbar</h1><iframe hidden></iframe><iframe src="https://external.invalid/frame?private"></iframe>';
  const capture = await studio({ capture: { route: '/' } }, () => ({
    status: 200, headers: { 'content-type': 'text/html' }, body: Buffer.from(html).toString('base64'),
  }));
  assert.deepEqual(capture.blockedFrames, [2]);
  assert.equal(text(capture.spec, 'Toolbar').text, 'Toolbar');
  assert.doesNotMatch(JSON.stringify(capture), /external\.invalid|private/);
});

test('a frame far down the page is loaded, and a broken frame that nobody sees does not matter', async () => {
  const pages = { '/': '<iframe title="Late" loading="lazy" src="/late" style="display:block;margin-top:4500px"></iframe><iframe title="Whole" src="/whole"></iframe>',
    '/late': 'Content', '/whole': 'Content<iframe src="/broken" style="display:none"></iframe><iframe src="/broken" style="visibility:hidden"></iframe>' +
      '<iframe loading="lazy" src="/broken" style="display:block;margin-top:9000px"></iframe>' };
  const capture = await studio({ capture: { route: '/' } }, ({ target }) =>
    ({ status: pages[target] ? 200 : 500, headers: { 'content-type': 'text/html' }, body: Buffer.from(pages[target] ?? 'Error').toString('base64') }));
  for (const name of ['Late', 'Whole']) assert.ok(layer(capture.spec, name).image && !layer(capture.spec, name).unloaded, name);
});

test('a frame that did not load is empty in the drawing, and the check names it', async () => {
  const pages = { '/': '<iframe title="Good" src="/good"></iframe><iframe title="Broken" src="/broken"></iframe><iframe title="Refused" src="/refused"></iframe>' +
    '<iframe title="Around" src="/around"></iframe>', '/good': 'Content', '/around': '<iframe src="/broken"></iframe>' };
  const capture = await studio({ capture: { route: '/' } }, ({ target }) => target === '/broken' ? { status: 0 }
    : { status: pages[target] ? 200 : 500, headers: { 'content-type': 'text/html' }, body: Buffer.from(pages[target] ?? 'Error').toString('base64') });
  const frames = Object.fromEntries(['Good', 'Broken', 'Refused', 'Around'].map(name => [name, layer(capture.spec, name)]));
  assert.ok(frames.Good.image && !frames.Good.unloaded);
  for (const name of ['Broken', 'Refused', 'Around']) assert.ok(frames[name].unloaded && !frames[name].image, name);
  assert.deepEqual(capture.blockedFrames, []);
  assert.equal(capture.spec.picture.pictures.some(p => /Broken|Refused|Around/.test(p.name)), false);
  const [row] = await replay([{ component: 'page', state: 'default', capture }], { jobs });
  assert.equal(row.placement, false);
  assert.match(row.problem, /"Broken" holds a page that did not load/);
});

test('the page is as before after a capture', async () => {
  const browser = await chromium.launch();
  try {
    const page = await browser.newPage(), html = () => page.evaluate(() => document.documentElement.outerHTML);
    await page.setContent('<style>b::before{content:"new ";color:#b3261e}</style><b id="a" style="color:#1d2433">order <input type="checkbox"></b><i>beside</i>');
    const texts = () => page.evaluate(() => [...document.querySelector('i').childNodes].map(n => n.data));
    await page.evaluate(() => document.querySelector('i').append(' the', ' order'));
    await page.evaluate(readFileSync(new URL('lib/capture.js', import.meta.url), 'utf8'));
    const before = await html();
    const during = await page.evaluate(() => {
      const el = document.querySelector('#a');
      window.uiCapture.freeze();
      window.uiCapture.markInstance(document.querySelector('i'), 'other', {}, {}, 'i');
      window.uiCapture.component(el, 'a', {});
      const html = document.documentElement.outerHTML;
      window.uiCapture.restore();
      return html;
    });
    assert.match(during, /uic-pseudo/);
    assert.equal(await html(), before);
    assert.deepEqual(await texts(), ['beside', ' the', ' order']);
  } finally { await browser.close(); }
});

function detail(id, selector, master) {
  const script = { route: '/instances', selector: '#' + id };
  if (selector) script.instances = [{ key: 'part', selector: '#' + id + ' ' + selector }];
  return captureSample({ component: id, state: 'default', script,
    masters: master && { part: { route: script.route, selector: master } } });
}

async function matchesBrowser(item) {
  const [row] = await replay([item], { jobs: 1 });
  assert.equal(row.placement, true, row.problem ?? row.error);
  assert.deepEqual(row.regions.map(r => r.element), []);
}

test('a count that changes after its text was joined shows the new number', async () => {
  const { capture } = await captureSample({ script: { selector: '#late-count', route: '/lines' } });
  assert.match(JSON.stringify(capture.spec), /Open · 7 of 12/);
});

test('a text that grows after it was joined grows at its end', async () => {
  const { capture } = await captureSample({ script: { selector: '#late-word', route: '/lines' } });
  const texts = [];
  (function visit(n) { if (n.t === 'text') texts.push(n.text); n.children?.forEach(visit); })(capture.spec);
  assert.deepEqual(texts, ['Price: 123']);
});

test('the picture that a placed component gets from the page counts as a picture', async () => {
  const script = { selector: '#chart-placed', route: '/lines' };
  const count = async instances => (await captureSample({ script: { ...script, instances } })).capture.spec.picture.pictures;
  const alone = await count();
  assert.equal(alone[0].name, 'Growth');
  assert.ok(alone[0].share > 0.3);
  assert.deepEqual(await count([{ key: 'chart', selector: '#chart-placed section' }]), alone);
});

test('a row keeps the overlap of its children', async () => {
  const item = await detail('pair');
  assert.equal(item.capture.spec.children[1].x, 13);
  await matchesBrowser(item);
});

test('a clipped strip keeps its border over a placed underline', async () => {
  const item = await detail('strip', 'a', '#other-strip a');
  assert.equal(item.capture.spec.children[0].boxes[0].h, 2);
  await matchesBrowser(item);
});

test('a placed shortcut keeps the weight of its master', async () => {
  const items = await Promise.all(['medium', 'regular'].map(id => detail('shortcuts', '.key', '#' + id)));
  const [same, lighter] = await replay(items, { jobs: 2 });
  assert.equal(same.pass, true, same.problem ?? same.error);
  assert.equal(lighter.placement, true, lighter.problem ?? lighter.error);
  assert.ok(lighter.regions.length);
});

test('right-aligned headings keep their letter spacing', async () => {
  await matchesBrowser(await detail('columns'));
});

test('positive and negative letter spacing keep left, centred and right headings aligned', async () => {
  await matchesBrowser(await detail('spaced-headings'));
});

test('a tightly spaced label does not move the next icon in a row', async () => {
  const item = await detail('spaced-row');
  assert.equal(item.capture.spec.layout.dir, 'row');
  await matchesBrowser(item);
});

test('small icons keep a long arc, a rounded rectangle and a circle', async () => {
  const item = await detail('symbols');
  // The arc is just over two thirds of a turn, so the browser uses three curves.
  assert.equal(item.capture.spec.children[0].markup.match(/C/g).length, 3);
  await matchesBrowser(item);
});

test('the editor keeps the browser lines in a placed label and an ordinary heading', async () => {
  const item = await detail('menu-lines', '.menu-label', '#menu-label');
  const [label, heading] = item.capture.spec.children;
  const names = [label.boxes[0].text, heading.text];
  const [saved, ...broken] = await draw([{ ...item, inspectText: names }, ...names.map(narrowText => ({ ...item, narrowText }))], { jobs: 3 });
  assert.equal(saved.placement, true, saved.problem ?? saved.error);
  assert.deepEqual(saved.lines, [1, 1]);
  for (const [i, narrow] of broken.entries()) {
    assert.equal(narrow.placement, false, narrow.error);
    assert.ok(narrow.problem.includes(names[i]), narrow.problem);
    assert.match(narrow.problem, /2 lines.*1/);
  }
});

test('a placed button keeps words missing from the listed label', async () => {
  const item = await captureSample({ component: 'long-action', state: 'default',
    masters: { action: { route: '/instances', selector: '#action', defaults: [{ property: 'Label', value: 'Go' }] } },
    script: { route: '/instances', selector: '#long-action', instances: [
      { key: 'action', selector: '#long-action button', overrides: [{ property: 'Label', value: 'Reserve' }] },
    ] } });
  const spec = structuredClone(item.capture.spec);
  spec.children[0].boxes[0].text = 'Reserve';
  const [correct, short] = await replay([item, { ...item, spec }], { jobs: 2 });
  assert.equal(short.placement, false, short.error ?? 'The shortened label passed.');
  assert.match(short.problem, /Reserve a table for two/);
  assert.equal(correct.placement, true, correct.problem ?? correct.error);
  assert.deepEqual(correct.regions.map(r => r.element), []);
});

test('a frame below the viewport keeps its visible corner at the original size', async () => {
  const html = '<style>body{margin:0;overflow:hidden}iframe{position:absolute;top:720px;width:160px;height:140px;border:0}</style><div style="height:800px;position:relative;overflow:hidden"><iframe src="/inside"></iframe></div>';
  const inside = '<style>body{margin:0;background:#eef}div{border-left:12px solid #278;background:#463;height:26px}</style><div></div>';
  const capture = await studio({ capture: { route: '/' } }, ({ target }) => ({
    status: 200, headers: { 'content-type': 'text/html' }, body: Buffer.from(target === '/' ? html : inside).toString('base64'),
  }));
  await matchesBrowser({ component: 'low-frame', state: 'default', capture });
});

test('a very tall background in a scrolled box does not stop the page', async () => {
  const html = '<style>body{margin:0}main{height:300px;width:200px;overflow:auto}div{height:20000px;background:linear-gradient(90deg,#274,#8bd)}</style><main><div></div></main>';
  const take = source => studio({ capture: { route: '/' } }, () => ({
    status: 200, headers: { 'content-type': 'text/html' }, body: Buffer.from(source).toString('base64'),
  }));
  const painted = await take(html);
  assert.ok(all(painted.spec).some(n => n.gradients));
  await matchesBrowser({ component: 'tall-paint', state: 'default', capture: painted });
  // A tiled gradient still needs a picture.
  const capture = await take(html.replace('linear-gradient', 'repeating-linear-gradient'));
  // Such a picture cannot be filled in. The page is still captured, and the check names the part.
  const [row] = await replay([{ component: 'tall-background', state: 'default', capture }], { jobs: 1 });
  assert.equal(row.placement, true, row.problem ?? row.error);
  assert.deepEqual(row.regions.map(r => r.element), ['main']);
});

test('a scaled caption keeps the fractional width of its longest line', async () => {
  const item = await detail('small-caption');
  const [result] = await draw([item], { jobs: 1 });
  assert.equal(result.placement, true, result.problem ?? result.error);
});

test('an icon containing text keeps its letters as a picture', async () => {
  const item = await detail('letter-icon');
  assert.ok(item.capture.spec.children.some(n => n.t === 'svg' && !n.markup.includes('<title')));
  await matchesBrowser(item);
  assert.ok(item.capture.spec.picture.pictures.some(p => p.name === 'icon' && p.share > 0));
});

test('a scaled placement shrinks the label, mark and border together', async () => {
  const item = await detail('half-action', 'button', '#full-action');
  await matchesBrowser(item);
  assert.ok(item.capture.spec.picture.scaled.some(box => box[6] === 0.500013));
});

test('a file input without the usual appearance still shows its button', async () => {
  const item = await detail('file-box');
  await matchesBrowser(item);
  assert.ok(item.capture.spec.children[0].image);
});

for (const id of ['short-line', 'long-line']) test(`a scaled single line keeps its fractional width (${id})`, async () => {
  const item = await detail(id);
  const [result] = await draw([item], { jobs: 1 });
  assert.equal(result.placement, true, result.problem ?? result.error);
});

test('a sharp inner shadow leaves the border around a mark', async () => {
  await matchesBrowser(await detail('spot'));
});

test('a centred label and its placed button keep the same baseline', async () => {
  await matchesBrowser(await detail('center-labels', 'button', '#option'));
});

test('a counter in generated text follows the visible items', async () => {
  const item = await detail('tickets');
  await matchesBrowser(item);
  const labels = all(item.capture.spec).filter(n => n.name === 'pseudo::before');
  assert.deepEqual(labels.map(n => all(n).map(c => c.text).join('')), ['#V', '#VII']);
});

test('inside and outside bullets stand beside the first word', async () => {
  const item = await detail('bullets');
  await matchesBrowser(item);
  assert.equal(all(item.capture.spec).filter(n => n.name === 'marker').length, 6);
});

test('a nested icon keeps its view box separate from the outer line', async () => {
  const item = await detail('branch');
  await matchesBrowser(item);
  assert.ok(all(item.capture.spec).some(n => n.t === 'svg'));
});

test('redrawing a title keeps its saved layer, skips identical writes and protects a changed snapshot', async () => {
  const take = title => studio({capture:{route:'/git'}}, () => ({
    status:200, headers:{'content-type':'text/html'}, body:Buffer.from(`<!doctype html>
      <style>h2 { flex:1; overflow-wrap:anywhere; font-size:16px } .head { display:flex; width:360px }</style>
      <div role="dialog" aria-label="${title}"><div class="head"><h2>${title}</h2><button>Close</button></div></div>`).toString('base64'),
  }));
  const capture = await take('Merge branch'), next = await take('Merge branch now');
  const before = text(capture.spec,'Merge'), after = text(next.spec,'Merge');
  const [patched, same, manual] = await draw([
    {component:'Git',state:'Merge',capture,redraw:{before,after,next}},
    {component:'Git',state:'Merge',capture,redraw:{next:capture}},
    {component:'Git',state:'Merge',capture,redraw:{before,after,next,edited:true}},
  ],{jobs:3});
  assert.ok(!patched.error,patched.error);
  assert.equal(patched.drawing.redrawn,true);
  assert.equal(patched.drawing.layers[after.name][0],patched.original.layers[before.name][0]);
  assert.equal(patched.check.placement,true,patched.check.problem);
  assert.equal(patched.check.interaction,true);
  assert.equal(same.saved,false);
  assert.equal(same.drawing.reused,true);
  assert.equal(manual.saved,false);
  assert.equal(manual.drawing.preserved,true);
  assert.equal(manual.drawing.layers[after.name],undefined);
});

test('a rotated disclosure preserves its editable glyph and the direction of the open folder', async () => {
  const items = await pool(['light', 'dark'], 2, component => captureSample({ component, state: 'default', script: { route: '/disclosure', selector: '#' + component } }));
  for (const [i, item] of items.entries()) {
    const arrows = all(item.capture.spec).filter(n => n.name === 'pseudo::after');
    assert.deepEqual(arrows.map(n => n.rotate ?? 0), i ? [-90] : [0, 90]);
    assert.ok(arrows.every(n => n.children[0].text === '›' && n.w < n.h));
  }
  const bad = structuredClone(items[1]);
  bad.spec = structuredClone(bad.capture.spec);
  delete layer(bad.spec, 'pseudo::after').rotate;
  const [light, dark, sideways] = await replay([...items, bad], { jobs: 3 });
  for (const row of [light, dark]) assert.ok(row.pass, row.error || row.problem || row.regions.map(r => r.element).join(', '));
  assert.equal(sideways.placement, false);
  assert.match(sideways.problem, /rotation/);
  assert.ok(sideways.regions.length > 0);
});

test('placed disclosures can open or close independently of their master', async () => {
  const items = await pool([true, false], 2, open => {
    const selector = expanded => '#light details' + (expanded ? '[open]' : ':not([open])') + ' summary';
    return captureSample({ component: 'list', state: open ? 'open' : 'closed',
      masters: { summary: { route: '/disclosure', selector: selector(!open), defaults: [{ property: 'Label', value: open ? 'Closed' : 'Open' }] } },
      script: { route: '/disclosure', selector: '#light', instances: [{ key: 'summary', selector: selector(open), overrides: [{ property: 'Label', value: open ? 'Open' : 'Closed' }] }] } });
  });
  for (const row of await replay(items, { jobs: 2 })) assert.ok(row.pass, row.error || row.problem || row.regions.map(r => r.element).join(', '));
});

test('rotated labels leave picture glyphs and non-uniform scaling in browser coordinates', async () => {
  const html = '<!doctype html><meta charset="utf-8"><style>body{padding:80px}span{display:block;transform:rotate(90deg);width:46px;font-size:24px;margin:50px}</style>' +
    '<span>A🚀</span><span style="scale:1.5 1">Turn</span>';
  const { spec } = await studio({ capture: { route: '/' } }, () => ({
    status: 200, headers: { 'content-type': 'text/html' }, body: Buffer.from(html).toString('base64'),
  }));
  assert.ok(spec.picture.pictures.some(p => p.name === '🚀'));
  assert.deepEqual(all(spec).filter(n => n.rotate).map(n => n.name), []);
});
