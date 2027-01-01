import { mkdtemp, rm, writeFile } from 'node:fs/promises';
import { join } from 'node:path';
import { fileURLToPath } from 'node:url';

export const maxDocument = 64 * 1024 * 1024;
export const maxImport = 16 * 1024 * 1024;
const maxResult = 48 * 1024;
const maxRequest = maxResult + 1024;

export function makePencilHandler(definitions, run, inspectFonts, importUI) {
  const tools = new Map(definitions
    .filter((tool) => tool.availability === 'default' && tool.capabilities.length > 0 &&
      tool.capabilities.every((capability) => capability === 'document:read' || capability === 'document:write'))
    .map((tool) => [tool.name, tool]));
  const refused = (error) => Response.json({ error }, { status: 422 });
  let running = 0;
  return async (request, server) => {
    if (new URL(request.url).pathname !== '/tool' || request.method !== 'POST') {
      return new Response(null, { status: 404 });
    }
    if (running >= 2) return new Response(null, { status: 503 });
    running++;
    try {
      const form = await request.formData();
      const raw = form.get('request');
      if (typeof raw !== 'string' || Buffer.byteLength(raw) > maxImport + 1024) {
        return refused('The OpenPencil request could not be read.');
      }
      const input = JSON.parse(raw);
      const file = form.get('document');
      const validDocument = file instanceof File &&
        ['document.fig', 'document.pen'].includes(file.name) && file.size <= maxDocument;
      if (input.operation === 'ui_import' && importUI) {
        const job = input.arguments;
        const save = ['capture','flow'].includes(job?.Action);
        if (!save && !['check','prove'].includes(job?.Action) || save !== input.canSave ||
            (file === null ? job.Action !== 'capture' || Object.keys(job.Masters ?? {}).length > 0 : !validDocument || file.name !== 'document.fig')) {
          return refused('The interface drawing request is invalid.');
        }
        // The child deadline bounds this operation. Leave the normal idle
        // timeout in place until the request has passed validation.
        server?.timeout(request,0);
        const { result, document } = await importUI(job, file, save, request.signal);
        if (result?.error) return refused(result.error.slice(0, 512));
        return reply(result, save ? document : undefined, maxImport);
      }
      if (Buffer.byteLength(raw) > maxRequest) return refused('The OpenPencil request is too large.');
      if (input.operation === 'inspect_fonts') {
        if (!validDocument) return refused('The OpenPencil document could not be read.');
        server?.timeout(request, 0);
        return reply(await inspectFonts(file, request.signal));
      }
      const tool = tools.get(input.tool);
      if (input.operation === 'list' && file === null) {
        return reply([...tools.values()].map(({ name, effect }) => ({ name, effect })));
      }
      if (!tool) return refused('This OpenPencil tool is not available for a registered design.');
      if (input.operation === 'describe' && file === null) return reply(tool);
      if (input.operation !== 'call' || !validDocument ||
          !input.arguments || typeof input.arguments !== 'object' || Array.isArray(input.arguments)) {
        return refused('The OpenPencil call could not be read.');
      }
      const save = tool.effect === 'write';
      if (save && input.canSave !== true) {
        return refused('An OpenPencil edit requires the current design digest and permission to edit.');
      }
      if (save && file.name !== 'document.fig') {
        return refused('This OpenPencil version can save edits to .fig files.');
      }
      server?.timeout(request, 0);
      const { result, document } = await run(tool.name, input.arguments, file, save, request.signal);
      if (result && typeof result.error === 'string') return refused(result.error.slice(0, 512));
      return reply(result, save ? document : undefined);
    } catch {
      return refused('OpenPencil could not run the tool on this design.');
    } finally {
      running--;
    }
  };
}

function reply(result, document, limit = maxResult) {
  const data = JSON.stringify(result);
  if (data === undefined || Buffer.byteLength(data) > limit) {
    return Response.json({ error: 'The OpenPencil tool result is too large.' }, { status: 422 });
  }
  const form = new FormData();
  form.set('result', data);
  if (document) form.set('document', document, 'document.fig');
  return new Response(form, { headers: { 'Cache-Control': 'no-store' } });
}

async function boundedOutput(stream, limit) {
  const chunks = [];
  let size = 0;
  for await (const chunk of stream) {
    size += chunk.length;
    if (size > limit) throw new Error('The OpenPencil tool result is too large.');
    chunks.push(chunk);
  }
  return Buffer.concat(chunks).toString('utf8');
}

// The CLI runs the same document tool implementations as the upstream Model Context Protocol server.
export async function runPinnedTool(tool, args, file, save, signal) {
  const cli = fileURLToPath(new URL('../cli/dist/index.mjs', import.meta.url));
  const command = [cli, 'tool', 'call', tool, file.name, '--args-file', 'arguments.json', '--json',
    ...(save ? ['--output', 'edited.fig'] : [])];
  return runDocument(file, command, signal, { args, save });
}

export async function runFontInspection(file, signal) {
  const script = fileURLToPath(new URL('./fonts.mjs', import.meta.url));
  const { result } = await runDocument(file, [script, file.name], signal);
  return result;
}

export async function runUIImport(args, file, save, signal) {
  const script = fileURLToPath(new URL('./ui-import.mjs', import.meta.url));
  return runDocument(file, [script], signal, { args, save, limit: maxImport, timeout: 300_000 });
}

async function runDocument(file, command, signal, { args, save, limit = maxResult, timeout = 120_000 } = {}) {
  const dir = await mkdtemp('/tmp/openpencil-');
  let child;
  let timer;
  const stop = () => child?.kill('SIGKILL');
  try {
    if (file) await writeFile(join(dir, file.name), new Uint8Array(await file.arrayBuffer()), { mode: 0o600 });
    if (args) await writeFile(join(dir, 'arguments.json'), JSON.stringify(args), { mode: 0o600 });
    child = Bun.spawn([process.execPath, ...command], {
      cwd: dir,
      env: { HOME: dir, XDG_CACHE_HOME: dir, PATH: '/usr/local/bin:/usr/bin:/bin' },
      stdout: 'pipe',
      stderr: 'ignore',
    });
    timer = setTimeout(stop, timeout);
    signal.addEventListener('abort', stop, { once: true });
    if (signal.aborted) stop();
    const [output, status] = await Promise.all([boundedOutput(child.stdout, limit), child.exited]);
    if (status !== 0) throw new Error('OpenPencil could not complete the operation.');
    const result = JSON.parse(output);
    if (!save || (limit === maxImport && (result?.preserved || result?.reused)) || (result && typeof result.error === 'string')) return { result };
    const edited = Bun.file(join(dir, 'edited.fig'));
    if (!(await edited.exists()) || edited.size === 0 || edited.size > maxDocument) {
      throw new Error('OpenPencil could not save the edited design.');
    }
    // Materialize the bytes before the temporary checkout is removed.
    return { result, document: new Blob([await edited.arrayBuffer()]) };
  } finally {
    clearTimeout(timer);
    signal.removeEventListener('abort', stop);
    if (child) {
      stop();
      await child.exited;
    }
    await rm(dir, { recursive: true, force: true });
  }
}
