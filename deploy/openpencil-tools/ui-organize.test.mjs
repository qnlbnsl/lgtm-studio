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
  const dir = await mkdtemp(join(tmpdir(),'studio-organize-'));
  t.after(()=>rm(dir,{recursive:true,force:true}));
  const graph = new SceneGraph();
  const [page] = graph.getPages();
  graph.updateNode(page.id,{name:'Components'});
  graph.addPage('Screens');
  const master=graph.createNode('COMPONENT',page.id,{name:'SaveButton · default [abcdef123458]'});
  const second=graph.createNode('FRAME',page.id,{name:busy,width:900,height:600});
  const first=graph.createNode('FRAME',page.id,{name:ready,width:800,height:400});
  const button=graph.createInstance(master.id,first.id);
  setPrototypeLink(graph,button.id,{destinationId:second.id,trigger:'ON_CLICK',navigation:'NAVIGATE'});
  const output=join(dir,'drawings');
  const saved=await migrate(graph,{assets:{mockups:{screens}}},output);
  const parent=node=>saved.getNode(node.parentId);
  const section=parent(saved.getNode(first.id));
  assert.deepEqual([parent(section).name,section.name],['Settings','Profile']);
  assert.equal(parent(saved.getNode(second.id)),section);
  assert.ok(saved.getNode(first.id).x+800<saved.getNode(second.id).x);
  assert.equal(importKey(saved.getNode(master.id)),'abcdef123458');
  assert.equal(saved.getNode(button.id).componentId,master.id);
  assert.equal(listPrototypeLinks(saved,saved.rootId)[0].destinationId,second.id);
  assert.equal(JSON.parse(await readFile(join(output,'inventory.json'))).screens,1);
});
