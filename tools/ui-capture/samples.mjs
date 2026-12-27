// The sample components of the capture test, and a server for their page that needs no network.
import { readFileSync } from 'node:fs';
import { studio } from './replay.mjs';

const read = path => readFileSync(new URL(path, import.meta.url));
const files = new Map([
  ['/', ['samples/index.html', 'text/html; charset=utf-8']],
  ['/plain', ['samples/plain.html', 'text/html; charset=utf-8']],
  ['/text', ['samples/text.html', 'text/html; charset=utf-8']],
  ['/fonts/inter.woff2', ['../../third_party/inter/InterVariable-latin.woff2', 'font/woff2']],
  ['/fonts/mono.woff2', ['../../third_party/jetbrains-mono/JetBrainsMono-latin.woff2', 'font/woff2']],
]);

export const samples = [
  ...['button', 'button-main', 'button-off', 'badge', 'face', 'icon', 'tab', 'meter', 'gauge', 'route', 'switch', 'card', 'toast', 'menu', 'dialog',
    'code', 'prose', 'form', 'composer', 'table', 'steps', 'quote', 'bar', 'fields', 'note', 'price', 'glass', 'notice', 'at', 'greeting'].map(id => ({ component: id, state: 'default', script: { selector: '#' + id } })),
  { component: 'button', state: 'focused', script: { selector: '#button', focus: '#button' } },
  { component: 'composer', state: 'focused', script: { selector: '#composer', focus: '#composer textarea' } },
  { component: 'native', state: 'default', script: { selector: '#native', route: '/#native' } },
  ...['white-card', 'gradient', 'over', 'search', 'long', 'panel', 'translucent', 'spill', 'corner', 'date', 'progress'].map(id => ({ component: id, state: 'default', script: { selector: '#' + id, route: '/plain' } })),
  { component: 'search', state: 'focused', script: { selector: '#search', route: '/plain', focus: '#search input' } },
  { component: 'body', state: 'default', script: { selector: 'body', route: '/plain#tinted' } },
  ...['numbers', 'numbers-plain', 'numbers-bold', 'letters', 'roman', 'padded', 'right-to-left', 'no-numbers', 'own-numbers', 'counted', 'counted-roman', 'words-wide', 'digits', 'code-line', 'code-middle', 'code-block', 'code-tabs', 'words-tabs', 'entry', 'editor']
    .map(id => ({ component: id, state: 'default', script: { selector: '#' + id, route: '/text' } })),
  ...['signs', 'signs-words', 'japanese', 'emoji', 'signs-entry'].map(id => ({ component: id, state: 'default', script: { selector: '#' + id, route: '/text' } })),
  { component: 'signs-label', state: 'default', script: { selector: '#signs-label', route: '/text', defaults: [{ property: 'Label', value: 'Ship 🚀 it ✓ now' }] } },
  { component: 'page', state: 'default', script: {} },
];

/** Captures one sample with the client's program. */
export async function captureSample({ component, state, script }) {
  const capture = await studio({ capture: { route: '/', ...script } }, ({ target }) => {
    const file = files.get(target);
    return file ? { status: 200, headers: { 'content-type': file[1] }, body: read(file[0]).toString('base64') } : { status: 404, headers: {}, body: '' };
  });
  return { component, state, capture };
}
