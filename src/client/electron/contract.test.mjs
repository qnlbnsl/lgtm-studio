import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import test from 'node:test';
import { PRODUCT, WEB_CONTRACT, checkContract } from './contract.mjs';

test('the desktop accepts only LGTM Studio at its own contract revision', async () => {
  const source = await readFile(new URL('../../contracts/revision.ts', import.meta.url), 'utf8');
  assert.equal(WEB_CONTRACT, Number(/WEB_CONTRACT = (\d+);/.exec(source)[1]));
  checkContract({ product: PRODUCT, contract: WEB_CONTRACT });
  for (const server of [{ contract: WEB_CONTRACT - 1 }, { contract: WEB_CONTRACT + 1 }, { contract: String(WEB_CONTRACT) }, {}]) {
    assert.throws(() => checkContract({ product: PRODUCT, ...server }), /the server speaks revision/);
  }
  for (const server of [{ product: 'unrelated', contract: WEB_CONTRACT }, { contract: WEB_CONTRACT }, null]) {
    assert.throws(() => checkContract(server), /does not answer as an LGTM Studio server/);
  }
});
