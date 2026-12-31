import { createRequire } from 'node:module';
import { extractMessages } from './messages.mjs';
import { readFileSync, existsSync } from 'node:fs';
import { readFile, writeFile, mkdir, readdir, rm, cp } from 'node:fs/promises';
import { resolve, relative, dirname } from 'node:path';
import { fileURLToPath } from 'node:url';
const root = fileURLToPath(new URL('../', import.meta.url));
const ui = resolve(root, '../../client/ui');
const requireUI = createRequire(resolve(ui, 'package.json'));
const babel = requireUI('@babel/core');
function resolveBrowser(source, importer) {
  const req = importer ? createRequire(importer) : requireUI;
  let path;
  try { path = requireUI.resolve(source); } catch { path = req.resolve(source); }
  const name = source.startsWith('@') ? source.split('/').slice(0, 2).join('/') : source.split('/')[0];
  let folder = dirname(path);
  while (folder !== dirname(folder)) {
    const manifest = resolve(folder, 'package.json');
    if (existsSync(manifest)) {
      const pkg = JSON.parse(readFileSync(manifest, 'utf8'));
      if (pkg.name === name) {
        const key = '.' + source.slice(name.length);
        let entry = pkg.exports?.[key] ?? (key === '.' ? pkg.exports : null);
        while (entry && typeof entry === 'object') entry = entry.browser ?? entry.import ?? entry.default;
        return entry && typeof entry === 'string' ? resolve(folder, entry) : path;
      }
    }
    folder = dirname(folder);
  }
  return path;
}
const { build } = await import(requireUI.resolve('vite'));
const { preact } = await import(requireUI.resolve('@preact/preset-vite'));
const site = resolve(root, 'site');
const preflight = await readFile(resolve(root, 'host/preflight.js'), 'utf8');
const team = process.argv.includes('--team') ? process.argv[process.argv.indexOf('--team') + 1] : null;
if (team && !/^[a-z0-9-]+$/.test(team)) throw new Error('Invalid team name');
async function walk(folder) {
  return (await Promise.all((await readdir(folder, { withFileTypes: true })).map(e => e.isDirectory() ? walk(resolve(folder, e.name)) : resolve(folder, e.name)))).flat();
}
const productFiles = (await walk(resolve(ui, 'src'))).filter(p => /\.(ts|tsx)$/.test(p) && !p.endsWith('.d.ts'));
const entries = Object.fromEntries(productFiles.map(p => ['product/' + relative(resolve(ui, 'src'), p).replace(/\.(ts|tsx)$/, ''), p]));
Object.assign(entries, { fixtures: resolve(root, 'host/fixtures.ts'), runtime: resolve(root, 'host/runtime.ts'), bootstrap: resolve(root, 'host/bootstrap.ts'), demo: resolve(root, 'host/demo.ts'), dependencies: resolve(root, 'host/dependencies.ts') });
const sharedIds = new Map(Object.entries(entries).map(([name, path]) => [path, name + '.js']));
const packages = ['preact', 'preact/hooks', 'preact/jsx-runtime', '@bufbuild/protobuf', '@bufbuild/protobuf/wkt', '@bufbuild/protobuf/reflect', '@connectrpc/connect', '@connectrpc/connect-web'];
const sharedPackages = Object.fromEntries(packages.map((p, i) => [p, 'package-' + i]));
for (const p of packages) { const path = resolveBrowser(p); entries[sharedPackages[p]] = path; sharedIds.set(path, sharedPackages[p] + '.js'); }
const aliases = [
  { find: '@playwright/test', replacement: resolve(root, 'host/node-stubs.ts') },
  { find: /.*\/agent-server$/, replacement: resolve(root, 'host/node-stubs.ts') },
  { find: /.*\/repository-server$/, replacement: resolve(root, 'host/node-stubs.ts') },
];
function plugins(isTeam = false) { return [
  { name: 'preview-resolution', enforce: 'pre', async resolveId(source, importer) {
    if (aliases.some(a => typeof a.find === 'string' ? source === a.find : a.find.test(source))) return;
    if (isTeam && packages.includes(source)) return { id: '../shared/' + sharedPackages[source] + '.js', external: true };
    if (isTeam && importer && (source.startsWith('.') || source.startsWith('/'))) {
      let abs = resolve(dirname(importer), source);
      for (const path of [abs, abs + '.ts', abs + '.tsx', resolve(abs, 'index.ts')]) if (sharedIds.has(path)) return { id: '../shared/' + sharedIds.get(path), external: true };
    }
    if (/^(preact(?:\/|$)|@bufbuild\/|@connectrpc\/|@lgtm\/|@xterm\/|@dnd-kit\/)/.test(source)) {
      return resolveBrowser(source, importer);
    }
  }, async load(id) {
    if (id === resolve(ui, 'src/server/address.ts')) {
      const source = await readFile(id, 'utf8');
      const value = 'import.meta.env.VITE_LGTM_SERVER';
      if (source.split(value).length !== 2) throw new Error('Address stand-in: expected exactly one ' + value + ' in ' + id);
      return source.replace(value, 'globalThis.__sampleServerAddress');
    }
    if (id.endsWith('/studio/architecture-page.ts')) {
      let source = await readFile(id, 'utf8');
      const offline = resolve(ui, '../../server/internal/architecture/graph/offline');
      const data = { shell: await readFile(resolve(offline, 'page.html'), 'utf8'), style: await readFile(resolve(offline, 'viewer.css'), 'utf8'), script: await readFile(resolve(offline, 'viewer.js'), 'utf8') };
      source = source.replace(/import .* from 'node:.*';\n/g, '').replace(/const folder =[\s\S]*?const hash = .*?;\n/, 'const load = () => (' + JSON.stringify(data) + ");\nconst hash = () => \"'unsafe-inline'\";\n");
      return source;
    }
    if (id.endsWith('/css/tokens.css')) return (await readFile(id, 'utf8')).replaceAll('url(/fonts/', 'url(' + resolve(ui, 'assets/public/fonts') + '/');
  } }, preact({ devToolsEnabled: false })
]; }
function settings(output, input, isTeam) { return {
  configFile: false, root, base: './', publicDir: false, plugins: plugins(isTeam), resolve: { alias: aliases },
  build: { target: 'esnext', outDir: output, emptyOutDir: false, sourcemap: false, minify: true, cssCodeSplit: false,
    rollupOptions: { input, preserveEntrySignatures: 'strict', output: { entryFileNames: '[name].js', chunkFileNames: isTeam ? 'chunk-[name].js' : 'chunks/[name].js', assetFileNames: '[name][extname]', ...(isTeam ? {} : { codeSplitting: { groups: [ { name: 'helpers', priority: 30, test: /preload-helper/ }, { name: 'vendor', priority: 20, test: /node_modules|src\/contracts\// }, { name: 'website', test: /client\/ui\/src\/(?!main\.ts)/ } ] } }) } } },
}; }
// Validate every team's names before writing any output, including a team-only build.
const allTeams = (await readdir(resolve(root, 'pages'), { withFileTypes: true })).filter(e => e.isDirectory()).map(e => e.name).sort();
const teamPages = new Map();
const owners = new Map();
for (const name of allTeams) {
  const pages = (await walk(resolve(root, 'pages', name))).filter(p => !relative(resolve(root, 'pages', name), p).startsWith('static/') && /\.(ts|tsx)$/.test(p));
  const input = {};
  for (const path of pages) {
    const page = relative(resolve(root, 'pages', name), path).replace(/\.(ts|tsx)$/, '');
    if (page.includes('/') || page.startsWith('chunk-')) throw new Error('Pages must have flat names without the reserved chunk- prefix: ' + page);
    if (owners.has(page)) throw new Error('Duplicate page ' + page + ' in ' + owners.get(page) + ' and ' + name);
    owners.set(page, name);
    input[page] = path;
  }
  teamPages.set(name, input);
}
if (team && !teamPages.has(team)) throw new Error('Unknown team ' + team);
await mkdir(site, { recursive: true });
if (!team) {
  await rm(resolve(site, 'assets/shared'), { recursive: true, force: true });
  await build(settings(resolve(site, 'assets/shared'), entries, false));
  const chunks = resolve(site, 'assets/shared/chunks');
  const entry = resolve(chunks, 'website.js');
  const { website, messages } = extractMessages(await readFile(entry, 'utf8'), babel);
  await writeFile(resolve(chunks, 'website.messages.mjs'), messages);
  await writeFile(entry, website);
  // A single real main.ts entry preserves its static style imports before app styles.
  // The multi-entry module library is built independently, so its traversal order cannot change the cascade.
  const cssSettings = settings(resolve(site, 'assets/shared'), { styles: resolve(ui, 'src/main.ts') }, false);
  cssSettings.build.write = false;
  const result = await build(cssSettings);
  for (const output of (Array.isArray(result) ? result : [result])) for (const asset of output.output) {
    if (asset.type !== 'asset') continue;
    await writeFile(resolve(site, 'assets/shared', asset.fileName), asset.source);
  }
}
const sharedStyle = await readFile(resolve(site, 'assets/shared/style.css'), 'utf8');
if (sharedStyle.indexOf('.btn{') < 0 || sharedStyle.indexOf('.hc-sort{') < sharedStyle.indexOf('.btn{')) throw new Error('Shared CSS cascade: .btn must precede .hc-sort');
const teams = team ? [team] : allTeams;
for (const name of teams) {
  const input = teamPages.get(name);
  // Remove only obsolete HTML owned by this team, before checking its stale asset links.
  for (const file of await readdir(site)) {
    if (!file.endsWith('.html') || input[file.slice(0, -5)]) continue;
    if ((await readFile(resolve(site, file), 'utf8')).includes('./assets/' + name + '/')) await rm(resolve(site, file));
  }
  const staticSource = resolve(root, 'pages', name, 'static');
  const staticOutput = resolve(site, 'static', name);
  await rm(staticOutput, { recursive: true, force: true });
  if (existsSync(staticSource)) await cp(staticSource, staticOutput, { recursive: true, dereference: true });
  await rm(resolve(site, 'assets', name), { recursive: true, force: true });
  if (Object.keys(input).length) await build(settings(resolve(site, 'assets', name), input, true));
  const teamStyle = existsSync(resolve(site, 'assets', name, 'style.css')) ? `<link rel="stylesheet" href="./assets/${name}/style.css">` : '';
  for (const page of Object.keys(input)) {
    const pageSource = await readFile(input[page], 'utf8');
    const title = (pageSource.match(/^\/\/ Title: (.+)$/m)?.[1] ?? page.replaceAll('-', ' ')).replace(/[&<>"]/g, c => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;' })[c]);
    const dark = page.endsWith('-dusk');
    await writeFile(resolve(site, page + '.html'), `<!doctype html>\n<html lang="en" data-theme="${dark ? 'dark' : 'light'}" data-density="compact"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><title>${title}</title><script src="./assets/pages.js"></script><script>${preflight}var t=new URLSearchParams(location.search).get('theme');if(t==='dark'||t==='light')document.documentElement.dataset.theme=t;</script><link rel="stylesheet" href="./assets/shared/style.css">${teamStyle}</head><body><div id="app"></div><script type="module" src="./assets/${name}/${page}.js"></script></body></html>\n`);
  }
}
// Refresh this shared inventory on every build, including a later team's build.
const availablePages = (await readdir(site)).filter(file => file.endsWith('.html')).map(file => file.slice(0, -5)).sort();
// A module can still be awaiting a sample flow when the document loads.
// The same URL reuses the browser's module and waits for its evaluation.
const readiness = `document.addEventListener('DOMContentLoaded', async () => {
  const entries = document.querySelectorAll('script[type="module"][src]');
  const body = document.body;
  if (entries.length !== 1 || !entries[0].getAttribute('src').trim() || !body || body.hasAttribute('data-state-ready')) return;
  body.dataset.stateReady = 'false';
  try { await import(entries[0].src); } catch { return; }
  requestAnimationFrame(() => requestAnimationFrame(() => {
    if (body.dataset.stateReady === 'false') body.dataset.stateReady = 'true';
  }));
}, { once: true });
`;
await writeFile(resolve(site, 'assets/pages.js'), 'window.__samplePages=' + JSON.stringify(availablePages) + ';\n' + readiness);
// Parse JavaScript syntax so prose such as "from fmt" cannot become an import.
const dependencies = new Map();
for (const file of await walk(site)) {
  if (!file.endsWith('.js') && !file.endsWith('.mjs')) continue;
  const ast = babel.parseSync(await readFile(file, 'utf8'), { sourceType: 'module', configFile: false, babelrc: false });
  const imports = [];
  function visit(node) {
    if (!node || typeof node !== 'object') return;
    if (['ImportDeclaration', 'ExportNamedDeclaration', 'ExportAllDeclaration'].includes(node.type) && node.source) imports.push(node.source.value);
    if (node.type === 'CallExpression' && node.callee.type === 'Import' && node.arguments[0]?.type === 'StringLiteral') imports.push(node.arguments[0].value);
    if (node.type === 'CallExpression' && node.callee.type === 'Import' && node.arguments[0]?.type === 'TemplateLiteral' && !node.arguments[0].expressions.length) imports.push(node.arguments[0].quasis[0].value.cooked);
    if (node.type === 'ImportExpression' && node.source.type === 'StringLiteral') imports.push(node.source.value);
    for (const value of Object.values(node)) if (Array.isArray(value)) value.forEach(visit); else if (value && typeof value === 'object') visit(value);
  }
  visit(ast);
  dependencies.set(file, imports.map(specifier => resolve(dirname(file), specifier)));
  for (const specifier of imports) {
    if (!specifier.startsWith('.')) throw new Error(relative(site, file) + ': nonlocal import ' + specifier);
    const target = resolve(dirname(file), specifier);
    if (!target.startsWith(site + '/')) throw new Error(relative(site, file) + ': escaping import ' + specifier);
    try { await readFile(target); } catch { throw new Error(relative(site, file) + ': missing import ' + specifier); }
  }
}
console.log('Verified local imports in site/.');

for (const file of (await walk(site)).filter(file => file.endsWith('.html'))) {
  const html = await readFile(file, 'utf8');
  for (const match of html.matchAll(/(?:src|href)=["']([^"']+)["']/g)) {
    const value = match[1];
    if (value.startsWith('#') || /^(data:|blob:)/.test(value)) continue;
    if (/^(https?:|\/)/.test(value)) throw new Error(relative(site, file) + ': nonlocal asset ' + value);
    const target = resolve(dirname(file), value.split(/[?#]/)[0]);
    if (!target.startsWith(dirname(file) + '/')) throw new Error(relative(site, file) + ': asset outside own folder ' + value);
    await readFile(target);
  }
}
console.log('Verified HTML asset references, including static pages.');

for (const [file] of dependencies) {
  if (!file.endsWith('/shared-app-shell.js')) continue;
  const seen = new Set();
  function follow(path) { if (seen.has(path)) return; seen.add(path); for (const dep of dependencies.get(path) ?? []) follow(dep); }
  follow(file);
  console.log('Shell JavaScript dependency closure: ' + seen.size + ' files (including dynamic imports).');
}
