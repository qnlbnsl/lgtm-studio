import assert from 'node:assert/strict';
import test from 'node:test';
import { flowSource, importedRoot, renderSpec, snapshot, replaceTree } from './ui-spec.mjs';

const frame = { t:'frame',name:'button',x:0,y:0,w:100,h:20 };
const job = { Key:'1234',Name:'button',Kind:'component',Capture:{
  script:{defaults:[{property:'Label',value:'Save'}]},
  spec:{ ...frame,children:[{...frame,t:'text',text:'Old',prop:'Label',font:'Inter',size:12,weight:400,lh:14,color:'#fff'}] }
}};
test('A master default is separate from a deliberately empty instance label',()=>{
  assert.match(renderSpec(job,new Map()).jsx,/^<Component .*\n<Text .*property\("Label", "Save"\)/);
  const screen = { ...job,Kind:'screen',Capture:{
    script:{ instances:[{key:'k',overrides:[{property:'Label'}]}] },
    spec:{ ...frame,children:[{...frame,t:'instance',of:'k',text:{Label:''}}] }
  }};
  const out = renderSpec(screen,new Map([['k','Button']]));
  assert.match(out.jsx,/Label=\{""\}/);
  assert.deepEqual(out.placements,['k']);
  assert.throws(()=>renderSpec(screen,new Map()));
  assert.throws(()=>renderSpec({...job,Capture:{script:{},spec:{...frame,t:'svg',markup:'<svg onload="boom"></svg>'}}},new Map()));
});
test('A repeated import keeps linked identities and detects nested editor changes',()=>{
  const nodes = new Map();
  for (const [id,parentId,childIds] of [['page',null,['a','b']],['a','page',['c']],['b','page',['d']],['c','a',[]],['d','b',[]]]) {
    nodes.set(id,{id,parentId,childIds,type:childIds.length?'FRAME':'INSTANCE',name:id});
  }
  const g={nodes,getNode:id=>nodes.get(id),getChildren:id=>nodes.get(id).childIds.map(i=>nodes.get(i)),
    updateNode:(id,props)=>Object.assign(nodes.get(id),props)};
  const first = snapshot(g,nodes.get('a'));
  nodes.get('c').name='edited';
  assert.notEqual(snapshot(g,nodes.get('a')),first);
  replaceTree(g,nodes.get('a'),nodes.get('b'),{c:'target'});
  assert.deepEqual(nodes.get('page').childIds,['a']);
  assert.equal(nodes.get('c').name,'d');
  assert.equal(nodes.size,3);
});

test('An inserted sibling retains the linked instance and remaps references',()=>{
  const nodes = new Map();
  function add(id,parentId,type,name,props={}) {
    const n={id,parentId,type,name,childIds:[],...props};
    nodes.set(id,n);
    nodes.get(parentId)?.childIds.push(id);
    return n;
  }
  const graph={nodes,getNode:id=>nodes.get(id),getChildren:id=>nodes.get(id).childIds.map(i=>nodes.get(i)),
    updateNode:(id,props)=>Object.assign(nodes.get(id),props)};
  add('page',null,'CANVAS','Page');
  const old=add('a','page','FRAME','Screen');
  add('c','a','INSTANCE','Button',{componentId:'m'});
  const first=snapshot(graph,old);
  nodes.set('c',{componentId:'m',...nodes.get('c'),source:{fig:{rawNodeFields:{untouched:true}}}});
  assert.equal(snapshot(graph,old),first);
  const fresh=add('b','page','FRAME','Screen');
  add('insert','b','FRAME','Title');
  add('d','b','INSTANCE','Button',{componentId:'m'});
  add('text','d','TEXT','Label',{sourceNodeId:'d'});
  replaceTree(graph,old,fresh,{c:'target'});
  assert.deepEqual(old.childIds,['insert','c']);
  assert.equal(nodes.get('text').parentId,'c');
  assert.equal(nodes.get('text').sourceNodeId,'c');
  assert.equal(nodes.get('c').componentId,'m');
  assert.equal(nodes.get('insert').parentId,'a');
  assert.ok(!nodes.has('d') && !nodes.has('b'));
});

test('A nested displacement fails placement even at the correct root size',async()=>{
  const {placementMatches}=await import('./ui-spec.mjs');
  const root={type:'FRAME',width:100,height:20};
  const child={...root,x:0,y:0};
  const graph={getChildren:n=>n==='root'?[child]:[]};
  root.id='root';
  const screen={Kind:'screen',Capture:{spec:{...frame,children:[frame]}}};
  assert.ok(placementMatches(graph,root,screen));
  child.x=2;
  assert.ok(!placementMatches(graph,root,screen));
});

test('Removing a flow after recreating its master still requires the original screen',()=>{
  const graph={getChildren:()=>[{type:'INSTANCE',id:'old',componentId:'deleted'}]};
  const job={Masters:{button:'new'},Flow:{instance_id:'old'}};
  assert.equal(flowSource(graph,{},job),false);
  job.Flow.remove=true;
  assert.equal(flowSource(graph,{},job),true);
  job.Flow.instance_id='outside';
  assert.equal(flowSource(graph,{},job),false);
});

test('An inherited master edit is independent of instance overrides and placement',()=>{
  const label={id:'l',type:'TEXT',text:'Save'};
  const instance={id:'i',type:'INSTANCE',componentId:'m',childIds:['l'],overrides:{Label:''},x:0};
  const graph={getChildren:id=>id==='i'?[label]:[]};
  const hash=()=>snapshot(graph,instance);
  const initial=hash();
  label.text='Send';
  instance.childIds=['expanded'];
  assert.equal(hash(),initial);
  instance.overrides.Label='Go';
  assert.notEqual(hash(),initial);
  instance.overrides.Label='';
  instance.x=5;
  assert.notEqual(hash(),initial);
  instance.x=0;
  instance.componentId='other';
  assert.notEqual(hash(),initial);
});

test('Reopened override maps protect edits independently of generated child IDs',()=>{
  const fields = new Map([['text',''],['fills',[]]]);
  const instance = {id:'i',type:'INSTANCE',componentId:'button',
    instanceOverrides:{self:new Map(),descendants:new Map([['generated',fields]])}};
  const graph = {getNode:()=>({componentId:'master-label'})};
  const hash = ()=>snapshot(graph,instance);
  const original = hash();
  fields.set('text','Owner label');
  assert.notEqual(hash(),original);
  fields.set('text','');
  instance.instanceOverrides.descendants = new Map([['reopened',fields]]);
  assert.equal(hash(),original);
  fields.set('fills',[{color:'red'}]);
  assert.notEqual(hash(),original);
});

test('A lost reply adopts only a unique top-level layer with the right key and kind',()=>{
  const job={Action:'capture',Kind:'screen',Key:'abcdefgh1234rest',Name:'Home'};
  const nodes=new Map([['page',{type:'CANVAS'}]]);
  const graph={nodes,getNode:id=>nodes.get(id)};
  const frame={type:'FRAME',name:'Home [abcdefgh1234]',parentId:'page'};
  nodes.set('nested',{...frame,parentId:'container'});
  nodes.set('master',{...frame,type:'COMPONENT'});
  assert.equal(importedRoot(graph,job),undefined);
  nodes.set('unrelated',{...frame,name:'Other [abcdef123456]'});
  job.Node='unrelated';
  assert.equal(importedRoot(graph,job),undefined);
  nodes.set('saved',frame);
  assert.equal(importedRoot(graph,job),frame);
  nodes.set('copy',{...frame});
  assert.throws(()=>importedRoot(graph,job));
});
