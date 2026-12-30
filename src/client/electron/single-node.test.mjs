import assert from 'node:assert/strict';
import { execFileSync, spawnSync } from 'node:child_process';
import { mkdtemp, mkdir, readFile, readdir, rm, writeFile } from 'node:fs/promises';
import { writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { delimiter, join } from 'node:path';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { PRODUCT, WEB_CONTRACT } from './contract.mjs';
import { desktopURL, localWebsite, startSingleNode } from './single-node.mjs';

test('the local desktop opens the website root so the first run can start', () => {
  assert.equal(desktopURL().href, localWebsite + '/');
  assert.equal(desktopURL('').href, localWebsite + '/');
});

test('a configured website keeps its explicit harness settings link', () => {
  const link = 'https://studio.example/team/#/harnesses';
  assert.equal(desktopURL(link).href, link);
});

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
echo 'Studio startup: building missing Studio images' >&2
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
  }), /building missing Studio images.*ran out of storage/);
  assert.match(progress[0], /Building missing Studio images/);
  assert.match(progress[1], /editor.*4 of 13/);
  assert.doesNotMatch(progress.join(' '), /private-fixture-value/);
});

test('the Compose desktop names the folder that its runner refuses', async t => {
  t.mock.method(console, 'error', () => {});
  const dir = await mkdtemp(join(tmpdir(), 'studio refused '));
  t.after(() => rm(dir, { recursive: true, force: true }));
  await writeFile(join(dir, 'single-node.sh'), `[ "\${3:-}" = enroll ] || exit 0
echo '{"level":"ERROR","msg":"join_failed","code":"folder_refused","folder":"/home/someone","permissions":"775","foreign":false}' >&2
exit 1
`);
  await writeFile(join(dir, 'website.crt'), '');
  await assert.rejects(startSingleNode(dir, dir, new AbortController().signal, () => {}, process.env, () => {},
    async () => ({ body: { product: PRODUCT, contract: WEB_CONTRACT } })), /refused the folder “\/home\/someone”\. Its permissions are 775/);

  // An enrolled runner is asked before its start, whose output goes nowhere.
  await mkdir(join(dir, 'runner'));
  await writeFile(join(dir, 'runner/identity.json'), '{"machineId":"local"}');
  await mkdir(join(dir, 'bin'));
  await writeFile(join(dir, 'bin/lgtm-runner'), `#!/bin/sh
[ "$1" = check-folder ] || { touch "${dir}/started"; exit 1; }
echo '{"level":"ERROR","msg":"runner_start_failed","code":"folder_refused","folder":"'"$LGTM_RUNNER_STATE_DIR"'","permissions":"750","foreign":false}' >&2
exit 1
`, { mode: 0o700 });
  await assert.rejects(startSingleNode(dir, dir, new AbortController().signal, () => {}, process.env, () => {},
    async () => ({ body: { product: PRODUCT, contract: WEB_CONTRACT } })),
  { message: `The local runner refused the folder “${join(dir, 'runner')}”. Its permissions are 750, so other users can open it. Remove their access, then retry.` });
  await assert.rejects(readFile(join(dir, 'started')), { code: 'ENOENT' });
});

test('an unexpected local runner exit reports the same status to the desktop and the logger', async t => {
  const log = t.mock.method(console, 'error', () => {});
  const dir = await mkdtemp(join(tmpdir(), 'studio runner '));
  t.after(() => rm(dir, { recursive: true, force: true }));
  await mkdir(join(dir, 'bin'));
  await writeFile(join(dir, 'single-node.sh'), 'exit 0\n');
  await writeFile(join(dir, 'website.crt'), '');
  await writeFile(join(dir, 'bin/lgtm-runner'), '#!/bin/sh\nexit 19\n', { mode: 0o700 });
  const message = await new Promise((resolve, reject) => {
    startSingleNode(dir, dir, new AbortController().signal, resolve, process.env, () => {},
      async () => ({ body: { product: PRODUCT, contract: WEB_CONTRACT } })).catch(reject);
  });
  assert.equal(message, 'The local runner stopped. Exit code 19.');
  assert.deepEqual(log.mock.calls.map(call => call.arguments), [[message]]);
});

