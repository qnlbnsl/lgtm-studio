import { BUILTIN_IO_FORMATS, IORegistry } from '@open-pencil/core/io';
import {
  LOCAL_TARGET, SceneGraph, prototypeDestination, rawPrototypeInteractions,
} from '@open-pencil/scene-graph';
import { resolveComponentPropertyValue } from '@open-pencil/scene-graph/components';

// A screen belongs to one section. An instance can bring a master into many
// files, but the master still owns its outgoing flows in components.fig.
function owner(graph, roots, node) {
  let state = node;
  while (node && !roots.has(node.id)) {
    state = node;
    node = graph.getNode(node.parentId);
  }
  return node && {file:roots.get(node.id), stateId:state.id};
}

// Copy whole sets so that switching variants still works. An instance in
// any of those variants can in turn depend on another set.
function selection(graph, roots, styles, swapProperties) {
  const kept = new Set();
  const pending = [...roots, ...styles];
  function includeMaster(master) {
    if (!master) return;
    const parent = graph.getNode(master.parentId);
    pending.push(parent?.type==='COMPONENT_SET' ? parent.id : master.id);
  }
  while (pending.length) {
    const id = pending.pop();
    if (kept.has(id)) continue;
    const node = graph.getNode(id);
    if (!node) throw Error('Missing layer ' + id);
    kept.add(id);
    for (const child of node.childIds) pending.push(child);
    if (node.type==='INSTANCE' && node.componentId) {
      const master = graph.getNode(node.componentId);
      if (!master) throw Error('Missing component ' + node.componentId + ' for instance ' + id);
      includeMaster(master);
    }
    for (const prop of node.componentPropertyDefinitions) {
      if (prop.type==='INSTANCE_SWAP' && prop.defaultValue) {
        includeMaster(resolveComponentPropertyValue(graph,prop.defaultValue));
      }
      for (const key of prop.preferredValues ?? []) includeMaster(resolveComponentPropertyValue(graph,key));
    }
    for (const [key,value] of Object.entries(node.componentPropertyAssignments)) {
      if (swapProperties.has(key) && value) includeMaster(resolveComponentPropertyValue(graph,value));
    }
  }
  // Ancestors are structural. Including their siblings would pull in the
  // rest of the page and every other master.
  for (const id of kept) {
    const parent = graph.getNode(id).parentId;
    if (parent) kept.add(parent);
  }
  return kept;
}

// Preserve non-navigation actions, transitions and conditional branches.
// Remove only actions whose target didn't travel with this file.
function localLinks(graph, roots, node, kept, file, flows) {
  const interactions = rawPrototypeInteractions(node);
  if (!interactions.length) return;
  const from = owner(graph,roots,node);
  function filter(actions,trigger) {
    return (actions ?? []).flatMap(action => {
      if (action.connectionType==='BACK' || action.connectionType==='CLOSE') return [action];
      if (action[LOCAL_TARGET] || action.transitionNodeID || action.connectionType==='INTERNAL_NODE') {
        const destination = prototypeDestination(graph,action);
        if (!destination) throw Error('Missing prototype destination on ' + node.id);
        if (!kept.has(destination.id)) {
          const to = owner(graph,roots,destination);
          if (!to || !from) throw Error('Unassigned prototype endpoint on ' + node.id);
          if (from?.file===file && to && to.file!==file) {
            flows.push({
              fromFile:file, fromStateId:from.stateId, sourceId:node.id, sourceName:node.name, trigger,
              toFile:to.file, toStateId:to.stateId, destinationId:destination.id,
            });
          }
          return [];
        }
      }
      if (!action.conditionalActions) return [action];
      return [{...action,conditionalActions:action.conditionalActions.map(branch =>
        ({...branch, actions:filter(branch.actions,trigger)}))}];
    });
  }
  const rawNodeFields = {...node.source.fig.rawNodeFields};
  rawNodeFields.prototypeInteractions = interactions.flatMap(item => {
    if (item.isDeleted) return [];
    const actions = filter(item.actions,item.event?.interactionType ?? 'ON_CLICK');
    return actions.length ? [{...item,actions}] : [];
  });
  node.source = {...node.source,fig:{...node.source.fig,rawNodeFields}};
}

