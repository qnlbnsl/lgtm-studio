import { createHash } from 'node:crypto';
import { headlessRenderer } from '@open-pencil/core/io/formats/raster';
import { installTextMeasurer, sizeAutoResizingText } from '@open-pencil/core/layout';
import { installTextInkMeasurer } from '@open-pencil/core/text';
import { ALL_TOOLS } from '@open-pencil/core/tools';
import { FigmaAPI, flushPendingLayout } from '@open-pencil/core/figma-api';
import { BUILTIN_IO_FORMATS, IORegistry } from '@open-pencil/core/io';
import { readFigFile } from '@open-pencil/core/io/formats/fig';
import { parseColor } from '@open-pencil/scene-graph/color';
import { ellipticalGradientTransform, linearGradientTransformFromAxes } from '@open-pencil/scene-graph/gradient';
import { SceneGraph, setPrototypeLink, removePrototypeLinks, listPrototypeLinks } from '@open-pencil/scene-graph';
import { parseCSSShadows } from '@open-pencil/scene-graph/css';
import { rescaleNodeTree } from '@open-pencil/scene-graph/scaling';
import { setLayerOverride, parseInstanceLayerId, parseOverridePathKey } from '@open-pencil/scene-graph/instances';
import { checkedRoots, checkProofs, backdropProblem, fitTextBox, flowSource, importedRoot, redrawSnapshot, instanceBoxes, instances, markForeignText, pictureNote, placementProblem, ownLooks, placingRoots, renderSpec, replaceTree, snapshot, snapshots, TreeProblem, wrappedText } from './ui-spec.mjs';
import { LayoutProblem, importKey, importName, matchesImport, onBoard, placeImport } from './ui-layout.mjs';
import { renderLayer } from './ui-render.mjs';
import { prepareTextMetrics } from './ui-fonts.mjs';
import { maxImport } from './adapter.mjs';

const input = await Bun.file('arguments.json').json();
const file = 'document.fig';
const load = () => readFigFile(Bun.file(file),{ populate:'all' });
async function save(graph) {
  const { data } = await new IORegistry(BUILTIN_IO_FORMATS).writeDocument('fig',graph,{renderThumbnail:false});
  await Bun.write(file,data);
}
const render = ALL_TOOLS.find(tool=>tool.name==='render');

// The colour of a shape can be the number of a gradient, which the tool's own reader of icons does not know.
function withGradient(paint,paints,{x,y,width,height}) {
  const { r,g,b } = paint.color, found = paints[(Math.round(r*255)<<16 | Math.round(g*255)<<8 | Math.round(b*255)) - 1];
  if (!found) return paint;
  if (found.color) { const c = parseColor(found.color); return { ...paint,color:{...c,a:1},opacity:c.a }; }
  return gradientPaint(paint,found,{x,y,width,height});
}

function gradientPaint(paint,found,{x=0,y=0,width,height}) {
  const [start,end,side] = found.points.map(([u,v]) => ({ x:(u-x)/width,y:(v-y)/height }));
  const gradientStops = found.stops.map(({at,color,opacity}) => { const c = parseColor(color); return { position:at,color:{...c,a:c.a*opacity} }; });
  return { ...paint,opacity:found.opacity,color:gradientStops[0].color,gradientStops,
    type:found.linear ? 'GRADIENT_LINEAR' : 'GRADIENT_RADIAL',
    gradientTransform:found.linear ? linearGradientTransformFromAxes(start,end,{ x:side.x-start.x,y:side.y-start.y }) : ellipticalGradientTransform(start,end,side) };
}

// A diagonal or a circle has different axes when a copy changes aspect ratio.
// A translucent gradient also shows the copy's own background colour.
function backgroundFills(box) {
  const paint = {visible:true,blendMode:'NORMAL'};
  const fills = box.gradients.map(g=>gradientPaint(paint,g,{width:box.w,height:box.h}));
  if (box.bg) {
    const c = parseColor(box.bg);
    fills.unshift({...paint,type:'SOLID',color:{...c,a:1},opacity:c.a});
  }
  return fills;
}