test('the Compose desktop checks the contract revision before it enrolls or signs in', async t => {
  const dir = await mkdtemp(join(tmpdir(), 'studio revision '));
  t.after(() => rm(dir, { recursive: true, force: true }));
  await mkdir(join(dir, 'bin'));
  await mkdir(join(dir, 'runner'));
  await writeFile(join(dir, 'single-node.sh'), `echo "\${3:-start}" >> "$1/steps"
if [ "\${3:-}" = enroll ]; then
  touch "$1/approve-local"
  echo '{"machineId":"local"}' > "$1/runner/identity.json"
fi
`);
  await writeFile(join(dir, 'website.crt'), '');
  await writeFile(join(dir, 'website.password'), 'fixture');
  await writeFile(join(dir, 'bin/lgtm-runner'), '#!/bin/sh\n[ "$1" = run ] || exit 0\nexec sleep 30\n', { mode: 0o700 });
  let answer, asked;
  const abort = new AbortController();
  t.after(() => abort.abort());
  const start = (contract, product = PRODUCT) => {
    answer = { product, contract };
    asked = [];
    return startSingleNode(dir, dir, abort.signal, () => {}, process.env, () => {}, async (_ca, path) => {
      asked.push(path.split('/').pop());
      return { body: answer, cookies: ['lgtm_session=fixture; Path=/'] };
    });
  };
  for (const revision of [WEB_CONTRACT - 1, WEB_CONTRACT + 1, undefined]) {
    await assert.rejects(start(revision), /the server speaks revision/);
    assert.deepEqual(asked, ['GetServer']);
  }
  for (const product of ['unrelated', null]) {
    await assert.rejects(start(WEB_CONTRACT, product), /does not answer as an LGTM Studio server/);
    assert.deepEqual(asked, ['GetServer']);
  }
  assert.equal(await readFile(join(dir, 'steps'), 'utf8'), 'start\n'.repeat(5));
  await start(WEB_CONTRACT);
  assert.deepEqual(asked, ['GetServer', 'SignIn', 'ApproveRunner']);
  assert.equal(await readFile(join(dir, 'steps'), 'utf8'), 'start\n'.repeat(6) + 'enroll\n');
});

