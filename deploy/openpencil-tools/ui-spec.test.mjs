import assert from 'node:assert/strict';
import test from 'node:test';
import { renderSpec, snapshot, replaceTree } from './ui-spec.mjs';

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