async function prepareCheck(graph,job) {
  const root = importedRoot(graph,job);
  if (!root || Object.values(job.Masters).some(id=>graph.getNode(id)?.type!=='COMPONENT')) {
    return { missing:true, placement:false, interaction:false, renders:[] };
  }
  const error = backdropProblem(job);
  if (error) return { error };
  const measure = await prepareTextMetrics(graph,[root.id],await headlessRenderer());
  const problem = placementProblem(graph,root,job,measure);
  const ignored = {...job.Deferred,...job.Retired};
  const links = listPrototypeLinks(graph,root.id).filter(l => l.trigger==='ON_CLICK' && l.navigation==='NAVIGATE' &&
    !(Object.hasOwn(ignored,l.nodeId) && (!l.destinationId || ignored[l.nodeId]===l.destinationId)));
  const interaction = matchesImport(root,job.Key) &&
    links.length === Object.keys(job.Links).length && links.every(l => !!l.destinationId && job.Links[l.nodeId]===l.destinationId);
  const copy = job.Kind==='component' && root.type === 'COMPONENT' && graph.createInstance(root.id,root.parentId);

  // Prepare every placement and fresh instance before rendering snaps
  // coordinates in the disposable graph.
  return async () => {
    const renders = [];
    for (const id of [root.id,...(copy ? [copy.id] : [])]) renders.push(await renderLayer(graph,graph.getNode(id),job.Capture.spec.picture));
    const pictures = pictureNote(job);
    return { placement:!problem,...(problem && { problem }),...(pictures && { pictures }),interaction,renders };
  };
}

const provePages = graph => checkProofs(graph,id=>listPrototypeLinks(graph,id).map(l=>l.destinationId).filter(Boolean));
const pixels = data => Uint8Array.from(atob(data),c=>c.charCodeAt(0));

// The picture of a layer has the size that the layer has in the component. A placed one of another size shows only its
// middle, without an arrow at the end. So it gets the picture of the page's own box.
function ownPicture(graph, figma, node, own) {
  const at = own ? node.fills.findIndex(f=>f.visible && f.type==='IMAGE') : -1, drawn = at>=0 && graph.images.get(node.fills[at].imageHash);
  if (!drawn) return {};
  const data = pixels(own), size = png => { const v = new DataView(png.buffer,png.byteOffset); return v.getUint32(16)+'x'+v.getUint32(20); };
  if (size(data)===size(drawn)) return {};
  const imageHash = figma.createImage(data).hash;
  return { fills:node.fills.map((f,i)=>i===at ? {...f,imageHash} : f) };
}

// Apply the measured bounds after automatic layout. The file stores the
// positions as instance geometry and the sizes as explicit overrides.
function placeBoxes(graph, figma, instance, boxes, measure) {
  const { matched, problem } = instanceBoxes(graph,instance,boxes,undefined,true);
  if (problem) return; // The placement check reports the incompatible layer.
  const assignments = {...instance.componentPropertyAssignments};
  for (const [node,box] of matched) {
    let x = box.x;
    if (box.hidden) {
      graph.updateNode(node.id,{ visible:false });
      setLayerOverride(graph,node,'visible',false);
      continue;
    }
    const fields = { width:box.w, height:box.h, ...ownPicture(graph,figma,node,box.own) };
    if (box.t==='frame' && (box.rotate || node.rotation)) fields.rotation = box.rotate ?? 0;
    if (box.gradients) fields.fills = backgroundFills(box);
    if (graph.getNode(node.parentId).layoutMode!=='NONE') fields.layoutPositioning = 'ABSOLUTE';
    if (node.layoutMode!=='NONE') fields.primaryAxisSizing = fields.counterAxisSizing = 'FIXED';
    if (box.ground) {
      // The first and the last line have other corners and borders than those between them.
      const { radius:[tl,tr,br,bl],w } = box.ground;
      Object.assign(fields,{ independentCorners:true,topLeftRadius:tl,topRightRadius:tr,bottomRightRadius:br,bottomLeftRadius:bl });
      if (w) Object.assign(fields,{ independentStrokeWeights:true,borderTopWeight:w.t,borderRightWeight:w.r,borderBottomWeight:w.b,borderLeftWeight:w.l });
    }
    if (node.type==='TEXT') {
      const right = box.align==='end' || box.align==='right';
      fields.textAutoResize = 'NONE';
      fields.textAlignHorizontal = box.align==='center' ? 'CENTER' : right ? 'RIGHT' : 'LEFT';
      // A listed property can be stale. The matched box holds the words the browser painted.
      const text = box.text ?? wrappedText(node.text,box);
      if (text!==node.text) {
        fields.text = text;
        for (const ref of node.componentPropertyReferences) {
          if (ref.field==='TEXT' && Object.hasOwn(assignments,ref.propertyId)) assignments[ref.propertyId] = text;
        }
      }
      // A page can give the lines of a text another height, and the letters stand in its middle.
      const line = node.lineHeight?.value ?? node.lineHeight, high = box.h/(box.wrapped ?? box.text ?? text).split('\n').length;
      if (line>0 && Math.abs(high-line)>0.1) fields.lineHeight = typeof node.lineHeight==='number' ? high : { ...node.lineHeight,value:high };
      fields.textTruncation = box.trunc ? 'ENDING' : 'DISABLED';
      fields.maxLines = box.trunc ? 1 : null;
      if (box.trunc) fields.width = Math.ceil(box.w);
      if (!box.trunc && text) {
        const { width } = measure({ ...node, ...fields });
        const fit = fitTextBox(box,box.align,Math.max(Math.ceil(box.w),width),instance.componentScale);
        x = fit.x;
        fields.width = fit.w;
      }
    }
    graph.updateNode(node.id,{x,y:box.y,...fields});
    for (const [field,value] of Object.entries(fields)) {
      setLayerOverride(graph,node,field,value);
    }
  }
  graph.updateNode(instance.id,{instanceOverrides:instance.instanceOverrides,componentPropertyAssignments:assignments});
}

