// Capture library, browser side. It is injected into the rendered product and reads boxes, computed
// styles, text runs and icons. It returns plain node specs (JSON). The OpenPencil adapter turns specs into
// OpenPencil JSX, and OpenPencil's own tools write the nodes.
(() => {
  const R = (n) => Math.round(n * 100) / 100;
  // The browser counts in parts of 1/64 pixel, and the letters move by a quarter, so a place needs more digits.
  const P = (n) => Math.round(n * 10000) / 10000;
  const instances = new Map(); // element -> { of, variant, text }
  let counter = 0;

  // Observed captures keep the editable tree. A selector is evidence about a place,
  // never an instruction to replace that place or skip its children.
  const hints = new WeakMap(), selectors = new WeakMap();
  let occurrences, hintCount = 0;
  function hint(elements, key, index) {
    if (!key || typeof key !== 'string' || key.trim() !== key || /\p{Cc}/u.test(key) ||
        new TextEncoder().encode(key).length > 256) throw Error('Invalid hint');
    for (const el of elements) {
      if (++hintCount > 8192) return false;
      if (!hints.has(el)) hints.set(el, new Set());
      const keys = hints.get(el);
      keys.add(key);
      if (index !== undefined) {
        if (!selectors.has(el)) selectors.set(el, []);
        selectors.get(el).push(index);
      }
      if (keys.size > 64) return false;
    }
    return true;
  }

  // Check the original tree before state collection, measuring, or building paths.
  // Count hidden branches too, since the other capture passes visit their nodes.
  const maxElements = 16384, maxDepth = 128;
  function withinLimits(root) {
    let count = 0;
    function visit(el, depth) {
      if (++count > maxElements || depth > maxDepth) return false;
      for (const child of el.children) if (!visit(child, depth + 1)) return false;
      return true;
    }
    return visit(root, 0);
  }

  // Only explicit instrumentation can claim a repository definition. The runner
  // must still check it against the checkout. For example, src/Button.ts#Button@active
  // gives the repository path, declaration and optional state.
  function sourceOf(el) {
    const value = el.getAttribute('data-lgtm-source');
    if (value && value.length <= 256 && /^(?:[\w$@()\[\]-][\w.$@()\[\]-]*\/)*[\w$-][\w.$-]*#[a-zA-Z_$][\w$]*(?:@[\w-][\w.-]*)?$/.test(value)) return value;
  }

  // A structural grouping hint only. Never identify a component by this hash.
  // Text, classes, selectors, style and the position of the root are immaterial.
  function shapeOf(el, children) {
    let hash = 2166136261;
    const add = value => {
      for (const c of value) hash = Math.imul(hash ^ c.charCodeAt(0), 16777619);
    };
    add(el.localName + ':' + children.join(','));
    if (el.localName === 'input') add(el.type);
    // Most icons are a single path. Distinguish their geometry without copying
    // markup, style, references or labels into the inventory.
    if (el.ownerSVGElement) {
      for (const key of ['d', 'points', 'cx', 'cy', 'r', 'rx', 'ry', 'x', 'y', 'x1', 'x2', 'y1', 'y2', 'width', 'height']) {
        const value = el.getAttribute(key);
        if (value) add(key + '=' + value.slice(0, 2048));
      }
    }
    return (hash >>> 0).toString(16).padStart(8, '0');
  }

  // Index simple component-scoped definitions once per observation. A utility
  // class, bare tag, inherited rule or class with no definition is not a source.
  function styleSources() {
    const byClass = new Map();
    let count = 0;
    function index(rules, sheet, depth) {
      if (depth > 16) return;
      for (const rule of rules) {
        if (++count > 32768) return;
        if (rule instanceof CSSMediaRule && matchMedia(rule.conditionText).matches ||
            rule instanceof CSSSupportsRule && CSS.supports(rule.conditionText) ||
            rule instanceof CSSLayerBlockRule) {
          index(rule.cssRules, sheet, depth + 1);
          continue;
        }
        if (!(rule instanceof CSSStyleRule) || !rule.style.length || rule.selectorText.length > 256) continue;
        const match = /^([a-z][\w-]*)?((?:\.[a-zA-Z_][\w-]*){1,8})$/.exec(rule.selectorText);
        if (!match) continue;
        const [, tag, selector] = match;
        const classes = selector.slice(1).split('.');
        // Require a component convention, e.g. .order-button, .sidebar or
        // a generated module scope. Do not promote utility rules like .flex.
        const utility = /^(?:bg|border|ring|divide|outline|text|fill|stroke|shadow|from|via|to|accent|caret|placeholder|decoration|rounded|offset|size|h|w|min|max|p[trblxy]?|m[trblxy]?)-/i;
        const name = classes.find(c => !utility.test(c) && (/(?:^|[-_])(button|btn|icon|sidebar|tabrow|menu|dialog|panel|card|modal|toolbar|badge|tabs?|input|checkbox|select|switch|header|footer|navbar|avatar|toast|dropdown|tooltip|chip|alert|link|label|listbox|combobox)(?:$|[-_])/i.test(c) ||
            /^_[a-zA-Z][\w-]*_[a-z0-9]{6,}_[0-9]+$/.test(c)));
        if (!name) continue;
        if (!byClass.has(name)) byClass.set(name, []);
        byClass.get(name).push({ tag, classes, definition: sheet + '#' + rule.selectorText });
      }
    }
    let i = 0;
    for (const sheet of document.styleSheets) {
      if (++i > 1024 || count > 32768) break;
      if (sheet.disabled || sheet.media.mediaText && !matchMedia(sheet.media.mediaText).matches) continue;
      let rules;
      try { rules = sheet.cssRules; } catch { continue; }
      const origin = sheet.href ? new URL(sheet.href).pathname :
        sheet.ownerNode?.getAttribute('data-vite-dev-id') || location.pathname + '#inline-' + i;
      if (origin.length <= 1024) index(rules, origin, 0);
    }
    return byClass;
  }

  // A component can return a provider or another component instead of
  // creating the host itself. Stop at a host parent or a multi-root render.
  // Only the edge created by an owner carries that owner's source location.
  function reactRoots(el) {
    const key = Object.keys(el).find(k => k.startsWith('__reactFiber$'));
    const roots = new Map(), chain = [];
    let child = key && el[key];
    if (!child) return [];
    const host = child;
    for (let depth = 0; child && depth < 64; depth++) {
      chain.push(child);
      if (Array.isArray(child._debugInfo)) {
        for (const info of child._debugInfo.slice(0, 64)) {
          if (info?.name && (info.env !== undefined || info.owner !== undefined || info === child._debugOwner))
            roots.set(info, {name:info.name});
        }
      }
      const parent = child.return;
      if (!parent || parent === el.parentElement?.[key] || typeof parent.type === 'string' || parent.tag === 3 ||
          child.sibling || parent.child && parent.child !== child) break;
      const type = parent.type;
      const name = type?.displayName || type?.name || type?.render?.displayName || type?.render?.name;
      if (name) roots.set(parent, {name, renderName:type.render?.name});
      child = parent;
    }
    for (const edge of chain) {
      const owner = roots.get(edge._debugOwner);
      if (owner && !owner.child) owner.child = edge;
    }
    // Older JSX runtimes may give only the creation location.
    if (!roots.size && host._debugSource && !host.sibling && (!host._debugOwner || host.return !== host._debugOwner))
      return [{child:host}];
    return [...roots.values()];
  }

  function reactLocation({child, name, renderName}, checkout) {
    if (!child) return;
    if (child._debugSource) return child._debugSource;
    if (!name || !/^[a-zA-Z_$][\w$]{0,255}$/.test(name)) return;
    const stack = child._debugStack?.stack;
    if (typeof stack !== 'string') return;
    for (const line of stack.slice(0, 8192).split('\n', 16)) {
      const parts = /^\s*at ([\w$.]+) \((.{1,1024}):(\d{1,8}):(\d{1,8})\)$/.exec(line);
      if (!parts || parts[1] !== name && parts[1] !== name + '.render' && parts[1] !== renderName) continue;
      const app = checkout?.component && checkout.component !== '.' ? checkout.component + '/' : '';
      const server = parts[2].startsWith('about://React/Server/');
      let file = parts[2].replace(/^about:\/\/React\/Server\//, '').split(/[?#]/, 1)[0];
      const lineNumber = Number(parts[3]), columnNumber = Number(parts[4]);
      try {
        if (/^(?:https?|file):/.test(file)) {
          const url = new URL(file);
          if (url.protocol === 'file:') {
            if (!server || url.host) return;
            file = decodeURIComponent(url.pathname).replace(/^\/(?=[a-z]:\/)/i, '');
            const prefix = file.slice(0, checkout?.length);
            if (file.includes('/.next/')) {
              if (!checkout?.length || !prefix.endsWith('/') || !file.slice(prefix.length).startsWith(app + '.next/')) return;
              return {chunk:file.slice(prefix.length + app.length), prefix, lineNumber, columnNumber, name};
            }
          } else {
            if (url.origin !== location.origin || url.username || url.password) return;
            file = decodeURIComponent(url.pathname);
            if (file.includes('/_next/')) return {chunk:file, lineNumber, columnNumber, name};
            if (!file.startsWith('/@fs/')) file = app + file.slice(1);
          }
        } else if (/^webpack(?:-internal)?:\/\/\//.test(file)) {
          file = app + decodeURIComponent(file.replace(/^webpack(?:-internal)?:\/\/\//, ''))
            .replace(/^\([\w-]+\)\/(?=\.\/)/, '').replace(/^\.\//, '');
        } else if (!/^(?:\/|[a-z]:[\\/])/i.test(file)) return;
      } catch { return; }
      return {fileName:file, lineNumber, columnNumber};
    }
  }

  async function hash(key) {
    const bytes = await crypto.subtle.digest('SHA-256', new TextEncoder().encode(key));
    return Array.from(new Uint8Array(bytes), v => v.toString(16).padStart(2, '0')).join('');
  }

  // Only coordinates within a chunk can leave this page. Never pass a
  // debug stack, query, absolute checkout path or source text to the pipe.
  async function reactChunks(root, checkout) {
    const frames = new Map(), prefixes = new Map();
    const walker = document.createTreeWalker(root, NodeFilter.SHOW_ELEMENT);
    let el = root;
    for (let i = 0; el && i < maxElements && frames.size < 512; i++, el = walker.nextNode()) {
      for (const owner of reactRoots(el)) {
        const frame = reactLocation(owner, checkout);
        if (!frame?.chunk) continue;
        if (frame.prefix) {
          if (!prefixes.has(frame.prefix)) prefixes.set(frame.prefix, hash(frame.prefix));
          if (await prefixes.get(frame.prefix) !== checkout.digest) continue;
        }
        const point = [frame.chunk, frame.lineNumber, frame.columnNumber, frame.name];
        frames.set(JSON.stringify(point), point);
        if (frames.size >= 512) break;
      }
    }
    return [...frames.values()];
  }

  // Resolve and deduplicate before applying the runner's limit. Stable
  // sorting keeps the nearest owners first within each kind of evidence.
  const maxAnchors = 16, maxInventoryBytes = 1024 * 1024;
  function selectAnchors(keys, priority) {
    const tokens = [...new Set(keys.filter(Boolean))];
    if (tokens.length > maxAnchors) {
      // A name can prompt a question but cannot replace a definition.
      const rank = token => (token.startsWith('owner:') ? 2 : 0) + (priority.has(token) ? 0 : 1);
      tokens.sort((a, b) => rank(a) - rank(b));
      tokens.length = maxAnchors;
    }
    return tokens;
  }

  // Reserve space for definitions and styles on every row before spending
  // the remaining bytes on names. Trim the furthest names across the page
  // first, so identical controls keep identical evidence.
  function fitAnchors(rows, size, priority) {
    for (const row of rows) {
      if (row.anchors?.length) size += 13 + row.anchors.length * 77;
    }
    if (size <= maxInventoryBytes) return true;
    const groups = Array.from({length: 2 * maxAnchors}, () => []);
    for (const row of rows) {
      if (!row.anchors?.length) continue;
      let checked = 0, other = maxAnchors;
      for (const token of row.anchors) {
        if (!token.startsWith('owner:')) continue;
        groups[priority.has(token) ? checked++ : other++].push([row, token]);
      }
    }
    for (let i = groups.length - 1; i >= 0 && size > maxInventoryBytes; i--) {
      for (const [row, token] of groups[i]) {
        row.anchors.splice(row.anchors.indexOf(token), 1);
        size -= 77;
        if (!row.anchors.length) {
          delete row.anchors;
          size -= 13;
        }
      }
    }
    return size <= maxInventoryBytes;
  }

  function anchorReader(checkout) {
    const styles = styleSources(), cache = new Map(), prefixes = new Map();
    // Strip only the exact directory of this managed preview. Guessing by
    // basename or a common suffix would merge different packages in a monorepo.
    async function relative(file) {
      file = file.replaceAll('\\', '/').replace(/^\.\//, '');
      if (!checkout?.length) return file;
      const path = file.replace(/^\/@fs\/+/, '/').replace(/^file:\/\//, '').replace(/^\/(?=[a-z]:\/)/i, '');
      const prefix = path.slice(0, checkout.length);
      if (!prefix.endsWith('/')) return file;
      if (!prefixes.has(prefix)) prefixes.set(prefix, hash(prefix));
      return await prefixes.get(prefix) === checkout.digest ? path.slice(prefix.length) : file;
    }
    function digest(kind, prefix, file, suffix = '') {
      const key = kind + ':' + prefix + file + suffix;
      if (!cache.has(key)) cache.set(key, (async () => {
        const path = await relative(file);
        if (prefix === 'source:' && (path.length + suffix.length > 256 ||
            !/^(?:[\w$@()\[\]-][\w.$@()\[\]-]*\/)*[\w$-][\w.$-]*$/.test(path))) return;
        return kind + ':' + await hash(kind + ':' + prefix + path + suffix);
      })());
      return cache.get(key);
    }
    return (el, candidate) => {
      const found = new Set();
      if (el.localName.includes('-') && customElements.get(el.localName)) found.add(digest('component', 'custom:', el.localName));
      // Only the root of a source component can offer its definition.
      function definition(file, name) {
        if (typeof file === 'string' && file.length <= 1024 && typeof name === 'string' &&
            name.length <= 256 && /^[a-zA-Z_$][\w$]*$/.test(name))
          found.add(digest('component', 'source:', file, '#' + name));
      }
      const vue = el.__vueParentComponent;
      if (vue?.subTree?.el === el) definition(vue.type?.__file, vue.type?.name || vue.type?.__name);
      if (vue?.subTree?.el === el && typeof vue.type?.__file === 'string' && vue.type.__file.length <= 1024)
        found.add(digest('component', 'vue:', vue.type.__file));
      for (const owner of reactRoots(el)) {
        const {name} = owner;
        const location = reactLocation(owner, checkout);
        let mapped;
        if (location?.chunk) {
          const point = [location.chunk, location.lineNumber, location.columnNumber, name];
          mapped = checkout?.mapped?.[JSON.stringify(point)];
        }
        if (mapped) found.add(mapped);
        else if (location?.fileName && name) definition(location.fileName, name);
        else if (!name && candidate && typeof location?.fileName === 'string' && location.fileName.length <= 1024 && Number.isInteger(location.lineNumber))
          found.add(digest('component', 'react:', location.fileName, ':' + location.lineNumber + ':' + (location.columnNumber || 0)));
        // A name without a definition can only raise a question.
        else if (typeof name === 'string' && /^[a-zA-Z_$][\w$]{0,255}$/.test(name))
          found.add(digest('owner', 'name:', name));
      }
      const stylesFound = new Set();
      for (const name of el.classList) {
        for (const rule of styles.get(name) ?? []) {
          if ((!rule.tag || rule.tag === el.localName) && rule.classes.every(c => el.classList.contains(c))) stylesFound.add(digest('css', (checkout?.component || '.') + ':', rule.definition));
          if (stylesFound.size > maxAnchors) return null;
        }
      }
      // Keep the stylesheet limit independent of the number of providers.
      return [...stylesFound, ...found];
    };
  }

  async function observe(root, viewport, checkout) {
    const rows = [], paths = new WeakMap(), anchors = anchorReader(checkout), pending = [];
    const priority = new Set(checkout?.priority);
    const page = { left: -scrollX, top: -scrollY, right: Math.max(innerWidth, document.documentElement.scrollWidth) - scrollX,
      bottom: Math.max(innerHeight, document.documentElement.scrollHeight) - scrollY };
    const potential = 'button,input,select,textarea,a,label,summary,details,dialog,section,aside,nav,article,header,footer,form,progress,meter,svg,img,canvas,i,' +
      '[role],[tabindex],[onclick],[aria-expanded],[aria-selected],[data-name],div[class],span[class]';
    const hidden = cs => cs.display === 'none' || +cs.opacity === 0 || cs.contentVisibility === 'hidden' ||
      cs.clipPath === 'inset(50%)' || cs.clip === 'rect(0px, 0px, 0px, 0px)' && /^(absolute|fixed)$/.test(cs.position);
    const floating = (el, cs) => cs.position === 'fixed' && !el.offsetParent || Element.prototype.matches.call(el, ':modal, :popover-open');
    const intersect = (r, clip) => ({ left: Math.max(clip.left, r.left), right: Math.min(clip.right, r.right),
      top: Math.max(clip.top, r.top), bottom: Math.min(clip.bottom, r.bottom) });
    const inside = (el, cs, clip, box) => {
      if (cs.display === 'contents' || el === document.body && getComputedStyle(document.documentElement).overflow === 'visible') return clip;
      if (cs.overflowX !== 'visible') clip = { ...clip, left: box.left, right: box.right };
      if (cs.overflowY !== 'visible') clip = { ...clip, top: box.top, bottom: box.bottom };
      return clip;
    };
    let size = 2, count = 0, full = false;
    const encoder = new TextEncoder();
    function visit(el, path, depth, clip, clippedParent = false) {
      if (++count > maxElements || depth > maxDepth) { full = true; return; }
      const cs = getComputedStyle(el);
      if (hidden(cs)) return;
      // A fixed child can escape a scrolling ancestor, even one entirely off screen.
      if (floating(el, cs)) clip = page;
      const r = el.getBoundingClientRect(), tag = el.localName.toLowerCase();
      const keys = hints.get(el), source = sourceOf(el);
      const box = intersect(r, clip), { left, right, top, bottom } = box;
      let row;
      // A checked definition can be rooted on any tag, including a list item
      // or table cell. Keep the ordinary inventory small for unrelated markup.
      const visible = left < right && top < bottom && cs.visibility === 'visible';
      const candidate = visible && (Element.prototype.matches.call(el, potential) ||
        tag === 'div' && el.childElementCount > 1 || tag.includes('-'));
      // The outer capture clips a card to the visible scroll region.
      // Measuring its instance visits the entire card, including vector
      // slots past that edge. Keep their evidence without creating layers.
      const vectorSlot = clippedParent && !visible && tag === 'svg' && !el.ownerSVGElement &&
        r.width > 0 && r.height > 0 && cs.visibility === 'visible';
      const tokens = (visible || vectorSlot) && anchors(el, candidate || vectorSlot);
      if (tokens === null) { full = true; return; }
      if (vectorSlot || visible && (candidate || tokens.length || keys || source || !viewport && el === root)) {
        if (rows.length >= 4096 || path.length > 512 || tag.length > 64) { full = true; return; }
        row = { path, tag, shape: '', ...(source && { source }), ...(keys && { hints: [...keys].sort() }) };
        if (vectorSlot) row.atomic = true;
        if (left > r.left || right < r.right || top > r.top || bottom < r.bottom) row.clipped = true;
        if (tokens.length) {
          pending.push(Promise.all(tokens).then(keys => { row.anchors = selectAnchors(keys, priority); }));
        }
        rows.push(row);
        paths.set(el, path);
      }
      clip = inside(el, cs, clip, box);
      let index = 0;
      const children = [];
      for (const child of el.children) {
        const shape = visit(child, path + '/' + index++, depth + 1, clip, clippedParent || row?.clipped);
        if (full) return;
        // Vector geometry distinguishes individual icons. In an enclosing
        // control, the icon occupies a slot whose shape stays the same.
        if (shape) children.push(child.localName === 'svg' && !child.ownerSVGElement ? 'svg' : shape);
      }
      const shape = shapeOf(el, children);
      if (row) {
        row.shape = shape;
        // Include the separator and room for the optional atomic flag after drawing.
        size += 15 + encoder.encode(JSON.stringify(row)).length;
        if (size > maxInventoryBytes) full = true;
      }
      return shape;
    }
    // A component capture begins below the document root. Its ancestors still
    // determine which parts of the selected component the browser can show.
    let clip = page;
    const ancestors = [];
    for (let el = root.parentElement; el; el = el.parentElement) {
      if (ancestors.length >= maxDepth) return null;
      ancestors.push(el);
    }
    for (const el of ancestors.reverse()) {
      const cs = getComputedStyle(el);
      if (hidden(cs)) return [];
      if (floating(el, cs)) clip = page;
      clip = inside(el, cs, clip, intersect(el.getBoundingClientRect(), clip));
    }
    visit(root, '0', 0, clip);
    if (full) return null;
    await Promise.all(pending);
    if (!fitAnchors(rows, size, priority)) return null;
    // The placement plan and replay use the canonical order of the set.
    for (const row of rows) row.anchors?.sort();
    occurrences = paths;
    return rows;
  }

  // ---- colour --------------------------------------------------------------------------
  const hex2 = (n) => Math.max(0, Math.min(255, Math.round(n))).toString(16).padStart(2, '0');
  function color(css) {
    if (!css) return null;
    let m = css.match(/^rgba?\(([^)]+)\)/);
    let r, g, b, a = 1;
    if (m) {
      const p = m[1].split(/[\s,/]+/).filter(Boolean).map(parseFloat);
      [r, g, b] = p; a = p.length > 3 ? p[3] : 1;
    } else if ((m = css.match(/^color\(srgb ([^)]+)\)/))) {
      const p = m[1].split(/[\s/]+/).filter(Boolean).map(parseFloat);
      r = p[0] * 255; g = p[1] * 255; b = p[2] * 255; a = p.length > 3 ? p[3] : 1;
    } else {
      // Other colour spaces (oklch, lab): let the canvas convert them.
      const c = document.createElement('canvas'); c.width = c.height = 1;
      const x = c.getContext('2d'); x.fillStyle = css; x.fillRect(0, 0, 1, 1);
      const d = x.getImageData(0, 0, 1, 1).data; r = d[0]; g = d[1]; b = d[2]; a = d[3] / 255;
    }
    if (a <= 0.001) return null;
    // Two hexadecimal digits cannot hold an alpha such as 0.1, and the difference shows in a large shadow.
    if (a < 0.999 && Math.abs(a * 255 - Math.round(a * 255)) > 0.001) return `rgba(${[r, g, b].map(Math.round)},${P(a)})`;
    return '#' + hex2(r) + hex2(g) + hex2(b) + (a < 0.999 ? hex2(a * 255) : '');
  }

  function commaList(css) {
    const parts = []; let depth = 0, cur = '';
    for (const ch of css) {
      if (ch === '(') depth++; if (ch === ')') depth--;
      if (ch === ',' && depth === 0) { parts.push(cur); cur = ''; } else cur += ch;
    }
    parts.push(cur);
    return parts.map(p => p.trim());
  }

  // `k` is how much larger or smaller than the style the browser shows the element.
  function shadows(css, k = 1, across = k, down = k) {
    if (!css || css === 'none') return null;
    const parts = commaList(css);
    const out = parts.map((p) => {
      const inset = /\binset\b/.test(p);
      const col = p.match(/(rgba?\([^)]*\)|color\([^)]*\))/);
      const nums = p.replace(col ? col[0] : '', '').replace('inset', '').trim().split(/\s+/).map(parseFloat);
      const c = color(col && col[0]);
      if (!c) return null;
      const [x, y, blur = 0, spread = 0] = nums;
      return `${inset ? 'inset ' : ''}${[x * across, y * down, blur * k, spread * k].map(R).join(' ')} ${c}`;
    }).filter(Boolean);
    return out.length ? out.join(', ') : null;
  }

  // ---- helpers -------------------------------------------------------------------------
  const abs = (r) => ({ ax: r.left + scrollX, ay: r.top + scrollY, w: r.width, h: r.height });
  // OpenType features as the browser computed them: 'tnum' 1, 'liga' 0 ... and font-variant-ligatures: none.
  // A bundled web font is often named "<Family>_<weight><Style>" (Expo Google Fonts: PlusJakartaSans_600SemiBold). The design file wants the plain family and a weight.
  const face = (family, cssWeight) => {
    const m = /^([A-Za-z0-9]+)_(\d{3})[A-Za-z]*$/.exec(family);
    if (!m) return { font: family, weight: parseInt(cssWeight, 10) || 400 };
    return { font: m[1].replace(/([a-z0-9])([A-Z])/g, '$1 $2'), weight: parseInt(m[2], 10) };
  };
  // The whole-number ascent and descent that the browser gives the letters of a font at one size.
  const ascents = {};
  // The browser takes the whole numbers before it scales a box, so a scaled text of the same size has other ones.
  function ascent(cs, font, weight, size, scale = 1) {
    const key = [font, weight, cs.fontStyle === 'italic' ? 'italic' : 'normal', R(size * scale), ...(Math.abs(scale - 1) > 1e-6 ? [R(scale)] : [])].join('|');
    if (ascents[key]) return;
    const line = document.createElement('div'), run = document.createElement('span'), mark = document.createElement('i');
    line.style.cssText = 'all:initial;position:absolute;visibility:hidden;white-space:pre;text-rendering:geometricPrecision;font-family:' + cs.fontFamily + ';font-size:' + size + 'px;font-weight:' + cs.fontWeight + ';font-style:' + cs.fontStyle;
    mark.style.cssText = 'display:inline-block;width:0;height:0';
    run.append('x', mark); line.append(run); document.body.append(line);
    const box = run.getBoundingClientRect(), base = mark.getBoundingClientRect().bottom;
    line.remove();
    ascents[key] = [R((base - box.top) * scale), R((box.bottom - base) * scale)];
  }
  // How wide each text is on one line in the parts of a style that the drawing gets too. What it does not get, such
  // as the word spacing, is then in the difference to the browser's width. `more` names such parts to measure
  // them as well. The longhand properties are copied, because the font shorthand reads as an empty string
  // when a font feature is set, and a canvas knows no features.
  function advances(cs, texts, ...more) {
    const box = document.createElement('div'), probe = document.createElement('span');
    box.style.cssText = 'all:initial;position:absolute;visibility:hidden';
    probe.style.cssText = 'all:initial;position:absolute;visibility:hidden;white-space:pre;text-rendering:geometricPrecision';
    for (const name of ['font-family', 'font-size', 'font-weight', 'font-style', 'font-stretch', 'font-variation-settings', 'font-feature-settings', 'font-kerning',
      'font-variant-numeric', 'letter-spacing', ...(cs.fontVariantLigatures === 'none' ? ['font-variant-ligatures'] : []), ...more]) probe.style.setProperty(name, cs.getPropertyValue(name));
    const probes = texts.map((text) => { const one = probe.cloneNode(); one.textContent = text; return one; });
    box.append(...probes);
    document.body.append(box);
    try { return probes.map((one) => one.getBoundingClientRect().width); } finally { box.remove(); }
  }
  const numeric = { 'tabular-nums': 'tnum', 'proportional-nums': 'pnum', 'lining-nums': 'lnum', 'oldstyle-nums': 'onum',
    'diagonal-fractions': 'frac', 'stacked-fractions': 'afrc', ordinal: 'ordn', 'slashed-zero': 'zero' };
  function features(cs) {
    const f = {};
    // Letters with room between them do not join, and none changes its form for its neighbour. A feature that is set wins.
    if (cs.fontVariantLigatures === 'none' || parseFloat(cs.letterSpacing)) { f.liga = false; f.calt = false; }
    for (const name of cs.fontVariantNumeric.split(' ')) if (numeric[name]) f[numeric[name]] = true;
    const raw = cs.fontFeatureSettings;
    if (raw && raw !== 'normal') for (const m of raw.matchAll(/"([^"]{4})"\s*(\d+|on|off)?/g)) f[m[1]] = !(m[2] === '0' || m[2] === 'off');
    return Object.keys(f).length ? f : null;
  }
  // The characters that every style shows, so that the capture can ask the browser for their fonts, and the ones
  // that must be pictures because the drawing cannot have their font. `HOLE` keeps the place of such a character.
  const letters = new Map(), pictured = new Map(), HOLE = '\u0091';
  // The page can change the case of a text and its spaces, and the value of a property does not know this.
  const plain = (text) => text.replace(/\s+/g, ' ').trim().toLowerCase();
  let values = new Set();
  const looks = ['font-family', 'font-size', 'font-weight', 'font-style', 'font-stretch', 'font-variation-settings', 'font-variant-emoji'];
  const languageOf = (el) => el.closest('[lang]')?.lang ?? '';
  const lookOf = (cs, el) => [...looks.map((name) => cs.getPropertyValue(name)), languageOf(el)].join('|');
  // A letter with its accents, or the parts of one emoji, is one character for a reader.
  const characters = (text) => [...new Intl.Segmenter('en', { granularity: 'grapheme' }).segment(text)].map((s) => [s.segment, s.index]);
  function record(cs, el, text) {
    const key = lookOf(cs, el);
    let look = letters.get(key);
    if (!look) {
      const families = cs.fontFamily.split(',').map((f) => f.trim().replace(/^["']|["']$/g, ''));
      letters.set(key, look = { key, families, ...face(families[0], cs.fontWeight), italic: cs.fontStyle !== 'normal', lang: languageOf(el), css: looks.map((name) => [name, cs.getPropertyValue(name)]), text: new Set() });
    }
    // Nothing is drawn for a space or for a sign that only joins others.
    for (const [c] of characters(text)) if (/[^\s\p{Default_Ignorable_Code_Point}]/u.test(c)) look.text.add(c);
  }
  // The characters of ordinary western text.
  const COMMON = [...Array(95).keys()].map((i) => String.fromCharCode(32 + i)).join('') + [...Array(96).keys()].map((i) => String.fromCharCode(160 + i)).join('') + '\u2013\u2014\u2018\u2019\u201c\u201d\u2022\u2026';
  // The outlines of a few characters of a font file, as a small font. It is null when the file forbids a copy in
  // a document that people edit (the embedding flag fsType), when it has colours, axes or other outlines than
  // TrueType ones, when the letters are only made bold by the browser or have the other slant, or when it lacks a character.
  // Whole texts need the distances between letters and the joined letters too. With `whole`, the font keeps the
  // tables for them, and every glyph keeps its number, because those tables use the numbers.
  function subset(buffer, name, text, bold, italic, whole = false) {
    const d = new DataView(buffer), u16 = (o) => d.getUint16(o), u32 = (o) => d.getUint32(o);
    const tag = (o) => String.fromCharCode(...new Uint8Array(buffer, o, 4));
    const tablesAt = (o) => new Map(Array.from({ length: u16(o + 4) }, (_, i) => o + 12 + i * 16).map((t) => [tag(t), { at: u32(t + 8), size: u32(t + 12) }]));
    const named = (tables) => {
      const at = tables.get('name')?.at;
      if (at === undefined) return false;
      for (let i = 0; i < u16(at + 2); i++) {
        const r = at + 6 + i * 12, from = at + u16(at + 4) + u16(r + 10);
        if (u16(r + 6) === 6 && String.fromCharCode(...new Uint8Array(buffer, from, u16(r + 8)).filter((v) => v)) === name) return true;
      }
      return false;
    };
    const starts = tag(0) === 'ttcf' ? Array.from({ length: u32(8) }, (_, i) => u32(12 + i * 4)) : [0];
    const tables = starts.map(tablesAt).find((t) => starts.length === 1 || named(t)), at = (t) => tables.get(t).at;
    if (!tables || ['COLR', 'CBDT', 'sbix', 'SVG ', 'fvar'].some((t) => tables.has(t)) || ['head', 'hhea', 'hmtx', 'maxp', 'cmap', 'glyf', 'loca'].some((t) => !tables.has(t))) return null;
    if (tables.has('OS/2')) {
      const use = u16(at('OS/2') + 8);
      if (use & 0x300 || use & 0xf && !(use & 8)) return null;
    }
    const style = u16(at('head') + 44);
    if (bold && !(style & 1) || italic !== !!(style & 2)) return null;
    // The glyph of a character.
    const maps = Array.from({ length: u16(at('cmap') + 2) }, (_, i) => at('cmap') + 4 + i * 8).filter((r) => u16(r) === 0 || u16(r) === 3 && [1, 10].includes(u16(r + 2))).map((r) => at('cmap') + u32(r + 4));
    const glyphOf = (code) => {
      for (const m of maps) {
        if (u16(m) === 12) {
          for (let i = 0; i < u32(m + 12); i++) { const g = m + 16 + i * 12; if (code >= u32(g) && code <= u32(g + 4)) return u32(g + 8) + code - u32(g); }
        } else if (u16(m) === 4) {
          const half = u16(m + 6), end = m + 14, start = end + half + 2;
          for (let i = 0; i < half; i += 2) if (code <= u16(end + i)) {
            if (code < u16(start + i)) break;
            const delta = u16(start + half + i), offset = start + 2 * half + i, far = u16(offset);
            const g = far ? u16(offset + far + 2 * (code - u16(start + i))) : code;
            if (g) return g + delta & 0xffff;
            break;
          }
        }
      }
      return 0;
    };
    // Two screens with other words then get the same font, so a group of them draws each like a screen alone.
    const usual = whole ? [...COMMON].filter((c) => !text.includes(c) && glyphOf(c.codePointAt(0))) : [];
    const codes = [...new Set([...text, ...usual].map((c) => c.codePointAt(0)))].sort((a, b) => a - b), old = [0], fresh = new Map([[0, 0]]);
    const take = (g) => { if (!fresh.has(g)) { fresh.set(g, whole ? g : old.length); old.push(g); } return fresh.get(g); };
    const pairs = codes.map((code) => [code, glyphOf(code)]);
    if (pairs.some(([, g]) => !g)) return null;
    for (const pair of pairs) pair[1] = take(pair[1]);
    if (whole && tables.has('GSUB')) joined(d, at('GSUB'), fresh, take);
    // Glyphs without the instructions for small screens. A glyph can be made of others, which come along.
    const long = u16(at('head') + 50), offset = (g) => at('glyf') + (long ? u32(at('loca') + g * 4) : u16(at('loca') + g * 2) * 2), glyphs = [];
    for (let i = 0; i < old.length; i++) {
      const from = offset(old[i]), bytes = new Uint8Array(buffer.slice(from, offset(old[i] + 1))), g = new DataView(bytes.buffer);
      if (!bytes.length) { glyphs.push(bytes); continue; }
      const contours = g.getInt16(0);
      if (contours >= 0) {
        const hints = 10 + contours * 2, size = g.getUint16(hints);
        g.setUint16(hints, 0);
        glyphs.push(Uint8Array.from([...bytes.subarray(0, hints + 2), ...bytes.subarray(hints + 2 + size)]));
        continue;
      }
      let o = 10, flags;
      do {
        flags = g.getUint16(o);
        g.setUint16(o, flags & ~0x100);
        g.setUint16(o + 2, take(g.getUint16(o + 2)));
        o += 4 + (flags & 1 ? 4 : 2) + (flags & 8 ? 2 : flags & 0x40 ? 4 : flags & 0x80 ? 8 : 0);
      } while (flags & 0x20);
      glyphs.push(bytes.slice(0, o));
    }
    const copy = (t, size = tables.get(t).size) => new Uint8Array(buffer.slice(at(t), at(t) + size));
    const make = (size, fill) => { const v = new DataView(new ArrayBuffer(size)); fill(v); return new Uint8Array(v.buffer); };
    const edit = (bytes, fill) => { fill(new DataView(bytes.buffer)); return bytes; };
    if (whole) {
      const kept = new Map(old.map((g, i) => [g, glyphs[i]]));
      old.splice(0, old.length, ...Array(u16(at('maxp') + 4)).keys());
      glyphs.splice(0, glyphs.length, ...old.map((g) => kept.get(g) ?? new Uint8Array()));
    }
    const padded = glyphs.map((g) => g.length + 3 & ~3), places = padded.reduce((all, size) => { all.push(all.at(-1) + size); return all; }, [0]);
    const wide = u16(at('hhea') + 34);
    const out = [
      ...(whole ? ['GDEF', 'GPOS', 'GSUB'].filter((t) => tables.has(t)).map((t) => [t, copy(t)]) : []),
      ...(tables.has('OS/2') ? [['OS/2', copy('OS/2')]] : []),
      ['cmap', make(28 + pairs.length * 12, (v) => {
        v.setUint16(2, 1); v.setUint16(4, 3); v.setUint16(6, 10); v.setUint32(8, 12); v.setUint16(12, 12); v.setUint32(16, 16 + pairs.length * 12); v.setUint32(24, pairs.length);
        pairs.forEach(([code, g], i) => { v.setUint32(28 + i * 12, code); v.setUint32(32 + i * 12, code); v.setUint32(36 + i * 12, g); });
      })],
      ['glyf', edit(new Uint8Array(places.at(-1)), (v) => glyphs.forEach((g, i) => new Uint8Array(v.buffer).set(g, places[i])))],
      ['head', edit(copy('head'), (v) => v.setUint16(50, 1))],
      ['hhea', edit(copy('hhea'), (v) => v.setUint16(34, old.length))],
      ['hmtx', make(old.length * 4, (v) => old.forEach((g, i) => {
        v.setUint16(i * 4, u16(at('hmtx') + Math.min(g, wide - 1) * 4));
        v.setUint16(i * 4 + 2, u16(at('hmtx') + (g < wide ? g * 4 + 2 : wide * 4 + (g - wide) * 2)));
      }))],
      ...(whole && tables.has('kern') ? [['kern', copy('kern')]] : []),
      ['loca', make(places.length * 4, (v) => places.forEach((o, i) => v.setUint32(i * 4, o)))],
      ['maxp', edit(copy('maxp'), (v) => v.setUint16(4, old.length))],
      // The names hold the copyright and the licence, so they stay with the outlines.
      ...(tables.has('name') ? [['name', copy('name')]] : []),
      ['post', make(32, (v) => v.setUint32(0, 0x00030000))],
    ];
    let end = 12 + out.length * 16;
    const starting = out.map(([, bytes]) => { const o = end; end += bytes.length + 3 & ~3; return o; });
    return make(end, (v) => {
      const power = Math.floor(Math.log2(out.length));
      v.setUint32(0, 0x00010000); v.setUint16(4, out.length); v.setUint16(6, 16 << power); v.setUint16(8, power); v.setUint16(10, (out.length << 4) - (16 << power));
      out.forEach(([name, bytes], i) => {
        const r = 12 + i * 16;
        [...name].forEach((c, k) => v.setUint8(r + k, c.charCodeAt(0)));
        v.setUint32(r + 8, starting[i]); v.setUint32(r + 12, bytes.length);
        new Uint8Array(v.buffer).set(bytes, starting[i]);
      });
    });
  }

  // Takes the glyphs that a font puts in the place of the ones in `have`: another form of a letter, the parts
  // of one, or several letters joined. These are the kinds 1, 2 and 4 of its substitution table.
  function joined(d, gsub, have, take) {
    const u16 = (o) => d.getUint16(o), list = (o, base = 0) => Array.from({ length: u16(o) }, (_, i) => base + u16(o + 2 + i * 2));
    const covered = (o) => u16(o) === 1 ? list(o + 2) : Array.from({ length: u16(o + 2) }, (_, i) => o + 4 + i * 6).flatMap((r) => Array.from({ length: u16(r + 2) - u16(r) + 1 }, (_, i) => u16(r) + i));
    const lookups = gsub + u16(gsub + 8), rules = [];
    for (const l of list(lookups, lookups)) for (const at of list(l + 4, l)) {
      // Kind 7 only points at a table that lies further away.
      const far = u16(l) === 7, kind = far ? u16(at + 2) : u16(l), t = far ? at + d.getUint32(at + 4) : at;
      if (![1, 2, 4].includes(kind)) continue;
      covered(t + u16(t + 2)).forEach((g, i) => {
        if (kind === 1) rules.push([[g], [u16(t) === 1 ? g + u16(t + 4) & 0xffff : u16(t + 6 + i * 2)]]);
        else if (kind === 2) rules.push([[g], list(t + u16(t + 6 + i * 2))]);
        else {
          const set = t + u16(t + 6 + i * 2);
          for (const o of list(set, set)) rules.push([[g, ...Array.from({ length: u16(o + 2) - 1 }, (_, k) => u16(o + 4 + k * 2))], [u16(o)]]);
        }
      });
    }
    for (let size = -1; size !== have.size;) {
      size = have.size;
      for (const [from, to] of rules) if (from.every((g) => have.has(g))) to.forEach(take);
    }
  }

  function nameOf(el) {
    const cls = [...el.classList].slice(0, 2).join('.');
    return el.getAttribute('data-name') || el.id || (el.tagName.toLowerCase() + (cls ? '.' + cls : ''));
  }
  function intersects(r, clip) {
    if (!clip) return true;
    return r.right > clip.left - 1 && r.left < clip.right + 1 && r.bottom > clip.top - 1 && r.top < clip.bottom + 1;
  }

  // ---- text ----------------------------------------------------------------------------
  // Consecutive text nodes of one element (a framework splits "1 of 1 online" into pieces) are one run of text.
  function textNodes(nodes, el, cs, ctx) {
    const raw = nodes.map((n) => n.data).join('');
    const at = []; nodes.forEach((n, k) => { for (let i = 0; i < n.data.length; i++) at.push([n, i]); });
    const ws = cs.whiteSpace;
    const keep = ws === 'pre' || ws === 'pre-wrap' || ws === 'break-spaces';
    if (!raw.trim()) return [];
    // Find the visual lines: group characters by their top edge.
    const range = document.createRange();
    const lines = [];
    // The design tool has no tab stops, so a tab becomes the spaces that take its room. In a font whose letters
    // have different widths no number of spaces does, so each part beside a tab gets its own place.
    const shown = raw.split(''), parts = [];
    let loose = false;
    if (keep && raw.includes('\t')) {
      const [space] = advances(cs, [' ']);
      for (let i = 0; i < raw.length; i++) if (raw[i] === '\t') {
        range.setStart(at[i][0], at[i][1]); range.setEnd(at[i][0], at[i][1] + 1);
        const { width } = range.getBoundingClientRect(), count = width && Math.max(1, Math.round(width / space));
        shown[i] = ' '.repeat(count);
        if (Math.abs(width - count * space) > 0.25) loose = true;
      }
    }
    // A character whose font the drawing cannot have is a picture, and the words beside it get their own places.
    const holes = pictured.size && pictured.get(lookOf(cs, el)), pictures = [], held = new Set();
    if (holes) for (const [c, i] of characters(raw)) if (holes.has(c)) {
      loose = true;
      range.setStart(at[i][0], at[i][1]); range.setEnd(at[i + c.length - 1][0], at[i + c.length - 1][1] + 1);
      const r = range.getBoundingClientRect(), last = pictures.at(-1), [space] = advances(cs, [' ']);
      for (let k = i; k < i + c.length; k++) { held.add(k); shown[k] = k === i ? HOLE.repeat(Math.max(1, Math.round(r.width / space))) : ''; }
      if (last && last.to === i && Math.abs(last.top - r.top) < 1 && r.left >= last.left) Object.assign(last, { to: i + c.length, text: last.text + c, right: r.right });
      else pictures.push({ to: i + c.length, text: c, left: r.left, right: r.right, top: r.top, bottom: r.bottom });
    }
    let wide, cur = null, part = null, space = null;
    for (let i = 0; i < raw.length; i++) {
      range.setStart(at[i][0], at[i][1]); range.setEnd(at[i][0], at[i][1] + 1);
      const rs = range.getClientRects();
      if (!rs.length) continue;
      const rc = rs[0];
      if (rc.width === 0 && rc.height === 0) continue;
      if (/\s/.test(raw[i]) && rc.width < 0.5 && cur) continue;
      // When an ellipsis displaces letters, Chromium returns the original
      // rectangle and a second one for each character it keeps, including spaces.
      const visible = rs.length === 2 && rs[1].top === rc.top && rs[1].left === rc.left && { end: i, right: rs[1].right };
      // The spaces around a run are not in its text, so they are not in its box either.
      if (!keep && /\s/.test(raw[i])) {
        if (visible && cur) cur.visible = visible;
        space = rc; space.node = at[i][0]; continue;
      }
      // The browser says where a letter starts in whole steps of 1/64 pixel and drops the rest. The room of a space before
      // the first letter is known more exactly, and the rest decides on which quarter of a pixel a letter is drawn.
      const before = space?.node === at[i][0] && Math.abs(space.top - rc.top) < 0.5 && space.width > 0 && space;
      space = null;
      if (!cur || rc.top > cur.top + rc.height * 0.5 || rc.bottom < cur.top + rc.height * 0.2) {
        const exact = before && before.left + (wide ??= advances(cs, [' '.repeat(256)])[0] / 256);
        cur = { start: i, end: i, left: exact > rc.left && exact < rc.left + 1 / 64 ? exact : rc.left, right: rc.right, top: rc.top, bottom: rc.bottom };
        lines.push(cur);
      } else {
        cur.end = i; cur.left = Math.min(cur.left, rc.left); cur.right = Math.max(cur.right, rc.right);
        cur.top = Math.min(cur.top, rc.top); cur.bottom = Math.max(cur.bottom, rc.bottom);
      }
      if (visible) cur.visible = visible;
      if (!loose) continue;
      if (raw[i] === '\t' || held.has(i)) part = null;
      else if (part?.line === cur) { part.end = i; part.right = rc.right; part.top = Math.min(part.top, rc.top); part.bottom = Math.max(part.bottom, rc.bottom); }
      else parts.push(part = { line: cur, start: i, end: i, left: rc.left, right: rc.right, top: rc.top, bottom: rc.bottom });
    }
    if (!lines.length) return [];
    const tt = cs.textTransform;
    const fix = (s) => {
      s = keep ? s : s.replace(/\s+/g, ' ').trim();
      if (tt === 'uppercase') s = s.toUpperCase(); else if (tt === 'lowercase') s = s.toLowerCase(); else if (tt === 'capitalize') s = s.replace(/\b\w/g, (c) => c.toUpperCase());
      return s;
    };
    // Words beside a link or a code box can start in the middle of a line, so each line gets its own place.
    const pieces = parts.filter((p) => raw.slice(p.start, p.end + 1).trim());
    const apart = loose || lines.length > 1 && !(keep && lines.every((l) => l.left === lines[0].left)) &&
      (cs.display === 'inline' || [...el.children].some((n) => getComputedStyle(n).display.startsWith('inline') && n.getClientRects().length));
    const extra = el.closest('[data-uic-extra]') && { extra: true };
    if (apart) {
      // A component property needs the text in one piece, so the first line remembers it.
      const [whole] = textLines(shown, lines.slice(), el, cs, fix);
      if (held.size) whole.value = raw;
      // Nothing but pictures: the text shows only spaces, and it stays when a property needs it.
      const blank = held.size && !pieces.length;
      if (blank) Object.assign(whole, { blank: true, trunc: false, align: 'left', ls: cs.letterSpacing === 'normal' ? 0 : parseFloat(cs.letterSpacing), w: Math.max(...advances(cs, whole.text.split('\n'))) });
      return [...(blank ? [{ ...whole, ...extra }] : []), ...(loose ? pieces : lines).map((l, i, all) => ({ ...textLines(shown, [l], el, cs, fix)[0], ...(i ? { extra: true } : { whole, parts: all.length }), ...extra })),
        ...pictures.filter((p) => p.right > p.left).map((p) => pictureOf(ctx.owner ?? el, p))];
    }
    const layers = textLines(shown, lines, el, cs, fix).map((n) => ({ ...n, ...extra }));
    // The width of the glyphs changes with the words. Measure the room
    // separately, even when the drawing omits the containing element.
    const [label] = layers;
    if (ctx.locators && !el.children.length && layers.length === 1 && label.lines === 1 && !label.trunc &&
        label.align === 'left' && !label.scale && cs.direction === 'ltr' && cs.writingMode === 'horizontal-tb' &&
        el.scrollWidth <= el.clientWidth && el.scrollHeight <= el.clientHeight) {
      const edge = el.getBoundingClientRect().right - parseFloat(cs.paddingRight) - parseFloat(cs.borderRightWidth);
      const room = Math.min(edge,ctx.clip?.right ?? edge) + scrollX - label.ax;
      const visible = !ctx.clip || label.ax >= ctx.clip.left + scrollX && label.ay >= ctx.clip.top + scrollY &&
        label.ay + label.h <= ctx.clip.bottom + scrollY;
      if (visible && room >= label.w) label.room = P(room);
    }
    return layers;
  }
  // An instance shows the texts of its properties. A character that must be a picture is a space in such a text,
  // and its picture lies over the instance.
  function instanceTexts(el, inst, ctx) {
    const shown = {}, pictures = [];
    for (const n of [el, ...el.querySelectorAll('*')]) {
      if (n.closest('svg') || !Element.prototype.checkVisibility.call(n)) continue;
      const cs = getComputedStyle(n), control = /^(INPUT|TEXTAREA|SELECT)$/.test(n.tagName), own = [...n.childNodes].filter((c) => c.nodeType === 3);
      const runs = own.reduce((all, c) => { if (all.at(-1)?.at(-1) === c.previousSibling && c.previousSibling) all.at(-1).push(c); else all.push([c]); return all; }, []);
      const typed = control && !/^(checkbox|radio|range|file|hidden|button|submit|password)$/.test(n.type) && (n.tagName === 'SELECT' ? n.selectedOptions[0]?.textContent : n.value || n.placeholder);
      if (typed) record(cs, n, typed);
      if (!control) for (const run of runs) if (run.some((c) => c.data.trim())) record(cs, n, run.map((c) => c.data).join(''));
      if (!pictured.size) continue;
      for (const layers of control ? [formText(n, cs)] : runs.map((run) => textNodes(run, n, cs, ctx))) {
        const found = layers.filter((l) => l.letters), text = layers.find((l) => l.t === 'text'), whole = text?.whole ?? text;
        const props = found.length ? Object.keys(inst.text || {}).filter((k) => plain(inst.text[k]) === plain(whole.value)) : [];
        for (const k of props) shown[k] = whole.text.replaceAll('\n', ' ');
        if (props.length) pictures.push(...found.map((l) => ({ ...l, absolute: true, letters: { ...l.letters, over: true } })));
      }
    }
    return [{ ...(pictures.length && { shown }) }, pictures];
  }
  // The picture of a few characters of an element. `raster` takes it from the page.
  function pictureOf(el, { text, left, right, top, bottom }) {
    const id = el.getAttribute('data-uic-text') ?? 'uic' + (++counter);
    if (!el.hasAttribute('data-uic-text')) mark(el, 'data-uic-text', id);
    return { t: 'frame', name: text, ...abs({ left, top, width: right - left, height: bottom - top }), children: [], absolute: false, bg: null, raster: id, letters: { left: left + scrollX, top: top + scrollY, right: right + scrollX, bottom: bottom + scrollY }, substitute: true,
      shadow: null, radius: null, border: null, opacity: 1, clip: false, layout: null };
  }
  function textLines(shown, lines, el, cs, fix) {
    const drawn = face(cs.fontFamily.split(',')[0].trim().replace(/^["']|["']$/g, ''), cs.fontWeight);
    const zoom = el.currentCSSZoom ?? 1;
    ascent(cs, drawn.font, drawn.weight, parseFloat(cs.fontSize) * zoom, scaleOf(el) / zoom);
    const pitch = parseFloat(cs.lineHeight);
    // An empty line has no letters to measure, only the distance between its neighbours.
    if (/^(pre|break)/.test(cs.whiteSpace) && pitch) for (let i = lines.length - 1; i > 0; i--) {
      const empty = Math.round((lines[i].top - lines[i - 1].top) / pitch) - 1;
      for (let k = 0; k < empty; k++) lines.splice(i, 0, { ...lines[i], start: 0, end: -1, right: lines[i].left, visible: false });
    }
    // A range also sees the lines hidden by a clamp. Chromium shapes the ellipsis
    // separately, so that the last letter cannot kern against it.
    const clamp = parseInt(cs.webkitLineClamp, 10), scale = scaleOf(el);
    let value, mark;
    if (clamp > 0 && clamp < lines.length && cs.webkitBoxOrient === 'vertical' && ['flow-root', 'inline-block'].includes(cs.display)) {
      value = fix(shown.join(''));
      lines.length = clamp;
      const last = lines.at(-1);
      if (last.visible) lines[clamp - 1] = { ...last, ...last.visible };
      mark = { ax: lines.at(-1).right + scrollX, w: advances(cs, ['…'])[0] * scale };
      record(cs, el, '…');
    }
    const text = lines.map((l) => fix(shown.slice(l.start, l.end + 1).join(''))).join('\n').replaceAll(HOLE, '\u00a0');
    record(cs, el, text);
    const left = Math.min(...lines.map((l) => l.left));
    const right = Math.max(...lines.map((l) => l.right));
    const top = lines[0].top, bottom = lines[lines.length - 1].bottom;
    // The letters of a scaled box are as large as the browser draws them.
    const size = parseFloat(cs.fontSize) * scale;
    const contentH = (bottom - top) / lines.length;
    // The browser counts in steps of 1/64 pixel and drops the rest, so its lines are a little closer than
    // the style says. Over many lines that is a whole pixel, so the distance is measured.
    const styled = cs.lineHeight === 'normal' ? contentH : Math.floor(parseFloat(cs.lineHeight) * 64) / 64 * scale;
    const pace = lines.length > 1 && lines.at(-1).end >= 0 ? (lines.at(-1).top - lines[0].top) / (lines.length - 1) : styled;
    const lh = Math.abs(pace - styled) < 0.5 ? pace : styled;
    // The line box is centred on the glyph box of the first line.
    const lineTop = lines[0].top + (lines[0].bottom - lines[0].top - lh) / 2;
    const families = cs.fontFamily.split(',').map((f) => f.trim().replace(/^["']|["']$/g, ''));
    // Text the browser cut with an ellipsis (text-overflow on the element or an ancestor that clips) is cut the same way in the design:
    // the full text keeps its width up to the clip edge, and the design tool draws the ellipsis.
    let trunc = false, tw = right - left;
    if (lines.length === 1 && !mark) {
      for (let a = el, k = 0; a && k < 4; a = a.parentElement, k++) {
        const ac = getComputedStyle(a);
        if (ac.textOverflow === 'ellipsis' && ac.overflowX !== 'visible' && a.scrollWidth > a.clientWidth + 0.5) {
          const ar = a.getBoundingClientRect(), edge = ar.right - parseFloat(ac.paddingRight) - parseFloat(ac.borderRightWidth || 0);
          if (left < edge && right > edge + 1.5) {
            trunc = true;
            tw = edge - left;
            // The editor fits a whole number of pixels. Round down if the visible
            // prefix and the mark fit, or the next letter could slip in.
            // It fits a scaled text before the scaling, again in whole pixels.
            const end = lines[0].visible?.right, [across] = transformed(el);
            if (end != null && !Number.isInteger(tw) && end - left + advances(cs, ['…'])[0] * scale <= Math.floor(Math.floor(tw) / across) * across) tw = Math.floor(tw);
          }
          break;
        }
      }
    }
    // The browser rounds glyph advances to whole pixels on Linux; the design tool uses fractional ones. The difference is spread over the
    // letters as letter spacing, so one-line text has the width the browser drew. Only small differences are corrected.
    let lsAdd = 0;
    if (lines.length === 1 && !trunc && text.length > 1) {
      const [geo] = advances(cs, [text]);
      const diff = (right - left) - geo * scale;
      if (Math.abs(diff) >= 0.5 && Math.abs(diff) <= 0.06 * (right - left)) lsAdd = diff / text.length;
    }
    const layer = {
      trunc,
      t: 'text', name: text.length > 24 ? text.slice(0, 24) + '…' : text, text,
      ax: left + scrollX, ay: lineTop + scrollY, w: tw, h: lh * lines.length, lines: lines.length,
      ...face(families[0], cs.fontWeight), families, size, ...(scale !== 1 && { scale }), italic: cs.fontStyle === 'italic',
      lh: P(lh), ls: P((cs.letterSpacing === 'normal' ? 0 : parseFloat(cs.letterSpacing) * scale) + lsAdd),
      color: color(cs.webkitTextFillColor) || '#00000000', align: cs.textAlign === 'start' ? 'left' : cs.textAlign,
      ...decoration(el, cs, size, scale), features: features(cs),
    };
    if (!mark) return [layer];
    return [{ ...layer, value }, { ...layer, ...mark, text: '…', name: 'ellipsis', extra: true, absolute: true,
      ay: layer.ay + (lines.length - 1) * lh, lines: 1, h: lh, align: 'left' }];
  }
  // A link's line belongs to the link, also under a word that has its own element inside it.
  function decoration(el, cs, size, scale = 1) {
    let from = cs;
    for (let a = el; from.textDecorationLine === 'none' && getComputedStyle(a).display === 'inline' && a.parentElement; from = getComputedStyle(a)) a = a.parentElement;
    const deco = from.textDecorationLine;
    if (!deco || deco === 'none') return { deco: null };
    // Chromium's own rule: the whole pixels in a tenth of the letters' size, and half of that tenth below the baseline.
    const px = (value, otherwise) => Number.isFinite(parseFloat(value)) ? parseFloat(value) * scale : otherwise;
    const wide = px(from.textDecorationThickness, size / 10), dotted = from.textDecorationStyle === 'dotted' && deco.includes('underline'), thick = dotted ? Math.max(1, wide) : Math.max(1, Math.floor(wide));
    const line = color(from.textDecorationColor);
    return { deco, decoWidth: thick, decoOffset: px(from.textUnderlineOffset, Math.max(1, Math.ceil(wide / 2))), ...(dotted && { decoStyle: 'dotted' }),
      ...(line && line !== color(cs.webkitTextFillColor) && { decoColor: line }) };
  }

  // Some fields keep room at their end for a small button of the browser, which can be invisible. No style says how
  // much, so a long number is wider in a copy of the field than in a plain field.
  function buttonRoom(el, cs) {
    if (el.tagName !== 'INPUT' || !['search', 'number'].includes(el.type) && !el.list) return 0;
    const copy = el.cloneNode();
    for (const name of ['id', 'name', 'autofocus', 'placeholder']) copy.removeAttribute(name);
    for (const [name, value] of [['position', 'absolute'], ['visibility', 'hidden'], ['width', '50px'], ['padding', '0'], ['font', cs.font]]) copy.style.setProperty(name, value, 'important');
    el.after(copy);
    try {
      copy.value = '1'.repeat(99);
      const wide = copy.scrollWidth;
      copy.removeAttribute('list');
      copy.type = 'text';
      return Math.max(0, wide - copy.scrollWidth);
    } finally { copy.remove(); }
  }
  // The browser itself draws the mark that empties a search field, over a field with text that has the focus or the pointer.
  // A script can read neither its place nor whether the page hides it, so the picture is cut to what it shows.
  function clearMark(el, r) {
    if (el.tagName !== 'INPUT' || el.type !== 'search' || !el.value || !el.matches(':enabled:read-write:is(:focus, :hover)')) return [];
    const picture = pictureOf(el, { text: 'clear', left: r.left, right: r.right, top: r.top, bottom: r.bottom });
    return [{ ...picture, absolute: true, letters: { ...picture.letters, sign: true } }];
  }
  function formText(el, cs, measuring) {
    // The text of an input, textarea or select is not a text node: read its value, or its placeholder.
    const tag = el.tagName;
    let text = '', col = cs.webkitTextFillColor;
    if (tag === 'SELECT') text = el.selectedOptions[0]?.textContent || '';
    else if (tag === 'INPUT' && ['checkbox', 'radio', 'range', 'file', 'hidden', 'button', 'submit'].includes(el.type)) return [];
    else {
      text = el.type === 'password' && el.value ? '•'.repeat(el.value.length) : el.value;
      if (!text && el.placeholder) { text = el.placeholder; col = getComputedStyle(el, '::placeholder').webkitTextFillColor; }
    }
    const r = el.getBoundingClientRect(), size = parseFloat(cs.fontSize), side = (name) => parseFloat(cs['padding' + name]) + parseFloat(cs['border' + name + 'Width']);
    // The browser keeps its own room around the text of a list that it draws itself.
    const room = tag === 'SELECT' && cs.appearance !== 'none' ? 4 : 0;
    const button = buttonRoom(el, cs), left = r.left + side('Left') + room + (cs.direction === 'rtl' ? button : 0), top = r.top + side('Top'), width = r.width - side('Left') - side('Right') - button, height = r.height - side('Top') - side('Bottom');
    // A script cannot see the letters inside a control. The same text in a box of the same style can be measured.
    const box = document.createElement('div');
    box.style.cssText = 'all:initial;position:absolute;left:0;top:0;text-rendering:geometricPrecision';
    for (const name of ['font-family', 'font-size', 'font-weight', 'font-style', 'font-stretch', 'font-variation-settings', 'font-feature-settings', 'font-kerning', 'font-variant-numeric', 'font-variant-ligatures',
      'letter-spacing', 'word-spacing', 'line-height', 'text-align', 'text-transform', 'text-indent', 'tab-size', 'overflow-wrap', 'word-break']) box.style.setProperty(name, cs.getPropertyValue(name));
    box.style.color = col;
    box.style.width = width + 'px';
    box.style.whiteSpace = tag === 'TEXTAREA' ? cs.whiteSpace : 'pre';
    box.textContent = text || 'x';
    document.body.append(box);
    try {
      const at = box.getBoundingClientRect();
      box.style.left = left - at.left + 'px';
      box.style.top = (tag === 'TEXTAREA' ? top - el.scrollTop : top + (height - at.height) / 2) - at.top + 'px';
      const [n, ...more] = textNodes([box.firstChild], box, getComputedStyle(box), { owner: el });
      if (!n) return [];
      // An input with a height of its own ignores its line height: the browser centres the letters themselves.
      const down = tag === 'INPUT' && String(el.computedStyleMap().get('height')) !== 'auto' ? top + (height - n.h) / 2 + scrollY - n.ay : 0;
      for (const part of [n, ...more]) {
        part.ay += down;
        if (part.letters) { part.letters.top += down; part.letters.bottom += down; }
        if (part.whole) part.whole.ay += down;
      }
      if (!text) Object.assign(n, { name: 'value', text: '', w: 0 });
      const all = [n.t === 'text' ? { ...n, prop: 'Value' } : n, ...more];
      // The browser cuts the text of a field of one line at the padding, and the field itself cuts it at the border. So
      // a text that is too long lies in a frame. The measures of a placed field say where that frame would be.
      const cut = { ax: left + scrollX, ay: r.top + parseFloat(cs.borderTopWidth) + scrollY, w: Math.max(0, width), h: r.height - parseFloat(cs.borderTopWidth) - parseFloat(cs.borderBottomWidth) };
      if (tag === 'TEXTAREA' || n.t !== 'text') return all;
      if (measuring) return [{ ...all[0], cut }, ...more];
      if (n.ax >= cut.ax - 0.5 && n.ax + n.w <= cut.ax + cut.w + 0.5) return all;
      return [{ t: 'frame', name: 'cut', ...cut, children: all.map((k) => ({ ...k, absolute: true })), absolute: false, bg: null, raster: null, shadow: null, radius: null, border: null, opacity: 1, clip: true, layout: null }];
    } finally { box.remove(); }
  }

  // ---- svg icons -----------------------------------------------------------------------
  // A path whose arcs are curves of at most a third of a circle, which is how the browser cuts an
  // arc. The design tool cuts it into other pieces, and their edges then have other pixels.
  function curves(d) {
    const number = '[-+]?(?:\\d*\\.\\d+|\\d+\\.?)(?:e[-+]?\\d+)?', gap = '[\\s,]*';
    const arc = new RegExp([number, number, number, '[01]', '[01]', number, number].map(v => `(${v})`).join(gap), 'gi');
    const plain = new RegExp(number, 'gi'), size = { m: 2, l: 2, t: 2, h: 1, v: 1, s: 4, q: 4, c: 6 };
    let x = 0, y = 0, x0 = 0, y0 = 0, after = false, out = '';
    for (const [, name, rest] of d.matchAll(/([a-df-z])([^a-df-z]*)/gi)) {
      const key = name.toLowerCase(), own = name === key;
      if (key === 'z') { x = x0; y = y0; out += name; after = false; continue; }
      if (key === 'a') {
        for (const values of rest.matchAll(arc)) {
          let [rx, ry, turn, large, sweep, u, v] = values.slice(1).map(Number);
          if (own) { u += x; v += y; }
          rx = Math.abs(rx); ry = Math.abs(ry); turn *= Math.PI / 180;
          if (!rx || !ry) out += `L${u} ${v}`;
          else if (u !== x || v !== y) {
            const cos = Math.cos(turn), sin = Math.sin(turn), dx = (x - u) / 2, dy = (y - v) / 2;
            const p = cos * dx + sin * dy, q = cos * dy - sin * dx, grow = Math.sqrt(Math.max(1, (p / rx) ** 2 + (q / ry) ** 2));
            rx *= grow; ry *= grow;
            const k = (large === sweep ? -1 : 1) * Math.sqrt(Math.max(0, (rx * ry) ** 2 / ((rx * q) ** 2 + (ry * p) ** 2) - 1));
            const cx = k * rx * q / ry, cy = -k * ry * p / rx, mx = cos * cx - sin * cy + (x + u) / 2, my = sin * cx + cos * cy + (y + v) / 2;
            let from = Math.atan2((q - cy) / ry, (p - cx) / rx), all = Math.atan2((-q - cy) / ry, (-p - cx) / rx) - from;
            if (sweep && all < 0) all += 2 * Math.PI; else if (!sweep && all > 0) all -= 2 * Math.PI;
            const pieces = Math.max(1, Math.ceil(Math.abs(all) / (2 * Math.PI / 3) - 1e-7)), step = all / pieces, t = 4 / 3 * Math.tan(step / 4);
            const at = (a, b) => [mx + cos * rx * a - sin * ry * b, my + sin * rx * a + cos * ry * b].map(P).join(' ');
            for (let i = 0; i < pieces; i++) {
              const a = from + i * step, b = a + step;
              out += `C${at(Math.cos(a) - t * Math.sin(a), Math.sin(a) + t * Math.cos(a))} ${at(Math.cos(b) + t * Math.sin(b), Math.sin(b) - t * Math.cos(b))} ${i === pieces - 1 ? `${u} ${v}` : at(Math.cos(b), Math.sin(b))}`;
            }
          }
          x = u; y = v;
        }
        after = true;
        continue;
      }
      const values = (rest.match(plain) || []).map(Number);
      let text = name + rest;
      // A smooth curve after an arc has nothing to continue, and after a curve it would.
      if (after && key === 's') text = `${own ? 'c' : 'C'}${own ? '0 0' : `${x} ${y}`} ${values.slice(0, 4).join(' ')}${values.length > 4 ? name + values.slice(4).join(' ') : ''}`;
      if (after && key === 't') text = `${own ? 'l' : 'L'}${values.slice(0, 2).join(' ')}${values.length > 2 ? name + values.slice(2).join(' ') : ''}`;
      out += text;
      after = false;
      for (let i = 0; i + size[key] <= values.length; i += size[key]) {
        const [a, b] = values.slice(i + size[key] - 2 + (size[key] === 1), i + size[key]);
        if (key === 'h') x = own ? x + a : a;
        else if (key === 'v') y = own ? y + a : a;
        else { x = own ? x + a : a; y = own ? y + b : b; }
        if (key === 'm' && !i) { x0 = x; y0 = y; }
      }
    }
    return out;
  }
  // The design tool drops the dashes of an icon's line, and a gauge that is one long dash would become a
  // full ring. Every dash becomes a line of its own, as a path.
  function dashes(el, s) {
    if (!el.getTotalLength || s.strokeDasharray === 'none' || s.stroke === 'none') return null;
    const all = el.getTotalLength(), scale = el.pathLength?.baseVal > 0 ? all / el.pathLength.baseVal : 1;
    let parts = s.strokeDasharray.split(/[\s,]+/).map((v) => parseFloat(v) * scale);
    if (!all || parts.some((v) => !(v >= 0)) || !parts.some((v) => v > 0)) return null;
    if (parts.length % 2) parts = [...parts, ...parts];
    const turn = parts.reduce((a, b) => a + b, 0), circle = el.tagName === 'circle', r = circle && el.r.baseVal.value;
    if (all / turn > 500) return null;
    const point = (at) => { const p = el.getPointAtLength(at); return `${P(p.x)} ${P(p.y)}`; };
    let out = '', at = -((((parseFloat(s.strokeDashoffset) || 0) * scale) % turn + turn) % turn);
    for (let i = 0; at < all; at += parts[i++ % parts.length]) {
      const from = Math.max(0, at), to = Math.min(all, at + parts[i % parts.length]);
      if (i % 2 || to < from || at + parts[i % parts.length] < 0) continue;
      if (circle) {
        const cx = el.cx.baseVal.value, cy = el.cy.baseVal.value, on = (v) => `${P(cx + r * Math.cos(v / r))} ${P(cy + r * Math.sin(v / r))}`;
        out += `M${on(from)}`;
        for (let k = 1; k <= 3; k++) out += `A${r} ${r} 0 0 1 ${on(from + (to - from) * k / 3)}`;
      } else {
        const steps = Math.max(1, Math.ceil((to - from) * 2));
        out += `M${point(from)}`;
        for (let k = 1; k <= steps; k++) out += `L${point(from + (to - from) * k / steps)}`;
      }
    }
    return out;
  }
  // A gradient of an icon as the browser paints it on one shape: its line or circle in the pixels of the icon,
  // and its stops with their final colours. Null for another kind of paint.
  function gradientOf(shape, paint, svg, scale, [dx, dy]) {
    const own = document.getElementById(/^url\("?#(.+?)"?\)/.exec(paint)?.[1]), chain = [];
    for (let g = own; g && !chain.includes(g); g = document.getElementById(g.href.baseVal.slice(1))) {
      if (!/^(linear|radial)Gradient$/.test(g.tagName)) return null;
      chain.push(g);
    }
    const from = (name) => chain.find((g) => g.hasAttribute(name)) ?? own, stops = chain.map((g) => [...g.children].filter((n) => n.tagName === 'stop')).find((list) => list.length);
    if (!stops || from('spreadMethod').spreadMethod.baseVal > 1) return null;
    const box = from('gradientUnits').gradientUnits.baseVal === 2 && shape.getBBox();
    if (box && !(box.width && box.height) || !shape.getScreenCTM()) return null;
    // A part of the shape's box can be written as a percentage, whose own value would be a part of the window.
    const at = (name) => { const { baseVal: v } = from(name)[name]; return !box ? v.value : v.unitType === 2 ? v.valueInSpecifiedUnits / 100 : v.valueInSpecifiedUnits; };
    const view = svg.viewBox.baseVal, m = new DOMMatrix([scale, 0, 0, scale, dx - (view?.x ?? 0) * scale, dy - (view?.y ?? 0) * scale])
      .multiply(svg.getScreenCTM().inverse().multiply(shape.getScreenCTM()));
    if (box) m.multiplySelf(new DOMMatrix([box.width, 0, 0, box.height, box.x, box.y]));
    const turned = from('gradientTransform').cloneNode().gradientTransform.baseVal.consolidate();
    if (turned) m.multiplySelf(turned.matrix);
    const linear = own.tagName === 'linearGradient', [x, y] = linear ? [at('x1'), at('y1')] : [at('cx'), at('cy')];
    const [u, v] = linear ? [at('x2') - x, at('y2') - y] : [at('r'), 0];
    // Where it starts, where it ends, and a step of the same length to its side.
    const points = [[x, y], [x + u, y + v], [x - v, y + u]].map(([a, b]) => { const p = m.transformPoint({ x: a, y: b }); return [P(p.x), P(p.y)]; });
    return { linear, points, stops: stops.map((s) => { const c = getComputedStyle(s); return { at: P(s.offset.baseVal), color: color(c.stopColor) ?? '#00000000', opacity: +c.stopOpacity }; }) };
  }
  // The colour that a mark takes from its line. When the line has the colour of its text, the browser gives the mark the
  // colour of the text around the mark instead, and this is then empty.
  function own(shape, s, name) {
    const paint = s[name], style = shape.getAttribute('style');
    if (paint !== s.color) return paint;
    try {
      shape.style.setProperty('color', paint === 'rgb(1, 2, 3)' ? '#000' : 'rgb(1, 2, 3)', 'important');
      return s[name] === paint ? paint : undefined;
    } finally { style === null ? shape.removeAttribute('style') : shape.setAttribute('style', style); }
  }
  // The marks at the start and at the end of a line, such as an arrow: the shapes of each, and the matrix that puts them there.
  function arrows(shape, s) {
    const all = shape.getTotalLength?.();
    if (!(all > 0)) return [];
    return [['markerStart', 0], ['markerEnd', all]].flatMap(([name, at]) => {
      const mark = document.getElementById(/^url\("?#(.+?)"?\)/.exec(s[name])?.[1]);
      if (mark?.tagName !== 'marker') return [];
      const step = Math.min(0.1, all / 100), end = shape.getPointAtLength(at), from = shape.getPointAtLength(at ? at - step : 0), to = shape.getPointAtLength(at || step);
      const turned = mark.orientType.baseVal === 2 ? mark.orientAngle.baseVal.value : Math.atan2(to.y - from.y, to.x - from.x) * 180 / Math.PI + (!at && mark.getAttribute('orient') === 'auto-start-reverse' ? 180 : 0);
      const view = mark.viewBox.baseVal, [w, h] = [mark.markerWidth.baseVal.value, mark.markerHeight.baseVal.value], unit = mark.markerUnits.baseVal === 2 ? parseFloat(s.strokeWidth) : 1;
      const m = new DOMMatrix().translate(end.x, end.y).rotate(turned).scale(unit * (view?.width && view.height ? Math.min(w / view.width, h / view.height) : 1)).translate(-mark.refX.baseVal.value, -mark.refY.baseVal.value);
      return [{ matrix: `matrix(${[m.a, m.b, m.c, m.d, m.e, m.f].map(P).join(' ')})`, parts: [...mark.children].map((src) => ({ src, dst: src.cloneNode(true) })) }];
    });
  }
  function svgSpec(el, cs) {
    const r = el.getBoundingClientRect(), gradients = [], view = el.viewBox.baseVal;
    // The browser fits the shapes into the box without its padding. A larger view box leaves the same room around them.
    const [top, right, bottom, left] = ['Top', 'Right', 'Bottom', 'Left'].map((side) => parseFloat(cs['padding' + side]) || 0), [across, down] = scalesOf(el);
    const inner = r.width - (left + right) * across, padded = view?.width && (top || right || bottom || left) && inner > 0;
    const scale = view?.width ? (padded ? inner : r.width) / view.width : 1;
    const clone = el.cloneNode(true), cut = [], heads = [];
    const resolve = (src, dst, line) => {
      const s = getComputedStyle(src);
      // The design tool does not read how strong a shape or its group is shown. So its line and its fill become weaker.
      let faint = line?.faint ?? 1;
      for (let n = src; n && n !== el && n.tagName !== 'marker'; n = n.parentElement) faint *= +getComputedStyle(n).opacity;
      for (const a of ['stroke', 'fill']) {
        // The painted colour may come from the style sheet, and an attribute may name the text colour.
        const paint = /^context-/.test(s[a]) && line ? line[s[a] === 'context-fill' ? 'fill' : 'stroke'] ?? s.color : s[a];
        if (paint && !paint.startsWith('url')) dst.setAttribute(a, paint === 'none' ? 'none' : color(paint) || 'none');
        // The design tool reads one colour here. It is the number of a gradient, which then takes its place.
        const gradient = src.getTotalLength && paint?.startsWith('url') && gradientOf(src, paint, el, scale, padded ? [left * across, top * down] : [0, 0]);
        if (gradient) {
          gradients.push({ ...gradient, opacity: P(faint * +s[a + 'Opacity']) });
          dst.setAttribute(a, '#' + gradients.length.toString(16).padStart(6, '0'));
        }
        // It does not read the strength of a line or of a mark at its end either, so a weak one gets its colour in the same way.
        const plain = (a === 'stroke' || line) && src.getTotalLength && /^#[0-9a-f]{6,8}$/i.exec(gradient ? '' : dst.getAttribute(a) || '')?.[0], strength = faint * +s[a + 'Opacity'];
        if (plain && strength < 1) {
          const alpha = Math.round(strength * (plain.length > 7 ? parseInt(plain.slice(7), 16) : 255));
          gradients.push({ color: plain.slice(0, 7) + alpha.toString(16).padStart(2, '0') });
          dst.setAttribute(a, '#' + gradients.length.toString(16).padStart(6, '0'));
        }
      }
      for (const a of ['stroke-width', 'stroke-linecap', 'stroke-linejoin', 'fill-opacity', 'stroke-opacity']) {
        const value = s.getPropertyValue(a), initial = { 'stroke-width': '1px', 'stroke-linecap': 'butt', 'stroke-linejoin': 'miter' }[a] ?? '1';
        if (value && (value !== initial || dst.hasAttribute(a))) dst.setAttribute(a, value.replace(/px$/, ''));
      }
      if (src !== el) dst.removeAttribute('opacity');
      if (src.getTotalLength && faint < 1) dst.setAttribute('fill-opacity', P(faint * +s.fillOpacity));
      const lines = dashes(src, s);
      if (lines !== null) cut.push([dst, lines]);
      // The parts of a mark take its style over, but the browser draws no marks on them.
      if (!src.closest('marker')) for (const head of arrows(src, s)) {
        head.parts.forEach((part) => resolve(part.src, part.dst, { fill: own(src, s, 'fill'), stroke: own(src, s, 'stroke'), faint }));
        heads.push([dst, head]);
      }
      [...src.children].forEach((c, i) => dst.children[i] && resolve(c, dst.children[i], line));
      // A nested icon has its own viewport. Keep its transform local so the editor
      // cannot take its view box for the view box of the whole drawing.
      if (src !== el && src instanceof SVGSVGElement) {
        const parent = src.parentElement.getScreenCTM?.(), child = src.getScreenCTM();
        if (!parent || !child || parent.a * parent.d === parent.b * parent.c) return;
        const m = parent.inverse().multiply(child);
        const group = document.createElementNS('http://www.w3.org/2000/svg', 'g');
        group.setAttribute('transform', `matrix(${m.a} ${m.b} ${m.c} ${m.d} ${m.e} ${m.f})`);
        if (getComputedStyle(src).display !== 'none') group.append(...dst.childNodes);
        dst.replaceWith(group);
      }
    };
    resolve(el, clone);
    // The design tool does not know the marks at the ends of a line, so they become shapes of the icon.
    for (const [shape, { matrix, parts }] of heads) {
      const g = document.createElementNS('http://www.w3.org/2000/svg', 'g');
      g.setAttribute('transform', [shape.getAttribute('transform'), matrix].filter(Boolean).join(' '));
      g.append(...parts.map((part) => part.dst));
      shape.after(g);
    }
    clone.querySelectorAll('marker').forEach((n) => n.remove());
    for (const [shape, d] of cut) {
      const line = document.createElementNS('http://www.w3.org/2000/svg', 'path');
      for (const { name, value } of shape.attributes) if (/^(stroke(-width|-linecap|-linejoin|-opacity)?|opacity|transform)$/.test(name)) line.setAttribute(name, value);
      line.setAttribute('fill', 'none');
      line.setAttribute('d', d);
      if (d) shape.after(line);
      if (shape.getAttribute('fill') === 'none') shape.remove();
      else shape.setAttribute('stroke', 'none');
    }
    for (const path of clone.querySelectorAll('path[d]')) if (/a/i.test(path.getAttribute('d'))) path.setAttribute('d', curves(path.getAttribute('d')));
    // Titles and descriptions do not paint. Keep the shapes editable when these are the only extra parts.
    clone.querySelectorAll('title, desc').forEach(n => n.remove());
    // The design tool forgets the size of an icon at a group whose transform is empty.
    clone.querySelectorAll('[transform=""]').forEach((n) => n.removeAttribute('transform'));
    if (gradients.length) clone.querySelectorAll('linearGradient, radialGradient').forEach((g) => g.remove());
    for (const a of ['class', 'aria-hidden', 'role', 'style', 'data-uic']) clone.removeAttribute(a);
    for (const a of ['stroke', 'fill']) {
      if (clone.getAttribute(a) === 'currentColor') clone.setAttribute(a, color(cs.color) || 'none');
    }
    clone.setAttribute('width', R(r.width)); clone.setAttribute('height', R(r.height));
    if (padded) clone.setAttribute('viewBox', [view.x - left * across / scale, view.y - top * down / scale, r.width / scale, r.height / scale].map(P).join(' '));
    clone.setAttribute('xmlns', 'http://www.w3.org/2000/svg');
    // A turned icon (an expanded chevron) is turned by the svg or by a small ancestor.
    let rot = 0;
    for (let e = el; e && e !== document.body; e = e.parentElement) {
      if (e !== el && e.getBoundingClientRect().width > 48) break;
      const t = getComputedStyle(e).transform;
      if (t && t !== 'none') { const m = new DOMMatrixReadOnly(t); rot += Math.round(Math.atan2(m.b, m.a) * 180 / Math.PI); }
    }
    // Record solid vector paints in document order, after resolving CSS.
    // A gradient number in the markup is a reference, never a colour.
    const iconPaint = gradients.length ? [] : [...clone.querySelectorAll('path,rect,circle,ellipse,line,polygon,polyline')]
      .filter(e => !e.closest('defs,clipPath,mask,marker'))
      .map(e => {
        const colours = {};
        for (const [field,attr] of [['fills','fill'],['strokes','stroke']]) {
          const c = e.getAttribute(attr);
          if (/^#[0-9a-f]{6}$/i.test(c) && +(e.getAttribute(attr+'-opacity') ?? 1) === 1) colours[field] = c;
        }
        return colours;
      });
    return { ...(iconPaint.length && {iconPaint}), t: 'svg', name: el.getAttribute('aria-label') || 'icon', ...abs(r), ...(!natural(el) && { scaled: [0, 0, ...transformed(el)] }), markup: clone.outerHTML, opacity: +cs.opacity, rotate: rot, ...(gradients.length && { gradients }) };
  }

  // ---- layout fitting ------------------------------------------------------------------
  // The browser's flex layout is copied as auto layout only when a simple model reproduces the measured child
  // positions. Otherwise the children are placed absolutely. The model has padding, a gap, main-axis
  // start/center/end/between and cross-axis start/center/end.
  function fitLayout(frame, kids, cs) {
    const row = !cs.flexDirection.startsWith('column');
    const pad = {
      t: parseFloat(cs.paddingTop) + parseFloat(cs.borderTopWidth), r: parseFloat(cs.paddingRight) + parseFloat(cs.borderRightWidth),
      b: parseFloat(cs.paddingBottom) + parseFloat(cs.borderBottomWidth), l: parseFloat(cs.paddingLeft) + parseFloat(cs.borderLeftWidth),
    };
    const flow = kids.filter((k) => !k.absolute);
    if (flow.length === 0) return null;
    const rev = cs.flexDirection.endsWith('reverse');
    if (rev || cs.flexWrap !== 'nowrap') return null;
    const main = row ? 'w' : 'h', cross = row ? 'h' : 'w';
    const mpos = row ? 'ax' : 'ay', cpos = row ? 'ay' : 'ax';
    const mStart = (row ? frame.ax + pad.l : frame.ay + pad.t);
    const mEnd = (row ? frame.ax + frame.w - pad.r : frame.ay + frame.h - pad.b);
    const cStart = (row ? frame.ay + pad.t : frame.ax + pad.l);
    const cEnd = (row ? frame.ay + frame.h - pad.b : frame.ax + frame.w - pad.r);
    const sorted = [...flow].sort((a, b) => a[mpos] - b[mpos]);
    const total = sorted.reduce((s, k) => s + k[main], 0);
    const gaps = [];
    for (let i = 1; i < sorted.length; i++) gaps.push(sorted[i][mpos] - (sorted[i - 1][mpos] + sorted[i - 1][main]));
    const cssGap = parseFloat(row ? cs.columnGap : cs.rowGap) || 0;
    const uniform = gaps.length && gaps.every((g) => Math.abs(g - gaps[0]) < 1) && gaps[0] >= -0.5 ? Math.max(0, gaps[0]) : null;
    const candidates = [];
    for (const g of [cssGap, uniform].filter((v, i, a) => v !== null && a.indexOf(v) === i)) {
      for (const j of ['start', 'center', 'end']) candidates.push({ g, j });
    }
    candidates.push({ g: 0, j: 'between' });
    const tol = 1.5;
    for (const { g, j } of candidates) {
      const used = total + g * (sorted.length - 1);
      let at = j === 'start' ? mStart : j === 'end' ? mEnd - used : j === 'center' ? mStart + (mEnd - mStart - used) / 2 : mStart;
      const step = j === 'between' && sorted.length > 1 ? (mEnd - mStart - total) / (sorted.length - 1) : g;
      let ok = true;
      for (const k of sorted) { if (Math.abs(k[mpos] - at) > tol) { ok = false; break; } at += k[main] + step; }
      if (!ok) continue;
      for (const items of ['start', 'center', 'end']) {
        const good = flow.every((k) => {
          const exp = items === 'start' ? cStart : items === 'end' ? cEnd - k[cross] : cStart + (cEnd - cStart - k[cross]) / 2;
          return Math.abs(k[cpos] - exp) <= tol;
        });
        if (good) return { dir: row ? 'row' : 'col', gap: R(j === 'between' ? 0 : g), justify: j, items, pad };
      }
    }
    return null;
  }

  // ---- the walker ----------------------------------------------------------------------
  // The two tones that Chromium gives a raised or sunk border (Color::Dark and Color::Light). A colour that is not
  // brighter than #202020 has no darker one, so both tones of it are lighter.
  function shade(css, dark) {
    const [r, g, b, a = 1] = css[0] === '#' ? css.slice(1).match(/../g).map((h, i) => parseInt(h, 16) / (i < 3 ? 1 : 255)) : css.match(/[\d.]+/g).map(Number);
    const tone = (rgb, by) => { const v = Math.max(...rgb) / 255; return v ? rgb.map((c) => Math.floor(Math.max(0, Math.min(1, v + by)) / v * c / 255 * 255.99998)) : [84, 84, 84]; };
    const own = [r, g, b], light = (rgb) => tone(rgb, 0.33);
    const luminance = (rgb) => rgb.map((c) => c / 255).map((c) => c <= 0.04045 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4).reduce((sum, c, i) => sum + c * [0.2126, 0.7152, 0.0722][i], 0);
    const black = luminance(own) < 0.01446;
    // The browser leaves a colour that is brighter than #ebebeb as it is.
    const bright = luminance(own) > 0.8308;
    const to = !dark && bright ? own : black ? dark ? light(own) : light(light(own)) : !dark ? light(own) : Math.min(...own) === 255 ? [171, 171, 171] : tone(own, -0.33);
    return color(`rgba(${to.join()},${a})`);
  }
  // Whether the browser paints a button itself: it does while the page leaves its border and background alone.
  function nativeButton(el, cs) {
    if (!(el.tagName === 'BUTTON' || el.tagName === 'INPUT' && /^(button|submit|reset)$/.test(el.type)) || cs.appearance === 'none') return false;
    const like = el.cloneNode();
    like.style.cssText = `all:revert!important;color-scheme:${cs.colorScheme}!important`;
    document.body.append(like);
    try { const s = getComputedStyle(like); return ['backgroundColor', 'borderTopColor', 'borderTopStyle', 'borderTopWidth', 'borderTopLeftRadius'].every((name) => s[name] === cs[name]); } finally { like.remove(); }
  }
  // How much larger or smaller than its style says the browser shows an element, on a page that scales a part of itself.
  let scales = new WeakMap();
  function transformOf(cs) {
    const [x = 1, y = x] = cs.scale === 'none' ? [] : cs.scale.split(' ').map(Number);
    return [new DOMMatrixReadOnly(cs.transform === 'none' ? '' : cs.transform), x, y];
  }
  // What the browser shows above the whole page does not have the size of the part that holds it.
  // A form can have a field with the name of the method, so the method comes from the class.
  function transformed(el) {
    if (!el) return [1, 1];
    if (scales.has(el)) return scales.get(el);
    const [m, x, y] = transformOf(getComputedStyle(el)), [across, down] = transformed(Element.prototype.matches.call(el, ':modal,:popover-open') ? null : el.parentElement);
    const k = [Math.hypot(m.a, m.b) * Math.abs(x) * across, Math.hypot(m.c, m.d) * Math.abs(y) * down];
    scales.set(el, k);
    return k;
  }
  const natural = (el) => transformed(el).every((k) => Math.abs(k - 1) < 1e-6);
  // The scale along each axis, and one number for what has no direction of its own, such as the size of letters.
  const scalesOf = (el) => transformed(el).map((k) => k * (el.currentCSSZoom ?? 1));
  const scaleOf = (el) => { const [x, y] = scalesOf(el); return x === y ? x : Math.sqrt(x * y); };
  // CSS paints the first image last. Keep the whole background as a picture if any layer
  // needs tiling, a different box, or interpolation the editor cannot reproduce.
  function backgroundPaints(el, cs, r) {
    const every = (value, expected) => value.split(', ').every(v => v === expected);
    // Words on several lines share one gradient, each line with its own part of it, so a picture shows them.
    if (cs.display === 'inline' && el.getClientRects().length > 1) return null;
    if (!/^(linear|radial)-gradient\(/.test(cs.backgroundImage) || !natural(el) || el.currentCSSZoom !== 1 || !r.width || !r.height ||
        !every(cs.backgroundSize, 'auto') || !every(cs.backgroundPosition, '0% 0%') || !every(cs.backgroundAttachment, 'scroll') ||
        !every(cs.backgroundBlendMode, 'normal') || !every(cs.backgroundClip, 'border-box') ||
        !every(cs.backgroundOrigin, 'border-box') && ['Top', 'Right', 'Bottom', 'Left'].some(side => parseFloat(cs['border' + side + 'Width'])) ||
        cs.backgroundOrigin.includes('content-box') || cs.maskImage !== 'none') return null;
    const paints = commaList(cs.backgroundImage).reverse().map(layer => backgroundGradient(layer, r.width, r.height));
    return paints.every(Boolean) ? paints : null;
  }

  function backgroundGradient(layer, w, h) {
    const match = /^(linear|radial)-gradient\((.*)\)$/.exec(layer);
    if (!match) return null;
    const linear = match[1] === 'linear', parts = commaList(match[2]);
    const head = /^(rgba?|color)\(/.test(parts[0]) ? '' : parts.shift();
    if (parts.length < 2 || /\bin\b/.test(head)) return null;
    let points;
    if (linear) {
      const angle = { '': 180, 'to bottom': 180, 'to top': 0, 'to right': 90, 'to left': 270 }[head] ??
        (/^-?[\d.]+deg$/.test(head) ? parseFloat(head) : NaN);
      if (!Number.isFinite(angle)) return null;
      const a = angle * Math.PI / 180, dx = Math.sin(a), dy = -Math.cos(a);
      const length = w * Math.abs(dx) + h * Math.abs(dy), u = dx * length, v = dy * length;
      const x = (w - u) / 2, y = (h - v) / 2;
      points = [[x, y], [x + u, y + v], [x - v, y + u]];
    } else {
      const [shape, place = '50% 50%'] = head.split(/(?:^| )at /);
      const length = (s, size) => /^-?[\d.]+%$/.test(s) ? parseFloat(s) * size / 100 : /^-?[\d.]+px$/.test(s) ? parseFloat(s) : NaN;
      const [left, top] = place.split(' '), x = length(left, w), y = length(top, h);
      const [wide, high] = shape.replace(/^(circle|ellipse) /, '').split(' ');
      const farX = Math.max(x, w - x), farY = Math.max(y, h - y);
      const circle = shape === 'circle', auto = !shape || shape === 'ellipse';
      const rx = circle ? Math.hypot(farX, farY) : auto ? farX * Math.SQRT2 : length(wide, w);
      const ry = circle ? rx : auto ? farY * Math.SQRT2 : high ? length(high, h) : rx;
      if (![x, y, rx, ry].every(Number.isFinite) || rx <= 0 || ry <= 0) return null;
      points = [[x, y], [x + rx, y], [x, y + ry]];
    }
    if (points.flat().some(v => Math.abs(v) > 1e6)) return null;
    const stops = [];
    for (const [i, part] of parts.entries()) {
      const stop = /^(rgba?\([^)]+\)|color\(srgb [^)]+\))(?: ([\d.]+)%)?$/.exec(part);
      if (!stop) return null;
      const at = stop[2] ? +stop[2] / 100 : !i ? 0 : i === parts.length - 1 ? 1 : NaN;
      if (!(at >= 0 && at <= 1) || i && at <= stops[i - 1].at) return null;
      stops.push({ at, color: color(stop[1]), opacity: 1 });
      if (stop[1].startsWith('color(') && stops[i].color?.length === 7) return null;
    }
    // CSS interpolates premultiplied colours. A fade to transparent keeps the other
    // stop's RGB throughout, even when the computed transparent colour is black.
    if (stops.some(s => !s.color)) {
      const solid = stops.find(s => s.color);
      if (stops.length !== 2 || !solid) return null;
      Object.assign(stops.find(s => !s.color), { color: solid.color, opacity: 0 });
    } else if (stops.some(s => s.color.length !== 7)) return null;
    return { linear, points: points.map(pair => pair.map(P)), stops, opacity: 1 };
  }

  function paintOf(el, cs, r) {
    const bg = color(cs.backgroundColor);
    const bi = cs.backgroundImage !== 'none';
    const bw = { t: parseFloat(cs.borderTopWidth), r: parseFloat(cs.borderRightWidth), b: parseFloat(cs.borderBottomWidth), l: parseFloat(cs.borderLeftWidth) };
    const bc = { t: color(cs.borderTopColor), r: color(cs.borderRightColor), b: color(cs.borderBottomColor), l: color(cs.borderLeftColor) };
    const vis = (side, k) => cs['border' + side + 'Style'] !== 'none' && bw[k] > 0 && bc[k];
    for (const [side, k] of [['Top', 't'], ['Right', 'r'], ['Bottom', 'b'], ['Left', 'l']]) if (!vis(side, k)) bw[k] = 0;
    // A text field without a style of its own says that it has an inset border of two pixels, and the browser draws one.
    const plain = /^(INPUT|TEXTAREA)$/.test(el.tagName || '') && cs.appearance !== 'none' && cs.borderTopStyle === 'inset' && bw.t === 2;
    if (plain) for (const k of ['t', 'r', 'b', 'l']) bw[k] = 1;
    // The outer and the inner half of a border that looks raised or sunk. A groove is sunk and then raised.
    const halves = !plain && { t: 'Top', r: 'Right', b: 'Bottom', l: 'Left' }, inner = { ...bc };
    // Without a colour of its own, the browser starts from a light grey and not from the colour of the text.
    const raised = Object.keys(halves).filter((k) => bw[k] && /^(inset|outset|groove|ridge)$/.test(cs['border' + halves[k] + 'Style'])), text = cs.color;
    if (raised.some((k) => cs['border' + halves[k] + 'Color'] === text)) {
      const style = el.getAttribute('style');
      try {
        el.style.setProperty('color', text === 'rgb(1, 2, 3)' ? '#000' : 'rgb(1, 2, 3)', 'important');
        for (const k of raised) if (cs['border' + halves[k] + 'Color'] === cs.color) bc[k] = inner[k] = '#eeeeee';
      } finally { style === null ? el.removeAttribute('style') : el.setAttribute('style', style); }
    }
    for (const k of raised) {
      const style = cs['border' + halves[k] + 'Style'], upper = /[tl]/.test(k), dark = { inset: [upper, upper], outset: [!upper, !upper], groove: [upper, !upper], ridge: [!upper, upper] }[style];
      if (!(bw[k] < 2 && /^(groove|ridge)$/.test(style))) [bc[k], inner[k]] = dark.map((d) => shade(bc[k], d));
    }
    const hasB = bw.t || bw.r || bw.b || bw.l;
    const bcol = bc.t || bc.r || bc.b || bc.l, shown = ['t', 'r', 'b', 'l'].filter((k) => bw[k]).map((k) => bc[k]);
    const k = scaleOf(el), [across, down] = scalesOf(el), short = Math.min(r.width, r.height);
    const radius = ['TopLeft', 'TopRight', 'BottomRight', 'BottomLeft'].map((c) => cs['border' + c + 'Radius']).map((v) => Math.min((parseFloat(v) || 0) * (/^[\d.]+%/.test(v) ? short / 100 : Math.min(across, down)), short / 2));
    if (across !== 1 || down !== 1) for (const side in bw) bw[side] = R(bw[side] * (/[lr]/.test(side) ? across : down));
    // Dashes and dots. The design tool has one kind of line and one colour for all sides of a box.
    const broken = Object.fromEntries(Object.keys(bw).map((k) => [k, !plain && bw[k] ? /^(dashed|dotted)$/.exec(cs['border' + halves[k] + 'Style'])?.[0] ?? null : null]));
    const kinds = new Set(Object.keys(bw).filter((k) => bw[k]).map((k) => broken[k])), mixed = kinds.size > 1, [dash] = kinds;
    return {
      bg, rasterBg: bi, shadow: shadows(cs.boxShadow, k, across, down), radius: radius.some((v) => v) ? radius.map(R) : plain ? [1, 1, 1, 1] : null,
      border: hasB ? { w: bw, color: (bw.t && bc.t) || (bw.r && bc.r) || (bw.b && bc.b) || (bw.l && bc.l) || bcol, ...(dash && !mixed && { dash }) } : null, broken,
      colors: !plain && (mixed || ['t', 'r', 'b', 'l'].some((k) => bw[k] && (bc[k] !== shown[0] || inner[k] !== shown[0]))) ? [bc, inner] : null,
    };
  }
  // A border whose sides have several colours, as one shape for each run of sides of the same colour. The browser
  // cuts two sides apart on the line from the outer corner to the inner one. `gap` is a part of the upper side without a border.
  function sides(r, { border: { w }, radius, broken, colors: [outer, inner] }, gap = null, part = null) {
    const groups = new Map(), names = ['t', 'r', 'b', 'l'], dashed = names.filter((k) => !gap && w[k] && broken?.[k]);
    if (dashed.length) {
      // Each kind of dashes is a box with only these sides, and the solid sides are a shape.
      for (const k of dashed) { const key = broken[k] + outer[k]; groups.set(key, [...groups.get(key) ?? [], k]); }
      const rest = [outer, inner].map((list) => ({ ...list, ...Object.fromEntries(dashed.map((k) => [k, null])) }));
      return [...(names.some((k) => w[k] && rest[0][k]) ? sides(r, { border: { w }, radius, colors: rest }, null, part) : []),
        ...[...groups.values()].map((own) => ({ t: 'frame', name: 'border', ...abs(r), children: [], absolute: true, bg: null, raster: null, shadow: null, radius, opacity: 1, clip: false, layout: null,
          border: { w: Object.fromEntries(names.map((k) => [k, own.includes(k) ? w[k] : 0])), color: outer[own[0]], dash: broken[own[0]] } }))];
    }
    // The browser rounds the edges and the widths before it scales a part of the page, and not again after it.
    const { x, y, by: [dx, dy], scale: [across, down] } = part ?? { x: 0, y: 0, by: [0, 0], scale: [1, 1] }, whole = (v, from, k) => from + Math.round(P((v - from) / k)) * k;
    const left = whole(r.left + scrollX, x, across), top = whole(r.top + scrollY, y, down), right = whole(r.right + scrollX, x, across), bottom = whole(r.bottom + scrollY, y, down);
    let cut;
    if (part && radius && new Set(names.filter((k) => w[k]).map((k) => outer[k])).size > 1) {
      // Sides of several colours on a round box are cut out along the outer edge more than once. A pixel that the edge
      // covers in part gets the product, and rows count in quarters. All but the upper side need the middle of the pixel.
      const row = (c) => Math.round(c * 4) / 4, seen = { t: (c) => row(c) ** 2 * c, b: (c) => c >= 0.5 ? row(c) * c : 0, l: (c) => c > 0.5 ? c ** 3 : 0, r: (c) => c >= 0.5 ? c ** 3 : 0 };
      const less = (k, edge) => { const c = P(k === 't' || k === 'l' ? Math.ceil(P(edge)) - edge : edge - Math.floor(P(edge))); return c > 0 && w[k] ? Math.max(0, Math.min(c, w[k]) - seen[k](c) * Math.min(1, 1 - c + w[k])) : 0; };
      cut = { t: less('t', top + dy), r: less('r', right + dx), b: less('b', bottom + dy), l: less('l', left + dx) };
    }
    const W = P(right - left), H = P(bottom - top);
    const put = (node) => part ? { ...node, scaled: [0, 0] } : node;
    if (['t', 'r', 'b', 'l'].every((k) => !w[k] || outer[k] === inner[k])) return [put(ring(left, top, W, H, w, radius, outer, gap, cut))];
    const up = (v, k) => Math.ceil(P(v / k / 2)) * k, low = (v, k) => Math.floor(P(v / k / 2)) * k;
    const half = { t: Math.min(w.t, up(w.t, down)), r: low(w.r, across), b: low(w.b, down), l: Math.min(w.l, up(w.l, across)) }, rest = Object.fromEntries(Object.keys(w).map((k) => [k, w[k] - half[k]]));
    return [put(ring(left, top, W, H, half, radius, outer, gap)), put(ring(left + half.l, top + half.t, W - half.l - half.r, H - half.t - half.b, rest, radius?.map((v) => Math.max(0, v - half.t)), inner, gap))];
  }
  function ring(left, top, W, H, w, radius, colors, gap, less = { t: 0, r: 0, b: 0, l: 0 }) {
    // `less` is how far the outer edge of each side lies inside. The arc of a corner keeps its place and ends at these edges.
    const corners = [['l', 't'], ['r', 't'], ['r', 'b'], ['l', 'b']].map(([h, v], i) => {
      const [x, y, sx, sy, wx, wy] = [h === 'r' ? W : 0, v === 'b' ? H : 0, h === 'r' ? -1 : 1, v === 'b' ? -1 : 1, w[h], w[v]];
      const q = radius?.[i] ?? 0, round = q > wx && q > wy, at = (a, b) => [P(x + sx * a), P(y + sy * b)];
      const meet = (e) => q - Math.sqrt(Math.max(0, e * (2 * q - e)));
      // Where the line of the cut meets a corner that starts `a` and `b` further in.
      const cut = (a, b) => {
        if (!wx && !wy) return at(a, b);
        const A = (wx / (q - a)) ** 2 + (wy / (q - b)) ** 2, B = q * wx / (q - a) ** 2 + q * wy / (q - b) ** 2, C = (q / (q - a)) ** 2 + (q / (q - b)) ** 2 - 1;
        const t = (B - Math.sqrt(Math.max(0, B * B - A * C))) / A;
        return at(t * wx, t * wy);
      };
      return { outer: { cut: q ? cut(0, 0) : at(0, 0), flat: at(meet(less[v]), less[v]), up: at(less[h], meet(less[h])), arc: [q, q] },
        inner: { cut: round ? cut(wx, wy) : at(wx, wy), flat: at(round ? q : wx, wy), up: at(wx, round ? q : wy), arc: round ? [q - wx, q - wy] : [0, 0] } };
    });
    const names = ['t', 'r', 'b', 'l'], paint = names.map((k) => w[k] ? colors[k] : null), start = Math.max(0, paint.findIndex((c, i) => c !== paint[(i + 3) % 4]));
    // The design tool draws a translucent colour of a shape solid, so all colours go beside the shapes then.
    const paints = [], clear = paint.some((c) => c?.length > 7);
    let shapes = '';
    for (let i = start; i < start + 4;) {
      let end = i + 1;
      while (end < start + 4 && paint[end % 4] === paint[i % 4]) end++;
      // Along the outer edge from corner to corner, and back along the inner one. The sides 0 and 2 lie flat.
      const corner = (n, edge) => corners[n % 4][edge], touch = (n, side, edge) => corner(n, edge)[side % 2 ? 'up' : 'flat'];
      const arc = (n, edge, turn, to) => `A${corner(n, edge).arc.join(' ')} 0 0 ${turn} ${to.join(' ')}`;
      // The sides from `i` to `end` as one shape. It can start where a gap in its first side ends, and end where one begins.
      const run = (i, end, after, before) => {
        let d = `M${(after ? [after, 0] : corner(i, 'outer').cut).join(' ')}`, back = before ? `L${before} 0L${before} ${w.t}` : arc(end, 'outer', 1, corner(end, 'outer').cut) + `L${corner(end, 'inner').cut.join(' ')}`;
        for (let k = i; k < end; k++) d += (k === i && after ? '' : arc(k, 'outer', 1, touch(k, k, 'outer'))) + (k === end - 1 && before ? '' : `L${touch(k + 1, k, 'outer').join(' ')}`);
        for (let k = end - 1; k >= i; k--) back += (k === end - 1 && before ? '' : arc(k + 1, 'inner', 0, touch(k + 1, k, 'inner'))) + `L${(k === i && after ? [after, w.t] : touch(k, k, 'inner')).join(' ')}`;
        return d + back + (after ? '' : arc(i, 'inner', 0, corner(i, 'inner').cut)) + 'Z';
      };
      const upper = gap && [i, i + 1, i + 2, i + 3].find((k) => k % 4 === 0 && k < end), [from, to] = gap ? [Math.max(gap[0] - left, corners[0].outer.flat[0]), Math.min(gap[1] - left, corners[1].outer.flat[0])] : [];
      const d = !(upper >= 0 && to > from) ? run(i, end) : end - i === 4 ? run(upper, upper + 5, to, from) : run(i, upper + 1, 0, from) + run(upper, end, to, 0);
      if (paint[i % 4] && clear) paints.push({ color: paint[i % 4] });
      if (paint[i % 4]) shapes += `<path d="${curves(d)}" fill="${clear ? '#' + paints.length.toString(16).padStart(6, '0') : paint[i % 4]}"/>`;
      i = end;
    }
    return { t: 'svg', name: 'border', ax: left, ay: top, w: W, h: H, absolute: true, edges: w, ...(clear && { gradients: paints }), markup: `<svg xmlns="http://www.w3.org/2000/svg" width="${W}" height="${H}">${shapes}</svg>` };
  }

  // The texts that were joined, each with its first part, what that part had, and the other parts.
  const parts = [];
  function split() {
    for (const { first, own, rest, whole } of parts.splice(0)) {
      // The program can have added to the joined text. What it wrote at the end belongs to the last part.
      const at = first.data.indexOf(whole);
      if (at >= 0) {
        rest.at(-1).data += first.data.slice(at + whole.length);
        first.data = first.data.slice(0, at) + own;
      }
      first.after(...rest);
    }
  }
  // Every change to the page, so that restore() can take it back.
  const undo = [];
  function mark(el, name, value) {
    const was = el.getAttribute(name);
    el.setAttribute(name, value);
    undo.push(() => was === null ? el.removeAttribute(name) : el.setAttribute(name, was));
  }

  // Use the component walk so that flattened wrappers, form values and pseudo-elements
  // have the same places in the tree as in the master. Keep only local measurements.
  function instanceBoxes(el, inst) {
    const saved = values, before = undo.length, pictured = [];
    values = new Set(Object.values(inst.text || {}).map(plain));
    // The picture of a box in the component does not fit a box of another size, so the page's own box has one too.
    const page = document.documentElement, inPage = (n) => n.ax >= 0 && n.ay >= 0 && n.w >= 1 && n.h >= 1 && n.ax + n.w <= Math.max(page.scrollWidth, innerWidth) && n.ay + n.h <= Math.max(page.scrollHeight, innerHeight);
    function pictureOf(n) {
      const at = n.raster && !n.letters && !n.scaled && inPage(n) && [el, ...el.querySelectorAll('[data-uic]')].find((e) => e.getAttribute('data-uic') === n.raster);
      if (!at) return {};
      pictured.push([at, n.raster, at.hasAttribute('data-uic-icon')]);
      return { ...(n.substitute && { copied: n.name }), own: { raster: n.raster, border: !!n.border, edged: !!n.edged, radius: !!n.radius, shadow: !!n.shadow } };
    }
    // Missing paint data means a picture or vector owns this background.
    // A measured transparent fill is an explicit request to clear the paint.
    function background(n) {
      if (n.t === 'text' && n.color && !n.raster) return { solid:n.color };
      if (n.t === 'svg' && n.iconPaint) return { iconPaint:n.iconPaint };
      if (n.t !== 'frame' || n.raster || n.native || n.unseen || n.letters) return {};
      return { ...(n.border?.color && { edge:n.border.color }), ...(n.gradients ? { gradients: n.gradients, bg: n.bg } : { solid: n.bg ?? null }) };
    }
    function boxes(nodes, left, top) {
      return nodes.filter(n => !n.blank || values.has(plain(n.value))).map(n => {
        const box = { t: n.t, ...(n.t === 'frame' && n.rotate && { rotate: n.rotate }), x: P(n.ax - left), y: P(n.ay - top), w: n.w, h: n.h, ...((n.bg || n.filled) && { filled: true }), ...pictureOf(n) };
        Object.assign(box, background(n));
        if (n.t === 'text') {
          box.text = n.text;
          if (n.name === 'ellipsis' && n.text === '…') box.ellipsis = true;
          // Only a property combines the pieces. The stored layer knows if it is bound.
          if (n.whole) {
            box.whole = boxes([n.whole], left, top)[0];
            box.parts = n.parts;
          }
          if (n.cut) box.cut = { x: P(n.cut.ax - left), y: P(n.cut.ay - top), w: n.cut.w, h: n.cut.h };
          box.align = n.align;
          box.trunc = n.trunc;
          if (n.text.includes('\n')) box.wrapped = n.text;
        }
        // A page can hide the triangle of a component, or show one that the component does not have.
        if (n.t === 'svg' && n.name === 'marker') box.picture = box.mark = true;
        if (n.letters || n.unseen) box.picture = true;
        if (n.name === 'line ground') box.ground = { radius: n.radius ?? [0, 0, 0, 0], w: n.border?.w ?? null };
        if (n.children?.length) box.children = boxes(n.children, n.ax, n.ay);
        if (n.nested) {
          // A vector component has a frame around its editable vector.
          const bounds = { t:'frame', ...n.nested, x:box.x, y:box.y, w:box.w, h:box.h };
          if (box.t !== 'frame' || n.raster) return { ...bounds, children:[{...box,x:0,y:0}] };
          Object.assign(box,bounds);
        }
        return box;
      });
    }
    try {
      const nodes = walk(el, { root: el, measuring: true, clip: null });
      const root = nodes.length === 1 ? nodes[0] : { ...abs(el.getBoundingClientRect()), children: nodes };
      // A component that is a picture itself is a frame that holds the picture.
      const children = root.raster || nodes.length === 1 && root.t !== 'frame' ? [root] : root.children || [];
      const measured = boxes(children, root.ax, root.ay);
      if (root.raster && root.t === 'frame') measured[0].picturedRoot = true;
      return { boxes: measured, ...(root.t==='frame' && background(root)) };
    } finally {
      values = saved;
      window.uiCapture.restore(before);
      for (const [at, id, icon] of pictured) { mark(at, 'data-uic', id); if (icon) mark(at, 'data-uic-icon', '1'); }
    }
  }

  // What the browser leaves out although it has a box: the content of a closed <details>, and of an element with
  // `content-visibility: hidden`. An element without a box of its own cannot say it, and its children do. A form
  // can have a field with the name of the method, so the method comes from the class.
  const skipped = (el, cs) => cs.display !== 'contents' && !Element.prototype.checkVisibility.call(el);
  // Whether the browser leaves out the text that stands directly in an element. The style has no effect on a part
  // of a line and on most parts of a table. A title without a box of its own stays outside of what is closed.
  function mute(el, cs) {
    for (let a = el, from = null, s = cs; a; from = a, a = a.parentElement, s = a && getComputedStyle(a)) {
      if (a.tagName === 'DETAILS' && !(from && from === a.querySelector(':scope > summary')) && getComputedStyle(a, '::details-content').contentVisibility === 'hidden') return true;
      if (s.display !== 'contents') return s.contentVisibility === 'hidden' && !/^(inline|(inline-)?table(-(row|header|footer|column).*)?|ruby.*)$/.test(s.display);
    }
    return false;
  }

  // The browser puts the box of a scaled element on a whole pixel before it scales it, and its measures do not say so.
  function movedBy(el, r) {
    const cs = getComputedStyle(el), [m, x, y] = transformOf(cs);
    if (m.b || m.c || cs.rotate !== 'none' || cs.translate !== 'none') return null;
    const [ox, oy] = cs.transformOrigin.split(' ').map(parseFloat), off = (v) => P(Math.round(v) - v);
    return [off(r.left + scrollX - m.e * x - ox * (1 - m.a * x)), off(r.top + scrollY - m.f * y - oy * (1 - m.d * y))];
  }
  // Where the scaled part of the page around an element starts, how far the browser moves it, and its scale.
  function partOf(el) {
    if (natural(el)) return null;
    let root = el;
    while (root.parentElement && !natural(root.parentElement)) root = root.parentElement;
    const r = root.getBoundingClientRect(), by = movedBy(root, r);
    return by && { x: r.left + scrollX, y: r.top + scrollY, by, scale: transformed(el) };
  }
  // The browser rounds the origin before it scales a box or paints its contents separately.
  // The positions it reports still include the fraction.
  function walk(el, ctx) {
    const nodes = walkOne(el, ctx);
    // A retained box, image or vector comes before any separate outline.
    if (nodes.length && ctx.measuring && el !== ctx.root && instances.has(el)) {
      const { of,locator } = instances.get(el);
      nodes[0].nested = { of,locator };
    }
    if (nodes.length && occurrences?.has(el)) nodes[0].occurrence = occurrences.get(el);
    // Flattened elements yield their children's layers. Keep the innermost
    // element for a click, including for text that has no box of its own.
    if (ctx.locators?.has(el)) for (const n of nodes) {
      if (n.t !== 'instance') n.click ??= ctx.locators.get(el);
    }
    if (el.nodeType !== 1 || !nodes.length || !natural(el.parentElement)) return nodes;
    const cs = getComputedStyle(el), unscaled = natural(el);
    if (unscaled && cs.contentVisibility !== 'auto' && !/paint|strict|content/.test(cs.contain)) return nodes;
    const r = el.getBoundingClientRect(), by = movedBy(el, r), scale = transformed(el);
    if (!by) return nodes;
    const [dx, dy] = by;
    (function move(list) { for (const n of list) { n.ax += dx; n.ay += dy; if (n.scaled && !unscaled) n.scaled = [dx, dy, ...(n.scaled[2] === scale[0] && n.scaled[3] === scale[1] ? [n.ax - r.left - scrollX - dx, n.ay - r.top - scrollY - dy, ...scale] : [])]; if (n.whole) { n.whole.ax += dx; n.whole.ay += dy; } move(n.children || []); } })(nodes);
    return nodes;
  }
  // Paint order: a positioned box paints above the boxes of its non-positioned siblings, and z-index orders the rest.
  // A flex or grid part has an order of its own without a position.
  const level = (cs, own) => cs.position === 'static' && !own ? 0 : parseInt(cs.zIndex, 10) || 0.5;
  // Whether the parts of an element are painted together, so that none of them can lie above a box beside it.
  const layered = (cs) => cs.position === 'fixed' || cs.position === 'sticky' || cs.position !== 'static' && cs.zIndex !== 'auto' || +cs.opacity < 1 ||
    [cs.transform, cs.scale, cs.rotate, cs.translate, cs.filter, cs.backdropFilter, cs.perspective, cs.clipPath, cs.maskImage].some((v) => v && v !== 'none') ||
    cs.isolation === 'isolate' || cs.mixBlendMode !== 'normal' || /paint|layout|strict|content/.test(cs.contain) || /transform|opacity|filter|perspective/.test(cs.willChange);
  // The specs of such elements. No part of them can leave them.
  const sealed = new WeakSet();
  // The boxes of a flex or grid part with an order of its own are painted together too, although it has no position.
  const pinned = new WeakSet();
  const ordered = (el, cs) => {
    let box = el.parentElement;
    while (box && getComputedStyle(box).display === 'contents') box = box.parentElement;
    return cs.position === 'static' && cs.zIndex !== 'auto' && !!box && /flex|grid/.test(getComputedStyle(box).display);
  };
  // What a spec paints, as rectangles inside the boxes that cut it. A box that only holds others paints nothing.
  const painted = (n, cut, list = []) => {
    if (n.opacity === 0) return list;
    const box = { l: Math.max(n.ax, cut?.l ?? -1e9), t: Math.max(n.ay, cut?.t ?? -1e9), r: Math.min(n.ax + n.w, cut?.r ?? 1e9), b: Math.min(n.ay + n.h, cut?.b ?? 1e9) };
    if ((n.t !== 'frame' || n.bg || n.raster || n.gradients || n.border || n.shadow) && box.r > box.l && box.b > box.t) list.push(box);
    for (const c of n.children || []) painted(c, n.clip ? box : cut, list);
    return list;
  };
  const meets = (a, b, paint = painted) => { const others = paint(b); return !!others.length && paint(a).some((p) => others.some((q) => Math.min(p.r, q.r) - Math.max(p.l, q.l) > 0.01 && Math.min(p.b, q.b) - Math.max(p.t, q.t) > 0.01)); };
  // Whether a box leaves all of a part visible: its straight edges inside of the border, and its round corners. A
  // shadow around the part can reach further.
  const holds = (box, n) => {
    const w = (box.border ?? box.children.find((c) => c.name === 'border')?.border)?.w ?? { t: 0, r: 0, b: 0, l: 0 };
    const l = n.ax - box.ax - w.l, t = n.ay - box.ay - w.t, r = box.ax + box.w - w.r - n.ax - n.w, b = box.ay + box.h - w.b - n.ay - n.h;
    if (n.shadow?.split(', ').some((v) => !v.startsWith('inset ')) || [l, t, r, b].some((v) => v < -0.01)) return false;
    const round = [[l, t, w.l, w.t], [r, t, w.r, w.t], [r, b, w.r, w.b], [l, b, w.l, w.b]].every(([x, y, h, v], i) => {
      const q = box.radius?.[i] ?? 0, dx = q - h - x, dy = q - v - y;
      return dx <= 0.01 || dy <= 0.01 || (dx / (q - h)) ** 2 + (dy / (q - v)) ** 2 <= 1.001;
    });
    return round && (n.clip || (n.children || []).every((c) => holds(box, c)));
  };
  // A positioned part of a box can lie above a later box beside it, although the box that holds it lies below. The
  // drawing keeps a layer in its frame, so such a part moves out to the frame of both boxes. It stays where it is as
  // long as nothing covers it, and also when a box around it cuts it, since nothing would cut it outside of that box.
  function lift(kids) {
    if (kids.length < 2) return;
    // The parts of a box that could move, in their order. `seen` counts the boxes that are known not to cover the part.
    const parts = (n, cuts = [], up = [], list = []) => {
      if (!n.children?.length || sealed.has(n)) return list;
      if (n.clip) cuts = [...cuts, n];
      up = [...up, n];
      for (const d of n.children) {
        if (d.paint > 0 && d.paint < 1e9 && !pinned.has(d) && cuts.every((c) => holds(c, d))) list.push({ d, up, seen: 0 });
        parts(d, cuts, up, list);
      }
      return list;
    };
    const held = kids.map((k) => parts(k));
    if (!held.some((list) => list.length)) return;
    const at = new Map();
    (function count(list) { for (const n of list) { at.set(n, at.size); if (n.children && !sealed.has(n)) count(n.children); } })(kids);
    const over = (a, b) => (a.paint || 0) - (b.paint || 0) || at.get(a) - at.get(b);
    const known = new Map(), paint = (n) => { if (!known.has(n)) known.set(n, painted(n)); return known.get(n); };
    const covered = (box, part) => {
      for (; part.seen < kids.length; part.seen++) {
        const k = kids[part.seen];
        if (k !== box && over(k, box) > 0 && over(part.d, k) > 0 && meets(k, part.d, paint)) return true;
      }
      return false;
    };
    // A part that moved can cover a part of an earlier box, so the search starts again after each one.
    for (let i = 0; i < kids.length; i++) {
      const part = held[i].find((p) => covered(kids[i], p));
      if (!part) continue;
      const { d, up } = part, n = up.at(-1);
      n.children.splice(n.children.indexOf(d), 1);
      for (const b of up) known.delete(b);
      n.layout = null;
      for (const c of n.children) c.absolute = true;
      d.absolute = true;
      held[i] = held[i].filter((p) => p !== part && !p.up.includes(d));
      kids.push(d);
      held.push(parts(d));
      i = -1;
    }
    kids.sort((a, b) => at.get(a) - at.get(b));
  }
  // A dialog or a menu that is fixed to the window can be opened inside a part of the page that is scrolled away or
  // that cuts off what lies outside of it. The browser does not cut such an element, so it is drawn on the part that
  // sets the order of what lies on top of each other. The other fixed elements move with it, so that one of them
  // which stands above still does.
  function floating() {
    const found = new Map(), fixed = [], top = [], all = [...document.body.querySelectorAll('*')], at = new Map(all.map((el, i) => [el, i]));
    const onTop = (el) => Element.prototype.matches.call(el, ':modal, :popover-open');
    const order = (cs) => cs.position !== 'static' && parseInt(cs.zIndex, 10) || 0.5;
    const cuts = (cs, r, b) => cs.display !== 'contents' && (cs.overflowX !== 'visible' || cs.overflowY !== 'visible') && (r.left < b.left || r.right > b.right || r.top < b.top || r.bottom > b.bottom);
    // A placed component holds what is inside of it already, unless a part of the component cuts it off.
    const placed = (el) => {
      const r = el.getBoundingClientRect();
      for (let a = el.parentElement; a; a = a.parentElement) {
        if (cuts(getComputedStyle(a), r, a.getBoundingClientRect())) return false;
        if (instances.get(a)) return true;
      }
      return false;
    };
    for (const el of all) {
      if (onTop(el)) { if (!placed(el)) top.push(el); continue; }
      const own = getComputedStyle(el);
      if (own.position !== 'fixed' || el.offsetParent || skipped(el, own) || placed(el)) continue;
      // The orders of the parts around the element, from the outside to the inside, decide between two of them.
      const r = el.getBoundingClientRect(), inside = [], path = [[order(own), at.get(el)]];
      let place = null, shown = 1;
      for (let a = el.parentElement; a && a !== document.body; a = a.parentElement) {
        const cs = getComputedStyle(a), b = a.getBoundingClientRect(), last = onTop(a);
        // The nearest part with an order of its own holds the element, unless something further out cuts it off.
        if (last || layered(cs)) { place ??= { key: path[0][0], fade: 1, cut: false }; place.host ??= a; path.unshift([order(cs), at.get(a)]); }
        shown *= +cs.opacity;
        if (cs.display !== 'contents') {
          if (cuts(cs, r, b) || (cs.overflowX !== 'visible' || cs.overflowY !== 'visible') && inside.some((box) => !intersects(box, b))) place = { key: path[0][0], fade: shown, cut: true, over: last && a };
          inside.push(b);
        }
        if (last) break;
      }
      place ??= { key: path[0][0], fade: 1, cut: false };
      place.host ??= document.body;
      fixed.push([el, place, path.flat()]);
    }
    // These stand above everything else, the one that was opened last on top. The page can only be asked which one it hits.
    const over = (a, b) => {
      const r = a.getBoundingClientRect(), q = b.getBoundingClientRect();
      const hit = document.elementsFromPoint((Math.max(r.left, q.left) + Math.min(r.right, q.right)) / 2, (Math.max(r.top, q.top) + Math.min(r.bottom, q.bottom)) / 2);
      const [i, k] = [a, b].map((el) => { const n = hit.findIndex((h) => el.contains(h)); return n < 0 ? Infinity : n; });
      return i === k ? 0 : i < k ? 1 : -1;
    };
    top.sort(over).forEach((el, i) => found.set(el, { host: document.body, key: 1e9 + i, fade: 1 }));
    if (fixed.some(([, place]) => place.cut)) {
      fixed.sort(([, , a], [, , b]) => { const i = a.findIndex((v, k) => v !== b[k]); return i < 0 ? a.length - b.length : i >= b.length ? 1 : a[i] - b[i]; });
      for (const [el, place] of fixed) found.set(el, place.over ? { ...place, key: (found.get(place.over)?.key ?? 1e9) + 0.5 } : place);
    }
    return found;
  }
  // The borders of a part of a table, and the places of its edges.
  const ranks = ['table-cell', 'table-row', 'table-group', 'table-column', 'table-column-group', 'table'];
  function edges(cs, p, r) {
    const all = (value) => Object.fromEntries([['t', 'Top'], ['r', 'Right'], ['b', 'Bottom'], ['l', 'Left']].map(([k, side]) => [k, value(k, side)]));
    return { cs, at: { t: r.top, r: r.right, b: r.bottom, l: r.left }, w: all((k) => p.border?.w[k] ?? 0), style: all((k, side) => cs['border' + side + 'Style']),
      color: all((k, side) => color(cs['border' + side + 'Color'])), rank: ranks.indexOf(cs.display.replace(/^inline-|(row|header|footer)-(?=group)/, '')), column: cs.display.startsWith('table-column') };
  }
  // The place of the rows. Half of the border of a table lies outside of them.
  function grid(el, r) {
    const all = [...el.children].filter((n) => /^table-(row|(row|header|footer)-group)$/.test(getComputedStyle(n).display)).map((n) => n.getBoundingClientRect()).filter((b) => b.height);
    return all.length ? { top: Math.min(...all.map((b) => b.top)), right: Math.max(...all.map((b) => b.right)), bottom: Math.max(...all.map((b) => b.bottom)), left: Math.min(...all.map((b) => b.left)) } : r;
  }
  function columns(el) {
    return [...el.querySelectorAll(':scope > colgroup, :scope > col, :scope > colgroup > col')].map((n) => { const cs = getComputedStyle(n), r = n.getBoundingClientRect(); return { ...edges(cs, paintOf(n, cs, r), r), several: n.tagName === 'COL' && n.span > 1 }; });
  }
  // How far a positioned part of a table is away from its own place in it.
  function away(el, cs, r) {
    if (cs.position === 'relative') return transformed(el).map((k, i) => (parseFloat(i ? cs.top : cs.left) || 0) * k);
    if (cs.position !== 'sticky') return [0, 0];
    const box = (n) => n && getComputedStyle(n).position === 'static' && n.getBoundingClientRect(), outer = el.parentElement.getBoundingClientRect(), before = el.previousElementSibling, next = box(el.nextElementSibling);
    if (cs.display === 'table-cell') {
      // A cell that reaches down from a row above takes the first place in this one.
      const first = !before && cs.direction !== 'rtl' && ![...el.closest('table')?.querySelectorAll('[rowspan]') ?? []].some((n) => { const b = n.getBoundingClientRect(); return !el.parentElement.contains(n) && b.top < outer.top - 0.3 && b.bottom > outer.top + 0.3 && b.left < r.left; });
      return [first ? r.left - outer.left : 0, r.top - outer.top];
    }
    if (cs.display === 'table-row' && !before) return [0, r.top - outer.top];
    return [0, next ? r.bottom - next.top : box(before) ? r.top - box(before).bottom : 0];
  }
  // The lines of a table without what two of its parts both have. The rule is the one of the browser: a hidden border
  // removes the line, then the wider one stays, then the stronger style, then the smaller part, and then the first.
  // A line that ends at another one goes to its far edge, so the corners of the table are closed, and only to the near
  // edge of a wider one. The stronger of two lines lies on top.
  function shared(lines, cells) {
    const flat = (n) => / (top|bottom)$/.test(n.name), kept = [];
    const strength = (style) => ['double', 'solid', 'dashed', 'dotted', 'ridge', 'outset', 'groove', 'inset'].indexOf(style);
    const order = lines.map((line, i) => ({ ...line, i })).sort((a, b) => (a.wide === b.wide ? 0 : b.wide - a.wide) || strength(a.style) - strength(b.style) || a.rank - b.rank || a.i - b.i);
    for (const { n } of order) {
      const [at, long, across, wide] = flat(n) ? ['ax', 'w', 'ay', 'h'] : ['ay', 'h', 'ax', 'w'], middle = n[across] + n[wide] / 2;
      n.paint = Math.max(0, ...cells.filter((c) => Math.min(c[at] + c[long], n[at] + n[long]) - Math.max(c[at], n[at]) > 0.3 && [c[across], c[across] + c[wide]].some((edge) => Math.abs(edge - middle) < 0.3)).map((c) => c.level));
      let parts = [[n[at], n[at] + n[long]]];
      const free = (from, to) => { parts = parts.flatMap(([a, b]) => [[a, Math.min(b, from)], [Math.max(a, to), b]]).filter(([a, b]) => b - a > 0.02); };
      for (const k of kept) {
        if (flat(k) === flat(n) && Math.abs(k[across] + k[wide] / 2 - middle) < 0.3) free(k[at], k[at] + k[long]);
      }
      for (const [a, b] of parts) {
        const next = !n.border && kept.find((k) => flat(k) === flat(n) && k.bg === n.bg && k.paint === n.paint && k[wide] === n[wide] && Math.abs(k[across] - n[across]) < 0.02 && (Math.abs(k[at] + k[long] - a) < 0.02 || Math.abs(k[at] - b) < 0.02));
        if (next) Object.assign(next, { [at]: Math.min(next[at], a), [long]: next[long] + b - a });
        else kept.push({ ...n, [at]: a, [long]: b - a });
      }
    }
    const ends = kept.map((n) => {
      const [at, long, across, wide] = flat(n) ? ['ax', 'w', 'ay', 'h'] : ['ay', 'h', 'ax', 'w'];
      const reach = (end) => kept.filter((k) => flat(k) !== flat(n) && Math.abs(k[at] + k[long] / 2 - end) < 0.3 && k[across] < n[across] + n[wide] && k[across] + k[wide] > n[across]).map((k) => k[long] > n[wide] + 0.01 ? -k[long] / 2 : k[long] / 2).sort((a, b) => Math.abs(b) - Math.abs(a))[0] ?? 0;
      return [n, at, long, reach(n[at]), reach(n[at] + n[long])];
    });
    for (const [n, at, long, before, after] of ends) { n[at] -= before; n[long] += before + after; }
    return kept.reverse().filter((n) => n.bg || n.border);
  }
  // A turned glyph, including a generated ::before or ::after, is still editable text.
  // A range gives its axis-aligned bounds after rotation. Measure the original lines
  // instead, then turn the frame around the centre of the visible box. That centre
  // already includes the translation and the effect of a custom transform origin.
  function turnedLabel(el, cs, bounds, ctx) {
    const [m, sx, sy] = transformOf(cs);
    if (sx !== sy || sx <= 0 || !m.is2D || m.a !== m.d || m.b !== -m.c || Math.abs(Math.hypot(m.a, m.b) - 1) > 1e-6) return;
    // Chromium serializes a two-dimensional rotate in degrees.
    if (cs.rotate !== 'none' && !/^-?[\d.]+deg$/.test(cs.rotate)) return;
    const angle = cs.rotate === 'none' ? 0 : parseFloat(cs.rotate);
    const rotate = P(angle + Math.atan2(m.b, m.a) * 180 / Math.PI);
    if (!rotate) return;
    const previous = el.getAttribute('style');
    try {
      el.style.setProperty('transform', 'none', 'important');
      el.style.setProperty('rotate', 'none', 'important');
      const nodes = walkOne(el, { ...ctx, turning: el, clip: null });
      const [frame] = nodes;
      // Crops come from the already turned page and must stay in screen coordinates.
      const hasCrop = n => n.raster || n.letters || n.native || n.children?.some(hasCrop) || (n.whole && hasCrop(n.whole));
      if (nodes.length !== 1 || frame.t !== 'frame' || hasCrop(frame)) return;
      const dx = bounds.left + scrollX + (bounds.width - frame.w) / 2 - frame.ax;
      const dy = bounds.top + scrollY + (bounds.height - frame.h) / 2 - frame.ay;
      function move(n) {
        n.ax += dx; n.ay += dy;
        if (n.whole) move(n.whole);
        n.children?.forEach(move);
      }
      move(frame);
      frame.rotate = rotate;
      return nodes;
    } finally {
      if (previous == null) el.removeAttribute('style'); else el.setAttribute('style', previous);
    }
  }
  function walkOne(el, ctx) {
    // Returns an array of specs: a flattened element returns its children's specs.
    if (el.nodeType !== 1 || ctx.floating?.has(el) && ctx.lifted !== el) return [];
    const tag = el.tagName;
    if (['SCRIPT', 'STYLE', 'LINK', 'META', 'NOSCRIPT', 'TEMPLATE', 'HEAD'].includes(tag)) return [];
    const cs = getComputedStyle(el);
    if (cs.display === 'none' || cs.visibility === 'hidden' && !el.firstElementChild || skipped(el, cs)) return [];
    // A part that is shown with a size of zero draws nothing.
    if (el !== ctx.root && transformed(el).some((k) => !(k > 0))) return [];
    const r = el.getBoundingClientRect();
    if (cs.display !== 'contents' && (r.width === 0 && r.height === 0) && !el.firstElementChild) return [];
    // A cell of several rows or one that stays in view can be seen while its row is not.
    if (cs.display !== 'contents' && !intersects(r, ctx.clip) && !(/^(TR|THEAD|TBODY|TFOOT)$/.test(tag) && [...el.querySelectorAll('td, th')].some((n) => intersects(n.getBoundingClientRect(), ctx.clip)))) return [];
    const svg = tag === 'svg' || tag === 'SVG';
    if (svg && (ctx.measuring || !instances.has(el))) {
      const icon = svgSpec(el, cs);
      // Keep text and other parts the editor cannot draw in a picture of this icon alone.
      const extra = icon.markup.replace(/<\/?(?:svg|path|g|circle|ellipse|line|polygon|polyline|rect|defs|clipPath|mask|linearGradient|radialGradient|stop)(?:\s+[\w-]+="[^"<>]*")*\s*\/?>/g, '');
      if (!extra.trim() && !/[{}]|\s(on\w+|href)=|url\((?!#)/i.test(icon.markup)) {
        // One that only holds definitions draws nothing, and the design tool refuses it.
        return /<(path|circle|ellipse|line|polygon|polyline|rect)[\s>]/.test(icon.markup.replace(/<defs[^]*?<\/defs>/g, '')) ? [icon] : [];
      }
    }
    if (el !== ctx.root && !ctx.turning && !el.firstElementChild && (cs.transform !== 'none' || cs.rotate !== 'none') &&
        cs.display !== 'inline' && el.textContent.trim() && (!instances.has(el) || ctx.measuring)) {
      const turned = turnedLabel(el, cs, r, ctx);
      if (turned) return turned;
    }
    const abspos = cs.position === 'absolute' || cs.position === 'fixed';
    // A screen-reader label clipped to an empty rectangle paints no letters.
    if (ctx.measuring && !ctx.unseen && (abspos && cs.clip === 'rect(0px, 0px, 0px, 0px)' || cs.clipPath === 'inset(50%)')) return walk(el, { ...ctx, unseen: true }).map((n) => ({ ...n, unseen: true }));
    const inst = !ctx.measuring && instances.get(el);
    if (inst) {
      const [shown, pictures] = instanceTexts(el, inst, ctx);
      const measured = instanceBoxes(el, inst);
      // The page can give the box round corners or a shadow of its own. The drawing compares them with those of the component.
      // The look is as the page shows it. The editor scales the whole component, including its own corners and shadows.
      const p = paintOf(el, cs, r), scale = scaleOf(el), look = { radius: p.radius, shadow: p.shadow, ground: !p.rasterBg && /^#[0-9a-f]{6}$/i.test(p.bg || '') ? p.bg : null, edge: p.border?.w, clip: /hidden|auto|scroll|clip/.test(cs.overflowX + cs.overflowY) };
      return [{ t: 'instance', name: inst.of, of: inst.of, locator: inst.locator, variant: inst.variant, text: inst.text, ...measured, look,
        ...(scale !== 1 && { scale }), ...(!natural(el) && { scaled: [0, 0, ...transformed(el)] }), ...shown, ...abs(r), absolute: abspos }, ...pictures];
    }
    if (tag === 'IMG') {
      let src = null;
      try { const c = document.createElement('canvas'); c.width = el.naturalWidth; c.height = el.naturalHeight; c.getContext('2d').drawImage(el, 0, 0); src = c.toDataURL('image/png'); } catch { /* cross origin */ }
      return [{ t: 'image', name: el.alt || 'image', ...abs(r), src, fit: cs.objectFit }];
    }
    // The browser paints these controls itself, so no style says how they look. A picture is the true shape.
    // A file input still has a browser-painted button with appearance set to none.
    if (svg || tag === 'INPUT' && (el.type === 'file' || ['checkbox', 'radio', 'range', 'color', 'date', 'time', 'month', 'week', 'datetime-local'].includes(el.type) && cs.appearance !== 'none') || tag === 'PROGRESS' || tag === 'METER') {
      const f = { t: 'frame', name: svg ? el.getAttribute('aria-label') || 'icon' : nameOf(el), ...abs(r), children: [], absolute: abspos, bg: null, raster: 'uic' + (++counter), substitute: true, shadow: null, radius: null, border: null, opacity: 1, clip: false, layout: null };
      mark(el, 'data-uic', f.raster);
      mark(el, 'data-uic-icon', '1');
      return [f, ...outline(el, cs, r).map(faded(+cs.opacity))];
    }
    const p = paintOf(el, cs, r);
    const opacity = +cs.opacity * (ctx.lifted === el ? ctx.floating.get(el).fade : 1);
    const clips = ['hidden', 'auto', 'scroll', 'clip'].includes(cs.overflowX) || ['hidden', 'auto', 'scroll', 'clip'].includes(cs.overflowY);
    // The window takes the scrolling of the body, so the body itself cuts nothing off.
    const open = ctx.floating && el === document.body && getComputedStyle(document.documentElement).overflow === 'visible';
    const isFlex = cs.display === 'flex' || cs.display === 'inline-flex';
    // What a script painted and what another document shows are no elements of this page, so they are pictures. The
    // frame of a page that could not be opened is hidden, and has none. One that is not known to have loaded stays
    // empty, and the placement check names it.
    const unloaded = tag === 'IFRAME' && el.hasAttribute('data-uic-unloaded');
    const embedded = tag === 'CANVAS' || tag === 'IFRAME' && !unloaded && cs.visibility !== 'hidden';
    const visual = embedded || unloaded || p.bg || p.rasterBg || p.shadow || p.border || opacity < 1;
    const childClip = clips && !open ? { left: Math.max(r.left, ctx.clip ? ctx.clip.left : -1e9), right: Math.min(r.right, ctx.clip ? ctx.clip.right : 1e9), top: Math.max(r.top, ctx.clip ? ctx.clip.top : -1e9), bottom: Math.min(r.bottom, ctx.clip ? ctx.clip.bottom : 1e9) } : ctx.clip;
    // An icon font glyph or an emoji (private-use or pictographic characters only) cannot be drawn by the design tool: keep it as a picture of the element.
    // One that a property holds is a text all the same.
    const iconic = !el.children.length && /^[\uE000-\uF8FF\p{Extended_Pictographic}\uFE0F\u200D\s]+$/u.test(el.textContent) && el.textContent.trim(), icon = iconic && values.has(plain(iconic));
    if (iconic && !icon) {
      const f = { t: 'frame', name: 'icon', ...abs(r), children: [], absolute: false, bg: null, raster: 'uic' + (++counter), substitute: true, shadow: null, radius: null, border: null, opacity: 1, clip: false, layout: null };
      mark(el, 'data-uic', f.raster); mark(el, 'data-uic-icon', '1');
      return [f];
    }
    // Children.
    const kids = [];
    if (!ctx.top || layered(cs)) ctx = { ...ctx, top: { kids, clip: ctx.top?.clip ?? ctx.clip } };
    const table = /^(inline-)?table$/.test(cs.display);
    if (table) ctx = { ...ctx, lines: [], cells: [], parts: cs.borderCollapse === 'collapse' ? [edges(cs, p, grid(el, r)), ...columns(el)] : [], level: 0, together: false, moved: [0, 0] };
    else if (ctx.lines && cs.display.startsWith('table-')) {
      const [x, y] = away(el, cs, r), moved = [ctx.moved[0] + x, ctx.moved[1] + y], own = { top: r.top - moved[1], right: r.right - moved[0], bottom: r.bottom - moved[1], left: r.left - moved[0] };
      ctx = { ...ctx, moved, ...(/^table-(row|(row|header|footer)-group)$/.test(cs.display) && { parts: [...ctx.parts, edges(cs, p, own)] }) };
      if (!ctx.together) ctx = { ...ctx, level: level(cs) || ctx.level, together: layered(cs) };
      if (cs.display === 'table-cell' && ctx.level > 0 && !moved.some((v) => Math.abs(v) > 0.3)) ctx.cells.push({ ax: r.left + scrollX, ay: r.top + scrollY, w: r.width, h: r.height, level: ctx.level });
    }
    if (tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'SELECT') kids.push(...formText(el, cs, ctx.measuring), ...clearMark(el, r));
    else {
      let run = [];
      const flush = () => { if (run.length) kids.push(...textNodes(run, el, cs, ctx).map((n) => icon && n.t === 'text' ? { ...n, icon } : n)); run = []; };
      for (const n of el.childNodes) {
        if (n.nodeType === 3) { if (!mute(el, cs)) run.push(n); }
        else if (n.nodeType === 1) {
          flush();
          const ns = getComputedStyle(n), own = ordered(n, ns), key = level(ns, own);
          // A box that is fixed to the window with an order of its own paints above everything around the boxes that hold
          // it, and none of those cuts it. So a dialog lies on the whole page and not only on its own part.
          const lift = !ctx.measuring && ns.position === 'fixed' && key > 0.5 && kids !== ctx.top.kids;
          for (const item of walk(n, { ...ctx, clip: lift ? ctx.top.clip : childClip })) {
            // The parts of a box that leaves no layer of its own keep their order, unless the browser paints them together.
            item.paint = layered(ns) || own ? key : item.paint || key;
            if (layered(ns)) sealed.add(item);
            else if (own) { sealed.add(item); pinned.add(item); }
            if (lift) { item.absolute = true; ctx.top.kids.push(item); } else kids.push(item);
          }
        }
      }
      flush();
      for (const [n, { host, key }] of ctx.floating ?? []) {
        if (host === el) for (const item of walk(n, { ...ctx, clip: childClip, lifted: n })) { item.paint = key; item.absolute = true; sealed.add(item); kids.push(item); }
      }
      // A component and its placed copies keep their layers alike, so only a page moves them.
      if (ctx.floating) lift(kids);
      if (el.shadowRoot) { /* not used by the site */ }
    }
    // Absolutely positioned ::before and ::after boxes with a fill (switch knobs, dots) become frames.
    for (const pe of ['::before', '::after']) {
      const ps = getComputedStyle(el, pe);
      if (ps.content === 'none' || ps.content === 'normal' || ps.display === 'none' || ps.position !== 'absolute') continue;
      let pw = parseFloat(ps.width), ph = parseFloat(ps.height);
      if (!(pw > 0 && ph > 0)) continue;
      if (ps.boxSizing === 'content-box') {
        const sum = (...names) => names.reduce((total, name) => total + (parseFloat(ps[name]) || 0), 0);
        pw += sum('paddingLeft', 'paddingRight', 'borderLeftWidth', 'borderRightWidth');
        ph += sum('paddingTop', 'paddingBottom', 'borderTopWidth', 'borderBottomWidth');
      }
      const pp = paintOf(el, ps, { width: pw, height: ph });
      if (!pp.bg && !pp.border && !pp.shadow) continue;
      let tx = 0, ty = 0;
      if (ps.transform && ps.transform !== 'none') { const m = new DOMMatrixReadOnly(ps.transform); tx = m.m41; ty = m.m42; }
      const bl = parseFloat(cs.borderLeftWidth) || 0, bt = parseFloat(cs.borderTopWidth) || 0;
      const left = ps.left !== 'auto' ? parseFloat(ps.left) : r.width - bl - (parseFloat(cs.borderRightWidth) || 0) - parseFloat(ps.right) - pw;
      const top = ps.top !== 'auto' ? parseFloat(ps.top) : r.height - bt - (parseFloat(cs.borderBottomWidth) || 0) - parseFloat(ps.bottom) - ph;
      kids.push({ t: 'frame', name: 'pseudo' + pe, ax: r.left + scrollX + bl + left + tx, ay: r.top + scrollY + bt + top + ty, w: pw, h: ph, children: [], absolute: true,
        bg: pp.bg, shadow: pp.shadow, radius: pp.radius, border: pp.border, opacity: +ps.opacity, clip: false, layout: null, raster: null });
    }
    // Two cells share a collapsed border. The browser draws it across the edge between them, half in each,
    // and above the colour of both. So the lines are layers of the table, after its cells. The colour of a cell
    // stops at its lines, so the lines of a positioned cell lie on it, and those of the other cells go under it.
    // The row, its group, the column and the table can have a border too, which each cell at their edge brings along.
    // The lines of a cell that is moved, such as a header that stays in view, remain at its own place under it.
    if (cs.borderCollapse === 'collapse' && (table || cs.display.startsWith('table-') && cs.display !== 'table-caption')) {
      if (cs.display === 'table-cell') {
        const [x, y] = ctx.moved ?? [0, 0], at = { t: r.top - y, r: r.right - x, b: r.bottom - y, l: r.left - x }, ax = at.l + scrollX, ay = at.t + scrollY;
        // A cell of several rows ends with the last of them.
        const last = el.rowSpan > 1 && [...el.closest('table')?.rows ?? []].find((n) => !n.contains(el) && Math.abs(n.getBoundingClientRect().bottom - r.bottom) < 0.3);
        const end = last && ((ls, lr) => edges(ls, paintOf(last, ls, lr), lr))(getComputedStyle(last), last.getBoundingClientRect());
        for (const part of [...(ctx.parts ?? []), ...(end ? [end] : []), edges(cs, p, { top: at.t, right: at.r, bottom: at.b, left: at.l })]) for (const [k, side] of Object.entries({ t: 'Top', b: 'Bottom', l: 'Left', r: 'Right' })) {
          const w = part.w[k], style = part.style[k], hidden = style === 'hidden', ink = part.color[k], dash = p.border && part.cs === cs ? p.broken[k] : /^(dashed|dotted)$/.exec(style)?.[0];
          if (!w && !hidden || Math.abs(at[k] - part.at[k]) > 0.3 && !(part.several && /[lr]/.test(k) && at[k] > part.at.l && at[k] < part.at.r)) continue;
          // A cell of several columns has the border of each of them along its part of the edge.
          const from = part.column ? Math.max(at.l, part.at.l) : at.l, long = part.column ? Math.min(at.r, part.at.r) - from : r.width;
          if (long < 1) continue;
          const box = { t: [from + scrollX, ay - w / 2, long, w], b: [from + scrollX, ay + r.height - w / 2, long, w], l: [ax - w / 2, ay, w, r.height], r: [ax + r.width - w / 2, ay, w, r.height] }[k];
          const line = { t: 'frame', name: 'border ' + side.toLowerCase(), ax: box[0], ay: box[1], w: box[2], h: box[3], children: [], absolute: true,
            bg: dash ? null : ink, raster: null, shadow: null, radius: null, opacity: 1, clip: false, layout: null,
            border: dash && ink ? { w: { t: 0, r: 0, b: 0, l: 0, [k]: w }, color: ink, dash } : null };
          if (ctx.lines) ctx.lines.push({ n: line, wide: hidden ? Infinity : w, style, rank: part.rank });
          else if (!hidden && ink) kids.push(line);
        }
      }
      p.border = null;
    }
    if (table) kids.push(...shared(ctx.lines, ctx.cells));
    const native = p.border && !p.rasterBg && nativeButton(el, cs);
    // The browser starts the box of a group of fields at the middle of its title, and leaves the border out behind it.
    const legend = tag === 'FIELDSET' && [...el.children].find((n) => { const s = n.tagName === 'LEGEND' && getComputedStyle(n); return s && s.display !== 'none' && s.float === 'none' && !/^(absolute|fixed)$/.test(s.position); });
    const edged = p.border && (p.colors || legend) && !native;
    if (legend && (p.bg || p.border || p.shadow)) {
      const l = legend.getBoundingClientRect(), down = Math.max(0, (l.height - (p.border?.w.t ?? 0)) / 2), one = p.border && { t: p.border.color, r: p.border.color, b: p.border.color, l: p.border.color };
      const box = { left: r.left, right: r.right, top: r.top + down, bottom: r.bottom, width: r.width, height: r.height - down };
      if (p.border) kids.unshift(...sides(box, { ...p, colors: p.colors ?? [one, one] }, [Math.round(l.left + scrollX), Math.round(l.right + scrollX)]));
      if ((p.bg || p.shadow) && !p.rasterBg) kids.unshift({ t: 'frame', name: 'ground', ...abs(box), children: [], absolute: true, bg: p.bg, raster: null, shadow: p.shadow, radius: p.radius, border: null, opacity: 1, clip: false, layout: null });
      // The picture of a gradient holds the colour under it.
      if (!p.rasterBg) p.bg = p.shadow = p.radius = null;
      p.border = null;
    } else if (edged) {
      // A box that cuts what it holds cuts it at the inner edge of the border, so the border lies above it.
      if (clips) kids.push(...sides(r, p, null, partOf(el)).map((n) => ({ ...n, paint: 1e9 })));
      else kids.unshift(...sides(r, p, null, partOf(el)));
      // Under a border that hides its edge, the browser draws the colour of a round box only to the middle of the border.
      if (p.radius && p.bg && ['t', 'r', 'b', 'l'].every((k) => p.border.w[k] && !p.broken?.[k] && p.colors[0][k]?.length === 7)) p.under = ['t', 'r', 'b', 'l'].map((k) => p.border.w[k] / 2);
      p.border = null;
    }
    // The browser paints the box of words on several lines once for each line. Only the first of them has the start of the
    // border and its corners, and only the last has the end, unless the style repeats them. A placed component can have
    // another number of lines, so its measures have the box of a single line too.
    const strips = cs.display === 'inline' && !p.rasterBg && !p.colors && (p.bg || p.border || p.shadow) ? [...el.getClientRects()].filter((b) => b.width && b.height) : [];
    if (strips.length > (ctx.measuring ? 0 : 1)) {
      kids.unshift(...strips.map((b, i) => {
        const { bg, shadow, radius, border } = paintOf(el, cs, b), whole = cs.webkitBoxDecorationBreak === 'clone', ends = [whole || !i, whole || i === strips.length - 1], [left, right] = cs.direction === 'rtl' ? ends.reverse() : ends;
        const w = border && { ...border.w, l: left ? border.w.l : 0, r: right ? border.w.r : 0 };
        return { t: 'frame', name: 'line ground', ...abs(b), children: [], absolute: true, bg, raster: null, shadow, radius: radius && [left, right, right, left].map((on, k) => on ? radius[k] : 0),
          border: border && { ...border, w }, opacity: 1, clip: !!shadow, layout: null, ...(!natural(el) && { scaled: [0, 0, ...transformed(el)] }) };
      }));
      if (strips.length > 1) p.bg = p.border = p.shadow = p.radius = null;
    }
    if (cs.display === 'list-item') kids.push(...marker(el, cs, r));
    const keep = occurrences?.has(el) || ctx.turning === el || visual || clips || isFlex && kids.length > 1 || tag === 'BUTTON' || tag === 'INPUT' || el === ctx.root || el.hasAttribute('data-name');
    const paintOrder = () => { if (kids.some((k) => k.paint)) { const order = new Map(kids.map((k, i) => [k, i])); kids.sort((a, b) => ((a.paint || 0) - (b.paint || 0)) || order.get(a) - order.get(b)); } };
    if (!isFlex) paintOrder();
    // A ring without blur is a line around the box. The first shadow in the list is on top.
    const rings = (p.shadow || '').split(', ').filter((s) => /^0 0 0 [\d.]+ [#r]/.test(s)).reverse().map((s) => around(r, p, 0, +s.split(' ')[3], s.split(' ')[4], 'ring'));
    const whole = p.shadow, focus = outline(el, cs, r);
    if (rings.length) p.shadow = p.shadow.split(', ').filter((s) => !/^0 0 0 [\d.]+ [#r]/.test(s)).join(', ') || null;
    let ring = [...rings, ...focus];
    if (!keep) {
      kids.push(...ring);
      for (const k of kids) if (abspos && !k.absolute && k.t !== 'text') k.absolute = k.absolute; // keep flags as they are
      return kids;
    }
    const f = {
      t: 'frame', name: nameOf(el), ...abs(r), children: kids, absolute: abspos,
      bg: p.bg, raster: null, shadow: p.shadow, radius: p.radius, border: p.border, opacity: opacity < 1 ? R(opacity) : 1, clip: clips && !open,
      layout: null,
    };
    // A sharp inner shadow starts inside the border. The editor starts it at the outer edge.
    const inset = f.border && /^inset 0 0 0 ([\d.]+) (\S+)$/.exec(f.shadow);
    if (inset) {
      const edge = f.border.w.t, width = Number(inset[1]);
      if (width > 0 && Object.values(f.border.w).every(v => v === edge) && 2 * edge < Math.min(f.w, f.h)) {
        const band = around(r, f, -edge - width, width, inset[2], 'inner shadow');
        band.radius = band.radius?.map(v => Math.max(0, v)) ?? null;
        if (ctx.measuring) band.unseen = true;
        kids.unshift(band);
        f.shadow = null;
      }
    }
    // The arrow of a list that the browser paints itself has no style either, and its picture holds the box too.
    const list = tag === 'SELECT' && cs.appearance !== 'none';
    if (list) f.border = f.radius = f.bg = null;
    if (native) {
      f.native = 'uic' + (++counter);
      mark(el, 'data-uic', f.native);
    }
    // A picture of the box must not hold the border that its own layers draw.
    if (edged) f.edged = true;
    // The browser does not move the edges of a scaled box to whole pixels.
    if (!natural(el)) { f.scaled = [0, 0, ...transformed(el)]; if (p.under) f.under = p.under; }
    if (unloaded) f.unloaded = true;
    if (embedded || unloaded) f.name = el.getAttribute('aria-label') || el.title || f.name;
    const paints = p.rasterBg && !legend && !list && !embedded && backgroundPaints(el, cs, r);
    if (paints) {
      f.gradients = paints;
      // A fade to transparent alone does not cover a picture behind the frame.
      if (paints.some(g => g.stops.every(s => s.opacity))) f.filled = true;
    } else if (p.rasterBg || list || embedded) {
      f.raster = 'uic' + (++counter);
      // An image file that the page shows is an image in the drawing too. Anything else is a stand-in for a drawing.
      f.substitute = list || embedded || /gradient\(|paint\(|element\(/.test(cs.backgroundImage);
      mark(el, 'data-uic', f.raster);
    }
    // The two lines in the corner of a text area that a person can pull larger.
    if (tag === 'TEXTAREA' && cs.resize !== 'none') {
      const right = Math.round(r.right - parseFloat(cs.borderRightWidth)) + scrollX, bottom = Math.round(r.bottom - parseFloat(cs.borderBottomWidth)) + scrollY;
      const dots = [...Array(7).keys()].map((i) => [6 + i, 12 - i]).concat([[10, 12], [11, 11], [12, 10]]), at = (l) => l.map(([x, y]) => `M${x} ${y}h1v1h-1z`).join('');
      // Each black point has a white one beside it, which shows on a dark ground.
      const beside = dots.filter(([x]) => x < 12).map(([x, y]) => [x + 1, y]);
      kids.push({ t: 'svg', name: 'resizer', ax: right - 15, ay: bottom - 15, w: 15, h: 15, absolute: true, opacity: 0.6,
        markup: `<svg xmlns="http://www.w3.org/2000/svg" width="15" height="15" viewBox="0 0 15 15"><path d="${at(dots)}" fill="#000000"/><path d="${at(beside)}" fill="#ffffff"/></svg>` });
    }
    if (isFlex) {
      // A flex child that is not itself positioned absolutely is a layout child.
      let layout = fitLayout(f, kids, cs);
      const flow = layout && kids.filter((k) => !k.absolute);
      // A row draws its boxes from the first to the last. It cannot hold one that reaches over a later one.
      if (flow && ctx.floating && flow.some((k, i) => flow.slice(i + 1).some((n) => (k.paint || 0) > (n.paint || 0) && meets(k, n)))) layout = null;
      if (layout) f.layout = layout;
      paintOrder();
      // The boxes of the row keep their own order. The ones above or below the row do not take part in it.
      if (layout) kids.forEach((k, i) => { if (!k.absolute) kids[i] = flow.shift(); });
    }
    // The browser cuts what a box holds at the inner edge of its border, and the design tool at the outer edge, over the
    // border. So the border is a layer above the content when some of that reaches it. A placed component does not
    // need the layer in its measures.
    if (clips && f.border && !list && !embedded && !native) {
      const { w } = f.border, over = (x, y, n) => x < f.ax + w.l - 0.01 || y < f.ay + w.t - 0.01 || x + n.w > f.ax + f.w - w.r + 0.01 || y + n.h > f.ay + f.h - w.b + 0.01;
      // A part that starts in a round corner between two borders gets the round corner of their inner edge, which is what the
      // browser leaves of it. One with a border, a shadow or a cut of its own there keeps its shape, since these would bend too.
      const turns = [['l', 't'], ['r', 't'], ['r', 'b'], ['l', 'b']].map(([h, v], i) => ({ i, h, v, q: R((f.radius?.[i] ?? 0) - w[h]) })).filter(({ h, v, q }) => w[h] && w[h] === w[v] && q > 0);
      const fit = (n, turns) => {
        const look = n.t === 'instance' ? n.look : n, side = look.edge ?? n.border?.w ?? {}, solid = n.bg || n.gradients || n.raster || n.border || n.shadow || /^(image|svg|instance)$/.test(n.t);
        // Its border and its shadow can be layers in it too.
        const parted = n.native || n.children?.some((c) => /^(border|shadow|ring)$/.test(c.name));
        const rest = turns.filter(({ i, h, v, q }) => {
          if (Math.abs(h === 'l' ? n.ax - f.ax - w.l : f.ax + f.w - w.r - n.ax - n.w) > 0.01 || Math.abs(v === 't' ? n.ay - f.ay - w.t : f.ay + f.h - w.b - n.ay - n.h) > 0.01) return false;
          if (!solid) return true;
          if (parted || look.shadow || look.clip || side[h] || side[v] || !(/^(frame|image)$/.test(n.t) || look.ground)) return false;
          if (!(look.radius?.[i] >= q)) look.radius = [0, 1, 2, 3].map((k) => k === i ? q : look.radius?.[k] ?? 0);
          return true;
        });
        if (rest.length) n.children?.forEach((c) => fit(c, rest));
      };
      if (!ctx.measuring && turns.length) kids.forEach((n) => fit(n, turns));
      // The parts of a placed component have their places in it.
      const inside = (x, y, n) => over(x + n.x, y + n.y, n) || (n.children || []).some((c) => inside(x + n.x, y + n.y, c));
      const reaches = (n) => over(n.ax, n.ay, n) || !n.clip && (n.children || []).some(reaches) || (n.boxes || []).some((b) => inside(n.ax, n.ay, b));
      if (ctx.measuring || kids.some(reaches)) {
        kids.push({ t: 'frame', name: 'border', paint: 1e9, ...abs(r), children: [], absolute: true, bg: null, raster: null, shadow: null, radius: f.radius, border: f.border, opacity: 1, clip: false, layout: null, ...(ctx.measuring && { unseen: true }) });
        f.border = null;
        f.edged = true;
      }
    }
    // Absolutely positioned children of the browser stay absolute in the design too.
    for (const k of kids) if (!k.absolute) k.absolute = !f.layout;
    // The boxes that lie in a placed component, each with its place on the page.
    const placed = (n, test) => (function all(boxes, x, y) { return (boxes || []).every((b) => test({ ...b, ax: x + b.x, ay: y + b.y }) && all(b.children, x + b.x, y + b.y)); })(n.boxes, n.ax, n.ay);
    // Between an opaque box and a line around it, the page would show at the round corners. The browser paints such a
    // ring below the box, and so does the design tool with a shadow of a box that cuts what it holds. A placed
    // component may have such a layer or not, so its measures do not need it.
    if (rings.length && !focus.length && !p.rasterBg && !f.raster && !f.native && /^#[0-9a-f]{6}$/i.test(f.bg || '')) {
      const room = Math.max(0, ...(f.radius || [])) * 0.3, inner = (n) => (n.children || []).every(inner) && placed(n, roomy) && roomy(n), roomy = (n) => !n.shadow &&
        [n.ax - f.ax, n.ay - f.ay, f.ax + f.w - n.ax - n.w, f.ay + f.h - n.ay - n.h].every((v) => v >= (n.t === 'text' ? -0.01 : room - 0.01));
      // A box that cuts its content has the shadow whatever it holds, also when a placed component is measured.
      if (f.clip || !ctx.measuring && kids.every(inner)) { f.shadow = whole; f.clip = true; ring = []; }
      else {
        // Something reaches over the edge, and it lies above the ring. So the shadow gets a layer of its own at the bottom.
        kids.unshift({ ...f, name: 'shadow', children: [], shadow: whole, absolute: true, layout: null, opacity: 1, clip: true, ...(ctx.measuring && { unseen: true }) });
        f.shadow = f.border = null; ring = [];
      }
    }
    // The design tool makes a shadow wider or narrower only when the box cuts what it holds.
    if (!f.clip && /(^|, )(inset )?\S+ \S+ \S+ (?!0 )\S+ [#r]/.test(f.shadow || '')) {
      const inside = (n) => within(n) && placed(n, within) && (n.children || []).every(inside), within = (n) => n.ax >= f.ax - 0.01 && n.ay >= f.ay - 0.01 && n.ax + n.w <= f.ax + f.w + 0.01 && n.ay + n.h <= f.ay + f.h + 0.01 && !(n.shadow && !/inset/.test(n.shadow));
      if (!ring.length && kids.every(inside)) f.clip = true;
      else if (/^#[0-9a-f]{6}$/i.test(f.bg || '')) {
        kids.unshift({ ...f, name: 'shadow', children: [], absolute: true, layout: null, opacity: 1, clip: true, ...(ctx.measuring && { unseen: true }) });
        f.shadow = f.border = null;
      }
    } else if (ctx.floating && !f.clip && !f.raster && !f.native && /(^|, )(?!inset )\S/.test(f.shadow || '') && /^#[0-9a-f]{6}$/i.test(f.bg || '')) {
      // The design tool also gives the shadow to what hangs out of the box, such as a list under a field. The browser
      // does not, so the shadow gets a layer of its own then. A component keeps its shadow, since its placed copies need the
      // same layers whatever hangs out of them.
      const inside = (n) => within(n) && placed(n, within) && (n.clip || (n.children || []).every(inside)), within = (n) => n.ax >= f.ax - 1 && n.ay >= f.ay - 1 && n.ax + n.w <= f.ax + f.w + 1 && n.ay + n.h <= f.ay + f.h + 1;
      if (!kids.every(inside)) {
        kids.unshift({ ...f, name: 'shadow', children: [], absolute: true, layout: null, opacity: 1, clip: true });
        f.shadow = f.border = null;
      }
    }
    // The browser draws the ring of a box above what the box holds, but below the positioned parts in it. The layer of
    // the border is at the top only for the drawing, so a ring on it stays above it.
    let under = kids.length;
    while (under && kids[under - 1].paint > 0) under--;
    const above = kids.slice(under), line = above.some((k) => k.paint === 1e9) ? Math.max(...['Top', 'Right', 'Bottom', 'Left'].map((side) => parseFloat(cs['border' + side + 'Width']) || 0)) * scaleOf(el) : 0;
    const inner = (n) => n.ax >= f.ax + line - 0.01 && n.ay >= f.ay + line - 0.01 && n.ax + n.w <= f.ax + f.w - line + 0.01 && n.ay + n.h <= f.ay + f.h - line + 0.01;
    if (ring.length && above.some((k) => k.paint < 1e9) && (!f.clip && !line || ring.every(inner))) { kids.splice(under, 0, ...ring); return [f]; }
    // The box keeps its rings, so a component stays one layer. One that cuts its content cannot.
    if (f.clip) return [f, ...ring.map(faded(opacity))];
    kids.push(...ring);
    return [f];
  }

  // A ring that is no part of its box does not have the opacity of the box, so it gets the same one.
  const faded = (opacity) => (n) => opacity < 1 ? { ...n, opacity: R(opacity) } : n;
  // The outline of a focused element: a ring around the box that takes no room in the layout.
  function outline(el, cs, r) {
    const k = scaleOf(el), w = R(parseFloat(cs.outlineWidth) * k), c = cs.outlineStyle !== 'none' && color(cs.outlineColor);
    if (cs.outlineStyle === 'none' || cs.visibility !== 'visible' || !(w > 0) || !c) return [];
    const off = Math.max(-Math.min(r.width, r.height) / 2, (parseFloat(cs.outlineOffset) || 0) * k);
    const p = paintOf(el, cs, r);
    // The browser's own ring around a button that it paints itself lies on the border and is two pixels wide, with a
    // white line around it on a light page.
    if (cs.outlineStyle === 'auto' && nativeButton(el, cs)) {
      const own = { ...p, radius: [2.5, 2.5, 2.5, 2.5] };
      return [...(cs.colorScheme.includes('dark') ? [] : [around(r, own, off, 1, '#ffffff', 'outline')]), around(r, own, off - 2, 2, c, 'outline')];
    }
    return [around(r, p, off, w, c, 'outline', /^(dashed|dotted)$/.exec(cs.outlineStyle)?.[0])];
  }
  function around(r, p, off, w, c, name, dash) {
    const out = off + w;
    return { t: 'frame', name, ax: r.left + scrollX - out, ay: r.top + scrollY - out, w: r.width + 2 * out, h: r.height + 2 * out,
      children: [], absolute: true, bg: null, raster: null, shadow: null, radius: p.radius ? p.radius.map((v) => v ? R(v + out) : 0) : null,
      border: { w: { t: w, r: w, b: w, l: w }, color: c, ...(dash && { dash }) }, opacity: 1, clip: false, layout: null };
  }

  // The two numbers of every item of a list: the browser's own, and the one of `counter(list-item)`. In Chromium
  // that counter ignores `value` and the length of a reversed list. One capture reads each list once.
  let numbers = new WeakMap();
  function numbersOf(list) {
    if (numbers.has(list)) return numbers.get(list);
    const items = [...list.children].filter((n) => getComputedStyle(n).display === 'list-item'), step = list.reversed ? -1 : 1, all = new Map();
    let n = list.reversed && !list.hasAttribute('start') ? items.length : list.start ?? 1, counter = list.reversed && !list.hasAttribute('start') ? 0 : n;
    for (const item of items) { if (item.tagName === 'LI' && item.hasAttribute('value')) n = item.value; all.set(item, [n, counter]); n += step; counter += step; }
    numbers.set(list, all);
    return all;
  }

  // The number of a list item in a style, or null for a style that has another kind of mark.
  function itemNumber(el, type, counter = 0) {
    const list = el.parentElement;
    if (!/^(OL|UL|MENU)$/.test(list?.tagName)) return null;
    const n = numbersOf(list).get(el)?.[counter];
    const letters = (first, count) => { let out = ''; for (let v = n; v > 0; v = Math.floor((v - 1) / count)) out = String.fromCodePoint(first.codePointAt(0) + (v - 1) % count) + out; return out; };
    const roman = () => { let v = n, out = ''; for (const [sign, value] of [['m', 1000], ['cm', 900], ['d', 500], ['cd', 400], ['c', 100], ['xc', 90], ['l', 50], ['xl', 40], ['x', 10], ['ix', 9], ['v', 5], ['iv', 4], ['i', 1]]) for (; v >= value; v -= value) out += sign; return out; };
    const plain = type === 'decimal' || !/^((lower|upper)-(alpha|latin|roman)|decimal-leading-zero)$/.test(type) ? type === 'decimal' && String(n)
      : type === 'decimal-leading-zero' ? (n < 0 ? '-' : '') + String(Math.abs(n)).padStart(2, '0')
      : n < 1 || /roman/.test(type) && n > 3999 ? String(n) : /roman/.test(type) ? roman() : letters('a', 26);
    return plain ? /^upper/.test(type) ? plain.toUpperCase() : plain : null;
  }

  // The text of the mark of a list style, with the space after it.
  function listMark(el, type) {
    if (/^"/.test(type)) return type.slice(1, -1).replace(/\\(.)/g, '$1');
    const number = itemNumber(el, type);
    return number && number + '. ';
  }

  // The text that the page itself gives a mark: quoted parts and the number of the item. Null for any other content.
  function ownMark(el, content) {
    let text = '';
    for (const [part, quoted, style] of content.matchAll(/"((?:[^"\\]|\\.)*)"|counter\(list-item(?:, ([\w-]+))?\)|\S+/g)) {
      // Only the text for a screen reader comes after a slash.
      if (part === '/') break;
      const piece = quoted !== undefined ? quoted.replace(/\\(.)/g, '$1') : part.startsWith('counter(list-item') ? itemNumber(el, style || 'decimal', 1) : null;
      if (piece === null) return null;
      text += piece;
    }
    return text;
  }

  // The triangle of a <details>. Its sizes are 0.66 of the letters for its square and 0.4 for the room after it. The square
  // stands on the line of the first word, or on a line of its own above a block, and that line is a whole row of pixels.
  function triangle(el, cs, ms, r, first, { inside, rtl, ink, open }) {
    // The browser lays a part out in its natural size before it shows it larger or smaller, so the numbers here are natural ones.
    let part = el;
    while (!natural(part.parentElement)) part = part.parentElement;
    const [kx, ky] = transformed(el), zoom = el.currentCSSZoom ?? 1, px = (v) => parseFloat(v) * zoom, from = natural(el) ? { left: -scrollX, top: -scrollY } : part.getBoundingClientRect();
    const across = (v) => (v - from.left) / kx, down = (v) => (v - from.top) / ky;
    const step = (v) => Math.floor(v * 64) / 64, font = parseFloat(ms.fontSize), size = step(font * zoom * 0.66), room = step(font * zoom * 0.4);
    if (!(size > 0 && kx > 0 && ky > 0)) return [];
    const own = face(ms.fontFamily.split(',')[0].trim().replace(/^["']|["']$/g, ''), ms.fontWeight);
    ascent(ms, own.font, own.weight, font, zoom);
    const [up, low] = ascents[[own.font, own.weight, ms.fontStyle === 'italic' ? 'italic' : 'normal', R(font * zoom)].join('|')];
    let line = null;
    if (first) {
      const range = document.createRange(), at = first.data.search(/\S/);
      range.setStart(first, at); range.setEnd(first, at + 1);
      line = range.getBoundingClientRect();
      for (let a = first.parentElement; line && a !== el; a = a.parentElement) if (!/^(inline|contents)/.test(getComputedStyle(a).display)) line = null;
    }
    const left = across(r.left) + px(cs.borderLeftWidth) + px(cs.paddingLeft), right = across(r.right) - px(cs.borderRightWidth) - px(cs.paddingRight);
    const middle = line ? down(line.top + line.height / 2) : down(r.top) + px(cs.borderTopWidth) + px(cs.paddingTop) + (px(cs.lineHeight) || up + low) / 2;
    const base = Math.round(middle + (up - low) / 2), third = Math.floor(up * 2 / 3);
    // A line that is not at the start of its box takes the triangle with it.
    const moved = line && !['start', 'justify', rtl ? 'right' : 'left'].includes(cs.textAlign);
    const x = !inside ? (rtl ? right + third : left - third - size) : moved ? (rtl ? across(line.right) + room : across(line.left) - room - size) : rtl ? right - size : left;
    // The layer has whole pixels, so that the triangle in it keeps its part of a pixel.
    const ax = Math.floor(x), w = Math.ceil(x + size) - ax, h = Math.ceil(size), points = open ? [[0, 0.07], [1, 0.07], [0.5, 0.93]] : rtl ? [[1, 0], [0.14, 0.5], [1, 1]] : [[0, 0], [0.86, 0.5], [0, 1]];
    const [W, H] = [w * kx, h * ky].map(P);
    return [{ t: 'svg', name: 'marker', ax: ax * kx + from.left + scrollX, ay: (base - h) * ky + from.top + scrollY, w: W, h: H, absolute: true, ...(!natural(el) && { scaled: [0, 0, kx, ky] }),
      markup: `<svg xmlns="http://www.w3.org/2000/svg" width="${W}" height="${H}" viewBox="0 0 ${W} ${H}"><path d="M${points.map(([u, v]) => P((x - ax + u * size) * kx) + ' ' + P((h - size + v * size) * ky)).join('L')}Z" fill="${ink}"/></svg>` }];
  }

  // The mark of a list item has no box that a script can read. Its place follows Chromium's own rule for the font.
  function marker(el, cs, r) {
    const ms = getComputedStyle(el, '::marker'), own = ms.content === 'normal' ? null : ownMark(el, ms.content), type = own === null ? cs.listStyleType : '', ink = color(ms.color);
    const inside = cs.listStylePosition !== 'outside', rtl = cs.direction === 'rtl';
    // The page can give the mark a text of its own, which may be empty. One that cannot be read keeps the number of the list.
    if (!ink || own === null && (ms.content === 'none' || type === 'none' || cs.listStyleImage !== 'none')) return [];
    const walker = document.createTreeWalker(el, NodeFilter.SHOW_TEXT);
    let first; while ((first = walker.nextNode()) && !first.data.trim());
    if (/^disclosure-(open|closed)$/.test(type)) return triangle(el, cs, ms, r, first, { inside, rtl, ink, open: type === 'disclosure-open' });
    if (!first) return [];
    const range = document.createRange(), at = first.data.search(/\S/);
    range.setStart(first, at); range.setEnd(first, at + 1);
    const line = range.getBoundingClientRect(), size = parseFloat(ms.fontSize), font = face(ms.fontFamily.split(',')[0].trim().replace(/^["']|["']$/g, ''), ms.fontWeight);
    ascent(ms, font.font, font.weight, size);
    const [up, down] = ascents[[font.font, font.weight, ms.fontStyle === 'italic' ? 'italic' : 'normal', R(size)].join('|')];
    const left = r.left + parseFloat(cs.paddingLeft) + parseFloat(cs.borderLeftWidth) + scrollX, right = r.right - parseFloat(cs.paddingRight) - parseFloat(cs.borderRightWidth) + scrollX;
    const base = line.top + (line.height - up - down) / 2 + scrollY;
    const third = Math.floor(up * 2 / 3), dot = Math.floor((third + 1) / 2);
    if (['disc', 'circle', 'square'].includes(type)) {
      const gap = inside ? 0 : third + 7;
      const ax = rtl ? right + gap - dot : left - gap, ay = base + Math.floor(3 * (up - third) / 2);
      // The hollow circle has a stroke centred on its edge.
      if (type === 'circle') {
        const side = dot + 2;
        return [{ t: 'svg', name: 'marker', ax: ax - 1, ay: ay - 1, w: side, h: side, absolute: true,
          markup: `<svg width="${side}" height="${side}"><circle cx="${side / 2}" cy="${side / 2}" r="${dot / 2}" fill="none" stroke="${ink}"/></svg>` }];
      }
      return [{ t: 'frame', name: 'marker', ax, ay, w: dot, h: dot, children: [], absolute: true,
        bg: ink, border: null,
        radius: type === 'square' ? null : [dot / 2, dot / 2, dot / 2, dot / 2], shadow: null, raster: null, opacity: 1, clip: false, layout: null }];
    }
    // Inside the item the mark stands before the first word, unless a block of its own holds that word.
    for (let a = first.parentElement; inside && a !== el; a = a.parentElement) if (getComputedStyle(a).display !== 'inline') return [];
    const whole = own ?? listMark(el, type), mark = whole?.trim();
    if (!mark || inside && rtl) return [];
    record(ms, el, mark);
    // The browser gives the digits of a mark one width, whatever the font of the list says.
    const [all, w] = advances(ms, [whole, whole.trimEnd()], 'word-spacing'), lh = up + down;
    // From right to left, the point is on the left of the number.
    const text = rtl && whole !== mark ? mark.replace(/^(.*)\.$/, '.$1') : mark, ax = inside ? line.left + scrollX - all : rtl ? right + all - w : left - all;
    // A mark with a character whose font the drawing cannot have is one picture.
    const holes = pictured.get(lookOf(ms, el));
    if (holes && characters(mark).some(([c]) => holes.has(c))) {
      const picture = pictureOf(el, { text, left: ax - scrollX, right: ax + w - scrollX, top: base - scrollY, bottom: base + lh - scrollY });
      return [{ ...picture, absolute: true, letters: { ...picture.letters, mark: ms.color } }];
    }
    return [{ t: 'text', name: text, text, extra: true, trunc: false, ax, ay: base, w, h: lh, lines: 1, absolute: true,
      ...font, families: ms.fontFamily.split(',').map((x) => x.trim().replace(/^["']|["']$/g, '')), size, italic: ms.fontStyle === 'italic', lh, ls: ms.letterSpacing === 'normal' ? 0 : parseFloat(ms.letterSpacing),
      color: ink, align: 'left', deco: null, features: features(ms) }];
  }

  // Turn ::before and ::after boxes into elements, so that they are measured like any other box. A box stays
  // as it was when an element beside it would move or change its style, unless only its room is measured.
  function realise(root, measure) {
    const rule = document.createElement('style');
    rule.textContent = '[data-uic-before]::before,[data-uic-after]::after{content:none!important}';
    document.head.append(rule);
    undo.push(() => rule.remove());
    const look = (el) => [el, ...el.children, ...(el === root ? [] : el.parentElement?.children ?? [])].filter((n) => n.tagName !== 'UIC-PSEUDO').map((n) => {
      const b = n.getBoundingClientRect(), s = getComputedStyle(n);
      return [b.x, b.y, b.width, b.height].map((v) => Math.round(v * 20)).join() + s.color + s.backgroundColor + s.fontWeight + s.display + s.borderTopWidth + s.borderLeftWidth;
    }).join('|');
    for (const el of [root, ...root.querySelectorAll('*')]) {
      if (el.closest('svg') || /^(INPUT|TEXTAREA|SELECT|IMG|VIDEO|CANVAS|IFRAME|OPTION|UIC-PSEUDO)$/.test(el.tagName)) continue;
      for (const at of ['before', 'after']) {
        const ps = getComputedStyle(el, '::' + at);
        if (ps.content === 'none' || ps.content === 'normal' || ps.display === 'none') continue;
        const parts = ps.content.match(/^(?:"((?:[^"\\]|\\.)*)"\s*)+$/);
        const runs = parts ? null : window.uiCapture.counters.get(el)?.[at];
        const text = parts ? [...ps.content.matchAll(/"((?:[^"\\]|\\.)*)"/g)].map((m) => m[1].replace(/\\(.)/g, '$1')).join('') : runs?.join('') ?? null;
        const p = paintOf(el, ps, { width: 1e6, height: 1e6 });
        if (text === null || !text && !p.bg && !p.rasterBg && !p.border && !p.shadow) continue;
        const box = document.createElement('uic-pseudo'), was = look(el);
        for (const name of ps) if (name !== 'content') box.style.setProperty(name, ps.getPropertyValue(name));
        box.setAttribute('data-name', 'pseudo::' + at);
        box.setAttribute('data-uic-extra', '');
        // Chromium shapes the counter and the words around it separately.
        if (runs?.length > 1) {
          for (const run of runs) {
            const part = document.createElement('uic-part');
            part.textContent = run;
            box.append(part);
          }
        } else box.textContent = text;
        el.setAttribute('data-uic-' + at, '');
        if (at === 'before') el.prepend(box); else el.append(box);
        const back = () => { box.remove(); el.removeAttribute('data-uic-' + at); };
        if (!measure && look(el) !== was) back(); else undo.push(back);
      }
    }
  }

  function relativize(node, ox, oy) {
    const x = P(node.ax - ox), y = P(node.ay - oy);
    node.x = x; node.y = y; delete node.ax; delete node.ay;
    if (node.children) for (const c of node.children) relativize(c, node.x + ox, node.y + oy);
    // The whole text starts at its own leftmost line.
    if (node.whole) { node.whole.x = P(node.whole.ax - ox); node.whole.y = P(node.whole.ay - oy); }
    return node;
  }
  const count = (n) => 1 + (n.children ? n.children.reduce((s, c) => s + count(c), 0) : 0);

  // ---- public API ----------------------------------------------------------------------
  window.uiCapture = {
    /** Freeze everything that changes without the user: animations, transitions, the caret. Letters are drawn in
     *  their own shapes, as on a dense screen, because the design tool does not fit them to the pixels as Linux does. */
    freeze(focus) {
      this.frozen = true;
      const st = document.createElement('style');
      st.textContent = '*,*::before,*::after{animation:none!important;transition:none!important;caret-color:transparent!important;text-rendering:geometricPrecision!important;scroll-behavior:auto!important}' +
        // The outline that a click leaves behind is not a style of the page. A state that is captured focused keeps it.
        (focus ? '' : ':focus:not(:focus-visible){outline:none!important}');
      document.head.appendChild(st);
      undo.push(() => st.remove());
      // A page of the same origin inside this one stands still as well. The capture has it as a picture.
      for (const frame of document.querySelectorAll('iframe')) if (frame.contentDocument?.documentElement) {
        const still = st.cloneNode(true);
        frame.contentDocument.documentElement.append(still);
        undo.push(() => still.remove());
      }
      this.join();
    },
    /** A program that puts a text together from parts leaves a node for each part, and the browser starts each part on a
     *  step of its own. The drawing holds one text, so the picture shows one as well. The program can still change a
     *  part that is off the page then, so the parts come back before they are joined again. */
    join() {
      split();
      const texts = document.createTreeWalker(document.body, NodeFilter.SHOW_TEXT), groups = [];
      while (texts.nextNode()) {
        const n = texts.currentNode;
        if (n.previousSibling?.nodeType === 3) groups.at(-1).push(n); else groups.push([n]);
      }
      for (const [first, ...rest] of groups) if (rest.length) {
        const own = first.data;
        for (const n of rest) { first.data += n.data; n.remove(); }
        parts.push({ first, own, rest, whole: first.data });
      }
    },
    counters: new WeakMap(),
    markCounters(root) {
      const before = undo.length;
      const found = [root, ...root.querySelectorAll('*')].filter(el =>
        ['::before', '::after'].some(at => /\bcounters?\(/.test(getComputedStyle(el, at).content)));
      found.forEach((el, i) => mark(el, 'data-uic-counter', String(i)));
      return found.length ? before : null;
    },
    /** Say that an element is an instance of a component; screens captured later place the instance. */
    markInstance(el, of, variant, text, locator) { instances.set(el, { of, variant, text, locator }); mark(el, 'data-uic-instance', of); },
    clearInstances() { instances.clear(); },
    hint, withinLimits, observe, reactChunks,
    selectorMatches(root) {
      const matches = {};
      for (const el of [root, ...root.querySelectorAll('*')]) {
        if (selectors.has(el) && occurrences.has(el)) matches[occurrences.get(el)] = selectors.get(el);
      }
      return matches;
    },
    resetMeasurements(before) {
      this.restore(before);
      counter = 0;
      occurrences = undefined;
      letters.clear();
    },
    ascents,
    /** Takes back what the capture changed on the page. */
    changes: () => undo.length,
    restore(to = 0) { while (undo.length > to) undo.pop()(); if (!to) split(); },
    /** What an element and everything visible in it paints, with shadows, outlines and overflow, in the window. */
    ink(root) {
      // A box of ::before or ::after has no measures of its own, so it is an element while this looks.
      const before = undo.length;
      scales = new WeakMap();
      realise(root, true);
      try { return this.inkOf(root); } finally { this.restore(before); }
    },
    inkOf(root) {
      const all = root.getBoundingClientRect(), box = { left: all.left, top: all.top, right: all.right, bottom: all.bottom };
      const add = (r, clip) => {
        const left = Math.max(r.left, clip.left), top = Math.max(r.top, clip.top), right = Math.min(r.right, clip.right), bottom = Math.min(r.bottom, clip.bottom);
        if (right <= left || bottom <= top) return;
        box.left = Math.min(box.left, left); box.top = Math.min(box.top, top); box.right = Math.max(box.right, right); box.bottom = Math.max(box.bottom, bottom);
      };
      // Nothing left of or above the page is ever shown.
      (function visit(el, clip) {
        const cs = getComputedStyle(el), r = el.getBoundingClientRect();
        if (cs.display === 'none' || +cs.opacity === 0 || skipped(el, cs)) return;
        if (cs.visibility === 'visible' && cs.display !== 'contents') {
          const p = paintOf(el, cs, r), wide = (x, y, by) => add({ left: r.left + x - by, top: r.top + y - by, right: r.right + x + by, bottom: r.bottom + y + by }, clip);
          if (p.bg || p.rasterBg || p.border || /^(IMG|svg|INPUT|TEXTAREA|SELECT|PROGRESS|METER|CANVAS|VIDEO)$/.test(el.tagName)) wide(0, 0, 0);
          for (const s of (p.shadow || '').split(', ')) {
            const [x, y, blur, spread] = s.split(' ').map(parseFloat);
            if (Number.isFinite(x)) wide(x, y, blur + spread);
          }
          if (outline(el, cs, r).length) wide(0, 0, (parseFloat(cs.outlineWidth) + (parseFloat(cs.outlineOffset) || 0)) * scaleOf(el));
          for (const n of el.childNodes) if (n.nodeType === 3 && n.data.trim() && !mute(el, cs)) {
            const range = document.createRange();
            range.selectNodeContents(n);
            for (const line of range.getClientRects()) add(line, clip);
          }
        }
        if (el.tagName === 'svg') return;
        const cut = (v) => ['hidden', 'auto', 'scroll', 'clip'].includes(v), inner = { ...clip };
        if (cut(cs.overflowX) || cut(cs.overflowY)) {
          inner.left = Math.max(clip.left, r.left); inner.top = Math.max(clip.top, r.top); inner.right = Math.min(clip.right, r.right); inner.bottom = Math.min(clip.bottom, r.bottom);
        }
        for (const child of el.children) visit(child, inner);
      })(root, { left: -scrollX, top: -scrollY, right: 1e9, bottom: 1e9 });
      return box;
    },
    /** Capture an element as one node tree. The root is placed at 0,0. */
    node(el, opts = {}) {
      numbers = new WeakMap(); scales = new WeakMap();
      if (opts.viewport) {
        const W = Math.max(innerWidth, document.documentElement.scrollWidth);
        const H = Math.max(innerHeight, document.documentElement.scrollHeight);
        const ctx = { root: el, clip: { left: 0, right: W, top: 0, bottom: H }, floating: floating(), locators: opts.locators };
        realise(el);
        const kids = walk(el, ctx);
        const bgc = color(getComputedStyle(el).backgroundColor) || color(getComputedStyle(document.documentElement).backgroundColor) || '#ffffff';
        const root = { t: 'frame', name: opts.name || 'page', ax: 0, ay: 0, w: W, h: H, children: kids, bg: bgc, clip: true, opacity: 1, layout: null, absolute: false };
        for (const k of kids) k.absolute = true;
        relativize(root, 0, 0); root.x = 0; root.y = 0;
        (function clean(n) { delete n.extra; delete n.whole; delete n.parts; n.children = n.children?.filter((c) => !c.blank); (n.children || []).forEach(clean); })(root);
        return root;
      }
      const r = el.getBoundingClientRect();
      const ctx = { root: el, clip: opts.clip === false ? null : this.ink(el) };
      // The element itself must not be taken for an instance of the component it defines.
      const own = instances.get(el); instances.delete(el);
      realise(el);
      const out = walk(el, ctx);
      if (own) instances.set(el, own);
      const root = out.length === 1 ? out[0] : { t: 'frame', name: nameOf(el), ...abs(r), children: out, clip: false, opacity: 1, layout: null };
      // A clipped component with a separate outline gets a wrapper. Place
      // the whole component, including that outline, through one occurrence.
      if (out.length > 1 && occurrences?.has(el)) {
        delete out[0].occurrence;
        root.occurrence = occurrences.get(el);
      }
      relativize(root, root.ax, root.ay);
      root.x = 0; root.y = 0; root.absolute = false;
      if (opts.name) root.name = opts.name;
      return root;
    },
    /** A component definition: the node tree plus the text layers that become component properties. An icon
     *  of letters is a text only when `defaults` has it as the value of a property. */
    component(el, name, variant, textProps = {}, defaults = {}) {
      values = new Set(Object.values(defaults).map(plain));
      let spec;
      try { spec = this.node(el, { name: variantName(variant) }); } finally { values = new Set(); }
      const flat = []; (function f(n) { flat.push(n); (n.children || []).forEach(f); })(spec);
      const texts = flat.filter((n) => n.t === 'text' && !n.extra && !n.icon), icons = flat.filter((n) => n.icon);
      let before = 0;
      for (const [prop, index] of Object.entries(textProps)) {
        const icon = icons.findIndex((n) => prop in defaults && plain(n.value ?? n.text) === plain(defaults[prop]));
        if (icon >= 0) before++;
        const n = icon >= 0 ? icons.splice(icon, 1)[0] : texts[index - before];
        if (!n) continue;
        if (n.whole) {
          // The property holds the whole text, so its other lines are part of it again.
          const parent = flat.find((p) => p.children?.includes(n)), from = parent.children.indexOf(n) + 1;
          let to = from; while (parent.children[to]?.extra) to++;
          parent.children.splice(from, to - from);
          const { ax, ay, ...whole } = n.whole;
          Object.assign(n, whole);
        }
        n.prop = prop;
      }
      for (const n of flat) { delete n.extra; delete n.whole; delete n.parts; delete n.icon; n.children = n.children?.filter((c) => !c.blank || c.prop); }
      return { t: 'component', component: name, variant, spec, nodes: count(spec) };
    },
    count,
    /** The places of components that a screen does not draw as such, because another placed component holds them or because
     *  the page has them outside of the part that it shows. Any other place without a drawing is a fault. */
    apart(spec) {
      const drawn = new Set(), out = new Set();
      (function visit(n) { if (n.locator) drawn.add(n.locator); (n.children || []).forEach(visit); })(spec);
      const W = Math.max(innerWidth, document.documentElement.scrollWidth), H = Math.max(innerHeight, document.documentElement.scrollHeight);
      for (const [el, { locator }] of instances) {
        if (drawn.has(locator)) continue;
        let clip = { left: 0, right: W, top: 0, bottom: H }, away = false, inside = false;
        for (let a = el.parentElement, fixed = getComputedStyle(el).position === 'fixed'; a; a = a.parentElement) {
          if (instances.has(a)) inside = true;
          const s = getComputedStyle(a), b = a.getBoundingClientRect(), free = fixed;
          fixed ||= s.position === 'fixed';
          if (!free && /hidden|auto|scroll|clip/.test(s.overflowX + s.overflowY)) clip = { left: Math.max(clip.left, b.left), right: Math.min(clip.right, b.right), top: Math.max(clip.top, b.top), bottom: Math.min(clip.bottom, b.bottom) };
        }
        away = !intersects(el.getBoundingClientRect(), clip);
        if (inside || away) out.add(locator.slice(0, locator.lastIndexOf(' >> nth=')));
      }
      return [...out];
    },
    /** The styles of the text of the last captures, each with the characters that it shows. */
    letters: () => [...letters.values()].map((look) => ({ ...look, text: [...look.text] })),
    /** Characters that become pictures from now on: [the key of the style, the characters]. */
    picture(list) { for (const [key, text] of list) pictured.set(key, new Set([...pictured.get(key) ?? [], ...text])); },
    /** Puts texts on the page, each in a style and out of sight, for a question about their fonts. */
    probe(texts) {
      const box = document.createElement('div');
      box.style.cssText = 'all:initial;position:absolute;left:0;top:0;visibility:hidden';
      for (const { css, lang, text, family } of texts) {
        const one = document.createElement('span');
        one.setAttribute('data-uic-probe', '');
        one.lang = lang;
        for (const [name, value] of css) one.style.setProperty(name, value);
        if (family) one.style.fontFamily = JSON.stringify(family);
        one.textContent = text;
        box.append(one);
      }
      document.body.append(box);
      // The browser answers with nothing for a text that has no place yet.
      box.getBoundingClientRect();
      undo.push(() => box.remove());
    },
    /** Characters that no font of the machine has: the browser itself shows the box of a missing letter. */
    unknown() {
      const c = document.createElement('canvas').getContext('2d', { willReadFrequently: true }), out = [];
      c.canvas.width = c.canvas.height = 48;
      const look = (text) => { c.clearRect(0, 0, 48, 48); c.fillText(text, 8, 32); return new Uint32Array(c.getImageData(0, 0, 48, 48).data.buffer); };
      for (const { key, families, weight, italic, text } of letters.values()) {
        c.font = `${italic ? 'italic ' : ''}${weight} 24px ${families.map((f) => /^[\w-]+$/.test(f) ? f : JSON.stringify(f)).join()}`;
        const box = look('\u{10fffd}'), missing = [...text].filter((t) => [...t].some((one) => one > '\u024f' && /[^\s\p{Default_Ignorable_Code_Point}]/u.test(one) && look(one).every((v, i) => v === box[i])));
        if (missing.length) out.push([key, missing]);
      }
      return out;
    },
    subset, COMMON,
    /** Runs on an empty page: the outlines of characters from the font files of the machine. */
    async outlines(wanted) {
      const files = await queryLocalFonts({ postscriptNames: [...new Set(wanted.map((w) => w.font))] }), read = new Map();
      const base64 = (bytes) => { let s = ''; for (let i = 0; i < bytes.length; i += 8192) s += String.fromCharCode(...bytes.subarray(i, i + 8192)); return btoa(s); };
      const out = [];
      for (const { font, text, bold, italic, whole } of wanted) {
        const file = files.find((f) => f.postscriptName === font);
        try {
          if (file && !read.has(font)) {
            const blob = await file.blob();
            read.set(font, blob.size <= 32 << 20 ? await blob.arrayBuffer() : null);
          }
          const bytes = read.get(font) && subset(read.get(font), font, text, bold, italic, whole);
          out.push(bytes ? base64(bytes) : null);
        } catch { out.push(null); }
      }
      return out;
    },
  };
  function variantName(v) { return Object.entries(v).map(([k, x]) => `${k}=${x}`).join(', '); }
})();
