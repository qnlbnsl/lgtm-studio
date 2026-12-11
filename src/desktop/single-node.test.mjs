import assert from 'node:assert/strict';
import { mkdtemp, mkdir, rm, writeFile } from 'node:fs/promises';
import { writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { delimiter, join } from 'node:path';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { startSingleNode } from './single-node.mjs';

test('desktop distinguishes an image pull from a failure preparing database files', async t => {
  const log = t.mock.method(console, 'error', () => {});
  const root = await mkdtemp(join(tmpdir(), 'studio startup '));
  const bin = join(root, 'bin');
  const here = fileURLToPath(new URL('.', import.meta.url));
  await mkdir(bin);
  const previousPath = process.env.PATH;
  process.env.PATH = bin + delimiter + previousPath;
  t.after(async () => {
    process.env.PATH = previousPath;
    await rm(root, { recursive: true, force: true });
  });
  const start = () => startSingleNode(here, join(root, 'Application Support', 'Studio'), new AbortController().signal, () => {});
  const docker = join(bin, 'docker');
  await writeFile(docker, '#!/bin/sh\necho "error getting credentials: private-fixture-value" >&2\nexit 1\n', { mode: 0o700 });
  await assert.rejects(start, error => {
    assert.match(error.message, /checking the PostgreSQL image/);
    assert.match(error.message, /credential helper/);
    assert.doesNotMatch(error.message, /private-fixture-value/);
    return true;
  });
  await writeFile(docker, '#!/bin/sh\necho "failed to connect to the docker API at unix:///private-fixture-value/docker.sock" >&2\nexit 17\n');
  await assert.rejects(start, /checking the PostgreSQL image.*connect to the Docker engine.*Exit code 17/);
  assert.match(log.mock.calls.at(-1).arguments[0], /connect to the Docker engine.*Exit code 17/);
  assert.doesNotMatch(JSON.stringify(log.mock.calls.map(call => call.arguments)), /private-fixture-value/);
  await writeFile(docker, `#!/bin/sh
case "$*" in
  *'pull --policy missing postgres') exit 0 ;;
  *'prepare _prepare-db') echo 'Mounts denied: private-fixture-value' >&2 ;;
  *) echo 'Unexpected command' >&2 ;;
esac
exit 1
`);
  await assert.rejects(start, error => {
    assert.match(error.message, /preparing PostgreSQL files/);
    assert.match(error.message, /refused to share/);
    assert.doesNotMatch(error.message, /pull postgres|private-fixture-value/);
    return true;
  });
});

test('a running image build updates the desktop before it finishes and keeps raw output private', async t => {
  const dir = await mkdtemp(join(tmpdir(), 'studio build '));
  t.after(() => rm(dir, { recursive: true, force: true }));
  await writeFile(join(dir, 'single-node.sh'), `#!/bin/sh
echo 'Studio startup: building the website, server and editor' >&2
echo '#8 [editor build 4/13] RUN private-fixture-value' >&2
for n in {1..50}; do
    if test -f "$1/progress-seen"; then echo 'no space left on device' >&2; exit 1; fi
    sleep 0.1
done
exit 2
`);
  const progress = [];
  await assert.rejects(startSingleNode(dir, dir, new AbortController().signal, () => {}, process.env, message => {
    progress.push(message);
    if (message.includes('4 of 13')) writeFileSync(join(dir, 'progress-seen'), '');
  }), /building the website, server and editor.*ran out of storage/);
  assert.match(progress[0], /Building the website, server and editor/);
  assert.match(progress[1], /editor.*4 of 13/);
  assert.doesNotMatch(progress.join(' '), /private-fixture-value/);
});

test('an unexpected local client exit reports the same status to the desktop and the logger', async t => {
  const log = t.mock.method(console, 'error', () => {});
  const dir = await mkdtemp(join(tmpdir(), 'studio client '));
  t.after(() => rm(dir, { recursive: true, force: true }));
  await mkdir(join(dir, 'bin'));
  await writeFile(join(dir, 'single-node.sh'), 'exit 0\n');
  await writeFile(join(dir, 'website.crt'), '');
  await writeFile(join(dir, 'bin/lgtm-client'), '#!/bin/sh\nexit 19\n', { mode: 0o700 });
  const message = await new Promise((resolve, reject) => {
    startSingleNode(dir, dir, new AbortController().signal, resolve).catch(reject);
  });
  assert.equal(message, 'The local client stopped. Exit code 19.');
  assert.deepEqual(log.mock.calls.map(call => call.arguments), [[message]]);
});
