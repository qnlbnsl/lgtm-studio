import assert from 'node:assert/strict';
import { createRequire } from 'node:module';
import { BUILTIN_IO_FORMATS, IORegistry } from '@open-pencil/core/io';
import { readFigFile } from '@open-pencil/core/io/formats/fig';
import { verifyDrawingWriter } from './ui-write-verify.mjs';
import { knownRoots, readRecords } from './ui-records.mjs';
import { SceneGraph } from '@open-pencil/scene-graph';
import { setLayerOverride } from '@open-pencil/scene-graph/instances';
import { checkedRoots, checkProofs, snapshot } from './ui-spec.mjs';

// A drawing that stays open answers as a new process does, and a save keeps the pages that it never loaded.
export async function verifyOpenDrawing(request, close) {
  await verifyDrawingWriter();
  const pixel = 'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII=';
  const frame = { t:'frame',name:'Page',x:0,y:0,w:200,h:80 }, picture = { x:0,y:0,w:200,h:80,backdrop:pixel };
  const colour = bg => ({ ...frame,bg,w:40,h:20 });
  const button = (Key,bg) => ({ Action:'capture',Kind:'component',Key,Name:'Button',Masters:{},Links:{},Capture:{ script:{},spec:{ ...frame,w:40,h:20,children:[colour(bg)],picture:{ ...picture,w:40,h:20 } } } });
  const screen = (Area,masters,of) => ({ Action:'capture',Kind:'screen',Key:Area.toLowerCase(),Name:Area,Area,Screen:Area,GroupKey:Area,Masters:masters,Links:{},
    Capture:{ script:{ instances:[{ key:of }] },spec:{ ...frame,children:[{ ...colour(),t:'instance',of,text:{},x:20,y:20 },{ ...frame,t:'image',name:'Picture',w:16,h:16,src:'data:image/png;base64,'+pixel }],picture } } });
  let file;
  const run = async (Action,Jobs,more) => {
    const reply = await request({ operation:'ui_import',arguments:{ Action,...more,...(Jobs && { Jobs:Jobs.map(j => ({ ...j,Action })) }) },canSave:Action==='capture' || Action==='flow' },file);
    file = reply.get('document') ?? file;
    return JSON.parse(reply.get('result'));
  };
  const save = async (Action,jobs) => {
    const result = await run(Action,jobs);
    result.drawings.forEach((d,i) => { assert.ok(!d.error && d.node,d.error); Object.assign(jobs[i],{ Node:d.node,Snapshot:d.snapshot }); });
    return result;
  };
  const read = async () => readFigFile(file,{ populate:'all' });
  // Both components have the same name.
  const buttons = [button('one','#ff0000'),button('two','#00ff00')];
  await save('capture',buttons);
  const masters = { one:buttons[0].Node,two:buttons[1].Node };
  const screens = [screen('Orders',masters,'one'),screen('Receipts',masters,'two'),screen('Billing',masters,'two')];
  for (const s of screens) await save('capture',[s]);
  const graph = await read();
  for (const s of screens) assert.equal(graph.getChildren(s.Node)[0].componentId,masters[s.Capture.script.instances[0].key]);
  // A page that stays unloaded also keeps its variable.
  const variable = graph.createVariable('Opacity','FLOAT',graph.createCollection('Values').id,100);
  graph.bindVariable(screens[1].Node,'opacity',variable.id);
  file = new Blob([(await new IORegistry(BUILTIN_IO_FORMATS).writeDocument('fig',graph,{ renderThumbnail:false })).data]);
  screens[1].Snapshot = snapshot(await read(),(await read()).getNode(screens[1].Node));

  const flow = { ...screens[0],LayerCounts:{ Picture:1 },Targets:{ there:screens[2].Node },Flow:{ links:[{ layer_name:'Picture',destination_key:'there' }] } };
  const kept = async (action,jobs,changed) => {
    const before = await read(), was = readRecords(await file.arrayBuffer()), planned = structuredClone(jobs);
    const result = await save(action,jobs);
    const after = await read(), is = readRecords(await file.arrayBuffer());
    // What the answer says about the pages that were not loaded is what a whole drawing says.
    const now = checkedRoots(after,planned), then = checkedRoots(before,planned);
    assert.deepEqual(result.unchanged.toSorted(),[...then.keys()].filter(id => then.get(id)===now.get(id)).sort());
    assert.deepEqual(knownRoots(is,new Set()).sort(),[...now.keys()].sort());
    const pages = graph => graph.getPages().filter(p => !changed.includes(p.name)).map(p => [p.name,...p.childIds.flatMap(id => [id,snapshot(graph,graph.getNode(id))])]);
    assert.deepEqual(pages(after),pages(before));
    assert.ok(Object.keys(after.getNode(screens[1].Node).boundVariables).length,'The page lost its variable.');
    assert.deepEqual([after.variables,after.variableCollections],[before.variables,before.variableCollections]);
    for (const [id,r] of was.all) if (!changed.includes(before.getNode(was.pageOf(id))?.name)) assert.deepEqual(is.all.get(id)?.value,r.value);
    return result;
  };
  await kept('flow',[flow],['Orders']);
  screens[0].Snapshot = flow.Snapshot;
  screens[0].Links = Object.fromEntries((await read()).getChildren(screens[0].Node).filter(n => n.name==='Picture').map(n => [n.id,screens[2].Node]));
  // The page behind the link is not needed for this capture, and the link stays.
  screens[0].Capture.spec.children[0].x = 30;
  await kept('capture',[screens[0]],['Orders']);
  const { moved } = await kept('capture',[Object.assign(buttons[1],{ Capture:button('two','#0000ff').Capture })],['Components','Receipts','Billing']);
  assert.ok(!moved?.[screens[0].Node]);

  // The exporter would rewrite this archive whole. Reject the unsupported image before editing it.
  const original = file;
  const { unzipSync,zipSync } = createRequire(new URL('../fig/src/archive/index.ts',import.meta.url))('fflate');
  const parts = unzipSync(new Uint8Array(await file.arrayBuffer())), image = Object.keys(parts).find(name => name.startsWith('images/'));
  parts['images/'+'0'.repeat(40)] = parts[image];
  file = new Blob([zipSync(parts,{ level:0 })]);
  const malformed = file;
  const rejected = await run('flow',[{...flow,Snapshot:screens[0].Snapshot,Links:screens[0].Links}]);
  assert.match(rejected.error,/image.*name/);
  assert.equal(file,malformed);
  file = original;

  const checks = [[0],[1],[0,2],[2,1]].map(list => () => run('check',list.map(i => screens[i])));
  const fresh = [];
  for (const check of checks) { close(); fresh.push(await check()); }
  assert.ok(fresh.every(({ checks }) => checks.every(c => c.placement && c.interaction && c.proof)),JSON.stringify(fresh.map(f => f.checks.map(({ renders,...c }) => c))));
  close();
  for (const i of [3,0,2,1,0,3]) assert.deepEqual(await checks[i](),fresh[i]);
  // An instance is not a board. Preserve both healthy results around it,
  // including their original order and saved proofs.
  const invalid = {...screens[0],Node:(await read()).getChildren(screens[0].Node)[0].id};
  const separate = await run('check',[screens[0],invalid,screens[1]]);
  assert.deepEqual(separate.checks[0],fresh[0].checks[0]);
  assert.match(separate.checks[1].error,/Expected a screen or a component/);
  assert.deepEqual(separate.checks[2],fresh[1].checks[0]);
  const Proofs = Object.fromEntries(fresh.flatMap(({ checks },i) => checks.map((c,j) => [screens[[[0],[1],[0,2],[2,1]][i][j]].Node,c.proof])));
  assert.deepEqual((await run('prove',undefined,{ Proofs })).unchanged.toSorted(),[...Object.values(masters),...screens.map(s => s.Node)].sort());
  await verifyNestedProofs(request,close);
  console.log('The open drawing answered as a new one, and every page that it had not loaded survived the save.');
}

