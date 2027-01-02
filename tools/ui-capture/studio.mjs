// Runs outside the checkout. The only page requests go through the existing
// managed preview exchange. Page scripts contain data, never executable code.
import { createHash } from 'node:crypto';
import { createRequire, SourceMap } from 'node:module';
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

// The style gives the counter expression. Chromium's layout holds the text it actually painted.
async function readCounters(page, root) {
  const before = await root.evaluate(el => window.uiCapture.markCounters(el));
  if (before === null) return;
  const session = await page.context().newCDPSession(page);
  try {
    const { documents: [{ nodes, layout }], strings } = await session.send('DOMSnapshot.captureSnapshot', { computedStyles: [] });
    const key = strings.indexOf('data-uic-counter'), labels = Object.create(null);
    for (const [i, node] of layout.nodeIndex.entries()) {
      const name = strings[nodes.nodeName[node]], text = strings[layout.text[i]];
      if (!text || name !== '::before' && name !== '::after') continue;
      const attrs = nodes.attributes[nodes.parentIndex[node]], index = attrs.findIndex((v, j) => j % 2 === 0 && v === key);
      if (index < 0) continue;
      const label = labels[strings[attrs[index + 1]]] ??= {}, side = name.slice(2);
      (label[side] ??= []).push(text);
    }
    await page.evaluate(labels => {
      for (const el of document.querySelectorAll('[data-uic-counter]')) window.uiCapture.counters.set(el, labels[el.dataset.uicCounter]);
    }, labels);
  } finally {
    await session.detach();
    await page.evaluate(n => window.uiCapture.restore(n), before);
  }
}

// The picture of one element: its box, with the room that its own shadow and outline need. A second
// picture without the element is what shows through and around it, so the comparison can put
// the drawing on the same background instead of guessing a colour.
async function element(page, root) {
  await root.scrollIntoViewIfNeeded();
  const area = await root.evaluate(el => {
    // The capture is of the document, so the window may have scrolled by a fraction.
    const r = el.getBoundingClientRect(), ink = window.uiCapture.ink(el);
    const box = { x: r.left + scrollX, y: r.top + scrollY, w: r.width, h: r.height };
    const near = Math.max(0, Math.floor(ink.left + scrollX + 0.001)), top = Math.max(0, Math.floor(ink.top + scrollY + 0.001));
    const far = Math.min(Math.max(innerWidth, document.documentElement.scrollWidth), Math.ceil(ink.right + scrollX - 0.001));
    const end = Math.min(Math.max(innerHeight, document.documentElement.scrollHeight), Math.ceil(ink.bottom + scrollY - 0.001));
    return { x: near, y: top, w: Math.max(1, far - near), h: Math.max(1, end - top), box };
  });
  if (tooLarge(area.w, area.h)) return null;
  const clip = { x: area.x, y: area.y, width: area.w, height: area.h };
  // What stands beside the element can lie under its shadow, or over it.
  const beside = await root.evaluateHandle(el => {
    const undo = [];
    for (let n = el; n.parentElement; n = n.parentElement) {
      for (const other of n.parentElement.children) if (other !== n && other.style) {
        const prior = other.getAttribute('style');
        undo.push(() => prior === null ? other.removeAttribute('style') : other.setAttribute('style', prior));
        other.style.setProperty('opacity', '0', 'important');
      }
    }
    return () => undo.forEach(back => back());
  });
  let shot, backdrop, own;
  try {
    shot = await page.screenshot({ clip, fullPage: true });
    own = await alone(page, root, '', () => page.screenshot({ clip, fullPage: true, omitBackground: true }));
    const hide = await root.evaluateHandle(el => {
      const prior = el.getAttribute('style');
      el.style.setProperty('opacity', '0', 'important');
      return () => prior === null ? el.removeAttribute('style') : el.setAttribute('style', prior);
    });
    try { backdrop = await page.screenshot({ clip, fullPage: true }); } finally { await hide.evaluate(show => show()); }
  } finally { await beside.evaluate(show => show()); }
  // The page behind an opaque part of the element was never shown, and may hold what nobody should see.
  // Its pixels become the opposite of the element's own, so that a missing part shows.
  const seen = decode(shot), cover = decode(own), under = decode(backdrop);
  for (let o = 0; o < under.data.length; o += 4) if (cover.data[o + 3] === 255) {
    under.data.fill(seen.data[o] + seen.data[o + 1] + seen.data[o + 2] < 384 ? 255 : 0, o, o + 3);
  }
  const round = n => Math.round(n * 10000) / 10000;
  return { shot, picture: { x: round(area.box.x - area.x), y: round(area.box.y - area.y), w: area.w, h: area.h, backdrop: base64(encode(under)) } };
}

// The server refuses a larger picture.
const tooLarge = (w, h) => w > 4096 || h > 16384 || w * h > 4096 * 2048;

// Runs `work` while only one element is visible, on nothing. `css` is for the element itself.
async function alone(page, element, css, work) {
  await element.evaluate(el => el.setAttribute('data-uic-alone', ''));
  const me = '[data-uic-alone]', rest = `*:not(${me}, ${me} *)`;
  const style = await page.addStyleTag({ content:
    `${rest},${rest}::before,${rest}::after,*::backdrop{visibility:hidden!important}` +
    `html:not(${me}),body:not(${me}),*::backdrop{background:transparent!important}${me}{visibility:visible!important}${css.replaceAll('&', me)}` });
  try { return await work(); } finally {
    await style.evaluate(s => s.remove());
    await element.evaluate(el => el.removeAttribute('data-uic-alone'));
  }
}

