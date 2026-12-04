import assert from 'node:assert/strict';
import { test } from 'node:test';
import { makePencilHandler } from './adapter.mjs';

test('font inspection uses the document reader and stays out of the agent tool list', async () => {
  const inspections = [];
  const fetch = makePencilHandler([], () => assert.fail('The agent tool runner was called.'), async (file) => {
    inspections.push([file.name, await file.text()]);
    return ['Example Display', 'Example Sans'];
  });
  const form = new FormData();
  form.set('request', JSON.stringify({ operation: 'inspect_fonts' }));
  form.set('document', new Blob(['design bytes']), 'document.fig');
  const send = () => fetch(new Request('http://127.0.0.1/tool', { method: 'POST', body: form }));
  let response = await send();
  assert.equal(response.status, 200);
  assert.deepEqual(JSON.parse((await response.formData()).get('result')), ['Example Display', 'Example Sans']);
  assert.deepEqual(inspections, [['document.fig', 'design bytes']]);

  form.set('document', new Blob(['design bytes']), 'document.html');
  response = await send();
  assert.equal(response.status, 422);
  assert.equal(inspections.length, 1);

  form.delete('document');
  form.set('request', JSON.stringify({ operation: 'list' }));
  response = await send();
  assert.deepEqual(JSON.parse((await response.formData()).get('result')), []);
});