// The fig writer includes every image in the map, even unused images.
// Walk nested fills too, including text styles and instance overrides.
function imagesFor(graph, nodes) {
  const selected = new Map();
  if (!graph.images.size) return selected;
  function collect(value) {
    if (!value || typeof value!=='object' || ArrayBuffer.isView(value)) return;
    const hash = value.hash instanceof Uint8Array ? Buffer.from(value.hash).toString('hex') : value.hash;
    for (const key of [value.imageHash,value.videoHash,hash]) {
      if (key && graph.images.has(key)) selected.set(key,graph.images.get(key));
    }
    for (const child of Object.values(value)) collect(child);
  }
  for (const node of nodes) collect(node);
  return selected;
}

function subset(graph, roots, kept, file, components, flows) {
  // Use a fresh document so the writer cannot splice in unselected pages
  // from the original archive. The fig writer treats shared data as immutable.
  const copy = new SceneGraph();
  copy.nodes.clear();
  copy.rootId = graph.rootId;
  for (const key of ['documentKind','documentColorSpace','figKiwiVersion','figSchemaDeflated']) {
    copy[key] = graph[key];
  }
  for (const key of ['variables','variableCollections','enabledLibraries']) copy[key] = new Map(graph[key]);
  for (const id of kept) {
    const source = graph.getNode(id);
    const node = {...source,childIds:source.childIds.filter(child => kept.has(child))};
    localLinks(graph,roots,node,kept,file,flows);
    copy.nodes.set(id,node);
    if (node.type==='INSTANCE' && node.componentId) {
      if (!copy.instanceIndex.has(node.componentId)) copy.instanceIndex.set(node.componentId,new Set());
      copy.instanceIndex.get(node.componentId).add(id);
    }
    if (node.type==='CONNECTOR') {
      copy.connectorIds.add(id);
      for (const end of ['connectorStart','connectorEnd']) {
        if (node[end]?.nodeId && !kept.has(node[end].nodeId)) node[end] = {...node[end],nodeId:null};
      }
    }
  }
  // Open on the design even if Components came first in the source.
  const pages = copy.getNode(copy.rootId).childIds;
  if (pages.includes(components.id)) pages.push(...pages.splice(pages.indexOf(components.id),1));
  copy.images = imagesFor(graph,copy.nodes.values());
  return copy;
}

// Input is an already grouped, fully populated graph. The caller controls
// output paths and writes the returned inventory and cross-file flow list.
export async function exportAreas(graph,{areas,componentsFile='components.fig',write}) {
  const pages = graph.getPages().filter(page => page.name==='Components');
  if (pages.length!==1) throw Error('Expected one Components page.');
  const [components] = pages;
  const outputs = [...areas,{name:'Components',file:componentsFile,roots:[components.id]}];
  const roots = new Map();
  const names = new Set();
  for (const area of outputs) {
    if (!area.file || names.has(area.file)) throw Error('Missing or duplicate output file ' + area.file);
    names.add(area.file);
    if (!area.roots.length) throw Error('No roots for ' + area.file);
    for (const id of area.roots) {
      if (roots.has(id) || !graph.getNode(id)) throw Error('Missing or duplicate area root ' + id);
      roots.set(id,area.file);
    }
  }
  const styles = [], swapProperties = new Set();
  for (const node of graph.nodes.values()) {
    if (node.sharedStyleType) styles.push(node.id);
    for (const prop of node.componentPropertyDefinitions) {
      if (prop.type==='INSTANCE_SWAP') swapProperties.add(prop.id);
    }
  }
  const io = new IORegistry(BUILTIN_IO_FORMATS);
  const files = [], flows = [];
  for (const area of outputs) {
    const {name,file} = area;
    const kept = selection(graph,area.roots,styles,swapProperties);
    const copy = subset(graph,roots,kept,file,components,flows);
    let masters = 0;
    for (const node of copy.nodes.values()) if (node.type==='COMPONENT') masters++;
    const {data} = await io.writeDocument('fig',copy,{renderThumbnail:false});
    await write(file,data);
    files.push({name,file,nodes:copy.nodes.size,components:masters,bytes:data.byteLength});
  }
  return {files,flows};
}
