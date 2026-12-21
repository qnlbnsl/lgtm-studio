import assert from 'node:assert/strict';
import { createHash } from 'node:crypto';
import { once } from 'node:events';
import { mkdtempSync, readFileSync, readdirSync, rmSync, writeFileSync } from 'node:fs';
import { createServer } from 'node:http';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { test } from 'node:test';
import { websiteBundle } from './website-bundle.mjs';

const sha = text => createHash('sha256').update(text).digest('hex');
const listOf = site => JSON.stringify({ format: 1, files: Object.entries(site).map(([path, text]) => ({ path, sha256: sha(text), bytes: Buffer.byteLength(text) })) });

// A stand-in website host. `site` maps each path to its content, and `seen` records what was asked for.
async function host(t, site) {
  const seen = [];
  const state = { site, list: undefined, seen };
  const http = createServer((req, res) => {
    const path = req.url.slice(1);
    seen.push(path);
    if (path === 'bundle.json') {
      const list = state.list ?? (state.site && listOf(state.site));
      return list ? res.end(list) : res.writeHead(404).end();
    }
    if (state.site?.[path] === undefined) return res.writeHead(404).end();
    res.end(state.served?.[path] ?? state.site[path]);
  });
  http.listen(0, '127.0.0.1');
  await once(http, 'listening');
  const dir = mkdtempSync(join(tmpdir(), 'studio-bundle-'));
  t.after(() => { http.close(); http.closeAllConnections(); rmSync(dir, { recursive: true, force: true }); });
  return { state, seen, dir, base: new URL(`http://127.0.0.1:${http.address().port}/`), http };
}

const first = { 'index.html': '<main>one</main>', 'assets/app-1.js': 'one()', 'fonts/inter/a.woff2': 'font', 'notes.unknown': 'x' };

test('the first page load downloads the website and serves it from this computer', async t => {
  const { seen, dir, base } = await host(t, first);
  const bundle = websiteBundle({ dir, base });
  assert.equal(bundle.file('assets/app-1.js'), undefined);
  const page = await bundle.page();
  assert.equal(String(page.body), '<main>one</main>');
  assert.equal(page.type, 'text/html; charset=utf-8');
  assert.equal(page.bytes, 16);
  const script = bundle.file('assets/app-1.js');
  assert.equal(String(script.body), 'one()');
  assert.equal(script.type, 'text/javascript; charset=utf-8');
  assert.match(script.etag, /^"[0-9a-f]{32}"$/);
  assert.equal(bundle.file('fonts/inter/a.woff2').type, 'font/woff2');
  // The page itself is only ever served after a check, and a file of an unknown kind is the host's to answer.
  assert.equal(bundle.file('index.html'), undefined);
  assert.equal(bundle.file('notes.unknown'), undefined);
  assert.equal(bundle.file('missing.js'), undefined);
  assert.deepEqual(seen.slice().sort(), ['assets/app-1.js', 'bundle.json', 'fonts/inter/a.woff2', 'index.html', 'notes.unknown']);
});

test('an unchanged website costs one request for the list, also after a restart', async t => {
  const { seen, dir, base } = await host(t, first);
  await websiteBundle({ dir, base }).page();
  seen.length = 0;
  const again = websiteBundle({ dir, base });
  const page = await again.page();
  await again.page();
  assert.equal(String(page.body), '<main>one</main>');
  assert.deepEqual(seen, ['bundle.json', 'bundle.json']);
});

test('a changed website is downloaded before the page is served, and only its changed files', async t => {
  const { state, seen, dir, base } = await host(t, first);
  const bundle = websiteBundle({ dir, base });
  await bundle.page();
  seen.length = 0;
  state.site = { 'index.html': '<main>two</main>', 'assets/app-2.js': 'two()', 'fonts/inter/a.woff2': 'font' };
  const page = await bundle.page();
  assert.equal(String(page.body), '<main>two</main>');
  assert.equal(String(bundle.file('assets/app-2.js').body), 'two()');
  assert.equal(String(bundle.file('fonts/inter/a.woff2').body), 'font');
  assert.equal(bundle.file('assets/app-1.js'), undefined);
  assert.deepEqual(seen.slice().sort(), ['assets/app-2.js', 'bundle.json', 'index.html']);
  // The next launch removes the copy that is no longer current.
  await websiteBundle({ dir, base }).page();
  assert.equal(readdirSync(dir).filter(name => !name.endsWith('.json') && name !== 'current').length, 1);
});

