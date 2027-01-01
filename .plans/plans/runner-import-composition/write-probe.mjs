// Synthetic experiments only. The incomplete writes deliberately omit required inputs.
// All files live in process memory. Never pass a user document to these experiments.
import assert from 'node:assert/strict';
import { SceneGraph } from '@open-pencil/scene-graph';
import { readFigFile } from '@open-pencil/core/io/formats/fig';
import { BUILTIN_IO_FORMATS, IORegistry } from '@open-pencil/core/io';
import { setLayerOverride } from '@open-pencil/scene-graph/instances';
import { loadReaderVariants } from '../core/dist/kiwi/fig/session/document-state.js';
import { figArchive } from '../core/dist/kiwi/fig/session/archive/access.js';
import { snapshot, checkProofs } from './ui-spec.mjs';
import { readRecords, changedRecords } from './ui-records.mjs';

const io = new IORegistry(BUILTIN_IO_FORMATS);
async function save(graph) {
  const {data} = await io.writeDocument('fig',graph,{renderThumbnail:false});
  return new Blob([data]);
}
const open = (file, populate = 'all') => readFigFile(file,{populate});

async function nestedEdit() {
  const graph = new SceneGraph();
  const canvas = graph.getPages()[0].id;
  const icon = graph.createNode('COMPONENT', canvas, {name:'Icon',width:25,height:25});
  const mark = graph.createNode('RECTANGLE', icon.id, {name:'Mark',width:20,height:20});
  const button = graph.createNode('COMPONENT', canvas, {name:'Button',width:100,height:50});
  const nested = graph.createInstance(icon.id, button.id);
  const screens = ['A','B','C'].map(name => graph.createNode('FRAME',graph.addPage(name).id,{name}));
  const users = screens.map(r => graph.createInstance(button.id, r.id).id);
  const inner = (g,id) => g.getChildren(g.getChildren(id)[0].id)[0];
  const local = inner(graph, users[0]);
  graph.updateNode(local.id,{opacity:0.35});
  setLayerOverride(graph,local,'opacity',0.35);
  const original = await save(graph);
  async function edit(selected) {
    const g = await open(original, selected ? 'none' : 'all');
    if (selected) {
      assert.ok(loadReaderVariants(g,[icon.id,nested.id,...selected]));
      // Fault injection. Simulate a writer that incorrectly assumes its user list is complete.
      figArchive(g).componentPages = async () => [];
    }
    g.updateNode(mark.id,{width:15});
    g.syncInstances(icon.id);
    const saved = await save(g);
    const reopened = await open(saved);
    const prove = checkProofs(reopened, () => []);
    return {
      widths:users.map(id => inner(reopened,id).width),
      opacity:users.map(id => Math.round(inner(reopened,id).opacity*100)),
      proofs:screens.map(r => prove(reopened.getNode(r.id)).proof),
      snapshots:screens.map(r => snapshot(reopened,reopened.getNode(r.id)))
    };
  }
  const full = await edit(null), complete = await edit(users), broken = await edit(users.slice(0,1));
  assert.deepEqual(full.widths,[15,15,15]);
  assert.deepEqual(full.opacity,[35,100,100]);
  assert.deepEqual(complete,full);
  assert.deepEqual(broken.widths,[15,20,20]);
  assert.ok(full.proofs.every(Boolean));
  console.log('Incomplete write',broken.widths,'expected',full.widths,
    'same proofs',broken.proofs.every((p,i)=>p===full.proofs[i]),
    'same snapshots',broken.snapshots.every((s,i)=>s===full.snapshots[i]));
}

async function siblingOrder() {
  const graph = new SceneGraph();
  const section = graph.createNode('SECTION',graph.getPages()[0].id,{name:'Group'});
  const frames = ['A','B','C','D','E'].map((name,i) =>
    graph.createNode('FRAME',section.id,{name,x:i*110,width:100}));
  const file = await save(graph);
  const before = readRecords(await file.arrayBuffer());
  for (const sparse of [false,true]) {
    const g = await open(file,sparse ? 'none' : 'all');
    if (sparse) assert.ok(loadReaderVariants(g,[frames[0].id]));
    g.createNode('FRAME',section.id,{name:'New',x:550,width:100});
    const result = await save(g);
    const after = readRecords(await result.arrayBuffer());
    const children = (await open(result)).getChildren(section.id);
    const keys = children.map(n => after.all.get(n.id).parentIndex.position);
    const order = children.map(n => n.name).join(' ');
    if (!sparse) assert.equal(order,'A B C D E New');
    console.log(sparse ? 'Partial' : 'Full',order,'unique keys',new Set(keys).size,
      'children',keys.length,'changed records',changedRecords(before,after)?.size);
  }
}
await nestedEdit();
await siblingOrder();
