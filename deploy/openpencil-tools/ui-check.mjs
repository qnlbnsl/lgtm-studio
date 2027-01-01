// Draws the layers of some checks and compares their places. The layers are a copy, and the process ends with the turn.
import { deserialize } from 'node:v8';
import { open, writeFile } from 'node:fs/promises';
import { deserializeSceneGraph } from '../core/dist/kiwi/fig/parse/transfer.js';
import { maxImport } from './adapter.mjs';
import { useFonts } from './ui-fonts.mjs';
import { prepareCheck } from './ui-import.mjs';
import { markForeignText } from './ui-spec.mjs';
import { releaseProjection } from './ui-read-index.mjs';

const file = await open('check.bin','r');
async function read(length) {
  const data = Buffer.allocUnsafe(length);
  let offset = 0;
  while (offset<length) {
    const {bytesRead} = await file.read(data,offset,length-offset);
    if (!bytesRead) {
      if (!offset) return;
      throw Error('Incomplete drawing check.');
    }
    offset += bytesRead;
  }
  return data;
}

async function frame() {
  const header = await read(4);
  if (!header) return;
  const length = header.readUInt32LE();
  if (!length || length>256*1024*1024) throw Error('Invalid drawing check length.');
  return deserialize(await read(length));
}

const { jobs,result,start,action,list } = await frame();
await useFonts(jobs[0]?.Capture.fonts);
let bytes = Buffer.byteLength(JSON.stringify(result))+32;
result.checks = [];

async function checkGroup({part,count,proofs,compositions,answer}) {
  const graph = part && deserializeSceneGraph(part), checks = [];
  const first = result.checks.length;
  for (const job of jobs.slice(first,first+count)) {
    if (answer) { checks.push(answer); continue; }
    try {
      if (action==='check') markForeignText(job);
      checks.push(await prepareCheck(graph,{...job,Action:'check'}));
    } catch { checks.push({error:'The saved layer could not be inspected.'}); }
  }
  for (const [i,check] of checks.entries()) {
    // Captures beyond the checked prefix have durable receipts. Only
    // their checks need a later turn if time or response space runs out.
    if (result.checks.length && Date.now()-start>220_000) return false;
    let value;
    try { value = typeof check==='function' ? await check() : check; }
    catch { value = {error:'The saved layer could not be rendered.'}; }
    if (!answer) {
      value.proof = proofs[i];
      value.composition = compositions[i];
    }
    bytes += Buffer.byteLength(JSON.stringify(value))+1;
    if (list && bytes>maxImport && result.checks.length) return false;
    result.checks.push(value);
  }
  return true;
}

try {
  while (result.checks.length<jobs.length) {
    const group = await frame();
    if (!group || !await checkGroup(group)) break;
    if (result.checks.length<jobs.length) releaseProjection();
  }
} finally {
  await file.close();
}
await writeFile('result.json',JSON.stringify(list ? result : result.checks[0]));
process.exit();
