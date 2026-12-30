import assert from 'node:assert/strict';
import test from 'node:test';
import { importKey, importName, matchesImport, placeImport } from './ui-layout.mjs';
import { checkedRoots, importedRoot, placingRoots, snapshot } from './ui-spec.mjs';

function drawing() {
  const nodes = new Map();
  const graph = {
    nodes,
    getNode: id => nodes.get(id),
    getChildren: id => nodes.get(id).childIds.map(child=>nodes.get(child)),
    getPages: () => [...nodes.values()].filter(n=>n.type==='CANVAS'),
    updateNode: (id,props) => Object.assign(nodes.get(id),props),
    createNode(type,parentId,props={}) {
      const node = {id:String(nodes.size+1),type,parentId,childIds:[],x:0,y:0,width:100,height:60,...props};
      nodes.set(node.id,node);
      nodes.get(parentId)?.childIds.push(node.id);
      return node;
    },
    reparentNode(id,parentId) {
      const node = nodes.get(id), parent = nodes.get(node.parentId);
      parent.childIds = parent.childIds.filter(child=>child!==id);
      node.parentId = parentId;
      nodes.get(parentId).childIds.push(id);
    },
    addPage: name => graph.createNode('CANVAS',null,{name}),
  };
  const first = graph.addPage('Page 1');
  function draw(job,props) {
    const root = graph.createNode(job.Kind==='component'?'COMPONENT':'FRAME',first.id,props);
    return placeImport(graph,root,job);
  }
  return {graph,draw,first,parent:n=>nodes.get(n.parentId)};
}

const screen = {Action:'capture',Kind:'screen',Key:'abc1234567890',GroupKey:'orders',Area:'Commerce',
  Name:'/orders/123?item=456 [abc123456789]',Screen:'Orders',State:'Pending'};
const component = {Kind:'component',Key:'button',Name:'Button',State:'Default'};

test('Screen states share a named section while unrelated screens and areas stay apart',()=>{
  const {draw,graph,parent} = drawing();
  const one = draw(screen);
  const second = {...screen,Key:'abc1234567891',State:'Paid'};
  const two = draw(second);
  const third = draw({...screen,Key:'third',GroupKey:'other',Screen:'Basket'});
  const fourth = draw({...screen,Key:'fourth',GroupKey:'profile',Screen:'Profile',Area:'Settings'});
  const section = parent(one);
  assert.equal(section.type,'SECTION');
  assert.deepEqual([parent(section).name,section.name,one.name,two.name],['Commerce','Orders','Pending','Paid']);
  assert.equal(parent(two),section);
  assert.equal(one.y,two.y);
  assert.ok(one.x+one.width < two.x && two.x+two.width < section.width);
  assert.ok(parent(third).y > section.y+section.height);
  assert.equal(parent(parent(fourth)).name,'Settings');
  assert.equal(importKey(one),screen.Key);
  assert.equal(importedRoot(graph,{...second,Node:one.id}),two);
  assert.equal(importedRoot(graph,{...screen,Node:two.id}),one);
  const owner = graph.createNode('FRAME',section.id,{name:one.name});
  assert.equal(importedRoot(graph,{...screen,Key:'missing'}),undefined);
  assert.equal(importKey(owner),undefined);
});

test('A migration is idempotent, and new captures respect owner moves and names',()=>{
  const {draw,graph,parent} = drawing();
  const one = draw(screen);
  const original = snapshot(graph,one);
  const section = parent(one), page = parent(section);
  graph.updateNode(page.id,{name:'My page'});
  graph.updateNode(section.id,{name:'My orders',x:630,y:750});
  graph.updateNode(one.id,{name:'Keep this',x:300});
  assert.notEqual(snapshot(graph,one),original);
  placeImport(graph,one,screen);
  const next = draw({...screen,Key:'next',State:'Shipped'},{height:720});
  assert.equal(parent(next),section);
  assert.deepEqual([one.name,one.x,page.name,section.name,section.x,section.y],
    ['Keep this',300,'My page','My orders',630,750]);
  assert.ok(next.x>one.x+one.width && next.y+next.height<section.height);
  assert.equal(importedRoot(graph,screen),one);
  const fresh = draw({...screen,Key:'fresh',GroupKey:'fresh'});
  assert.equal(parent(parent(fresh)),page);
  assert.equal(graph.getPages().length,1);
});