// Independent pages use one button, which places an icon. Only one copy has a local override.
async function verifyNestedProofs(request,close) {
  const graph = new SceneGraph(), canvas = graph.getPages()[0].id;
  const icon = graph.createNode('COMPONENT',canvas,{ name:'Icon',width:25,height:25 });
  graph.createNode('RECTANGLE',icon.id,{ name:'Mark',width:15,height:20 });
  const button = graph.createNode('COMPONENT',canvas,{ name:'Button',width:100,height:50 });
  const nested = graph.createInstance(icon.id,button.id);
  const screens = ['Orders','Receipts','Billing'].map(name => graph.createNode('FRAME',graph.addPage(name).id,{ name }));
  const users = screens.map(s => graph.createInstance(button.id,s.id).id);
  const mark = (g,id) => g.getChildren(g.getChildren(id)[0].id)[0];
  const local = mark(graph,users[0]);
  graph.updateNode(local.id,{ opacity:0.35 });
  setLayerOverride(graph,local,'opacity',0.35);
  const file = new Blob([(await new IORegistry(BUILTIN_IO_FORMATS).writeDocument('fig',graph,{ renderThumbnail:false })).data]);
  const records = readRecords(await file.arrayBuffer()), saved = await readFigFile(file,{ populate:'all' });
  assert.deepEqual(users.map(id => Math.round(mark(saved,id).opacity*100)),[35,100,100]);
  const expected = [icon.id,button.id,...screens.map(s => s.id)].sort();
  assert.deepEqual([...checkedRoots(saved).keys()].sort(),expected);
  assert.deepEqual(knownRoots(records,new Set()).sort(),expected);
  assert.deepEqual(knownRoots(records,new Set([canvas])).sort(),screens.map(s => s.id).sort());

  const prove = checkProofs(saved,()=>[]);
  const proofs = screens.map(s => prove(saved.getNode(s.id)));
  close();
  for (const i of [0,2,1,0]) {
    const args = { Action:'prove',Proofs:{ [screens[i].id]:proofs[i].proof } };
    const reply = await request({ operation:'ui_import',arguments:args,canSave:false },file);
    assert.deepEqual(JSON.parse(reply.get('result')).unchanged.sort(),[icon.id,button.id,screens[i].id].sort());
  }

  // Simulate an incomplete write. Two copies retain the previous width even
  // though every master is current. No placement was edited by the owner.
  const before = checkedRoots(saved), guards = screens.map(s => snapshot(saved,saved.getNode(s.id)));
  assert.deepEqual(users.map(id => mark(saved,id).width),[15,15,15]);
  for (const id of users.slice(1)) mark(saved,id).width = 20;
  assert.deepEqual(users.map(id => mark(saved,id).width),[15,20,20]);
  const after = checkedRoots(saved), again = checkProofs(saved,()=>[]);
  for (const [i,s] of screens.entries()) {
    assert.equal(snapshot(saved,saved.getNode(s.id)),guards[i]);
    assert.equal(before.get(s.id)===after.get(s.id),i===0);
    assert.equal(again(saved.getNode(s.id)).proof===proofs[i].proof,i===0);
  }

  // A cycle or a missing master prevents the archive index from certifying any of the users.
  const link = records.all.get(nested.id).symbolData;
  link.symbolID = records.all.get(users[0]).symbolData.symbolID;
  assert.deepEqual(knownRoots(records,new Set()),[icon.id]);
  delete link.symbolID;
  assert.deepEqual(knownRoots(records,new Set()),[icon.id]);
}
