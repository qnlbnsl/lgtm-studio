// Each producer records the files it actually verified. Only these names can be published.
import { createReadStream, lstatSync, readFileSync, readdirSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';
import { createHash } from 'node:crypto';
import { deepStrictEqual } from 'node:assert';
import { execFileSync } from 'node:child_process';

export const downloads = {
  'linux-amd64': ['LGTM-Studio-linux-amd64.deb'],
  'macos-arm64': ['LGTM-Studio-macos-arm64.dmg'],
  'windows-amd64': ['LGTM-Studio-windows-amd64.exe'],
  server: ['LGTM-Studio-server-linux-amd64.tar.gz', 'server-setup.md'],
};

export function selection(env) {
  const { VERSION: version, GITHUB_SHA: revision, PUBLISH: publish } = env;
  if (!/^v(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)$/.test(version)) throw Error('Expected vX.Y.Z');
  if (!/^[a-f0-9]{40}$/.test(revision)) throw Error('Expected a full commit hash');
  if (!['true', 'false'].includes(publish)) throw Error('Choose a release mode');
  return { version, revision, mode: publish === 'true' ? 'signed' : 'candidate' };
}

export async function measure(dir, name) {
  const path = join(dir, name);
  const stat = lstatSync(path);
  if (!stat.isFile() || !stat.size || stat.size >= 2 ** 31) throw Error(`Invalid release file: ${name}`);
  const hash = createHash('sha256');
  for await (const chunk of createReadStream(path)) hash.update(chunk);
  return { name, size: stat.size, sha256: hash.digest('hex') };
}

function write(dir, name, content) {
  writeFileSync(join(dir, name), content, { flag: 'wx' });
}

async function record(dir, target, build) {
  const files = await Promise.all(downloads[target].map(name => measure(dir, name)));
  return { ...build, target, files };
}

export async function stamp(dir, target, build) {
  deepStrictEqual(readdirSync(dir).sort(), [...downloads[target]].sort());
  write(dir, target + '.json', JSON.stringify(await record(dir, target, build)) + '\n');
}

export async function verify(dir, build) {
  const names = Object.keys(downloads);
  const expected = [...Object.values(downloads).flat(), ...names.map(name => name + '.json')];
  deepStrictEqual(readdirSync(dir).sort(), expected.sort());
  const files = [];
  for (const target of names) {
    const receipt = JSON.parse(readFileSync(join(dir, target + '.json'), 'utf8'));
    const checked = await record(dir, target, build);
    deepStrictEqual(receipt, checked);
    files.push(...checked.files);
  }
  write(dir, 'release.json', JSON.stringify({ ...build, files }, null, 2) + '\n');
  files.push(await measure(dir, 'release.json'));
  write(dir, 'SHA256SUMS', files.map(file => file.sha256 + '  ' + file.name + '\n').join(''));
  files.push(await measure(dir, 'SHA256SUMS'));
  return files;
}

if (import.meta.main) {
  const [command, dir, target] = process.argv.slice(2);
  const build = selection(process.env);
  deepStrictEqual(execFileSync('git', ['rev-parse', 'HEAD'], { encoding: 'utf8' }).trim(), build.revision);
  switch (command) {
    case 'check': break;
    case 'stamp': await stamp(dir, target, build); break;
    case 'verify': await verify(dir, build); break;
    case 'publish': {
      const { publish } = await import('./publish.mjs');
      const files = await verify(dir, build);
      await publish(dir, files, build, process.env, fetch);
      break;
    }
    default: throw Error('Unknown release command');
  }
}