// Only the page's own layers can be named. An instance and all its
// expanded children belong to the placement, even when a name is unique.
function pageLayers(graph,root) {
  const names = new Map();
  function visit(parent) {
    for (const child of graph.getChildren(parent.id)) {
      if (child.type==='INSTANCE') continue;
      if (!names.has(child.name)) names.set(child.name,[]);
      names.get(child.name).push(child.id);
      visit(child);
    }
  }
  visit(root);
  return names;
}

// Numbered layers and repeated placements can keep the same ID while
// their row changes. Use the same evidence for replacement and redraw.
function linkContexts(graph,root,layers,linked,patch) {
  const result = new Map(), placements = new Map();
  if (!Object.keys(linked).length) return result;
  for (const {node_id:id} of instances(graph,root,{})) {
    const key = graph.getNode(id).componentId;
    if (!placements.has(key)) placements.set(key,[]);
    placements.get(key).push(id);
  }
  // Hash each subtree once. Even a long flat list of identical linked
  // buttons can share a single enclosing context.
  const cache = new Map(), labels = new Map();
  function text(n) {
    if (!labels.has(n.id)) labels.set(n.id,n.type==='TEXT' ? [patch?.Layer===n.id ? patch.Text : n.text] :
      graph.getChildren(n.id).flatMap(text));
    return labels.get(n.id);
  }
  function label(n) {
    if (!cache.has(n.id)) cache.set(n.id,createHash('sha256').update(JSON.stringify(text(n))).digest('hex'));
    return cache.get(n.id);
  }
  for (const ids of [...layers.values(),...placements.values()]) {
    if (ids.length<2 || !ids.some(id=>Object.hasOwn(linked,id))) continue;
    const groups = new Map();
    for (const [index,id] of ids.entries()) {
      const own=label(graph.getNode(id));
      if (!groups.has(own)) groups.set(own,[]);
      groups.get(own).push({index,id});
    }
    for (const [own,peers] of groups) {
      if (!peers.some(({id})=>Object.hasOwn(linked,id))) continue;
      // A button and its own text may have the same name and label.
      // Keep their separate drawing indices, but count one control.
      const controls=new Set(peers.map(p=>p.id));
      for (const peer of peers) {
        let control=graph.getNode(peer.id);
        for (let parent=control.parentId; parent!==root.id; parent=graph.getNode(parent).parentId) {
          if (controls.has(parent)) control=graph.getNode(parent);
        }
        peer.control=control;
      }
      const outer=peers.filter(p=>p.id===p.control.id);
      const counts = new Map(), rows = new Map(), flat = new Map();
      if (outer.length>1) {
        for (const {control} of outer) {
          for (let n=control; n.id!==root.id; n=graph.getNode(n.parentId)) {
            counts.set(n.id,(counts.get(n.id) || 0)+1);
          }
        }
        for (const peer of peers) {
          let row=peer.control;
          while (counts.get(row.parentId)===1) row=graph.getNode(row.parentId);
          peer.row=row;
          if (peer.id===peer.control.id) {
            const key=label(row);
            rows.set(key,(rows.get(key) || 0)+1);
          }
        }
      }
      for (const {id,index,row,control} of peers) {
        if (!Object.hasOwn(linked,id)) continue;
        let scope=own;
        if (row) {
          // Identical action groups may sit in a separate column from
          // their row titles. Only the enclosing screen is safe then.
          if (rows.get(label(row))>1) scope=label(root);
          else {
            // Interleaved titles also belong to the list. A heading or
            // footer outside the row range does not identify a row.
            const path=[];
            if (control.type==='FRAME') {
              for (let n=control; n.id!==row.id; n=graph.getNode(n.parentId)) {
                path.unshift(graph.getNode(n.parentId).childIds.indexOf(n.id));
              }
            }
            const key=JSON.stringify([row.parentId,row.type,row.name,path]);
            if (!flat.has(key)) {
              const siblings=graph.getChildren(row.parentId);
              const matches=n=>counts.has(n.id);
              const between=siblings.slice(siblings.findIndex(matches)+1,siblings.findLastIndex(matches));
              // A different action may have a different name. Require
              // its frame at the same child path in the same kind of row.
              const complete=n=>{
                if (!path.length || n.type!==row.type || n.name!==row.name) return false;
                for (const i of path) {
                  n=graph.getNode(n.childIds[i]);
                  if (!n) return false;
                }
                return n.type===control.type && text(n).length>0;
              };
              flat.set(key,between.some(n=>!matches(n) && !complete(n) && text(n).length));
            }
            scope=label(flat.get(key) ? graph.getNode(row.parentId) : row);
          }
        }
        result.set(id,JSON.stringify([ids.length,index,own,peers.length,outer.length,scope]));
      }
    }
  }
  return result;
}

