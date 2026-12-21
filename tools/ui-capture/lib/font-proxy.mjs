// Preload for the design tool's command line (bun --preload): serves the product's own font files in place of the web font provider.
// The tool asks the provider for a family's style sheet and then for the font file; both requests are answered from /work/fonts/manifest.json:
// [{ "family": "Inter", "weight": "100 900", "style": "normal", "file": "inter.woff2" }]. Every other request goes to the network as before.
import { readFileSync, existsSync, appendFileSync } from 'node:fs';
const dir = '/work/fonts', manifestFile = dir + '/manifest.json';
if (existsSync(manifestFile)) {
  const manifest = JSON.parse(readFileSync(manifestFile, 'utf8'));
  const real = globalThis.fetch;
  const log = (m) => { try { appendFileSync('/work/font-proxy.log', m + '\n'); } catch { /* ignore */ } };
  globalThis.fetch = async (input, init) => {
    const url = typeof input === 'string' ? input : input instanceof URL ? input.href : input.url;
    if (/^https:\/\/fonts\.googleapis\.com\/css2/.test(url)) {
      const fam = decodeURIComponent((/family=([^:&]+)/.exec(url) || [])[1] || '').replace(/\+/g, ' ');
      const mine = manifest.filter((m) => m.family === fam);
      log('css ' + fam + ' -> ' + (mine.length ? 'local' : 'network'));
      if (mine.length) {
        const css = mine.map((m) => `/* latin */\n@font-face {\n  font-family: '${m.family}';\n  font-style: ${m.style || 'normal'};\n  font-weight: ${m.weight};\n  font-display: swap;\n  src: url(https://fonts.gstatic.com/uic/${m.file}) format('${m.file.endsWith('.woff2') ? 'woff2' : 'truetype'}');\n  unicode-range: U+0000-FFFF;\n}`).join('\n');
        return new Response(css, { status: 200, headers: { 'content-type': 'text/css' } });
      }
    }
    const m = /^https:\/\/fonts\.gstatic\.com\/uic\/(.+)$/.exec(url);
    if (m) { log('file ' + m[1]); return new Response(readFileSync(dir + '/' + m[1]), { status: 200, headers: { 'content-type': 'font/woff2' } }); }
    return real(input, init);
  };
}
