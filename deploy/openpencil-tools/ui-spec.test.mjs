import assert from 'node:assert/strict';
import test from 'node:test';
import { backdropProblem, flowSource, importedRoot, renderSpec, snapshot, snapshots, replaceTree } from './ui-spec.mjs';

const frame = { t:'frame',name:'button',x:0,y:0,w:100,h:20 };
const button = new Map([['k',{id:'0:6',name:'Button',componentPropertyDefinitions:[{name:'Label',type:'TEXT',id:'0:7'}]}]]);
const job = { Key:'1234',Name:'button',Kind:'component',Capture:{
  script:{defaults:[{property:'Label',value:'Save'}]},
  spec:{ ...frame,children:[{...frame,t:'text',text:'Old',prop:'Label',font:'Inter',size:12,weight:400,lh:14,color:'#fff'}] }
}};
test('A master default is separate from a deliberately empty instance label',()=>{
  const master = renderSpec(job,new Map()).jsx;
  assert.match(master,/^\s*<Component\b/);
  assert.match(master,/<Text\b[^>]*\btext\s*=\s*\{\s*property\s*\(\s*"Label"\s*,\s*"Save"\s*\)\s*\}/);
  const screen = { ...job,Kind:'screen',Capture:{
    script:{ instances:[{key:'k',overrides:[{property:'Label'}]}] },
    spec:{ ...frame,children:[{...frame,t:'instance',of:'k',text:{Label:''}}] }
  }};
  const out = renderSpec(screen,button);
  assert.ok(out.jsx.includes('properties={{"0:7":""}}'));
  assert.deepEqual(out.placements,['k']);
  assert.match(out.jsx,/<Instance\b[^>]*"0:6"/,'Two components can share a name.');
  assert.throws(()=>renderSpec(screen,new Map()));
  assert.throws(()=>renderSpec({...job,Capture:{script:{},spec:{...frame,t:'svg',markup:'<svg onload="boom"></svg>'}}},new Map()));
});

test('A text keeps the room of its pictures and its property',()=>{
  const [label]=job.Capture.spec.children, room='\u00a0\u00a0';
  const draw=value=>renderSpec({...job,Capture:{...job.Capture,spec:{...frame,children:[{...label,text:room,value}]}}},new Map()).jsx;
  assert.ok(draw(' SAVE ').includes(`property("Label", "${room}")`));
  assert.ok(draw('Open').includes('property("Label", "Save")'));
  const screen=shown=>({...job,Kind:'screen',Capture:{script:{instances:[{key:'k',overrides:[{property:'Label',value:'Save'}]}]},
    spec:{...frame,children:[{...frame,t:'instance',of:'k',text:{Label:'Save'},shown}]}}});
  assert.ok(renderSpec(screen({Label:room}),button).jsx.includes(`properties={{"0:7":"${room}"}}`));
  assert.throws(()=>renderSpec(screen({Other:room}),button));
});