function flowEdits(graph,root,job) {
  const layers = pageLayers(graph,root);
  const seen = new Set();
  return job.Flow.links.map(flow => {
    let source = flow.instance_id;
    if (flow.layer_name) {
      const ids = layers.get(flow.layer_name) || [];
      const number = flow.layer_number || (ids.length===1 ? 1 : 0);
      source = ids[number-1];
      if (!source || ids.length!==job.LayerCounts?.[flow.layer_name]) {
        throw new TreeProblem('Use an exact layer_name and its layer_number in drawing order. The drawing and capture must agree.');
      }
    } else if (!flowSource(graph,root,{Masters:job.Masters,Flow:flow})) {
      throw new TreeProblem('Name a placed instance_id on this screen.');
    }
    if (seen.has(source)) throw new TreeProblem('Name each click source only once.');
    seen.add(source);
    // NAVIGATE requires a top-level frame. Refuse it before changing any links.
    const destination = job.Targets?.[flow.destination_key], target = graph.getNode(destination);
    if (!flow.remove && (target?.type!=='FRAME' || !onBoard(graph,target))) {
      throw new TreeProblem('Name a destination_key for a captured screen in this drawing.');
    }
    return {source,destination,remove:flow.remove};
  });
}

// The server compared two captures. The file still has to agree with
// the earlier capture, including the exact layer that owned the text.
async function redraw(graph,root,job,begin) {
  const patch = job.Redraw;
  if (!patch || job.Kind!=='screen' || root?.id!==job.Node || !root || !matchesImport(root,job.Key) ||
      root.name!==importName(job) || snapshot(graph,root)!==job.Snapshot) return;
  if (!patch.Layer) return { id:root.id,reused:true };
  const n = graph.getNode(patch.Layer);
  if (n?.type!=='TEXT' || n.text!==patch.Before || n.styleRuns.length || n.componentPropertyReferences.length ||
      n.textAutoResize!=='WIDTH_AND_HEIGHT' || n.textAlignHorizontal!=='LEFT' ||
      graph.getNode(n.parentId).layoutMode!=='NONE' && n.layoutPositioning!=='ABSOLUTE') return;
  const layers = pageLayers(graph,root);
  if (!layers.get(n.name)?.includes(n.id) || n.name!==patch.Name && layers.has(patch.Name)) return;
  // A new row label can change what the second Open button means.
  // Let the ordinary redraw report a lost link before editing the file.
  const linked = {...job.Deferred,...job.Links};
  const previous = linkContexts(graph,root,layers,linked);
  if (previous.size) {
    const changed = linkContexts(graph,root,layers,linked,patch);
    for (const [id,context] of previous) if (changed.get(id)!==context) return;
  }
  const measure = await prepareTextMetrics(graph,[n.id],await headlessRenderer());
  const width = Math.ceil(patch.Width);
  const fields = { name:patch.Name, text:patch.Text, width };
  const metrics = measure({ ...n,...fields });
  if (metrics.lines!==1 || metrics.pageLines!==1 || Math.max(width,metrics.width)>patch.Room) return;
  begin();
  graph.updateNode(n.id,fields);
  return { id:root.id,redrawn:true,expected:redrawSnapshot(graph,root,n.id) };
}

