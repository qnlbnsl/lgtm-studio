// Studio's identity belongs to the layer, independent of the visible name.
// The fig writer retains plugin data on sections and layers, but not on pages.
const pluginId = 'lgtm-studio';
const gap = 64;
const padding = 80;
const rowWidth = 4096;
const read = (node,key) => node?.pluginData?.find(p => p.pluginId===pluginId && p.key===key)?.value;
const mark = (key,value) => ({pluginId,key,value});
export const importKey = node => read(node,'item');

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

function sectionFor(graph,node,job) {
  const label = words(job.Area,'Screens');
  const area = label==='Components' ? 'Screens' : label;
  const name = words(job.Screen || job.Name?.split(' · ')[0],'Screen');
  const group = job.GroupKey || JSON.stringify([area,name]);
  const candidates = graph.getPages().flatMap(p=>graph.getChildren(p.id)).filter(n=>n.type==='SECTION');
  const sections = candidates.filter(n=>read(n,'group')===group);
  if (sections.length>1) throw Error('Multiple sections identify the same screen.');
  if (sections.length) return sections[0];
  // An offline migration knows the inventory screen ID but lacks the live
  // product scope. Claim its section once, then require the scoped key.
  if (job.ScreenID && job.GroupKey) {
    const legacy = candidates.filter(n=>read(n,'group')===job.ScreenID &&
      graph.getChildren(n.id).some(state=>/^[a-f0-9]{12}$/.test(importKey(state))));
    if (legacy.length>1) throw Error('Multiple sections identify the same imported screen.');
    if (legacy.length) return claimSection(graph,legacy[0],group);
  }
  const page = pageFor(graph,node,area);
  const y = below(graph.getChildren(page.id).filter(n=>n.id!==node.id));
  return graph.createNode('SECTION',page.id,{
    name,x:0,y,width:node.width+2*padding,height:node.height+2*padding,
    pluginData:[mark('group',group),mark('area',area),mark('origin',String(y))],
  });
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
export function placeImport(graph,node,job,{retained=false}={}) {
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
  if (!retained || peers.some(peer=>overlaps(peer,node))) {
    Object.assign(changes,component ? componentPosition(peers,node.width) : {x:Math.max(padding,right(peers)),y:padding});
  }
  graph.updateNode(node.id,changes);
  if (parent.type==='SECTION' && read(parent,'group')) fitSection(graph,parent,node);
  return node;
}