test('desktop reuses the pinned editor for its own inputs alone and refuses a corrupted release download', async t => {
  const root = await mkdtemp(join(tmpdir(), 'studio image reuse '));
  const here = fileURLToPath(new URL('.', import.meta.url));
  const previousPath = process.env.PATH;
  t.after(async () => {
    process.env.PATH = previousPath;
    await rm(root, { recursive: true, force: true });
  });
  // Simulate the release tree even when the checkout has newer editor inputs.
  // The real launcher must still select, verify and tag the pinned image.
  await writeFile(join(root, 'git'), `#!/bin/sh
case "$1" in
  hash-object) cat >/dev/null; echo 7a5419a1c6a63bdcc429ce89ecadc1e91a4eb345 ;;
  status) exit 0 ;;
  *) PATH=${JSON.stringify(previousPath)} exec git "$@" ;;
esac
`, { mode: 0o700 });
  process.env.PATH = root + delimiter + previousPath;
  await writeFile(join(root, 'docker'), `#!/bin/sh
case "$*" in
  *'exec -T --user 70:70 postgres'*) echo f ;;
  'image inspect sha256:'*) test ! -f "$LGTM_STACK_STATE_DIR/missing" ;;
  'image load '*) touch "$LGTM_STACK_STATE_DIR/loaded" ;;
  'image tag sha256:'*' lgtm-editor:inputs-'*) touch "$LGTM_STACK_STATE_DIR/tagged" ;;
  'image inspect lgtm-server:'*) exit 1 ;;
  'image inspect lgtm-editor:'*) test -f "$LGTM_STACK_STATE_DIR/tagged" ;;
  *'interface.Dockerfile --output type=local,dest='*) for a; do case $a in type=local,dest=*) mkdir "\${a#*dest=}" && echo built > "\${a#*dest=}/index.html" ;; esac; done ;;
  *'--progress plain build '*) echo "$*" > "$LGTM_STACK_STATE_DIR/built" ;;
  *'--no-build --wait '*) exit 1 ;;
esac
`, { mode: 0o700 });
  // The inputs of the editor come from this fixture, not from the checkout: the ones that the
  // pinned image was built from, or other ones.
  const pinned = (await readFile(join(here, 'source-images.sh'), 'utf8')).match(/editor_key == ([0-9a-f]{40})/)[1];
  const git = execFileSync('sh', ['-c', 'command -v git'], { encoding: 'utf8', env: { ...process.env, PATH: previousPath } }).trim();
  await writeFile(join(root, 'git'), `#!/bin/sh
case "$1" in
  ls-tree) cat '${root}/inputs' ;;
  status) ;;
  hash-object) read -r inputs; cat > /dev/null; if [ "$inputs" = pinned ]; then echo ${pinned}; else echo ${'0'.repeat(40)}; fi ;;
  *) exec '${git}' "$@" ;;
esac
`, { mode: 0o700 });
  const start = () => startSingleNode(here, root, new AbortController().signal, () => {});
  await writeFile(join(root, 'inputs'), 'changed\n');
  await assert.rejects(start, /waiting for the local services/);
  assert.match(await readFile(join(root, 'stack/built'), 'utf8'), /--progress plain build server editor\n$/);
  await writeFile(join(root, 'inputs'), 'pinned\n');
  await assert.rejects(start, /waiting for the local services/);
  assert.match(await readFile(join(root, 'stack/built'), 'utf8'), /--progress plain build server\n$/);
  await writeFile(join(root, 'stack/missing'), '');
  await writeFile(join(root, 'curl'), `#!/bin/sh
while [ "$1" != "--output" ]; do shift; done
echo corrupt > "$2"
`, { mode: 0o700 });
  await assert.rejects(start, /editor archive failed its checksum check/);
  assert.ok(!(await readdir(join(root, 'stack'))).includes('loaded'));
  assert.ok(!(await readdir(root)).some(name => name.startsWith('editor-image.')));
});

test('a cached server image without the runner files is built again', async t => {
  const root = await mkdtemp(join(tmpdir(), 'studio bare image '));
  const previousPath = process.env.PATH;
  t.after(async () => {
    process.env.PATH = previousPath;
    await rm(root, { recursive: true, force: true });
  });
  // This fixture has a cached editor even when the checkout has local editor changes.
  await writeFile(join(root, 'git'), `#!/bin/sh
if [ "$1" = status ]; then exit 0; fi
PATH=${JSON.stringify(previousPath)} exec git "$@"
`, { mode: 0o700 });
  process.env.PATH = root + delimiter + previousPath;
  await writeFile(join(root, 'docker'), `#!/bin/sh
case "$*" in
  *'exec -T --user 70:70 postgres'*) echo f ;;
  'image inspect --format {{json .Config.Env}} lgtm-server:'*) cat "$LGTM_STACK_STATE_DIR/../environment" ;;
  *'interface.Dockerfile --output type=local,dest='*) for a; do case $a in type=local,dest=*) mkdir "\${a#*dest=}" && echo built > "\${a#*dest=}/index.html" ;; esac; done ;;
  *'--progress plain build '*) echo "$*" > "$LGTM_STACK_STATE_DIR/built" ;;
  *'--no-build --wait '*) exit 1 ;;
esac
`, { mode: 0o700 });
  const here = fileURLToPath(new URL('.', import.meta.url));
  const start = () => startSingleNode(here, root, new AbortController().signal, () => {});
  const built = join(root, 'stack/built');
  await writeFile(join(root, 'environment'), '["LGTM_RUNNER_DOWNLOADS=/usr/local/share/lgtm-runner"]\n');
  await assert.rejects(start, /waiting for the local services/);
  await assert.rejects(readFile(built), { code: 'ENOENT' });
  // The interface is built into the profile, once for this revision.
  assert.equal(await readFile(join(root, 'web/index.html'), 'utf8'), 'built\n');
  await writeFile(join(root, 'web/index.html'), 'kept');
  await writeFile(join(root, 'environment'), '["PATH=/usr/bin"]\n');
  await assert.rejects(start, /waiting for the local services/);
  assert.equal(await readFile(join(root, 'web/index.html'), 'utf8'), 'kept');
  assert.match(await readFile(built, 'utf8'), /-f compose\.build\.yaml --progress plain build server\n$/);
});