async function edit(graph,job,begin) {
  const root = importedRoot(graph,job);
  const recreated = Boolean(job.Node && root?.id !== job.Node);
  if (recreated && job.Action !== 'capture') return { error:'Recapture the missing screen before editing its links.' };
  const masters = new Map(Object.entries(job.Masters).map(([key,id]) => {
    const master = graph.getNode(id);
    if (master?.type !== 'COMPONENT') throw Error('Missing master.');
    return [key,master];
  }));
  if (root && (job.Node || job.PendingSnapshot) && !snapshots(graph,root).some(s => s===job.Snapshot || s===job.PendingSnapshot)) {
    if (job.Action === 'flow') return {error:'The source screen changed in OpenPencil.'};
    return { id:root.id,preserved:true,recreated };
  }
  let id = root?.id;
  const missingDestinations = [];
  if (job.Action === 'flow') {
    // All calls on this screen must validate against the same original snapshot.
    return { id,clicks:flowEdits(graph,root,job) };
  } else {
    // Check the original document before rendering can reuse a deleted ID.
    const retained = {...job.Deferred,...job.Links};
    for (const [source,destination] of Object.entries(job.Deferred ?? {})) {
      if (!graph.getNode(destination)) {
        missingDestinations.push(source);
        delete retained[source];
      }
    }
    if (!missingDestinations.length && !job.Retired) {
      const change = await redraw(graph,root,job,begin);
      if (change) return change;
    }
    job.Capture.spec = ownLooks(graph,job.Capture.spec,masters,parseCSSShadows);
    const { jsx,images,gradients,measurements,root:tree } = renderSpec(job,masters);
    const before = new Set(graph.getPages(true).flatMap(page=>page.childIds));
    const figma = new FigmaAPI(graph);
    // Measure only newly authored text with the captured fonts. Existing
    // layers must keep the geometry stored by the person who edited them.
    const renderer = await headlessRenderer();
    renderer.nodePaths.clear();
    renderer.invalidateAllPictures();
    figma.setRenderer(renderer);
    installTextMeasurer((node,width)=>renderer.measureTextNode(node,width));
    installTextInkMeasurer(node=>renderer.measureTextInk(node));
    await render.loadFonts(figma,{jsx});
    begin();
    const result = await render.execute(figma,{jsx});
    if (result?.error) throw Error('Unable to render the captured tree.');
    // The tool returns the root it created. Search only that subtree,
    // even when a person's layer elsewhere has the same image marker.
    const fresh = graph.getNode(result.id);
    if (!fresh || before.has(fresh.id) || graph.getNode(fresh.parentId)?.type!=='CANVAS' ||
        fresh.name!==importName(job)) throw Error('Missing new frame.');
    const labels = [], copies = [], markers = new Map(), capturedWidths = new Map();
    function collect(n,placed,s) {
      // A component inside a placed one has no measurements of its own.
      if (n.type==='INSTANCE' && !placed) copies.push(n);
      if (n.type==='TEXT') {
        labels.push(n.id);
        if (s?.t==='text' && (s.scale || s.ls)) capturedWidths.set(n.id,s.w);
      }
      if (s?.gradients && s.t!=='svg') graph.updateNode(n.id,{fills:backgroundFills(s)});
      if (images.length || gradients.length) markers.set(n.name,n.id);
      for (const [i,child] of graph.getChildren(n.id).entries()) collect(child,placed || n.type==='INSTANCE',s?.children?.[i]);
    }
    collect(fresh,false,tree);
    for (const item of images) {
      const layer = figma.getNodeById(markers.get(item.marker));
      if (!layer) throw Error('Missing image.');
      const image = figma.createImage(pixels(item.data));
      layer.fills = [{type:'IMAGE',scaleMode:'FILL',imageHash:image.hash}];
      layer.name = item.name;
      if (item.clear) layer.effects = layer.effects.map(e=>e.type==='DROP_SHADOW' ? {...e,showShadowBehindNode:false} : e);
    }
    for (const { marker,name,paints } of gradients) {
      const icon = graph.getNode(markers.get(marker));
      if (!icon) throw Error('Missing icon.');
      graph.updateNode(icon.id,{name});
      const shapes = n => n.type==='VECTOR' ? [n] : graph.getChildren(n.id).flatMap(shapes);
      for (const n of shapes(icon)) graph.updateNode(n.id,{ fills:n.fills.map(p=>withGradient(p,paints,n)),strokes:n.strokes.map(p=>withGradient(p,paints,n)) });
    }
    const measure = await prepareTextMetrics(graph,labels,renderer);
    for (const label of labels) {
      const node = graph.getNode(label);
      if (node.text && node.textAutoResize==='HEIGHT' && node.textTruncation!=='ENDING') {
        const fit = fitTextBox({x:node.x,w:node.width},node.textAlignHorizontal.toLowerCase(),measure(node).width);
        if (fit.w>node.width) graph.updateNode(label,{x:fit.x,width:fit.w});
      }
      sizeAutoResizingText(graph,label);
      // The browser measures before scaling and keeps the trailing letter spacing.
      // Preserve its measured width without taking auto-resize away from titles.
      if (node.textAutoResize==='WIDTH_AND_HEIGHT' && graph.getNode(node.parentId).layoutMode==='NONE') {
        const width = capturedWidths.get(label) ?? (node.text.includes('\n') ? measure(node).pageWidth : null);
        if (width!=null) graph.updateNode(label,{width});
      }
    }
    flushPendingLayout(graph);
    for (const [i,{ boxes,bare,inner,scale }] of measurements.entries()) {
      const copy = copies[i];
      if (inner) graph.updateNode(copy.id,{ effects:inner });
      else if (bare) graph.updateNode(copy.id,{ effects:copy.effects.map(e => ({ ...e,visible:false })) });
      if (scale && scale!==1) {
        // The outer box already has the page size. Scale the contents before placing them.
        const { width,height } = copy;
        rescaleNodeTree(graph,copy.id,scale);
        graph.updateNode(copy.id,{width,height});
      }
      if (boxes) placeBoxes(graph,figma,copy,boxes,measure);
      // OpenPencil spreads an inner shadow only on a filled box that clips. Keep overflow
      // visible unless the box holds only plain labels clear of all four corners.
      if (inner?.some(e=>e.spread) && !copy.clipsContent && copy.fills.some(f=>f.visible)) {
        const inset = copy.independentCorners ? Math.max(copy.topLeftRadius,copy.topRightRadius,copy.bottomLeftRadius,copy.bottomRightRadius) : copy.cornerRadius;
        if (graph.getChildren(copy.id).every(n => n.type==='TEXT' && !n.rotation && !n.effects.length && !n.strokes.length &&
            Math.min(n.x,n.y,copy.width-n.x-n.width,copy.height-n.y-n.height)>=inset)) graph.updateNode(copy.id,{clipsContent:true});
      }
    }
    const old = graph.getNode(id);
    const placed = importKey(old) && matchesImport(old,job.Key);
    const previous = placed && {x:old.x,y:old.y,width:old.width,height:old.height};
    if (old) {
      graph.updateNode(fresh.id,{x:old.x,y:old.y});
      const onPage = new Set(instances(graph,old,job.Masters).map(p=>p.node_id));
      const linked = [];
      let contexts;
      if (Object.keys(retained).length || job.Retired || missingDestinations.length) {
        const layers = pageLayers(graph,old);
        contexts = linkContexts(graph,old,layers,retained);
        for (const [name,ids] of layers) {
          ids.forEach((node,index) => {
            onPage.add(node);
            if (Object.hasOwn(retained,node)) {
              const context = contexts.get(node);
              linked.push({name,node,index,count:ids.length,context});
              delete retained[node];
            }
          });
        }
      }
      for (const id of [...Object.keys(job.Retired ?? {}),...missingDestinations]) {
        if (onPage.has(id)) removePrototypeLinks(graph,id,{trigger:'ON_CLICK'});
      }
      replaceTree(graph,old,fresh,retained,{ parseInstanceLayerId, parseOverridePathKey });
      // replaceTree may reuse an ID for a renamed sibling. Never silently
      // transfer its click. Refuse the save while the old link can be removed.
      if (linked.length || Object.keys(retained).length) {
        const current = pageLayers(graph,old);
        const updated = linkContexts(graph,old,current,{...job.Deferred,...job.Links});
        const lost = linked.filter(({name,node,index,count,context}) => {
          const ids = current.get(name);
          return ids?.length!==count || ids[index]!==node ||
            updated.get(node)!==context;
        }).map(({name,index,count}) => count===1 ? name : name+' #'+(index+1));
        for (const id of Object.keys(retained)) {
          if (contexts.get(id)!==updated.get(id)) lost.push(id);
        }
        if (lost.length) {
          let message = 'Remove the links with add_ui_flow before redrawing. These layers changed or disappeared: ';
          for (const [i,name] of lost.entries()) {
            const next = message+(i ? ', ' : '')+name;
            if (Buffer.byteLength(next)>380) {
              message += (i ? ' and ' : '')+(lost.length-i)+' more';
              break;
            }
            message = next;
          }
          throw new TreeProblem(message+'.');
        }
      }
    }
    else id = fresh.id;
    try { placeImport(graph,graph.getNode(id),job,{retained:placed,previous}); }
    catch (error) {
      if (error instanceof LayoutProblem) throw new TreeProblem(error.message);
      throw error;
    }
  }
  return { id,recreated,missingDestinations };
}

