// Draws the layers of some checks and compares their places. The layers are a copy, and the process ends with the turn.
import { deserialize } from 'node:v8';
import { readFile, writeFile } from 'node:fs/promises';
import { deserializeSceneGraph } from '../core/dist/kiwi/fig/parse/transfer.js';
import { maxImport } from './adapter.mjs';
import { useFonts } from './ui-fonts.mjs';
import { prepareCheck } from './ui-import.mjs';
import { markForeignText } from './ui-spec.mjs';

const { part,jobs,proofs,compositions,result,start,action,list } = deserialize(await readFile('check.bin'));
const graph = deserializeSceneGraph(part), checks = [];
await useFonts(jobs[0]?.Capture.fonts);
for (const job of jobs) {
  try {
    if (action==='check') markForeignText(job);
    checks.push(await prepareCheck(graph,{...job,Action:'check'}));
  } catch { checks.push({error:'The saved layer could not be inspected.'}); }
}
let bytes = Buffer.byteLength(JSON.stringify(result))+32;
result.checks = [];
for (const [i,check] of checks.entries()) {
  // Captures beyond the checked prefix have durable receipts. Only
  // their checks need a later turn if time or response space runs out.
  if (result.checks.length && Date.now()-start>220_000) break;
  let answer;
  try { answer = typeof check==='function' ? await check() : check; }
  catch { answer = {error:'The saved layer could not be rendered.'}; }
  answer.proof = proofs[i];
  answer.composition = compositions[i];
  bytes += Buffer.byteLength(JSON.stringify(answer))+1;
  if (list && bytes>maxImport && result.checks.length) break;
  result.checks.push(answer);
}
await writeFile('result.json',JSON.stringify(list ? result : result.checks[0]));
process.exit();