test('A component captured without the page behind it asks for a new capture', () => {
  assert.match(backdropProblem(job), /Capture it again/);
  assert.equal(backdropProblem({ ...job, Kind: 'screen' }), undefined);
  assert.equal(backdropProblem({ ...job, Capture: { spec: { ...frame, picture: { backdrop: 'image' } } } }), undefined);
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

function drawing() {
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
  return {graph,nodes,add};
}

test('Placement checks the expanded text even when the assignment is right',async()=>{
  const {placementProblem}=await import('./ui-spec.mjs');
  const {graph,add}=drawing();
  const box={x:0,y:0,width:100,height:20,visible:true,opacity:1,fills:[]};
  const root=add('root','page','FRAME','Screen',box);
  add('master','page','COMPONENT','Button',button.get('k'));
  add('i','root','INSTANCE','Button',{...box,componentId:'master',componentPropertyAssignments:{'0:7':''}});
  add('inner','i','FRAME','Body');
  const refs=[{propertyId:'0:7',field:'TEXT'}];
  add('a','inner','TEXT','First',{componentPropertyReferences:refs,text:''});
  const last=add('b','inner','TEXT','Last',{componentPropertyReferences:refs,text:'Old'});
  const instance={...frame,t:'instance',of:'k',text:{Label:''}};
  const problem=()=>placementProblem(graph,root,{Kind:'screen',Masters:{k:'master'},
    Capture:{spec:{...frame,children:[instance]}}});
  assert.match(problem(),/Last.*Label.*captured as "".*drawn as "Old"/);
  last.text='';
  assert.equal(problem(),'');
  instance.text={Other:'New'};
  assert.match(problem(),/Other.*New.*missing/);
});

test('A later check accepts the ring that the page gives a placed component, and a triangle only if it is hidden',async()=>{
  const {placementProblem}=await import('./ui-spec.mjs');
  const {graph,add}=drawing();
  const box={x:0,y:0,width:100,height:20,visible:true,opacity:1,fills:[]};
  const root=add('root','page','FRAME','Screen',box);
  add('master','page','COMPONENT','Fold',{});
  const ring=add('r','root','FRAME','shadow',box);
  add('i','root','INSTANCE','Fold',{...box,componentId:'master'});
  const mark=add('m','i','FRAME','marker',{...box,visible:false});
  const instance={...frame,t:'instance',of:'k',text:{},boxes:[],look:{shadow:'0 0 0 2 #2457d6'}};
  const problem=()=>placementProblem(graph,root,{Kind:'screen',Masters:{k:'master'},Capture:{spec:{...frame,children:[instance]}}});
  assert.equal(problem(),'');
  mark.visible=true;
  assert.match(problem(),/marker.*hidden in the browser/);
  mark.visible=false;
  ring.name='Other';
  assert.match(problem(),/2 layers instead of 1/);
});

test('Only a pictured root on a gradient copy can omit the picture frame',async()=>{
  const {instanceBoxes}=await import('./ui-spec.mjs');
  const {graph,add}=drawing();
  const copy=add('i','page','INSTANCE','Button',{fills:[{type:'GRADIENT_LINEAR'}]});
  const label=add('a','i','TEXT','Save',{text:'Save'});
  const text={...frame,t:'text',text:'Save'};
  const wrapper={...frame,children:[text],picturedRoot:true};
  assert.equal(instanceBoxes(graph,copy,[wrapper]).matched.get(label),text);
  assert.match(instanceBoxes(graph,copy,[{...wrapper,picturedRoot:false}]).problem,/no matching browser box/);
  copy.fills=[{type:'SOLID'}];
  assert.match(instanceBoxes(graph,copy,[wrapper]).problem,/no matching browser box/);
});

test('Only the generated ellipsis may disappear between a label and a footer',async()=>{
  const {instanceBoxes}=await import('./ui-spec.mjs');
  const {graph,add}=drawing();
  const copy=add('i','page','INSTANCE','Card');
  const label=add('a','i','TEXT','Label',{text:'Title',componentPropertyReferences:[{field:'TEXT'}]});
  const mark=add('b','i','TEXT','ellipsis',{text:'…'});
  const footer=add('c','i','TEXT','Footer',{text:'More'});
  const line=text=>({...frame,t:'text',text});
  const title={...line('Title'),align:'left'}, more=line('More'), dots={...line('…'),ellipsis:true,x:100,w:10};
  const shorter=instanceBoxes(graph,copy,[title,more]);
  assert.equal(shorter.matched.get(mark).hidden,true);
  assert.equal(shorter.matched.get(footer),more);
  assert.equal(instanceBoxes(graph,copy,[title,dots,more]).matched.get(mark),dots);
  copy.childIds=['a','c'];
  const longer=instanceBoxes(graph,copy,[title,dots,more]);
  assert.deepEqual(longer.matched.get(label),{...title,text:'Title…',w:110});
  assert.equal(longer.matched.get(footer),more);
  for (const align of ['center','right','end']) {
    const aligned={...title,align};
    const placed=instanceBoxes(graph,copy,[aligned,dots,more]);
    assert.deepEqual(placed.matched.get(label),aligned);
    assert.equal(placed.matched.get(footer),more);
  }
  assert.match(instanceBoxes(graph,copy,[title,line('…'),more]).problem,/Footer/);
});

test('Only a bound property joins the text pieces beside a link',async()=>{
  const {instanceBoxes}=await import('./ui-spec.mjs');
  const {graph,add}=drawing();
  const copy=add('i','page','INSTANCE','Paragraph');
  const first=add('a','i','TEXT','First line',{text:'Read the'});
  const last=add('b','i','TEXT','Last line',{text:'guide'});
  const code=add('c','i','FRAME','Code');
  const line=text=>({...frame,t:'text',text});
  const whole=line('Read the\nguide');
  const boxes=[{...line('Read the'),whole,parts:2},line('guide'),frame];
  const pair=()=>instanceBoxes(graph,copy,boxes);
  assert.deepEqual([...pair().matched.keys()],[first,last,code]);
  assert.equal(pair().matched.get(last),boxes[1]);
  copy.childIds=['b','a','c'];
  assert.match(pair().problem,/Last line/);
  copy.childIds=['a','c'];
  assert.match(pair().problem,/guide/);
  copy.childIds=['a','b','b','c'];
  assert.match(pair().problem,/Last line/);
  // A different line break keeps the stored pieces, and the code still gets its box.
  copy.childIds=['a','b','c'];
  first.text='Read';
  last.text='the guide';
  assert.equal(pair().problem,undefined);
  assert.deepEqual([...pair().matched.keys()],[code]);
  last.y = 20;
  const inspect = lines => instanceBoxes(graph,copy,boxes,node=>({lines:node===first ? lines : 1,pageLines:1}));
  assert.equal(inspect(1).problem,undefined);
  assert.match(inspect(2).problem,/3 lines.*2/);
  copy.childIds=['a','c'];
  first.text='Read the guide';
  first.componentPropertyReferences=[{field:'TEXT',propertyId:'1:2'}];
  assert.equal(pair().matched.get(first),whole);
  assert.equal(pair().matched.get(code),frame);
});

test('A placed code text takes the lines of the page, with a ground for each that the component has',async()=>{
  const {instanceBoxes}=await import('./ui-spec.mjs');
  const {graph,add}=drawing();
  const copy=add('i','page','INSTANCE','Path');
  const grounds=['a','b'].map(id=>add(id,'i','FRAME','line ground'));
  const words=[add('c','i','TEXT','First',{text:'beds/no',visible:true}),add('d','i','TEXT','Last',{text:'rth/list',visible:true})];
  const boxes=(...lines)=>[...lines.map(()=>({...frame,ground:{radius:[0,0,0,0],w:null}})),
    ...lines.map((text,i)=>({...frame,t:'text',text,align:'left',y:i*20,w:text.length*8,...(!i && {whole:{...frame,t:'text',text:lines.join('\n')},parts:lines.length})}))];
  const place=(...lines)=>instanceBoxes(graph,copy,boxes(...lines),undefined,true), check=(...lines)=>instanceBoxes(graph,copy,boxes(...lines));
  assert.deepEqual([...place('beds/north','/list').matched.values()].map(b=>b.text),[undefined,undefined,'beds/north','/list']);
  // Fewer lines hide the layers that are left over, and more lines share the last text.
  assert.deepEqual([...place('beds/north/list').matched].filter(([,b])=>b.hidden).map(([n])=>n),[grounds[1],words[1]]);
  const { matched }=place('beds/','north/','list');
  assert.deepEqual([matched.get(words[1]).text,matched.get(words[1]).h],['north/\nlist',40]);
  assert.equal(matched.size,4);
  // A saved drawing with other lines or other words is not one of the page.
  assert.match(check('beds/north','/list').problem,/does not match/);
  assert.match(place('beds/north','/lists').problem,/does not match/);
  words[0].text='beds/north/list';
  words[1].visible=false;
  assert.equal(check('beds/north/list').problem,undefined);
});

test('Only the browser line breaks may change an assigned text',async()=>{
  const {wrappedText}=await import('./ui-spec.mjs');
  const box={wrapped:'Something\nelse'};
  assert.equal(wrappedText('Something else',box),box.wrapped);
  assert.equal(wrappedText('Somethingelse',box),box.wrapped);
  assert.equal(wrappedText('Some thing else',box),'Some thing else');
  assert.equal(wrappedText('Different text',box),'Different text');
});

test('Placement checks nested text and neighbours only when the browser supplied boxes',async()=>{
  const {placementProblem}=await import('./ui-spec.mjs');
  const {graph,add}=drawing();
  const box={x:0,y:0,width:100,height:20,visible:true,opacity:1,fills:[]};
  const root=add('root','page','FRAME','Screen',box);
  add('master','page','COMPONENT','Button',button.get('k'));
  add('i','root','INSTANCE','Button',{...box,componentId:'master'});
  add('inner','i','FRAME','Body',box);
  const label=add('label','inner','TEXT','Caption',{...box,width:50,text:'Read',
    componentPropertyReferences:[{propertyId:'0:7',field:'TEXT'}]});
  const icon=add('icon','inner','FRAME','Close',{...box,x:60,width:20});
  const instance={...frame,t:'instance',of:'k',text:{Label:'Read'}};
  const problem=()=>placementProblem(graph,root,{Kind:'screen',Masters:{k:'master'},
    Capture:{spec:{...frame,children:[instance]}}});
  assert.equal(problem(),'');
  instance.boxes=[{...frame,children:[{...frame,t:'text',w:50},{...frame,t:'svg',x:60,w:20}]}];
  for (const field of ['x','y','width','height']) {
    label[field]++;
    assert.equal(problem(),'');
    label[field]++;
    assert.match(problem(),/Caption.*instead of/);
    label[field]-=2;
  }
  // A measured caption still has to match when the instance uses its default.
  instance.text={};
  instance.boxes[0].children[0].text='Read more';
  assert.match(problem(),/Caption.*Read more/);
  instance.text={Label:'Read'};
  instance.boxes[0].children[0].text='Read';
  icon.x=45;
  assert.match(problem(),/Close/);
  delete instance.boxes;
  assert.equal(problem(),'');
  label.text='Wrong';
  assert.match(problem(),/Caption.*Wrong/);
});

test('An inserted sibling retains the linked instance and remaps references',()=>{
  const {graph,nodes,add}=drawing();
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

test('Replacing a master keeps existing screen assignments bound to the new layers',()=>{
  const {graph,add}=drawing();
  const label={id:'old-label',name:'Label',type:'TEXT',defaultValue:'Save'};
  const master=add('button','page','COMPONENT','Button',{componentPropertyDefinitions:[label]});
  add('title','button','TEXT','Title',{componentPropertyReferences:[{field:'TEXT',propertyId:label.id}]});
  const screen=add('home','page','FRAME','Home');
  const instance=add('copy','home','INSTANCE','Button',{
    componentId:master.id,componentPropertyAssignments:{[label.id]:''},
    instanceOverrides:{self:new Map(),layers:new Map()}
  });
  const initial=snapshot(graph,screen);
  const fresh=add('new','page','COMPONENT','Button',{componentPropertyDefinitions:[
    {id:'hint',name:'Hint',type:'TEXT',defaultValue:'New'},
    {...label,id:'new-label',defaultValue:'Send'}
  ]});
  add('hint-text','new','TEXT','Hint',{componentPropertyReferences:[{field:'TEXT',propertyId:'hint'}]});
  add('new-title','new','TEXT','Title',{componentPropertyReferences:[{field:'TEXT',propertyId:'new-label'}]});
  replaceTree(graph,master,fresh,{});
  const [hint,title]=graph.getChildren(master.id);
  const [newHint,newLabel]=master.componentPropertyDefinitions;
  assert.equal(newHint.id,'hint');
  assert.equal(hint.componentPropertyReferences[0].propertyId,newHint.id);
  assert.deepEqual(newLabel,{...label,defaultValue:'Send'});
  assert.equal(title.componentPropertyReferences[0].propertyId,newLabel.id);
  assert.equal(instance.componentPropertyAssignments[newLabel.id],'');
  assert.equal(snapshot(graph,screen),initial);
  instance.componentPropertyAssignments[newLabel.id]='Owner label';
  assert.notEqual(snapshot(graph,screen),initial);
});

// A fill as the design tool stores it. No colour is no fill.
const solid=(colour,alpha=1)=>({type:'SOLID',visible:!!colour,opacity:alpha,color:{r:0,g:0,b:0,a:alpha}});

test('A missing fill or another opacity fails placement, and another colour does not',async()=>{
  const {placementProblem}=await import('./ui-spec.mjs');
  const root={type:'FRAME',id:'root',width:100,height:20,visible:true,opacity:1,fills:[solid('#ffffff')]};
  const graph={getChildren:()=>[]};
  const says=(bg,change)=>placementProblem(graph,{...root,...change},{Kind:'screen',Capture:{spec:{...frame,bg,children:[]}}});
  assert.ok(!says('#ffffff',{}));
  assert.ok(!says('rgba(9,9,9,0.5)',{fills:[solid('#090909',0.5)]}));
  assert.match(says('#ffffff',{fills:[]}),/has no fill/);
  assert.match(says('#ffffff',{fills:[{...solid('#ffffff'),visible:false}]}),/has no fill/);
  assert.match(says('#ffffff',{fills:[solid('#ffffff',0.5)]}),/fill of another opacity/);
  assert.match(says('#ffffff',{opacity:0.5}),/another opacity/);
  assert.match(says('#ffffff',{visible:false}),/is hidden/);
});

test('The check names the layers that are only pictures with their share',async()=>{
  const {pictureNote}=await import('./ui-spec.mjs');
  const note=pictures=>pictureNote({Capture:{spec:{picture:{pictures}}}});
  assert.equal(note([]),'');
  assert.match(note([{name:'date',share:1},{name:'bar',share:0.064}]),/"date" \(100%\), "bar" \(6%\)\.$/);
});

test('A nested displacement fails placement even at the correct root size',async()=>{
  const {placementMatches}=await import('./ui-spec.mjs');
  const root={type:'FRAME',width:100,height:20,visible:true,opacity:1,fills:[solid(frame.bg)]};
  const child={...root,x:0,y:0};
  const graph={getChildren:n=>n==='root'?[child]:[]};
  root.id='root';
  const screen={Kind:'screen',Capture:{spec:{...frame,children:[frame]}}};
  assert.ok(placementMatches(graph,root,screen));
  child.x=2;
  assert.ok(!placementMatches(graph,root,screen));
});

test('A text in a font that the page did not load is placed by itself and may have another width',async()=>{
  const {markForeignText,placementMatches}=await import('./ui-spec.mjs');
  const text={...frame,t:'text',name:'Save',text:'Save',font:'Arial',size:13,weight:400,lh:20,color:'#000000',align:'left',w:30,h:20};
  const spec={...frame,children:[text],layout:{dir:'row',gap:0,pad:{t:0,r:0,b:0,l:0},justify:'start',items:'start'}};
  const shown={visible:true,opacity:1};
  const child={...shown,type:'TEXT',x:0,y:0,width:36,height:20,fills:[solid('#000000')]},root={...shown,type:'FRAME',id:'root',width:100,height:20,fills:[solid(frame.bg)]};
  const graph={getChildren:n=>n==='root'?[child]:[]};
  const job=fonts=>({Kind:'screen',Key:'0'.repeat(64),Name:'Page',Capture:{script:{},fonts,spec:structuredClone(spec)}});
  const own=job([{family:'arial'}]),other=job([{family:'Inter'}]);
  for (const j of [own,other]) markForeignText(j);
  assert.ok(!placementMatches(graph,root,own));
  assert.ok(placementMatches(graph,root,other));
  assert.match(renderSpec(own,new Map()).jsx,/flex="row"/);
  assert.doesNotMatch(renderSpec(other,new Map()).jsx,/flex="row"/);
  child.x=2;
  assert.ok(!placementMatches(graph,root,other));
  // The font of the machine that came with the capture draws only the weight and the slant it was made for.
  const sent=face=>{ const j=job([{family:'Inter'},{family:'Arial',weight:'400',style:'normal',from:'Liberation Sans',...face}]); markForeignText(j); return !j.Capture.spec.children[0].foreign; };
  assert.deepEqual([sent({base:true}),sent({}),sent({base:true,weight:'700'}),sent({base:true,style:'italic'})],[true,false,false,false]);
});

test('The gradients of an icon stay beside its markup and hold numbers and colours only',()=>{
  const gradient={linear:true,points:[[0,0],[10,0],[0,10]],stops:[{at:0,color:'#ff0000',opacity:1}],opacity:1};
  const icon=gradients=>({...frame,t:'svg',name:'wave',markup:'<svg xmlns="x"><path d="M0 0" fill="#000001"/></svg>',gradients});
  const run=gradients=>renderSpec({Kind:'screen',Key:'0'.repeat(64),Name:'Page',Capture:{script:{},spec:{...frame,children:[icon(gradients)]}}},new Map());
  const drawn=run([gradient]);
  assert.deepEqual([drawn.gradients[0].name,drawn.gradients[0].paints],['wave',[gradient]]);
  assert.ok(drawn.jsx.includes(drawn.gradients[0].marker));
  assert.throws(()=>run([{...gradient,points:[[0,NaN],[1,0],[0,1]]}]),/has a gradient that cannot be drawn/);
  assert.throws(()=>run([{...gradient,stops:[]}]),/has a gradient that cannot be drawn/);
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

test('Only nonempty overrides at the same component path count as identical edits',()=>{
  const layers = new Map([['label',new Map()]]);
  const instance = {id:'i',type:'INSTANCE',componentId:'button',instanceOverrides:{self:new Map(),layers}};
  const hash = ()=>snapshot({},instance);
  const original = hash();
  const hint = new Map();
  layers.set('panel;hint',hint);
  assert.equal(hash(),original);
  hint.set('text','Owner label');
  const edited = hash();
  assert.notEqual(edited,original);
  layers.delete('panel;hint');
  layers.set('other;hint',hint);
  assert.notEqual(hash(),edited);
  hint.delete('text');
  assert.equal(hash(),original);
});

test('Deleting a nested component layer drops its copies and only the matching override paths',()=>{
  const {graph,nodes,add} = drawing();
  const master=add('card','page','COMPONENT','Card');
  add('old','card','INSTANCE','Button',{componentId:'button'});
  const fresh=add('new','page','COMPONENT','Card');
  const fields = new Map([['text','Owner label']]);
  const layers = new Map([['old;label',fields],['retained;label',fields]]);
  const copy=add('copy','page','INSTANCE','Card',{componentId:master.id,instanceOverrides:{self:new Map(),layers}});
  add('Icopy;old','copy','INSTANCE','Button',{componentId:'button'});
  graph.deleteNode=id=>nodes.delete(id);
  const addresses={
    parseInstanceLayerId:id=>id.startsWith('I') ? {path:id.split(';').slice(1)} : null,
    parseOverridePathKey:key=>key.split(';')
  };
  replaceTree(graph,master,fresh,{},addresses);
  assert.ok(!graph.getNode('Icopy;old'));
  assert.deepEqual([...copy.instanceOverrides.layers],[['retained;label',fields]]);
});

test('Opening an older frame preserves its saved hash until a new 0.19 field changes',()=>{
  const graph={getChildren:()=>[]};
  const frame={id:'1',type:'FRAME',instanceOverrides:{self:new Map(),layers:new Map()},
    skew:0,relativeWidth:null,relativeHeight:null,shrinksPastPadding:false,slide:null,
    animation:null,keyframeTracks:{},timeline:null,motionPresets:[],deletedFrom:[]};
  // Studio's 0.17 adapter hashed this frame before the new fields existed.
  const saved='34e7243234807c399c448588cae4eb67ade26fa4d7d3a8223122323fb87b04d4';
  assert.equal(snapshot(graph,frame),saved);
  for (const change of [{skew:0.5},{relativeWidth:0},{keyframeTracks:{x:[]}},{deletedFrom:['card']}]) {
    assert.ok(!snapshots(graph,{...frame,...change}).includes(saved));
  }
});

test('A 0.17 text assignment matches after reopening until the owner edits a layer',()=>{
  const label={id:'label',type:'TEXT',componentPropertyReferences:[{field:'TEXT',propertyId:'prop'}]};
  const graph={getChildren:id=>id==='master' ? [label] : []};
  const layers=new Map([['hint',new Map([['width',40]])]]);
  const instance={id:'i',type:'INSTANCE',componentId:'master',componentPropertyAssignments:{prop:''},
    instanceOverrides:{self:new Map(),layers}};
  const saved='6782efeb14e521749546736b6e24ac7b462754c31e9f6a6b814e6d16a5987ae9';
  assert.ok(snapshots(graph,instance).includes(saved));
  assert.equal(layers.size,1);
  layers.set('label',new Map([['text','Mine']]));
  assert.ok(!snapshots(graph,instance).includes(saved));
});

test('A dropped note about the default direction is no edit, and another direction is one',()=>{
  const {graph,add}=drawing(), note=value=>[{pluginId:'open-pencil',key:'layoutDirection',value}];
  const screen=add('home','page','FRAME','Home');
  const instance=add('copy','home','INSTANCE','Button',{componentId:'button',pluginData:note('AUTO')});
  const [saved,older]=snapshots(graph,screen);
  assert.notEqual(older,saved);
  instance.pluginData=[];
  assert.equal(snapshot(graph,screen),saved);
  instance.pluginData=note('RTL');
  assert.ok(!snapshots(graph,screen).includes(saved));
});

test('Reopened override maps protect edits independently of insertion order',()=>{
  const fields = new Map([['text',''],['fills',[]]]);
  const width = new Map([['width',100]]);
  const instance = {id:'i',type:'INSTANCE',componentId:'button',
    instanceOverrides:{self:new Map(),layers:new Map([['title',fields],['button',width]])}};
  const hash = ()=>snapshot({},instance);
  const original = hash();
  fields.set('text','Owner label');
  assert.notEqual(hash(),original);
  fields.set('text','');
  instance.instanceOverrides.layers = new Map([['button',width],['title',fields]]);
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

test('A page keeps its check only while its node and every master stay unchanged', async () => {
  const { checkedRoots } = await import('./ui-spec.mjs');
  const nodes = new Map([
    ['canvas',{type:'CANVAS'}],
    ['m',{id:'m',parentId:'canvas',type:'COMPONENT',name:'Button'}],
    ['p',{id:'p',parentId:'canvas',type:'FRAME',childIds:['i']}],
    ['i',{id:'i',parentId:'p',type:'INSTANCE',componentId:'m'}],
    ['q',{id:'q',parentId:'canvas',type:'FRAME'}],
  ]);
  const graph = {nodes,getNode:id=>nodes.get(id),getChildren:id=>(nodes.get(id).childIds||[]).map(c=>nodes.get(c))};
  const before=checkedRoots(graph);
  nodes.get('m').name='Other';
  const after=checkedRoots(graph);
  assert.notEqual(before.get('m'),after.get('m'));
  assert.notEqual(before.get('p'),after.get('p'));
  assert.equal(before.get('q'),after.get('q'));
  nodes.get('m').childIds=['t'];
  nodes.set('t',{id:'t',type:'TEXT',parentId:'m',fills:['red']});
  const detailed=()=>checkedRoots(graph,[{Masters:{button:'m'}}]).get('p');
  const red=detailed();
  nodes.get('t').fills=['green'];
  assert.notEqual(detailed(),red);
  nodes.delete('m');
  assert.equal(checkedRoots(graph).has('p'),false);
});

test('A check survives an edit only while its page, its masters and its destinations stay as they were', async () => {
  const { checkProofs } = await import('./ui-spec.mjs');
  const nodes = new Map([
    ['m',{id:'m',type:'COMPONENT',childIds:['deep']}],
    ['deep',{id:'deep',type:'INSTANCE',componentId:'inner'}],
    ['inner',{id:'inner',type:'COMPONENT',childIds:['t']}],
    ['t',{id:'t',type:'TEXT',fills:['red']}],
    ['p',{id:'p',type:'FRAME',childIds:['i','own']}],
    ['i',{id:'i',type:'INSTANCE',componentId:'m'}],
    ['own',{id:'own',type:'TEXT',fills:['red']}],
    ['next',{id:'next',type:'FRAME',childIds:['n']}],
    ['n',{id:'n',type:'TEXT',fills:['red']}],
    ['other',{id:'other',type:'FRAME',childIds:['o']}],
    ['o',{id:'o',type:'TEXT',fills:['red']}],
  ]);
  const graph = {nodes,variables:new Map([['v',{value:1}]]),getNode:id=>nodes.get(id),getChildren:id=>(nodes.get(id).childIds||[]).map(c=>nodes.get(c))};
  const prove = () => checkProofs(graph,id=>id==='p' ? ['next'] : [])(nodes.get('p'));
  const { proof,roots } = prove();
  assert.deepEqual(roots,['p','next','m','inner']);
  nodes.get('o').fills = ['green'];
  assert.equal(prove().proof,proof);
  for (const id of ['own','t','n']) {
    nodes.get(id).fills = ['green'];
    assert.notEqual(prove().proof,proof,id);
    nodes.get(id).fills = ['red'];
  }
  graph.variables.get('v').value = 2;
  assert.notEqual(prove().proof,proof);
  graph.variables.get('v').value = 1;
  assert.equal(prove().proof,proof);
  nodes.delete('inner');
  assert.deepEqual(prove(),{roots:[],proof:''});
});

test('The proof sees raw glyph bytes and their type without changing the stored snapshot',async()=>{
  const {checkedRoots}=await import('./ui-spec.mjs');
  const glyph=new Uint8Array([1,2,3,4]);
  const node={id:'r',type:'FRAME',parentId:'c',derivedTextGlyphs:[glyph]};
  const graph={nodes:new Map([['r',node]]),getNode:()=>({type:'CANVAS'}),getChildren:()=>[]};
  const original=snapshot(graph,node);
  // Persisted by the original snapshot code before grouped drawings.
  assert.equal(original,'a0461ce6f47d4ca3a06214d77bc99ca2e2075920c3ed840331a2263e7d75d8ed');
  const proof=()=>checkedRoots(graph).get('r');
  const before=proof();
  glyph[2]++;
  assert.notEqual(proof(),before);
  glyph[2]--;
  node.derivedTextGlyphs=[new Int8Array(glyph)];
  assert.equal(snapshot(graph,node),original);
  assert.notEqual(proof(),before);
});

test('The save proof catches moved and deleted layers without serializing every glyph',async()=>{
  const {checkedRoots}=await import('./ui-spec.mjs');
  const root={id:'page',parentId:'c',type:'FRAME',childIds:['t']};
  const text={id:'t',parentId:'page',type:'TEXT',x:0,get derivedTextGlyphs(){ throw Error('Unrelated glyph data read'); }};
  const nodes=new Map([['c',{type:'CANVAS'}],['page',root],['t',text]]);
  const graph={nodes,getNode:id=>nodes.get(id),getChildren:id=>(nodes.get(id).childIds||[]).map(c=>nodes.get(c))};
  const proof=()=>checkedRoots(graph).get('page');
  const initial=proof();
  text.x=20;
  assert.notEqual(proof(),initial);
  text.x=0;
  text.source={fig:{rawNodeFields:{prototypeInteractions:[{destinationId:'q'}]}}};
  assert.notEqual(proof(),initial);
  root.childIds=[];
  nodes.delete('t');
  assert.notEqual(proof(),initial);
  nodes.delete('page');
  assert.equal(proof(),undefined);
});

test('A tree that cannot be drawn names the layer and the reason, and a component out of sight is no reason',()=>{
  const screen = (child,script={},more={}) => ({ ...job,Kind:'screen',Capture:{ script,spec:{ ...frame,...more,children:[{...frame,name:'Send',...child}] } } });
  const svg = body => ({ t:'svg',markup:`<svg xmlns="x">${body}</svg>` });
  assert.throws(()=>renderSpec(screen(svg('<filter id="f"></filter>')),new Map()),{ message:'The layer "Send" has an icon with a part that cannot be drawn: filter.' });
  assert.throws(()=>renderSpec(screen({ h:NaN }),new Map()),{ message:'The layer "Send" has the impossible measure NaN.' });
  assert.throws(()=>renderSpec(screen({ t:'instance',of:'k',text:{} }),new Map()),{ message:'The layer "Send" is a placed component that is not drawn yet.' });
  const listed = { instances:[{ key:'k',selector:'.far .btn' }] };
  assert.throws(()=>renderSpec(screen({},listed),button),{ message:'The component at ".far .btn" is in the list of the page, but the page does not show it.' });
  assert.ok(renderSpec(screen({},listed,{ apart:['.far .btn'] }),button).jsx);
});

test('A gradient on the component itself keeps its name and requires a complete paint',()=>{
  const paint = { linear:false,opacity:1,points:[[50,0],[90,0],[50,12]],
    stops:[{at:0,color:'#2255bb',opacity:1},{at:0.7,color:'#2255bb',opacity:0}] };
  const draw = gradient => renderSpec({...job,Capture:{script:{},spec:{...frame,gradients:[gradient]}}},new Map());
  const {root,jsx} = draw(paint);
  assert.deepEqual(root.gradients,[paint]);
  assert.equal(root.name,'button');
  assert.match(jsx,/^<Component /);
  assert.throws(()=>draw({color:'#2255bb'}),/background gradient/);
  assert.throws(()=>draw({...paint,points:[[0,0],[1],[2,3]]}),/gradient that cannot be drawn/);
  assert.throws(()=>draw({...paint,stops:paint.stops.toReversed()}),/background gradient/);
  const placed = fields => renderSpec({...job,Capture:{script:{instances:[{key:'k'}]},
    spec:{...frame,children:[{...frame,t:'instance',of:'k',...fields}]}}},button);
  assert.throws(()=>placed({gradients:[{...paint,points:[]}]}),/gradient that cannot be drawn/);
  assert.throws(()=>placed({boxes:[{...frame,gradients:[{...paint,stops:[]}]}]}),/gradient that cannot be drawn/);
});

test('Grouping keeps all three edit guards through inherited tags and implicit text direction',async()=>{
  const {originalPlacement,rememberPlacement}=await import('./ui-layout.mjs');
  const root={id:'screen',type:'FRAME',name:'Screen · busy [abcdef123457]',parentId:'page',x:0,y:0,pluginData:[]};
  const text={id:'text',type:'TEXT',text:'Original',pluginData:[]};
  const note={pluginId:'open-pencil',key:'layoutDirection',value:'AUTO'};
  const instance={id:'copy',type:'INSTANCE',name:'Card',pluginData:[note],
    instanceOverrides:{self:new Map(),layers:new Map()}};
  const graph={
    getChildren:id=>id===root.id ? [text,instance] : [],
    updateNode:(id,props)=>{assert.equal(id,root.id); Object.assign(root,props);},
  };
  const old=snapshots(graph,root);
  const placement=originalPlacement(graph,root);
  Object.assign(root,{name:'Busy',parentId:'section',x:80,y:80,
    pluginData:[{pluginId:'lgtm-studio',key:'item',value:'abcdef123457'}]});
  rememberPlacement(graph,root,placement);
  text.pluginData=[{pluginId:'open-pencil',key:'textDirection',value:'AUTO'}];
  instance.pluginData.push({pluginId:'lgtm-studio',key:'item',value:'123456abcdef'},
    {pluginId:'lgtm-studio',key:'organized',value:'from master'});
  instance.instanceOverrides.self.set('name','Card');
  assert.deepEqual(snapshots(graph,root).slice(3),old);
  const edited=()=>assert.ok(!snapshots(graph,root).some(value=>old.includes(value)));
  text.pluginData[0].value='RTL';
  edited();
  text.pluginData[0].value='AUTO';
  text.text='Changed';
  edited();
  text.text='Original';
  instance.instanceOverrides.self.set('name','Owner title');
  edited();
});

function nestedDrawing() {
  const {graph,nodes,add}=drawing();
  // Users precede their masters. None of these identifiers depend on traversal order.
  const screen=add('screen','page','FRAME','Screen');
  add('placed','screen','INSTANCE','Button',{componentId:'button'});
  const nested=add('inner','placed','INSTANCE','Icon',{componentId:'icon'});
  const mark=add('mark','inner','RECTANGLE','Mark',{width:15,opacity:0.35});
  const button=add('button','page','COMPONENT','Button');
  add('icon-use','button','INSTANCE','Icon',{componentId:'icon'});
  add('button-mark','icon-use','RECTANGLE','Mark',{width:15});
  const icon=add('icon','page','COMPONENT','Icon');
  const source=add('source','icon','RECTANGLE','Mark',{width:15});
  add('other','page','FRAME','Other');
  return {graph,nodes,add,screen,nested,mark,button,icon,source};
}

test('Nested geometry, inherited styles and overrides are verified separately from owner edits',async()=>{
  const {checkProofs,checkedRoots}=await import('./ui-spec.mjs');
  const {graph,screen,mark,nested,source}=nestedDrawing();
  const prove=()=>checkProofs(graph,()=>[])(screen);
  const expected=prove(), guard=snapshot(graph,screen), before=checkedRoots(graph);
  assert.deepEqual(expected.roots,['screen','button','icon']);
  assert.ok(expected.proof);
  const changes={width:20,opacity:0.7,derivedLayout:{width:20},fills:[{color:'blue'}],
    boundVariables:{opacity:'new'},cornerRadius:5,strokeWeight:2};
  for (const [field,value] of Object.entries(changes)) {
    const saved=mark[field];
    mark[field]=value;
    assert.notEqual(prove().proof,expected.proof,field);
    assert.notEqual(checkedRoots(graph).get('screen'),before.get('screen'),field);
    assert.equal(snapshot(graph,screen),guard);
    if (saved===undefined) delete mark[field]; else mark[field]=saved;
  }
  nested.instanceOverrides={self:new Map(),layers:new Map([['source',new Map([['opacity',0.35]])]])};
  assert.notEqual(prove().proof,expected.proof);
  assert.notEqual(checkedRoots(graph).get('screen'),before.get('screen'));
  delete nested.instanceOverrides;
  assert.equal(prove().proof,expected.proof);
  source.width=12;
  const after=checkedRoots(graph);
  for (const id of ['icon','button','screen']) {
    assert.ok(before.has(id));
    assert.notEqual(after.get(id),before.get(id),id);
  }
  assert.equal(after.get('other'),before.get('other'));
});

test('A missing, cyclic or invalid dependency prevents reuse of its entire chain',async()=>{
  const {checkProofs,checkedRoots}=await import('./ui-spec.mjs');
  for (const broken of ['missing','cycle','frame','missing child','swapped']) {
    const {graph,screen,add,nodes,icon,nested}=nestedDrawing();
    if (broken==='missing') nodes.delete('icon');
    if (broken==='cycle') add('back','icon','INSTANCE','Button',{componentId:'button'});
    if (broken==='frame') icon.type='FRAME';
    if (broken==='missing child') nodes.delete('source');
    if (broken==='swapped') nested.componentId='unknown';
    assert.deepEqual(checkProofs(graph,()=>[])(screen),{roots:[],proof:''},broken);
    const eligible=checkedRoots(graph);
    assert.ok(!eligible.has('screen'),broken);
    if (broken!=='swapped') assert.ok(!eligible.has('button'),broken);
    assert.ok(eligible.has('other'));
  }
});

test('The same proof batch reads a shared master once, regardless of the number of screens',async()=>{
  const {checkProofs}=await import('./ui-spec.mjs');
  const {graph,add,screen,source}=nestedDrawing();
  const other=add('second','page','FRAME','Second');
  add('second-button','second','INSTANCE','Button',{componentId:'button'});
  let reads=0;
  Object.defineProperty(source,'derivedTextGlyphs',{enumerable:true,get:()=>{ reads++;return [new Uint8Array([7])]; }});
  const prove=checkProofs(graph,()=>[]);
  assert.ok(prove(screen).proof);
  assert.ok(prove(other).proof);
  assert.equal(reads,1);
});

test('Quick proofs include the effective font and measured height of nested text',async()=>{
  const {checkedRoots}=await import('./ui-spec.mjs');
  const {graph,add}=nestedDrawing();
  const text=add('label','inner','TEXT','Label',{text:'Save',derivedTextHeight:21,fontSize:14});
  const proof=()=>checkedRoots(graph).get('screen'), before=proof();
  text.derivedTextHeight=23;
  assert.notEqual(proof(),before);
  text.derivedTextHeight=21;
  text.fontSize=16;
  assert.notEqual(proof(),before);
});

test('a redraw refuses direct and transitive cycles before mutating a master', async()=>{
  const { canNest } = await import('./ui-spec.mjs');
  const {graph,button,icon}=nestedDrawing();
  assert.equal(canNest(graph,button,[icon]),true);
  assert.equal(canNest(graph,icon,[button]),false);
  assert.equal(canNest(graph,button,[button]),false);
  graph.getNode('icon-use').componentId='missing';
  assert.equal(canNest(graph,icon,[button]),false);
});

test('A nested instance shares its measured bounds with generated shadows and inset rings',async()=>{
  const { instanceBoxes } = await import('./ui-spec.mjs');
  const {graph,add}=drawing();
  const card=add('card','page','INSTANCE','Card');
  const shadow=add('shadow','card','FRAME','shadow');
  const child=add('button','card','INSTANCE','Button',{componentId:'master',strokeWeight:2,strokes:[{visible:true}]});
  const rings=[1,2].map(i=>add('inset'+i,'card','FRAME','inner shadow'));
  const other=add('other','card','FRAME','Next');
  const button={t:'frame',of:'button',x:16,y:20,w:70,h:30}, next={...frame,x:90};
  for (const placing of [true,false]) {
    const {matched,problem}=instanceBoxes(graph,card,[button,next],undefined,placing,{button:'master'});
    assert.equal(problem,undefined);
    assert.deepEqual(matched.get(shadow),{t:'frame',x:16,y:20,w:70,h:30});
    assert.equal(matched.get(child),button);
    for (const ring of rings) assert.deepEqual(matched.get(ring),{t:'frame',x:18,y:22,w:66,h:26});
    assert.equal(matched.get(other),next);
  }
  shadow.name='Unrelated';
  assert.match(instanceBoxes(graph,card,[button,next],undefined,true,{button:'master'}).problem,/Unrelated/);
});

test('A placement check detects missing and stale local fills on a root and its nested instance',async()=>{
  const { placementProblem }=await import('./ui-spec.mjs');
  const {graph,add}=drawing();
  const box={x:0,y:0,width:100,height:20,visible:true,opacity:1,fills:[]};
  const root=add('root','page','FRAME','Screen',box);
  add('c','page','COMPONENT','Card',{});
  add('b','page','COMPONENT','Button',{});
  const blue={visible:true,type:'SOLID',opacity:1,color:{r:0,g:0,b:1,a:1}};
  const card=add('card','root','INSTANCE','Card',{...box,componentId:'c',fills:[blue]});
  const button=add('button','card','INSTANCE','Button',{...box,componentId:'b',fills:[blue]});
  const nested={...frame,of:'button',solid:'rgba(0,0,255,0.5)'};
  const instance={...frame,t:'instance',name:'Card',of:'card',text:{},boxes:[nested],solid:null};
  const problem=()=>placementProblem(graph,root,{Kind:'screen',Masters:{button:'b',card:'c'},Capture:{spec:{...frame,children:[instance]}}});
  assert.match(problem(),/Card.*background/);
  card.fills=[];
  assert.match(problem(),/Button.*background/);
  button.fills=[{...blue,opacity:0.5}];
  assert.equal(problem(),'');
  nested.solid='#0000ff80';
  assert.match(problem(),/Button.*background/);
  button.fills=[{...blue,opacity:128/255}];
  assert.equal(problem(),'');
  nested.solid='#ff000080';
  assert.match(problem(),/Button.*background/);
});

test('Only different background paints create an override, including gradient stops and geometry',async()=>{
  const {localFill}=await import('./ui-spec.mjs');
  const color={r:1,g:0,b:0,a:1};
  const paint={type:'GRADIENT_LINEAR',visible:true,blendMode:'NORMAL',opacity:1,
    gradientStops:[{position:0,color},{position:1,color}],gradientTransform:{m00:1,m01:0.3333333333}};
  const saved={fills:[{...paint,gradientTransform:{m00:1,m01:Math.fround(1/3)}}]};
  const fill=next=>localFill(saved,{gradients:[{}]},()=>[next]);
  assert.equal(fill(paint),undefined);
  for (const next of [{...paint,opacity:0.3},{...paint,gradientTransform:{m00:1,m01:0.25}},
    {...paint,gradientStops:[{position:0,color},{position:1,color:{...color,b:1}}]}]) {
    assert.deepEqual(fill(next),[next]);
  }
  assert.deepEqual(localFill(saved,{solid:null},()=>[]),[]);
  assert.equal(localFill(saved,{},()=>[]),undefined);
  assert.equal(localFill({fills:[{type:'IMAGE',visible:true}]},{solid:null},()=>[]),undefined);
});
