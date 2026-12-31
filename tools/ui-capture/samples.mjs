// The sample components of the capture test, and a server for their page that needs no network.
import { readFileSync } from 'node:fs';
import { studio } from './replay.mjs';

const read = path => readFileSync(new URL(path, import.meta.url));
const files = new Map([
  ['/disclosure', ['samples/disclosure.html', 'text/html; charset=utf-8']],
  ['/scoped-chat.css', ['../../src/client/ui/src/css/scoped-chat.css', 'text/css']],
  ['/', ['samples/index.html', 'text/html; charset=utf-8']],
  ['/plain', ['samples/plain.html', 'text/html; charset=utf-8']],
  ['/text', ['samples/text.html', 'text/html; charset=utf-8']],
  ['/details', ['samples/details.html', 'text/html; charset=utf-8']],
  ['/native', ['samples/native.html', 'text/html; charset=utf-8']],
  ['/parts', ['samples/parts.html', 'text/html; charset=utf-8']],
  ['/lines', ['samples/lines.html', 'text/html; charset=utf-8']],
  ['/floating', ['samples/floating.html', 'text/html; charset=utf-8']],
  ['/dialogs', ['samples/dialogs.html', 'text/html; charset=utf-8']],
  ['/layers', ['samples/layers.html', 'text/html; charset=utf-8']],
  ['/framed', ['samples/framed.html', 'text/html; charset=utf-8']],
  ['/edges', ['samples/edges.html', 'text/html; charset=utf-8']],
  ['/stacked', ['samples/stacked.html', 'text/html; charset=utf-8']],
  ['/kept', ['samples/kept.html', 'text/html; charset=utf-8']],
  ['/instances', ['samples/instances.html', 'text/html; charset=utf-8']],
  ['/fonts/inter.woff2', ['../../third_party/inter/InterVariable-latin.woff2', 'font/woff2']],
  ['/fonts/mono.woff2', ['../../third_party/jetbrains-mono/JetBrainsMono-latin.woff2', 'font/woff2']],
]);

