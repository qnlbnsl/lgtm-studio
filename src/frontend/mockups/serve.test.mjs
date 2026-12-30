import assert from 'node:assert/strict';
import { spawn } from 'node:child_process';
import { once } from 'node:events';
import { readFile } from 'node:fs/promises';
import { createServer } from 'node:net';
import test from 'node:test';

test('The sample site opens the shared app shell at its root', { timeout: 10000 }, async (t) => {
  const root = new URL('../../../', import.meta.url);
  const setup = JSON.parse(await readFile(new URL('.lgtm/studio.json', root), 'utf8'));
  const { command, port } = setup.assets.mockups.preview_site;
  assert.equal(command, 'node src/frontend/mockups/serve.mjs --port ' + port);

  const listener = createServer().listen(0, '127.0.0.1');
  await once(listener, 'listening');
  const free = listener.address().port;
  await new Promise(resolve => listener.close(resolve));
  const host = spawn(process.execPath, ['src/frontend/mockups/serve.mjs', '--port', String(free)], { cwd: root });
  t.after(() => host.kill());
  await once(host.stdout, 'data');
  const get = path => fetch('http://127.0.0.1:' + free + path);
  const shell = await readFile(new URL('site/shared-app-shell.html', import.meta.url), 'utf8');
  for (const path of ['/', '/?theme=dark', '/?page=shared-app-shell', '/shared-app-shell.html']) {
    const response = await get(path);
    assert.equal(response.status, 200);
    assert.equal(await response.text(), shell);
  }
  for (const path of ['/?page=', '/?page=bad.name', '/?page=unknown-page', '/?page=a&page=b']) {
    assert.equal((await get(path)).status, 404);
  }
});
