import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import test from 'node:test';
import Ajv2020 from 'ajv/dist/2020.js';
import addFormats from 'ajv-formats';

const read = (path) => readFileSync(new URL(path, import.meta.url), 'utf8');
const manifestSchema = JSON.parse(read('./addon.schema.json'));
const indexSchema = JSON.parse(read('./addons.schema.json'));
const ajv = addFormats(new Ajv2020({ strictTypes: false, strictRequired: false, allErrors: true }));
const validateManifest = ajv.compile(manifestSchema);
const validateIndex = ajv.compile(indexSchema);

const spec = read('../../../docs/specs/2026-12-14-addon-interface.md');
function examples(start, stop) {
  const section = spec.slice(spec.indexOf(start), spec.indexOf(stop));
  return Array.from(section.matchAll(/^\`\`\`json\n([\s\S]*?)^\`\`\`$/gm), ([, body]) => JSON.parse(body));
}

const manifests = examples('## The five worked cases', '## The contract and the TypeScript shapes');
const indexes = examples('## The index,', '### Reading it');

test('the five worked manifests and the index in the design pass their schemas', () => {
  assert.equal(manifests.length, 5);
  assert.equal(indexes.length, 1);
  for (const fixture of manifests) {
    assert.ok(validateManifest(fixture), `${fixture.id}: ${ajv.errorsText(validateManifest.errors)}`);
  }
  assert.ok(validateIndex(indexes[0]), ajv.errorsText(validateIndex.errors));
});

test('an unknown manifest field, speaks outside composer, and a size without a drawing are rejected', () => {
  const ci = manifests.find(({ id }) => id === 'ci-runs');
  const grok = manifests.find(({ id }) => id === 'grok-bot');
  assert.equal(validateManifest({ ...ci, unexpected: true }), false);
  const misplaced = structuredClone(grok);
  misplaced.provides.bots[0].speaks = true;
  assert.equal(validateManifest(misplaced), false);
  const missing = structuredClone(ci);
  delete missing.provides.widgets[0].view.L;
  assert.equal(validateManifest(missing), false);
});

test('the index enforces licensing and rejects shipped identifiers, bad digests and unknown fields', () => {
  for (const edit of [
    (index) => { delete index.addons[0].manifest.license; },
    (index) => { index.addons[0].manifest = { ...manifests[0], license: 'MIT' }; },
    (index) => { index.addons[0].sha256 = 'deadbeef'; },
    (index) => { index.addons[0].surprise = true; },
  ]) {
    const invalid = structuredClone(indexes[0]);
    edit(invalid);
    assert.equal(validateIndex(invalid), false);
  }
});
