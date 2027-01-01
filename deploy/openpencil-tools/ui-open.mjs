// Keeps one drawing open between the jobs of an import. It is a process of its own, so that a job that fails or stops
// takes the drawing with it. It never draws or measures text for a check, because that changes the layers and the fonts:
// a check runs on a copy of its layers in ui-check.mjs. A drawing that was changed is never used again. The file that
// was saved opens in a new process, which answers from what it reads there.
import { serialize } from 'node:v8';
import { join } from 'node:path';
import { readFile, writeFile } from 'node:fs/promises';
import { listPrototypeLinks } from '@open-pencil/scene-graph';
import { serializeSceneGraph } from '../core/dist/kiwi/fig/parse/transfer.js';
import { openDrawingReader } from './ui-read.mjs';
import { DrawingReadError, proveSelections } from './ui-read-index.mjs';
import { openPages, partOf } from './ui-pages.mjs';
import { changedRecords, knownRoots, readRecords } from './ui-records.mjs';
import { checkedRoots, checkProofs, importedRoot, placingRoots, snapshot } from './ui-spec.mjs';
import { describeAll, draw } from './ui-import.mjs';
import { fontsUsed } from './ui-fonts.mjs';

// The pool keys this process by the input digest. Retain one index at a time.
// The mutation path must never see the reader's incomplete projection.
let bytes,drawing,reader;
async function writableDrawing() {
  if (reader) {
    reader = undefined;
    Bun.gc(true);
  }
  drawing ??= await openPages(bytes);
  return drawing;
}

function readOnlyDirectory() {
  if (drawing) {
    drawing = undefined;
    Bun.gc(true);
  }
  return reader ??= openDrawingReader(bytes);
}
const buffer = async file => { const data = await readFile(file); return data.buffer.slice(data.byteOffset,data.byteOffset+data.length); };
const provePages = graph => checkProofs(graph,id=>listPrototypeLinks(graph,id).map(l=>l.destinationId).filter(Boolean));

function batch(input) {
  const flow = input.Action==='flow', jobs = flow ? input.Jobs : input.Jobs ?? [input];
  if (!jobs.length || jobs.length>(input.Action==='check'?64:32) || jobs.some(j=>j.Action!==input.Action)) throw Error('Incompatible drawing jobs.');
  if (!flow) {
    const fonts = jobs[0].Capture.fonts;
    for (const job of jobs.slice(1)) {
      if (job.Capture.fonts && JSON.stringify(job.Capture.fonts)!==JSON.stringify(fonts)) throw Error('Incompatible fonts.');
      job.Capture.fonts = fonts;
    }
  }
  return jobs;
}

// Hands the layers of the jobs to ui-check.mjs, with the proof of what they are now.
async function prepareChecks(dir,input,jobs,result,start,projection) {
  const { graph } = projection ?? drawing;
  const roots = jobs.map(job => { try { return importedRoot(graph,{...job,Action:'check'}); } catch { /* The check says so. */ } });
  if (!projection) drawing.loadRoots(roots.flatMap(root => root ? [root.id] : []));
  const prove = provePages(graph), proofs = roots.map(root => { try { return prove(root).proof; } catch { return ''; } });
  // Include the resolved targets in the disposable graph too. The compact
  // projection already contains just the union for this batch.
  const part = projection ? serializeSceneGraph(graph) : partOf(graph,jobs.flatMap(job => [job.Node,...Object.values(job.Masters)]));
  await writeFile(join(dir,'check.bin'),serialize({ part,jobs,proofs,result,start,action:input.Action,list:!!input.Jobs }));
  return { check:true };
}

const answer = (dir,result) => writeFile(join(dir,'result.json'),JSON.stringify(result));

async function finish(dir,input,jobs,result,start) {
  if (input.Action!=='flow') {
    for (const [i,d] of result.drawings.entries()) {
      if (d.error) return answer(dir,d);
      jobs[i].Node = d.node;
    }
    if (!input.Jobs) return answer(dir,{...result.drawings[0],unchanged:result.unchanged,moved:result.moved});
    if (input.Check) return prepareChecks(dir,input,jobs,result,start);
  }
  return answer(dir,result);
}

async function inspect(dir,input,start) {
  const prove = input.Action==='prove', jobs = prove ? [] : batch(input);
  const ids = prove ? Object.keys(input.Proofs) : jobs.flatMap(j=>[j.Node,...Object.values(j.Masters)]);
  try {
    const directory = bytes && readOnlyDirectory();
    const present = directory ? ids.filter(directory.has) : [];
    if (!present.length) {
      const missing = jobs.map(()=>({ missing:true, placement:false, interaction:false, renders:[], proof:'' }));
      return answer(dir,prove ? { unchanged:[] } : input.Jobs ? {checks:missing} : missing[0]);
    }
    if (!prove) return prepareChecks(dir,input,jobs,{},start,await directory.read(present));
    const unchanged = await proveSelections(directory,present,graph => {
      const proof = provePages(graph);
      return id => {
        const root = graph.getNode(id), now = root && proof(root);
        return now?.proof && now.proof===input.Proofs[id] ? now.roots : [];
      };
    });
    return answer(dir,{ unchanged });
  } catch (error) {
    if (!(error instanceof DrawingReadError)) throw error;
    return answer(dir,prove ? { unchanged:[] } : {error:error.message});
  }
}

