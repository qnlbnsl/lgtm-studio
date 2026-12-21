// Capture library, browser side. It is injected into the rendered product and reads boxes, computed
// styles, text runs and icons. It returns plain node specs (JSON). The OpenPencil adapter turns specs into
// OpenPencil JSX, and OpenPencil's own tools write the nodes.
(() => {
  const R = (n) => Math.round(n * 100) / 100;
  const instances = new Map(); // element -> { of, variant, text }
  let counter = 0;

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
    return '#' + hex2(r) + hex2(g) + hex2(b) + (a < 0.999 ? hex2(a * 255) : '');
  }

  function shadows(css) {
    if (!css || css === 'none') return null;
    const parts = []; let depth = 0, cur = '';
    for (const ch of css) {
      if (ch === '(') depth++; if (ch === ')') depth--;
      if (ch === ',' && depth === 0) { parts.push(cur); cur = ''; } else cur += ch;
    }
    parts.push(cur);
    const out = parts.map((p) => {
      const inset = /\binset\b/.test(p);
      const col = p.match(/(rgba?\([^)]*\)|color\([^)]*\))/);
      const nums = p.replace(col ? col[0] : '', '').replace('inset', '').trim().split(/\s+/).map(parseFloat);
      const c = color(col && col[0]);
      if (!c) return null;
      const [x, y, blur = 0, spread = 0] = nums;
      return `${inset ? 'inset ' : ''}${R(x)} ${R(y)} ${R(blur)} ${R(spread)} ${c}`;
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
  function features(cs) {
    const f = {};
    const raw = cs.fontFeatureSettings;
    if (raw && raw !== 'normal') for (const m of raw.matchAll(/"([^"]{4})"\s*(\d+|on|off)?/g)) f[m[1]] = !(m[2] === '0' || m[2] === 'off');
    if (cs.fontVariantLigatures === 'none') { f.liga = false; f.calt = false; }
    return Object.keys(f).length ? f : null;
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
    let cur = null;
    for (let i = 0; i < raw.length; i++) {
      range.setStart(at[i][0], at[i][1]); range.setEnd(at[i][0], at[i][1] + 1);
      const rs = range.getClientRects();
      if (!rs.length) continue;
      const rc = rs[0];
      if (rc.width === 0 && rc.height === 0) continue;
      if (/\s/.test(raw[i]) && rc.width < 0.5 && cur) continue;
      if (!cur || rc.top > cur.top + rc.height * 0.5 || rc.bottom < cur.top + rc.height * 0.2) {
        cur = { start: i, end: i, left: rc.left, right: rc.right, top: rc.top, bottom: rc.bottom };
        lines.push(cur);
      } else {
        cur.end = i; cur.left = Math.min(cur.left, rc.left); cur.right = Math.max(cur.right, rc.right);
        cur.top = Math.min(cur.top, rc.top); cur.bottom = Math.max(cur.bottom, rc.bottom);
      }
    }
    if (!lines.length) return [];
    const tt = cs.textTransform;
    const fix = (s) => {
      s = keep ? s : s.replace(/\s+/g, ' ').trim();
      if (tt === 'uppercase') s = s.toUpperCase(); else if (tt === 'lowercase') s = s.toLowerCase(); else if (tt === 'capitalize') s = s.replace(/\b\w/g, (c) => c.toUpperCase());
      return s;
    };
    const text = lines.map((l) => fix(raw.slice(l.start, l.end + 1))).join('\n');
    const left = Math.min(...lines.map((l) => l.left));
    const right = Math.max(...lines.map((l) => l.right));
    const top = lines[0].top, bottom = lines[lines.length - 1].bottom;
    const size = parseFloat(cs.fontSize);
    const contentH = (bottom - top) / lines.length;
    const lh = cs.lineHeight === 'normal' ? contentH : parseFloat(cs.lineHeight);
    // The line box is centred on the glyph box of the first line.
    const lineTop = lines[0].top + (lines[0].bottom - lines[0].top - lh) / 2;
    const families = cs.fontFamily.split(',').map((f) => f.trim().replace(/^["']|["']$/g, ''));
    const deco = cs.textDecorationLine;
    // Text the browser cut with an ellipsis (text-overflow on the element or an ancestor that clips) is cut the same way in the design:
    // the full text keeps its width up to the clip edge, and the design tool draws the ellipsis.
    let trunc = false, tw = right - left;
    if (lines.length === 1) {
      for (let a = el, k = 0; a && k < 4; a = a.parentElement, k++) {
        const ac = getComputedStyle(a);
        if (ac.textOverflow === 'ellipsis' && ac.overflowX !== 'visible' && a.scrollWidth > a.clientWidth + 0.5) {
          const ar = a.getBoundingClientRect(), edge = ar.right - parseFloat(ac.paddingRight) - parseFloat(ac.borderRightWidth || 0);
          if (left < edge && right > edge + 1.5) { trunc = true; tw = edge - left; }
          break;
        }
      }
    }
    // The browser rounds glyph advances to whole pixels on Linux; the design tool uses fractional ones. The difference is spread over the
    // letters as letter spacing (the probe copies the longhand font properties, because the font shorthand reads as an empty string when a font feature is set), so one-line text has the width the browser drew. Only small differences are corrected.
    let lsAdd = 0;
    if (lines.length === 1 && !trunc && text.length > 1) {
      const probe = document.createElement('span');
      probe.style.cssText = 'position:absolute;visibility:hidden;white-space:pre;text-rendering:geometricPrecision;font-family:' + cs.fontFamily + ';font-size:' + cs.fontSize + ';font-weight:' + cs.fontWeight + ';font-style:' + cs.fontStyle + ';font-stretch:' + cs.fontStretch + ';font-variation-settings:' + cs.fontVariationSettings + ';letter-spacing:' + cs.letterSpacing + ';font-feature-settings:' + cs.fontFeatureSettings + ';font-kerning:' + cs.fontKerning;
      probe.textContent = text; document.body.append(probe);
      const geo = probe.getBoundingClientRect().width; probe.remove();
      const diff = (right - left) - geo;
      if (Math.abs(diff) >= 0.5 && Math.abs(diff) <= 0.06 * (right - left)) lsAdd = diff / text.length;
    }
    return [{
      trunc,
      t: 'text', name: text.length > 24 ? text.slice(0, 24) + '…' : text, text,
      ax: left + scrollX, ay: lineTop + scrollY, w: trunc ? tw : right - left, h: lh * lines.length, lines: lines.length,
      ...face(families[0], cs.fontWeight), families, size, italic: cs.fontStyle === 'italic',
      lh: R(lh), ls: R((cs.letterSpacing === 'normal' ? 0 : parseFloat(cs.letterSpacing)) + lsAdd),
      color: color(cs.color) || '#000000', align: cs.textAlign === 'start' ? 'left' : cs.textAlign,
      deco: deco && deco !== 'none' ? deco : null, features: features(cs),
    }];
  }

  function formText(el, cs) {
    // The text of an input, textarea or select is not a text node: read its value, or its placeholder.
    const tag = el.tagName;
    let text = '', col = cs.color;
    if (tag === 'SELECT') text = el.selectedOptions[0]?.textContent || '';
    else if (tag === 'INPUT' && ['checkbox', 'radio', 'range', 'file', 'hidden', 'button', 'submit'].includes(el.type)) return [];
    else {
      text = el.type === 'password' && el.value ? '•'.repeat(el.value.length) : el.value;
      if (!text && el.placeholder) { text = el.placeholder; col = getComputedStyle(el, '::placeholder').color; }
    }
    const r = el.getBoundingClientRect();
    const size = parseFloat(cs.fontSize);
    const lh = cs.lineHeight === 'normal' ? Math.round(size * 1.21) : parseFloat(cs.lineHeight);
    const pl = parseFloat(cs.paddingLeft) + parseFloat(cs.borderLeftWidth);
    const families = cs.fontFamily.split(',').map((f) => f.trim().replace(/^["']|["']$/g, ''));
    // The browser centres a single-line control's text in its box.
    const h = tag === 'TEXTAREA' ? lh : lh;
    const top = tag === 'TEXTAREA' ? r.top + parseFloat(cs.paddingTop) + parseFloat(cs.borderTopWidth) : r.top + (r.height - h) / 2;
    // The text box width is measured with a canvas, as the browser draws it.
    const c = document.createElement('canvas').getContext('2d');
    c.font = `${cs.fontStyle} ${cs.fontWeight} ${cs.fontSize} ${cs.fontFamily}`;
    const w = text ? c.measureText(text).width : 0;
    return [{
      t: 'text', name: text || 'value', text, prop: 'Value',
      ax: r.left + pl + scrollX, ay: top + scrollY, w, h, lines: 1, ...face(families[0], cs.fontWeight), families, size,
      italic: false, lh: R(lh), ls: 0, color: color(col) || '#000000', align: 'left', deco: null, features: features(cs),
    }];
  }

  // ---- svg icons -----------------------------------------------------------------------
  function svgSpec(el, cs) {
    const r = el.getBoundingClientRect();
    const clone = el.cloneNode(true);
    const resolve = (src, dst) => {
      const s = getComputedStyle(src);
      for (const a of ['stroke', 'fill']) {
        const attr = dst.getAttribute(a);
        if (attr === 'currentColor') dst.setAttribute(a, color(s.color) || 'none');
        else if (attr && attr !== 'none' && !attr.startsWith('url')) dst.setAttribute(a, color(attr) || attr);
      }
      [...src.children].forEach((c, i) => dst.children[i] && resolve(c, dst.children[i]));
    };
    resolve(el, clone);
    for (const a of ['class', 'aria-hidden', 'role', 'style', 'data-uic']) clone.removeAttribute(a);
    for (const a of ['stroke', 'fill']) {
      if (clone.getAttribute(a) === 'currentColor') clone.setAttribute(a, color(cs.color) || 'none');
    }
    clone.setAttribute('width', R(r.width)); clone.setAttribute('height', R(r.height));
    clone.setAttribute('xmlns', 'http://www.w3.org/2000/svg');
    // A turned icon (an expanded chevron) is turned by the svg or by a small ancestor.
    let rot = 0;
    for (let e = el; e && e !== document.body; e = e.parentElement) {
      if (e !== el && e.getBoundingClientRect().width > 48) break;
      const t = getComputedStyle(e).transform;
      if (t && t !== 'none') { const m = new DOMMatrixReadOnly(t); rot += Math.round(Math.atan2(m.b, m.a) * 180 / Math.PI); }
    }
    return { t: 'svg', name: el.getAttribute('aria-label') || 'icon', ...abs(r), markup: clone.outerHTML, opacity: +cs.opacity, rotate: rot };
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
  function paintOf(el, cs, r) {
    const bg = color(cs.backgroundColor);
    const bi = cs.backgroundImage !== 'none';
    const bw = { t: parseFloat(cs.borderTopWidth), r: parseFloat(cs.borderRightWidth), b: parseFloat(cs.borderBottomWidth), l: parseFloat(cs.borderLeftWidth) };
    const bc = { t: color(cs.borderTopColor), r: color(cs.borderRightColor), b: color(cs.borderBottomColor), l: color(cs.borderLeftColor) };
    const vis = (side, k) => cs['border' + side + 'Style'] !== 'none' && bw[k] > 0 && bc[k];
    for (const [side, k] of [['Top', 't'], ['Right', 'r'], ['Bottom', 'b'], ['Left', 'l']]) if (!vis(side, k)) bw[k] = 0;
    const hasB = bw.t || bw.r || bw.b || bw.l;
    const bcol = bc.t || bc.r || bc.b || bc.l;
    const radius = ['TopLeft', 'TopRight', 'BottomRight', 'BottomLeft'].map((c) => Math.min(parseFloat(cs['border' + c + 'Radius']) || 0, Math.min(r.width, r.height) / 2));
    return {
      bg, rasterBg: bi, shadow: shadows(cs.boxShadow), radius: radius.some((v) => v) ? radius.map(R) : null,
      border: hasB ? { w: bw, color: (bw.t && bc.t) || (bw.r && bc.r) || (bw.b && bc.b) || (bw.l && bc.l) || bcol } : null,
    };
  }

  function walk(el, ctx) {
    // Returns an array of specs: a flattened element returns its children's specs.
    if (el.nodeType !== 1) return [];
    const tag = el.tagName;
    if (['SCRIPT', 'STYLE', 'LINK', 'META', 'NOSCRIPT', 'TEMPLATE', 'HEAD'].includes(tag)) return [];
    const cs = getComputedStyle(el);
    if (cs.display === 'none' || cs.visibility === 'hidden' && !el.firstElementChild) return [];
    const r = el.getBoundingClientRect();
    if (cs.display !== 'contents' && (r.width === 0 && r.height === 0) && !el.firstElementChild) return [];
    if (cs.display !== 'contents' && !intersects(r, ctx.clip)) return [];
    if (tag === 'svg' || tag === 'SVG') return [svgSpec(el, cs)];
    const abspos = cs.position === 'absolute' || cs.position === 'fixed';
    const inst = instances.get(el);
    if (inst) {
      return [{ t: 'instance', name: inst.of, of: inst.of, locator: inst.locator, variant: inst.variant, text: inst.text, ...abs(r), absolute: abspos }];
    }
    if (tag === 'IMG') {
      let src = null;
      try { const c = document.createElement('canvas'); c.width = el.naturalWidth; c.height = el.naturalHeight; c.getContext('2d').drawImage(el, 0, 0); src = c.toDataURL('image/png'); } catch { /* cross origin */ }
      return [{ t: 'image', name: el.alt || 'image', ...abs(r), src, fit: cs.objectFit }];
    }
    const p = paintOf(el, cs, r);
    const opacity = +cs.opacity;
    const clips = ['hidden', 'auto', 'scroll', 'clip'].includes(cs.overflowX) || ['hidden', 'auto', 'scroll', 'clip'].includes(cs.overflowY);
    const isFlex = cs.display === 'flex' || cs.display === 'inline-flex';
    const visual = p.bg || p.rasterBg || p.shadow || p.border || opacity < 1;
    const childClip = clips ? { left: Math.max(r.left, ctx.clip ? ctx.clip.left : -1e9), right: Math.min(r.right, ctx.clip ? ctx.clip.right : 1e9), top: Math.max(r.top, ctx.clip ? ctx.clip.top : -1e9), bottom: Math.min(r.bottom, ctx.clip ? ctx.clip.bottom : 1e9) } : ctx.clip;
    // An icon font glyph or an emoji (private-use or pictographic characters only) cannot be drawn by the design tool: keep it as a picture of the element.
    if (!el.children.length && /^[\uE000-\uF8FF\p{Extended_Pictographic}\uFE0F\u200D\s]+$/u.test(el.textContent) && el.textContent.trim()) {
      const f = { t: 'frame', name: 'icon', ...abs(r), children: [], absolute: false, bg: null, raster: 'uic' + (++counter), shadow: null, radius: null, border: null, opacity: 1, clip: false, layout: null };
      el.setAttribute('data-uic', f.raster); el.setAttribute('data-uic-icon', '1');
      return [f];
    }
    // Children.
    const kids = [];
    if (tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'SELECT') kids.push(...formText(el, cs));
    else {
      let run = [];
      const flush = () => { if (run.length) kids.push(...textNodes(run, el, cs, ctx)); run = []; };
      for (const n of el.childNodes) {
        if (n.nodeType === 3) run.push(n);
        else if (n.nodeType === 1) {
          flush();
          // Paint order: a positioned box paints above the boxes of its non-positioned siblings, and z-index orders the rest.
          const ns = getComputedStyle(n), z = parseInt(ns.zIndex, 10), key = ns.position === 'static' ? 0 : (Number.isFinite(z) ? (z === 0 ? 0.5 : z) : 0.5);
          for (const item of walk(n, { ...ctx, clip: childClip })) { item.paint = key; kids.push(item); }
        }
      }
      flush();
      if (el.shadowRoot) { /* not used by the site */ }
    }
    // Absolutely positioned ::before and ::after boxes with a fill (switch knobs, dots) become frames.
    for (const pe of ['::before', '::after']) {
      const ps = getComputedStyle(el, pe);
      if (ps.content === 'none' || ps.content === 'normal' || ps.position !== 'absolute') continue;
      const pw = parseFloat(ps.width), ph = parseFloat(ps.height);
      if (!(pw > 0 && ph > 0)) continue;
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
    const keep = visual || clips || isFlex && kids.length > 1 || tag === 'BUTTON' || tag === 'INPUT' || el === ctx.root || el.hasAttribute('data-name');
    const paintOrder = () => { if (kids.some((k) => k.paint)) { const order = new Map(kids.map((k, i) => [k, i])); kids.sort((a, b) => ((a.paint || 0) - (b.paint || 0)) || order.get(a) - order.get(b)); } };
    if (!isFlex) paintOrder();
    if (!keep) {
      for (const k of kids) if (abspos && !k.absolute && k.t !== 'text') k.absolute = k.absolute; // keep flags as they are
      return kids;
    }
    const f = {
      t: 'frame', name: nameOf(el), ...abs(r), children: kids, absolute: abspos,
      bg: p.bg, raster: null, shadow: p.shadow, radius: p.radius, border: p.border, opacity: opacity < 1 ? R(opacity) : 1, clip: clips,
      layout: null,
    };
    if (p.rasterBg) { f.raster = 'uic' + (++counter); el.setAttribute('data-uic', f.raster); }
    if (isFlex) {
      // A flex child that is not itself positioned absolutely is a layout child.
      const layout = fitLayout(f, kids, cs);
      if (layout) f.layout = layout; else paintOrder();
    }
    // Absolutely positioned children of the browser stay absolute in the design too.
    for (const k of kids) if (!k.absolute) k.absolute = !f.layout;
    return [f];
  }

  function relativize(node, ox, oy) {
    const x = R(node.ax - ox), y = R(node.ay - oy);
    node.x = x; node.y = y; delete node.ax; delete node.ay;
    if (node.children) for (const c of node.children) relativize(c, node.x + ox, node.y + oy);
    return node;
  }
  const count = (n) => 1 + (n.children ? n.children.reduce((s, c) => s + count(c), 0) : 0);

  // ---- public API ----------------------------------------------------------------------
  window.uiCapture = {
    /** Freeze everything that changes without the user: animations, transitions, the caret. */
    freeze() {
      this.frozen = true;
      const st = document.createElement('style');
      st.textContent = '*,*::before,*::after{animation:none!important;transition:none!important;caret-color:transparent!important;scroll-behavior:auto!important}';
      document.head.appendChild(st);
    },
    /** Say that an element is an instance of a component; screens captured later place the instance. */
    markInstance(el, of, variant, text, locator) { instances.set(el, { of, variant, text, locator }); el.setAttribute('data-uic-instance', of); },
    clearInstances() { instances.clear(); },
    /** Capture an element as one node tree. The root is placed at 0,0. */
    node(el, opts = {}) {
      if (opts.viewport) {
        const W = Math.max(innerWidth, document.documentElement.scrollWidth);
        const H = Math.max(innerHeight, document.documentElement.scrollHeight);
        const ctx = { root: el, clip: { left: 0, right: W, top: 0, bottom: H } };
        const kids = walk(el, ctx);
        const bgc = color(getComputedStyle(el).backgroundColor) || color(getComputedStyle(document.documentElement).backgroundColor) || '#ffffff';
        const root = { t: 'frame', name: opts.name || 'page', ax: 0, ay: 0, w: W, h: H, children: kids, bg: bgc, clip: true, opacity: 1, layout: null, absolute: false };
        for (const k of kids) k.absolute = true;
        relativize(root, 0, 0); root.x = 0; root.y = 0;
        return root;
      }
      const r = el.getBoundingClientRect();
      const ctx = { root: el, clip: opts.clip === false ? null : { left: r.left, right: r.right, top: r.top, bottom: r.bottom } };
      // The element itself must not be taken for an instance of the component it defines.
      const own = instances.get(el); instances.delete(el);
      const out = walk(el, ctx);
      if (own) instances.set(el, own);
      const root = out.length === 1 ? out[0] : { t: 'frame', name: nameOf(el), ...abs(r), children: out, clip: true, opacity: 1, layout: null };
      relativize(root, root.ax, root.ay);
      root.x = 0; root.y = 0; root.absolute = false;
      if (opts.name) root.name = opts.name;
      return root;
    },
    /** A component definition: the node tree plus the text layers that become component properties. */
    component(el, name, variant, textProps = {}) {
      const spec = this.node(el, { name: variantName(variant) });
      const flat = []; (function f(n) { flat.push(n); (n.children || []).forEach(f); })(spec);
      const texts = flat.filter((n) => n.t === 'text');
      for (const [prop, index] of Object.entries(textProps)) { if (texts[index]) texts[index].prop = prop; }
      return { t: 'component', component: name, variant, spec, nodes: count(spec) };
    },
    count,
  };
  function variantName(v) { return Object.entries(v).map(([k, x]) => `${k}=${x}`).join(', '); }
})();
