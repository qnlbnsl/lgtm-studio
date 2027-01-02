import assert from 'node:assert/strict';
import { SceneGraph, setPrototypeLink } from '@open-pencil/scene-graph';
import { setLayerOverride } from '@open-pencil/scene-graph/instances';
import { BUILTIN_IO_FORMATS, IORegistry } from '@open-pencil/core/io';
import { readFigFile } from '@open-pencil/core/io/formats/fig';
import { openDrawingReader } from './ui-read.mjs';
import { readRecords, changedRecords, knownRoots } from './ui-records.mjs';
import { draw } from './ui-import.mjs';
import { checkedRoots, snapshot } from './ui-spec.mjs';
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
  const added = new SceneGraph(), sheet = added.getPages()[0];
  const home = added.createNode('FRAME',sheet.id);
  // An omitted layer and a loose layout placeholder both retain their links.
  for (const owner of [home,sheet]) {
    const click = added.createNode('RECTANGLE',owner.id);
    const target = added.createNode('FRAME',sheet.id);
    setPrototypeLink(added,click.id,{destinationId:target.id});
    await assert.rejects(editDrawing(openDrawingReader(await encode(added)),[{...job,Node:target.id}],graph=>{
      graph.deleteNode(target.id);
      return {changed:true,edits:[{id:target.id}]};
    }),/would break/);
  }
  await nested();
  await resizedStack();
  await resizedStack(true);
  await guardedScreen();
  await guardedScreen(true);
  await fractional();
  await resizedMaster();
  for (const container of ['FRAME','COMPONENT_SET','SECTION']) await grouped(container);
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

async function resizedStack(selected=false) {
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
  if (selected) jobs.push({Action:'capture',Kind:'screen',Node:screen.id,Masters:{},Key:'screen'});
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
  if (!selected) {
    assert(result.proof.branches.some(p=>p.branches.includes(stack.id)));
    assert(result.proof.groups.some(p=>p.guardOnly && p.ids.includes(screen.id)));
  }
  next.updateNode(sibling.id,{y:40});
  const wrong = openDrawingReader(await encode(next));
  await assert.rejects(verifyEdits(wrong,{...result.proof,digest:wrong.digest},jobs),/geometry/);
}

async function resizedMaster() {
  const source = new SceneGraph(), page = source.getPages()[0];
  const icon = source.createNode('COMPONENT',page.id,{width:30,height:20});
  const button = source.createNode('COMPONENT',page.id,{layoutMode:'VERTICAL',
    primaryAxisSizing:'HUG',counterAxisSizing:'FIXED',width:110,height:40});
  source.createInstance(icon.id,button.id);
  const label = source.createNode('RECTANGLE',button.id,{y:20,width:100,height:20});
  const screen = source.createNode('FRAME',page.id);
  const user = source.createInstance(button.id,screen.id);
  const jobs = [{Action:'capture',Kind:'component',Node:icon.id,Masters:{},Key:'icon'}];
  const result = await editDrawing(openDrawingReader(await encode(source)),jobs,graph=>{
    graph.updateNode(icon.id,{height:30});
    return {changed:true,edits:[{id:icon.id}]};
  });
  const saved = await decode(result.data);
  assert.equal(saved.getNode(label.id).y,30);
  assert.equal(saved.getNode(button.id).height,50);
  assert.equal(saved.getNode(user.id).height,50);
  assert.equal(saved.getChildren(user.id)[1].y,30);
  await verifyEdits(openDrawingReader(result.data),result.proof,jobs);
}

async function grouped(type) {
  const source = new SceneGraph(), page = source.getPages()[0];
  const button = source.createNode('COMPONENT',page.id,{width:50,height:30});
  const folder = source.createNode(type,page.id);
  const holder = type==='SECTION' ? source.createNode(type,folder.id) : folder;
  const card = source.createNode('COMPONENT',holder.id,{name:'State=Default'});
  source.createInstance(button.id,card.id);
  const screen = source.createNode('FRAME',page.id);
  const user = source.createInstance(card.id,screen.id);
  const jobs = [{Action:'capture',Kind:'component',Node:button.id,Masters:{},Key:'button'}];
  const result = await editDrawing(openDrawingReader(await encode(source)),jobs,graph=>{
    graph.updateNode(button.id,{width:65});
    return {changed:true,edits:[{id:button.id}]};
  });
  const saved = await decode(result.data);
  assert.equal(saved.getNode(folder.id).type,type);
  assert.equal(saved.getChildren(user.id)[0].width,65);
  const after = openDrawingReader(result.data);
  await verifyEdits(after,result.proof,jobs);
  const nestedJobs = [{...jobs[0],Node:card.id,Key:'card',Masters:{button:button.id}}];
  const direct = await editDrawing(after,nestedJobs,graph=>{
    graph.updateNode(card.id,{width:120});
    return {changed:true,edits:[{id:card.id}]};
  });
  const final = await decode(direct.data);
  assert.equal(final.getNode(user.id).width,120);
  assert.equal(final.getNode(card.id).parentId,holder.id);
  assert.deepEqual(knownRoots(await records(direct.data),new Set()).sort(),[...checkedRoots(final).keys()].sort());
  await verifyEdits(openDrawingReader(direct.data),direct.proof,nestedJobs);
}

async function guardedScreen(recapture=false) {
  const source = new SceneGraph(), page = source.getPages()[0];
  const screen = source.createNode('FRAME',page.id,{pluginData:[{pluginId:'lgtm-studio',key:'item',value:'screen'}]});
  const inner = source.createNode('FRAME',screen.id);
  const button = source.createNode('COMPONENT',inner.id,{width:80});
  const input = await encode(source), before = await decode(input);
  const prior = snapshot(before,before.getNode(screen.id));
  if (recapture) {
    const job = {Action:'capture',Kind:'screen',Node:screen.id,Masters:{},Key:'screen',Snapshot:prior,
      Capture:{spec:{t:'frame',name:'Screen',x:0,y:0,w:200,h:100},script:{}}};
    const result = await draw(before,job,[job],id=>!!before.getNode(id));
    assert(result.edits?.[0]?.preserved);
    assert(before.getNode(button.id));
    return;
  }
  const jobs = [{Action:'capture',Kind:'component',Node:button.id,Masters:{},Key:'button'}];
  const result = await editDrawing(openDrawingReader(input),jobs,graph=>{
    graph.updateNode(button.id,{width:95});
    return {changed:true,edits:[{id:button.id}]};
  });
  const saved = await decode(result.data);
  const checked = await verifyEdits(openDrawingReader(result.data),result.proof,jobs);
  assert(checked.moved?.[screen.id]?.includes(prior));
  assert.equal(checked.moved[screen.id].at(-1),snapshot(saved,saved.getNode(screen.id)));
  assert(!checked.unchanged.includes(screen.id));
}

async function fractional() {
  const source = new SceneGraph(), page = source.getPages()[0];
  const library = source.createNode('FRAME',page.id,{layoutMode:'HORIZONTAL'});
  const button = source.createNode('COMPONENT',library.id,{width:80.4});
  const jobs = [{Action:'capture',Kind:'component',Node:button.id,Masters:{},Key:'button'}];
  const result = await editDrawing(openDrawingReader(await encode(source)),jobs,graph=>{
    graph.updateNode(button.id,{width:80.4,opacity:0.5});
    return {changed:true,edits:[{id:button.id}]};
  });
  await verifyEdits(openDrawingReader(result.data),result.proof,jobs);
}
