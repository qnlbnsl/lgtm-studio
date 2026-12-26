// The sample components of the capture test, and a server for their page that needs no network.
import { readFileSync } from 'node:fs';
import { studio } from './replay.mjs';

const read = path => readFileSync(new URL(path, import.meta.url));
const files = new Map([
  ['/', ['samples/index.html', 'text/html; charset=utf-8']],
  ['/fonts/inter.woff2', ['../../third_party/inter/InterVariable-latin.woff2', 'font/woff2']],
  ['/fonts/mono.woff2', ['../../third_party/jetbrains-mono/JetBrainsMono-latin.woff2', 'font/woff2']],
]);

export const samples = [
  ...['button', 'button-main', 'button-off', 'badge', 'face', 'icon', 'tab', 'meter', 'gauge', 'route', 'switch', 'card', 'toast', 'menu', 'dialog',
    'code', 'prose', 'form', 'composer', 'table', 'steps', 'quote', 'bar', 'fields', 'note', 'price', 'glass', 'notice', 'at', 'greeting'].map(id => ({ component: id, state: 'default', script: { selector: '#' + id } })),
  { component: 'button', state: 'focused', script: { selector: '#button', focus: '#button' } },
  { component: 'composer', state: 'focused', script: { selector: '#composer', focus: '#composer textarea' } },
  { component: 'native', state: 'default', script: { selector: '#native', route: '/#native' } },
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