// The fonts of the characters that the page's own first font does not have. The browser takes them from another
// font of the page or from a font of the machine, and the drawing needs that font as well. The answer has a
// font entry for each, with only the outlines of those characters when the font is the machine's. The characters
// whose font cannot go into a drawing become pictures. When the page did not load the first font at all, the entry
// for the font that the browser took instead has `base`, and the drawing uses it like a font of the page.
async function missingFonts(browser, page, loaded) {
  const looks = await page.evaluate(() => window.uiCapture.letters());
  if (!looks.length) return { entries: [], pictures: [] };
  const session = await page.context().newCDPSession(page);
  const own = name => loaded.some(f => f.family.toLowerCase() === name.toLowerCase());
  // The browser leans upright letters when a font has no italic ones, and the drawing does the same.
  const slanted = name => loaded.some(f => f.family.toLowerCase() === name.toLowerCase() && /^(italic|oblique)/.test(f.style));
  // The fonts that the browser uses for each of the texts.
  const ask = async texts => {
    const before = await page.evaluate(() => window.uiCapture.changes());
    await page.evaluate(texts => window.uiCapture.probe(texts), texts);
    try {
      const { root } = await session.send('DOM.getDocument', { depth: 0 });
      const { nodeIds } = await session.send('DOM.querySelectorAll', { nodeId: root.nodeId, selector: '[data-uic-probe]' });
      const used = [];
      for (let i = 0; i < nodeIds.length; i += 64) used.push(...await Promise.all(nodeIds.slice(i, i + 64).map(async nodeId => (await session.send('CSS.getPlatformFontsForNode', { nodeId })).fonts)));
      return used;
    } finally { await page.evaluate(n => window.uiCapture.restore(n), before); }
  };
  try {
    await session.send('DOM.enable');
    await session.send('CSS.enable');
    // Most styles have one font for everything, which one question tells.
    const whole = await ask(looks.map(look => ({ ...look, text: look.text.join(' ') })));
    const mixed = looks.filter((look, i) => own(look.families[0]) ? whole[i].some(f => !f.isCustomFont) || own(look.families[1] ?? '') || look.families.slice(2).some(own) : whole[i].length > 1);
    const each = mixed.flatMap(look => look.text.map(text => ({ ...look, look, text })));
    const used = await ask([...each, ...mixed.map(look => ({ ...look, text: 'x' }))]);
    const entries = new Map(), pictures = await page.evaluate(() => window.uiCapture.unknown()), wanted = new Map(), other = [];
    const shaped = /[\p{M}\p{Emoji_Presentation}\ufe0f\p{Script=Arabic}\p{Script=Syriac}\p{Script=Mongolian}\p{Script=Devanagari}\p{Script=Bengali}\p{Script=Gurmukhi}\p{Script=Gujarati}\p{Script=Oriya}\p{Script=Tamil}\p{Script=Telugu}\p{Script=Kannada}\p{Script=Malayalam}\p{Script=Sinhala}\p{Script=Khmer}\p{Script=Myanmar}\p{Script=Tibetan}]/u;
    const base = (look, font, text) => {
      // The tool has one font for each hundred of the weight.
      const weight = Math.round(look.weight / 100) * 100, key = [look.font, weight, look.italic].join('|');
      if (!wanted.has(key)) wanted.set(key, { look: { ...look, weight }, name: font.familyName, font: font.postScriptName, bold: look.weight >= 600, italic: look.italic, text: '', keys: new Map(), whole: true });
      const want = wanted.get(key);
      // Two styles can name the same missing font and get different ones. The first has the name.
      if (want.font === font.postScriptName) for (const c of text) if (!want.text.includes(c) && [...c].length === 1 && !shaped.test(c)) want.text += c;
    };
    looks.forEach((look, i) => { if (!own(look.families[0]) && whole[i].length === 1 && !whole[i][0].isCustomFont) base(look, whole[i][0], look.text); });
    each.forEach((one, i) => {
      const { look, text } = one, fonts = used[i], [font] = fonts, web = own(look.families[0]);
      if (!font) { pictures.push([look.key, [text]]); return; }
      if (fonts.length === 1 && font.isCustomFont) { if (look.families.slice(1).some(own)) other.push(one); return; }
      if (!web && fonts.length === 1 && font.postScriptName === used[each.length + mixed.indexOf(look)][0]?.postScriptName) { base(look, font, [text]); return; }
      if (fonts.length > 1 || [...text].length > 1 || shaped.test(text)) { pictures.push([look.key, [text]]); return; }
      const key = [look.font, look.weight, look.italic, font.postScriptName].join('|');
      if (!wanted.has(key)) wanted.set(key, { look, name: font.familyName, font: font.postScriptName, bold: look.weight >= 600, italic: look.italic && slanted(look.font), text: '', keys: new Map() });
      const want = wanted.get(key);
      if (!want.text.includes(text)) want.text += text;
      want.keys.set(look.key, [...want.keys.get(look.key) ?? [], text]);
    });
    // Another font of the page: the first in the list of the style that has the character.
    const tries = other.flatMap(one => one.look.families.filter(own).map(family => ({ ...one, family })));
    const found = new Set();
    (tries.length ? await ask(tries) : []).forEach(([font], i) => {
      const { look, text, family } = tries[i], key = look.key + '|' + text;
      if (!font?.isCustomFont || found.has(key)) return;
      found.add(key);
      if (family !== look.families[0]) entries.set([look.font, look.weight, look.italic, family].join('|'), { family: look.font, weight: String(look.weight), style: look.italic ? 'italic' : 'normal', from: family });
    });
    const list = [...wanted.values()], files = list.length ? await machineFonts(browser, list.map(({ font, text, bold, italic, whole }) => ({ font, text, bold, italic, whole }))) : [];
    let room = 2 << 20;
    const common = await page.evaluate(() => window.uiCapture.COMMON);
    list.forEach(({ look, name, text, keys, whole }, i) => {
      if (files[i] && (room -= files[i].length) > 0) entries.set('file' + i, { family: look.font, weight: String(look.weight), style: look.italic ? 'italic' : 'normal', from: name, characters: whole ? [...new Set(common + text)].sort().join('') : text, data: files[i], ...(whole && { base: true }) });
      else pictures.push(...keys);
    });
    return { entries: [...entries.values()], pictures };
  } finally { await session.detach().catch(() => {}); }
}

// Reads the font files on an empty page of its own, so the product never gets the right to see them.
async function machineFonts(browser, wanted) {
  let context;
  try {
    context = await browser.newContext({ serviceWorkers: 'block' });
    await context.route('**/*', route => route.fulfill({ status: 200, contentType: 'text/html', body: '' }));
    await context.grantPermissions(['local-fonts'], { origin });
    const page = await context.newPage();
    await page.goto(origin);
    await page.evaluate(readFileSync(new URL('./lib/capture.js', import.meta.url), 'utf8'));
    const session = await context.newCDPSession(page);
    const { result, exceptionDetails } = await session.send('Runtime.evaluate', { userGesture: true, awaitPromise: true, returnByValue: true, expression: `window.uiCapture.outlines(${JSON.stringify(wanted)})` });
    return exceptionDetails ? [] : result.value;
  } catch { return []; } finally { await context?.close().catch(() => {}); }
}

