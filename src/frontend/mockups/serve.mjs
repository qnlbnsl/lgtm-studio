import { createServer } from 'node:http';
import { readFile, stat } from 'node:fs/promises';
import { resolve, extname, sep } from 'node:path';
import { fileURLToPath } from 'node:url';
const root = fileURLToPath(new URL('./site/', import.meta.url));
const args = process.argv.slice(2);
const port = Number(args[args.indexOf('--port') + 1]);
if (args.indexOf('--port') < 0 || !Number.isInteger(port) || port < 1 || port > 65535) throw new Error('Use --port <1..65535>');
const types = { '.html': 'text/html', '.js': 'text/javascript', '.mjs': 'text/javascript', '.css': 'text/css', '.json': 'application/json', '.woff2': 'font/woff2', '.svg': 'image/svg+xml', '.png': 'image/png' };
createServer(async (req, res) => {
  try {
    const url = new URL(req.url, 'http://preview.invalid');
    let pathname = decodeURIComponent(url.pathname);
    if (url.pathname === '/') {
      const pages = url.searchParams.getAll('page');
      if (pages.length === 0) pages.push('shared-app-shell');
      if (pages.length !== 1 || !/^[a-z0-9-]+$/.test(pages[0])) { res.writeHead(404).end(); return; }
      pathname = '/' + pages[0] + '.html';
    }
    const path = resolve(root, '.' + pathname);
    if (!path.startsWith(resolve(root) + sep) || !(await stat(path)).isFile()) { res.writeHead(404).end(); return; }
    res.writeHead(200, { 'Content-Type': types[extname(path)] || 'application/octet-stream', 'Access-Control-Allow-Origin': '*', 'Cache-Control': 'no-store' });
    res.end(await readFile(path));
  } catch { res.writeHead(404).end(); }
}).listen(port, '127.0.0.1', () => console.log('Preview listening on loopback port ' + port));
