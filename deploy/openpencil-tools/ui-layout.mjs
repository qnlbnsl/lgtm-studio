// Studio's identity belongs to the layer, independent of the visible name.
// The fig writer retains plugin data on sections and layers, but not on pages.
export class LayoutProblem extends Error {}
const pluginId = 'lgtm-studio';
const gap = 64;
const padding = 80;
const rowWidth = 4096;
const read = (node,key) => node?.pluginData?.find(p => p.pluginId===pluginId && p.key===key)?.value;
const mark = (key,value) => ({pluginId,key,value});
export const importKey = node => read(node,'item');

// Preserve only the fields deliberately moved by the organizer. Never take a
// saved hash from a file. Rehash the real artwork, including its current links,
// with these fields restored only while the new placement still matches.
const placement = ({id,name,parentId,x,y}) => [id,name,parentId,x,y];
// The 0.19 writer may materialize an implicit text direction or instance
// name. Track which were implicit before the move. A change of content,
// direction or instance name must still invalidate the previous proof.
export function originalPlacement(graph,node) {
  const auto=[], inherited=[];
  function visit(n) {
    if (n.type==='INSTANCE') {
      if (!n.instanceOverrides?.self?.has('name')) inherited.push(n.id);
      return;
    }
    if (n.type==='TEXT' && !n.pluginData.some(p=>p.pluginId==='open-pencil' && p.key==='textDirection')) auto.push(n.id);
    graph.getChildren(n.id).forEach(visit);
  }
  visit(node);
  return {before:placement(node),auto,inherited};
}
export function rememberPlacement(graph,node,{before,auto,inherited}) {
  const record = JSON.stringify([before,placement(node),auto,inherited]);
  graph.updateNode(node.id,{pluginData:[...node.pluginData,mark('organized',record)]});
}

export function beforeOrganization(node) {
  const data = read(node,'organized');
  if (!data || data.length>1024*1024) return;
  let pair;
  try { pair=JSON.parse(data); } catch { return; }
  if (!Array.isArray(pair) || !Array.isArray(pair[0]) || !Array.isArray(pair[1]) ||
      !Array.isArray(pair[2]) || !Array.isArray(pair[3])) return;
  // Fig serializes transforms as float32. Compare the expected coordinates
  // at that precision without rounding away a subsequent owner change.
  const [placedID,placedName,placedParent,left,top]=pair[1];
  if (placedID!==node.id || placedName!==node.name || placedParent!==node.parentId ||
      Math.fround(left)!==node.x || Math.fround(top)!==node.y) return;
  const [id,name,parentId,x,y]=pair[0];
  if (id!==node.id || typeof name!=='string' || typeof parentId!=='string' ||
      !Number.isFinite(x) || !Number.isFinite(y) || !name.endsWith(' ['+importKey(node)+']')) return;
  const pluginData=node.pluginData.filter(p=>p.pluginId!==pluginId || !['item','organized'].includes(p.key));
  const restored={...node,name,parentId,x,y,pluginData};
  // The fig reader derives variant properties from every name containing
  // '='. That includes the old query string on each imported frame.
  if (node.type==='FRAME' && name.includes('=') && !Object.keys(node.componentPropertyValues ?? {}).length) {
    restored.componentPropertyValues=Object.fromEntries(name.split(',').filter(part=>part.includes('=')).map(part=>{
      const equal=part.indexOf('=');
      return [part.slice(0,equal).trim(),part.slice(equal+1).trim()];
    }));
  }
  return {root:restored,auto:new Set(pair[2]),inherited:new Set(pair[3])};
}

// An older drawing recorded only the first twelve digits of its key. The
// organizer moves that exact suffix into plugin data when naming the layer.
// Never match a longer stored key by its prefix.
export function matchesImport(node,key) {
  const saved = importKey(node);
  if (saved!==undefined) return saved===key || (/^[a-f0-9]{12}$/.test(saved) && saved===key.slice(0,12));
  return node.name?.endsWith(' ['+key.slice(0,12)+']');
}