test('A migrated fingerprint identifies only a unique state or component, and a full key must match in full',()=>{
  const {draw,graph,parent} = drawing();
  const prefix = '0123456789ab';
  const job = {...screen,Key:prefix+'f'.repeat(52)};
  const old = draw({...screen,Key:prefix});
  assert.equal(matchesImport(old,job.Key),true);
  assert.equal(importedRoot(graph,job),old);
  assert.equal(importedRoot(graph,{...job,Node:old.id,Action:'check'}),old);
  const other = draw({...screen,Key:prefix+'d'.repeat(52)});
  assert.equal(matchesImport(other,job.Key),false);
  assert.equal(importedRoot(graph,job),old);
  graph.createNode('FRAME',parent(old).id,{pluginData:old.pluginData,name:'Copy'});
  assert.throws(()=>importedRoot(graph,job),/Several/);
  const master = graph.createNode('COMPONENT',parent(old).id,{pluginData:old.pluginData,name:'Button'});
  assert.equal(importedRoot(graph,{...job,Kind:'component'}),master);
});

test('Component rows wrap without changing existing artwork',()=>{
  const {graph,draw,first,parent} = drawing();
  const art = graph.createNode('FRAME',first.id,{name:'Personal',x:130,y:140});
  const before = structuredClone(art);
  const a = draw(component,{width:1600}), b = draw({...component,Key:'hover',State:'Hover'},{width:1600});
  const c = draw({...component,Key:'pressed',State:'Pressed'},{width:1600});
  assert.equal(parent(a).name,'Components');
  assert.deepEqual([a.name,b.name],['Button','Button · Hover']);
  assert.ok(b.x>a.x+a.width && c.y>a.y+a.height && c.x===0);
  assert.equal(first.name,'Page 1');
  assert.deepEqual(art,before);
  assert.equal(importName({...screen,Name:'/orders · Complete',State:''}),'Complete');
});

test('The screen inside a section owns its edit guard and depends on its master',()=>{
  const {graph,draw,parent} = drawing();
  const master = draw(component);
  const frame = draw(screen);
  graph.createNode('INSTANCE',frame.id,{componentId:master.id});
  const jobs = [{Node:master.id,Masters:{}}];
  const guards = placingRoots(graph,jobs);
  assert.ok(guards.get(frame.id).includes(snapshot(graph,frame)));
  assert.ok(!guards.has(parent(frame).id));
  const before = checkedRoots(graph,jobs);
  assert.ok(before.has(master.id) && before.has(frame.id));
  graph.updateNode(master.id,{name:'Changed'});
  assert.notEqual(checkedRoots(graph,jobs).get(frame.id),before.get(frame.id));
});

test('A new state joins the migrated screen and cannot cross into a second product',()=>{
  const {draw,parent} = drawing();
  const first = draw({...screen,Key:'abcdef123456',GroupKey:'orders'});
  const live = {...screen,ScreenID:'orders',GroupKey:'store.orders',Key:'new',State:'Refunded'};
  assert.equal(parent(draw(live)).id,parent(first).id);
  assert.equal(parent(draw({...live,Key:'other'})).id,parent(first).id);
  assert.notEqual(parent(draw({...live,GroupKey:'wholesale.orders',Key:'different'})).id,parent(first).id);
});

test('Redrawing the only migrated state preserves the group for later states',()=>{
  const {draw,parent,graph} = drawing();
  const node = draw({...screen,Key:'abcdef123456',GroupKey:'orders',Area:'Components'});
  const section = parent(node);
  assert.equal(parent(section).name,'Screens');
  const scoped = {...screen,ScreenID:'orders',GroupKey:'store.orders',Key:'abcdef123456789'};
  graph.updateNode(node.id,{pluginData:[]});
  placeImport(graph,node,scoped,{retained:true});
  assert.equal(parent(draw({...scoped,Key:'new',State:'Returned'})),section);
  assert.notEqual(parent(draw({...scoped,GroupKey:'elsewhere.orders',Key:'other'})),section);
});

test('A copied section never steals new states from the original',()=>{
  const {graph,draw,parent} = drawing();
  const original = parent(draw(screen));
  const page = parent(original);
  const copy = graph.createNode('SECTION',page.id,{name:original.name,pluginData:structuredClone(original.pluginData)});
  page.childIds.reverse();
  assert.equal(parent(draw({...screen,Key:'next'})),original);
  graph.updateNode(original.id,{pluginData:copy.pluginData.filter(p=>p.key!=='sectionId')});
  assert.throws(()=>draw({...screen,Key:'last'}),/Orders/);
});

test('An overlapping note stays over a recaptured frame unless it grows into another state',()=>{
  const {graph,draw,parent} = drawing();
  const state=draw(screen);
  const previous={...state};
  graph.createNode('TEXT',parent(state).id,{x:state.x+10,y:state.y+10,width:30,height:15});
  const next=draw({...screen,Key:'second'});
  graph.updateNode(state.id,{pluginData:[]});
  placeImport(graph,state,screen,{retained:true,previous});
  assert.deepEqual([state.x,state.y],[previous.x,previous.y]);
  graph.updateNode(state.id,{pluginData:[],width:next.x+100});
  placeImport(graph,state,screen,{retained:true,previous});
  assert.ok(state.x>=next.x+next.width);
});
