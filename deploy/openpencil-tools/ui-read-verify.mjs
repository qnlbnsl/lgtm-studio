import assert from 'node:assert/strict';
import { SceneGraph, setPrototypeLink, listPrototypeLinks } from '@open-pencil/scene-graph';
import { BUILTIN_IO_FORMATS, IORegistry } from '@open-pencil/core/io';
import { readFigFile } from '@open-pencil/core/io/formats/fig';
import { openDrawingReader } from './ui-read.mjs';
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
  console.log('The bounded reader kept the nested definition, binding and destination without loading adjacent screens.');
}
