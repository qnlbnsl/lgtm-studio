// Calls the pinned OpenPencil CLI through the throwaway container "uicap-op" (see ../README notes in the report).
import { spawnSync } from 'node:child_process';
import { writeFileSync, readFileSync } from 'node:fs';
import { join, dirname, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
const out = resolve(dirname(fileURLToPath(import.meta.url)), '..', process.env.UIC_OUT || 'out');
const container = process.env.UIC_CONTAINER || 'uicap-op';

export function tool(name, args, file, { write = false, output } = {}) {
  const argsFile = join(out, '.args.json');
  writeFileSync(argsFile, JSON.stringify(args));
  const cmd = ['exec', '-i', container, 'bun', ...(process.env.UIC_PRELOAD ? ['--preload', process.env.UIC_PRELOAD] : []), '/src/packages/cli/dist/index.mjs', 'tool', 'call', name, '/work/' + file,
    '--args-file', '/work/.args.json', '--json', ...(write ? ['-w'] : []), ...(output ? ['-o', '/work/' + output] : [])];
  const r = spawnSync('docker', cmd, { encoding: 'utf8', maxBuffer: 1 << 28 });
  if (r.status !== 0) throw new Error(`${name} failed: ${r.stderr || r.stdout}`);
  let json; try { json = JSON.parse(r.stdout); } catch { throw new Error(`${name} gave no JSON: ${r.stdout.slice(0, 400)}`); }
  if (json && json.error) throw new Error(`${name}: ${json.error}`);
  return json;
}
export function render(file, jsx, extra = {}) { return tool('render', { jsx, ...extra }, file, { write: true }); }
export function exportPng(file, id, scale = 1) {
  const j = tool('export_image', { ids: [id], scale }, file);
  return Buffer.from(j.base64, 'base64');
}
