import { createHash } from 'node:crypto';
import { mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { afterEach, expect, test } from 'vitest';
import { bundleList, writeBundleList } from '../bundle-list.ts';

let dir: string;
afterEach(() => rmSync(dir, { recursive: true, force: true }));

test('the list names every file of the website with its hash and size, and leaves out itself', () => {
  dir = mkdtempSync(join(tmpdir(), 'bundle-list-'));
  mkdirSync(join(dir, 'assets'));
  mkdirSync(join(dir, '.vite'));
  writeFileSync(join(dir, 'index.html'), '<main></main>');
  writeFileSync(join(dir, 'assets', 'app-1.js'), 'run()');
  writeFileSync(join(dir, '.vite', 'manifest.json'), '{}');
  writeFileSync(join(dir, 'bundle.json'), 'an older list');
  writeBundleList(dir);
  const sha = (text: string) => createHash('sha256').update(text).digest('hex');
  expect(JSON.parse(readFileSync(join(dir, 'bundle.json'), 'utf8'))).toEqual({ format: 1, files: [
    { path: 'assets/app-1.js', sha256: sha('run()'), bytes: 5 },
    { path: 'index.html', sha256: sha('<main></main>'), bytes: 13 },
  ] });
  // Writing the list again changes nothing, so a rebuild of the same files keeps the same list.
  expect(bundleList(dir)).toEqual(JSON.parse(readFileSync(join(dir, 'bundle.json'), 'utf8')));
});
