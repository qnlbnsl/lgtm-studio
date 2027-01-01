// The drawings that stay open between the jobs of the imports. A drawing is known only by the digest of its file, so a
// job never runs on an older or a newer one. After an edit from outside or a lost answer the digest differs, and the
// file that came with the job is opened.
import { createHash } from 'node:crypto';
import { mkdtempSync, readFileSync, rmSync } from 'node:fs';
import { mkdtemp, readFile, rm, stat, writeFile } from 'node:fs/promises';
import { join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { maxDocument, maxImport } from './adapter.mjs';

const limits = {
  // The editor runs two jobs at the same time, one for each of two imports.
  open: 2,
  // An agent needs a few minutes between two turns. After that, a drawing that opens again costs only seconds.
  quiet: 5 * 60_000,
  // The largest known drawing needs more than this with all its pages, and most jobs need a few pages.
  memory: 4e9,
  // The server and the database can share the machine.
  free: 2e9,
  job: 300_000,
};
const available = () => Number(readFileSync('/proc/meminfo','utf8').match(/^MemAvailable:\s+(\d+)/m)[1]) * 1024;
const digest = bytes => createHash('sha256').update(bytes).digest('hex');

// A process that answers one message at a time. It has the folder of a job, or one of its own.
function startTool(script,dir) {
  const home = dir ?? mkdtempSync('/tmp/openpencil-');
  let answer;
  const child = Bun.spawn([process.execPath,fileURLToPath(new URL(script,import.meta.url))],{
    cwd:home, env:{ HOME:home,XDG_CACHE_HOME:home,PATH:'/usr/local/bin:/usr/bin:/bin' },
    stdout:'ignore', stderr:'ignore', ipc(message) { answer(message); },
  });
  const exited = child.exited.then(status => {
    if (!dir) rmSync(home,{ recursive:true,force:true });
    return status;
  });
  return { exited, kill:() => child.kill('SIGKILL'), ask(step,argument) {
    const answered = new Promise(resolve => { answer = resolve; });
    child.send({ step,argument });
    return Promise.race([answered,exited.then(() => { throw Error('OpenPencil could not complete the operation.'); })]);
  } };
}

async function discard(process) {
  process.kill();
  await process.exited;
}

export function keepDrawings({ start = startTool, limit = limits, free = available } = {}) {
  const idle = []; // The one that was used last is at the end.
  let busy = 0;
  function remove(drawing) {
    clearTimeout(drawing.timer);
    if (idle.includes(drawing)) idle.splice(idle.indexOf(drawing),1);
  }
  function close(drawing) {
    remove(drawing);
    drawing.process.kill();
  }
  function makeRoom() { while (idle.length && idle.length+busy>limit.open) close(idle[0]); }
  function keep(drawing,memory) {
    if (memory>limit.memory || free()<limit.free) return close(drawing);
    drawing.timer = setTimeout(close,limit.quiet,drawing);
    idle.push(drawing);
    makeRoom();
  }

  /** Runs one `ui_import` job on `file`, or on a new drawing. Any other end than an answer discards the drawing. */
  async function run(args,file,save,signal) {
    const dir = await mkdtemp('/tmp/openpencil-'), path = name => join(dir,name);
    let drawing, current, reply, stopped = false, done = false;
    const stop = () => { stopped = true; current?.kill(); };
    const use = process => {
      current = process;
      if (stopped || signal.aborted) throw Error('The job was stopped.');
      return process;
    };
    async function open(name,key) {
      const opened = drawing = { key,process:start('ui-open.mjs') };
      drawing.process.exited.then(() => remove(opened));
      await use(drawing.process).ask('open',name && path(name));
    }
    const timer = setTimeout(stop,limit.job);
    signal.addEventListener('abort',stop,{ once:true });
    busy++;
    try {
      const bytes = file && new Uint8Array(await file.arrayBuffer()), key = bytes ? digest(bytes) : '';
      await writeFile(path('arguments.json'),JSON.stringify(args),{ mode:0o600 });
      drawing = idle.findLast(d => d.key===key);
      if (drawing) remove(drawing);
      makeRoom();
      const openInput = async () => {
        if (bytes) await writeFile(path('document.fig'),bytes,{ mode:0o600 });
        await open(bytes && 'document.fig',key);
      };
      if (!drawing) await openInput();
      reply = await use(drawing.process).ask('run',dir);
      if (reply.whole) {
        await discard(drawing.process);
        await openInput();
        reply = await use(drawing.process).ask('whole',dir);
      }
      let document;
      if (reply.saved) {
        // The process that drew has its own state of the layers. What Studio records is read from the file.
        await discard(drawing.process);
        const { size } = await stat(path('edited.fig'));
        if (!save || !size || size>maxDocument) throw Error('OpenPencil could not save the edited design.');
        document = await readFile(path('edited.fig'));
        await open('edited.fig',digest(document));
        reply = await use(drawing.process).ask('confirm',dir);
      }
      if (reply.check && await use(start('ui-check.mjs',dir)).exited) throw Error('OpenPencil could not complete the operation.');
      if ((await stat(path('result.json'))).size>maxImport) throw Error('The OpenPencil tool result is too large.');
      const result = JSON.parse(await readFile(path('result.json')));
      done = !stopped;
      if (stopped) throw Error('The job was stopped.');
      return { result,...(document && typeof result.error!=='string' && { document:new Blob([document]) }) };
    } finally {
      busy--;
      clearTimeout(timer);
      signal.removeEventListener('abort',stop);
      if (current && current!==drawing?.process) await discard(current);
      if (done && !reply.spent) keep(drawing,reply.memory);
      else if (drawing) await discard(drawing.process);
      await rm(dir,{ recursive:true,force:true });
    }
  }
  return { run, close() { while (idle.length) close(idle[0]); }, get open() { return idle.length; } };
}
