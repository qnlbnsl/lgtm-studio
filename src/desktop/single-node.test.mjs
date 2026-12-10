import assert from 'node:assert/strict';
import { mkdtemp, mkdir, rm, writeFile } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { delimiter, join } from 'node:path';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { startSingleNode } from './single-node.mjs';

test('desktop distinguishes an image pull from a failure preparing database files', async t => {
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