test('a desktop-only merge keeps the stack tag and a server change replaces it', async t => {
  const root = await mkdtemp(join(tmpdir(), 'studio stack tags '));
  t.after(() => rm(root, { recursive: true, force: true }));
  const git = (...args) => execFileSync('git', ['-c', 'user.name=Studio', '-c', 'user.email=test@example.org',
    '-c', 'commit.gpgSign=false', '-c', 'core.hooksPath=/dev/null', ...args], { cwd: root, encoding: 'utf8' }).trim();
  git('init', '-q');
  git('symbolic-ref', 'HEAD', 'refs/heads/main');
  for (const dir of ['deploy/test', 'src/client/electron', 'docs']) await mkdir(join(root, dir), { recursive: true });
  await writeFile(join(root, 'deploy/server.Dockerfile'), 'initial');
  git('add', 'deploy');
  git('commit', '-qm', 'stack');
  const initial = git('rev-parse', '--short=12', 'HEAD');
  git('checkout', '-qb', 'desktop');
  for (const file of ['deploy/test/probe', 'src/client/electron/main.mjs', 'docs/issues.md']) await writeFile(join(root, file), 'changed');
  git('add', 'deploy', 'src', 'docs');
  git('commit', '-qm', 'desktop');
  git('checkout', '-q', 'main');
  git('merge', '-q', '--no-ff', 'desktop', '-m', 'desktop merge');
  // Stop at the first Compose command, before preparing the database.
  await writeFile(join(root, 'docker'), '#!/bin/sh\necho "$LGTM_IMAGE_TAG"\nexit 42\n', { mode: 0o700 });
  const check = revision => {
    const result = spawnSync('bash', [fileURLToPath(new URL('single-node.sh', import.meta.url)),
      join(root, 'profile'), join(root, 'deploy')], {
      env: { ...process.env, PATH: root + delimiter + process.env.PATH }, encoding: 'utf8',
    });
    assert.equal(result.status, 42, result.stderr);
    assert.equal(result.stdout.trim(), 'desktop-' + revision);
  };
  check(initial);
  await writeFile(join(root, 'deploy/server.Dockerfile'), 'updated');
  git('commit', '-qam', 'server change');
  check(git('rev-parse', '--short=12', 'HEAD'));
});

test('a packaged image mismatch reports a local remedy without raw Docker output', async t => {
  const log = t.mock.method(console, 'error', () => {});
  const root = await mkdtemp(join(tmpdir(), 'studio package '));
  t.after(() => rm(root, { recursive: true, force: true }));
  await writeFile(join(root, 'single-node.sh'), `#!/bin/sh
echo 'Studio startup: checking the packaged desktop images' >&2
echo 'No such image: private-fixture-value' >&2
echo 'The packaged desktop images are missing or do not match.' >&2
exit 1
`);
  await assert.rejects(startSingleNode(root, root, new AbortController().signal, () => {}), error => {
    assert.match(error.message, /checking the packaged desktop images.*Install the matching local images/);
    assert.doesNotMatch(error.message, /private-fixture-value|pull|repository root/);
    return true;
  });
  assert.doesNotMatch(log.mock.calls[0].arguments[0], /private-fixture-value/);
});
