import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { test } from 'node:test';
import { ImportPart } from '@lgtm/api/checkouts';
import { agentMinutes, estimateImport } from '../src/import-estimate.ts';

const shared = JSON.parse(readFileSync(new URL('../../contracts/testdata/import-estimates.json', import.meta.url), 'utf8'));

test('the sample estimates equal the cases that the server is tested with', () => {
  for (const c of shared.scans) {
    const got = estimateImport(c.files, c.components).map((e) => [ImportPart[e.part].toLowerCase(), e.component, e.count, e.minutesLow, e.minutesHigh, e.complexity]);
    assert.deepEqual(got, c.expect, c.name);
  }
  for (const c of shared.agent) assert.deepEqual(agentMinutes(c.files), { low: c.low, high: c.high });
});
