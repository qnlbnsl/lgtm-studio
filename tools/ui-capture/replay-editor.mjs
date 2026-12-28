// Runs inside the editor image. It draws and exports each captured state through the
// production import adapter, a few at a time, and answers with one JSON line per state.
import { createInterface } from 'node:readline';
import { runUIImport } from './adapter.mjs';

const width = Number(process.argv[2]) || 4;
const signal = new AbortController().signal;
const key = name => new Bun.CryptoHasher('sha256').update(name).digest('hex');
const queue = [];
let wake = () => {}, closed = false;

// `spec` is a drawing with a fault, for a test of the comparison. The check still knows the true one.
// `masters` holds the captures of the components whose instances the state shows, by their keys.
async function draw({ id, component, state, capture, spec, masters = {}, group }) {
  if (group) {
    const Jobs = group.map(({ component, state, capture }) => ({
      Kind:'component', Key:key(component + state), Name:component + ' ' + state, Masters:{}, Links:{}, Action:'capture', Capture:capture,
    }));
    const { result } = await runUIImport({ Action:'capture', Check:true, Jobs }, null, true, signal);
    return { id, ...result };
  }
  let start = null;
  const nodes = {};
  for (const [of, master] of Object.entries(masters)) {
    const { result, document } = await runUIImport({ Kind: 'component', Key: key(of), Name: of, Masters: {}, Links: {}, Action: 'capture', Capture: master }, start, true, signal);
    if (result.error) return { id, error: result.error };
    start = new File([document], 'document.fig');
    nodes[of] = result.node;
  }
  const job = { Kind: capture.script.selector ? 'component' : 'screen', Key: key(component + state), Name: `${component} ${state}`, Masters: nodes, Links: {}, Capture: capture };
  const drawn = await runUIImport({ ...job, Action: 'capture', Capture: { ...capture, spec: spec ?? capture.spec } }, start, true, signal);
  if (drawn.result.error) return { id, error: drawn.result.error };
  const file = new File([drawn.document], 'document.fig');
  const { result } = await runUIImport({ ...job, Action: 'check', Node: drawn.result.node, Snapshot: drawn.result.snapshot }, file, false, signal);
  return { id, ...result, document: Buffer.from(await file.arrayBuffer()).toString('base64') };
}

async function worker() {
  for (;;) {
    const job = queue.shift();
    if (job) {
      const answer = await draw(job).catch(err => ({ id: job.id, error: String(err) }));
      process.stdout.write(JSON.stringify(answer) + '\n');
    } else if (closed) return;
    else await new Promise(done => { const prior = wake; wake = () => { prior(); done(); }; });
  }
}
const workers = Array.from({ length: width }, worker);
for await (const line of createInterface({ input: process.stdin })) {
  queue.push(JSON.parse(line));
  wake(); wake = () => {};
}
closed = true;
wake();
await Promise.all(workers);
