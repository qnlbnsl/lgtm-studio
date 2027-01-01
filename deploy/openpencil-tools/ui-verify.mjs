import assert from 'node:assert/strict';
import { readdirSync, readFileSync } from 'node:fs';
import { createTextActions } from '@open-pencil/core';
import { BUILTIN_IO_FORMATS, IORegistry } from '@open-pencil/core/io';
import { readFigFile } from '@open-pencil/core/io/formats/fig';
import { TextEditor } from '@open-pencil/core/text';
import { listPrototypeLinks } from '@open-pencil/scene-graph';
import { getLayerOverride } from '@open-pencil/scene-graph/instances';
import { UndoManager } from '@open-pencil/scene-graph/undo';

// Use the editor's text commit path with no canvas. The instance owns the
// override, and the archive writer needs to see its state before the edit.
function replaceText(graph, layer, text) {
  const input = new TextEditor({});
  const actions = createTextActions({
    graph, undo:new UndoManager({ apply() { assert.fail("Unexpected undo during a text edit.") } }), state:{},
    getTextEditor:()=>input, getRenderer:()=>null, getRenderers:()=>[],
    requestRender(){}, runLayoutForNode(){}, emitEditorEvent(){},
  });
  actions.startTextEditing(layer.id);
  input.selectAll();
  input.insert(text,layer);
  actions.updateTextEditNode(layer.id,{text:input.state.text});
  actions.commitTextEdit();
}

