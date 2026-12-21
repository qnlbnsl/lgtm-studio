import { fileURLToPath } from 'node:url';
import { BUILTIN_IO_FORMATS, IORegistry } from '@open-pencil/core/io';
import { readFigFile } from '@open-pencil/core/io/formats/fig';
import { fontManager } from '@open-pencil/core/text';
import { SceneGraph, setPrototypeLink, listPrototypeLinks } from '@open-pencil/scene-graph';
import { instances, renderSpec, replaceTree, snapshot } from './ui-spec.mjs';

fontManager.setOnlineFontProviders({});
fontManager.setWebFontFetch(async () => new Response(null,{status:404}));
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
  let graph = await Bun.file(file).exists() ? await load() : await save(new SceneGraph());
  const root = graph.getNode(job.Node);
  if (job.Node && !root) return { error:'An imported node is missing from this drawing.' };
  const info = node => ({ node:node.id, snapshot:snapshot(graph,node), instances:instances(graph,node,job.Masters) });
  const masters = new Map(Object.entries(job.Masters).map(([key,id]) => {
    const master = graph.getNode(id);
    if (master?.type !== 'COMPONENT') throw Error('Missing master.');
    return [key,master.name];
  }));
  if (job.Action === 'check') {
    const placed = instances(graph,root,job.Masters);
    const { placements } = renderSpec(job,masters);
    const expected = job.Kind === 'component' ? 'COMPONENT' : 'FRAME';
    const placement = root.type === expected && Math.abs(root.width-job.Capture.spec.w)<=1 &&
      Math.abs(root.height-job.Capture.spec.h)<=1 && placed.length === placements.length &&
      placed.every((p,i) => p.key === placements[i]);
    const links = listPrototypeLinks(graph,root.id).filter(l => l.trigger==='ON_CLICK' && l.navigation==='NAVIGATE');
    const interaction = root.name === job.Name + ' [' + job.Key.slice(0,12) + ']' &&
      links.length === Object.keys(job.Links).length && links.every(l => !!l.destinationId && job.Links[l.nodeId]===l.destinationId);
    const exportNode = async id => (await tool('export_image',{ids:[id],scale:1})).base64;
    const renders = [await exportNode(root.id)];
    if (root.type === 'COMPONENT') {
      const copy = graph.createInstance(root.id,root.parentId);
      await save(graph);
      renders.push(await exportNode(copy.id));
    }
    return { placement,interaction,renders };
  }
  if (root && job.Snapshot !== snapshot(graph,root)) {
    if (job.Action === 'flow') return {error:'The source screen changed in OpenPencil.'};
    return { ...info(root),preserved:true };
  }
  let id = job.Node;
  if (job.Action === 'flow') {
    const source = job.Flow.instance_id;
    if (!instances(graph,root,job.Masters).some(p => p.key && p.node_id === source)) return {error:'The instance is outside this screen.'};
    setPrototypeLink(graph,source,{ destinationId:job.Links[source],trigger:'ON_CLICK',navigation:'NAVIGATE' });
  } else {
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
    if (old) replaceTree(graph,old,fresh,job.Links);
    else id = fresh.id;
  }
  graph = await save(graph);
  const saved = graph.getNode(id);
  if (!saved) throw Error('The saved layer changed identity.');
  if (job.Flow && !listPrototypeLinks(graph,id).some(l => l.trigger==='ON_CLICK' &&
    l.nodeId===job.Flow.instance_id && l.destinationId===job.Links[l.nodeId])) throw Error('The prototype link was not saved.');
  await Bun.write('edited.fig',Bun.file(file));
  return info(saved);
}

console.log(JSON.stringify(await main()));
