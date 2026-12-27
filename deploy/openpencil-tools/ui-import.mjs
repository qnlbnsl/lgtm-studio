import { headlessRenderer } from '@open-pencil/core/io/formats/raster';
import { installTextMeasurer, sizeAutoResizingText } from '@open-pencil/core/layout';
import { installTextInkMeasurer, prepareGraphFonts } from '@open-pencil/core/text';
import { ALL_TOOLS } from '@open-pencil/core/tools';
import { FigmaAPI, flushPendingLayout } from '@open-pencil/core/figma-api';
import { BUILTIN_IO_FORMATS, IORegistry } from '@open-pencil/core/io';
import { readFigFile } from '@open-pencil/core/io/formats/fig';
import { SceneGraph, setPrototypeLink, removePrototypeLinks, listPrototypeLinks } from '@open-pencil/scene-graph';
import { checkedRoots, backdropProblem, flowSource, importedRoot, instances, markForeignText, pictureNote, placementProblem, renderSpec, replaceTree, snapshot } from './ui-spec.mjs';
import { renderLayer } from './ui-render.mjs';
import './ui-fonts.mjs';

const input = await Bun.file('arguments.json').json();
const file = 'document.fig';
const load = () => readFigFile(Bun.file(file),{ populate:'all' });
async function save(graph) {
  const { data } = await new IORegistry(BUILTIN_IO_FORMATS).writeDocument('fig',graph,{renderThumbnail:false});
  await Bun.write(file,data);
  return load();
}
const render = ALL_TOOLS.find(tool=>tool.name==='render');