export function onBoard(graph,node) {
  const parent = graph.getNode(node.parentId);
  return parent?.type==='CANVAS' ||
    (parent?.type==='SECTION' && graph.getNode(parent.parentId)?.type==='CANVAS');
}

// The inventory supplies human names. Older jobs may still supply a route
// and a state separated by a middle dot.
function words(label,fallback) {
  const text = label?.trim().replace(/\s*\[[a-f0-9]{12,}\]$/i,'').replace(/^https?:\/\/[^/]+/,'');
  const path = text?.startsWith('/') ? text.split(/[?#]/)[0].replace(/[/_-]+/g,' ') : text;
  const name = path?.replace(/\b[a-f0-9]{12,}\b/gi,'').replace(/\s+/g,' ').trim();
  return name || fallback;
}

// What sectionFor and pageFor look for when they place a new drawing.
function placeOf(job) {
  if (job.Kind==='component') return {area:'Components'};
  const label = words(job.Area,'Screens'), area = label==='Components' ? 'Screens' : label;
  const name = words(job.Screen || job.Name?.split(' · ')[0],'Screen');
  return {area,name,group:job.GroupKey || JSON.stringify([area,name])};
}

// The pages that decide where a new drawing goes. `roots` stand on a page or in a section, and each names its page.
export function placingPages(pages,roots,job) {
  const {area,group} = placeOf(job);
  if (pages.length===1) return [pages[0].id];
  return [...pages.filter(p=>p.name===area).map(p=>p.id),...roots.filter(r=>read(r,'area')===area ||
    group && r.type==='SECTION' && [group,job.ScreenID].includes(read(r,'group'))).map(r=>r.page)];
}

export function importName(job) {
  const [base,state] = (job.Name || '').split(' · ');
  const label = words(job.State || state,'Default');
  if (job.Kind==='screen') return label;
  const component = words(base,'Component');
  return label==='Default' || label===component ? component : component + ' · ' + label;
}

function pageFor(graph,node,name) {
  const pages = graph.getPages();
  // A person may have renamed the page. Its imported sections or masters
  // still identify it. Do not rename it back or add another page for each state.
  const marked = pages.find(page => graph.getChildren(page.id).some(child => read(child,'area')===name));
  const page = marked ?? pages.find(p=>p.name===name);
  if (page) return page;
  const [first] = pages;
  if (pages.length===1 && first.name==='Page 1' && first.childIds.every(id=>id===node.id)) {
    graph.updateNode(first.id,{name});
    return first;
  }
  return graph.addPage(name);
}

const right = nodes => nodes.reduce((end,n)=>Math.max(end,n.x+n.width+gap),0);
const below = nodes => nodes.reduce((end,n)=>Math.max(end,n.y+n.height+2*gap),0);
const overlaps = (a,b) => a.x < b.x+b.width && a.x+a.width > b.x && a.y < b.y+b.height && a.y+a.height > b.y;

function componentPosition(nodes,width) {
  const y = nodes.reduce((last,n)=>Math.max(last,n.y),0);
  const x = right(nodes.filter(n=>n.y+n.height+gap>y));
  return x+width>rowWidth && x>0 ? {x:0,y:below(nodes)} : {x,y};
}

function claimSection(graph,section,group) {
  graph.updateNode(section.id,{pluginData:section.pluginData.map(p=>
    p.pluginId===pluginId && p.key==='group' ? mark('group',group) : p)});
  return section;
}

// Copying a section in OpenPencil also copies its import tags. Only the
// original section keeps the node ID recorded when it was placed.
function originalSection(matches,name) {
  if (matches.length<2) return matches[0];
  const original = matches.filter(n=>read(n,'sectionId')===n.id);
  if (original.length===1) return original[0];
  throw new LayoutProblem('More than one imported section is named "' + name.slice(0,100) +
    '". Move the copied layers to an untagged section before adding a state.');
}

function sectionFor(graph,node,job) {
  const {area,name,group} = placeOf(job);
  const candidates = graph.getPages().flatMap(p=>graph.getChildren(p.id)).filter(n=>n.type==='SECTION');
  const sections = candidates.filter(n=>read(n,'group')===group);
  if (sections.length) return originalSection(sections,name);
  // An offline migration knows the inventory screen ID but lacks the live
  // product scope. Claim its section once, then require the scoped key.
  if (job.ScreenID && job.GroupKey) {
    const legacy = candidates.filter(n=>read(n,'group')===job.ScreenID &&
      graph.getChildren(n.id).some(state=>/^[a-f0-9]{12}$/.test(importKey(state))));
    if (legacy.length) return claimSection(graph,originalSection(legacy,name),group);
  }
  const page = pageFor(graph,node,area);
  const y = below(graph.getChildren(page.id).filter(n=>n.id!==node.id));
  const section = graph.createNode('SECTION',page.id,{
    name,x:0,y,width:node.width+2*padding,height:node.height+2*padding,
    pluginData:[mark('group',group),mark('area',area),mark('origin',String(y))],
  });
  graph.updateNode(section.id,{pluginData:[...section.pluginData,mark('sectionId',section.id)]});
  return section;
}

// Grow to fit new states without changing the coordinates of any existing
// state. If a taller section runs into another, move only the auto-placed
// section that grew. A person's move of the section takes precedence.
function fitSection(graph,section,node) {
  const width = Math.max(section.width,node.x+node.width+padding);
  const height = Math.max(section.height,node.y+node.height+padding);
  if (width===section.width && height===section.height) return;
  const next = {width,height};
  if (section.x===0 && String(section.y)===read(section,'origin')) {
    const others = graph.getChildren(section.parentId).filter(n=>n.id!==section.id);
    if (others.some(n=>overlaps({...section,width,height},n))) {
      next.y = below(others);
      next.pluginData = section.pluginData.map(p=>p.pluginId===pluginId && p.key==='origin' ? mark('origin',String(next.y)) : p);
    }
  }
  graph.updateNode(section.id,next);
}

// Place a newly drawn or explicitly migrated root once. The caller of a
// recapture records whether the layer was placed because replaceTree replaces
// the root's properties along with its descendants.
export function placeImport(graph,node,job,{retained=false,previous}={}) {
  if (importKey(node)) return node;
  const component = job.Kind==='component';
  const area = component ? 'Components' : words(job.Area,'Screens');
  const parent = retained ? graph.getNode(node.parentId) :
    component ? pageFor(graph,node,area) : sectionFor(graph,node,job);
  // Redrawing the last legacy state removes the last short fingerprint.
  // Record its scope now so later states still find the same section.
  if (retained && !component && job.ScreenID && job.GroupKey && read(parent,'group')===job.ScreenID) {
    claimSection(graph,parent,job.GroupKey);
  }
  const peers = graph.getChildren(parent.id).filter(n=>n.id!==node.id);
  const changes = {
    name:importName(job),
    pluginData:[...(node.pluginData ?? []),mark('item',job.Key),...(component ? [mark('area',area)] : [])],
  };
  if (node.parentId!==parent.id) graph.reparentNode(node.id,parent.id);
  // A note that already covered the frame belongs at that position. Move a
  // recaptured frame only if it grew into a previously separate neighbor.
  if (!retained || (previous && peers.some(peer=>overlaps(peer,node) && !overlaps(peer,previous)))) {
    Object.assign(changes,component ? componentPosition(peers,node.width) : {x:Math.max(padding,right(peers)),y:padding});
  }
  graph.updateNode(node.id,changes);
  if (parent.type==='SECTION' && read(parent,'group')) fitSection(graph,parent,node);
  return node;
}
