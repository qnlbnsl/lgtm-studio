// Capture library, browser side. It is injected into the rendered product and reads boxes, computed
// styles, text runs and icons. It returns plain node specs (JSON). The OpenPencil adapter turns specs into
// OpenPencil JSX, and OpenPencil's own tools write the nodes.
(() => {
  const R = (n) => Math.round(n * 100) / 100;
  // The browser counts in parts of 1/64 pixel, and the letters move by a quarter, so a place needs more digits.
  const P = (n) => Math.round(n * 10000) / 10000;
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
    // Two hexadecimal digits cannot hold an alpha such as 0.1, and the difference shows in a large shadow.
    if (a < 0.999 && Math.abs(a * 255 - Math.round(a * 255)) > 0.001) return `rgba(${[r, g, b].map(Math.round)},${P(a)})`;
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
  // The whole-number ascent and descent that the browser gives the letters of a font at one size.
  const ascents = {};
  function ascent(cs, font, weight, size) {
    const key = [font, weight, cs.fontStyle === 'italic' ? 'italic' : 'normal', R(size)].join('|');
    if (ascents[key]) return;
    const line = document.createElement('div'), run = document.createElement('span'), mark = document.createElement('i');
    line.style.cssText = 'all:initial;position:absolute;visibility:hidden;white-space:pre;text-rendering:geometricPrecision;font-family:' + cs.fontFamily + ';font-size:' + cs.fontSize + ';font-weight:' + cs.fontWeight + ';font-style:' + cs.fontStyle;
    mark.style.cssText = 'display:inline-block;width:0;height:0';
    run.append('x', mark); line.append(run); document.body.append(line);
    const box = run.getBoundingClientRect(), base = mark.getBoundingClientRect().bottom;
    line.remove();
    ascents[key] = [R(base - box.top), R(box.bottom - base)];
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
    for (const name of cs.fontVariantNumeric.split(' ')) if (numeric[name]) f[numeric[name]] = true;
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
    let cur = null, part = null;
    for (let i = 0; i < raw.length; i++) {
      range.setStart(at[i][0], at[i][1]); range.setEnd(at[i][0], at[i][1] + 1);
      const rs = range.getClientRects();
      if (!rs.length) continue;
      const rc = rs[0];
      if (rc.width === 0 && rc.height === 0) continue;
      if (/\s/.test(raw[i]) && rc.width < 0.5 && cur) continue;
      // The spaces around a run are not in its text, so they are not in its box either.
      if (!keep && /\s/.test(raw[i])) continue;
      if (!cur || rc.top > cur.top + rc.height * 0.5 || rc.bottom < cur.top + rc.height * 0.2) {
        cur = { start: i, end: i, left: rc.left, right: rc.right, top: rc.top, bottom: rc.bottom };
        lines.push(cur);
      } else {
        cur.end = i; cur.left = Math.min(cur.left, rc.left); cur.right = Math.max(cur.right, rc.right);
        cur.top = Math.min(cur.top, rc.top); cur.bottom = Math.max(cur.bottom, rc.bottom);
      }
      if (!loose) continue;
      if (raw[i] === '\t') part = null;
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
      return (loose ? pieces : lines).map((l, i) => ({ ...textLines(shown, [l], el, cs, fix)[0], ...(i ? { extra: true } : { whole }), ...extra }));
    }
    return textLines(shown, lines, el, cs, fix).map((n) => ({ ...n, ...extra }));
  }
  function textLines(shown, lines, el, cs, fix) {
    const drawn = face(cs.fontFamily.split(',')[0].trim().replace(/^["']|["']$/g, ''), cs.fontWeight);
    ascent(cs, drawn.font, drawn.weight, parseFloat(cs.fontSize));
    const pitch = parseFloat(cs.lineHeight);
    // An empty line has no letters to measure, only the distance between its neighbours.
    if (/^(pre|break)/.test(cs.whiteSpace) && pitch) for (let i = lines.length - 1; i > 0; i--) {
      const empty = Math.round((lines[i].top - lines[i - 1].top) / pitch) - 1;
      for (let k = 0; k < empty; k++) lines.splice(i, 0, { ...lines[i], start: 0, end: -1 });
    }
    const text = lines.map((l) => fix(shown.slice(l.start, l.end + 1).join(''))).join('\n');
    const left = Math.min(...lines.map((l) => l.left));
    const right = Math.max(...lines.map((l) => l.right));
    const top = lines[0].top, bottom = lines[lines.length - 1].bottom;
    const size = parseFloat(cs.fontSize);
    const contentH = (bottom - top) / lines.length;
    // The browser counts in steps of 1/64 pixel and drops the rest, so its lines are a little closer than
    // the style says. Over many lines that is a whole pixel, so the distance is measured.
    const styled = cs.lineHeight === 'normal' ? contentH : Math.floor(parseFloat(cs.lineHeight) * 64) / 64;
    const pace = lines.length > 1 && lines.at(-1).end >= 0 ? (lines.at(-1).top - lines[0].top) / (lines.length - 1) : styled;
    const lh = Math.abs(pace - styled) < 0.5 ? pace : styled;
    // The line box is centred on the glyph box of the first line.
    const lineTop = lines[0].top + (lines[0].bottom - lines[0].top - lh) / 2;
    const families = cs.fontFamily.split(',').map((f) => f.trim().replace(/^["']|["']$/g, ''));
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
    // letters as letter spacing, so one-line text has the width the browser drew. Only small differences are corrected.
    let lsAdd = 0;
    if (lines.length === 1 && !trunc && text.length > 1) {
      const [geo] = advances(cs, [text]);
      const diff = (right - left) - geo;
      if (Math.abs(diff) >= 0.5 && Math.abs(diff) <= 0.06 * (right - left)) lsAdd = diff / text.length;
    }
    return [{
      trunc,
      t: 'text', name: text.length > 24 ? text.slice(0, 24) + '…' : text, text,
      ax: left + scrollX, ay: lineTop + scrollY, w: trunc ? tw : right - left, h: lh * lines.length, lines: lines.length,
      ...face(families[0], cs.fontWeight), families, size, italic: cs.fontStyle === 'italic',
      lh: P(lh), ls: R((cs.letterSpacing === 'normal' ? 0 : parseFloat(cs.letterSpacing)) + lsAdd),
      color: color(cs.color) || '#000000', align: cs.textAlign === 'start' ? 'left' : cs.textAlign,
      ...decoration(el, cs, size), features: features(cs),
    }];
  }
  // A link's line belongs to the link, also under a word that has its own element inside it.
  function decoration(el, cs, size) {
    let from = cs;
    for (let a = el; from.textDecorationLine === 'none' && getComputedStyle(a).display === 'inline' && a.parentElement; from = getComputedStyle(a)) a = a.parentElement;
    const deco = from.textDecorationLine;
    if (!deco || deco === 'none') return { deco: null };
    // Chromium's own rule: the whole pixels in a tenth of the letters' size, and half of that tenth below the baseline.
    const px = (value, otherwise) => Number.isFinite(parseFloat(value)) ? parseFloat(value) : otherwise;
    const wide = px(from.textDecorationThickness, size / 10), thick = Math.max(1, Math.floor(wide));
    const line = color(from.textDecorationColor);
    return { deco, decoWidth: thick, decoOffset: px(from.textUnderlineOffset, Math.max(1, Math.ceil(wide / 2))),
      ...(line && line !== color(cs.color) && { decoColor: line }) };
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
    const r = el.getBoundingClientRect(), size = parseFloat(cs.fontSize), side = (name) => parseFloat(cs['padding' + name]) + parseFloat(cs['border' + name + 'Width']);
    // The browser keeps its own room around the text of a list that it draws itself.
    const room = tag === 'SELECT' && cs.appearance !== 'none' ? 4 : 0;
    const left = r.left + side('Left') + room, top = r.top + side('Top'), width = r.width - side('Left') - side('Right'), height = r.height - side('Top') - side('Bottom');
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
      const [n, ...more] = textNodes([box.firstChild], box, getComputedStyle(box), {});
      if (!n) return [];
      // An input with a height of its own ignores its line height: the browser centres the letters themselves.
      if (tag === 'INPUT' && String(el.computedStyleMap().get('height')) !== 'auto') n.ay = top + (height - n.h) / 2 + scrollY;
      if (!text) Object.assign(n, { name: 'value', text: '', w: 0 });
      return [{ ...n, prop: 'Value' }, ...more];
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
            const pieces = Math.ceil(Math.abs(all) / (2 * Math.PI / 3) - 1e-4), step = all / pieces, t = 4 / 3 * Math.tan(step / 4);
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
  function svgSpec(el, cs) {
    const r = el.getBoundingClientRect();
    const clone = el.cloneNode(true), cut = [];
    const resolve = (src, dst) => {
      const s = getComputedStyle(src);
      for (const a of ['stroke', 'fill']) {
        // The painted colour may come from the style sheet, and an attribute may name the text colour.
        const paint = s[a];
        if (paint && !paint.startsWith('url')) dst.setAttribute(a, paint === 'none' ? 'none' : color(paint) || 'none');
      }
      for (const a of ['stroke-width', 'stroke-linecap', 'stroke-linejoin', 'opacity', 'fill-opacity', 'stroke-opacity']) {
        const value = s.getPropertyValue(a), initial = { 'stroke-width': '1px', 'stroke-linecap': 'butt', 'stroke-linejoin': 'miter' }[a] ?? '1';
        if (value && (value !== initial || dst.hasAttribute(a)) && !(a === 'opacity' && src === el)) dst.setAttribute(a, value.replace(/px$/, ''));
      }
      const lines = dashes(src, s);
      if (lines !== null) cut.push([dst, lines]);
      [...src.children].forEach((c, i) => dst.children[i] && resolve(c, dst.children[i]));
    };
    resolve(el, clone);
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
    // A text field without a style of its own says that it has an inset border of two pixels, and the browser draws one.
    const plain = /^(INPUT|TEXTAREA)$/.test(el.tagName || '') && cs.appearance !== 'none' && cs.borderTopStyle === 'inset' && bw.t === 2;
    if (plain) for (const k of ['t', 'r', 'b', 'l']) bw[k] = 1;
    const hasB = bw.t || bw.r || bw.b || bw.l;
    const bcol = bc.t || bc.r || bc.b || bc.l;
    const radius = ['TopLeft', 'TopRight', 'BottomRight', 'BottomLeft'].map((c) => Math.min(parseFloat(cs['border' + c + 'Radius']) || 0, Math.min(r.width, r.height) / 2));
    return {
      bg, rasterBg: bi, shadow: shadows(cs.boxShadow), radius: radius.some((v) => v) ? radius.map(R) : plain ? [1, 1, 1, 1] : null,
      border: hasB ? { w: bw, color: (bw.t && bc.t) || (bw.r && bc.r) || (bw.b && bc.b) || (bw.l && bc.l) || bcol } : null,
    };
  }

  // Every change to the page, so that restore() can take it back.
  const undo = [];
  function mark(el, name, value) {
    const was = el.getAttribute(name);
    el.setAttribute(name, value);
    undo.push(() => was === null ? el.removeAttribute(name) : el.setAttribute(name, was));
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
    // The browser paints these controls itself, so no style says how they look. A picture is the true shape.
    if (tag === 'INPUT' && ['checkbox', 'radio', 'range', 'color', 'file', 'date', 'time', 'month', 'week', 'datetime-local'].includes(el.type) && cs.appearance !== 'none' || tag === 'PROGRESS' || tag === 'METER') {
      const f = { t: 'frame', name: nameOf(el), ...abs(r), children: [], absolute: abspos, bg: null, raster: 'uic' + (++counter), substitute: true, shadow: null, radius: null, border: null, opacity: 1, clip: false, layout: null };
      mark(el, 'data-uic', f.raster);
      mark(el, 'data-uic-icon', '1');
      return [f, ...outline(el, cs, r)];
    }
    const p = paintOf(el, cs, r);
    const opacity = +cs.opacity;
    const clips = ['hidden', 'auto', 'scroll', 'clip'].includes(cs.overflowX) || ['hidden', 'auto', 'scroll', 'clip'].includes(cs.overflowY);
    const isFlex = cs.display === 'flex' || cs.display === 'inline-flex';
    const visual = p.bg || p.rasterBg || p.shadow || p.border || opacity < 1;
    const childClip = clips ? { left: Math.max(r.left, ctx.clip ? ctx.clip.left : -1e9), right: Math.min(r.right, ctx.clip ? ctx.clip.right : 1e9), top: Math.max(r.top, ctx.clip ? ctx.clip.top : -1e9), bottom: Math.min(r.bottom, ctx.clip ? ctx.clip.bottom : 1e9) } : ctx.clip;
    // An icon font glyph or an emoji (private-use or pictographic characters only) cannot be drawn by the design tool: keep it as a picture of the element.
    if (!el.children.length && /^[\uE000-\uF8FF\p{Extended_Pictographic}\uFE0F\u200D\s]+$/u.test(el.textContent) && el.textContent.trim()) {
      const f = { t: 'frame', name: 'icon', ...abs(r), children: [], absolute: false, bg: null, raster: 'uic' + (++counter), substitute: true, shadow: null, radius: null, border: null, opacity: 1, clip: false, layout: null };
      mark(el, 'data-uic', f.raster); mark(el, 'data-uic-icon', '1');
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
    // Two cells share a collapsed border. The browser draws it across the edge between them, half in each.
    if (cs.display === 'table-cell' && cs.borderCollapse === 'collapse' && p.border) {
      const { w } = p.border, ax = r.left + scrollX, ay = r.top + scrollY;
      for (const [side, k, box] of [['Top', 't', [ax, ay - w.t / 2, r.width, w.t]], ['Bottom', 'b', [ax, ay + r.height - w.b / 2, r.width, w.b]],
        ['Left', 'l', [ax - w.l / 2, ay, w.l, r.height]], ['Right', 'r', [ax + r.width - w.r / 2, ay, w.r, r.height]]]) {
        if (w[k]) kids.push({ t: 'frame', name: 'border ' + side.toLowerCase(), ax: box[0], ay: box[1], w: box[2], h: box[3], children: [], absolute: true,
          bg: color(cs['border' + side + 'Color']), raster: null, shadow: null, radius: null, border: null, opacity: 1, clip: false, layout: null });
      }
      p.border = null;
    }
    if (cs.display === 'list-item') kids.push(...marker(el, cs, r));
    const keep = visual || clips || isFlex && kids.length > 1 || tag === 'BUTTON' || tag === 'INPUT' || el === ctx.root || el.hasAttribute('data-name');
    const paintOrder = () => { if (kids.some((k) => k.paint)) { const order = new Map(kids.map((k, i) => [k, i])); kids.sort((a, b) => ((a.paint || 0) - (b.paint || 0)) || order.get(a) - order.get(b)); } };
    if (!isFlex) paintOrder();
    // A ring without blur is a line around the box. The first shadow in the list is on top.
    const rings = (p.shadow || '').split(', ').filter((s) => /^0 0 0 [\d.]+ [#r]/.test(s)).reverse().map((s) => around(r, p, 0, +s.split(' ')[3], s.split(' ')[4], 'ring'));
    if (rings.length) p.shadow = p.shadow.split(', ').filter((s) => !/^0 0 0 [\d.]+ [#r]/.test(s)).join(', ') || null;
    const ring = [...rings, ...outline(el, cs, r)];
    if (!keep) {
      kids.push(...ring);
      for (const k of kids) if (abspos && !k.absolute && k.t !== 'text') k.absolute = k.absolute; // keep flags as they are
      return kids;
    }
    const f = {
      t: 'frame', name: nameOf(el), ...abs(r), children: kids, absolute: abspos,
      bg: p.bg, raster: null, shadow: p.shadow, radius: p.radius, border: p.border, opacity: opacity < 1 ? R(opacity) : 1, clip: clips,
      layout: null,
    };
    // The arrow of a list that the browser paints itself has no style either, and its picture holds the box too.
    const list = tag === 'SELECT' && cs.appearance !== 'none';
    if (list) f.border = f.radius = f.bg = null;
    if (p.rasterBg || list) {
      f.raster = 'uic' + (++counter);
      // An image file that the page shows is an image in the drawing too. Anything else is a stand-in for a drawing.
      f.substitute = list || /gradient\(|paint\(|element\(/.test(cs.backgroundImage);
      mark(el, 'data-uic', f.raster);
    }
    // The two lines in the corner of a text area that a person can pull larger.
    if (tag === 'TEXTAREA' && cs.resize !== 'none') {
      const right = Math.round(r.right - parseFloat(cs.borderRightWidth)) + scrollX, bottom = Math.round(r.bottom - parseFloat(cs.borderBottomWidth)) + scrollY;
      const dots = [...Array(7).keys()].map((i) => [6 + i, 12 - i]).concat([[10, 12], [11, 11], [12, 10]]).map(([x, y]) => `M${x} ${y}h1v1h-1z`).join('');
      kids.push({ t: 'svg', name: 'resizer', ax: right - 15, ay: bottom - 15, w: 15, h: 15, absolute: true,
        markup: `<svg xmlns="http://www.w3.org/2000/svg" width="15" height="15" viewBox="0 0 15 15"><path d="${dots}" fill="#666666"/></svg>` });
    }
    if (isFlex) {
      // A flex child that is not itself positioned absolutely is a layout child.
      const layout = fitLayout(f, kids, cs);
      if (layout) f.layout = layout; else paintOrder();
    }
    // Absolutely positioned children of the browser stay absolute in the design too.
    for (const k of kids) if (!k.absolute) k.absolute = !f.layout;
    // The design tool makes a shadow wider or narrower only when the box cuts what it holds.
    if (!f.clip && /(^|, )(inset )?\S+ \S+ \S+ (?!0 )\S+ [#r]/.test(f.shadow || '')) {
      const inside = (n) => n.ax >= f.ax - 0.01 && n.ay >= f.ay - 0.01 && n.ax + n.w <= f.ax + f.w + 0.01 && n.ay + n.h <= f.ay + f.h + 0.01 && !(n.shadow && !/inset/.test(n.shadow)) && (n.children || []).every(inside);
      if (!ring.length && kids.every(inside)) f.clip = true;
      else if (/^#[0-9a-f]{6}$/i.test(f.bg || '')) {
        kids.unshift({ ...f, name: 'shadow', children: [], absolute: true, border: null, layout: null, opacity: 1, clip: true });
        f.shadow = null;
      }
    }
    // The box keeps its rings, so a component stays one layer. One that cuts its content cannot.
    if (f.clip) return [f, ...ring];
    kids.push(...ring);
    return [f];
  }

  // The outline of a focused element: a ring around the box that takes no room in the layout.
  function outline(el, cs, r) {
    const w = parseFloat(cs.outlineWidth), c = cs.outlineStyle !== 'none' && color(cs.outlineColor);
    if (cs.outlineStyle === 'none' || !(w > 0) || !c) return [];
    const off = Math.max(-Math.min(r.width, r.height) / 2, parseFloat(cs.outlineOffset) || 0);
    return [around(r, paintOf(el, cs, r), off, w, c, 'outline')];
  }
  function around(r, p, off, w, c, name) {
    const out = off + w;
    return { t: 'frame', name, ax: r.left + scrollX - out, ay: r.top + scrollY - out, w: r.width + 2 * out, h: r.height + 2 * out,
      children: [], absolute: true, bg: null, raster: null, shadow: null, radius: p.radius ? p.radius.map((v) => v ? R(v + out) : 0) : null,
      border: { w: { t: w, r: w, b: w, l: w }, color: c }, opacity: 1, clip: false, layout: null };
  }

  // The number of every item of a list. One capture reads each list once.
  let numbers = new WeakMap();
  function numbersOf(list) {
    if (numbers.has(list)) return numbers.get(list);
    const items = [...list.children].filter((n) => getComputedStyle(n).display === 'list-item'), step = list.reversed ? -1 : 1, all = new Map();
    let n = list.reversed && !list.hasAttribute('start') ? items.length : list.start ?? 1;
    for (const item of items) { if (item.tagName === 'LI' && item.hasAttribute('value')) n = item.value; all.set(item, n); n += step; }
    numbers.set(list, all);
    return all;
  }

  // The number of a list item in a style, or null for a style that has another kind of mark.
  function itemNumber(el, type) {
    const list = el.parentElement;
    if (!/^(OL|UL|MENU)$/.test(list?.tagName)) return null;
    const n = numbersOf(list).get(el);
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
      const piece = quoted !== undefined ? quoted.replace(/\\(.)/g, '$1') : part.startsWith('counter(list-item') ? itemNumber(el, style || 'decimal') : null;
      if (piece === null) return null;
      text += piece;
    }
    return text;
  }

  // The mark of a list item has no box that a script can read. Its place follows Chromium's own rule for the font.
  function marker(el, cs, r) {
    const ms = getComputedStyle(el, '::marker'), own = ms.content === 'normal' ? null : ownMark(el, ms.content), type = own === null ? cs.listStyleType : '', ink = color(ms.color);
    const inside = cs.listStylePosition !== 'outside', rtl = cs.direction === 'rtl';
    // The page can give the mark a text of its own, which may be empty. One that cannot be read keeps the number of the list.
    if (!ink || own === null && (ms.content === 'none' || type === 'none' || cs.listStyleImage !== 'none')) return [];
    const walker = document.createTreeWalker(el, NodeFilter.SHOW_TEXT);
    let first; while ((first = walker.nextNode()) && !first.data.trim());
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
      if (inside) return [];
      return [{ t: 'frame', name: 'marker', ax: rtl ? right + third + 7 - dot : left - third - 7, ay: base + Math.floor(3 * (up - third) / 2), w: dot, h: dot, children: [], absolute: true,
        bg: type === 'circle' ? null : ink, border: type === 'circle' ? { w: { t: 1, r: 1, b: 1, l: 1 }, color: ink } : null,
        radius: type === 'square' ? null : [dot / 2, dot / 2, dot / 2, dot / 2], shadow: null, raster: null, opacity: 1, clip: false, layout: null }];
    }
    // Inside the item the mark stands before the first word, unless a block of its own holds that word.
    for (let a = first.parentElement; inside && a !== el; a = a.parentElement) if (getComputedStyle(a).display !== 'inline') return [];
    const whole = own ?? listMark(el, type), mark = whole?.trim();
    if (!mark || inside && rtl) return [];
    // The browser gives the digits of a mark one width, whatever the font of the list says.
    const [all, w] = advances(ms, [whole, whole.trimEnd()], 'word-spacing'), lh = up + down;
    // From right to left, the point is on the left of the number.
    const text = rtl && whole !== mark ? mark.replace(/^(.*)\.$/, '.$1') : mark;
    return [{ t: 'text', name: text, text, extra: true, trunc: false, ax: inside ? line.left + scrollX - all : rtl ? right + all - w : left - all, ay: base, w, h: lh, lines: 1, absolute: true,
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
        const parts = ps.content.match(/^(?:"((?:[^"\\]|\\.)*)"\s*)+$/), text = parts ? [...ps.content.matchAll(/"((?:[^"\\]|\\.)*)"/g)].map((m) => m[1].replace(/\\(.)/g, '$1')).join('') : null;
        const p = paintOf(el, ps, { width: 1e6, height: 1e6 });
        if (text === null || !text && !p.bg && !p.rasterBg && !p.border && !p.shadow) continue;
        const box = document.createElement('uic-pseudo'), was = look(el);
        for (const name of ps) if (name !== 'content') box.style.setProperty(name, ps.getPropertyValue(name));
        box.setAttribute('data-name', 'pseudo::' + at);
        box.setAttribute('data-uic-extra', '');
        box.textContent = text;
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
      // A program that puts a text together from parts leaves a node for each part, and the browser starts
      // each part on a step of its own. The drawing holds one text, so the picture shows one as well.
      document.body.normalize();
    },
    /** Say that an element is an instance of a component; screens captured later place the instance. */
    markInstance(el, of, variant, text, locator) { instances.set(el, { of, variant, text, locator }); mark(el, 'data-uic-instance', of); },
    clearInstances() { instances.clear(); },
    ascents,
    /** Takes back what the capture changed on the page. Text that a program put in parts stays joined. */
    restore(to = 0) { while (undo.length > to) undo.pop()(); },
    /** What an element and everything visible in it paints, with shadows, outlines and overflow, in the window. */
    ink(root) {
      // A box of ::before or ::after has no measures of its own, so it is an element while this looks.
      const before = undo.length;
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
        if (cs.display === 'none' || +cs.opacity === 0) return;
        if (cs.visibility === 'visible' && cs.display !== 'contents') {
          const p = paintOf(el, cs, r), wide = (x, y, by) => add({ left: r.left + x - by, top: r.top + y - by, right: r.right + x + by, bottom: r.bottom + y + by }, clip);
          if (p.bg || p.rasterBg || p.border || /^(IMG|svg|INPUT|TEXTAREA|SELECT|PROGRESS|METER|CANVAS|VIDEO)$/.test(el.tagName)) wide(0, 0, 0);
          for (const s of (p.shadow || '').split(', ')) {
            const [x, y, blur, spread] = s.split(' ').map(parseFloat);
            if (Number.isFinite(x)) wide(x, y, blur + spread);
          }
          if (outline(el, cs, r).length) wide(0, 0, parseFloat(cs.outlineWidth) + (parseFloat(cs.outlineOffset) || 0));
          for (const n of el.childNodes) if (n.nodeType === 3 && n.data.trim()) {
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
      numbers = new WeakMap();
      if (opts.viewport) {
        const W = Math.max(innerWidth, document.documentElement.scrollWidth);
        const H = Math.max(innerHeight, document.documentElement.scrollHeight);
        const ctx = { root: el, clip: { left: 0, right: W, top: 0, bottom: H } };
        realise(el);
        const kids = walk(el, ctx);
        const bgc = color(getComputedStyle(el).backgroundColor) || color(getComputedStyle(document.documentElement).backgroundColor) || '#ffffff';
        const root = { t: 'frame', name: opts.name || 'page', ax: 0, ay: 0, w: W, h: H, children: kids, bg: bgc, clip: true, opacity: 1, layout: null, absolute: false };
        for (const k of kids) k.absolute = true;
        relativize(root, 0, 0); root.x = 0; root.y = 0;
        (function clean(n) { delete n.extra; delete n.whole; (n.children || []).forEach(clean); })(root);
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
      relativize(root, root.ax, root.ay);
      root.x = 0; root.y = 0; root.absolute = false;
      if (opts.name) root.name = opts.name;
      return root;
    },
    /** A component definition: the node tree plus the text layers that become component properties. */
    component(el, name, variant, textProps = {}) {
      const spec = this.node(el, { name: variantName(variant) });
      const flat = []; (function f(n) { flat.push(n); (n.children || []).forEach(f); })(spec);
      const texts = flat.filter((n) => n.t === 'text' && !n.extra);
      for (const [prop, index] of Object.entries(textProps)) {
        const n = texts[index];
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
      for (const n of flat) { delete n.extra; delete n.whole; }
      return { t: 'component', component: name, variant, spec, nodes: count(spec) };
    },
    count,
  };
  function variantName(v) { return Object.entries(v).map(([k, x]) => `${k}=${x}`).join(', '); }
})();