function prepareCheck(graph,job) {
  const root = importedRoot(graph,job);
  if (!root || Object.values(job.Masters).some(id=>graph.getNode(id)?.type!=='COMPONENT')) {
    return { missing:true, placement:false, interaction:false, renders:[] };
  }
  const error = backdropProblem(job);
  if (error) return { error };
  const problem = placementProblem(graph,root,job);
  const ignored = {...job.Deferred,...job.Retired};
  const links = listPrototypeLinks(graph,root.id).filter(l => l.trigger==='ON_CLICK' && l.navigation==='NAVIGATE' &&
    !(Object.hasOwn(ignored,l.nodeId) && (!l.destinationId || ignored[l.nodeId]===l.destinationId)));
  const interaction = root.name === job.Name + ' [' + job.Key.slice(0,12) + ']' &&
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

async function edit(graph,job) {
  const root = importedRoot(graph,job);
  const recreated = Boolean(job.Node && root?.id !== job.Node);
  if (recreated && job.Action !== 'capture') return { error:'Recapture the missing screen before editing its links.' };
  const masters = new Map(Object.entries(job.Masters).map(([key,id]) => {
    const master = graph.getNode(id);
    if (master?.type !== 'COMPONENT') throw Error('Missing master.');
    return [key,master.name];
  }));
  const current = root && snapshot(graph,root);
  if (root && (job.Node || job.PendingSnapshot) && current !== job.Snapshot && current !== job.PendingSnapshot) {
    if (job.Action === 'flow') return {error:'The source screen changed in OpenPencil.'};
    return { id:root.id,preserved:true,recreated };
  }
  let id = root?.id;
  const missingDestinations = [];
  if (job.Action === 'flow') {
    const source = job.Flow.instance_id;
    if (!flowSource(graph,root,job)) return {error:'The instance is outside this screen.'};
    if (job.Flow.remove) removePrototypeLinks(graph,source,{trigger:'ON_CLICK'});
    else setPrototypeLink(graph,source,{ destinationId:job.Links[source],trigger:'ON_CLICK',navigation:'NAVIGATE' });
  } else {
    // Check the original document before rendering can reuse a deleted ID.
    const retained = {...job.Deferred,...job.Links};
    for (const [source,destination] of Object.entries(job.Deferred ?? {})) {
      if (!graph.getNode(destination)) {
        missingDestinations.push(source);
        delete retained[source];
      }
    }
    const { jsx,images } = renderSpec(job,masters);
    const before = new Set(graph.nodes.keys());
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
    const result = await render.execute(figma,{jsx});
    if (result?.error) throw Error('Unable to render the captured tree.');
    for (const item of images) {
      const layer = figma.currentPage.findOne(n=>n.name===item.marker && !before.has(n.id));
      if (!layer) throw Error('Missing image.');
      const image = figma.createImage(Uint8Array.from(atob(item.data),c=>c.charCodeAt(0)));
      layer.fills = [{type:'IMAGE',scaleMode:'FILL',imageHash:image.hash}];
      layer.name = item.name;
    }
    const labels = [...graph.nodes.values()].filter(n=>n.type==='TEXT' && !before.has(n.id)).map(n=>n.id);
    if (labels.length) {
      await prepareGraphFonts(graph,labels);
      for (const label of labels) sizeAutoResizingText(graph,label);
    }
    flushPendingLayout(graph);
    const fresh = [...graph.nodes.values()].find(n => !before.has(n.id) &&
      n.name === job.Name + ' [' + job.Key.slice(0,12) + ']' && graph.getNode(n.parentId)?.type==='CANVAS');
    if (!fresh) throw Error('Missing new frame.');
    const old = graph.getNode(id);
    const siblings = graph.getChildren(fresh.parentId).filter(n => n.id!==fresh.id);
    const right = siblings.reduce((x,n)=>Math.max(x,n.x+n.width+64),0);
    graph.updateNode(fresh.id,{x:old?.x ?? right,y:old?.y ?? 0});
    if (old) {
      const placements = instances(graph,old,job.Masters);
      for (const id of [...Object.keys(job.Retired ?? {}),...missingDestinations]) {
        if (placements.some(p => p.node_id===id)) removePrototypeLinks(graph,id,{trigger:'ON_CLICK'});
      }
      replaceTree(graph,old,fresh,retained);
    }
    else id = fresh.id;
  }
  return { id,recreated,missingDestinations };
}

function describe(graph,job,{id,...changes}) {
  const info = node => ({ node:node.id, snapshot:snapshot(graph,node), instances:instances(graph,node,job.Masters) });
  const saved = graph.getNode(id);
  if (!saved) throw Error('The saved layer changed identity.');
  if (job.Flow) {
    const clicks = listPrototypeLinks(graph,id).filter(l=>l.trigger==='ON_CLICK' && l.nodeId===job.Flow.instance_id);
    if (job.Flow.remove ? clicks.length : !clicks.some(l=>l.destinationId===job.Links[l.nodeId])) {
      throw Error('The prototype change was not saved.');
    }
  }
  return { ...info(saved),...changes };
}

async function main() {
  const jobs = input.Jobs ?? [input];
  if (!jobs.length || jobs.length>16 || jobs.some(j=>j.Action!==input.Action)) throw Error('Incompatible drawing jobs.');
  const fonts = jobs[0].Capture.fonts;
  for (const job of jobs.slice(1)) {
    if (job.Capture.fonts && JSON.stringify(job.Capture.fonts)!==JSON.stringify(fonts)) throw Error('Incompatible fonts.');
    job.Capture.fonts = fonts;
  }
  jobs.forEach(markForeignText);
  let graph = await Bun.file(file).exists() ? await load() : new SceneGraph();
  const result = {};
  if (input.Action!=='check') {
    const prior = checkedRoots(graph);
    const edits = [];
    const started = performance.now();
    for (const job of jobs) {
      // Leave time for the file writer and the proof before the adapter
      // deadline. Nothing in this working graph has reached the checkout.
      if (performance.now()-started>10000) return {error:'Split the drawing group.'};
      const editResult = await edit(graph,job);
      if (editResult.error) return editResult;
      edits.push(editResult);
    }
    if (edits.every(e=>e.preserved)) result.preserved=true;
    else {
      graph = await save(graph);
      await Bun.write('edited.fig',Bun.file(file));
      const current = checkedRoots(graph);
      result.unchanged = [...prior.keys()].filter(key=>prior.get(key)===current.get(key));
    }
    result.drawings = edits.map((edit,i)=>describe(graph,jobs[i],edit));
    for (const [i,d] of result.drawings.entries()) {
      if (d.error) return d;
      jobs[i].Node=d.node;
    }
    if (!input.Jobs) return {...result.drawings[0],unchanged:result.unchanged};
  }
  if (input.Action==='check' || input.Check) {
    const checks = jobs.map(job=>prepareCheck(graph,{...job,Action:'check'}));
    result.checks = [];
    for (const check of checks) {
      if (check.error) return check;
      result.checks.push(typeof check==='function' ? await check() : check);
    }
    if (!input.Jobs) return result.checks[0];
  }
  return result;
}

console.log(JSON.stringify(await main()));