const steps = {
  async open(file) { bytes = file && await buffer(file); },

  async run(dir,whole = false) {
    const start = Date.now(), input = JSON.parse(await readFile(join(dir,'arguments.json')));
    if (input.Action==='prove' || input.Action==='check') return inspect(dir,input,start);
    const jobs = batch(input);
    const { graph } = await writableDrawing();
    drawing.loadJobs(jobs);
    const prior = checkedRoots(graph,jobs), guards = placingRoots(graph,jobs);
    const planned = jobs.map(j => ({ Node:j.Node,Masters:j.Masters }));
    const { answer:early,result,edits,data } = await draw(graph,input,jobs,drawing.exists);
    if (early) await answer(dir,early);
    else if (data) {
      await writeFile(join(dir,'edited.fig'),data);
      // Every page with another record, or with a copy of a changed component, was loaded before the change. The
      // library writes some drawings whole, such as one with animations. The job then starts again with every page.
      const saved = drawing.records && readRecords(await buffer(join(dir,'edited.fig')));
      const pages = !saved ? [] : whole ? saved.pages.map(p => p.id) : changedPages(drawing.records,saved);
      if (!pages || !whole && pages.some(page => drawing.records.all.has(page) && !drawing.loaded.has(page))) return { whole:true };
      const still = saved ? knownRoots(drawing.records,new Set(pages)) : [];
      await writeFile(join(dir,'drawn.json'),JSON.stringify({ input:{Action:input.Action,Jobs:!!input.Jobs,Check:input.Check},
        jobs:jobs.slice(0,edits.length),planned,result,edits,start,pages,still,prior:[...prior],guards:[...guards] }));
      return { saved:true };
    } else {
      result.drawings = describeAll(graph,jobs,edits);
      const reply = await finish(dir,input,jobs.slice(0,edits.length),result,start);
      return { ...reply,spent:fontsUsed };
    }
    return { spent:fontsUsed };
  },

  async whole(dir) {
    await writableDrawing();
    drawing.records.pages.forEach(p => drawing.page(p.id));
    return steps.run(dir,true);
  },

  // The saved file is open now. Everything that the answer says is read from it.
  async confirm(dir) {
    const { input,jobs,planned,result,edits,start,pages,still,prior,guards } = JSON.parse(await readFile(join(dir,'drawn.json')));
    const { graph } = await writableDrawing();
    pages.forEach(drawing.page);
    drawing.loadJobs(jobs.map((job,i) => ({...job,Node:edits[i].id ?? job.Node,Action:job.Action==='flow' ? 'flow' : 'check'})));
    const before = new Map(prior), now = checkedRoots(graph,planned), on = new Set(pages);
    result.unchanged = [...still,...[...before.keys()].filter(key => on.has(drawing.records.pageOf(key)) && before.get(key)===now.get(key))];
    const moved = guards.flatMap(([id,before]) => {
      const root = graph.getNode(id), after = root && snapshot(graph,root);
      return after && before.some(b => b!==after) ? [[id,[...before,after]]] : [];
    });
    if (moved.length) result.moved = Object.fromEntries(moved);
    result.drawings = describeAll(graph,jobs,edits);
    return finish(dir,input,jobs,result,start);
  },
};

// The pages whose layers can differ in the saved file, if it was not written whole, by its own records and by the components that changed.
function changedPages(before,after) {
  const changed = changedRecords(before,after);
  if (!changed) return;
  const pages = new Set(), components = new Set();
  for (const id of changed) for (const records of [before,after]) {
    const r = records.all.get(id);
    if (!r || r.type==='CANVAS' && before.all.has(id) && after.all.has(id)) continue;
    const page = records.pageOf(id);
    if (page) pages.add(page);
    for (let n=r; n; n=records.all.get(n.parent)) if (n.type==='SYMBOL') components.add(n.id);
  }
  if (components.size) for (const records of [before,after]) records.usePages([...components]).forEach(page => pages.add(page));
  return [...pages];
}

process.on('message',async ({ step,argument }) => {
  try {
    const reply = await steps[step](argument);
    // Loading leaves as much garbage as data.
    Bun.gc(true);
    process.send({ ...reply,memory:process.memoryUsage.rss() });
  } catch { process.exit(1); }
});
process.on('disconnect',() => process.exit());
