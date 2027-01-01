// A drawing of which only the needed pages are loaded. The layers of a page are the same, whatever else is loaded.
import { readFigFile, populateFigPage } from '@open-pencil/core/io/formats/fig';
import { SceneGraph, rawPrototypeInteractions, spellPrototypeGuid } from '@open-pencil/scene-graph';
import { loadReaderVariants } from '../core/dist/kiwi/fig/session/document-state.js';
import { serializeSceneGraph } from '../core/dist/kiwi/fig/parse/transfer.js';
import { readRecords } from './ui-records.mjs';
import { importKey, matchesImport, placingPages } from './ui-layout.mjs';

export async function openPages(bytes) {
  if (!bytes) return pages(new SceneGraph());
  return pages(await readFigFile(new Blob([bytes]),{ populate:'none' }),readRecords(bytes));
}

function pages(graph,records) {
  const loaded = new Set();
  const page = id => {
    if (!records.all.has(id) || loaded.has(id)) return;
    populateFigPage(graph,id);
    loaded.add(id);
    // A large page leaves as much garbage as data, and the next one would add to it.
    if (process.memoryUsage.rss()>2e9) Bun.gc(true);
  };
  const layers = ids => { for (const id of ids) page(records.pageOf(id)); };
  const components = ids => {
    const missing = ids.filter(id => records.all.get(id)?.type==='SYMBOL' && !graph.getNode(id));
    if (missing.length) loadReaderVariants(graph,missing);
  };
  return {
    graph,records,loaded,
    exists:id => !!graph.getNode(id) || !!records?.all.has(id),
    page,
    // A proof and a check read the pages behind the links as well.
    loadRoots(ids) {
      if (!records) return;
      layers(ids);
      layers(ids.flatMap(id => graph.getNode(id) ? destinations(graph,graph.getNode(id)) : []));
    },
    /** Loads what the jobs read or change. */
    loadJobs(jobs) {
      if (!records) return;
      const roots = [...records.roots.values()];
      components(jobs.flatMap(j => Object.values(j.Masters)));
      for (const job of jobs) {
        layers([job.Node]);
        if (job.Action==='flow') layers(job.Flow.links.map(l => job.Targets?.[l.destination_key]));
        if (job.Action!=='capture') continue;
        const found = roots.filter(r => r.id===job.Node || matchesImport(r,job.Key));
        layers(found.map(r => r.id));
        // A component that is drawn again changes every page that places it.
        if (job.Kind==='component' && found.length) records.usePages(found.map(r => r.id)).forEach(page);
        if (!found.some(importKey)) placingPages(records.pages,roots,job).forEach(page);
      }
    },
  };
}

// The tool's own list of links leaves out a destination that is not loaded.
const targets = node => rawPrototypeInteractions(node).flatMap(i => i.actions ?? []).map(a => spellPrototypeGuid(a.transitionNodeID));
const destinations = (graph,node) => [...targets(node),...graph.getChildren(node.id).flatMap(child => destinations(graph,child))];

// The layers that a check or a picture of these roots reads, with the objects that they share.
export function partOf(graph,ids) {
  const nodes = new Map();
  // A page or a section has only the parts that are needed.
  const shallow = id => {
    for (let n=graph.getNode(id); n && !nodes.has(n.id); n=graph.getNode(n.parentId)) nodes.set(n.id,{ ...n,childIds:[] });
  };
  const whole = new Set(), names = id => {
    const n = graph.getNode(id);
    if (!n || n.id===graph.rootId) return;
    if (n.type==='COMPONENT' || n.type==='COMPONENT_SET') tree(n); else shallow(id);
  };
  function visit(value) {
    if (typeof value==='string') names(value);
    else if (value instanceof Map) value.forEach((v,k) => { visit(k); visit(v); });
    else if (Array.isArray(value)) value.forEach(visit);
    else if (value && typeof value==='object' && !ArrayBuffer.isView(value)) Object.values(value).forEach(visit);
  }
  function tree(node) {
    if (whole.has(node.id)) return;
    whole.add(node.id);
    shallow(node.parentId);
    nodes.set(node.id,node);
    const { childIds,parentId,...fields } = node;
    visit(fields);
    targets(node).forEach(shallow);
    graph.getChildren(node.id).forEach(tree);
  }
  for (const id of ids) if (graph.getNode(id)) tree(graph.getNode(id));
  for (const n of graph.nodes.values()) if (n.sharedStyleType) tree(n);
  for (const [id,n] of nodes) if (!whole.has(id)) n.childIds = graph.getNode(id).childIds.filter(child => nodes.has(child));
  const order = [...graph.nodes.keys()].filter(id => nodes.has(id));
  return serializeSceneGraph(Object.assign(new SceneGraph(),{ rootId:graph.rootId,nodes:new Map(order.map(id => [id,nodes.get(id)])),
    images:graph.images,variables:graph.variables,variableCollections:graph.variableCollections,
    instanceIndex:new Map([...graph.instanceIndex].flatMap(([id,of]) => { const kept=[...of].filter(i => nodes.has(i)); return kept.length ? [[id,kept]] : []; })),
    figKiwiVersion:graph.figKiwiVersion,figSchemaDeflated:graph.figSchemaDeflated,documentColorSpace:graph.documentColorSpace,
    documentKind:graph.documentKind,enabledLibraries:graph.enabledLibraries }));
}