const label = (id, value) => ({ component: id, state: 'default', script: { selector: '#' + id, route: '/text', defaults: [{ property: 'Label', value }] } });
const stories = { short: 'Small village', long: 'A quiet harbour town with two markets, a museum and a long sandy beach' };
export const samples = [
  ...['glow', 'clamped', 'shortened', 'bordered-lines', 'unclamped', 'empty-line', 'mixed'].map(id => ({ component: id, state: 'default', script: { selector: '#' + id, route: '/details' } })),
  { component: 'clamped-property', state: 'default', script: { selector: '#long-copy article', route: '/details', defaults: [{ property: 'Text', value: stories.long }] } },
  ...[['long', 'short'], ['short', 'long']].map(([master, copy]) => ({ component: copy + '-copy', state: 'default',
    masters: { story: { selector: '#' + master + '-copy article', route: '/details', defaults: [{ property: 'Text', value: stories[master] }] } },
    script: { selector: '#' + copy + '-copy', route: '/details', instances: [{ key: 'story', selector: '#' + copy + '-copy article', overrides: [{ property: 'Text', value: stories[copy] }] }] } })),
  ...['diagonal', 'circular', 'scaled-save', 'wash'].map(id => ({ component: id + '-copy', state: 'default',
    masters: { save: { selector: '#' + id, route: '/details' } },
    script: { selector: '#' + id + '-copy', route: '/details', instances: [{ key: 'save', selector: '#' + id + '-copy .save' }] } })),
  { component: 'nested-copy', state: 'default', masters: { panel: { selector: '#nested', route: '/details' } },
    script: { selector: '#nested-copy', route: '/details', instances: [{ key: 'panel', selector: '#nested-copy > div' }] } },
  { component: 'bordered-placed', state: 'default', masters: { list: { selector: '#bordered-lines', route: '/details' } },
    script: { selector: '#bordered-placed', route: '/details', instances: [{ key: 'list', selector: '#bordered-lines' }] } },
  ...['button', 'button-main', 'button-off', 'badge', 'face', 'icon', 'tab', 'meter', 'gauge', 'route', 'switch', 'card', 'toast', 'menu', 'dialog',
    'code', 'prose', 'form', 'composer', 'table', 'steps', 'quote', 'bar', 'fields', 'note', 'price', 'glass', 'notice', 'at', 'greeting'].map(id => ({ component: id, state: 'default', script: { selector: '#' + id } })),
  { component: 'button', state: 'focused', script: { selector: '#button', focus: '#button' } },
  { component: 'composer', state: 'focused', script: { selector: '#composer', focus: '#composer textarea' } },
  { component: 'native', state: 'default', script: { selector: '#native', route: '/#native' } },
  ...['white-card', 'gradient', 'over', 'search', 'long', 'panel', 'translucent', 'spill', 'corner', 'badges', 'date', 'progress'].map(id => ({ component: id, state: 'default', script: { selector: '#' + id, route: '/plain' } })),
  { component: 'searched', state: 'focused', script: { selector: '#searched', route: '/layers', focus: '#searched input' } },
  { component: 'unmarked', state: 'focused', script: { selector: '#unmarked', route: '/layers', focus: '#unmarked input' } },
  { component: 'searched', state: 'hovered', script: { selector: '#searched', route: '/layers', hover: '#searched input' } },
  { component: 'search', state: 'focused', script: { selector: '#search', route: '/plain', focus: '#search input' } },
  { component: 'body', state: 'default', script: { selector: 'body', route: '/plain#tinted' } },
  ...['numbers', 'numbers-plain', 'numbers-bold', 'letters', 'roman', 'padded', 'right-to-left', 'no-numbers', 'own-numbers', 'counted', 'counted-roman', 'counted-spoken', 'unmarked-spoken', 'signs-marks', 'words-wide', 'digits', 'code-line', 'code-middle', 'code-block', 'code-tabs', 'words-tabs', 'entry', 'editor']
    .map(id => ({ component: id, state: 'default', script: { selector: '#' + id, route: '/text' } })),
  ...['signs', 'signs-words', 'japanese', 'emoji', 'signs-entry'].map(id => ({ component: id, state: 'default', script: { selector: '#' + id, route: '/text' } })),
  label('signs-label', 'Ship 🚀 it ✓ now'),
  label('sign-only', '🚀'), label('signs-only', '🚀 🎉'),
  // A label on two lines before another one: each keeps its own property.
  { component: 'wrapped', state: 'default', script: { selector: '#wrapped', route: '/text', defaults: [{ property: 'Label', value: 'Alpha Bravo' }, { property: 'Action', value: 'Go' }] } },
  // The instances of two components, whose labels need a picture in one of them or in both.
  { component: 'signs-placed', state: 'default', masters: { sign: label('sign-only', '🚀').script, word: label('word-only', 'Open').script },
    script: { selector: '#signs-placed', route: '/text', instances: [['sign', 1, '🚀'], ['sign', 2, '🎉'], ['word', 3, '🚀 up'], ['word', 4, 'Shut']]
      .map(([key, nth, value]) => ({ key, selector: `#signs-placed > :nth-child(${nth})`, overrides: [{ property: 'Label', value }] })) } },
  ...['frames', 'frame-only', 'buttons', 'raised', 'fields-native', 'canvas', 'spinner', 'waves', 'machine', 'log', 'folded'].map(id => ({ component: id, state: 'default', script: { selector: '#' + id, route: '/native' } })),
  ...['hidden-parts', 'scaled', 'zoomed', 'legends', 'arrows', 'cut', 'usage', 'times', 'rings'].map(id => ({ component: id, state: 'default', script: { selector: '#' + id, route: '/parts' } })),
  ...['dashes', 'dots', 'dash-list', 'dash-focus', 'dash-table', 'accent-list', 'after-bold', 'triangles', 'triangles-small', 'in-row', 'spaced', 'long-spaced', 'dark-area', 'faded-ring', 'shut-panel', 'long-hint', 'button-hint', 'late-text'].map(id => ({ component: id, state: 'default', script: { selector: '#' + id, route: '/lines' } })),
  { component: 'dash-placed', state: 'default', masters: { chip: { selector: '#chip-one span', route: '/lines', defaults: [{ property: 'Label', value: 'Draft' }] } },
    script: { selector: '#dash-placed', route: '/lines', instances: [['Waiting', 1], ['Off', 2]].map(([value, nth]) => ({ key: 'chip', selector: `#dash-placed span:nth-child(${nth})`, overrides: [{ property: 'Label', value }] })) } },
  // The page hides the triangle of one placed part.
  { component: 'folds', state: 'default', masters: { fold: { selector: '#fold-one details', route: '/lines', defaults: [{ property: 'Label', value: 'More' }] } },
    script: { selector: '#folds', route: '/lines', instances: [['Without a mark', 1], ['With a mark', 2]].map(([value, nth]) => ({ key: 'fold', selector: `#folds details:nth-child(${nth})`, overrides: [{ property: 'Label', value }] })) } },
  // The page gives placed components a ring, other corners, another shadow and higher lines. A part of one reaches over its round edge.
  { component: 'page-looks', state: 'default', masters: { person: { selector: '#person-one span', route: '/lines', defaults: [{ property: 'Name', value: 'AB' }] }, soft: { selector: '#card-one section', route: '/lines', defaults: [{ property: 'Label', value: 'Plan' }] },
    photo: { selector: '#photo-one span', route: '/lines' }, tall: { selector: '#tall-one button', route: '/lines', defaults: [{ property: 'Label', value: 'Save' }] } },
    script: { selector: '#page-looks', route: '/lines', instances: [...['CD', 'EF'].map((value, i) => ({ key: 'person', selector: `#page-looks .person:nth-child(${i + 1})`, overrides: [{ property: 'Name', value }] })),
      ...['Chosen', 'Other', 'Flat'].map((value, i) => ({ key: 'soft', selector: `#page-looks > section:nth-child(${i + 2})`, overrides: [{ property: 'Label', value }] })),
      { key: 'photo', selector: '#page-looks > .photo' }, { key: 'tall', selector: '#page-looks > button', overrides: [{ property: 'Label', value: 'Save all' }] }] } },
  // The page gives placed badges a ring and other corners than the component has.
  { component: 'own-look', state: 'default', masters: { badge: { selector: '#own-look-one b', route: '/lines', defaults: [{ property: 'Label', value: '3' }] } },
    script: { selector: '#own-look', route: '/lines', instances: [['7', 'p b'], ['12', '> b:nth-child(2)'], ['8', '> b:nth-child(3)'], ['9', '> b:nth-child(4)']].map(([value, at]) => ({ key: 'badge', selector: '#own-look ' + at, overrides: [{ property: 'Label', value }] })) } },
  // The page gives placed buttons a ring or a shadow inside, outside or in both places.
  { component: 'press-changed', state: 'default', masters: { press: { selector: '#press-ringed button', route: '/lines', defaults: [{ property: 'Label', value: 'Save' }] } },
    script: { selector: '#press-changed', route: '/lines', instances: ['Bare', 'Same'].map((value, i) => ({ key: 'press', selector: `#press-changed button:nth-child(${i + 1})`, overrides: [{ property: 'Label', value }] })) } },
  { component: 'press-large', state: 'default', masters: { press: { selector: '#press-one button', route: '/lines', defaults: [{ property: 'Label', value: 'Save' }] } },
    script: { selector: '#press-large', route: '/lines', instances: ['Inner', 'Outer', 'Bare'].map((value, i) => ({ key: 'press', selector: `#press-large button:nth-child(${i + 1})`, overrides: [{ property: 'Label', value }] })) } },
  { component: 'press-placed', state: 'default', masters: { press: { selector: '#press-one button', route: '/lines', defaults: [{ property: 'Label', value: 'Save' }] } },
    script: { selector: '#press-placed', route: '/lines', instances: ['Inner', 'Both', 'Outer', 'Soft'].map((value, i) => ({ key: 'press', selector: `#press-placed button:nth-child(${i + 1})`, overrides: [{ property: 'Label', value }] })) } },
  // The hint of the component is longer than its field, and one of the placed ones is not.
  { component: 'hints-placed', state: 'default', masters: { ask: { selector: '#hint-one label', route: '/lines', defaults: [{ property: 'Label', value: 'Search' }, { property: 'Value', value: 'Find a list by its name or by its day' }] } },
    script: { selector: '#hints-placed', route: '/lines', instances: [['Path', 'Find a file'], ['Room', 'Find a room by its number or its floor']].map(([label, value], i) => ({ key: 'ask', selector: `#hints-placed label:nth-child(${i + 1})`, overrides: [{ property: 'Label', value: label }, { property: 'Value', value }] })) } },
  // The arrow of a list is a part of its background, and the placed lists are narrower or wider than the component.
  { component: 'fields-placed', state: 'default', masters: { pick: { selector: '#field-one label', route: '/lines', defaults: [{ property: 'Label', value: 'Size' }, { property: 'Value', value: 'Small' }] },
    alone: { selector: '#pick-one select', route: '/lines', defaults: [{ property: 'Value', value: 'Flat' }] } },
    script: { selector: '#fields-placed', route: '/lines', instances: [{ key: 'alone', selector: '#fields-placed .alone', overrides: [{ property: 'Value', value: 'Round' }] }, ...[['Colour', 'Green'], ['Paper', 'Thick'], ['Cover', 'Plain']].map(([label, value], i) => ({ key: 'pick', selector: `#fields-placed label:nth-child(${i + 1})`, overrides: [{ property: 'Label', value: label }, { property: 'Value', value }] }))] } },
  // The line of a placed tab lies half on the border of the row that cuts it.
  { component: 'cut-placed', state: 'default', masters: { tab: { selector: '#tab-one a', route: '/parts', defaults: [{ property: 'Label', value: 'Design' }] } },
    script: { selector: '#cut-placed', route: '/parts', instances: [{ key: 'tab', selector: '#cut-placed a', overrides: [{ property: 'Label', value: 'Files' }] }] } },
  { component: 'ring-placed', state: 'default', masters: { count: { selector: '#count-one span', route: '/parts', defaults: [{ property: 'Label', value: '3' }] } },
    script: { selector: '#ring-placed', route: '/parts', instances: [{ key: 'count', selector: '#ring-placed span', overrides: [{ property: 'Label', value: '120' }] }] } },
  ...['lines', 'map', 'squeezed', 'tinted', 'rows', 'grid', 'lifted', 'sticky', 'parts', 'scrolled', 'faded', 'aimed', 'unsearched', 'dotted', 'titled', 'beside', 'columns', 'nodes', 'nodes-large', 'nodes-dashed', 'spanned', 'stuck', 'focused', 'headed', 'bordered', 'sizes'].map(id => ({ component: id, state: 'default', script: { selector: '#' + id, route: '/layers' } })),
  ...[['ringed', 'Save', 'Open file'], ['avatar', 'A', 'M']].map(([id, one, other]) => ({ component: id + '-placed', state: 'default',
    masters: { [id]: { selector: `#${id}-one .${id}`, route: '/layers', defaults: [{ property: 'Label', value: one }] } },
    script: { selector: `#${id}-placed`, route: '/layers', instances: [{ key: id, selector: `#${id}-placed .${id}`, overrides: [{ property: 'Label', value: other }] }] } })),
  // The veil of a dialog lies on the whole page. One listed button is inside of the placed dialog, and one is far down.
  { component: 'veiled', state: 'default', masters: { button: { selector: '#one .btn', route: '/layers', defaults: [{ property: 'Label', value: 'Save' }] }, dialog: { selector: '#dialog-one .box', route: '/layers' } },
    script: { route: '/layers#page', instances: [{ key: 'button', selector: '.btn.first', overrides: [{ property: 'Label', value: 'Open' }] }, { key: 'dialog', selector: '.veil .box' },
      { key: 'inner', selector: '.box .btn', overrides: [{ property: 'Label', value: 'Delete' }] }, { key: 'button', selector: '.far .btn', overrides: [{ property: 'Label', value: 'Load more' }] }] } },
  // Words with a ground on several lines, and cards whose parts touch the round corners.
  ...['words-two', 'words-three', 'words-padded', 'words-cut', 'words-cloned', 'card-shut', 'card-thick', 'card-faint', 'card-faint-thick', 'card-open', 'card-open-thick', 'card-fit', 'card-accent', 'card-low-accent', 'card-low-raised', 'card-low-nested']
    .map(id => ({ component: id, state: 'default', script: { selector: '#' + id, route: '/edges' } })),
  ...['tips-placed', 'tips-single'].map(id => ({ component: id, state: 'default', masters: { tip: { selector: '#tip-one section', route: '/edges' } },
    script: { selector: '#' + id, route: '/edges', instances: [{ key: 'tip', selector: `#${id} section` }] } })),
  ...[['cards-placed', 'card-shut'], ['cards-faint', 'card-faint-thick']].map(([id, one]) => ({ component: id, state: 'default', masters: { card: { selector: `#${one} section`, route: '/edges', defaults: [{ property: 'Title', value: 'Beds' }] } },
    script: { selector: '#' + id, route: '/edges', instances: [{ key: 'card', selector: `#${id} section`, overrides: [{ property: 'Title', value: 'Tools' }] }] } })),
  { component: 'buttons', state: 'hovered', script: { selector: '#buttons', route: '/native', hover: '#buttons :first-child' } },
  { component: 'native-page', state: 'default', script: { route: '/native' } },
  { component: 'floating-page', state: 'default', script: { route: '/floating' } },
  // Parts that hang out of their box or lie above a later one, icons with room inside, and a label cut in a scaled part.
  ...['padded-icon', 'small-label'].map(id => ({ component: id, state: 'default', script: { selector: '#' + id, route: '/stacked' } })),
  { component: 'stacked-page', state: 'default', script: { route: '/stacked' } },
  // Parts that must not leave the box that cuts them or the one that sets their order.
  ...['faces', 'sheets', 'orders', 'side', 'panes'].map(id => ({ component: 'kept-' + id, state: 'default', script: { route: '/kept#' + id } })),
  // A mark hangs out of the component or out of the placed one, and one of these has no shadow.
  ...[['shade-in', 'out'], ['shade-out', 'in'], ['shade-none', 'out']].map(([id, one]) => ({ component: id, state: 'default', masters: { card: { selector: `#shade-${one} section`, route: '/stacked' } },
    script: { selector: '#' + id, route: '/stacked', instances: [{ key: 'card', selector: `#${id} section` }] } })),
  { component: 'dialogs-page', state: 'default', script: { route: '/dialogs' } },
  { component: 'page', state: 'default', script: {} },
];

/** Captures one sample with the client's program. */
export async function captureSample({ component, state, script, masters }) {
  const capture = await studio({ capture: { route: '/', ...script } }, ({ target }) => {
    const file = files.get(target);
    return file ? { status: 200, headers: { 'content-type': file[1] }, body: read(file[0]).toString('base64') } : { status: 404, headers: {}, body: '' };
  });
  const captured = masters && Object.fromEntries(await Promise.all(Object.entries(masters).map(async ([key, script]) => [key, (await captureSample({ script })).capture])));
  return { component, state, capture, ...(masters && { masters: captured }) };
}
