// Reproducible assigned build observations; no product test suites are run.
import { readdir, readFile } from 'node:fs/promises';
import { resolve, relative } from 'node:path';
import { createHash } from 'node:crypto';
import { spawnSync } from 'node:child_process';
import assert from 'node:assert/strict';
const root = resolve('src/frontend/mockups');
async function snapshot(folder, base = folder) {
  const result = {};
  for (const entry of await readdir(folder, {withFileTypes:true})) {
    const file = resolve(folder, entry.name);
    if (entry.isDirectory()) Object.assign(result, await snapshot(file, base));
    else result[relative(base, file)] = createHash('sha256').update(await readFile(file)).digest('hex');
  }
  return result;
}
function build(args = []) {
  const run = spawnSync(process.execPath, [root+'/host/build.mjs', ...args], {encoding:'utf8'});
  assert.equal(run.status, 0, run.stdout + run.stderr);
  console.log('build ' + args.join(' ') + ': exit ' + run.status);
}
build();
const first = await snapshot(root+'/site');
build();
assert.deepEqual(await snapshot(root+'/site'), first);
console.log('Two full builds: identical SHA-256 for every output file.');
build(['--team','shared-shell']);
assert.deepEqual(await snapshot(root+'/site'), first);
console.log('Team build: identical SHA-256 for every output file, including other teams and shared assets.');
assert.deepEqual(await snapshot(root+'/site/static/shared-shell'), await snapshot(root+'/pages/shared-shell/static'));
console.log('Static source and output: byte-identical.');
let total = 0;
for (const path of Object.keys(first)) total += (await readFile(root+'/site/'+path)).length;
console.log('site/: '+Object.keys(first).length+' files, '+total+' bytes of file contents.');
