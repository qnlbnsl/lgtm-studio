import { createHash } from 'node:crypto';
import { isDeepStrictEqual } from 'node:util';
import { blurred, exactLayout, textBox, toJsx } from './jsx.mjs';
import { beforeOrganization, importKey, importName, matchesImport, onBoard } from './ui-layout.mjs';

const property = name => typeof name === 'string' && name.trim() && /^[^\p{Cc}]{1,48}$/u.test(name);

// Why a captured tree cannot be drawn, in words that name the layer. The import passes them on.
export class TreeProblem extends Error {}
function valid(condition, why) {
  if (!condition) throw new TreeProblem(why);
}
const layerName = n => 'The layer "' + String(n.name || n.text || n.t).slice(0,60) + '"';

// The page supplies data only. Raw SVG must not contain handlers, URLs or expressions.
function vector(markup) {
  valid(typeof markup === 'string' && /^<svg\s/.test(markup), 'has a picture that is no icon');
  valid(!/[{}]/.test(markup), 'has an icon with a brace in it');
  const tags = markup.replace(/<\/?(?:svg|path|g|circle|ellipse|line|polygon|polyline|rect|defs|clipPath|mask|linearGradient|radialGradient|stop)(?:\s+[\w-]+="[^"<>]*")*\s*\/?>/g, '');
  valid(!tags.trim(), 'has an icon with a part that cannot be drawn: ' + (tags.match(/<\/?([\w-]+)/)?.[0].replace(/^<\/?/,'') ?? tags.trim().slice(0,20)));
  const outside = markup.match(/\s(on\w+|href)=|url\((?!#)/i);
  valid(!outside, 'has an icon with a handler or an address in it: ' + (outside?.[1] ?? 'url'));
}

// A text in a font of the machine, which the page did not load, is drawn in another font here. Its
// width then says nothing about its place, so the layers beside it get places of their own and the
// placement check leaves the width to the comparison of the pictures. A font of the machine that came with the
// capture (`base`) is drawn as it is.
export function markForeignText(job) {
  const own = job.Capture?.fonts && new Set(job.Capture.fonts.filter(f => !f.from).map(f => f.family.toLowerCase()));
  const base = new Set((job.Capture?.fonts || []).filter(f => f.base).map(f => [f.family.toLowerCase(),f.weight,f.style].join()));
  if (own) (function visit(n) {
    if (n.t === 'text' && !own.has(n.font.toLowerCase()) &&
      !base.has([n.font.toLowerCase(),Math.round(n.weight/100)*100,n.italic ? 'italic' : 'normal'].join())) n.foreign = true;
    n.children?.forEach(visit);
  })(job.Capture.spec);
}

// Characters drawn as pictures leave spaces in the text underneath.
function shownText(spec, name, value) {
  return spec.shown && Object.hasOwn(spec.shown,name) ? spec.shown[name] : value;
}

function textProperty(master, name) {
  const matches = master.componentPropertyDefinitions.filter(p => p.name === name);
  if (matches.length === 1 && matches[0].type === 'TEXT') return matches[0];
}

// A page can show a component with other round corners or with other shadows. Only such a difference becomes a value of
// the placed one, so that every other change of the component still reaches it. What the component holds can reach over
// its edge, so other shadows get a layer of their own below the placed one. A shadow inside the box belongs to the
// placed one itself, and a ring inside it is a line above. `parse` reads a list of shadows.
export function ownLooks(graph, spec, masters, parse) {
  const { look, ...rest } = spec, master = look && masters.get(spec.of), layers = [], above = [];
  if (master) {
    const shown = list => list.some(v => v.visible), inside = graph.getChildren(master.id);
    const corners = master.independentCorners ? [master.topLeftRadius, master.topRightRadius, master.bottomRightRadius, master.bottomLeftRadius] : Array(4).fill(master.cornerRadius);
    // The page can show the component larger or smaller, and its own values are those of the natural size.
    const scale = spec.scale ?? 1, radius = (look.radius ?? [0,0,0,0]).map(v => v / scale);
    if ((shown(master.fills) || shown(master.strokes) || master.clipsContent) && radius.some((v,i) => Math.abs(v - corners[i]) > 0.1)) rest.radius = radius;
    const all = (look.shadow ?? '').split(', ').filter(Boolean), outer = all.filter(s => !s.startsWith('inset ')).join(', ');
    // The component can have its shadows in a layer too, or its rings as lines.
    const has = (inside.find(n => n.name==='shadow') ?? master).effects, wanted = parse(look.shadow ? blurred(look.shadow) : ''), near = (a,b) => Math.abs(a - b) < 0.05;
    const same = has.length===wanted.length && has.every((e,i) => { const w = wanted[i]; return e.type===w.type && near(e.radius,w.radius / scale) && near(e.spread,w.spread / scale) &&
      near(e.offset.x,w.offset.x / scale) && near(e.offset.y,w.offset.y / scale) && ['r','g','b','a'].every(k => near(e.color[k],w.color[k])); });
    if (!same && !inside.some(n => ['shadow','ring','inner shadow'].includes(n.name)) && (look.ground || !outer)) {
      rest.bare = has.length > 0;
      // The browser starts an inner shadow inside the border, and the design tool at the outer edge and over the border. It
      // also needs a box that cuts what it holds for a wider one. So a ring is a line above the placed one.
      const edge = shown(master.strokes) ? master.strokeWeight ?? 0 : 0, rim = edge * scale, line = s => s.match(/^inset 0 0 0 ([\d.]+) (\S+)$/);
      const inner = all.filter(s => s.startsWith('inset ') && !line(s)).join(', ');
      if (inner) rest.inner = parse(blurred(inner)).map(e => ({ ...e,radius:e.radius / scale,offset:{ x:e.offset.x / scale,y:e.offset.y / scale },spread:e.spread / scale + edge }));
      for (const [,w,color] of all.map(line).filter(Boolean).reverse()) above.push({ t:'frame',name:'inner shadow',x:spec.x + rim,y:spec.y + rim,w:spec.w - 2*rim,h:spec.h - 2*rim,children:[],absolute:true,bg:null,raster:null,shadow:null,
        radius:look.radius?.map(v => Math.max(0,v - rim)) ?? null,border:{ w:{ t:+w,r:+w,b:+w,l:+w },color },opacity:1,clip:false,layout:null });
      if (outer) layers.push({ t:'frame',name:'shadow',x:spec.x,y:spec.y,w:spec.w,h:spec.h,children:[],absolute:true,bg:look.ground,raster:null,shadow:outer,radius:look.radius,border:null,opacity:1,clip:true,layout:null });
    }
  }
  const own = { ...(master ? rest : spec), ...(spec.children && { children:spec.children.flatMap(n => ownLooks(graph,n,masters,parse)) }) };
  return layers.length || above.length ? [...layers,own,...above] : own;
}

export function renderSpec(job, masters) {
  const { script, spec } = job.Capture;
  const defaults = new Map((script.defaults || []).map(v => [v.property, v.value ?? '']));
  const images = [], gradients = [];
  const placements = [], measurements = [];
  const planned = new Map((script.instances ?? []).filter(i=>i.path).map(i=>[i.path+' >> nth=0',i.key]));
  function placed(n) {
    if (planned.size && planned.get(n.locator)===n.of) planned.delete(n.locator);
    placements.push(n.of);
  }
  let count = 0;
  const png = data => valid(/^iVBORw0KGgo[A-Za-z0-9+/]+=*$/.test(data), 'has a picture that is no PNG');
  function validateSolid(n) {
    if (n.edge!==undefined) {
      valid(typeof n.edge==='string','has an invalid edge');
      validateSolid({solid:n.edge});
    }
    if (n.iconPaint!==undefined) valid(n.t==='svg' && Array.isArray(n.iconPaint) && n.iconPaint.length<=12000 &&
      n.iconPaint.every(p=>p && Object.entries(p).every(([field,c])=>['fills','strokes'].includes(field) && /^#[0-9a-f]{6}$/i.test(c))), 'has invalid icon colours');
    if (n.solid===undefined) return;
    valid(!n.gradients && !n.own && (n.solid===null || typeof n.solid==='string' &&
      /^(?:#[0-9a-f]{6}(?:[0-9a-f]{2})?|rgba\((?:\d{1,3},){3}0\.\d+\))$/i.test(n.solid)), 'has an invalid solid background');
  }
  function validateGradients(n) {
    valid(Array.isArray(n.gradients) && n.gradients.length > 0, 'has no gradient paints');
    for (const g of n.gradients) valid(typeof g.color === 'string' ||
      Array.isArray(g.stops) && g.stops.length && Array.isArray(g.points) && g.points.length === 3 &&
      g.points.every(p => Array.isArray(p) && p.length === 2) && g.stops.every(s => typeof s.color === 'string') &&
      [g.opacity,...g.points.flat(),...g.stops.flatMap(s => [s.at,s.opacity])].every(v => Number.isFinite(v) && Math.abs(v) <= 1e6), 'has a gradient that cannot be drawn');
    if (n.t!=='svg') valid(['frame','instance'].includes(n.t) && !n.image && !n.own && n.w > 0 && n.h > 0 &&
      (n.bg == null || typeof n.bg === 'string') &&
      n.gradients.every(g => g.color == null && typeof g.linear === 'boolean' &&
        g.stops.length >= 2 && g.stops.every((s,i) => s.at >= 0 && s.at <= 1 && (!i || s.at > g.stops[i-1].at))),
      'has a background gradient that cannot be drawn');
  }
  function validateBoxes(boxes,depth) {
    valid(Array.isArray(boxes) && depth < 96, 'has measures that are nested too deep');
    for (const [i,b] of boxes.entries()) {
      valid(++count<=12000, 'comes after the 12000 layers that one drawing can have');
      valid(['frame','image','svg','text'].includes(b.t), 'has a part of the unknown kind ' + b.t);
      valid([b.x,b.y,b.w,b.h].every(v=>Number.isFinite(v) && Math.abs(v)<=1e6) && b.w>=0 && b.h>=0, `has a part ${b.text ? JSON.stringify(b.text.slice(0,40)) : b.t} with the impossible box ${[b.x,b.y,b.w,b.h].join(', ')}`);
      if (b.of) {
        valid(b.t==='frame' && masters.has(b.of), 'has an unknown nested component');
        placed(b);
      }
      if (b.rotate != null) valid(b.t==='frame' && Number.isFinite(b.rotate) && Math.abs(b.rotate)<=1e6, 'has an invalid rotation');
      if (b.text != null) valid(b.t==='text' && typeof b.text==='string', 'has a text that is no text');
      if (b.whole) {
        valid(b.t==='text' && b.whole.t==='text' && Number.isInteger(b.parts) && b.parts>0 && i+b.parts<=boxes.length, 'has a text without all of its lines');
        for (let j=1;j<b.parts;j++) valid(boxes[i+j].t==='text' && !boxes[i+j].whole, 'has a text without all of its lines');
        validateBoxes([b.whole],depth+1);
      }
      if (b.own != null) png(b.own);
      validateSolid(b);
      if (b.gradients) {
        valid(b.t==='frame','has a background gradient outside a frame');
        validateGradients(b);
      }
      if (b.ellipsis) valid(b.t==='text' && b.text==='…', 'has an invalid ellipsis');
      if (b.cut) valid(['x','y','w','h'].every(k => Number.isFinite(b.cut[k]) && Math.abs(b.cut[k])<=1e6), 'has a text that is cut at an impossible place');
      if (b.ground) valid(b.t==='frame' && [...(b.ground.radius || [NaN]),...Object.values(b.ground.w || {})].every(v => Number.isFinite(v) && v>=0 && v<=1e6), 'has an impossible border around a line');
      if (b.wrapped != null) valid(b.t==='text' && typeof b.wrapped==='string', 'has a text that is no text');
      if (b.children) validateBoxes(b.children,depth+1);
    }
  }
  function visit(n, depth) {
    const name = layerName(n);
    try { check(n,depth); } catch (err) {
      // The innermost layer has the reason. A sentence is already complete.
      if (err instanceof TreeProblem && !err.message.endsWith('.')) throw new TreeProblem(name + ' ' + err.message + '.');
      throw err;
    }
    for (const child of n.children || []) visit(child,depth+1);
  }
  function check(n, depth) {
    valid(depth < 96, 'is nested too deep');
    valid(++count <= 12000, 'comes after the 12000 layers that one drawing can have');
    valid(['frame','text','svg','image','instance'].includes(n.t), 'is of the unknown kind ' + n.t);
    for (const v of [n.w,n.h,n.x,n.y,n.size,n.scale,n.weight,n.lh,n.ls,n.opacity,n.rotate,n.layout?.gap,n.decoWidth,n.decoOffset,
      ...Object.values(n.border?.w || {}), ...(n.radius || [])]) {
      if (v != null) valid(Number.isFinite(v) && Math.abs(v) <= 1e6, 'has the impossible measure ' + v);
    }
    if (n.scale != null) valid(n.scale > 0, 'has an invalid scale');
    valid(typeof n.name === 'string' && n.w >= 0 && n.h >= 0, `has the impossible size ${n.w} by ${n.h}`);
    if (n.border?.dash) valid(['dashed','dotted'].includes(n.border.dash) ||
        Array.isArray(n.border.dash) && n.border.dash.length === 2 && n.border.dash.every(v => v >= 0 && v <= 1000), 'has the unknown border ' + n.border.dash);
    if (n.t === 'svg') vector(n.markup);
    if (n.gradients) {
      validateGradients(n);
      if (n.t==='svg') {
        const marker = 'import-gradient-' + job.Key + '-' + count;
        gradients.push({ marker, name: n.name, paints: n.gradients });
        n.name = marker;
      }
    }
    if (n.t === 'text') {
      for (const [k,v] of Object.entries(n.features || {})) valid(/^\w{4}$/.test(k) && typeof v === 'boolean', 'has an unknown font feature');
      valid(typeof n.text === 'string', 'has no text');
      if (n.prop && defaults.has(n.prop)) {
        valid(property(n.prop), 'belongs to a text property without a usable name');
        // The captured text has the browser's line breaks, which the plain value does not know.
        // A text with pictures has spaces in their place, and its value has the characters and the page's own case.
        const value = defaults.get(n.prop), plain = t => t.replace(/\s+/g,' ').trim(), low = t => plain(t).toLowerCase();
        if (n.value === undefined ? plain(n.text) !== plain(value) : low(n.value) !== low(value)) n.text = value;
        defaults.delete(n.prop);
      } else delete n.prop;
    }
    if (n.t === 'instance') {
      validateSolid(n);
      const master = masters.get(n.of);
      valid(master, 'is a placed component that is not drawn yet');
      const values = Object.entries(n.text || {});
      valid(values.every(([k,v]) => property(k) && typeof v === 'string'), 'has a text property without a usable name or value');
      valid(script.instances.some(i => i.key === n.of && (i.overrides || []).length === values.length &&
        (i.overrides || []).every(t => n.text[t.property] === (t.value ?? ''))), 'has other texts than the list of the page gives it');
      for (const [k,v] of Object.entries(n.shown || {})) valid(Object.hasOwn(n.text,k) && typeof v === 'string', 'shows a text that the list of the page does not have');
      placed(n);
      if (n.boxes) validateBoxes(n.boxes,depth+1);
      measurements.push(n);
      // Use the current file's IDs, even for properties whose names a JavaScript
      // object validator would discard (for example, constructor).
      n.text = Object.fromEntries(values.map(([name,value]) => {
        const def = textProperty(master,name);
        valid(def, 'has the text property "' + name + '", which its component does not have');
        return [def.id,shownText(n,name,value)];
      }));
      // Two components can share a name, and the tool takes the first one that it has loaded.
      n.of = master.id;
      n.name = master.name;
      delete n.variant;
    }
    const image = n.image || n.src?.replace(/^data:image\/png;base64,/, '');
    if (image) {
      png(image);
      const marker = 'import-image-' + job.Key + '-' + count;
      images.push({ marker, name: n.name, data: image, clear: n.clear === true });
      n.name = marker;
    }
  }
  let root = structuredClone(spec);
  visit(root,0);
  // The capture names the places that the page has out of sight or inside another placed component.
  valid(!planned.size,'A planned component is missing from the captured layers.');
  const lost = (script.instances || []).find(i => !placements.includes(i.key) && !spec.apart?.includes(i.path || i.selector));
  valid(!defaults.size, 'The text property "' + defaults.keys().next().value + '" has no text on the page.');
  valid(!lost, 'The component at "' + (lost?.path || lost?.selector) + '" is in the list of the page, but the page does not show it.');
  if (root.t !== 'frame' || root.image) root = { t:'frame', w:root.w, h:root.h, children:[root] };
  Object.assign(root,{ name: importName(job), x:0, y:0 });
  let jsx = toJsx(root);
  if (job.Kind === 'component') jsx = jsx.replace(/^<Frame /,'<Component ').replace(/<\/Frame>$/,'</Component>');
  return { jsx, images, gradients, placements, measurements, root };
}

// What the page showed around the element decides whether a missing part can be seen.
export function backdropProblem(job) {
  if (job.Kind === 'component' && !job.Capture.spec.picture?.backdrop) {
    return 'This state was captured without the page behind it. Capture it again.';
  }
}

// A first save may be present even when Studio lost the machine reply.
// A nested layer or a different kind of node cannot stand in for the item.
export function importedRoot(graph, job) {
  const recorded = graph.getNode(job.Node);
  const type = job.Kind === 'component' ? 'COMPONENT' : 'FRAME';
  // A recorded layer stays protected even when the owner moved or renamed it.
  // Another file can reuse the same numeric ID for an unrelated import.
  if (recorded?.type===type && (matchesImport(recorded,job.Key) ||
      (!importKey(recorded) && !/ \[[a-f0-9]{12}\]$/i.test(recorded.name) && onBoard(graph,recorded)))) return recorded;
  if (job.Action!=='capture') return;
  const matches = [...graph.nodes.values()].filter(n => n.type===type && onBoard(graph,n) && matchesImport(n,job.Key));
  if (matches.length > 1) throw Error('Several top-level layers have this import key.');
  return matches[0];
}

export function snapshot(graph, root) {
  return layerHash(graph,root,false);
}

// Reopening materializes new glyphs for the changed text. The rest of
// the saved screen must still match, including that layer's geometry.
export function redrawSnapshot(graph,root,layer) {
  return layerHash(graph,root,false,true,'',undefined,undefined,layer);
}

// Every value that proves that nobody edited the drawing. Screens saved before
// 2026-12-28 kept the note about the default direction in theirs.
export function snapshots(graph, root) {
  const current = snapshotVariants(graph,root);
  const old = beforeOrganization(root);
  return old ? [...current,...snapshotVariants(graph,old.root,old)] : current;
}

// The offline organizer must prove that every previous snapshot can still
// be recognized after saving and reparsing the grouped file.
export function previousSnapshots(graph,node) {
  const old=beforeOrganization(node);
  return old && snapshotVariants(graph,old.root,old);
}

function snapshotVariants(graph,node,placement) {
  // Only instance overrides vary across guard encodings. Serialize large text
  // and vector properties once, and release the cache after each root.
  const shared=new Map();
  return ['','noted','legacy'].map(mode=>layerHash(graph,node,false,true,mode,placement,shared));
}

// The old fig reader also recorded each assigned text property as a layer
// override. Recreate that representation only when comparing a saved hash.
function legacyLayers(graph, instance, entries) {
  const layers = new Map(entries);
  const assignments = instance.componentPropertyAssignments;
  function visit(id) {
    for (const child of graph.getChildren(id)) {
      if (child.type==='INSTANCE') continue;
      for (const {field,propertyId} of child.componentPropertyReferences ?? []) {
        if (field!=='TEXT' || !Object.hasOwn(assignments,propertyId)) continue;
        // Keep real overrides, including manual text edits, in preference to defaults.
        layers.set(child.id,new Map([['text',assignments[propertyId]],['styleRuns',[]],
          ['textParagraphs',[]],...layers.get(child.id) ?? []]));
      }
      if (child.childIds?.length) visit(child.id);
    }
  }
  if (instance.componentId && assignments && Object.keys(assignments).length) visit(instance.componentId);
  return [...layers].map(([id,fields])=>[id,new Map([...fields,['sourceComponentId',id]])]);
}

// Opening a 0.17 drawing in 0.19 adds these defaults to every layer. Keep
// the saved hash until the owner actually changes one of the new fields.
function omitNewDefaults(props) {
  if (props.skew===0) delete props.skew;
  if (props.shrinksPastPadding===false) delete props.shrinksPastPadding;
  for (const field of ['relativeWidth','relativeHeight','slide','animation','timeline']) {
    if (props[field]===null) delete props[field];
  }
  if (props.keyframeTracks && !Object.keys(props.keyframeTracks).length) delete props.keyframeTracks;
  if (props.motionPresets?.length===0) delete props.motionPresets;
  if (props.deletedFrom?.length===0) delete props.deletedFrom;
  // The empty override state is present even on frames, shapes and text.
  if (props.type!=='INSTANCE' && props.instanceOverrides?.layers) {
    const {layers,...state} = props.instanceOverrides;
    props.instanceOverrides = {...state,descendants:layers};
  }
}

// The persistent edit guard must keep its original encoding. Only the
// short-lived proof hashes binary fields directly, framed by type and size.
function layerHash(graph,root,proof,deep=true,legacy='',organized,shared,redrawn) {
  const hash = createHash('sha256');
  let fields = 0;
  function visit(node) {
    if (shared?.has(node.id)) {
      hash.update(shared.get(node.id));
      graph.getChildren(node.id).forEach(visit);
      return;
    }
    // Ignore serialization bookkeeping, but keep source prototype actions.
    const { source, ...props } = node;
    if (redrawn && node.id===redrawn) {
      for (const field of Object.keys(props)) if (field.startsWith('derived')) delete props[field];
    }
    if (!proof) omitNewDefaults(props);
    if (organized?.auto.has(node.id)) {
      props.pluginData=props.pluginData.filter(p=>p.pluginId!=='open-pencil' || p.key!=='textDirection' || p.value!=='AUTO');
    }
    // The owner edit guard describes the placement and explicit overrides.
    // A verification proof must also see the actual saved expansion. Its
    // derived positions and sizes can be stale even with the right master.
    if (node.type === 'INSTANCE') {
      if (!proof) delete props.childIds;
      // OpenPencil copies Studio's markers from a grouped component onto
      // its instances. The markers describe the master, never the instance.
      if (organized) props.pluginData=props.pluginData.filter(p=>p.pluginId!=='lgtm-studio' || !['item','organized'].includes(p.key));
      // OpenPencil notes the default direction of a placed component, and drops
      // the note when the component is drawn again.
      if (!proof && legacy!=='noted') props.pluginData = props.pluginData?.filter(n => n.pluginId!=='open-pencil' || n.key!=='layoutDirection' || n.value!=='AUTO');
      const state = node.instanceOverrides;
      if (state) {
        // In 0.19 an override names its layer by the path of component IDs.
        // Preserve nested paths and ignore empty entries left by inherited layers.
        const entries = [...state.layers].filter(([,fields])=>fields.size);
        const descendants = legacy ? legacyLayers(graph,node,entries) : entries;
        descendants.sort(([a],[b])=>a.localeCompare(b));
        let self=state.self;
        // Renaming the master makes a previously inherited name explicit.
        // Keep every owner override, including any different instance name.
        if (organized?.inherited.has(node.id) && self?.get('name')===node.name) {
          self=new Map(self);
          self.delete('name');
        }
        props.instanceOverrides = { self, descendants };
      }
    }
    const encoded=JSON.stringify([props, source?.fig?.rawNodeFields?.prototypeInteractions], (_, value) => {
      if (proof && ArrayBuffer.isView(value)) {
        const bytes = new Uint8Array(value.buffer,value.byteOffset,value.byteLength);
        return {binaryField:++fields,type:value.constructor.name,digest:createHash('sha256').update(bytes).digest('hex')};
      }
      if (value instanceof Map) return [...value].sort(([a],[b])=>String(a).localeCompare(String(b)));
      if (!value || typeof value !== 'object' || Array.isArray(value) || ArrayBuffer.isView(value)) return value;
      return Object.fromEntries(Object.keys(value).sort().map(key => [key,value[key]]));
    });
    hash.update(encoded);
    if (node.type!=='INSTANCE') shared?.set(node.id,encoded);
    if (deep && (proof || node.type !== 'INSTANCE')) graph.getChildren(node.id).forEach(visit);
  }
  visit(root);
  if (proof) hash.update(String(fields));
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

// Removing a recorded link only needs its source on this screen. A
// recreated master can leave that instance pointing at the previous ID.
export function flowSource(graph,root,job) {
  return instances(graph,root,job.Masters).some(p =>
    p.node_id===job.Flow.instance_id && (job.Flow.remove || !!p.key));
}

// Reuse the existing root and matching instance identities so other frames
// can still point to them. A changed linked placement needs an explicit edit.
export function replaceTree(graph, old, fresh, links, addresses) {
  const pairs = new Map();
  const children = n => graph.getChildren(n.id);
  const compatible = (a,b) => a.type === b.type && a.componentId === b.componentId;
  // The properties of a layer and of everything inside it.
  const bound = (n,root) => [...(n.componentPropertyReferences ?? []).map(ref =>
    ref.field+' '+(root.componentPropertyDefinitions ?? []).find(p => p.id===ref.propertyId)?.name),
  ...(n.type==='INSTANCE' ? [] : children(n).flatMap(child => bound(child,root)))].sort();
  const sameBound = (n,child) => bound(n,old).length>0 && bound(n,old).join('\n')===bound(child,fresh).join('\n');
  const sharesBound = (n,child) => bound(n,old).some(p => bound(child,fresh).includes(p));
  function match(a,b) {
    if (!compatible(a,b)) throw Error('The imported root changed type.');
    pairs.set(b.id,a);
    const previous = new Set(children(a));
    // Inserting a sibling must not move an existing interaction to it.
    // Match the layer of the same properties first, since two layers can share a name.
    // Match named placements before falling back to a renamed layer.
    const pending = new Set(children(b));
    for (const same of [sameBound,sharesBound,(n,child) => n.name===child.name,() => true]) {
      for (const child of pending) {
        const prior = [...previous].find(n => compatible(n,child) && same(n,child));
        if (!prior) continue;
        previous.delete(prior);
        pending.delete(child);
        match(prior,child);
      }
    }
  }
  match(old,fresh);
  const retained = new Set([...pairs.values()].map(n => n.id));
  if (Object.keys(links).some(id => !retained.has(id))) throw Error('A linked placement changed.');
  const discard = new Set(pairs.keys());
  function collect(n) {
    if (!retained.has(n.id)) discard.add(n.id);
    children(n).forEach(collect);
  }
  collect(old);
  // Resolve all identities before rewriting any parent. Retain the original
  // layer's source record, including links and the persistent file identity.
  const remap = id => pairs.get(id)?.id ?? id;
  // JSX allocates new property IDs on every render. Existing instances assign
  // values by ID, and the fig writer drops assignments with no definition.
  // Keep the IDs for matching properties, including on newly bound layers.
  const propertyIds = new Map();
  for (const def of fresh.componentPropertyDefinitions ?? []) {
    const prior = old.componentPropertyDefinitions.find(p => p.name === def.name && p.type === def.type);
    if (prior) propertyIds.set(def.id,prior.id);
  }
  function transfer(n,parentId) {
    const id = remap(n.id);
    const childIds = children(n).map(child => transfer(child,id));
    const { source, id: ignored, ...properties } = n;
    for (const field of ['componentId','mainComponentId','sourceNodeId','instanceOf']) {
      if (properties[field]) properties[field] = remap(properties[field]);
    }
    if (n === fresh && propertyIds.size) {
      properties.componentPropertyDefinitions = n.componentPropertyDefinitions.map(def =>
        ({...def,id:propertyIds.get(def.id) ?? def.id}));
    }
    if (propertyIds.size && n.componentPropertyReferences?.length) {
      properties.componentPropertyReferences = n.componentPropertyReferences.map(ref =>
        ({...ref,propertyId:propertyIds.get(ref.propertyId) ?? ref.propertyId}));
    }
    // Overrides use the referenced component's paths, independent of the
    // instance ID that we retain when replacing this screen.
    graph.updateNode(id,{ ...properties, childIds, parentId });
    return id;
  }
  transfer(fresh,old.parentId);
  const page = graph.getNode(fresh.parentId);
  graph.updateNode(page.id,{ childIds:page.childIds.filter(id => id !== fresh.id) });
  // A placed component still holds a copy of each layer that its component lost, and the file
  // cannot be saved with a copy of nothing.
  const lost = new Set([...discard].filter(id => !pairs.has(id)));
  const copies = new Set();
  if (lost.size) for (const n of graph.nodes.values()) {
    if (discard.has(n.id)) continue;
    if (lost.has(n.componentId)) copies.add(n);
    // Even an unmodified copy names the component layer in its path.
    if (addresses.parseInstanceLayerId(n.id)?.path.some(id=>lost.has(id))) copies.add(n);
  }
  function drop(n) {
    lost.add(n.id);
    children(n).forEach(drop);
  }
  copies.forEach(drop);
  for (const n of copies) graph.deleteNode(n.id);
  if (lost.size) for (const n of graph.nodes.values()) {
    if (n.type!=='INSTANCE' || discard.has(n.id)) continue;
    const state = n.instanceOverrides;
    const kept = [...state.layers].filter(([key]) => !addresses.parseOverridePathKey(key).some(id=>lost.has(id)));
    if (kept.length<state.layers.size) graph.updateNode(n.id,{ instanceOverrides:{...state,layers:new Map(kept)} });
  }
  // Only detached nodes remain. Never recursively delete a subtree that
  // now includes live children moved to the retained parent.
  for (const id of discard) graph.updateNode(id,{ childIds:[] });
  for (const id of discard) graph.nodes.delete(id);
}

// Compare local coordinates in each parent, independent of image similarity.
// Generated vector paths and expanded instances use their containing boxes.
// Check the text of an instance separately, after the file has been reopened.
// The part of a pixel that the first visible fill covers. The tool keeps the opacity of a colour in both places.
const cover = n => { const f = n.fills?.find(f => f.visible); return f ? Math.min(f.opacity,f.color?.a ?? 1) : 0; };
const alpha = colour => {
  const part = colour.match(/^rgba\((?:[^,]+,){3}([^)]+)\)$/)?.[1];
  return part ? Number(part) : /^#[0-9a-f]{8}$/i.test(colour) ? parseInt(colour.slice(7),16)/255 : 1;
};

// A white card without its fill looks the same on a white page. So the drawing itself must have every
// fill of the capture, at the same opacity. Its colour is left to the pictures, which show it.
function fillProblem(n,s) {
  const near = (x,y) => Math.abs(x-y)<=0.02;
  if (!n.visible) return ' is hidden.';
  if (!near(n.opacity,s.opacity ?? 1)) return ' has another opacity.';
  const image = s.image || s.t==='image' && s.src;
  if (image) return n.fills.some(f => f.visible && f.type==='IMAGE' && near(f.opacity,1)) ? '' : ' has no image.';
  if (s.t==='frame' && s.gradients) {
    const fills = n.fills.filter(f => f.visible);
    if (s.bg && fills.shift()?.type !== 'SOLID') return ' has no colour under its gradients.';
    if (fills.length !== s.gradients.length || s.gradients.some((g,i) => {
      const f = fills[i];
      return f.type !== (g.linear ? 'GRADIENT_LINEAR' : 'GRADIENT_RADIAL') || !near(f.opacity,g.opacity) ||
        f.gradientStops?.length !== g.stops.length || g.stops.some((stop,j) =>
          !near(f.gradientStops[j].position,stop.at) || !near(f.gradientStops[j].color.a,alpha(stop.color)*stop.opacity));
    })) return ' has a missing or changed background gradient.';
  }
  const colour = s.t==='text' ? s.text && s.color : s.t==='frame' && s.bg;
  if (!colour || near(cover(n),alpha(colour))) return '';
  return cover(n) ? ' has a fill of another opacity.' : ' has no fill.';
}

const rgb = c => c[0]==='#' ? c.slice(1,7).match(/../g).map(h => parseInt(h,16)) : c.match(/[\d.]+/g).slice(0,3).map(Number);

// A local colour can look identical to a missing fill on this particular
// page. Verify the reopened paint, including entirely clear backgrounds.
// Preserve vector geometry and stroke settings. Only a measured channel
// on the corresponding shape can be overridden.
export function measuredPaints(graph,node,box) {
  const paints = [];
  if (box.edge) paints.push([node,'strokes',box.edge]);
  if (box.iconPaint) {
    const vectors = n => n.type==='VECTOR' ? [n] : graph.getChildren(n.id).flatMap(vectors);
    const paths = vectors(node);
    if (paths.length!==box.iconPaint.length) return null;
    for (const [i,p] of box.iconPaint.entries()) {
      for (const [field,colour] of Object.entries(p)) {
        if (field==='fills' && !paths[i].fills.some(f=>f.visible) && paths[i].strokes.some(f=>f.visible)) continue;
        paints.push([paths[i],field,colour]);
      }
    }
  }
  return paints;
}

export function paintMatches(node,field,colour) {
  const visible = node[field].filter(p=>p.visible);
  const p = visible[0];
  return visible.length===1 && p.type==='SOLID' && Math.abs(Math.min(p.opacity??1,p.color.a??1)-alpha(colour))<=1e-5 &&
    rgb(colour).every((c,i)=>Math.abs(c-255*[p.color.r,p.color.g,p.color.b][i])<=0.5);
}

function paintProblem(graph,node,box) {
  if (!measuredPaints(graph,node,box)?.every(args=>paintMatches(...args))) {
    return box.iconPaint ? ' has different icon colours from the browser.' : ' has a different border colour from the browser.';
  }
  if (differentFill(node,box)) return node.type==='TEXT' ? ' has a different text colour from the browser.' : ' has a different background from the browser.';
}

function differentFill(node,box) {
  if (box.own || box.solid===undefined && !box.gradients) return false;
  const paints = node.fills.filter(f=>f.visible);
  if (paints.some(p=>p.type==='IMAGE')) return false;
  if (box.gradients && fillProblem(node,{...box,t:'frame',opacity:node.opacity})) return true;
  const colour = box.gradients ? box.bg : box.solid;
  if (!colour) return !box.gradients && paints.length!==0;
  const first = paints[0];
  return paints.length!==1+(box.gradients?.length ?? 0) || first.type!=='SOLID' ||
    Math.abs(cover(node)-alpha(colour))>1e-5 ||
    rgb(colour).some((channel,i)=>Math.abs(channel-255*[first.color.r,first.color.g,first.color.b][i])>0.5);
}

// A border whose sides have several colours is one shape for each colour. Every shape must have its paint.
function borderProblem(graph,n,s) {
  const shapes = n => n.type==='VECTOR' ? [n] : graph.getChildren(n.id).flatMap(shapes);
  const wanted = s.gradients?.map(g => g.color) ?? [...s.markup.matchAll(/ fill="([^"]+)"/g)].map(m => m[1]), drawn = shapes(n);
  const same = (v,colour) => { const f = v.fills.find(f => f.visible); return v.visible && f?.color && Math.abs(cover(v)-alpha(colour))<=0.02 &&
    rgb(colour).every((c,i) => Math.abs(c-255*[f.color.r,f.color.g,f.color.b][i])<=1); };
  return drawn.length===wanted.length && wanted.every((colour,i) => same(drawn[i],colour)) ? '' : ' has a side that is missing or has another colour.';
}

// The icon importer turns ovals and rounded rectangles into cubic curves.
// Recognise only its closed loops, including the handles of every quarter turn.
export function roundPrimitive({ vertices, segments }) {
  const count = vertices.length, oval = count === 4;
  if ((!oval && count !== 8) || segments.length !== count) return;
  const xs = vertices.map(v => v.x), ys = vertices.map(v => v.y);
  const l = Math.min(...xs), r = Math.max(...xs), t = Math.min(...ys), b = Math.max(...ys);
  const rx = oval ? (r-l)/2 : xs[0]-l, ry = oval ? (b-t)/2 : ys[2]-t;
  if (rx <= 0 || ry <= 0 || rx*2 > r-l+0.01 || ry*2 > b-t+0.01) return;
  const points = oval ? [[l,t+ry],[l+rx,b],[r,t+ry],[l+rx,t]] :
    [[l+rx,t],[r-rx,t],[r,t+ry],[r,b-ry],[r-rx,b],[l+rx,b],[l,b-ry],[l,t+ry]];
  // The importer rounds coordinates and handle lengths separately to hundredths of a pixel.
  const near = (a,b) => Math.abs(a-b) <= 0.011;
  const handle = (point,x,y) => (x ? near(point.x,x) : point.x===0) && (y ? near(point.y,y) : point.y===0);
  const quarter = 4/3 * Math.tan(Math.PI/8);
  for (const [i,s] of segments.entries()) {
    const j = (i+1)%count;
    if (s.start !== i || s.end !== j || !near(xs[i],points[i][0]) || !near(ys[i],points[i][1])) return;
    const dx = (xs[j]-xs[i])*quarter, dy = (ys[j]-ys[i])*quarter;
    if (!oval && i%2 === 0) {
      if (!handle(s.tangentStart,0,0) || !handle(s.tangentEnd,0,0)) return;
    } else if (oval ? i%2 === 0 : i%4 === 3) {
      if (!handle(s.tangentStart,0,dy) || !handle(s.tangentEnd,-dx,0)) return;
    } else if (!handle(s.tangentStart,dx,0) || !handle(s.tangentEnd,0,-dy)) return;
  }
  return { oval, rx, ry };
}

// Says which parts of the drawing are only pictures, and how much of the visible area they supply.
export function pictureNote(job) {
  const all = job.Capture.spec.picture?.pictures ?? [];
  if (!all.length) return '';
  const list = all.slice(0,8).map(p => '"' + p.name + '" (' + Math.round(p.share*100) + '%)').join(', ');
  return 'These layers are pictures and not drawn, with their share of the visible area: ' + list + (all.length>8 ? ' and ' + (all.length-8) + ' more.' : '.');
}

function lineProblem(box, text, { lines, pageLines }) {
  const expected = box.lines ?? (box.text ?? box.wrapped ?? text).split('\n').length;
  const actual = lines!==expected ? lines : pageLines;
  if (actual===expected) return '';
  const where = lines!==expected ? 'in OpenPencil' : 'with the page font';
  return `The text "${text.slice(0,60)}" has ${actual} lines ${where} instead of ${expected} in the browser.`;
}

// The page can break a text at other places than its component, also inside a word, and so into another number of
// lines. The layers then take these lines in order: some stay empty, or the last one takes all the lines that remain,
// when these start at one edge. `n` layers hold the text of `run`.
function otherLines(run, n) {
  if (run.length<=n) return run;
  const rest = run.slice(n-1), [first,next] = rest, pitch = next.y-first.y;
  if (rest.some((b,i) => Math.abs(b.x-first.x)>0.1 || Math.abs(b.y-first.y-i*pitch)>0.5 || !/^(left|start|justify)$/.test(b.align))) return;
  return [...run.slice(0,n-1),{ ...first,text:rest.map(b => b.text).join('\n'),y:first.y-(pitch-first.h)/2,w:Math.max(...rest.map(b => b.w)),h:pitch*rest.length }];
}

// Keep the source paint linked when the only differences came from saving
// the file's floating point channels, stop positions or gradient transform.
export function localFill(node,box,backgroundFills) {
  if (box.own || (!box.gradients && box.solid===undefined)) return;
  const paints = node.fills.filter(f=>f.visible);
  if (paints.some(f=>f.type==='IMAGE')) return;
  const next = backgroundFills(box);
  const near = (a,b)=>a===b || Math.abs(a-b)<=1e-5;
  const rgb = (a,b)=>['r','g','b'].every(k=>near(a[k],b[k]));
  function same(a,b) {
    if (a.type!==b.type || (a.blendMode ?? 'NORMAL')!==b.blendMode) return false;
    if (a.type==='SOLID') return rgb(a.color,b.color) && near(Math.min(a.opacity ?? 1,a.color.a ?? 1),b.opacity);
    return near(a.opacity,b.opacity) && a.gradientStops?.length===b.gradientStops.length &&
      b.gradientStops.every(({position,color},i)=>{
        const stop = a.gradientStops[i];
        return near(stop.position,position) && rgb(stop.color,color) && near(stop.color.a,color.a);
      }) && Object.keys(b.gradientTransform).every(k=>near(a.gradientTransform?.[k],b.gradientTransform[k]));
  }
  if (paints.length!==next.length || paints.some((paint,i)=>!same(paint,next[i]))) return next;
}

// Match the measured layers before changing any geometry. A missing empty
// text run takes no width. Picture characters may be separate overlays.
export function instanceBoxes(graph, instance, boxes, measure, placing = false, masters = {}) {
  const matched = new Map();
  const bound = node => node.componentPropertyReferences?.some(ref=>ref.field==='TEXT');
  const ellipsis = node => node?.type==='TEXT' && node.name==='ellipsis' && node.text==='…';
  function pair(parent, expected) {
    const children = graph.getChildren(parent.id);
    let index = 0, grounds = children.filter(n => n.name==='line ground').length;
    expected = expected.filter(b => !b.ground || grounds-->0);
    next: for (let i=0;i<children.length;i++) {
      const child = children[i];
      let box = expected[index];
      // ownLooks can put a shadow below, or one or more inset rings above,
      // a nested instance. These siblings share the instance's browser box.
      if (child.type==='FRAME' && child.name==='shadow' && !child.childIds?.length && children[i+1]?.type==='INSTANCE' && box?.of) {
        matched.set(child,{ t:'frame',x:box.x,y:box.y,w:box.w,h:box.h });
        continue;
      }
      // A line of the component that the page does not have is hidden. The ground of one that only the page has is missing.
      const ground = child.name==='line ground' && child.type==='FRAME', at = ground && expected.findIndex((b,j) => j>=index && b.ground);
      if (ground && at>=0 && expected.slice(index,at).every(b => b.picture)) {
        matched.set(child,expected[at]);
        index = at+1;
        continue;
      }
      if (ground || child.type==='TEXT' && child.visible===false && !bound(child)) {
        matched.set(child,{ x:child.x,y:child.y,w:child.width,h:child.height,hidden:true });
        continue;
      }
      const left = children.length-i;
      while (box?.picture && expected.length-index > left) box = expected[++index];
      if (child.type==='TEXT' && !child.text && (box?.t!=='text' || box.text || expected.length-index < left)) {
        matched.set(child,{x:child.x,y:child.y,w:0,h:child.height});
        continue;
      }
      // The page can hide a triangle, an inner ring or the ellipsis of a longer text.
      const decoration = child.type==='FRAME' && (child.name==='marker' && !box?.mark || child.name==='inner shadow');
      if (ellipsis(child) && !box?.ellipsis || decoration && (!box || box.t==='text' || expected.length-index < left)) {
        matched.set(child,{ x:child.x,y:child.y,w:child.width,h:child.height,hidden:true });
        continue;
      }
      // The component can hold the text of a field in a frame that cuts it.
      if (child.name==='cut' && child.type==='FRAME' && box?.cut) {
        const { cut } = box, inside = ({ cut:_,...b }) => ({ ...b,x:b.x-cut.x,y:b.y-cut.y,...(b.whole && { whole:inside(b.whole) }) });
        box = { ...cut,t:'frame',children:[inside(box)] };
      }
      // Only the drawing pass may change an instance. The read-back
      // below must still find the exact planned master in the saved file.
      if (placing && box?.of && child.type==='INSTANCE' && child.componentId!==masters[box.of] &&
          box.children?.length===1 && box.children[0].t==='svg') {
        graph.swapInstanceComponent(child.id,masters[box.of]);
      }
      if (!box || (box.of ? 'INSTANCE' : box.t==='text' ? 'TEXT' : 'FRAME')!==child.type || box.of && child.componentId!==masters[box.of]) {
        return `The layer "${child.name}" in "${parent.name}" has no matching browser box.`;
      }
      const parts = box.whole ? box.parts : 1;
      if (bound(child)) {
        index += parts-1;
        box = box.whole ?? box;
      } else if (box.text!=null && (wrappedText(child.text,box)!==box.text || parts>1)) {
        const run = expected.slice(index,index+parts);
        if (run.every((b,j)=>children[i+j]?.text===b.text && !bound(children[i+j]))) {
          run.forEach((b,j)=>matched.set(children[i+j],b));
          i += parts-1;
          index += parts;
          continue;
        }
        // A new drawing takes the lines of the page. An older one can still hold those of the component.
        const bare = t => t.replace(/\s/g,''), all = bare(run.map(b=>b.text).join('')), held = [];
        for (let seen='',n=child; seen!==all && n?.type==='TEXT' && n.text && !bound(n) && all.startsWith(seen+bare(n.text)); n=children[i+held.length]) {
          seen += bare(n.text);
          held.push(n);
          if (seen!==all) continue;
          const lines = otherLines(run,held.length);
          if (!lines || !placing && held.some((n,j)=>n.text!==lines[j]?.text)) break;
          held.forEach((n,j)=>matched.set(n,lines[j] ?? { x:n.x,y:n.y,w:n.width,h:n.height,hidden:true }));
          i += held.length-1;
          index += parts;
          continue next;
        }
        // Different line breaks can leave a stored run with a different number of
        // layers. Keep their positions only if the words still match in order.
        const wanted = run.map(b=>b.text).join(' ');
        const start = i;
        let drawn = child.text;
        while (wanted.startsWith(drawn+' ') && children[i+1]?.type==='TEXT' && !bound(children[i+1])) {
          drawn += ' '+children[++i].text;
        }
        if (drawn.replaceAll('\n',' ')!==wanted.replaceAll('\n',' ')) return `The layer "${child.name}" in "${parent.name}" does not match the browser text ${JSON.stringify(wanted)}.`;
        if (measure) {
          // Several pieces can share a line. Count their rows and any extra
          // lines OpenPencil breaks inside a piece.
          const pieces = children.slice(start,i+1);
          const rows = new Set(pieces.map(n=>n.y)).size;
          const sizes = pieces.map(measure);
          const count = key => sizes.reduce((total,m)=>total+m[key]-1,rows);
          const problem = lineProblem(box.whole ?? box,drawn,{ lines:count('lines'), pageLines:count('pageLines') });
          if (problem) return problem;
        }
        index += parts;
        continue;
      }
      // Appending the mark would move centred or right-aligned lines.
      // Leave the missing mark to the picture comparison in those cases.
      const mark = expected[index+1];
      if (box.t==='text' && mark?.ellipsis && !ellipsis(children[i+1])) {
        if (bound(child) && box.align==='left') box = { ...box,text:box.text+'…',w:Math.max(box.w,mark.x+mark.w-box.x) };
        index++;
      }
      index++;
      matched.set(child,box);
      if (box.of) {
        const rim = child.strokes?.some(s=>s.visible) ? child.strokeWeight ?? 0 : 0;
        while (children[i+1]?.type==='FRAME' && children[i+1].name==='inner shadow' && !children[i+1].childIds?.length) {
          matched.set(children[++i],{ t:'frame',x:box.x+rim,y:box.y+rim,w:box.w-2*rim,h:box.h-2*rim });
        }
      }
      if (box.t==='frame') {
        const problem = pair(child,box.children || []);
        if (problem) return problem;
      }
    }
    const missing = expected.slice(index).find(box=>!box.picture && !box.ground);
    if (missing) return `The layer "${parent.name}" is missing a captured child "${missing.text ?? missing.t}".`;
  }
  // Scaling, zoom or a border can turn the copy's background into a picture.
  // An editable gradient on the component has no frame around that picture.
  if (boxes?.length===1 && boxes[0].t==='frame' && boxes[0].picturedRoot===true && instance.fills.some(f=>f.type.startsWith('GRADIENT_'))) {
    boxes = boxes[0].children ?? [];
  }
  const problem = boxes && pair(instance,boxes);
  return { matched, problem };
}

// The same words may wrap differently in two properties. Use the breaks
// on this layer only, and never substitute other words for the assignment.
export function wrappedText(value, box) {
  if (!box?.wrapped) return value;
  // A break may replace a space or divide a long word. All other
  // characters, including spaces inside each line, must match exactly.
  let offset = 0;
  for (const [i,line] of box.wrapped.split('\n').entries()) {
    if (i && (value[offset]===' ' || value[offset]==='\n')) offset++;
    if (!value.startsWith(line,offset)) return value;
    offset += line.length;
  }
  return offset===value.length ? box.wrapped : value;
}

// Read the expanded layers, not the assignment record. A property may be
// bound below several frames, and the layer name need not match its property.
function instanceTextProblem(graph, instance, spec, matched) {
  const expected = Object.entries(spec.text || {});
  if (!expected.length) return '';
  const master = graph.getNode(instance.componentId);
  const layers = new Map();
  function collect(node) {
    if (node.type === 'TEXT') {
      for (const ref of node.componentPropertyReferences) {
        if (ref.field !== 'TEXT') continue;
        if (!layers.has(ref.propertyId)) layers.set(ref.propertyId, []);
        layers.get(ref.propertyId).push(node);
      }
    } else graph.getChildren(node.id).forEach(collect);
  }
  collect(instance);
  for (const [name,value] of expected) {
    const def = textProperty(master,name);
    const targets = def && layers.get(def.id);
    const captured = JSON.stringify(value);
    if (!targets) return `The text layer "${name}" was captured as ${captured} but is missing from the drawing.`;
    const shown = shownText(spec,name,value);
    for (const layer of targets) {
      const box = matched.get(layer);
      const wanted = box?.text ?? wrappedText(shown,box);
      if (layer.text !== wanted) {
        return `The layer "${layer.name}" (property "${name}") was captured as ${JSON.stringify(wanted)} but drawn as ${JSON.stringify(layer.text)}.`;
      }
    }
  }
  return '';
}

// Keep the alignment point fixed when either font needs a wider box.
export function fitTextBox(box, align, width, scale = 1) {
  // A label that the page shows smaller or larger also has to fit when the renderer shapes it at its original size.
  if (scale !== 1) width = Math.max(width, Math.ceil(box.w / scale) * scale);
  if (width <= box.w) return box;
  const side = align==='center' ? 0.5 : align==='end' || align==='right' ? 1 : 0;
  return { ...box, x:box.x-(width-box.w)*side, w:width };
}

export function placementProblem(graph,root,job,measure) {
  const expected = job.Kind==='component' ? 'COMPONENT' : 'FRAME';
  const spec = job.Capture.spec;
  const tree = spec.t==='frame' && !spec.image ? spec : {t:'frame',w:spec.w,h:spec.h,children:[spec]};
  const near = (x,y) => Math.abs(x-y)<=1;
  const round = n => Math.round(n*10)/10;
  const wrongRotation = (node,box) => {
    const delta = (node.rotation ?? 0) - (box.rotate ?? 0);
    return box.t==='frame' && Math.abs(delta-360*Math.round(delta/360))>0.01;
  };
  function checkedText(node,s,box,placed) {
    if (!measure || !node.text) return box;
    const metrics = measure(node);
    const problem = lineProblem(s,node.text,metrics);
    if (problem) return problem;
    if (s.trunc || node.textAutoResize==='WIDTH_AND_HEIGHT') return box;
    return fitTextBox(box,s.align,placed ? Math.max(Math.ceil(box.w),metrics.width) : metrics.width,placed?.scale);
  }
  function check(n,s,top=false,inLayout=false) {
    const name = top ? 'The component' : 'The layer "' + (s.name || s.t).slice(0,60) + '"';
    if (!n) return name + ' is missing.';
    const kind = top ? expected : ({text:'TEXT',instance:'INSTANCE'})[s.t] || 'FRAME';
    if (n.type!==kind) return name + ' is ' + n.type + ' instead of ' + kind + '.';
    const box = s.t==='text' ? checkedText(n,s,textBox(s,inLayout)) : s;
    if (typeof box==='string') return box;
    if (wrongRotation(n,s)) return name + ' has the wrong rotation.';
    if (!top && (!near(n.x,box.x)||!near(n.y,s.y))) {
      return name + ' is at ' + round(n.x) + ',' + round(n.y) + ' instead of ' + round(box.x) + ',' + round(s.y) + '.';
    }
    if (!s.foreign && !near(n.width,box.w) || !near(n.height,s.h)) {
      return name + ' is ' + round(n.width) + ' by ' + round(n.height) + ' instead of ' + round(box.w) + ' by ' + round(s.h) + '.';
    }
    const fill = s.t!=='instance' && fillProblem(n,s);
    if (fill) return name + fill;
    if (s.t==='instance') {
      if (n.componentId!==job.Masters[s.of]) return name + ' is an instance of another component.';
      const paint = paintProblem(graph,n,s);
      if (paint) return name + paint;
      if (s.scale && Math.abs((n.componentScale ?? 1)-s.scale)>0.00001) return name + ' has the wrong scale.';
      const { matched, problem } = instanceBoxes(graph,n,s.boxes,measure,false,job.Masters);
      if (problem) return problem;
      const text = instanceTextProblem(graph,n,s,matched);
      if (text) return text;
      for (const [layer,bounds] of matched) {
        const mismatch = paintProblem(graph,layer,bounds);
        if (mismatch) return 'The layer "'+layer.name+'" in "'+n.name+'"'+mismatch;
        // A bound layer may use its default without any entry in the list of overrides.
        if (bounds.text!=null && layer.text!==bounds.text) {
          return `The layer "${layer.name}" was captured as ${JSON.stringify(bounds.text)} but drawn as ${JSON.stringify(layer.text)}.`;
        }
        const b = layer.type==='TEXT' ? checkedText(layer,bounds,bounds,s) : bounds;
        if (typeof b==='string') return b;
        if (wrongRotation(layer,bounds)) return `The layer "${layer.name}" in "${n.name}" has the wrong rotation.`;
        if (bounds.hidden && layer.visible) return `The layer "${layer.name}" in "${n.name}" is hidden in the browser.`;
        if (!near(layer.x,b.x) || !near(layer.y,b.y) || !near(layer.width,b.w) || !near(layer.height,b.h)) {
          const rect = (...values) => values.map(round).join(', ');
          return `The layer "${layer.name}" in "${n.name}" has box ${rect(layer.x,layer.y,layer.width,layer.height)} instead of ${rect(b.x,b.y,b.w,b.h)}.`;
        }
      }
      return '';
    }
    let children = graph.getChildren(n.id);
    if (s.t==='svg') return !children.length ? name + ' has no drawing.' : s.edges ? borderProblem(graph,n,s).replace(/^(?=.)/,name) : '';
    if (s.unloaded) return name + ' holds a page that did not load, so its content is missing.';
    const wanted = s.children || [];
    // The capture does not name the layers that hold the shadows which only the page gives a placed component.
    let at = 0;
    children = children.filter((child,i) => {
      const own = child.name==='shadow' && wanted[at]?.look?.shadow && children[i+1]?.type==='INSTANCE' ||
        child.name==='inner shadow' && wanted[at-1]?.look?.shadow && !['shadow','inner shadow'].includes(wanted[at]?.name);
      if (!own) at++;
      return !own;
    });
    if (children.length!==wanted.length) return name + ' has ' + children.length + ' layers instead of ' + wanted.length + '.';
    const flow = exactLayout(s);
    for (const [i,child] of children.entries()) {
      const problem = check(child,wanted[i],false,flow);
      if (problem) return problem;
    }
    return '';
  }
  return check(root,tree,true);
}

export const placementMatches = (graph,root,job) => !placementProblem(graph,root,job);

// The edit guards of the other drawings that place one of these components. A component that is
// drawn again can take a layer or a property away from them, which is no edit by a person.
export function placingRoots(graph, jobs) {
  const drawn = new Set(jobs.map(j => j.Node)), roots = new Map();
  for (const node of graph.nodes.values()) {
    if (node.type!=='INSTANCE' || !drawn.has(node.componentId)) continue;
    let root = node;
    while (graph.getNode(root.parentId) && !onBoard(graph,root)) root = graph.getNode(root.parentId);
    if (!drawn.has(root.id) && !roots.has(root.id)) roots.set(root.id,snapshots(graph,root));
  }
  return roots;
}

// The archive index and the expanded graph use the same rules for dependencies.
// Resolve each master once per pass, independently of file and page load order.
// A reference back to a master still being visited cannot certify a root.
export function resolveRoots(find, read) {
  const results = new Map();
  function master(id) {
    if (!id) return null;
    const node = find(id);
    return node?.type==='COMPONENT' && resolve(node);
  }
  function resolve(root) {
    if (results.has(root.id)) return results.get(root.id);
    results.set(root.id,null);
    const result = read(root,master);
    results.set(root.id,result);
    return result;
  }
  return resolve;
}

// Check the proposed edges before rendering can replace the old tree.
// Check the definitions and the effective children. A swap can add a
// dependency that the original definition does not contain.
export function canNest(graph,root,masters) {
  const safe=resolveRoots(id=>graph.getNode(id),(component,resolve)=>{
    if (component.id===root?.id) return false;
    function visit(node) {
      if (node.type==='INSTANCE' && !resolve(node.componentId)) return false;
      return graph.getChildren(node.id).every(visit);
    }
    return visit(component);
  });
  return [...masters].every(safe);
}

function rootProofs(graph,detailed) {
  return resolveRoots(id=>graph.getNode(id),(root,master)=>{
    const full = !detailed || detailed.has(root.id);
    const hash = createHash('sha256'), masters = new Set(), seen = new Set();
    function visit(n) {
      if (!n || seen.has(n.id)) return false;
      seen.add(n.id);
      if (n.type==='INSTANCE' && !masters.has(n.componentId)) {
        const dependency = master(n.componentId);
        if (!dependency) return false;
        masters.add(n.componentId);
        hash.update(dependency.hash);
      }
      // A save compares the effective structure, geometry and appearance of
      // unrelated screens without serializing all their glyphs and paths.
      if (!full && n!==root) {
        if (n.type==='INSTANCE') hash.update(layerHash(graph,n,true,false));
        else hash.update(JSON.stringify([n.id,n.parentId,n.type,n.name,n.x,n.y,n.width,n.height,n.text,
          n.rotation,n.skew,n.flipX,n.flipY,n.visible,n.clipsContent,n.opacity,n.fills,n.strokes,n.strokeWeight,n.effects,
          n.cornerRadius,n.independentCorners,n.topLeftRadius,n.topRightRadius,n.bottomLeftRadius,n.bottomRightRadius,
          n.derivedLayout,n.boundVariables,n.source?.fig?.rawNodeFields?.prototypeInteractions,n.prototypeInteractions]));
        if (n.type==='TEXT') hash.update(JSON.stringify([n.derivedTextHeight,n.fontFamily,n.fontSize,n.fontWeight,n.italic,
          n.fontStyle,n.fontVariations,n.letterSpacing,n.lineHeight,n.textAlignHorizontal,n.textAlignVertical,n.styleRuns]));
      }
      const children = graph.getChildren(n.id);
      if (n.childIds && children.length!==n.childIds.length) return false;
      return children.every(visit);
    }
    if (!visit(root)) return null;
    hash.update(layerHash(graph,root,true,full));
    return { masters,hash:hash.digest('hex') };
  });
}

// Studio knows which roots the save edited. Give those roots and their
// declared masters the full comparison, and compare other roots cheaply.
export function checkedRoots(graph,jobs = []) {
  const detailed = new Set(jobs.flatMap(j=>[j.Node,...Object.values(j.Masters)]));
  const proof = rootProofs(graph,detailed), roots = new Map();
  for (const node of graph.nodes.values()) {
    if ((node.type!=='FRAME' && node.type!=='COMPONENT') || !onBoard(graph,node)) continue;
    const result = proof(node);
    if (result) roots.set(node.id,result.hash);
  }
  return roots;
}

// What a check relies on: the whole page, every master below it, the pages its
// links open, and the values that colours and sizes can be bound to. Unlike
// checkedRoots this must catch any change that a person or a tool can make.
export function checkProofs(graph, destinations) {
  const proof = rootProofs(graph);
  const shared = JSON.stringify([[...graph.variables ?? []],[...graph.variableCollections ?? []],graph.documentColorSpace],
    (_,value) => value instanceof Map ? [...value] : value);
  return root => {
    const roots = new Set([root.id,...destinations(root.id)]), hash = createHash('sha256').update(shared);
    // Masters join the set while it is read, so nested ones are included.
    for (const id of roots) {
      const node = graph.getNode(id), result = node && proof(node);
      if (!result) return { roots:[],proof:'' };
      hash.update(id+result.hash);
      for (const master of result.masters) roots.add(master);
    }
    return { roots:[...roots],proof:hash.digest('hex') };
  };
}

// Expanded instances include overrides for measured geometry even when
// nothing visible changed. Compare the saved effective appearance instead.
// A nested change belongs to its nearest instance. Its inherited baseline
// is the corresponding occurrence in the outer master, including that
// master's own local changes. Moving an instance on a page is immaterial.
const appearanceFields = [
  'visible','opacity','rotation','fills','strokes','effects','strokeWeight','strokeAlign',
  'cornerRadius','topLeftRadius','topRightRadius','bottomLeftRadius','bottomRightRadius',
  'borderTopWeight','borderRightWeight','borderBottomWeight','borderLeftWeight',
];
const typeFields = ['text','fontFamily','fontSize','fontWeight','italic','textDecoration','letterSpacing','lineHeight','styleRuns'];

function differentAppearance(layer,base) {
  if (Math.abs(layer.width-base.width)>0.5 || Math.abs(layer.height-base.height)>0.5) return true;
  const changed = field => !isDeepStrictEqual(layer[field],base[field]);
  return appearanceFields.some(changed) || layer.type==='TEXT' && typeFields.some(changed);
}

export function placementCounts(graph,root) {
  let linked = 0, overrides = 0;
  function visit(layer,baseline,owner) {
    if (layer.type==='INSTANCE') {
      const master = graph.getNode(layer.componentId);
      if (master?.type!=='COMPONENT') return;
      linked++;
      const nested = baseline?.type==='INSTANCE';
      const current = { changed:nested && baseline.componentId!==layer.componentId };
      compare(layer,nested ? baseline : master,current);
      if (current.changed) overrides++;
    } else compare(layer,baseline,owner);
  }
  function compare(layer,baseline,owner) {
    if (owner && !owner.changed && (!baseline || differentAppearance(layer,baseline))) owner.changed = true;
    const children = graph.getChildren(layer.id);
    const defaults = baseline && graph.getChildren(baseline.id);
    if (owner && children.length!==defaults?.length) owner.changed = true;
    children.forEach((child,i)=>visit(child,defaults?.[i],owner));
  }
  visit(root);
  return { linked, overrides };
}