// A later call may replace or remove an earlier click. Apply every accepted
// call in order, then verify the last change to each source after reopening.
function applyFlows(graph,edits) {
  const last = new Map();
  for (const edit of edits) {
    for (const click of edit.clicks ?? []) {
      const {source,destination,remove} = click;
      if (remove) removePrototypeLinks(graph,source,{trigger:'ON_CLICK'});
      else setPrototypeLink(graph,source,{ destinationId:destination,trigger:'ON_CLICK',navigation:'NAVIGATE' });
      last.set(source,click);
    }
  }
  return last;
}

function describe(graph,job,{id,clicks,expected,...changes},last) {
  if (changes.error) return changes;
  const info = node => ({ node:node.id, snapshot:snapshot(graph,node), instances:instances(graph,node,job.Masters) });
  const saved = graph.getNode(id);
  if (!saved) throw Error('The saved layer changed identity.');
  if (clicks) {
    const links = listPrototypeLinks(graph,id).filter(l=>l.trigger==='ON_CLICK');
    for (const [i,{source,destination,remove}] of flowEdits(graph,saved,job).entries()) {
      if (source!==clicks[i].source) throw Error('The saved layer changed identity.');
      if (last.get(source)!==clicks[i]) continue;
      const matches = links.filter(l=>l.nodeId===source);
      if (remove ? matches.length : matches.length!==1 || matches[0].destinationId!==destination) {
        throw Error('The prototype change was not saved.');
      }
    }
  }
  if (job.Kind==='screen') {
    changes.layers = Object.fromEntries(pageLayers(graph,saved));
  }
  const result = info(saved);
  // A writer that also changed another layer needs the ordinary check.
  if (changes.redrawn && redrawSnapshot(graph,saved,job.Redraw.Layer)!==expected) changes.redrawn = false;
  return { ...result,...changes };
}