// Exercise the production adapter in the image, including its private directory,
// in-process tools, restricted font loader and fig exporter. Every save is read from its file again.
export async function verifyImport(request) {
  let file;
  const assets = new URL('../core/assets/',import.meta.url);
  const face = readdirSync(assets).find(name=>/\.(ttf|woff2)$/i.test(name));
  assert.ok(face,'The editor has no bundled font for the capture test.');
  const fonts = [{family:'Capture Test',weight:'400',style:'normal',
    data:readFileSync(new URL(face,assets)).toString('base64')}];
  const pixel = 'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII=';
  const frame = { t:'frame', name:'Page', x:0,y:0,w:200,h:80 };
  const text = { t:'text', name:'Label', text:'Save', prop:'Label', x:0,y:0,w:32,h:16,
    size:12,weight:400,lh:16,color:'#111111',font:'Capture Test',trunc:true };
  const master = { Action:'capture',Kind:'component',Key:'button',Name:'Button',Masters:{},Links:{},
    Capture:{ fonts,script:{defaults:[{property:'Label',value:'Save'}]}, spec:{...frame,children:[text],picture:{x:0,y:0,w:200,h:80,backdrop:pixel}} } };
  async function flows(Jobs) {
    const response = await request({operation:'ui_import',arguments:{Action:'flow',Jobs},canSave:true},file);
    const result = JSON.parse(response.get('result'));
    assert.equal(result.drawings.length,Jobs.length);
    if (result.preserved) assert.equal(response.get('document'),null);
    else {
      file = response.get('document');
      assert.ok(file instanceof File && file.size>0);
    }
    return result;
  }
  async function run(job) {
    if (job.Action==='flow') {
      const {drawings:[drawing]} = await flows([job]);
      if (drawing.error) throw Error(drawing.error);
      return drawing;
    }
    const response = await request({operation:'ui_import',arguments:job,canSave:job.Action!=='check'},file);
    const result = JSON.parse(response.get('result'));
    if (job.Action==='check' || result.preserved) assert.equal(response.get('document'),null);
    else {
      file = response.get('document');
      assert.ok(file instanceof File && file.size>0);
      assert.ok(result.node && result.snapshot);
      Object.assign(job,{Node:result.node,Snapshot:result.snapshot});
    }
    return result;
  }
  const jobs = ['first','second'].map(Key=>({...master,Key}));
  const group = await request({operation:'ui_import',arguments:{Action:'capture',Jobs:jobs,Check:true},canSave:true});
  const {drawings,checks} = JSON.parse(group.get('result'));
  assert.equal(drawings.length,2);
  assert.notEqual(drawings[0].node,drawings[1].node);
  assert.ok(checks.length===2 && checks.every(c=>c.placement && c.interaction && c.renders.length===2));
  const rechecked = await request({operation:'ui_import',arguments:{Action:'check',Jobs:jobs.map((j,i)=>({...j,Action:'check',Node:drawings[i].node}))},canSave:false},group.get('document'));
  assert.deepEqual(JSON.parse(rechecked.get('result')).checks,checks);
  // A rejected input leaves the prefix saved. The next turn starts
  // after that rejection and never draws the prefix a second time.
  const bad = {...jobs[1],Capture:{...jobs[1].Capture,spec:{t:'invalid'}}};
  const partial = await request({operation:'ui_import',arguments:{Action:'capture',Check:true,Jobs:[jobs[0],bad,jobs[1]]},canSave:true});
  const prefix = JSON.parse(partial.get('result'));
  assert.ok(prefix.nextError && prefix.drawings.length===1 && prefix.checks.length===1 && partial.get('document'));
  // This corrupt image fails after the renderer created a layer. Nothing
  // from that working copy may escape, including the partially drawn state.
  const broken = structuredClone(jobs[1]);
  broken.Capture.spec.children.push({...frame,t:'image',image:'iVBORw0KGgoA='});
  const dirty=await request({operation:'ui_import',arguments:{Action:'capture',Check:true,Jobs:[jobs[0],broken]},canSave:true});
  assert.equal(dirty.get('document'),null);
  assert.equal(JSON.parse(dirty.get('result')).retryPrefix,1);
  const checkJobs=jobs.map((j,i)=>({...j,Action:'check',Node:drawings[i].node}));
  const invalid = {...checkJobs[0],Capture:{...checkJobs[0].Capture,spec:frame}};
  const isolated=await request({operation:'ui_import',arguments:{Action:'check',Jobs:[checkJobs[0],invalid,checkJobs[1]]},canSave:false},group.get('document'));
  const {checks:individual}=JSON.parse(isolated.get('result'));
  assert.ok(individual[1].error);
  assert.deepEqual([individual[0],individual[2]],checks);
  // A stored component can expose text with the same name as a drawing
  // attribute. Reopen two placements together, then redraw the first one.
  const names = ['label','name','text','type','key','ref','id','title','children','value','style','className',
    'width','x','constructor','prototype','__proto__','toString','with-dash','two words','of','componentId',
    'position','w','h','y','properties','overrides','disabled','modelValue','count'];
  const defaults = names.map(property=>({property,value:'Sample'}));
  const labels = names.map((prop,i)=>({...text,prop,name:'Line '+i,text:'Sample',y:i*16}));
  const panel = {...frame,h:names.length*16};
  const stored = await run({...master,Key:'panel',Name:'Panel',Capture:{fonts,script:{defaults},
    spec:{...panel,children:[{...panel,children:labels}],picture:{...master.Capture.spec.picture,h:panel.h}}}});
  function page(Key) {
    const overrides = names.map((property,i)=>({property,value:Key+' '+i}));
    const values = Object.fromEntries(overrides.map(t=>[t.property,t.value]));
    const x = Key==='left' ? 8 : 20;
    const boxes = [{...panel,x,w:160,children:labels.map(l=>({t:'text',x:4,y:l.y,w:100,h:l.h}))}];
    return {Action:'capture',Kind:'screen',Key,Name:'Billing',Area:'Settings',Screen:'Billing',GroupKey:'billing',State:Key,Masters:{panel:stored.node},Links:{},
      Capture:{fonts,script:{instances:[{key:'panel',overrides}]},
        spec:{...panel,children:[{...panel,t:'instance',of:'panel',text:values,boxes}]}}};
  }
  const pages = [page('left'),page('right')];
  const grouped = await request({operation:'ui_import',arguments:{Action:'capture',Jobs:pages,Check:true},canSave:true},file);
  const saved = JSON.parse(grouped.get('result'));
  assert.equal(saved.drawings.length,2,saved.nextError);
  file = grouped.get('document');
  const placed = await readFigFile(file,{populate:'all'});
  const [left,right] = saved.drawings.map(draw=>placed.getNode(draw.node));
  const section = placed.getNode(left.parentId);
  assert.equal(section.type,'SECTION');
  assert.equal(section.name,'Billing');
  assert.equal(placed.getNode(section.parentId).name,'Settings');
  assert.equal(placed.getNode(placed.getNode(stored.node).parentId).name,'Components');
  assert.equal(right.parentId,section.id);
  assert.deepEqual([left.name,right.name],['left','right']);
  assert.equal(left.y,right.y);
  assert.ok(left.x+left.width < right.x && right.x+right.width < section.width);
  for (const [i,draw] of saved.drawings.entries()) {
    assert.equal(saved.checks[i].placement,true,saved.checks[i].problem);
    const copy = placed.getNode(draw.instances[0].node_id);
    assert.equal(copy.componentId,stored.node);
    const [body] = placed.getChildren(copy.id);
    assert.equal(body.x,i ? 20 : 8);
    assert.equal(body.width,160);
    const [line] = placed.getChildren(body.id);
    assert.equal(line.width,100);
    assert.equal(getLayerOverride(placed,line,'width'),100);
    assert.deepEqual(placed.getChildren(body.id).map(n=>n.text),names.map((_,j)=>pages[i].Key+' '+j));
  }
  const [first] = saved.drawings;
  const again = {...pages[0],Node:first.node,Snapshot:first.snapshot};
  const resized = again.Capture.spec.children[0].boxes[0].children[0];
  resized.x = 14;
  resized.w = 125;
  again.Capture.spec.children[0].text.label = 'Replaced';
  again.Capture.script.instances[0].overrides[0].value = 'Replaced';
  const redrawn = await run(again);
  assert.equal(redrawn.instances[0].node_id,first.instances[0].node_id);
  const repeatedState = (await readFigFile(file,{populate:'all'})).getNode(first.node);
  assert.deepEqual([repeatedState.parentId,repeatedState.x,repeatedState.y],[section.id,left.x,left.y]);
  assert.equal((await run({...again,Action:'check'})).placement,true);
  const stale = await run({...page('left'),Node:first.node,Action:'check'});
  assert.equal(stale.placement,false);
  assert.match(stale.problem,/Line 0.*label.*left 0.*Replaced/);
  // A component that is already placed can lose a layer, also one that the page gives its own text and size.
  const without = await run({...master,Key:'panel',Name:'Panel',Node:stored.node,Snapshot:stored.snapshot,Capture:{fonts,script:{defaults:defaults.slice(0,-1)},
    spec:{...panel,children:[{...panel,children:labels.slice(0,-1)}],picture:{...master.Capture.spec.picture,h:panel.h}}}});
  const shorter = await readFigFile(file,{populate:'all'});
  for (const [i,draw] of saved.drawings.entries()) {
    const [body] = shorter.getChildren(draw.instances[0].node_id), left = shorter.getChildren(body.id);
    assert.deepEqual(left.map(n=>n.text),names.slice(0,-1).map((_,j)=>i || j ? pages[i].Key+' '+j : 'Replaced'));
    assert.equal(left.at(-1).width,100);
  }
  // The pages changed with it, but nobody edited them. The result says so, and they can be drawn again.
  assert.deepEqual(without.moved[first.node][0],redrawn.snapshot);
  assert.deepEqual(without.moved[saved.drawings[1].node][0],saved.drawings[1].snapshot);
  again.Capture.script.instances[0].overrides.pop();
  again.Capture.spec.children[0].boxes[0].children.pop();
  delete again.Capture.spec.children[0].text.count;
  assert.equal((await run({...again,Snapshot:redrawn.snapshot})).preserved,true);
  assert.ok(!(await run({...again,Snapshot:without.moved[first.node].at(-1)})).preserved);

  // Two layers can share a name, also when each is in a row of its own. The one that stays keeps the size that the page gave it.
  for (const rows of [false,true]) {
    file = undefined;
    const row = (t,i) => ({...frame,name:'Row',y:i*16,h:16,children:[{...t,y:0}]});
    const sums = ['Subtotal','Total'].map((prop,i) => ({...text,prop,name:'Amount',text:prop,y:i*16}));
    const pair = (list,at=0) => ({...master,Key:'pair',Name:'Pair',Capture:{fonts,script:{defaults:list.map(t => ({property:t.prop,value:t.text}))},
      spec:{...frame,children:rows ? list.map((t,i) => row(t,i+at)) : list,picture:master.Capture.spec.picture}}});
    const box = (t,i) => ({t:'text',x:0,y:rows ? 0 : t.y,w:[50,100][i],h:16});
    const both = await run(pair(sums));
    const bill = await run({Action:'capture',Kind:'screen',Key:'bill',Name:'Bill',Masters:{pair:both.node},Links:{},
      Capture:{fonts,script:{instances:[{key:'pair',overrides:[]}]},spec:{...frame,children:[{...frame,t:'instance',of:'pair',text:{},
        boxes:sums.map((t,i) => rows ? {...row(t,i),children:[box(t,i)]} : box(t,i))}]}}});
    await run({...pair(sums.slice(1),1),Node:both.node,Snapshot:both.snapshot});
    const total = await readFigFile(file,{populate:'all'}), texts = n => n.type==='TEXT' ? [n] : total.getChildren(n.id).flatMap(texts);
    assert.deepEqual(texts(total.getNode(bill.instances[0].node_id)).map(n => [n.text,n.width]),[['Total',100]]);
  }

  // A new outline of the same size replaces the saved one, also where nothing else of the layer changed.
  file = undefined;
  const drawing = d => ({...master,Key:'shape',Name:'Shape',Capture:{fonts,script:{defaults:[]},spec:{...frame,picture:master.Capture.spec.picture,
    children:[{t:'svg',name:'shape',x:0,y:0,w:24,h:24,markup:`<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24"><path d="${d}" fill="#111111"/></svg>`}]}}});
  const outline = async job => {
    const { node } = await run(job), graph = await readFigFile(file,{populate:'all'}), shapes = n => n.type==='VECTOR' ? [n] : graph.getChildren(n.id).flatMap(shapes);
    return shapes(graph.getNode(node)).map(n => n.vectorNetwork.vertices.map(({x,y}) => [x,y]));
  };
  const shape = drawing('M0 0H24V24H0Z'), other = drawing('M0 0H24V24H12V12H0Z');
  const square = await outline(shape), corner = await outline({...other,Node:shape.Node,Snapshot:shape.Snapshot});
  file = undefined;
  assert.notDeepEqual(corner,square);
  assert.deepEqual(corner,await outline(drawing('M0 0H24V24H12V12H0Z')));
  file = undefined;

  const button = await run(master);
  const adopted = await run({...master,Node:'',Snapshot:'',PendingSnapshot:button.snapshot});
  assert.equal(adopted.node,button.node);
  assert.ok(!adopted.preserved);
  master.Snapshot=adopted.snapshot;
  const checked = await run({...master,Action:'check'});
  assert.ok(checked.placement && checked.interaction && checked.renders.length===2);
  const picture = {...master.Capture.spec.picture,backdrop:undefined};
  await assert.rejects(run({...master,Action:'check',
    Capture:{...master.Capture,spec:{...master.Capture.spec,picture}}}),
    /captured without the page behind it/);
  const home = { Action:'capture',Kind:'screen',Key:'home',Name:'Home',Area:'Orders',Screen:'Home',State:'Default',GroupKey:'home',Masters:{button:button.node},Links:{},
    Capture:{script:{instances:[{key:'button',overrides:[{property:'Label',value:''}]}]},
      spec:{...frame,children:[{...frame,t:'instance',of:'button',text:{Label:''}}]}} };
  const source = await run(home);
  const instance = source.instances[0].node_id;
  const next = { Action:'capture',Kind:'screen',Key:'next',Name:'Next',Area:'Receipts',Screen:'Next',State:'Paid',GroupKey:'next',Masters:{},Links:{},
    Capture:{script:{},spec:{...frame,children:[
      {...frame,t:'image',name:'Picture',w:16,h:16,src:'data:image/png;base64,'+pixel},
      {...frame,t:'svg',name:'Icon',x:30,w:16,h:16,markup:'<svg width="16" height="16"><path d="M0 0 L16 0 L8 16 Z" fill="#123456"/></svg>'},
      {...frame,name:'Nested',x:60,w:16,h:16},
    ]}} };
  const target = await run(next);
  assert.ok(target.unchanged.includes(button.node));
  assert.ok(target.unchanged.includes(source.node));
  // An image is a page layer too. A replacement of the same type must
  // never inherit the click just because it occupies the same position.
  const prior = file;
  const pictureId = target.layers.Picture[0];
  assert.ok(pictureId);
  const illustrated = {...next, Links:{[pictureId]:source.node}};
  const click = {links:[{layer_name:'Picture',destination_key:'home'}]};
  const pictureLink = {...illustrated,Action:'flow',Capture:undefined,Targets:{home:source.node},LayerCounts:{Picture:1,Icon:1},Flow:click};
  const badLink = {...pictureLink,Flow:{links:[{layer_name:'Icon',destination_key:'home'},{layer_name:'Missing',destination_key:'home'}]}};
  const back = {...home,Action:'flow',Capture:undefined,Targets:{next:target.node},Flow:{links:[{instance_id:instance,destination_key:'next'}]}};
  const undo = {...pictureLink,Flow:{links:[{layer_name:'Picture',remove:true}]}};
  const refused = await flows([badLink,{...pictureLink,Snapshot:'stale'}]);
  assert.ok(refused.preserved);
  assert.match(refused.drawings[0].error,/layer_number/);
  assert.match(refused.drawings[1].error,/changed/);
  // A frame moved inside another frame can no longer be a navigation target.
  const nested = {...back,Targets:{next:target.layers.Nested[0]}};
  const linkedPages = await flows([pictureLink,badLink,back,nested,undo]);
  assert.match(linkedPages.drawings[1].error,/layer_number/);
  assert.equal(linkedPages.drawings[0].node,target.node);
  assert.equal(linkedPages.drawings[2].node,source.node);
  assert.ok(linkedPages.drawings[3].error);
  assert.equal(linkedPages.drawings[4].snapshot,linkedPages.drawings[0].snapshot);
  assert.ok(linkedPages.unchanged.includes(button.node));
  assert.ok(!linkedPages.unchanged.includes(source.node));
  assert.ok((await run({...next,Action:'check'})).interaction);
  assert.ok((await run({...home,Action:'check',Links:{[instance]:target.node}})).interaction);
  file = prior;
  illustrated.Snapshot = (await run(pictureLink)).snapshot;
  const redrawnPage = await run(illustrated);
  assert.equal(redrawnPage.layers.Picture[0],pictureId);
  assert.ok((await run({...illustrated,Action:'check'})).interaction);
  for (const duplicate of [false,true]) {
    const changed = structuredClone(illustrated);
    const parts = changed.Capture.spec.children;
    if (duplicate) parts.push({...parts[0],x:90});
    else parts[0].name = 'Unrelated';
    await assert.rejects(run(changed), /add_ui_flow.*Picture/);
  }
  const retired = await run({...illustrated,Links:{},Retired:illustrated.Links});
  assert.ok((await run({...illustrated,Snapshot:retired.snapshot,Action:'check',Links:{}})).interaction);
  file = prior;
  const pair = structuredClone(next);
  pair.Capture.spec.children.push({...pair.Capture.spec.children[0],x:90});
  const two = await run(pair);
  const linkSecond = {...pair,Action:'flow',LayerCounts:{Picture:2},Snapshot:two.snapshot,Targets:{home:source.node},
    Flow:{links:[{layer_name:'Picture',layer_number:2,destination_key:'home'}]}};
  await assert.rejects(run({...linkSecond,Flow:click}), /layer_number/);
  pair.Snapshot = (await run(linkSecond)).snapshot;
  pair.Links = {[two.layers.Picture[1]]:source.node};
  assert.ok((await run({...pair,Action:'check'})).interaction);
  pair.Capture.spec.children.pop();
  await assert.rejects(run(pair), /add_ui_flow.*Picture.*2/);
  file = prior;
  // A numbered button can stay at the same position while the row
  // it belongs to changes. Both the button and row labels matter.
  for (const [name,layout] of [
    ['open','heading'],['Open'],['button'],['open','flat'],['button','flat'],['instance'],
    ['button','columns'],['open','divider'],['open','mixed'],['Open','nested'],['Open','mixed nested'],
  ]) {
    const flat=layout==='flat', columns=layout==='columns' || layout==='divider';
    const mixed=layout==='mixed' || layout==='mixed nested', nested=layout==='nested' || layout==='mixed nested';
    const heading=layout==='heading' || mixed || nested;
    file=prior;
    const rows = structuredClone(next);
    rows.Capture.fonts=fonts;
    const placed=name==='instance';
    if (placed) {
      rows.Masters=home.Masters;
      rows.Capture.script.instances=[{key:'button'},{key:'button'}];
    }
    const titles=mixed ? ['Alpha','Beta','Gamma'] : ['Alpha','Beta'];
    const selected=titles.length-1, previous=titles[selected];
    rows.Capture.spec.children=titles.flatMap((label,i)=>{
      const action=mixed && i===1 ? 'View' : 'Open';
      const open = {...frame,name:nested?action:name==='button'?'button':'open',x:50,h:20,w:60,
        children:[{...text,prop:undefined,name:action,text:action}]};
      const actions = {...frame,name:'actions',w:190,h:20,children:[
        open,{...frame,name:'button',x:120,h:20,w:60,children:[{...text,prop:undefined,name:'Edit',text:'Edit'}]},
      ]};
      const control = placed ? {...frame,t:'instance',of:'button',x:50} : name==='button' ? actions : open;
      const children=[{...text,prop:undefined,name:label,text:label,trunc:false},control];
      return flat ? children.map(c=>({...c,y:36*i})) : [{...frame,name:'row',y:36*i,h:36,children}];
    });
    const spec=rows.Capture.spec;
    if (columns) {
      const column=(name,index)=>({...frame,name,children:spec.children.map(row=>({...row.children[index],y:row.y}))});
      spec.children=[column('titles',0),column('controls',1)];
      if (layout==='divider') spec.children[1].children.splice(1,0,{...frame,name:'divider',y:30,h:1});
    }
    if (heading) spec.children.unshift({...text,prop:undefined,name:'Users',text:'Users',trunc:false});
    const table=await run(rows);
    const number=name==='button' || mixed || nested ? 3 : 2;
    const id=placed ? table.instances[1].node_id : table.layers[name][number-1];
    const link=placed ? {instance_id:id} : {layer_name:name,layer_number:number};
    rows.Snapshot=(await run({...rows,Action:'flow',LayerCounts:placed ? {} : {[name]:table.layers[name].length},Targets:{home:source.node},
      Flow:{links:[{...link,destination_key:'home'}]}})).snapshot;
    rows.Links = {[id]:source.node};
    const repeatedRows = await run(rows);
    const refusal = placed ? /add_ui_flow/ : new RegExp('add_ui_flow.*'+name+' #'+number);
    const title=(job,i)=>{
      const children=job.Capture.spec.children;
      if (columns) return children[0].children[i];
      if (flat) return children[2*i];
      return children[heading ? i+1 : i].children[0];
    };
    for (const deferred of [false,true]) {
      const changed=structuredClone(rows);
      title(changed,selected).name=title(changed,selected).text='Other';
      changed.Redraw={Layer:repeatedRows.layers[previous][0],Before:previous,Text:'Other',Name:'Other',Width:40,Room:50};
      if (deferred) { changed.Deferred=changed.Links; changed.Links={}; }
      await assert.rejects(run(changed), refusal);
      const swapped=structuredClone(rows);
      if (deferred) { swapped.Deferred=swapped.Links; swapped.Links={}; }
      [title(swapped,0).text,title(swapped,selected).text]=[previous,'Alpha'];
      await assert.rejects(run(swapped), refusal);
      if (mixed && nested) {
        // A label in the button's column is not a complete action.
        const loose=structuredClone(rows);
        const middle=loose.Capture.spec.children[2].children;
        middle[1]={...middle[1].children[0],text:'Details'};
        if (deferred) { loose.Deferred=loose.Links; loose.Links={}; }
        await assert.rejects(run(loose), refusal);
      }
    }
    if (flat || columns) continue;
    if (heading) {
      const rename=structuredClone(rows);
      rename.Capture.spec.children[selected+1].children[1].children[0].text='Close';
      await assert.rejects(run(rename), refusal);
    }
    // The heading and a neighboring row may change independently,
    // even with another action or a button named after its own text.
    const linkedFile=file;
    for (const before of heading ? ['Users',titles[selected-1]] : ['Alpha']) {
      const after=before==='Users' ? 'Members' : 'Delta';
      for (const deferred of mixed || nested ? [false,true] : [false]) {
        const adjacent=structuredClone(rows);
        const label=before==='Users' ? adjacent.Capture.spec.children[0] : title(adjacent,selected-1);
        label.name=label.text=after;
        if (deferred) { adjacent.Deferred=adjacent.Links; adjacent.Links={}; }
        if (heading) {
          file=linkedFile;
          const full=structuredClone(adjacent);
          await run(full);
          assert.ok((await run({...full,Action:'check',Links:rows.Links,Deferred:{}})).interaction);
        }
        file=linkedFile;
        adjacent.Redraw={Layer:repeatedRows.layers[before][0],Before:before,Text:after,Name:after,Width:60,Room:100};
        assert.ok((await run(adjacent)).redrawn);
        if (mixed || nested) assert.ok((await run({...adjacent,Action:'check',Links:rows.Links,Deferred:{}})).interaction);
      }
    }
  }
  file=prior;
  // Different labels distinguish two buttons even inside the same frame.
  const menu=structuredClone(next);
  menu.Capture.fonts=fonts;
  menu.Capture.spec.children=[{...frame,name:'main',children:[
    {...text,prop:undefined,name:'Title',text:'Title',trunc:false},
    ...['Save','Cancel'].map((label,i)=>({...frame,name:'button',x:60*i,y:20,w:60,h:20,
      children:[{...text,prop:undefined,name:label,text:label}]})),
  ]}];
  const buttons=await run(menu);
  menu.Snapshot=(await run({...menu,Action:'flow',LayerCounts:{button:2},Targets:{home:source.node},
    Flow:{links:[{layer_name:'button',layer_number:1,destination_key:'home'}]}})).snapshot;
  menu.Links={[buttons.layers.button[0]]:source.node};
  for (const i of [1,2]) {
    const changed=structuredClone(menu);
    const label=changed.Capture.spec.children[0].children[i].children[0];
    label.text=i===1 ? 'Send' : 'Save';
    await assert.rejects(run(changed), /add_ui_flow.*button #1/);
  }
  const heading=menu.Capture.spec.children[0].children[0];
  heading.name=heading.text='Home';
  menu.Redraw={Layer:buttons.layers.Title[0],Before:'Title',Text:'Home',Name:'Home',Width:40,Room:60};
  assert.ok((await run(menu)).redrawn);
  file=prior;
  // Change inherited content, reopen, then update the dependent screen.
  // Its explicit empty override and its placement must remain independent.
  master.Capture.spec.children.push({...text,prop:undefined,name:'Hint',text:'New',y:22});
  const changed = await run(master);
  assert.ok(!changed.preserved && changed.node===button.node);
  assert.ok(!changed.unchanged.includes(source.node));
  assert.ok(changed.unchanged.includes(target.node));
  // Check the saved assignment before recapture can recreate it from the script.
  const updated = await readFigFile(file,{populate:'all'});
  const property = updated.getNode(button.node).componentPropertyDefinitions.find(p=>p.name==='Label');
  assert.ok(property);
  assert.equal(updated.getNode(instance).componentPropertyAssignments[property.id],'');
  assert.equal(updated.getChildren(instance).find(n=>n.name==='Label').text,'');
  assert.equal(updated.getChildren(instance).find(n=>n.name==='Hint').text,'New');
  const recaptured = await run(home);
  assert.ok(!recaptured.preserved && recaptured.node===source.node);
  assert.equal(recaptured.instances[0].node_id,instance);
  home.Links[instance]=target.node;
  const linked=await run({...home,Action:'flow',Targets:{next:target.node},Flow:{links:[{instance_id:instance,destination_key:'next'}]}});
  home.Snapshot=linked.snapshot;
  const deferred = await run({...home,Links:{},Deferred:home.Links});
  home.Snapshot=deferred.snapshot;
  assert.ok((await run({...home,Action:'check',Links:{},Deferred:home.Links})).interaction);
  assert.ok((await run({...home,Action:'check'})).interaction);
  const linkedFile=file;
  const pruned=await run({...home,Links:{},Deferred:{[instance]:'missing'}});
  assert.deepEqual(pruned.missingDestinations,[instance]);
  assert.ok((await run({...home,Action:'check',Links:{}})).interaction);
  file=linkedFile;
  const removed=await run({...home,Action:'flow',Masters:{},Links:{},Flow:{links:[{instance_id:instance,remove:true}]}});
  home.Snapshot=removed.snapshot;
  assert.ok((await run({...home,Action:'check',Links:{}})).interaction);
  home.Snapshot=(await run({...home,Action:'flow',Targets:{next:target.node},Flow:{links:[{instance_id:instance,destination_key:'next'}]}})).snapshot;
  const repeated=await run(home);
  assert.ok(!repeated.preserved && repeated.node===source.node && repeated.instances[0].node_id===instance);
  const graph = await readFigFile(file,{populate:'all'});
  assert.equal(graph.getNode(button.node).type,'COMPONENT');
  assert.equal(graph.getNode(instance).componentId,button.node);
  assert.equal(graph.getChildren(button.node)[0].text,'Save');
  assert.equal(graph.getChildren(instance)[0].text,'');
  assert.ok([...graph.nodes.values()].some(n=>n.type==='VECTOR'));
  assert.ok([...graph.nodes.values()].some(n=>n.fills?.some(f=>f.type==='IMAGE')));
  assert.ok(listPrototypeLinks(graph,source.node).some(l=>l.nodeId===instance &&
    l.trigger==='ON_CLICK' && l.destinationId===target.node));
  assert.equal(graph.getChildren(button.node)[0].fontFamily,'Capture Test');
  // A page keeps its check across a design edit only if the edit left the
  // page, its component and the page behind its link alone.
  const saw = {};
  for (const job of [home,master]) saw[job.Node]=(await run({...job,Action:'check'})).proof;
  const proven = async () => JSON.parse((await request({operation:'ui_import',arguments:{Action:'prove',Proofs:saw},canSave:false},file)).get('result')).unchanged;
  assert.deepEqual((await proven()).sort(),[source.node,button.node,target.node].sort());
  // Save an owner's text override separately from a change to the placement.
  const original = file;
  const edited = await readFigFile(file,{populate:'all'});
  // Use the unbound text layer, so an explicit component property cannot
  // mask a descendant edit when the document is reopened.
  const label = edited.getChildren(instance).find(n=>n.name==='Hint');
  assert.ok(label);
  replaceText(edited,label,'Owner label');
  const override = await new IORegistry(BUILTIN_IO_FORMATS).writeDocument('fig',edited,{renderThumbnail:false});
  file = new Blob([override.data]);
  const reopened = await readFigFile(file,{populate:'all'});
  assert.deepEqual(await proven(),[button.node]);
  const hint = reopened.getChildren(instance).find(n=>n.name==='Hint');
  assert.equal(hint.text,'Owner label');
  assert.equal(getLayerOverride(reopened,hint,'text'),'Owner label');
  assert.equal(reopened.getChildren(button.node).find(n=>n.name==='Hint').text,'New');
  assert.equal((await run(home)).preserved,true,'Recapture must preserve instance overrides.');
  const mixed = await request({operation:'ui_import',arguments:{Action:'capture',Check:true,Jobs:[home,{...next,Key:'another',Node:'',Snapshot:''}]},canSave:true},file);
  const batch = JSON.parse(mixed.get('result'));
  assert.ok(batch.drawings[0].preserved && !batch.drawings[1].preserved);
  const kept = await readFigFile(mixed.get('document'),{populate:'all'});
  assert.equal(kept.getChildren(instance).find(n=>n.name==='Hint').text,'Owner label');
  file = original;
  const movedRoot = await readFigFile(file,{populate:'all'});
  movedRoot.updateNode(home.Node,{x:249});
  const owner = await new IORegistry(BUILTIN_IO_FORMATS).writeDocument('fig',movedRoot,{renderThumbnail:false});
  file = new Blob([owner.data]);
  assert.equal((await run(home)).preserved,true,'Do not undo an owner move during a recapture.');
  graph.updateNode(instance,{x:17});
  const {data}=await new IORegistry(BUILTIN_IO_FORMATS).writeDocument('fig',graph,{renderThumbnail:false});
  file=new Blob([data]);
  assert.equal((await run(home)).preserved,true);
  const moved = await run({...home,Action:'check'});
  assert.equal(moved.placement,false);
  assert.equal(moved.interaction,true);
  file=undefined;
  const restored=await run(master);
  assert.ok(restored.recreated && !restored.preserved);
  console.log('The imported master, instance, image, vector and click destination survived export.');
}
