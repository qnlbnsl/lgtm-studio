// Offline migration of an import made before Studio recorded section identities.
// The caller passes copies. Never replace a registered drawing or change its proofs.
import { mkdir, readFile, writeFile } from 'node:fs/promises';
import { basename, join } from 'node:path';
import { pathToFileURL } from 'node:url';
import { BUILTIN_IO_FORMATS, IORegistry } from '@open-pencil/core/io';
import { readFigFile } from '@open-pencil/core/io/formats/fig';
import { snapshots, previousSnapshots } from './ui-spec.mjs';
import { catalog } from './ui-catalog.mjs';
import { setCanvasKitLocator } from '@open-pencil/core/canvaskit';
import { fontManager } from '@open-pencil/core/text';
import { listPrototypeLinks } from '@open-pencil/scene-graph';
import { originalPlacement, placeImport, rememberPlacement } from './ui-layout.mjs';

fontManager.setOnlineFontProviders({});
process.env.OPENPENCIL_FONT_DIRS = '';
if (typeof STUDIO_BUNDLED_WORKER !== 'undefined' && STUDIO_BUNDLED_WORKER) {
  setCanvasKitLocator(file => new URL(file, import.meta.url).href);
  fontManager.setBundledFontLocator(file => new URL('./assets/' + file, import.meta.url).href);
}
const io = new IORegistry(BUILTIN_IO_FORMATS);
const save = (dir,file,data) => writeFile(join(dir,file),data,{flag:'wx'});
const title = text => text.replace(/^\./,'').replace(/([a-z])([A-Z])/g,'$1 $2')
  .replace(/[-_]+/g,' ').trim().replace(/^./,c=>c.toUpperCase());
const label = name => /^(.*) · (.+) \[([a-f0-9]{12})\]$/.exec(name);
const compare = (a,b) => a.localeCompare(b,'en',{numeric:true});
const byName = (a,b) => compare(a.name,b.name);

function areaName(screen) {
  const id = screen.id;
  if (id.startsWith('design-architecture')) return 'Architecture';
  if (id.startsWith('project-import-')) return 'Import';
  if (id.startsWith('project-settings-')) return 'Project settings';
  const prefix = id.split('-')[0];
  return ({project:'Projects',repo:'Repositories',start:'Getting started',global:'Workspace',
    settings:'Settings',shared:'Shared tools',design:'Design'})[prefix] ?? title(prefix);
}

// Match the inventory's exact state and sample filename. Never guess from
// a common route, the order of frames, or an abbreviated fingerprint.
export function planScreens(frames,screens) {
  const index = new Map();
  for (const screen of screens) {
    for (const [order,state] of screen.states.entries()) {
      const key = JSON.stringify([basename(state.path,'.html'),state.name]);
      if (index.has(key)) throw Error('Ambiguous screen state in the inventory: '+key);
      index.set(key,{screen,order,state});
    }
  }
  const jobs = frames.map(node => {
    const match = label(node.name);
    if (!match) throw Error('Unrecognized imported screen '+node.name);
    const [,route,stateName,fingerprint] = match;
    const page = new URL(route,'https://studio.invalid').searchParams.get('page');
    const key = JSON.stringify([page,stateName]);
    const item = index.get(key);
    if (!item) throw Error('No unique matching sample for '+node.name);
    index.delete(key);
    const {screen,state,order} = item;
    return {node,order,job:{Kind:'screen',Key:fingerprint,GroupKey:screen.id,
      Area:areaName(screen),Screen:screen.name,State:title(state.name)}};
  });
  if (index.size) throw Error('Missing drawings for '+index.size+' inventoried states');
  return jobs.sort((a,b)=>compare(a.job.Area,b.job.Area) || compare(a.job.Screen,b.job.Screen) ||
    compare(a.job.GroupKey,b.job.GroupKey) || a.order-b.order);
}

function components(graph,page,nodes) {
  const groups = new Map();
  for (const node of nodes) {
    let name;
    if (node.type==='COMPONENT_SET') name='Foundation';
    else if (node.type==='INSTANCE') name='Examples';
    else if (node.type==='COMPONENT') {
      const match = label(node.name);
      if (!match) throw Error('Unrecognized imported master '+node.name);
      name = title(match[1]);
      graph.updateNode(node.id,{name:name+' · '+title(match[2]),
        pluginData:[...node.pluginData,{pluginId:'lgtm-studio',key:'item',value:match[3]}]});
    } else throw Error('Unexpected top-level layer '+node.name);
    if (!groups.has(name)) groups.set(name,[]);
    groups.get(name).push(node);
  }
  let left=0,top=0,nextRow=0;
  for (const name of [...groups.keys()].sort(compare)) {
    const section=graph.createNode('SECTION',page.id,{name,x:left,y:top});
    let x=80,y=80,right=0,bottom=0;
    for (const node of groups.get(name).sort(byName)) {
      if (x>80 && x+node.width>3800) { x=80; y=bottom+80; }
      graph.reparentNode(node.id,section.id);
      graph.updateNode(node.id,{x,y});
      right=Math.max(right,x+node.width);
      bottom=Math.max(bottom,y+node.height);
      x+=node.width+64;
    }
    graph.updateNode(section.id,{width:right+80,height:bottom+80});
    left+=4300;
    nextRow=Math.max(nextRow,top+bottom+240);
    if (left>=4*4300) { left=0; top=nextRow; }
  }
}