test('an unreachable website leaves the copy in use', async t => {
  const { dir, base, http } = await host(t, first);
  await websiteBundle({ dir, base }).page();
  http.close();
  http.closeAllConnections();
  await once(http, 'close');
  const offline = websiteBundle({ dir, base });
  assert.equal(String((await offline.page()).body), '<main>one</main>');
  assert.equal(String(offline.file('assets/app-1.js').body), 'one()');
});

test('a file that does not match its hash is never served', async t => {
  const { state, dir, base } = await host(t, first);
  state.served = { 'assets/app-1.js': 'evil()' };
  const bundle = websiteBundle({ dir, base });
  assert.equal(await bundle.page(), undefined);
  assert.equal(bundle.file('assets/app-1.js'), undefined);
  // A copy on disk that was changed afterwards is not used either.
  state.served = undefined;
  const good = websiteBundle({ dir, base });
  await good.page();
  const onDisk = () => readdirSync(dir, { recursive: true }).filter(name => String(name).endsWith('app-1.js')).map(name => join(dir, String(name)));
  // While the app runs, it serves the bytes it checked, whatever happens to the folder.
  for (const file of onDisk()) writeFileSync(file, 'changed on disk');
  assert.equal(String(good.file('assets/app-1.js').body), 'one()');
  // An update never takes an unchanged file from the folder without checking it again.
  state.site = { ...first, 'index.html': '<main>two</main>' };
  await good.page();
  assert.equal(String(good.file('assets/app-1.js').body), 'one()');
  // The new copy in the folder holds the checked bytes. The older copy is removed at the next launch.
  const current = readFileSync(join(dir, 'current'), 'utf8');
  assert.equal(readFileSync(join(dir, current, 'assets', 'app-1.js'), 'utf8'), 'one()');
  // The next launch finds a changed file and downloads it again.
  for (const file of onDisk()) writeFileSync(file, 'changed on disk');
  state.seen.length = 0;
  const later = websiteBundle({ dir, base });
  await later.page();
  assert.equal(String(later.file('assets/app-1.js').body), 'one()');
  assert.ok(state.seen.includes('assets/app-1.js'));
});

test('a failed update keeps the last good copy for a later load without the website', async t => {
  const { state, dir, base, http } = await host(t, first);
  const bundle = websiteBundle({ dir, base });
  await bundle.page();
  state.site = { 'index.html': '<main>two</main>', 'assets/app-2.js': 'two()' };
  state.served = { 'assets/app-2.js': 'broken' };
  // The website answered with a build that could not be downloaded, so the server answers this load.
  assert.equal(await bundle.page(), undefined);
  assert.equal(bundle.file('assets/app-1.js'), undefined);
  http.close();
  http.closeAllConnections();
  await once(http, 'close');
  assert.equal(String((await bundle.page()).body), '<main>one</main>');
  assert.equal(String(bundle.file('assets/app-1.js').body), 'one()');
});

test('a website without a list, or with a list that leaves its folder, answers for itself', async t => {
  const { state, dir, base } = await host(t, first);
  const bundle = websiteBundle({ dir, base });
  await bundle.page();
  for (const list of [
    undefined,
    '{"format":2,"files":[]}',
    JSON.stringify({ format: 1, files: [{ path: 'index.html', sha256: sha('a'), bytes: 1 }, { path: '../escape.js', sha256: sha('a'), bytes: 1 }] }),
    JSON.stringify({ format: 1, files: [{ path: 'index.html', sha256: sha('a'), bytes: 1 }, { path: '.hidden/a.js', sha256: sha('a'), bytes: 1 }] }),
    JSON.stringify({ format: 1, files: [{ path: 'assets/a.js', sha256: sha('a'), bytes: 1 }] }),
  ]) {
    state.site = list === undefined ? undefined : first;
    state.list = list;
    assert.equal(await bundle.page(), undefined, String(list));
    assert.equal(bundle.file('assets/app-1.js'), undefined, String(list));
  }
  // A good list brings the copy back.
  state.site = first;
  state.list = undefined;
  assert.ok(await bundle.page());
});
