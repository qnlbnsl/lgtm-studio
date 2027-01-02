import assert from 'node:assert/strict';
import { SceneGraph, setPrototypeLink, listPrototypeLinks } from '@open-pencil/scene-graph';
import { BUILTIN_IO_FORMATS, IORegistry } from '@open-pencil/core/io';
import { readFigFile } from '@open-pencil/core/io/formats/fig';
import { zstdCompressSync } from 'node:zlib';
import { figmaSchema } from '../kiwi/src/fig/index.ts';
import { ByteBuffer, compileSchema } from '../kiwi/src/schema-runtime/index.ts';
import { writeFigArchive } from '../fig/src/archive/index.ts';
import { drawingSource, openDrawingReader } from './ui-read.mjs';
import { editDrawing, verifyEdits } from './ui-write.mjs';
import { snapshot } from './ui-spec.mjs';

// Always run against the actual archive writer and reader shipped in this image.
export async function verifyDrawingReader() {
  const source = new SceneGraph();
  const [library] = source.getPages();
  const home = source.addPage('Home'), detail = source.addPage('Detail');
  const node = (type,parent,name) => source.createNode(type,parent.id,{name});
  const icon = node('COMPONENT',library,'Icon');
  node('RECTANGLE',icon,'Shape');
  const button = node('COMPONENT',library,'Button');
  source.createInstance(icon.id,button.id);
  const unused = node('COMPONENT',library,'Button');
  const section = node('SECTION',home,'Screens');
  const a = node('FRAME',section,'A'), b = node('FRAME',section,'B');
  const destination = node('FRAME',detail,'Detail');
  const instance = source.createInstance(button.id,a.id);
  const link = node('RECTANGLE',a,'Click');
  setPrototypeLink(source,link.id,{destinationId:destination.id});
  const variable = source.createVariable('Opacity','FLOAT',source.createCollection('Values').id,100);
  source.bindVariable(a.id,'opacity',variable.id);
  const write = async () => (await new IORegistry(BUILTIN_IO_FORMATS)
    .writeDocument('fig',source,{renderThumbnail:false})).data;
  const bytes = await write();
  const reader = openDrawingReader(bytes);
  assert(reader.matches(bytes));
  assert.deepEqual(reader.users(button.id),[instance.id]);
  const full = await readFigFile(new Blob([bytes]),{populate:'all'});
  const check = async () => {
    const {graph,selected,total} = await reader.read([a.id]);
    assert(selected < total);
    assert(!graph.getNode(unused.id) && !graph.getNode(b.id));
    for (const id of [a.id,button.id,icon.id,destination.id]) {
      assert.equal(snapshot(graph,graph.getNode(id)),snapshot(full,full.getNode(id)));
    }
    assert.equal(listPrototypeLinks(graph,a.id)[0].destinationId,destination.id);
    assert.deepEqual(graph.getNode(a.id).boundVariables,full.getNode(a.id).boundVariables);
    const glyph = g => g.getChildren(g.getChildren(instance.id)[0].id)[0];
    assert.equal(glyph(graph).width,glyph(full).width);
    return graph;
  };
  const first = await check();
  first.updateNode(a.id,{opacity:0.5});
  assert(!(await reader.read([b.id])).graph.getNode(a.id));
  await check();
  source.updateNode(a.id,{name:'Renamed'});
  assert(!reader.matches(await write()));
  assert.throws(()=>openDrawingReader(bytes,{maxBytes:1}),{code:'limit'});
  assert.throws(()=>openDrawingReader(bytes,{maxInflated:64}),{code:'limit'});
  assert.throws(()=>openDrawingReader(bytes.slice(0,-1)),{code:'invalid'});
  source.deleteNode(destination.id);
  const withoutDestination = openDrawingReader(await write());
  assert.deepEqual(withoutDestination.record(link.id).links,[]);
  assert((await withoutDestination.read([a.id])).graph.getNode(a.id));
  await isolatedOverrides();
  console.log('The bounded reader kept the nested definition, binding and destination without loading adjacent screens.');
}

