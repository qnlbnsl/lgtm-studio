import assert from 'node:assert/strict';
import { SceneGraph } from '@open-pencil/scene-graph';
import { setLayerOverride } from '@open-pencil/scene-graph/instances';
import { BUILTIN_IO_FORMATS, IORegistry } from '@open-pencil/core/io';
import { readFigFile } from '@open-pencil/core/io/formats/fig';
import { openDrawingReader } from './ui-read.mjs';
import { readRecords, changedRecords } from './ui-records.mjs';
import { editDrawing, verifyEdits, verifyUsers } from './ui-write.mjs';

const encode = async graph => (await new IORegistry(BUILTIN_IO_FORMATS).writeDocument('fig',graph,{ renderThumbnail:false })).data;
const decode = data => readFigFile(new Blob([data]),{populate:'all'});
const records = async data => readRecords(await new Blob([data]).arrayBuffer());

export async function verifyDrawingWriter() {
  const source = new SceneGraph(), page = source.getPages()[0];
  const board = source.createNode('SECTION',page.id,{ name:'Section' });
  const frames = ['A','B','C','D','E'].map(name => source.createNode('FRAME',board.id,{ name }));
  const other = source.createNode('SECTION',page.id,{ name:'Other' });
  source.createNode('FRAME',other.id,{name:'F'});
  const keep = source.createNode('RECTANGLE',frames[4].id);
  const bytes = await encode(source);
  const job = {Action:'capture',Kind:'screen',Node:frames[0].id,Masters:{},Key:'a'};
  const reader = openDrawingReader(bytes);
  await assert.rejects(editDrawing(reader,[job],graph=>{
    graph.createNode('RECTANGLE',job.Node,{},keep.id);
    return {changed:true,edits:[{id:job.Node}]};
  }),/collides/);
  await assert.rejects(editDrawing(reader,[job],graph=>{
    graph.updateNode(frames[4].id,{opacity:0.4});
    return {changed:true,edits:[{id:job.Node}]};
  }),/outside this edit/);
  assert(reader.matches(bytes));
  const result = await editDrawing(reader,[job],async graph => {
    assert(!graph.getNode(keep.id));
    const appended = graph.createNode('FRAME',board.id,{name:'New'});
    graph.reparentNode(frames[0].id,other.id);
    return {changed:true,edits:[{id:job.Node},{id:appended.id}]};
  });
  const next = await decode(result.data);
  const before = await records(bytes), after = await records(result.data);
  const order = (graph,parent) => graph.getChildren(parent.id).map(n=>n.name);
  assert.deepEqual(order(next,board),['B','C','D','E','New']);
  assert.deepEqual(order(next,other),['F','A']);
  assert.equal(changedRecords(before,after)?.size,2);
  for (const parent of [board,other]) {
    const ids = next.getNode(parent.id).childIds;
    assert.equal(new Set(ids.map(id=>after.all.get(id).parentIndex.position)).size,ids.length);
  }
  const removed = await editDrawing(openDrawingReader(result.data),[job],async graph => {
    graph.deleteNode(job.Node);
    return {changed:true,edits:[{id:job.Node}]};
  });
  const saved = await decode(removed.data);
  assert.deepEqual(order(saved,board),order(next,board));
  assert.deepEqual(order(saved,other),['F']);
  assert.deepEqual([...changedRecords(after,await records(removed.data))],[job.Node]);
  await nested();
  await resizedStack();
}