// The boxes that the page shows larger or smaller. Their edges stay between two pixels, and the renderer needs to know it.
function scaledBoxes(spec, { x = 0, y = 0 }) {
  const all = [];
  (function visit(n, x, y, placed) {
    x += n.x; y += n.y;
    // Then follow where the scaled part starts and how large it is shown along each axis, and how far its colour starts inside each side.
    const part = n.scaled && (n.scaled.length > 3 ? [x - n.scaled[2], y - n.scaled[3], n.scaled[4], n.scaled[5], ...(n.under ?? [])] : []);
    // The editor scales the entire instance. Keep its exact scale to recover the original font size.
    if (n.t === 'instance') placed = part;
    if (placed || part) {
      const box = [x, y, n.w, n.h, ...(placed || part)];
      all.push(placed ? box : box.map(v => Math.round(v * 1e4) / 1e4));
    }
    delete n.scaled; delete n.under;
    for (const child of n.children || (placed && n.boxes) || []) {
      if (!placed || child.t === 'frame') visit(child, x, y, placed);
    }
  })(spec, x, y);
  return all;
}

// The part of what the element shows that only a picture supplies. A layer over a picture counts as drawn.
function pictures(spec, { x = 0, y = 0, w, h }) {
  const seen = new Int32Array(w * h), names = [];
  const fill = (l, t, r, b, value, image) => {
    const left = Math.round(l), top = Math.round(t);
    for (let v = Math.max(0, top); v < Math.min(h, Math.round(b)); v++) for (let u = Math.max(0, left); u < Math.min(w, Math.round(r)); u++) {
      if (!image || image.data[(Math.min(image.h - 1, v - top) * image.w + Math.min(image.w - 1, u - left)) * 4 + 3]) seen[v * w + u] = value;
    }
  };
  (function visit(n, x, y) {
    x += n.x; y += n.y;
    const right = x + n.w, bottom = y + n.h;
    if (n.substitute) { names.push(n.name); fill(x, y, right, bottom, names.length + 1, decode(Buffer.from(n.image, 'base64'))); }
    else if (n.t !== 'frame' && !n.edges || n.bg || n.filled || n.image) fill(x, y, right, bottom, 1);
    else if (n.edges || n.border) {
      const { t, r, b, l } = n.edges ?? n.border.w;
      fill(x, y, right, y + t, 1); fill(x, bottom - b, right, bottom, 1); fill(x, y, x + l, bottom, 1); fill(right - r, y, right, bottom, 1);
    }
    for (const child of n.children || []) visit(child, x, y);
    // The parts of a placed component have only measures, and a picture of the page where the component has one.
    for (const box of n.boxes || []) part(box, x, y);
  })({ ...spec, x, y }, 0, 0);
  function part(box, x, y) {
    x += box.x; y += box.y;
    if (box.copied) { names.push(box.copied); fill(x, y, x + box.w, y + box.h, names.length + 1, decode(Buffer.from(box.own, 'base64'))); }
    else if (box.t !== 'frame' || box.filled) fill(x, y, x + box.w, y + box.h, 1);
    for (const child of box.children || []) part(child, x, y);
  }
  const counts = new Array(names.length + 2).fill(0);
  for (const v of seen) counts[v]++;
  const all = seen.length - counts[0];
  return names.map((name, i) => ({ name: name.slice(0, 60), share: all ? Math.round(1000 * counts[i + 2] / all) / 1000 : 0 }));
}

// Only already loaded application scripts and Next's relative server chunk
// namespace qualify. Never follow sourceMappingURL, source URLs or redirects.
async function mapReactFrames(root, checkout, scriptsSeen, request) {
  const frames = await root.evaluate((el, co) => window.uiCapture.reactChunks(el, co), checkout);
  if (!Array.isArray(frames) || frames.length > 512) return;
  const groups = new Map();
  for (const point of frames) {
    if (!Array.isArray(point) || point.length !== 4) continue;
    const [file, line, column, name] = point;
    if (typeof file !== 'string' || file.length > 400 || typeof name !== 'string' || !/^[a-zA-Z_$][\w$]{0,255}$/.test(name) ||
        ![line,column].every(n => Number.isSafeInteger(n) && n > 0 && n <= 1e7)) continue;
    let target;
    if (/^\/_next\/static\/chunks\/(?:[\w@()[\]~-]+\/)*[\w@()[\]~-][\w.@()[\]~-]*\.js$/.test(file) && scriptsSeen.has(file)) {
      target = file + '.map';
    } else if (/^\.next\/(?:dev\/)?server\/chunks\/ssr\/[\w[\]~-][\w.[\]~-]*\.js$/.test(file)) {
      target = '/__nextjs_source-map?filename=' + encodeURIComponent(file);
    } else continue;
    if (!groups.has(target)) groups.set(target, []);
    groups.get(target).push(point);
  }
  const mapped = {};
  let budget = 12 * 1024 * 1024;
  for (const [target, points] of [...groups].slice(0, 12)) {
    const reply = await request({ method: 'GET', target, headers: { accept: 'application/json' } });
    if (reply.status !== 200 || !reply.body) continue;
    budget -= reply.body.length;
    if (budget < 0) break;
    if (reply.body.length > 4 * 1024 * 1024) continue;
    try {
      const data = JSON.parse(Buffer.from(reply.body, 'base64').toString('utf8'));
      const sections = data.sections || [{map:data}];
      if (data.version !== 3 || !Array.isArray(sections) || sections.length > 4096 ||
          !sections.every(({map}) => map?.version === 3 && !map.sections && !map.sourceRoot &&
            Array.isArray(map.sources) && Array.isArray(map.names) && typeof map.mappings === 'string' &&
            map.mappings.length < 512000 && /^[A-Za-z0-9+/;,]*$/.test(map.mappings))) continue;
      const map = new SourceMap(data);
      for (const point of points) {
        const [, line, column, name] = point;
        const entry = map.findEntry(line - 1, column - 1);
        if (entry.generatedLine !== line - 1 || !entry.originalSource?.startsWith('file:///')) continue;
        const url = new URL(entry.originalSource);
        if (url.host) continue;
        const source = decodeURIComponent(url.pathname).replace(/^\/(?=[a-z]:\/)/i, '');
        const prefix = source.slice(0, checkout.length);
        if (!prefix.endsWith('/') || createHash('sha256').update(prefix).digest('hex') !== checkout.digest) continue;
        const path = source.slice(prefix.length);
        if (path.length + name.length + 1 > 256 || !/^(?:[\w$@()\[\]-][\w.$@()\[\]-]*\/)*[\w$-][\w.$-]*$/.test(path)) continue;
        mapped[JSON.stringify(point)] = 'component:' + createHash('sha256').update('component:source:' + path + '#' + name).digest('hex');
      }
    } catch { /* An invalid or unavailable map provides no evidence. */ }
  }
  checkout.mapped = mapped;
}

