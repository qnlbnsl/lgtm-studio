// Runs outside the checkout. The only page requests go through the existing
// managed preview exchange. Page scripts contain data, never executable code.
import { createRequire } from 'node:module';
import { accessSync, constants, readFileSync } from 'node:fs';
import { createInterface } from 'node:readline';
import { boxesOf } from './lib/regions.mjs';
import { decode, encode } from './lib/png.mjs';

// The runner ends a capture that takes too long. Playwright kills its browser and removes the
// profile when this process exits.
process.on('SIGTERM', () => process.exit(1));

const lines = createInterface({ input: process.stdin })[Symbol.asyncIterator]();
const read = async () => JSON.parse((await lines.next()).value);
const send = value => process.stdout.write(JSON.stringify(value) + '\n');
const origin = 'https://studio.invalid';
const base64 = buf => buf.toString('base64');

function executable(path) {
  try { accessSync(path, constants.X_OK); return true; } catch { return false; }
}

// Never run preview code without Chromium's sandbox. On Linux a system
// browser may have an AppArmor profile that the downloaded binary lacks.
async function launch() {
  let chromium;
  try {
    chromium = createRequire(import.meta.url)('@playwright/test').chromium;
  } catch {
    send({ runtime:'package' });
    return;
  }
  const bundled = chromium.executablePath();
  if (!executable(bundled)) {
    send({ runtime:'browser' });
    return;
  }
  const paths = [bundled];
  if (process.platform === 'linux') {
    const system = ['/opt/google/chrome/chrome','/usr/bin/chromium','/usr/bin/chromium-browser','/snap/bin/chromium'].find(executable);
    if (system) paths.push(system);
  }
  let problem;
  for (const executablePath of paths) {
    try {
      return await chromium.launch({ executablePath, chromiumSandbox:true, args:['--host-resolver-rules=MAP * ~NOTFOUND'] });
    } catch (err) {
      // Browser logs may contain local paths. Send only a known category.
      const message = String(err);
      const library = message.match(/error while loading shared libraries: ([a-zA-Z0-9_.+-]+):/);
      if (library) problem = { runtime:'libraries', library:library[1] };
      else if (/sandbox|namespace|zygote/i.test(message)) problem = { runtime:'sandbox' };
      else if (/missing dependencies|shared libraries/i.test(message)) problem = { runtime:'libraries' };
      else problem = { runtime:'launch' };
      if (problem.runtime !== 'sandbox') break;
    }
  }
  send(problem);
}