async function nested() {
  const source = new SceneGraph(), library = source.getPages()[0];
  const icon = source.createNode('COMPONENT',library.id,{name:'Icon',width:25,height:25});
  const shape = source.createNode('RECTANGLE',icon.id,{name:'Mark',width:20,height:20});
  const button = source.createNode('COMPONENT',library.id,{name:'Button',width:100,height:50});
  source.createInstance(icon.id,button.id);
  const screens = ['A','B','C'].map(name=>source.createNode('FRAME',source.addPage(name).id,{name}));
  const users = screens.map(frame=>source.createInstance(button.id,frame.id).id);
  users.push(source.createInstance(button.id,library.id).id);
  const child = (graph,user) => graph.getChildren(graph.getChildren(user)[0].id)[0];
  const local = child(source,users[0]);
  source.updateNode(local.id,{opacity:0.35});
  setLayerOverride(source,local,'opacity',0.35);
  const unrelated = source.createNode('FRAME',screens[1].parentId,{name:'Unrelated'});
  const spare = source.createNode('RECTANGLE',unrelated.id);
  const input = await encode(source), reader = openDrawingReader(input);
  const jobs = [{Action:'capture',Kind:'component',Node:icon.id,Masters:{},Key:'icon'}];
  const edit = graph => {
    assert(!graph.getNode(spare.id) && !graph.getNode(users[0]));
    graph.updateNode(shape.id,{opacity:0.6,width:15});
    graph.createNode('RECTANGLE',icon.id,{name:'Dot',width:5,height:5});
    return {changed:true,edits:[{id:icon.id}]};
  };
  let groups = 0;
  await assert.rejects(editDrawing(reader,jobs,edit,{groupSize:1,progress() { throw Error('Interrupted'); }}),/Interrupted/);
  assert(reader.matches(input));
  const result = await editDrawing(reader,jobs,edit,{groupSize:1,progress() { groups++; }});
  assert.equal(groups,4);
  const checked = await verifyEdits(openDrawingReader(result.data),result.proof,jobs);
  assert.deepEqual(checked.unchanged,[unrelated.id]);
  const saved = await decode(result.data);
  assert.deepEqual(users.map(id=>Math.round(child(saved,id).opacity*100)),[35,60,60,60]);
  assert.deepEqual(users.map(id=>child(saved,id).width),[15,15,15,15]);
  for (const id of users) assert.deepEqual(saved.getChildren(saved.getChildren(id)[0].id).map(n=>n.name),['Mark','Dot']);
  saved.updateNode(child(saved,users[1]).id,{opacity:0.15});
  assert.throws(()=>verifyUsers(saved,users),/differs from its component/);
  const changed = changedRecords(await records(input),await records(result.data));
  assert(changed && !changed.has(spare.id) && !changed.has(unrelated.id));
  await assert.rejects(verifyEdits(reader,result.proof,jobs),/candidate changed/);
  // Even a candidate identified by its own digest is incomplete when it
  // still carries the previous effective geometry.
  await assert.rejects(verifyEdits(reader,{...result.proof,digest:reader.digest},jobs),/geometry/);
}

async function resizedStack() {
  const source = new SceneGraph(), page = source.getPages()[0];
  const button = source.createNode('COMPONENT',page.id,{name:'Button',width:110,height:40});
  const screen = source.createNode('FRAME',page.id,{name:'Screen',width:540,height:700});
  const stack = source.createNode('FRAME',screen.id,{layoutMode:'VERTICAL',
    primaryAxisSizing:'HUG',counterAxisSizing:'FIXED',width:110,height:60});
  const user = source.createInstance(button.id,stack.id);
  const sibling = source.createNode('RECTANGLE',stack.id,{y:40,width:110,height:20});
  const unrelated = source.createNode('RECTANGLE',screen.id,{x:400,y:200});
  const input = await encode(source);
  const jobs = [{Action:'capture',Kind:'component',Node:button.id,Masters:{},Key:'button'}];
  const result = await editDrawing(openDrawingReader(input),jobs,graph=>{
    graph.updateNode(button.id,{height:60});
    return {changed:true,edits:[{id:button.id}]};
  });
  const next = await decode(result.data);
  assert.equal(next.getNode(user.id).height,60);
  assert.equal(next.getNode(sibling.id).y,60);
  assert.equal(next.getNode(stack.id).height,80);
  assert(!changedRecords(await records(input),await records(result.data)).has(unrelated.id));
  const checked = await verifyEdits(openDrawingReader(result.data),result.proof,jobs);
  assert(checked.moved[screen.id]);
  // The expanded stack was verified independently. The complete screen
  // was only opened to compare its guard, never to resync unrelated users.
  assert(result.proof.branches.some(p=>p.branches.includes(stack.id)));
  assert(result.proof.groups.some(p=>p.guardOnly && p.ids.includes(screen.id)));
  next.updateNode(sibling.id,{y:40});
  const wrong = openDrawingReader(await encode(next));
  await assert.rejects(verifyEdits(wrong,{...result.proof,digest:wrong.digest},jobs),/geometry/);
}
