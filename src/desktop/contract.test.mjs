import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import test from 'node:test';
import { WEB_CONTRACT, checkContract } from './contract.mjs';

test('the desktop speaks the revision of the website and refuses every other one', async () => {
  const source = await readFile(new URL('../contracts/revision.ts', import.meta.url), 'utf8');
  assert.equal(WEB_CONTRACT, Number(/WEB_CONTRACT = (\d+);/.exec(source)[1]));
  checkContract({ contract: WEB_CONTRACT });
  for (const server of [{ contract: WEB_CONTRACT - 1 }, { contract: WEB_CONTRACT + 1 }, { contract: String(WEB_CONTRACT) }, {}, null]) {
    assert.throws(() => checkContract(server), /the server speaks revision/);
  }
});
