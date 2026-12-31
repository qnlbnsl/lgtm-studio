// Turns node specs (from lib/capture.js) into OpenPencil design JSX for the `render` tool.
const q = (s) => JSON.stringify(s);
const num = (n) => Math.round(n * 10000) / 10000;

// The browser blurs a shadow with half of its radius, and the design tool with 0.43 of it. The first
// shadow of a style sheet lies on top, and the first effect of a layer lies below the others.
export const blurred = (shadow) => shadow.split(', ').reverse().join(', ').replace(/((?:inset )?\S+ \S+ )(\S+)( \S+ [#r])/g, (_, before, blur, after) => before + num(blur * 0.5 / 0.43) + after);

// The lengths of a dash and of the space after it that a browser starts from. It fits them to the side, and the design
// tool does so in its own way. A round dot is a dash without a length.
export const dashOf = (kind, wide) => ({ dashed: wide < 3 ? [3 * wide, 2 * wide] : [2 * wide, wide], dotted: wide > 3 ? [0, 2 * wide] : [wide, wide] })[kind];

function corners({ radius }) {
  if (!radius) return [];
  const [tl, tr, br, bl] = radius;
  return [tl === tr && tr === br && br === bl ? `rounded={${tl}}` : `roundedTL={${tl}} roundedTR={${tr}} roundedBR={${br}} roundedBL={${bl}}`];
}

function frameProps(n, inLayout, rasterOk) {
  const p = [`name={${q(n.name)}}`];
  if (!inLayout || n.absolute) p.push(`x={${num(n.x)}} y={${num(n.y)}}`);
  if (inLayout && n.absolute) p.push('position="absolute"');
  p.push(`w={${num(n.w)}} h={${num(n.h)}}`);
  if (n.rotate) p.push(`rotate={${num(n.rotate)}}`);
  if (n.bg && !n.imageSrc) p.push(`bg=${q(n.bg)}`);
  if (n.border) {
    const { w, color } = n.border;
    p.push(`stroke=${q(color)} strokeAlign="inside"`);
    if (w.t === w.r && w.r === w.b && w.b === w.l) p.push(`strokeWidth={${w.t}}`);
    else p.push(`strokeWeights={{ top: ${w.t}, right: ${w.r}, bottom: ${w.b}, left: ${w.l} }}`);
    const dash = Array.isArray(n.border.dash) ? n.border.dash : dashOf(n.border.dash, Math.max(w.t, w.r, w.b, w.l));
    // The line has the dashes on the screen, and the file keeps those of the layer.
    if (dash) p.push(`strokeDash={[${dash}]} dashPattern={[${dash}]}${dash[0] ? '' : ' strokeCap="round"'}`);
  }
  p.push(...corners(n));
  if (n.shadow) p.push(`shadow=${q(blurred(n.shadow))}`);
  if (n.opacity !== undefined && n.opacity < 1) p.push(`opacity={${n.opacity}}`);
  if (n.clip) p.push('overflow="hidden"');
  if (exactLayout(n)) {
    const l = n.layout;
    p.push(`flex=${q(l.dir)} gap={${l.gap}} pt={${num(l.pad.t)}} pr={${num(l.pad.r)}} pb={${num(l.pad.b)}} pl={${num(l.pad.l)}}`);
    p.push(`justify=${q(l.justify)} items=${q(l.items)}`);
  }
  return p.join(' ');
}

// Centred and right-aligned text gets a little room, so that it never wraps differently. The room is
// taken on the side that keeps the letters where the browser put them.
export function textBox(n, inLayout = false) {
  const side = n.trunc || inLayout && !n.absolute ? undefined : { center: 0.5, right: 1, end: 1 }[n.align];
  if (side === undefined) return { x: n.x, w: n.w };
  const w = Math.ceil(n.w) + (n.foreign ? Math.ceil(n.w / 4) : 4);
  return { x: n.x - (w - n.w) * side, w };
}

// Auto layout is kept only where it puts every child on the captured place. The tool gives text whole
// sizes, so a row that a browser centres on half a pixel, or a badge after a word, would move.
export function exactLayout(n) {
  const l = n.layout, kids = (n.children || []).filter(c => !c.absolute);
  // OpenPencil trims outer letter spacing before fitting a label. That can
  // move the next sibling even when its captured position is an integer.
  if (!l || !kids.length || kids.some(c => c.foreign || (c.t === 'text' && c.ls))) return false;
  const row = l.dir === 'row', size = c => {
    const text = c.t === 'text' && !c.trunc;
    const w = text ? Math.ceil(c.w - 0.02) : c.w, h = text ? Math.ceil(c.h - 0.02) : c.h;
    return row ? [w, h] : [h, w];
  };
  const [width, height] = row ? [n.w, n.h] : [n.h, n.w];
  const { t, r, b, l: left } = l.pad, [start, end, top, bottom] = row ? [left, r, t, b] : [t, b, left, r];
  const total = kids.reduce((sum, c) => sum + size(c)[0], 0), free = width - start - end - total;
  // The editor never gives space-between a negative gap. Keep the measured overlap.
  if (l.justify === 'between' && free < 0 && kids.length > 1) return false;
  const gap = l.justify === 'between' ? kids.length > 1 ? free / (kids.length - 1) : 0 : l.gap;
  let at = start + { center: (free - gap * (kids.length - 1)) / 2, end: free - gap * (kids.length - 1) }[l.justify] || start;
  return kids.every(c => {
    const [main, cross] = size(c), room = height - top - bottom - cross;
    const across = top + ({ center: room / 2, end: room }[l.items] ?? 0);
    const ok = Math.abs((row ? c.x : c.y) - at) < 0.06 && Math.abs((row ? c.y : c.x) - across) < 0.06;
    at += main + gap;
    return ok;
  });
}

// A browser keeps the room of the spaces at the end of a line of code, and it aligns and underlines the line
// with them. The design tool drops them from the width of a line. A space without a break is as
// wide as an ordinary one, and the tool counts it.
const keptSpaces = (text) => text.replace(/ +$/gm, (s) => '\u00a0'.repeat(s.length));

function textEl(n, inLayout) {
  const p = [`name={${q(n.name)}}`], box = textBox(n, inLayout);
  if (!inLayout || n.absolute) p.push(`x={${num(box.x)}} y={${num(n.y)}}`);
  if (inLayout && n.absolute) p.push('position="absolute"');
  // Lines are cut where the browser cut them, so the text never wraps differently.
  if (!n.text) {
    // The tool gives text without letters a size of its own.
    p.push(`w={1} h={${num(n.h)}} textAutoResize="none"`);
  } else if (n.trunc) {
    // The capture leaves a fractional width when the last visible character
    // needs that fraction. The editor fits the text in whole pixels.
    p.push(`w={${Math.ceil(n.w)}} h={${n.h}} textAutoResize="none" maxLines={1} textTruncation="ending"`);
  } else if (box.w !== n.w) {
    p.push(`w={${num(box.w)}} textAutoResize="height" textAlign=${q(n.align === 'end' ? 'right' : n.align)}`);
  } else {
    p.push('textAutoResize="width"');
  }
  p.push(`font=${q(n.font)} size={${n.size}} weight={${n.weight}} lineHeight={${n.lh}} color=${q(n.color)}`);
  // The tool has names for whole hundreds. A variable font takes any weight.
  if (n.weight % 100) p.push(`fontVariations={{ wght: ${n.weight} }}`);
  if (n.ls) p.push(`letterSpacing={${n.ls}}`);
  if (n.italic) p.push('italic');
  if (n.deco) p.push(`textDecoration=${q(n.deco.includes('underline') ? 'underline' : 'strikethrough')}`);
  if (n.deco && n.decoWidth) p.push(`textDecorationThickness={${num(n.decoWidth)}} textUnderlineOffset={${num(n.decoOffset)}}`);
  if (n.deco && n.decoStyle) p.push(`textDecorationStyle=${q(n.decoStyle)}`);
  if (n.deco && n.decoColor) p.push(`textDecorationColor=${q(n.decoColor)}`);
  if (n.features) p.push(`fontFeatures={{ ${Object.entries(n.features).map(([k, v]) => `${k}: ${v}`).join(', ')} }}`);
  const text = keptSpaces(n.text);
  if (n.prop) p.push(`text={property(${q(n.prop)}, ${q(text)})}`);
  return `<Text ${p.join(' ')}>{${q(text)}}</Text>`;
}

// Inline svg: attribute names become JSX camel case.
function svgEl(n, inLayout) {
  const camel = (s) => s.replace(/-([a-z])/g, (_, c) => c.toUpperCase());
  const markup = n.markup.replace(/(\s)([a-z]+(?:-[a-z]+)+)=/g, (_, sp, a) => sp + camel(a) + '=').replace(/ xmlns="[^"]*"/, '');
  // OpenPencil draws an svg at its view box size, so the view box is dropped and the content is scaled by hand.
  let m = markup;
  const vb = /viewBox="([\d.\- ]+)"/.exec(m);
  if (vb) {
    const [vx, vy, vw] = vb[1].split(/\s+/).map(Number);
    const k = n.w / vw;
    m = m.replace(/ viewBox="[^"]*"/, '').replace(/(<svg[^>]*>)([\s\S]*)(<\/svg>)/, (_, a, b, c) => `${a}<g transform="translate(${-vx * k} ${-vy * k}) scale(${k})">${b}</g>${c}`);
  }
  const pos = (!inLayout || n.absolute) ? ` x={${num(n.x)}} y={${num(n.y)}}` : '';
  return `<Frame name={${q(n.name)}} w={${num(n.w)}} h={${num(n.h)}}${pos}${inLayout && n.absolute ? ' position="absolute"' : ''}${n.rotate ? ` rotate={${n.rotate}}` : ''}${n.opacity < 1 ? ` opacity={${n.opacity}}` : ''}>${m}</Frame>`;
}

export function toJsx(n, inLayout = false) {
  switch (n.t) {
    case 'text': return textEl(n, inLayout);
    case 'svg': return svgEl(n, inLayout);
    case 'image': return `<Frame ${frameProps({ ...n, bg: '#e5e5e5' }, inLayout)} />`;
    case 'instance': {
      const p = [`of=${q(n.of)}`, `name={${q(n.name)}}`];
      for (const [k, v] of Object.entries(n.variant || {})) p.push(`${k}=${q(v)}`);
      // Component text is data. Top-level props such as label and x belong to the drawing.
      if (n.text && Object.keys(n.text).length) p.push(`properties={${q(n.text)}}`);
      if (!inLayout || n.absolute) p.push(`x={${num(n.x)}} y={${num(n.y)}}`);
      if (inLayout && n.absolute) p.push('position="absolute"');
      p.push(`w={${num(n.w)}} h={${num(n.h)}}`, ...corners(n));
      return `<Instance ${p.join(' ')} />`;
    }
    default: {
      const lay = exactLayout(n);
      const kids = (n.children || []).map((c) => toJsx(c, lay)).join('\n');
      return `<Frame ${frameProps(n, inLayout)}>\n${kids}\n</Frame>`;
    }
  }
}

/** A component set of variants. Each variant is a captured component spec. */
export function componentSetJsx(name, variants, x, y) {
  const parts = variants.map((v) => {
    const s = v.spec;
    const lay = exactLayout(s);
    const kids = (s.children || []).map((c) => toJsx(c, lay)).join('\n');
    return `<Component ${frameProps({ ...s, name: Object.entries(v.variant).map(([k, val]) => `${k}=${val}`).join(', '), absolute: false }, true)}>\n${kids}\n</Component>`;
  });
  return `<ComponentSet name={${q(name)}} x={${x}} y={${y}} flex="row" gap={24} items="start">\n${parts.join('\n')}\n</ComponentSet>`;
}
