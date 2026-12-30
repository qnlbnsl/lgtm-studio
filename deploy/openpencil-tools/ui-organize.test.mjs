import assert from 'node:assert/strict';
import { mkdtemp, readFile, rm } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import test from 'node:test';
import { importKey } from './ui-layout.mjs';

let skip = false;
try {
  import.meta.resolve('@open-pencil/core/io');
} catch (error) {
  if (error.code!=='ERR_MODULE_NOT_FOUND') throw error;
  skip = 'Run in the installed OpenPencil workspace.';
}

const screens = [{id:'settings-profile',name:'Profile',states:[
  {name:'signed-in',path:'views/user.html'},
  {name:'busy',path:'views/loading.html'},
]}];
const ready = '/?page=user#/app · signed-in [abcdef123456]';
const busy = '/?page=loading#/app · busy [abcdef123457]';

test('Migration needs exactly one matching sample per state and follows the inventory order',{skip},async()=>{
  const {planScreens} = await import('./ui-organize.mjs');
  const frames = [{name:busy},{name:ready}];
  const plan = planScreens(frames,screens);
  assert.deepEqual(plan.map(item=>item.job.State),['Signed in','Busy']);
  assert.equal(plan[0].node,frames[1]);
  assert.throws(()=>planScreens(frames,screens.concat(screens)),/Ambiguous/);
  assert.throws(()=>planScreens(frames.slice(1),screens),/Missing drawings/);
  assert.throws(()=>planScreens([frames[0],frames[0]],screens),/No unique/);
  assert.throws(()=>planScreens([{name:'Custom'}],screens),/Unrecognized/);
});

test('Migration reopens an ordered screen with the original link and component instance',{skip},async t=>{
  const {SceneGraph,setPrototypeLink,listPrototypeLinks} = await import('@open-pencil/scene-graph');
  const {migrate} = await import('./ui-organize.mjs');
  const {snapshot,snapshots,importedRoot} = await import('./ui-spec.mjs');
  const {BUILTIN_IO_FORMATS,IORegistry} = await import('@open-pencil/core/io');
  const {readFigFile} = await import('@open-pencil/core/io/formats/fig');
  const dir = await mkdtemp(join(tmpdir(),'studio-organize-'));
  t.after(()=>rm(dir,{recursive:true,force:true}));
  const graph = new SceneGraph();
  const [page] = graph.getPages();
  graph.updateNode(page.id,{name:'Components'});
  graph.addPage('Screens');
  const master=graph.createNode('COMPONENT',page.id,{name:'SaveButton · default [abcdef123458]'});
  const extra=graph.createNode('COMPONENT',page.id,{name:'SaveButton · compact [abcdef123459]',width:83.4});
  const second=graph.createNode('FRAME',page.id,{name:busy,width:900,height:600});
  const first=graph.createNode('FRAME',page.id,{name:ready,width:800,height:400});
  const button=graph.createInstance(master.id,first.id);
  setPrototypeLink(graph,button.id,{destinationId:second.id,trigger:'ON_CLICK',navigation:'NAVIGATE'});
  const output=join(dir,'drawings');
  // Match the real import. Proofs come from the reopened file on disk.
  const {data}=await new IORegistry(BUILTIN_IO_FORMATS).writeDocument('fig',graph,{renderThumbnail:false});
  const original=await readFigFile(new Blob([data]),{populate:'all'});
  const guards=[master,first,second,extra].map(n=>[n.id,snapshot(original,original.getNode(n.id))]);
  const saved=await migrate(original,{assets:{mockups:{screens}}},output);
  const parent=node=>saved.getNode(node.parentId);
  const section=parent(saved.getNode(first.id));
  assert.deepEqual([parent(section).name,section.name],['Settings','Profile']);
  assert.equal(parent(saved.getNode(second.id)),section);
  assert.ok(saved.getNode(first.id).x+800<saved.getNode(second.id).x);
  assert.equal(importKey(saved.getNode(master.id)),'abcdef123458');
  assert.equal(saved.getNode(button.id).componentId,master.id);
  assert.equal(listPrototypeLinks(saved,saved.rootId)[0].destinationId,second.id);
  assert.equal(JSON.parse(await readFile(join(output,'inventory.json'))).screens,1);
  for (const [id,guard] of guards) {
    const node=saved.getNode(id);
    const job={Node:id,Kind:node.type==='COMPONENT'?'component':'screen',Key:importKey(node)+'1234'};
    assert.equal(importedRoot(saved,{...job,Action:'capture'}),node);
    if (job.Kind==='screen') assert.equal(importedRoot(saved,{...job,Action:'flow'}),node);
    assert.ok(snapshots(saved,node).includes(guard),node.name+' lost the previous edit guard');
    for (const change of [{x:node.x+10},{name:'Owner edit'},{width:node.width+1}]) {
      assert.ok(!snapshots(saved,{...node,...change}).includes(guard),'Owner edit lost its protection');
    }
  }
  saved.updateNode(master.id,{x:1000,name:'New master name'});
  assert.ok(!snapshots(saved,saved.getNode(master.id)).includes(guards[0][1]));
  assert.ok(snapshots(saved,saved.getNode(first.id)).includes(guards[1][1]));
  saved.updateNode(button.id,{name:'My change'});
  assert.ok(!snapshots(saved,saved.getNode(first.id)).includes(guards[1][1]));
});
