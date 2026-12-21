import { createHash } from 'node:crypto';
import { toJsx } from './jsx.mjs';

const property = /^[A-Za-z][A-Za-z0-9_]{0,47}$/;
function valid(condition) {
  if (!condition) throw Error('The captured interface tree is invalid.');
}

// The page supplies data only. In particular the raw SVG and the property
// names that enter JSX cannot contain handlers, URLs or expressions.
function vector(markup) {
  valid(typeof markup === 'string' && /^<svg\s/.test(markup) && !/[{}]/.test(markup));
  const tags = markup.replace(/<\/?(?:svg|path|g|circle|ellipse|line|polygon|polyline|rect|defs|clipPath|mask|linearGradient|radialGradient|stop)(?:\s+[\w-]+="[^"<>]*")*\s*\/?>/g, '');
  valid(!tags.trim() && !/\son\w+=|\shref=|url\((?!#)/i.test(markup));
}

export function renderSpec(job, masterNames) {
  const { script, spec } = job.Capture;
  const defaults = new Map((script.defaults || []).map(v => [v.property, v.value ?? '']));
  const images = [];
  const placements = [];
  let count = 0;
  function visit(n, depth) {
    valid(depth < 96 && ++count <= 12000 && ['frame','text','svg','image','instance'].includes(n.t));
    for (const v of [n.w,n.h,n.x,n.y,n.size,n.weight,n.lh,n.ls,n.opacity,n.rotate,n.layout?.gap,
      ...Object.values(n.border?.w || {}), ...(n.radius || [])]) {
      if (v != null) valid(Number.isFinite(v) && Math.abs(v) <= 1e6);
    }
    valid(typeof n.name === 'string' && n.w >= 0 && n.h >= 0);
    if (n.t === 'svg') vector(n.markup);
    if (n.t === 'text') {
      for (const [k,v] of Object.entries(n.features || {})) valid(/^\w{4}$/.test(k) && typeof v === 'boolean');
      valid(typeof n.text === 'string');
      if (n.prop && defaults.has(n.prop)) {
        valid(property.test(n.prop));
        n.text = defaults.get(n.prop);
        defaults.delete(n.prop);
      } else delete n.prop;
    }
    if (n.t === 'instance') {
      valid(masterNames.has(n.of));
      const values = Object.entries(n.text || {});
      valid(values.every(([k,v]) => property.test(k) && typeof v === 'string'));
      valid(script.instances.some(i => i.key === n.of && (i.overrides || []).length === values.length &&
        (i.overrides || []).every(t => n.text[t.property] === (t.value ?? ''))));
      placements.push(n.of);
      n.of = masterNames.get(n.of);
      n.name = n.of;
      delete n.variant;
    }
    const image = n.image || n.src?.replace(/^data:image\/png;base64,/, '');
    if (image) {
      valid(/^iVBORw0KGgo[A-Za-z0-9+/]+=*$/.test(image));
      const marker = 'import-image-' + job.Key + '-' + count;
      images.push({ marker, name: n.name, data: image });
      n.name = marker;
    }
    for (const child of n.children || []) visit(child,depth+1);
  }
  let root = structuredClone(spec);
  visit(root,0);
  valid(!defaults.size && (script.instances || []).every(i => placements.includes(i.key)));
  if (root.t !== 'frame' || root.image) root = { t:'frame', w:root.w, h:root.h, children:[root] };
  Object.assign(root,{ name: job.Name + ' [' + job.Key.slice(0,12) + ']', x:0, y:0 });
  let jsx = toJsx(root);
  if (job.Kind === 'component') jsx = jsx.replace(/^<Frame /,'<Component ').replace(/<\/Frame>$/,'</Component>');
  return { jsx, images, placements };
}

export function snapshot(graph, root) {
  const hash = createHash('sha256');
  function visit(node) {
    // Ignore serialization bookkeeping, but keep source prototype actions.
    const { source, ...props } = node;
    hash.update(JSON.stringify([props, source?.fig?.rawNodeFields?.prototypeInteractions]));
    graph.getChildren(node.id).forEach(visit);
  }
  visit(root);
  return hash.digest('hex');
}

export function instances(graph, root, masters) {
  const keys = new Map(Object.entries(masters).map(([key,id]) => [id,key]));
  const result = [];
  function visit(n) {
    if (n.type === 'INSTANCE') result.push({ key:keys.get(n.componentId) || '', node_id:n.id });
    else graph.getChildren(n.id).forEach(visit);
  }
  visit(root);
  return result;
}

// Reuse the existing root and matching instance identities so other frames
// can still point to them. A changed linked placement needs an explicit edit.
export function replaceTree(graph, old, fresh, links) {
  const pairs = new Map();
  function match(a,b) {
    if (!a || a.type !== b.type || a.componentId !== b.componentId) return;
    pairs.set(b.id,a);
    const previous = graph.getChildren(a.id);
    graph.getChildren(b.id).forEach((child,i) => match(previous[i],child));
  }
  match(old,fresh);
  const retained = new Set([...pairs.values()].map(n => n.id));
  if (!retained.has(old.id) || Object.keys(links).some(id => !retained.has(id))) throw Error('A linked placement changed.');
  const children = n => graph.getChildren(n.id);
  function drop(n) {
    children(n).forEach(drop);
    if (!retained.has(n.id)) graph.nodes.delete(n.id);
  }
  drop(old);
  function transfer(node,parentId) {
    const previous = pairs.get(node.id);
    const id = previous?.id || node.id;
    const childIds = children(node).map(child => transfer(child,id));
    if (previous) {
      const { source, id: ignored, ...properties } = node;
      graph.updateNode(id,{ ...properties, childIds, parentId });
      graph.nodes.delete(node.id);
    } else graph.updateNode(id,{ parentId,childIds });
    return id;
  }
  const parent = graph.getNode(fresh.parentId);
  graph.updateNode(parent.id,{ childIds:parent.childIds.filter(id => id !== fresh.id) });
  transfer(fresh,old.parentId);
}
