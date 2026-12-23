import assert from 'node:assert/strict';
import { test } from 'node:test';
import { execFileSync } from 'node:child_process';
import { createHash } from 'node:crypto';
import { existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, symlinkSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { prepare } from './prepare.mjs';
import { publish } from './publish.mjs';
import { downloads, measure, selection, stamp, verify } from './release.mjs';

const env = {
  VERSION: 'v1.2.3', GITHUB_SHA: 'f'.repeat(40), PUBLISH: 'true', GITHUB_ACTIONS: 'true',
  GITHUB_EVENT_NAME: 'workflow_dispatch', GITHUB_REPOSITORY: 'fixture/studio', GH_TOKEN: 'fixture',
};
const build = selection(env);

function temp(t) {
  const dir = mkdtempSync(join(tmpdir(), 'studio-release-'));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  return dir;
}

async function ready(t) {
  const dir = temp(t);
  for (const [target, names] of Object.entries(downloads)) {
    const stage = temp(t);
    for (const name of names) writeFileSync(join(stage, name), 'fixture for ' + name);
    await stamp(stage, target, build);
    for (const name of [...names, target + '.json']) writeFileSync(join(dir, name), readFileSync(join(stage, name)));
  }
  return dir;
}

test('only a stable version, explicit build mode and full revision are accepted', () => {
  for (const VERSION of ['latest', 'v01.2.3', 'v1.2.3-rc1', 'v1.2.3\n', 'v1.2.3/../../']) {
    assert.throws(() => selection({ ...env, VERSION }));
  }
  assert.throws(() => selection({ ...env, GITHUB_SHA: 'dev' }));
  assert.throws(() => selection({ ...env, PUBLISH: '' }));
  assert.equal(selection({ ...env, PUBLISH: 'false' }).mode, 'candidate');
});

test('the signing runner checks the payload and stages only its own programs', {
  skip: process.platform !== 'linux' || process.arch !== 'x64',
}, async t => {
  const dir = temp(t);
  const names = ['web', 'editor', 'editor-provenance', 'runner-downloads', 'linux-amd64', 'windows-amd64'];
  for (const name of names) mkdirSync(join(dir, name));
  writeFileSync(join(dir, 'runner-downloads/lgtm-act-linux-amd64'), 'runner');
  writeFileSync(join(dir, 'linux-amd64/lgtm-runner'), 'client');
  execFileSync('tar', ['-cf', 'payload.tar', ...names], { cwd: dir });
  const { sha256 } = await measure(dir, 'payload.tar');
  await assert.rejects(prepare(dir, sha256, 'windows-amd64'), /Wrong packaging runner/);
  await assert.rejects(prepare(dir, 'wrong', 'linux-amd64'), /checksum/);
  await prepare(dir, sha256, 'linux-amd64');
  assert.equal(readFileSync(join(dir, 'resources/bin/lgtm-act'), 'utf8'), 'runner');
  assert.equal(readFileSync(join(dir, 'resources/bin/lgtm-runner'), 'utf8'), 'client');
  assert.equal(existsSync(join(dir, 'resources/windows-amd64')), false);
});

test('missing, truncated, substituted, linked and unexpected downloads block verification', async t => {
  for (const mutate of [
    file => rmSync(file),
    file => writeFileSync(file, ''),
    file => writeFileSync(file, 'other build'),
    file => { rmSync(file); symlinkSync('server-setup.md', file); },
    file => writeFileSync(file + '.extra', 'unexpected'),
  ]) {
    const dir = await ready(t);
    mutate(join(dir, downloads['windows-amd64'][0]));
    await assert.rejects(verify(dir, build));
  }
  for (const change of [{ mode: 'candidate' }, { revision: 'a'.repeat(40) }, { version: 'v1.2.4' }]) {
    await assert.rejects(verify(await ready(t), { ...build, ...change }));
  }
});

test('checksums cover all five downloads and the versioned manifest', async t => {
  const dir = await ready(t);
  const files = await verify(dir, build);
  assert.equal(files.length, 7);
  execFileSync('sha256sum', ['--check', 'SHA256SUMS'], { cwd: dir });
  const manifest = JSON.parse(readFileSync(join(dir, 'release.json')));
  assert.deepEqual(manifest, { ...build, files: files.slice(0, 5) });
});

// Model the draft from uploaded bytes independently of the producer's manifest.
function github(fault) {
  const calls = [];
  const assets = [];
  let draft;
  async function request(url, { method, body, redirect }) {
    assert.equal(redirect, 'error');
    const { hostname, pathname, searchParams } = new URL(url);
    const path = pathname.replace(/^\/repos\/fixture\/studio/, '');
    const data = body instanceof Blob ? null : body && JSON.parse(body);
    calls.push({ method, path, data });
    if (path === '/git/ref/tags/v1.2.3') {
      if (fault === 'tag' || (fault === 'tag moved' && draft)) {
        return Response.json({ object: { type: 'commit', sha: 'a'.repeat(40) } });
      }
      return new Response(null, { status: 404 });
    }
    if (path === '/releases') {
      assert.equal(method, 'POST');
      assert.equal(data.draft, true);
      assert.equal(data.make_latest, 'false');
      assert.equal(data.target_commitish, build.revision);
      draft = { ...data, id: 42 };
      return Response.json(draft);
    }
    if (path.endsWith('/assets')) {
      assert.equal(hostname, 'uploads.github.com');
      assert.equal(path, '/releases/42/assets');
      if (fault === 'upload' && assets.length === 3) return new Response(null, { status: 502 });
      const digest = createHash('sha256').update(await body.bytes()).digest('hex');
      assets.push({ name: searchParams.get('name'), size: body.size, digest: 'sha256:' + digest, state: 'uploaded' });
      return Response.json(assets.at(-1));
    }
    assert.equal(path, '/releases/42');
    if (method === 'GET') {
      if (fault === 'missing') assets.pop();
      if (fault === 'extra') assets.push(assets[0]);
      if (fault === 'digest') assets[0].digest = 'sha256:wrong';
      if (fault === 'size') assets[0].size++;
      if (fault === 'state') assets[0].state = 'starter';
      if (fault === 'revision') draft.target_commitish = 'dev';
      return Response.json({ ...draft, assets });
    }
    assert.equal(method, 'PATCH');
    return Response.json({ ...draft, ...data });
  }
  return { calls, request };
}

test('a candidate, non-manual run or Studio simulation makes no release requests', async () => {
  const fake = github();
  await assert.rejects(publish('', [], { ...build, mode: 'candidate' }, env, fake.request));
  for (const change of [{ GITHUB_EVENT_NAME: 'push' }, { ACT: 'true' }, { GH_TOKEN: '' }]) {
    await assert.rejects(publish('', [], build, { ...env, ...change }, fake.request));
  }
  assert.equal(fake.calls.length, 0);
});

test('any failed upload, changed tag, revision or asset leaves the previous latest intact', async t => {
  const dir = await ready(t);
  const files = await verify(dir, build);
  const approved = { ...env, VERIFIED_CHECKSUMS: files.at(-1).sha256 };
  const changed = github();
  await assert.rejects(publish(dir, files, build, { ...env, VERIFIED_CHECKSUMS: 'wrong' }, changed.request), /verified run/);
  assert.equal(changed.calls.length, 0);
  for (const fault of ['tag', 'tag moved', 'upload', 'missing', 'extra', 'digest', 'size', 'state', 'revision']) {
    const fake = github(fault);
    await assert.rejects(publish(dir, files, build, approved, fake.request), undefined, fault);
    assert.equal(fake.calls.some(call => call.method === 'PATCH'), false, fault);
  }
});

test('one final update publishes the complete draft and marks it latest together', async t => {
  const dir = await ready(t);
  const fake = github();
  const files = await verify(dir, build);
  await publish(dir, files, build, { ...env, VERIFIED_CHECKSUMS: files.at(-1).sha256 }, fake.request);
  const updates = fake.calls.filter(call => call.method === 'PATCH');
  assert.deepEqual(updates, [fake.calls.at(-1)]);
  assert.deepEqual(updates[0].data, { draft: false, prerelease: false, make_latest: 'true' });
});
