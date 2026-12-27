import { fileURLToPath } from 'node:url';
import { BUILTIN_IO_FORMATS, IORegistry } from '@open-pencil/core/io';
import { readFigFile } from '@open-pencil/core/io/formats/fig';
import { SceneGraph, setPrototypeLink, removePrototypeLinks, listPrototypeLinks } from '@open-pencil/scene-graph';
import { checkedRoots, backdropProblem, flowSource, importedRoot, instances, markForeignText, pictureNote, placementProblem, renderSpec, replaceTree, snapshot } from './ui-spec.mjs';
import { renderLayer } from './ui-render.mjs';
import './ui-fonts.mjs';

const job = await Bun.file('arguments.json').json();
const file = 'document.fig';
const load = () => readFigFile(Bun.file(file),{ populate:'all' });
async function save(graph) {
  const { data } = await new IORegistry(BUILTIN_IO_FORMATS).writeDocument('fig',graph,{renderThumbnail:false});
  await Bun.write(file,data);
  return load();
}
async function tool(name,args,write=false) {
  await Bun.write('tool.json',JSON.stringify(args));
  const path = name => fileURLToPath(new URL(name,import.meta.url));
  const run = Bun.spawn([process.execPath,'--preload',path('./ui-fonts.mjs'),path('../cli/dist/index.mjs'),
    'tool','call',name,file,'--args-file','tool.json','--json',...(write ? ['-w'] : [])],
    { stdout:'pipe',stderr:'ignore' });
  const output = await new Response(run.stdout).json();
  if (await run.exited !== 0 || output.error) throw Error('Unable to render the captured tree.');
  return output;
}

async function main() {
  markForeignText(job);
  let graph = await Bun.file(file).exists() ? await load() : await save(new SceneGraph());
  const root = importedRoot(graph,job);
  if (job.Action==='check' && (!root || Object.values(job.Masters).some(id=>graph.getNode(id)?.type!=='COMPONENT'))) {
    return { missing:true, placement:false, interaction:false, renders:[] };
  }
  const recreated = Boolean(job.Node && root?.id !== job.Node);
  if (recreated && job.Action !== 'capture') return { error:'Recapture the missing screen before editing its links.' };
  const info = node => ({ node:node.id, snapshot:snapshot(graph,node), instances:instances(graph,node,job.Masters) });
  const masters = new Map(Object.entries(job.Masters).map(([key,id]) => {
    const master = graph.getNode(id);
    if (master?.type !== 'COMPONENT') throw Error('Missing master.');
    return [key,master.name];
  }));
  if (job.Action === 'check') {
    const error = backdropProblem(job);
    if (error) return { error };
    const problem = placementProblem(graph,root,job);
    const ignored = {...job.Deferred,...job.Retired};
    const links = listPrototypeLinks(graph,root.id).filter(l => l.trigger==='ON_CLICK' && l.navigation==='NAVIGATE' &&
      !(Object.hasOwn(ignored,l.nodeId) && (!l.destinationId || ignored[l.nodeId]===l.destinationId)));
    const interaction = root.name === job.Name + ' [' + job.Key.slice(0,12) + ']' &&
      links.length === Object.keys(job.Links).length && links.every(l => !!l.destinationId && job.Links[l.nodeId]===l.destinationId);
    const copy = job.Kind==='component' && root.type === 'COMPONENT' && graph.createInstance(root.id,root.parentId);
    if (copy) graph = await save(graph);
    const renders = [];
    for (const id of [root.id,...(copy ? [copy.id] : [])]) renders.push(await renderLayer(graph,graph.getNode(id),job.Capture.spec.picture));
    const pictures = pictureNote(job);
    return { placement:!problem,...(problem && { problem }),...(pictures && { pictures }),interaction,renders };
  }
  const current = root && snapshot(graph,root);
  if (root && (job.Node || job.PendingSnapshot) && current !== job.Snapshot && current !== job.PendingSnapshot) {
    if (job.Action === 'flow') return {error:'The source screen changed in OpenPencil.'};
    return { ...info(root),preserved:true,recreated };
  }
  const prior = checkedRoots(graph);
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
    await tool('render',{jsx},true);
    if (images.length) {
      // Only this fixed operation has access to the CLI's image constructor.
      // All arguments are JSON data, never a page program.
      await tool('eval',{code:`const images=JSON.parse(${JSON.stringify(JSON.stringify(images))});
        for(const item of images){
          const n=figma.currentPage.findOne(n=>n.name===item.marker);
          if(!n)throw Error('missing image');
          const image=figma.createImage(Uint8Array.from(atob(item.data),c=>c.charCodeAt(0)));
          n.fills=[{type:'IMAGE',scaleMode:'FILL',imageHash:image.hash}];n.name=item.name;
        }return true;`},true);
    }
    graph = await load();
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
  graph = await save(graph);
  const saved = graph.getNode(id);
  if (!saved) throw Error('The saved layer changed identity.');
  if (job.Flow) {
    const clicks = listPrototypeLinks(graph,id).filter(l=>l.trigger==='ON_CLICK' && l.nodeId===job.Flow.instance_id);
    if (job.Flow.remove ? clicks.length : !clicks.some(l=>l.destinationId===job.Links[l.nodeId])) {
      throw Error('The prototype change was not saved.');
    }
  }
  await Bun.write('edited.fig',Bun.file(file));
  const currentRoots = checkedRoots(graph);
  const unchanged = [...prior.keys()].filter(key => prior.get(key) === currentRoots.get(key));
  return { ...info(saved), recreated, missingDestinations, unchanged };
}

console.log(JSON.stringify(await main()));
