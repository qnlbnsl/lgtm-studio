import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';
import test from 'node:test';

test('a kept identifier does not hide later texts in an array', () => {
  const dir = mkdtempSync(join(import.meta.dirname, '../src/client/ui/src/probe-'));
  try {
    const file = join(dir, 'probe.tsx');
    writeFileSync(file, "const rows = [['all', 'All probe work', n], ['b', 'Second probe text', n]];");
    const result = spawnSync(process.execPath, [join(import.meta.dirname, 'texts-extract.mjs'), '--verify', file], { encoding: 'utf8' });
    assert.equal(result.status, 1, result.stderr);
    assert.match(result.stdout, /2 pending conversions/);
  } finally {
    rmSync(dir, { recursive: true });
  }
});
