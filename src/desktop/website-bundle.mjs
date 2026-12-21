import { createHash } from 'node:crypto';
import { mkdir, readFile, readdir, rename, rm, writeFile } from 'node:fs/promises';
import { dirname, join } from 'node:path';

const LIST = 'bundle.json';
const TYPES = {
  html: 'text/html; charset=utf-8', js: 'text/javascript; charset=utf-8', mjs: 'text/javascript; charset=utf-8',
  css: 'text/css; charset=utf-8', json: 'application/json', map: 'application/json', txt: 'text/plain; charset=utf-8',
  md: 'text/markdown; charset=utf-8', svg: 'image/svg+xml', png: 'image/png', jpg: 'image/jpeg', jpeg: 'image/jpeg',
  webp: 'image/webp', gif: 'image/gif', ico: 'image/x-icon', woff2: 'font/woff2', woff: 'font/woff', wasm: 'application/wasm',
};
const SEGMENT = /^[A-Za-z0-9_][A-Za-z0-9._-]*$/;
const sha = bytes => createHash('sha256').update(bytes).digest('hex');

// The list is the server's word about its website. Every path stays inside the copy's folder.
function readList(text) {
  const list = JSON.parse(text);
  if (list?.format !== 1 || !Array.isArray(list.files) || !list.files.length || list.files.length > 4000) throw Error('list');
  const paths = new Set();
  let total = 0;
  for (const file of list.files) {
    if (typeof file?.path !== 'string' || file.path.length > 300 || !file.path.split('/').every(part => SEGMENT.test(part)) ||
        file.path === LIST || paths.has(file.path) || !/^[0-9a-f]{64}$/.test(file.sha256) ||
        !Number.isInteger(file.bytes) || file.bytes < 0 || file.bytes > 64 * 1024 * 1024) throw Error('list');
    paths.add(file.path);
    total += file.bytes;
  }
  if (!paths.has('index.html') || total > 128 * 1024 * 1024) throw Error('list');
  const files = list.files.map(({ path, sha256, bytes }) => ({ path, sha256, bytes })).sort((a, b) => (a.path < b.path ? -1 : 1));
  return { id: sha(files.map(file => file.path + '\n' + file.sha256 + '\n').join('')), files };
}

/**
 * A copy of one website on this computer. `page` asks the website's address for its list and brings
 * the copy up to date before it answers. A file that is not in the copy is the server's to answer.
 *
 * The copy is served from memory. Every byte was checked against the list when it was read from the
 * folder or downloaded, so a later change to the folder cannot reach a page.
 */
export function websiteBundle({ dir, base, fetch = globalThis.fetch }) {
  // `good` is the last copy that passed every check. `serving` is what the latest page load uses.
  let good, serving, checking;

  // `bodies` maps each hash to bytes that match it.
  const entries = (list, bodies) => new Map(list.files.flatMap(file => {
    const type = TYPES[file.path.slice(file.path.lastIndexOf('.') + 1).toLowerCase()];
    return type ? [[file.path, { body: bodies.get(file.sha256), type, bytes: file.bytes, etag: `"${file.sha256.slice(0, 32)}"` }]] : [];
  }));

  // The copy from an earlier launch is used again only when every file still matches its hash.
  const kept = (async () => {
    try {
      const id = (await readFile(join(dir, 'current'), 'utf8')).trim();
      const list = readList(await readFile(join(dir, id + '.json'), 'utf8'));
      if (list.id !== id) throw Error('list');
      const bodies = new Map();
      for (const file of list.files) {
        const bytes = await readFile(join(dir, id, ...file.path.split('/')));
        if (sha(bytes) !== file.sha256) throw Error('file');
        bodies.set(file.sha256, bytes);
      }
      good = { id, bodies, entries: entries(list, bodies) };
      for (const name of await readdir(dir)) {
        if (name !== 'current' && name !== id && name !== id + '.json') await rm(join(dir, name), { recursive: true, force: true });
      }
    } catch { /* Without a usable copy, the server answers until one is downloaded. */ }
  })();

  async function get(path, limit, signal) {
    const response = await fetch(new URL(path, base), { signal, cache: 'no-store', redirect: 'error', credentials: 'omit' });
    if (!response.ok || !response.body) throw Error('status');
    const chunks = [];
    let bytes = 0;
    for await (const chunk of response.body) {
      bytes += chunk.byteLength;
      if (bytes > limit) throw Error('size');
      chunks.push(chunk);
    }
    return Buffer.concat(chunks);
  }

  async function download(list) {
    const root = join(dir, list.id), partial = root + '.partial';
    await rm(partial, { recursive: true, force: true });
    await rm(root, { recursive: true, force: true });
    const bodies = new Map();
    const signal = AbortSignal.timeout(60000);
    const waiting = [...list.files];
    async function worker() {
      for (let file = waiting.pop(); file; file = waiting.pop()) {
        const to = join(partial, ...file.path.split('/'));
        await mkdir(dirname(to), { recursive: true });
        // A file that did not change is taken from the checked bytes in memory, never from the folder.
        let bytes = good?.bodies.get(file.sha256) ?? bodies.get(file.sha256);
        if (!bytes) {
          bytes = await get(file.path, file.bytes, signal);
          if (bytes.length !== file.bytes || sha(bytes) !== file.sha256) throw Error('file');
        }
        bodies.set(file.sha256, bytes);
        await writeFile(to, bytes);
      }
    }
    await Promise.all(Array.from({ length: 6 }, worker));
    await writeFile(join(dir, list.id + '.json'), JSON.stringify({ format: 1, files: list.files }));
    await rename(partial, root);
    await writeFile(join(dir, 'current.partial'), list.id);
    await rename(join(dir, 'current.partial'), join(dir, 'current'));
    return { id: list.id, bodies, entries: entries(list, bodies) };
  }

  async function refresh() {
    await kept;
    let text;
    try {
      text = await get(LIST, 1024 * 1024, AbortSignal.timeout(good ? 3000 : 8000));
    } catch (error) {
      // An address that answers without a list leaves this load to the server. An unreachable address
      // leaves the last good copy in use.
      serving = error.message === 'status' || error.message === 'size' ? undefined : good;
      return;
    }
    try {
      const list = readList(text.toString('utf8'));
      if (list.id !== good?.id) {
        await mkdir(dir, { recursive: true });
        good = await download(list);
      }
      serving = good;
    } catch {
      // The address published a build that could not be read or downloaded. The server answers this
      // load, and the last good copy stays for a load that cannot reach the address.
      serving = undefined;
    }
  }

  return {
    /** The website's page from an up-to-date copy, or nothing when the server answers for itself. */
    async page() {
      checking ??= refresh().finally(() => { checking = undefined; });
      await checking;
      return serving?.entries.get('index.html');
    },
    /** A file of the copy that the page was served from, or nothing. */
    file: path => (path === 'index.html' ? undefined : serving?.entries.get(path)),
  };
}
