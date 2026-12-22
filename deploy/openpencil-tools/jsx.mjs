// Turns node specs (from lib/capture.js) into OpenPencil design JSX for the `render` tool.
const q = (s) => JSON.stringify(s);
const num = (n) => Math.round(n * 100) / 100;

function frameProps(n, inLayout, rasterOk) {
  const p = [`name={${q(n.name)}}`];
  if (!inLayout || n.absolute) p.push(`x={${num(n.x)}} y={${num(n.y)}}`);
  if (inLayout && n.absolute) p.push('position="absolute"');
  p.push(`w={${num(n.w)}} h={${num(n.h)}}`);
  if (n.bg && !n.imageSrc) p.push(`bg=${q(n.bg)}`);
  if (n.border) {
    const { w, color } = n.border;
    p.push(`stroke=${q(color)} strokeAlign="inside"`);
    if (w.t === w.r && w.r === w.b && w.b === w.l) p.push(`strokeWidth={${w.t}}`);
    else p.push(`strokeWeights={{ top: ${w.t}, right: ${w.r}, bottom: ${w.b}, left: ${w.l} }}`);
  }
  if (n.radius) {
    const [tl, tr, br, bl] = n.radius;
    if (tl === tr && tr === br && br === bl) p.push(`rounded={${tl}}`);
    else p.push(`roundedTL={${tl}} roundedTR={${tr}} roundedBR={${br}} roundedBL={${bl}}`);
  }
  if (n.shadow) p.push(`shadow=${q(n.shadow)}`);
  if (n.opacity !== undefined && n.opacity < 1) p.push(`opacity={${n.opacity}}`);
  if (n.clip) p.push('overflow="hidden"');
  if (n.layout) {
    const l = n.layout;
    p.push(`flex=${q(l.dir)} gap={${l.gap}} pt={${num(l.pad.t)}} pr={${num(l.pad.r)}} pb={${num(l.pad.b)}} pl={${num(l.pad.l)}}`);
    p.push(`justify=${q(l.justify)} items=${q(l.items)}`);
  }
  return p.join(' ');
}

function textEl(n, inLayout, ctx) {
  const p = [`name={${q(n.name)}}`];
  if (!inLayout || n.absolute) p.push(`x={${num(n.x)}} y={${num(n.y)}}`);
  if (inLayout && n.absolute) p.push('position="absolute"');
  // Lines are cut where the browser cut them, so the text never wraps differently.
  if (n.trunc) {
    // Cut with an ellipsis where the browser cut it.
    p.push(`w={${Math.floor(n.w)}} h={${n.h}} textAutoResize="none" maxLines={1} textTruncation="ending"`);
  } else if (n.align === 'center' || n.align === 'right' || n.align === 'end') {
    p.push(`w={${Math.ceil(n.w) + 4}} textAutoResize="height" textAlign=${q(n.align === 'end' ? 'right' : n.align)}`);
  } else {
    p.push('textAutoResize="width"');
  }
  p.push(`font=${q(n.font)} size={${n.size}} weight={${n.weight}} lineHeight={${n.lh}} color=${q(n.color)}`);
  if (n.ls) p.push(`letterSpacing={${n.ls}}`);
  if (n.italic) p.push('italic');
  if (n.deco) p.push(`textDecoration=${q(n.deco.includes('underline') ? 'underline' : 'strikethrough')}`);
  if (n.features) p.push(`fontFeatures={{ ${Object.entries(n.features).map(([k, v]) => `${k}: ${v}`).join(', ')} }}`);
  if (n.prop) p.push(`text={property(${q(n.prop)}, ${q(n.text)})}`);
  return `<Text ${p.join(' ')}>{${q(n.text)}}</Text>`;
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
  return `<Frame name={${q(n.name)}} w={${num(n.w)}} h={${num(n.h)}}${pos}${inLayout && n.absolute ? ' position="absolute"' : ''}${n.rotate ? ` rotate={${n.rotate}}` : ''}>${m}</Frame>`;
}

export function toJsx(n, inLayout = false) {
  switch (n.t) {
    case 'text': return textEl(n, inLayout);
    case 'svg': return svgEl(n, inLayout);
    case 'image': return `<Frame ${frameProps({ ...n, bg: '#e5e5e5' }, inLayout)} />`;
    case 'instance': {
      const p = [`of=${q(n.of)}`, `name={${q(n.name)}}`];
      for (const [k, v] of Object.entries(n.variant || {})) p.push(`${k}=${q(v)}`);
      for (const [k, v] of Object.entries(n.text || {})) p.push(`${k}={${q(v)}}`);
      if (!inLayout || n.absolute) p.push(`x={${num(n.x)}} y={${num(n.y)}}`);
      if (inLayout && n.absolute) p.push('position="absolute"');
      p.push(`w={${num(n.w)}} h={${num(n.h)}}`);
      return `<Instance ${p.join(' ')} />`;
    }
    default: {
      const lay = !!n.layout;
      const kids = (n.children || []).map((c) => toJsx(c, lay)).join('\n');
      return `<Frame ${frameProps(n, inLayout)}>\n${kids}\n</Frame>`;
    }
  }
}

/** A component set of variants. Each variant is a captured component spec. */
export function componentSetJsx(name, variants, x, y) {
  const parts = variants.map((v) => {
    const s = v.spec;
    const lay = !!s.layout;
    const kids = (s.children || []).map((c) => toJsx(c, lay)).join('\n');
    return `<Component ${frameProps({ ...s, name: Object.entries(v.variant).map(([k, val]) => `${k}=${val}`).join(', '), absolute: false }, true)}>\n${kids}\n</Component>`;
  });
  return `<ComponentSet name={${q(name)}} x={${x}} y={${y}} flex="row" gap={24} items="start">\n${parts.join('\n')}\n</ComponentSet>`;
}