async function main() {
  const start = performance.now();
  if (input.Action==='prove') {
    const graph = await load(), prove = provePages(graph);
    const same = Object.entries(input.Proofs).flatMap(([id,saw]) => {
      const root = graph.getNode(id), now = root && prove(root);
      return now?.proof && now.proof===saw ? now.roots : [];
    });
    return { unchanged:[...new Set(same)] };
  }
  const flow = input.Action==='flow';
  let jobs = flow ? input.Jobs : input.Jobs ?? [input];
  if (!jobs.length || jobs.length>(input.Action==='check'?64:32) || jobs.some(j=>j.Action!==input.Action)) throw Error('Incompatible drawing jobs.');
  if (!flow) {
    const fonts = jobs[0].Capture.fonts;
    for (const job of jobs.slice(1)) {
      if (job.Capture.fonts && JSON.stringify(job.Capture.fonts)!==JSON.stringify(fonts)) throw Error('Incompatible fonts.');
      job.Capture.fonts = fonts;
    }
  }
  let graph = await Bun.file(file).exists() ? await load() : new SceneGraph();
  const result = {};
  if (input.Action!=='check') {
    const prior = checkedRoots(graph,jobs), guards = placingRoots(graph,jobs);
    const planned = jobs;
    const edits = [];
    // Reserve the writer and reopen time before the five-minute limit.
    const editUntil = performance.now()+60_000;
    for (const job of jobs) {
      if (!flow && edits.length && performance.now()>editUntil) break;
      let writing = false;
      try {
        if (!flow) markForeignText(job);
        const change = await edit(graph,job,()=>{ writing=true; });
        if (!flow && change.error) { result.nextError=change.error; break; }
        edits.push(change);
      } catch (error) {
        // Never save a partial mutation. The server can retry the exact
        // clean prefix in one turn instead of searching by bisection.
        if (writing && edits.length) return {preserved:true,retryPrefix:edits.length};
        const problem=error instanceof TreeProblem ? error.message.slice(0,400) : 'The captured interface tree could not be drawn.';
        if (flow) { edits.push({error:problem}); continue; }
        result.nextError=problem;
        break;
      }
    }
    if (!input.Jobs && result.nextError) return {error:result.nextError};
    jobs = jobs.slice(0,edits.length);
    const last = flow && applyFlows(graph,edits);
    if (edits.every(e=>e.preserved || e.reused || e.error)) result.preserved=true;
    else {
      await save(graph);
      graph = null; // Release the working graph before materializing the proof.
      graph = await load();
      await Bun.write('edited.fig',Bun.file(file));
      const current = checkedRoots(graph,planned);
      result.unchanged = [...prior.keys()].filter(key=>prior.get(key)===current.get(key));
      const moved = [...guards].flatMap(([id,before]) => {
        const root = graph.getNode(id), after = root && snapshot(graph,root);
        return after && before.some(b => b!==after) ? [[id,[...before,after]]] : [];
      });
      if (moved.length) result.moved = Object.fromEntries(moved);
    }
    result.drawings = edits.map((edit,i)=>describe(graph,jobs[i],edit,last));
    if (flow) return result;
    for (const [i,d] of result.drawings.entries()) {
      if (d.error) return d;
      jobs[i].Node=d.node;
    }
    if (!input.Jobs) return {...result.drawings[0],unchanged:result.unchanged,moved:result.moved};
  }
  if (input.Action==='check' || input.Check) {
    const checks = [], prove = provePages(graph);
    // Measuring and rendering change the graph, so record every state first.
    const proofs = jobs.map(job => { try { return prove(importedRoot(graph,job)).proof; } catch { return ''; } });
    for (const job of jobs) {
      try {
        if (input.Action==='check') markForeignText(job);
        checks.push(await prepareCheck(graph,{...job,Action:'check'}));
      } catch { checks.push({error:'The saved layer could not be inspected.'}); }
    }
    let bytes = Buffer.byteLength(JSON.stringify(result))+32;
    result.checks = [];
    for (const [i,check] of checks.entries()) {
      // Captures beyond the checked prefix have durable receipts. Only
      // their checks need a later turn if time or response space runs out.
      if (result.checks.length && performance.now()-start>220_000) break;
      let answer;
      try { answer = typeof check==='function' ? await check() : check; }
      catch { answer = {error:'The saved layer could not be rendered.'}; }
      answer.proof = proofs[i];
      bytes += Buffer.byteLength(JSON.stringify(answer))+1;
      if (input.Jobs && bytes>maxImport && result.checks.length) break;
      result.checks.push(answer);
    }
    if (!input.Jobs) return result.checks[0];
  }
  return result;
}

console.log(JSON.stringify(await main()));
