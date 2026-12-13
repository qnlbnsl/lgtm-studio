// Verify the Linux build's bytes before opening the archive on a signing runner.
import { copyFileSync, mkdirSync, renameSync } from 'node:fs';
import { join } from 'node:path';
import { execFileSync } from 'node:child_process';
import { measure } from './release.mjs';

export async function prepare(dir, expected, target) {
  const targets = { 'darwin-arm64': 'macos-arm64', 'linux-x64': 'linux-amd64', 'win32-x64': 'windows-amd64' };
  if (targets[`${process.platform}-${process.arch}`] !== target) throw Error('Wrong packaging runner');
  const archive = await measure(dir, 'payload.tar');
  if (archive.sha256 !== expected) throw Error('Desktop payload checksum mismatch');
  const resources = join(dir, 'resources');
  mkdirSync(resources);
  execFileSync('tar', ['-xf', archive.name, '-C', 'resources', target,
    'web', 'editor', 'editor-provenance', 'client-downloads'], { cwd: dir });
  const bin = join(resources, 'bin');
  renameSync(join(resources, target), bin);
  if (process.platform !== 'win32') {
    const runner = 'lgtm-act-' + target.replace('macos', 'darwin');
    copyFileSync(join(resources, 'client-downloads', runner), join(bin, 'lgtm-act'));
  }
}

if (import.meta.main) await prepare(process.cwd(), ...process.argv.slice(2));
