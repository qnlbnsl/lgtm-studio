#!/usr/bin/env node
// Draws, exports and compares stored captures with the production code of this checkout.
// It needs the editor image, but no server, no database and no running import.
//
//   node tools/ui-capture/replay.mjs captures.json [--out folder] [--only text] [--jobs 8] [--image name]
//
// The file is a list of { component, state, capture }, where capture is the stored value of an item.
import { spawn } from 'node:child_process';
import { mkdirSync, readFileSync, writeFileSync } from 'node:fs';
import { availableParallelism } from 'node:os';
import { join } from 'node:path';
import { createInterface } from 'node:readline';
import { fileURLToPath } from 'node:url';

const here = path => fileURLToPath(new URL(path, import.meta.url));
const adapter = here('../../deploy/openpencil-tools');
const modules = ['adapter', 'drawings', 'jsx', 'ui-check', 'ui-fonts', 'ui-import', 'ui-layout',
  'ui-open', 'ui-read', 'ui-read-index', 'ui-render', 'ui-spec', 'ui-write'];

/** Runs one job of the client's capture program and returns its result. */
export function studio(job, answer) {
  return new Promise((resolve, reject) => {
    const child = spawn(process.execPath, [here('studio.mjs')], { stdio: ['pipe', 'pipe', 'inherit'] });
    let result;
    createInterface({ input: child.stdout }).on('line', async line => {
      const message = JSON.parse(line);
      if (message.target || message.nextDebug) child.stdin.write(JSON.stringify(await answer(message)) + '\n');
      else result = message;
    });
    child.on('error', reject);
    child.on('close', () => result?.result ? resolve(result.result) : reject(Error(`The capture program answered ${JSON.stringify(result)}.`)));
    child.stdin.on('error', () => {});
    child.stdin.write(JSON.stringify(job) + '\n');
    if (job.compare) child.stdin.end();
  });
}

/** Runs work over items with a fixed width. */
export async function pool(items, width, work) {
  const results = [];
  let next = 0;
  await Promise.all(Array.from({ length: Math.min(width, items.length) }, async () => {
    while (next < items.length) { const i = next++; results[i] = await work(items[i], i); }
  }));
  return results;
}

/** Draws every state in its own document and returns placement, renders and the document. */
export function draw(items, { image = process.env.LGTM_UI_EDITOR_IMAGE || 'lgtm-editor:lgtm-stack', jobs }) {
  return new Promise((resolve, reject) => {
    const mount = (from, to) => ['-v', `${from}:/src/packages/mcp/${to}:ro`];
    const child = spawn('docker', ['run', '--rm', '-i', '--pull', 'never', '--name', `lgtm-ui-replay-${process.pid}`,
      '--network', 'none', '--read-only', '--tmpfs', '/tmp:size=2g', '--cpus', String(jobs), '--memory', '8g',
      ...modules.flatMap(name => mount(join(adapter, name + '.mjs'), name + '.mjs')),
      ...mount(here('replay-editor.mjs'), 'replay-editor.mjs'),
      '--entrypoint', '/usr/local/bin/bun', image, '/src/packages/mcp/replay-editor.mjs', String(jobs)],
    { stdio: ['pipe', 'pipe', 'inherit'] });
    const results = [];
    createInterface({ input: child.stdout }).on('line', line => { const r = JSON.parse(line); results[r.id] = r; });
    child.on('error', reject);
    child.on('close', code => code ? reject(Error(`The editor container ended with status ${code}.`)) : resolve(results));
    for (const [id, item] of items.entries()) child.stdin.write(JSON.stringify({ id, ...item }) + '\n');
    child.stdin.end();
  });
}

const verdict = region => region.flags.length === 4 ? 'defect' : 'review';

/** Replays the captures and returns one row per state. */
export async function replay(items, { image, jobs = 8 } = {}) {
  jobs = Math.min(jobs, availableParallelism());
  const drawn = await draw(items, { image, jobs });
  return pool(items, jobs, async ({ component, state, capture }, i) => {
    const row = { component, state, ...drawn[i] };
    if (row.error || !row.renders) return { ...row, pass: false, regions: [] };
    row.regions = (await Promise.all(row.renders.map(async (design, copy) =>
      (await studio({ compare: { browser: capture.browser, design, spec: capture.spec, kind: capture.script.selector ? 'component' : 'screen' } }))
        .map(r => ({ ...r, copy, verdict: verdict(r) }))))).flat();
    row.pass = row.placement && !row.regions.length;
    return row;
  });
}

const size = png => { const b = Buffer.from(png, 'base64'); return [b.readUInt32BE(16), b.readUInt32BE(20)]; };

export function table(rows, items) {
  const lines = rows.map((row, i) => {
    const browser = size(items[i].capture.browser).join('x'), design = row.renders ? size(row.renders[0]).join('x') : '-';
    const regions = row.regions.filter(r => !r.copy);
    return [row.pass ? 'pass' : 'FAIL', `${row.component} ${row.state}`, row.error ? 'error' : row.placement ? 'ok' : `no: ${row.problem ?? '?'}`,
      browser === design ? 'same' : `${browser} / ${design}`, regions.filter(r => r.verdict === 'defect').length, regions.filter(r => r.verdict === 'review').length,
      row.error ?? regions.slice(0, 3).map(r => r.element).join('; ')];
  });
  const all = [['result', 'state', 'placement', 'size', 'defect', 'review', 'elements'], ...lines].map(r => r.map(String));
  const width = all[0].map((_, i) => Math.max(...all.map(r => r[i].length)));
  return all.map(r => r.map((v, i) => i === r.length - 1 ? v : v.padEnd(width[i])).join('  ')).join('\n') +
    `\n\n${rows.filter(r => r.pass).length} of ${rows.length} states pass. Placement holds for ${rows.filter(r => r.placement).length}. ` +
    `The picture matches for ${rows.filter(r => r.renders && !r.regions.length).length}.`;
}

if (process.argv[1] === fileURLToPath(import.meta.url)) {
  const args = process.argv.slice(2), options = {};
  let file, out, only;
  for (let i = 0; i < args.length; i++) {
    if (args[i] === '--out') out = args[++i];
    else if (args[i] === '--only') only = args[++i];
    else if (args[i] === '--jobs') options.jobs = Number(args[++i]);
    else if (args[i] === '--image') options.image = args[++i];
    else file = args[i];
  }
  const items = JSON.parse(readFileSync(file, 'utf8')).filter(i => !only || `${i.component} ${i.state}`.includes(only));
  const rows = await replay(items, options);
  if (out) {
    mkdirSync(out, { recursive: true });
    rows.forEach((row, i) => {
      const name = join(out, `${row.component}-${row.state}`), put = (end, data) => writeFileSync(`${name}.${end}`, Buffer.from(data, 'base64'));
      put('browser.png', items[i].capture.browser);
      row.renders?.forEach((data, copy) => put(`design${copy}.png`, data));
      if (row.document) put('fig', row.document);
      writeFileSync(`${name}.json`, JSON.stringify(row.regions.map(({ browser, design, ...r }) => r), null, 1));
    });
  }
  console.log(table(rows, items));
}
