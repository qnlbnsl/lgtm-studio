// Run from the repository root with node .plans/plans/incremental-imports/evidence/git-title.mjs
import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { mkdtempSync, readFileSync, rmSync, statSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { extname, join, resolve, sep } from 'node:path';
import { fileURLToPath } from 'node:url';
import { isDeepStrictEqual } from 'node:util';
import { draw, pool, studio } from '../../../../tools/ui-capture/replay.mjs';

const root = fileURLToPath(new URL('../../../../', import.meta.url));
const fixtures = join(root, 'src/frontend/mockups');
const site = join(fixtures, 'site');
const chunk = join(site, 'assets/shared/chunks/website.messages.mjs');
const original = 'Merge {branch} into {target}';
const short = 'Combine {branch} into {target}';
const long = short + ' and check that every change passes all of the required checks before the pull request gets merged into the target branch';
const source = readFileSync(chunk, 'utf8');
assert.equal(source.split(original).length, 2, 'Expected a single merge title in the message catalog.');
const mime = { '.html':'text/html', '.js':'text/javascript', '.mjs':'text/javascript', '.css':'text/css', '.woff2':'font/woff2', '.svg':'image/svg+xml' };

async function capture({ page, wait }, title) {
  let loaded = false;
  const result = await studio({ capture:{ route:'/' + page + '.html', hover:wait } }, ({ target }) => {
    const path = resolve(site, '.' + target.split('?')[0]);
    if (!path.startsWith(site + sep) || !statSync(path, { throwIfNoEntry:false })?.isFile()) return { status:404 };
    if (path === chunk) loaded = true;
    const body = path === chunk ? Buffer.from(source.replace(original, title)) : readFileSync(path);
    return { status:200, headers:{ 'content-type':mime[extname(path)] || 'application/octet-stream' }, body:body.toString('base64') };
  });
  assert.ok(loaded, page + ' did not load the message catalog.');
  return result;
}

const dialog = 'shared-git-merge-review-dialog';
const states = JSON.parse(readFileSync(join(fixtures, 'captures/project-code.json'), 'utf8'))
  .filter(({ page }) => page === 'shared-git' || page.startsWith('shared-git-'));
assert.equal(states.length, 11);
assert.equal(new Set(states.map(s => s.page)).size, 11);
const review = states.find(s => s.page === dialog);
assert.ok(review);
const pages = await pool(states, 3, async state => {
  const before = await capture(state, original);
  const after = await capture(state, short);
  if (state !== review) assert.ok(isDeepStrictEqual(before, after), state.page + ' changed unexpectedly.');
  return { page:state.page, before, after };
});
const wrapped = await capture(review, long);
const { before:base, after:next } = pages.find(p => p.page === dialog);

const nodes = n => [n, ...(n.children || []).flatMap(nodes)];
function heading({ spec }, template) {
  const expected = template.replace('{branch}', 'feature/console').replace('{target}', 'master');
  const labels = spec.labels.filter(([, value]) => value === expected);
  assert.equal(labels.length, 1, 'The accessible dialog name must match the title.');
  const matches = nodes(spec).filter(n => n.t === 'text' && n.text.replaceAll('\n', ' ') === expected &&
    n.click?.startsWith(labels[0][0] + '>'));
  assert.equal(matches.length, 1, 'The visible title must belong to that dialog.');
  return matches[0];
}
const before = heading(base, original), after = heading(next, short), wide = heading(wrapped, long);
assert.ok(before.lines === 1 && after.lines === 1 && after.w <= after.room && wide.lines > 1);
console.log('The title widths are', before.w, 'and', after.w, 'pixels in', after.room, 'pixels. The long title spans', wide.lines, 'lines.');

const job = { component:'Git', state:'Dialog' };
const [patch, full] = await draw([
  { ...job, capture:base, redraw:{ before, after, next } },
  { ...job, capture:next },
], { jobs:2 });
assert.ok(!patch.error && !full.error, patch.error || full.error);
assert.ok(patch.saved && patch.drawing?.redrawn);
assert.equal(patch.drawing.node, patch.original.node);
const layers = patch.original.layers;
assert.equal(layers[before.name].length, 1);
const [layer] = layers[before.name];
assert.deepEqual(patch.drawing.layers[after.name], [layer]);
assert.ok(patch.check.renders?.[0] && isDeepStrictEqual(patch.check.renders, full.renders), 'The editor renders differ.');
for (const key of ['interaction', 'placement', 'problem']) assert.equal(patch.check[key], full[key]);
const compare = design => studio({ compare:{ browser:next.browser, design, spec:next.spec, kind:'screen' } });
const regions = await compare(patch.check.renders[0]);
assert.ok(isDeepStrictEqual(regions, await compare(full.renders[0])), 'The comparison regions differ.');
console.log('The full and patched renders match. Both report', regions.length, 'regions. Placement passed in both runs =', full.placement);

const scratch = mkdtempSync(join(tmpdir(), 'studio-git-title-'));
try {
  const path = join(scratch, 'trial.json');
  const heading = { Layer:layer, Before:before.text, Text:after.text, Name:after.name, Width:after.w, Room:after.room };
  writeFileSync(path, JSON.stringify({ pages, wrapped, layers, heading }), { mode:0o600 });
  const overlay = fileURLToPath(new URL('git-title-overlay.json', import.meta.url));
  const output = execFileSync('go', ['test', '-overlay=' + overlay, './src/server/internal/mockups',
    '-run', '^TestStudioGitRedrawProof$', '-count=1', '-v'], {
    cwd:root, env:{ ...process.env, STUDIO_GIT_TITLE_TRIAL:path }, encoding:'utf8', stdio:['ignore', 'pipe', 'inherit'],
  });
  process.stdout.write(output);
  assert.match(output, /--- PASS: TestStudioGitRedrawProof/);
} finally {
  rmSync(scratch, { recursive:true, force:true });
}