async function capture(script, linkClick, resolve, checkout) {
  const browser = await launch();
  if (!browser) return;
  let page;
  try {
    const context = await browser.newContext({
      viewport: { width: 1280, height: 800 }, deviceScaleFactor: 1,
      serviceWorkers: 'block', acceptDownloads: false, timezoneId: 'UTC', locale: 'en-US',
    });
    const fonts = new Map();
    const denied = new WeakMap();
    const scriptsSeen = new Set();
    let pending = Promise.resolve();
    const request = packet => {
      const exchange = pending.then(() => { send(packet); return read(); });
      pending = exchange.then(() => {});
      return exchange;
    };
    // Next sends the React owner metadata for the initial HTML over
    // its dev channel. Never forward client messages or general HMR events.
    let debugID = '', debugRequested = false;
    await context.routeWebSocket(/.*/, async ws => {
      if (debugRequested || !debugID || ws.url() !== 'wss://studio.invalid/_next/webpack-hmr?id=' + debugID) return ws.close();
      const id = debugID;
      debugRequested = true;
      ws.onMessage(() => {});
      const reply = await request({ nextDebug: id });
      if (!Array.isArray(reply.debugChunks)) return ws.close();
      for (const chunk of reply.debugChunks) ws.send(Buffer.from(chunk, 'base64'));
    });
    await context.route('**/*', async (route, req) => {
      const url = new URL(req.url());
      if (url.origin !== origin || !['GET', 'HEAD'].includes(req.method())) {
        if (url.origin !== origin && req.resourceType() === 'document') {
          // A navigation can be denied before Chromium has attached a frame.
          try { denied.set(req.frame(), url.origin); } catch {}
        }
        return route.abort();
      }
      // Serialize the pipe, but let the browser schedule its own requests.
      const response = await request({ method: req.method(), target: url.pathname + url.search, headers: req.headers() });
      if (response.status === 200 && req.resourceType() === 'script' && scriptsSeen.size < 4096) {
        try { scriptsSeen.add(decodeURIComponent(url.pathname)); } catch {}
      }
      if (!response.status) return route.abort();
      const body = Buffer.from(response.body || '', 'base64');
      if (response.status === 200 && req.isNavigationRequest() && !debugRequested && req.frame() === page.mainFrame()) {
        const bootstrap = /self\.__next_r="([\w-]{21}|[a-f0-9]{40}|[a-f0-9-]{36})"/.exec(body.subarray(0, 512 * 1024).toString());
        debugID = bootstrap?.[1] || '';
      }
      if (req.resourceType() === 'font' && response.status === 200) fonts.set(url.href, response.body);
      await route.fulfill({ ...response, body });
    });
    page = await context.newPage();
    // A preview's own policy may stop the navigation before routing. Only
    // accept Chromium's diagnostic for that origin, never a page console call.
    const policyBlocks = new Set();
    page.on('console', msg => {
      if (msg.type() !== 'error' || msg.args().length) return;
      const match = /^Framing '(https?:\/\/[^/']+)\/?' violates the following Content Security Policy directive/.exec(msg.text());
      if (match) policyBlocks.add(match[1]);
    });
    const refused = new Set();
    page.on('response', response => {
      if (response.request().isNavigationRequest()) try { refused[response.status() >= 400 ? 'add' : 'delete'](response.frame()); } catch {}
    });
    page.setDefaultTimeout(5000);
    await page.clock.setFixedTime(new Date('2026-12-01T09:00:00Z'));
    await context.addInitScript(() => {
      let seed = 42;
      Math.random = () => ((seed = Math.imul(seed, 1664525) + 1013904223 >>> 0) / 4294967296);
    });
    await context.addInitScript({ content: readFileSync(new URL('./lib/capture.js', import.meta.url), 'utf8') });
    const url = new URL(script.route, origin);
    if (url.origin !== origin || !(await page.goto(url.href))?.ok()) throw Error('preview');
    // The initial Next document has markup before React has attached owners.
    if ([...scriptsSeen].some(path => path.startsWith('/_next/static/chunks/'))) {
      await page.waitForFunction(() => {
        const el = document.querySelector('button,input,select,textarea') || document.querySelector('section,a,main');
        return el && Object.keys(el).some(key => key.startsWith('__reactFiber$'));
      }, undefined, {timeout:4000, polling:50}).catch(() => {});
    }
    for (const selector of script.clicks || []) await page.locator(selector).click();
    if (script.hover) await page.locator(script.hover).hover();
    if (script.focus) await page.locator(script.focus).focus();
    const root = page.locator(script.selector || 'body');
    await root.waitFor({ state: 'visible' });
    const observe = script.observe === true;
    const planned = script.instances?.some(item => item.path);
    // Verify the whole occurrence set before collapsing a parent. The same
    // path may now contain a different control or another component state.
    const applyPlan = (resolved = false) => root.evaluate(async (root, {script, checkout, resolved}) => {
      const lib = window.uiCapture;
      const rows = await lib.observe(root, !script.selector, checkout);
      if (!rows) throw Error('The observed inventory exceeds the capture limit.');
      const known = new Map(rows.filter(r => r.path !== '0').map(r => [r.path,r]));
      const placements = [], selected = new Set(), bound = new Set();
      // Match the exact set used by the runner, even for a single class.
      // Repeating that class on another variant must not count as a match.
      const hashes = new Map(), evidence = new Map();
      function digest(kind, key) {
        if (!hashes.has(key)) hashes.set(key,
          crypto.subtle.digest('SHA-256', new TextEncoder().encode(key)).then(bytes =>
            Array.from(new Uint8Array(bytes), b => b.toString(16).padStart(2, '0')).join('')));
        return hashes.get(key).then(value => kind + ':' + value);
      }
      await Promise.all([...known.values()].map(async row => {
        if (!row.anchors?.length) return;
        const tokens = [...new Set(row.anchors)].sort();
        const key = tokens.join('\0');
        evidence.set(row, tokens.length === 1 ? key : await digest('set', key));
      }));
      for (const item of script.instances || []) {
        const row = known.get(item.path);
        const matches = row && (item.anchor === 'mapping' ?
          item.selector && row.hints?.includes(item.key) && (!row.source || item.source === row.source) :
          row.source ? item.source === row.source && !item.anchor :
          item.anchor && evidence.get(row) === item.anchor);
        if (!matches || item.shape !== row.shape || item.selector && item.anchor !== 'mapping') throw Error('The observed component changed.');
        // A saved selector can still match after the selected wrapper was
        // replaced. Check the observed definition on replay, including clicks.
        if (item.anchor === 'mapping' && !row.source && row.anchors?.some(t => t.startsWith('component:'))) {
          const family = item.source.replace(/@[^#@]+$/, '');
          const declared = await digest('component', 'component:source:' + family);
          if (!row.anchors.includes(declared) && !(row.tag.includes('-') &&
              row.anchors.includes(await digest('component', 'component:custom:' + row.tag))))
            throw Error('The mapped component source changed.');
        }
        if (item.anchor) selected.add([row.tag, row.shape, item.anchor].join(':'));
        known.delete(item.path);
        bound.add(item.path);
        let el = root;
        for (const index of item.path.split('/').slice(1)) el = el.children[Number(index)];
        placements.push([el,item]);
      }
      // Only a resolved plan can exempt an exact, unannotated path.
      // A container can have its own content beside a linked sibling.
      const separate = new Set((script.non_components || []).map(answer => answer.path));
      for (const row of known.values()) {
        if (resolved && !row.source && separate.has(row.path)) continue;
        if (!row.source && !row.hints?.length && !selected.has([row.tag, row.shape, evidence.get(row)].join(':'))) continue;
        // A fully clipped vector is measured only within a placed
        // ancestor. In that case its own binding must survive replay.
        if (row.atomic && row.clipped && row.tag === 'svg') {
          let path = row.path;
          while (path !== '0' && !bound.has(path)) path = path.slice(0, path.lastIndexOf('/'));
          if (path === '0') continue;
        }
        throw Error('The plan missed a component.');
      }
      for (const [el,item] of placements) {
        const text = Object.fromEntries((item.overrides || []).map(t => [t.property,t.value ?? '']));
        lib.markInstance(el,item.key,{},text,item.path+' >> nth=0');
      }
    }, {script, checkout, resolved});
    if (planned) {
      const mappings = new Map();
      for (const item of script.instances) if (item.anchor === 'mapping') {
        const id = JSON.stringify([item.key, item.selector]);
        if (mappings.has(id)) continue;
        mappings.set(id, true);
        const matches = page.locator(item.selector);
        if (!await matches.evaluateAll((els, key) => window.uiCapture.hint(els, key), item.key)) return { tooLarge: true };
      }
    }
    if (observe && (script.instances?.length > 512 || !await root.evaluate(el => window.uiCapture.withinLimits(el)))) return { tooLarge: true };
    if (checkout?.digest && (observe || planned || script.root_anchor))
      await mapReactFrames(root, checkout, scriptsSeen, request);
    if (linkClick) {
      // The locator can be positional. Wait for the source page's placements
      // before using it, even when the destination has no such placements.
      // A link check replays the saved, resolved script before the click.
      if (planned) await applyPlan(true);
      else for (const item of script.instances || []) await page.locator(item.selector).first().waitFor({ state: observe ? 'attached' : 'visible' });
      const placement = planned && script.instances.find(i => i.path + ' >> nth=0' === linkClick);
      if (placement) {
        const steps = placement.path.split('/').slice(1).map(i => ' > :nth-child(' + (Number(i) + 1) + ')').join('');
        await root.locator(':scope' + steps).click();
      } else await page.locator(linkClick).click();
      await root.waitFor({ state: 'visible' });
    }
    // The picture shows the whole page, so a frame that waits until somebody scrolls to it has to load now.
    await page.evaluate(() => Promise.all([...document.querySelectorAll('iframe[loading=lazy]')].map(el => new Promise(done => {
      let waits = /^https?:/.test(el.src);
      // Reading the address of another origin throws, and then the frame has already started.
      try { waits &&= el.contentWindow.location.href === 'about:blank'; } catch { waits = false; }
      if (!waits) return done();
      el.addEventListener('load', done, { once: true });
      setTimeout(done, 2000);
      el.loading = 'eager';
    }))));
    // A program can open a frame after the page itself has loaded.
    const settled = frame => frame.waitForLoadState('load', { timeout: 2000 }).then(() => true, () => false);
    await Promise.all(page.mainFrame().childFrames().map(settled));
    await page.evaluate(async focus => {
      window.uiCapture.freeze(focus);
      await Promise.all([...document.images].map(img => img.decode().catch(() => {})));
      await document.fonts.ready;
    }, !!script.focus);
    if (!linkClick && planned) await applyPlan();
    if (!linkClick && !planned) for (const [index, item] of (script.instances || []).entries()) {
      const matches = page.locator(item.selector);
      if (observe) {
        if (!resolve) await matches.first().waitFor({ state: 'attached' });
        if (!await matches.evaluateAll((els, [key, index]) => window.uiCapture.hint(els, key, index), [item.key, index])) return { tooLarge: true };
        continue;
      }
      await matches.first().waitFor({ state: 'visible' });
      await matches.evaluateAll((els, item) => {
        const text = Object.fromEntries((item.overrides || []).map(t => [t.property, t.value ?? '']));
        els.forEach((el,index) => window.uiCapture.markInstance(el, item.key, {}, text, item.selector + ' >> nth=' + index));
      }, item);
    }
    // Record behaviour separately from the bitmap. Ignore changing copy
    // and layout when comparing a reached state with its destination.
    const { state, attributes } = await root.evaluate((el, planned) => {
      const controls = [el,...el.querySelectorAll('button,input,select,textarea,a,[role],[aria-expanded],[aria-selected],dialog')];
      const visible = controls.filter(n => n.getClientRects().length);
      const state = visible.map(n => [
        n.tagName,n.id,n.getAttribute('role'),n.getAttribute('aria-expanded'),n.getAttribute('aria-selected'),
        n.getAttribute('aria-checked'),n.checked,n.disabled,n===document.activeElement && !!n.matches(':focus-visible'),
      ]);
      // State comparison for navigation intentionally ignores the attributes
      // that matter when deciding whether to redraw a label in place.
      const attributes = visible.map(n => [...n.attributes].filter(a => a.name !== 'aria-label' && (!planned || a.name !== 'data-uic-instance')).map(a => [a.name, a.value]));
      return { state, attributes };
    }, !!planned);
    if (linkClick) {
      const final = new URL(page.url());
      if (final.origin !== origin) throw Error('navigation');
      return { state, landed: final.href.slice(origin.length) };
    }
    const screen = !script.selector;
    const blockedFrames = [];
    for (const child of page.mainFrame().childFrames()) {
      if (!child.url().startsWith('chrome-error:')) continue;
      const frame = await child.frameElement();
      const source = await frame.evaluate(el => !el.hasAttribute('srcdoc') && /^https?:/.test(el.src) ? new URL(el.src).origin : '');
      if (!source || (source !== denied.get(child) && !policyBlocks.has(source))) {
        await frame.dispose();
        continue;
      }
      const number = await root.evaluate((root, el) => {
        if (!root.contains(el) || !el.clientWidth || !el.clientHeight ||
            !el.checkVisibility({ opacityProperty: true, visibilityProperty: true })) return 0;
        const index = [...document.querySelectorAll('iframe,frame')].indexOf(el);
        // Leave the layout in place but keep Chromium's error page out of
        // the pixels and the drawing. The rest goes through normal comparison.
        if (index >= 0) el.style.setProperty('visibility', 'hidden', 'important');
        return index + 1;
      }, frame);
      await frame.dispose();
      if (number) blockedFrames.push(number);
    }
    // Chromium's error page, an answer with an error and a page that is still on its way are no content of the page.
    const arrived = async (frame, blocked) => {
      if (refused.has(frame) || frame.url().startsWith('chrome-error:') && !blocked || !await settled(frame)) return false;
      const el = await frame.frameElement();
      const waits = await el.evaluate(el => !el.hasAttribute('srcdoc') && /^https?:/.test(el.src));
      await el.dispose();
      if (waits && !/^(https?|chrome-error|blob|data):/.test(frame.url())) return false;
      return (await Promise.all(frame.childFrames().map(async child => {
        const el = await child.frameElement();
        // Nobody misses the content of a frame that is not shown. A lazy one that has not started is far outside the visible part.
        const shown = await el.evaluate((el, idle) => el.clientWidth > 0 && el.clientHeight > 0 && !(idle && el.loading === 'lazy') &&
          el.checkVisibility({ opacityProperty: true, visibilityProperty: true }), !child.url() || child.url() === 'about:blank');
        await el.dispose();
        return !shown || arrived(child, false);
      }))).every(Boolean);
    };
    await Promise.all(page.mainFrame().childFrames().map(async frame => {
      const el = await frame.frameElement();
      const hidden = await el.evaluate(el => el.style.visibility === 'hidden');
      if (!await arrived(frame, hidden)) await el.evaluate(el => el.setAttribute('data-uic-unloaded', ''));
      await el.dispose();
    }));
    // A click may have scrolled the window. Coordinates in the node tree
    // and in the full document screenshot must have the same origin.
    if (screen && tooLarge(...await page.evaluate(() => {
      window.scrollTo(0, 0);
      return [Math.max(innerWidth, document.documentElement.scrollWidth), Math.max(innerHeight, document.documentElement.scrollHeight)];
    }))) return { tooLarge:true };
    // The program may have put more texts on the page since it was frozen.
    await page.evaluate(() => window.uiCapture.join());
    await readCounters(page, root);
    const taken = screen ? { shot: await page.screenshot({ fullPage: true }) } : await element(page, root);
    if (!taken) return { tooLarge:true };
    const { shot, picture } = taken;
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
    const draw = () => root.evaluate(async (el, {script, checkout}) => {
      const lib = window.uiCapture;
      const observations = script.observe === true ? await lib.observe(el, !script.selector, checkout) : undefined;
      if (observations === null) return { tooLarge: true };
      if (script.root_anchor || script.root_shape) {
        const rows = observations ?? await lib.observe(el, false, checkout);
        const root = rows?.find(o => o.path === '0');
        const same = script.root_anchor === 'source' ? !!root?.source : root?.anchors?.includes(script.root_anchor);
        if (!same || root.shape !== script.root_shape || root.clipped) throw Error('The planned component root changed.');
      }
      const matches = observations && script.instances?.length ? lib.selectorMatches(el) : undefined;
      if (!script.selector) {
        // Index the page before capture inserts temporary elements for painting.
        // The browser replays the click against this same unmodified structure.
        const locators = new WeakMap([[el, 'body']]);
        for (const parent of [el, ...el.querySelectorAll('*')]) {
          let i = 0;
          for (const child of parent.children) {
            i++;
            locators.set(child, child.id ? '#' + CSS.escape(child.id) : locators.get(parent) + '>:nth-child(' + i + ')');
          }
        }
        // Keep explicit accessible names with the capture, outside the state
        // used for link destinations. A title can also name its dialog.
        const labels = [...el.querySelectorAll('[aria-label]')].filter(n => n.getClientRects().length)
          .map(n => [locators.get(n), n.getAttribute('aria-label')]);
        return { spec: { ...lib.node(el, { viewport: true, locators }), labels }, observations, matches };
      }
      const props = Object.fromEntries((script.defaults || []).map((t, i) => [t.property, i]));
      const { spec } = lib.component(el, 'master', {}, props, Object.fromEntries((script.defaults || []).map(t => [t.property, t.value ?? ''])));
      return { spec, observations, matches };
    }, {script, checkout});
    let untouched = await page.evaluate(() => window.uiCapture.changes());
    let drawn = await draw();
    if (drawn.tooLarge) return drawn;
    let decision;
    if (resolve) {
      // Keep the browser open and serialize this message with preview requests.
      // Send only occurrence markers, never duplicate the picture or layer data.
      const children = [], editable = new Set();
      function index(n) {
        if (n.occurrence) { children.push({ occurrence: n.occurrence }); editable.add(n.occurrence); }
        for (const child of n.children ?? []) index(child);
      }
      index(drawn.spec);
      for (const row of drawn.observations) if (!editable.has(row.path)) row.atomic = true;
      const answer = pending.then(() => {
        send({ inventory: { observations: drawn.observations, matches: drawn.matches, spec: { children } } });
        return read();
      });
      pending = answer.then(() => {});
      decision = await answer;
      if (!decision.blocked) {
        script = decision.script;
        await page.evaluate(before => window.uiCapture.resetMeasurements(before), untouched);
        // Keep the same occurrence boundaries on a leaf component as on
        // its instances. Resetting measurements also cleared those boundaries.
        await applyPlan(true);
        untouched = await page.evaluate(() => window.uiCapture.changes());
        drawn = await draw();
      }
    }
    const { entries, pictures: unknown } = await missingFonts(browser, page, loaded);
    if (unknown.length) {
      await page.evaluate(([n, list]) => { window.uiCapture.restore(n); window.uiCapture.picture(list); }, [untouched, unknown]);
      drawn = await draw();
      if (drawn.tooLarge) return drawn;
    }
    const { spec, observations } = drawn;
    if (screen) spec.controls = createHash('sha256').update(JSON.stringify(attributes)).digest('hex');
    if (!script.observe && script.instances?.length) {
      const apart = await page.evaluate(spec => window.uiCapture.apart(spec), spec);
      if (apart.length) spec.apart = apart;
    }
    // A whole screen has nothing around it, and only the white of an empty window behind it.
    const whole = { x: 0, y: 0, w: shot.readUInt32BE(16), h: shot.readUInt32BE(20) };
    spec.picture = { ...picture ?? whole, fonts: await page.evaluate(() => window.uiCapture.ascents) };
    const editable = observations && new Set();
    async function raster(n) {
      if (n.letters) {
        // The element shows only its letters, and the picture has the pixels of a few of them.
        // The mark of a list has a colour of its own, and the text of its item is hidden instead.
        const { mark, over, sign, ...at } = n.letters, [width, height] = await page.evaluate(() => ['Width', 'Height'].map(side => Math.max(...[document.documentElement, document.body].flatMap(e => [e['scroll' + side], e['client' + side]]))));
        delete n.letters;
        // Only what lies on the page has pixels.
        const left = Math.max(0, at.left), top = Math.max(0, at.top), right = Math.min(width, at.right), bottom = Math.min(height, at.bottom), x = Math.round(left), y = Math.round(top);
        const seen = right > left && bottom > top && x < width && y < height;
        if (seen) Object.assign(n, { x: n.x + left - at.left, y: n.y + top - at.top, w: right - left, h: bottom - top });
        const shoot = omitBackground => page.screenshot({ clip: { x, y, width: Math.max(1, Math.round(right) - x), height: Math.max(1, Math.round(bottom) - y) }, fullPage: true, omitBackground });
        // Over an instance, the picture also covers the letters of its component.
        n.image = base64(!seen ? encode({ w: 1, h: 1, data: Buffer.alloc(4) }) : over ? await shoot(false) : await alone(page, page.locator('[data-uic-text="' + n.raster + '"]'),
          (sign ? '&{color:transparent!important;-webkit-text-fill-color:transparent!important;caret-color:transparent!important}&::selection{background:transparent!important}' : '') +
          (mark ? `&{color:transparent!important}&::marker{color:${mark}!important}` : '') + '& *,&::before,&::after{visibility:hidden!important}&{background:none!important;border-color:transparent!important;box-shadow:none!important;outline:none!important;opacity:1!important;text-decoration-color:transparent!important}', () => shoot(true)));
        if (sign) {
          const { w, h, data } = decode(Buffer.from(n.image, 'base64')), box = [w, h, 0, 0];
          for (let v = 0; v < h; v++) for (let u = 0; u < w; u++) if (data[(v * w + u) * 4 + 3]) { box[0] = Math.min(box[0], u); box[1] = Math.min(box[1], v); box[2] = Math.max(box[2], u + 1); box[3] = Math.max(box[3], v + 1); }
          const [l, t, r, b] = box;
          if (r <= l) n.gone = true;
          else Object.assign(n, { x: n.x + x - left + l, y: n.y + y - top + t, w: r - l, h: b - t,
            image: base64(encode({ w: r - l, h: b - t, data: Buffer.concat([...Array(b - t)].map((_, v) => data.subarray(((t + v) * w + l) * 4, ((t + v) * w + r) * 4))) })) });
        }
      } else if (n.raster || n.native) {
        const id = n.raster ?? n.native;
        if (!/^uic\d+$/.test(id)) throw Error('raster');
        const el = page.locator('[data-uic="' + id + '"]');
        // Only the layer itself: what stands in it or over it is drawn, and a missing one must be missed. The
        // drawing has the border, the corners, the shadow and the opacity of a box of its own.
        const css = await el.getAttribute('data-uic-icon') !== null ? '' :
          '& *,&::before,&::after{visibility:hidden!important}' +
          '&{opacity:1!important;outline:none!important;-webkit-text-fill-color:transparent!important;text-decoration-color:transparent!important;text-shadow:none!important' +
          ((n.border || n.edged) && n.raster ? ';border-color:transparent!important' : '') + (n.radius ? ';border-radius:0!important' : '') + (n.shadow ? ';box-shadow:none!important' : '') + '}';
        // The browser paints the box on whole pixels, so the picture has exactly those.
        const clip = await el.evaluate((el, scaled) => {
          const r = el.getBoundingClientRect(), [near, far] = scaled ? [v => Math.floor(v + 0.001), v => Math.ceil(v - 0.001)] : [Math.round, Math.round], [dx, dy] = scaled ?? [0, 0], left = r.left + scrollX + dx, top = r.top + scrollY + dy, x = near(left), y = near(top);
          return { x, y, width: Math.max(1, far(r.right + scrollX + dx) - x), height: Math.max(1, far(r.bottom + scrollY + dy) - y), left, top };
        }, n.scaled);
        // The edges of a scaled box lie between two pixels, and its picture has all the pixels that they touch.
        if (n.scaled) {
          const dx = clip.x - clip.left, dy = clip.y - clip.top;
          for (const child of n.children || []) { child.x -= dx; child.y -= dy; }
          Object.assign(n, { x: n.x + dx, y: n.y + dy, w: clip.width, h: clip.height });
          delete n.scaled;
        }
        const shot = await alone(page, el, css, () => page.screenshot({ clip, fullPage: true, omitBackground: true }));
        if (n.raster) {
          // A screenshot stops at the page edge. Leave the missing pixels clear so
          // the editor fills the original box without enlarging the visible part.
          const { width, height } = clip;
          // One that is too large to fill in stays as it was taken, and the check of the picture decides.
          if (!tooLarge(width, height) && (shot.readUInt32BE(16) < width || shot.readUInt32BE(20) < height)) {
            const image = decode(shot), data = Buffer.alloc(width * height * 4);
            const x = Math.max(0, -clip.x), y = Math.max(0, -clip.y);
            for (let row = 0; row < image.h; row++) {
              image.data.copy(data, ((row + y) * width + x) * 4, row * image.w * 4, (row + 1) * image.w * 4);
            }
            n.image = base64(encode({ w: width, h: height, data }));
          } else n.image = base64(shot);
          // A browser paints no shadow under the box itself, which a clear picture would show.
          if (n.shadow && !n.bg && decode(shot).data.some((v, i) => i % 4 === 3 && v < 255)) n.clear = true;
        } else {
          // The left edge of the button, half way down: its border, and then twice what fills it. A page that gives
          // the button another background makes the browser paint the border of the style, and that stays.
          const { w, h, data } = decode(shot), [edge, inner, next] = [0, 1, 2].map(x => '#' + data.subarray(o(x), o(x) + 4).toString('hex'));
          function o(x) { return ((h >> 1) * w + x) * 4; }
          if (w > 4 && inner === next) Object.assign(n, { bg: inner, border: { w: { t: 1, r: 1, b: 1, l: 1 }, color: edge }, radius: [2.5, 2.5, 2.5, 2.5] });
          delete n.native;
        }
      }
      if (n.own) {
        await raster(n.own);
        n.own = n.own.image;
      }
      if (n.occurrence && !n.gone) editable?.add(n.occurrence);
      for (const child of [...n.children || [], ...n.boxes || []]) await raster(child);
      for (const part of ['children', 'boxes']) if (n[part]?.some(child => child.gone)) n[part] = n[part].filter(child => !child.gone);
    }
    await raster(spec);
    // A path inside a vector, for example, has no separate place to edit.
    // Keep the observation so that the resolver can report this limitation.
    if (observations) for (const row of observations) if (!editable.has(row.path)) row.atomic = true;
    spec.picture.pictures = pictures(spec, spec.picture);
    const scaled = scaledBoxes(spec, spec.picture);
    if (scaled.length) spec.picture.scaled = scaled;
    const final = new URL(page.url());
    if (final.origin !== origin) throw Error('navigation');
    return { spec, observations, state, browser: base64(shot), fonts: [...loaded, ...entries], script, blockedFrames, landed: final.href.slice(origin.length), ...decision };
  } finally {
    // A page that does not answer must not keep the browser open, or hide why the capture failed.
    let timer;
    try {
      if (page) await Promise.race([page.evaluate(() => window.uiCapture?.restore()), new Promise(done => { timer = setTimeout(done, 1000); })]);
    } catch {} finally { clearTimeout(timer); await browser.close(); }
  }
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

// Put the drawing on what the browser shows behind the element.
function place(design, backdrop) {
  const data = Buffer.from(design.data);
  for (let y = 0; y < design.h; y++) for (let x = 0; x < design.w; x++) {
    const o = (y * design.w + x) * 4, alpha = data[o + 3] / 255;
    if (alpha === 1) continue;
    const under = backdrop(x, y);
    for (let c = 0; c < 3; c++) data[o + c] = Math.round(data[o + c] * alpha + under[c] * (1 - alpha));
    data[o + 3] = 255;
  }
  return { ...design, data };
}

async function compare({ browser, design, spec, kind }) {
  const { clusterRegions, compareAll } = await import('./lib/compare-all.mjs');
  const a = decode(Buffer.from(browser, 'base64')), drawn = decode(Buffer.from(design, 'base64'));
  // A whole screen has only the white of an empty window behind it.
  let under = () => [255, 255, 255];
  if (spec.picture?.backdrop) {
    const image = decode(Buffer.from(spec.picture.backdrop, 'base64'));
    under = (x, y) => { const o = (Math.min(y, image.h - 1) * image.w + Math.min(x, image.w - 1)) * 4; return image.data.subarray(o, o + 3); };
  } else if (kind === 'component') throw Error('backdrop');
  const b = place(drawn, under);
  // Fractional bounds round to adjacent integers. A larger size change
  // remains visible in the padded image and the separate placement check.
  const extent = (x, y) => Math.abs(x - y) <= 1 ? Math.min(x, y) : Math.max(x, y);
  const bounds = { x: 0, y: 0, w: extent(a.w, b.w), h: extent(a.h, b.h) };
  const A = crop(a, bounds, 1), B = crop(b, bounds, 1);
  // The browser and the design tool mix a soft shadow with the page in another order and round it to
  // whole steps of colour, so half of its pixels are one step of 255 apart. No screen shows that, but
  // a comparator that looks at the structure of a flat area marks it. One step counts as the same.
  for (let o = 0; o < B.data.length; o += 4) {
    if ([0, 1, 2].every(c => Math.abs(A.data[o + c] - B.data[o + c]) <= 1)) A.data.copy(B.data, o, o, o + 3);
  }
  const { x = 0, y = 0 } = spec.picture || {};
  const regions = clusterRegions(compareAll(A, B, { kind }), boxesOf({ ...spec, x, y }));
  // A picture is equal to itself, so nothing was compared where it supplies the element. A person decides.
  const copied = spec.picture?.pictures ?? [], share = copied.reduce((sum, p) => sum + p.share, 0);
  if (share >= 0.9) regions.push({ x: 0, y: 0, w: A.w, h: A.h, picture: true, flags: [], scores: { tolerant: 0, pixelmatch: 0, ssim: 0, local: 0 },
    element: `A picture supplies ${Math.floor(share * 100)}% of this: ${copied.map(p => p.name).join(', ')}`.slice(0, 200) });
  return regions.map(r => {
    const pair = [A, B].map(img => encode(crop(img, r, 1)));
    return { ...r, browser: base64(pair[0]), design: base64(pair[1]) };
  });
}

// Bind reuse to the installed comparator, including Playwright's actual
// implementation. A missing fingerprint simply disables reuse.
function comparisonVersion() {
  try {
    const hash = createHash('sha256').update(process.version);
    const require = createRequire(import.meta.url);
    const core = require.resolve('playwright-core/package.json',{paths:[require.resolve('@playwright/test')]});
    for (const file of ['studio.mjs','lib/compare-all.mjs','lib/compare-local.mjs','lib/png.mjs','lib/regions.mjs']) {
      hash.update(createHash('sha256').update(readFileSync(new URL(file,import.meta.url))).digest());
    }
    return hash.update(readFileSync(core.replace('package.json','lib/coreBundle.js'))).digest('hex');
  } catch { return ''; }
}

try {
  let job = await read();
  if (job.probe) {
    const browser = await launch();
    if (browser) {
      await browser.close();
      send({ result:true });
    }
  } else if (job.compare) {
    const comparator = comparisonVersion();
    for (;;) {
      send({result:await compare(job.compare),comparator});
      const next = await lines.next();
      if (next.done) break;
      job = JSON.parse(next.value);
      if (!job.compare) throw Error('Expected a comparison.');
    }
  } else {
    const checkout = job.priority ? { ...job.checkout, priority: job.priority } : job.checkout;
    const result = await capture(job.capture, job.linkClick, job.resolve, checkout);
    if (result?.tooLarge) send({ tooLarge:true });
    else if (result) send({ result, comparator:comparisonVersion() });
  }
} catch {
  send({ failure: true });
} finally {
  process.stdin.destroy();
}