const links = graph => graph.getPages().flatMap(p=>listPrototypeLinks(graph,p.id));
const signature = all => all.map(l=>JSON.stringify([l.nodeId,l.destinationId,l.trigger,l.navigation,l.action])).sort();
const areasOf = graph => graph.getPages().filter(p=>p.name!=='Components' && p.childIds.length).map(page=>({
  name:page.name,file:page.name.toLowerCase().replace(/[^\p{L}\p{N}]+/gu,'-')+'.fig',
  roots:page.childIds.slice(),
}));

export async function migrate(graph,inventory,dir) {
  const pages=graph.getPages();
  const page=pages.find(p=>p.name==='Components');
  const examples=pages.find(p=>p.name==='Screens');
  if (!page || !examples || pages.length!==2) throw Error('Expected the two pages of a legacy Studio import');
  const nodes=pages.flatMap(p=>graph.getChildren(p.id));
  const jobs=planScreens(nodes.filter(n=>n.type==='FRAME'),inventory.assets.mockups.screens);
  const original=links(graph);
  if (!jobs.length || original.some(l=>l.destinationMissing)) throw Error('The source has no screens or contains unresolved links');
  const positions=new Map(nodes.filter(n=>n.type==='FRAME' || n.type==='COMPONENT')
    .map(n=>[n.id,originalPlacement(graph,n)]));
  const guards=new Map([...positions.keys()].map(id=>[id,snapshots(graph,graph.getNode(id))]));
  components(graph,page,nodes.filter(n=>n.type!=='FRAME'));
  for (const {node,job} of jobs) placeImport(graph,node,job);
  for (const [id,before] of positions) rememberPlacement(graph,graph.getNode(id),before);
  if (examples.childIds.length===0) graph.deleteNode(examples.id);
  const areas=areasOf(graph);
  const report={screens:areas.reduce((n,a)=>n+a.roots.length,0),states:jobs.length,
    masters:nodes.filter(n=>n.type==='COMPONENT').length,sets:nodes.filter(n=>n.type==='COMPONENT_SET').length,
    links:original.length,areas};
  const {data}=await io.writeDocument('fig',graph,{renderThumbnail:false});
  const reopened=await readFigFile(new Blob([data]),{populate:'all'});
  const saved=links(reopened);
  if (saved.some(l=>l.destinationMissing) || JSON.stringify(signature(saved))!==JSON.stringify(signature(original))) {
    throw Error('Prototype links changed during export');
  }
  for (const {node,job} of jobs) {
    const state=reopened.getNode(node.id);
    const section=reopened.getNode(state?.parentId);
    const area=reopened.getNode(section?.parentId);
    if (area?.name!==job.Area || section?.type!=='SECTION' || section.name!==job.Screen ||
      state.name!==job.State || state.width!==node.width || state.height!==node.height) {
      throw Error('The saved drawing changed '+job.Screen+' / '+job.State);
    }
  }
  for (const n of nodes) if (reopened.getNode(n.id)?.type!==n.type) throw Error('Missing original layer '+n.id);
  const lost=[];
  for (const [id,proof] of guards) {
    const restored=previousSnapshots(reopened,reopened.getNode(id));
    if (!restored || proof.some((value,index)=>restored[index]!==value)) lost.push(id);
  }
  if (lost.length) throw Error('Could not preserve '+lost.length+' edit guards, including '+lost.slice(0,5).join(', '));
  report.guards=guards.size;
  await mkdir(dir);
  await save(dir,'all.fig',data);
  await save(dir,'inventory.json',JSON.stringify({...report,areas:areasOf(reopened)},null,2)+'\n');
  console.log('Verified the complete drawing',report.screens,'screens,',report.states,'states,',report.links,'links.');
  return reopened;
}

async function main() {
  const [source,record,dir]=process.argv.slice(2);
  if (!source || !record || !dir) throw Error('Supply a .fig file, the setup record or --grouped, and a new output folder.');
  const input=await readFigFile(new Blob([await readFile(source)]),{populate:'all'});
  const graph=record==='--grouped' ? input : await migrate(input,JSON.parse(await readFile(record,'utf8')),dir);
  if (record==='--grouped') await mkdir(dir);
  const {exportAreas}=await import('./ui-area-export.mjs');
  const manifest=await exportAreas(graph,{areas:areasOf(graph),componentsFile:'components.fig',
    write:(file,data)=>save(dir,file,data)});
  await save(dir,'index.html',catalog(graph,manifest,record!=='--grouped'));
  await save(dir,'areas.json',JSON.stringify(manifest,null,2)+'\n');
}

if (process.argv[1] && import.meta.url===pathToFileURL(process.argv[1]).href) await main();
