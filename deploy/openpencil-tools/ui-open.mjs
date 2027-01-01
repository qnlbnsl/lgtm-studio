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
import { editDrawing, verifyEdits } from './ui-write.mjs';
import { checkProofs, importedRoot, placementCounts } from './ui-spec.mjs';
import { describeAll, draw } from './ui-import.mjs';
import { fontsUsed } from './ui-fonts.mjs';

// Only the immutable directory survives between calls on the same digest.
let bytes,reader;
const directory = () => bytes && (reader ??= openDrawingReader(bytes));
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
  const { graph } = projection;
  const roots = jobs.map(job => { try { return importedRoot(graph,{...job,Action:'check'}); } catch { /* The check says so. */ } });
  const prove = provePages(graph), proofs = roots.map(root => { try { return prove(root).proof; } catch { return ''; } });
  // Read the same saved layers that produced the proof before the
  // disposable renderer can measure or adjust a text layer.
  const compositions = roots.map(root => root && placementCounts(graph,root));
  const part = serializeSceneGraph(graph);
  await writeFile(join(dir,'check.bin'),serialize({ part,jobs,proofs,compositions,result,start,action:input.Action,list:!!input.Jobs }));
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
    if (input.Check && jobs.length) {
      const ids = jobs.flatMap(job => [job.Node,...Object.values(job.Masters)]);
      return prepareChecks(dir,input,jobs,result,start,await directory().read(ids));
    }
  }
  return answer(dir,result);
}

async function inspect(dir,input,start) {
  const prove = input.Action==='prove', jobs = prove ? [] : batch(input);
  const ids = prove ? Object.keys(input.Proofs) : jobs.flatMap(j=>[j.Node,...Object.values(j.Masters)]);
  try {
    const index = directory();
    const present = index ? ids.filter(index.has) : [];
    if (!present.length) {
      const missing = jobs.map(()=>({ missing:true, placement:false, interaction:false, renders:[], proof:'' }));
      return answer(dir,prove ? { unchanged:[] } : input.Jobs ? {checks:missing} : missing[0]);
    }
    if (!prove) return prepareChecks(dir,input,jobs,{},start,await index.read(present));
    const unchanged = await proveSelections(index,present,graph => {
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

export const steps = {
  async open(file) {
    reader = undefined;
    bytes = file && await buffer(file);
  },

  async run(dir) {
    const start = Date.now(), input = JSON.parse(await readFile(join(dir,'arguments.json')));
    if (input.Action==='prove' || input.Action==='check') return inspect(dir,input,start);
    const jobs = batch(input);
    try {
      const index = directory();
      const { answer:early,result,edits,data,proof,graph } = await editDrawing(index,jobs,
        graph => draw(graph,input,jobs,id => !!graph.getNode(id) || !!index?.has(id)));
      if (early) await answer(dir,early);
      else if (data) {
        await writeFile(join(dir,'edited.fig'),data);
        await writeFile(join(dir,'drawn.json'),JSON.stringify({input:{Action:input.Action,Jobs:!!input.Jobs,Check:input.Check},
          jobs:jobs.slice(0,edits.length),result,edits,start,proof}));
        return { saved:true };
      } else {
        result.drawings = describeAll(graph,jobs,edits);
        const reply = await finish(dir,input,jobs.slice(0,edits.length),result,start);
        return { ...reply,spent:fontsUsed };
      }
    } catch (error) {
      if (!(error instanceof DrawingReadError)) throw error;
      await answer(dir,{error:error.message});
    }
    return { spent:fontsUsed };
  },

  // This process opened the candidate from disk. Recheck the dependent groups
  // before releasing a single result or a byte of the candidate to Studio.
  async confirm(dir) {
    const { input,jobs,result,edits,start,proof } = JSON.parse(await readFile(join(dir,'drawn.json')));
    try {
      const index = directory();
      Object.assign(result,await verifyEdits(index,proof,jobs));
      const ids = jobs.flatMap((job,i)=>[edits[i].id,...Object.values(job.Masters)]).filter(index.has);
      const {graph} = await index.read(ids,{links:'headers'});
      result.drawings = describeAll(graph,jobs,edits);
      return await finish(dir,input,jobs,result,start);
    } catch (error) {
      if (!(error instanceof DrawingReadError)) throw error;
      await answer(dir,{error:error.message});
    }
  },
};

if (typeof Bun!=='undefined') {
  process.on('message',async ({ step,argument }) => {
    try {
      const reply = await steps[step](argument);
      // Loading leaves as much garbage as data.
      Bun.gc(true);
      process.send({ ...reply,memory:process.memoryUsage.rss() });
    } catch { process.exit(1); }
  });
  process.on('disconnect',() => process.exit());
}