async function capture(script) {
  const browser = await launch();
  if (!browser) return;
  try {
    const context = await browser.newContext({
      viewport: { width: 1280, height: 800 }, deviceScaleFactor: 1,
      serviceWorkers: 'block', acceptDownloads: false, timezoneId: 'UTC', locale: 'en-US',
    });
    const fonts = new Map();
    let pending = Promise.resolve();
    await context.routeWebSocket(/.*/, ws => ws.close());
    await context.route('**/*', async (route, req) => {
      const url = new URL(req.url());
      if (url.origin !== origin || !['GET', 'HEAD'].includes(req.method())) return route.abort();
      // Serialize the pipe, but let the browser schedule its own requests.
      const exchange = pending.then(async () => {
        send({ method: req.method(), target: url.pathname + url.search, headers: req.headers() });
        return read();
      });
      pending = exchange.then(() => {});
      const response = await exchange;
      if (!response.status) return route.abort();
      const body = Buffer.from(response.body || '', 'base64');
      if (req.resourceType() === 'font' && response.status === 200) fonts.set(url.href, response.body);
      await route.fulfill({ ...response, body });
    });
    const page = await context.newPage();
    page.setDefaultTimeout(5000);
    await page.clock.setFixedTime(new Date('2026-12-01T09:00:00Z'));
    await context.addInitScript(() => {
      let seed = 42;
      Math.random = () => ((seed = Math.imul(seed, 1664525) + 1013904223 >>> 0) / 4294967296);
    });
    await context.addInitScript({ content: readFileSync(new URL('./lib/capture.js', import.meta.url), 'utf8') });
    const url = new URL(script.route, origin);
    if (url.origin !== origin || !(await page.goto(url.href))?.ok()) throw Error('preview');
    for (const selector of script.clicks || []) await page.locator(selector).click();
    if (script.hover) await page.locator(script.hover).hover();
    if (script.focus) await page.locator(script.focus).focus();
    // Exclude the browser's incidental focus outline after scripted clicks.
    // Explicit Focused variants retain their focus styling.
    if (!script.focus) await page.addStyleTag({content: ':focus:not(:focus-visible){outline:none!important}'});
    const root = page.locator(script.selector || 'body');
    await root.waitFor({ state: 'visible' });
    await page.evaluate(async () => {
      window.uiCapture.freeze();
      await Promise.all([...document.images].map(img => img.decode().catch(() => {})));
      await document.fonts.ready;
    });
    for (const item of script.instances || []) {
      const matches = page.locator(item.selector);
      await matches.first().waitFor({ state: 'visible' });
      await matches.evaluateAll((els, item) => {
        const text = Object.fromEntries((item.overrides || []).map(t => [t.property, t.value ?? '']));
        els.forEach((el,index) => window.uiCapture.markInstance(el, item.key, {}, text, item.selector + ' >> nth=' + index));
      }, item);
    }
    // Record behaviour separately from the bitmap. Ignore changing copy
    // and layout when comparing a reached state with its destination.
    const state = await root.evaluate(el => {
      const controls = [el,...el.querySelectorAll('button,input,select,textarea,a,[role],[aria-expanded],[aria-selected],dialog')];
      return controls.filter(n => n.getClientRects().length).map(n => [
        n.tagName,n.id,n.getAttribute('role'),n.getAttribute('aria-expanded'),n.getAttribute('aria-selected'),
        n.getAttribute('aria-checked'),n.checked,n.disabled,n===document.activeElement && !!n.matches(':focus-visible'),
      ]);
    });
    const screen = !script.selector;
    // A click may have scrolled the window. Coordinates in the node tree
    // and in the full document screenshot must have the same origin.
    if (screen && await page.evaluate(() => {
      window.scrollTo(0, 0);
      const w = Math.max(innerWidth, document.documentElement.scrollWidth);
      const h = Math.max(innerHeight, document.documentElement.scrollHeight);
      return w > 4096 || h > 16384 || w * h > 4096 * 2048;
    })) return { tooLarge:true };
    const shot = screen ? await page.screenshot({ fullPage: true }) : await root.screenshot();
    const spec = await root.evaluate((el, script) => {
      const lib = window.uiCapture;
      if (!script.selector) return lib.node(el, { viewport: true });
      const props = Object.fromEntries((script.defaults || []).map((t, i) => [t.property, i]));
      return lib.component(el, 'master', {}, props).spec;
    }, script);
    async function raster(n) {
      if (n.raster) {
        if (!/^uic\d+$/.test(n.raster)) throw Error('raster');
        const el = page.locator('[data-uic="' + n.raster + '"]');
        const style = await page.addStyleTag({ content:
          '[data-uic="' + n.raster + '"] > * { visibility:hidden!important } ' +
          '[data-uic="' + n.raster + '"]:not([data-uic-icon]) { color:transparent!important }' });
        try { n.image = base64(await el.screenshot()); } finally { await style.evaluate(s => s.remove()); }
      }
      for (const child of n.children || []) await raster(child);
    }
    await raster(spec);
    const faces = await page.evaluate(() => {
      const found = [];
      function collect(sheet) {
        let rules;
        try { rules = sheet.cssRules; } catch { return; }
        for (const rule of rules) {
          if (rule instanceof CSSFontFaceRule) {
            const css = rule.style;
            for (const [, path] of css.getPropertyValue('src').matchAll(/url\(["']?([^"')]+)["']?\)/g)) {
              found.push({ url: new URL(path, sheet.href || document.baseURI).href,
                family: css.fontFamily.replace(/["']/g, ''), weight: css.fontWeight || '400',
                style: css.fontStyle || 'normal', range: css.unicodeRange });
            }
          } else if (rule.styleSheet) collect(rule.styleSheet);
        }
      }
      for (const sheet of document.styleSheets) collect(sheet);
      return found;
    });
    const loaded = faces.filter(face => fonts.has(face.url)).map(({ url, ...face }) => ({ ...face, data: fonts.get(url) }));
    const final = new URL(page.url());
    if (final.origin !== origin) throw Error('navigation');
    return { spec, state, browser: base64(shot), fonts: loaded, script, landed: final.href.slice(origin.length) };
  } finally { await browser.close(); }
}

// Scoring and hashing use full resolution. The server reduces large crops
// only for the review response.
function crop(image, r, step) {
  const w = Math.ceil(r.w / step), h = Math.ceil(r.h / step);
  const data = Buffer.alloc(w * h * 4, 255);
  for (let y = 0; y < h; y++) for (let x = 0; x < w; x++) {
    const sx = r.x + x * step, sy = r.y + y * step;
    if (sx >= image.w || sy >= image.h) continue;
    const p = (sy * image.w + sx) * 4;
    image.data.copy(data, (y * w + x) * 4, p, p + 4);
  }
  return { w, h, data };
}

async function compare({ browser, design, spec, kind }) {
  const { clusterRegions, compareAll } = await import('./lib/compare-all.mjs');
  const a = decode(Buffer.from(browser, 'base64')), b = decode(Buffer.from(design, 'base64'));
  // Fractional bounds round to adjacent integers. A larger size change
  // remains visible in the padded image and the separate placement check.
  const extent = (x, y) => Math.abs(x - y) <= 1 ? Math.min(x, y) : Math.max(x, y);
  const bounds = { x: 0, y: 0, w: extent(a.w, b.w), h: extent(a.h, b.h) };
  const A = crop(a, bounds, 1), B = crop(b, bounds, 1);
  const regions = clusterRegions(compareAll(A, B, { kind }), boxesOf(spec));
  return regions.map(r => {
    const pair = [A, B].map(img => encode(crop(img, r, 1)));
    return { ...r, browser: base64(pair[0]), design: base64(pair[1]) };
  });
}

try {
  const job = await read();
  if (job.probe) {
    const browser = await launch();
    if (browser) {
      await browser.close();
      send({ result:true });
    }
  } else {
    const result = job.compare ? await compare(job.compare) : await capture(job.capture);
    if (result?.tooLarge) send({ tooLarge:true });
    else if (result) send({ result });
  }
} catch {
  send({ failure: true });
} finally {
  process.stdin.destroy();
}