// Encode ordinary editor records independently of the import writer. A
// projection of the adjacent screen must not depend on their override types.
async function isolatedOverrides() {
  const source = new SceneGraph(), page = source.getPages()[0];
  const node = (type,name) => source.createNode(type,page.id,{name});
  const master = node('COMPONENT','Master'), nested = node('COMPONENT','Nested');
  const swap = node('COMPONENT','Swap'), good = node('FRAME','Good'), other = node('FRAME','Other');
  source.createInstance(nested.id,master.id);
  const instance = source.createInstance(master.id,other.id);
  const bytes = (await new IORegistry(BUILTIN_IO_FORMATS).writeDocument('fig',source,{renderThumbnail:false})).data;
  const {raw,schemaDeflated} = drawingSource(openDrawingReader(bytes));
  const {schema} = compileSchema(figmaSchema), format = schema.definition('Message');
  const message = schema.decode(format,new ByteBuffer(raw));
  const record = id => message.nodeChanges.find(n=>n.guid.sessionID+':'+n.guid.localID===id);
  const entry = record(instance.id), data = entry.symbolData;
  const url = [{actions:[{connectionType:'URL',connectionURL:'https://example.org/'}]}];
  const path = {guidPath:{guids:[record(source.getChildren(master.id)[0].id).guid]}};
  const archive = () => {
    const buffer = new ByteBuffer();
    schema.encode(format,message,buffer);
    return openDrawingReader(writeFigArchive({schemaDeflated,kiwiData:buffer.toUint8Array(),
      compress:zstdCompressSync,images:[],thumbnailPNG:new Uint8Array(),metaJSON:'{}'}));
  };
  // The missing destination is needed to check Other's click. A master
  // update or a flow *to* Other only needs to preserve that click.
  entry.prototypeInteractions = [{actions:[{connectionType:'INTERNAL_NODE',transitionNodeID:{sessionID:72,localID:93}}]}];
  const dangling = archive();
  await assert.rejects(dangling.read([other.id],{links:'direct'}),/Missing navigation destination/);
  const jobs = [{Action:'capture',Kind:'component',Node:master.id,Masters:{},Key:'master'}];
  const edited = await editDrawing(dangling,jobs,graph=>{
    graph.updateNode(master.id,{width:130});
    return {changed:true,edits:[{id:master.id}]};
  });
  const changed = openDrawingReader(edited.data);
  await verifyEdits(changed,edited.proof,jobs);
  assert.deepEqual(changed.record(instance.id).links,['72:93']);
  const flow = [{Action:'flow',Kind:'screen',Node:good.id,Masters:{},Targets:{other:other.id},
    Flow:{links:[{destination_key:'other'}]}}];
  const linked = await editDrawing(changed,flow,graph=>{
    setPrototypeLink(graph,good.id,{destinationId:other.id});
    return {changed:true,edits:[{id:good.id}]};
  });
  const saved = openDrawingReader(linked.data);
  await verifyEdits(saved,linked.proof,flow);
  assert.deepEqual(saved.record(good.id).links,[other.id]);
  assert.deepEqual(saved.record(instance.id).links,['72:93']);
  assert((await saved.read([good.id],{links:'direct'})).graph.getNode(other.id));
  await assert.rejects(saved.read([other.id],{links:'direct'}),/Missing navigation destination/);
  entry.prototypeInteractions = url;
  assert.deepEqual(archive().record(instance.id).links,[]);
  for (const change of [{overriddenSymbolID:record(swap.id).guid},{styleIdForFill:{guid:record(swap.id).guid}},
    {prototypeInteractions:[{actions:[{transitionNodeID:record(good.id).guid}]}]}]) {
    data.symbolOverrides = [{...path,...change}];
    const reader = archive();
    assert((await reader.read([good.id])).graph.getNode(good.id));
    if (change.overriddenSymbolID) {
      const {graph} = await reader.read([other.id]);
      assert.equal(graph.getChildren(instance.id)[0].componentId,swap.id);
      assert.deepEqual(reader.dependents([swap.id]),{masters:[swap.id],screens:[other.id]});
    } else await assert.rejects(reader.read([other.id]),{code:'unsupported'});
    if (change.prototypeInteractions) assert.deepEqual(reader.users(good.id),[instance.id]);
    const jobs = [{Action:'capture',Kind:'screen',Node:good.id,Masters:{},Key:'good'}];
    const result = await editDrawing(reader,jobs,graph=>{
      graph.updateNode(good.id,{opacity:0.75});
      return {changed:true,edits:[{id:good.id}]};
    });
    const saved = openDrawingReader(result.data);
    await verifyEdits(saved,result.proof,jobs);
    const original = reader.record(instance.id), after = saved.record(instance.id);
    assert.deepEqual(drawingSource(saved).raw.slice(after.start,after.end),
      drawingSource(reader).raw.slice(original.start,original.end));
  }
}
