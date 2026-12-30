import assert from 'node:assert/strict';
import test from 'node:test';

// Run alongside the patched OpenPencil packages. The adapter-only test job
// has no editor dependencies.
let skip = false;
try {
  import.meta.resolve('@open-pencil/core/io');
} catch (error) {
  if (error.code!=='ERR_MODULE_NOT_FOUND') throw error;
  skip = 'Run in the installed OpenPencil workspace.';
}

test('area files reopen with local flows, variant families, nested masters and their own images', {skip}, async () => {
  const {SceneGraph, setPrototypeLink, listPrototypeLinks} = await import('@open-pencil/scene-graph');
  const {computeImageHash} = await import('@open-pencil/scene-graph/images');
  const {BUILTIN_IO_FORMATS, IORegistry} = await import('@open-pencil/core/io');
  const {parseFigFile} = await import('@open-pencil/core/io/formats/fig');
  const {exportAreas} = await import('./ui-area-export.mjs');
  const graph = new SceneGraph();
  const [components] = graph.getPages();
  graph.updateNode(components.id,{name:'Components'});
  const settings = graph.addPage('Settings');
  const home = graph.addPage('Home');
  const create = (type,parent,name) => graph.createNode(type,parent.id,{name});
  const family = create('SECTION',components,'Buttons');
  const button = create('COMPONENT',family,'Save');
  const unused = create('COMPONENT',family,'Cancel');
  const examples = create('SECTION',components,'Examples');
  graph.createInstance(unused.id,examples.id);
  const foundation = create('SECTION',components,'Foundation');
  const set = create('COMPONENT_SET',foundation,'Icon');
  const dark = create('COMPONENT',set,'Theme=Dark');
  const light = create('COMPONENT',set,'Theme=Light');
  const shape = create('COMPONENT',foundation,'Glyph');
  graph.createInstance(shape.id,light.id);
  graph.createInstance(dark.id,button.id);

  const open = create('FRAME',settings,'Open');
  const done = create('FRAME',settings,'Saved');
  const start = create('FRAME',home,'Default');
  graph.createInstance(button.id,open.id);
  const control = create('RECTANGLE',open,'Save settings');
  const photo = create('RECTANGLE',start,'Photo');
  const image = Buffer.from('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII=','base64');
  const imageHash = computeImageHash(image);
  graph.images.set(imageHash,image);
  graph.updateNode(photo.id,{fills:[{type:'IMAGE',imageHash,imageScaleMode:'FILL',opacity:1,visible:true,color:{r:0,g:0,b:0,a:1}}]});
  setPrototypeLink(graph,control.id,{destinationId:done.id,transition:'DISSOLVE'});
  setPrototypeLink(graph,control.id,{destinationId:start.id,trigger:'ON_HOVER'});
  setPrototypeLink(graph,done.id,{navigation:'BACK'});
  const profile = create('SECTION',settings,'Profile');
  const dashboard = create('SECTION',home,'Dashboard');
  graph.reparentNode(open.id,profile.id);
  graph.reparentNode(done.id,profile.id);
  graph.reparentNode(start.id,dashboard.id);

  // Re-read a real file to exercise persisted record GUIDs as well as a
  // runtime link added after the file was opened.
  const io = new IORegistry(BUILTIN_IO_FORMATS);
  const {data} = await io.writeDocument('fig',graph,{renderThumbnail:false});
  const read = bytes => parseFigFile(bytes,{populate:'all'});
  const source = await read(data);
  setPrototypeLink(source,start.id,{navigation:'CLOSE'});
  const original = structuredClone(source.nodes);
  const areas = [
    {name:'Settings',file:'settings.fig',roots:[profile.id]},
    {name:'Home',file:'home.fig',roots:[dashboard.id]},
  ];
  const outputs = new Map();
  const {files,flows} = await exportAreas(source,{
    areas, componentsFile:'library.fig',
    async write(file,bytes) { outputs.set(file,await read(bytes)); },
  });
  assert.deepEqual(source.nodes,original);
  assert.deepEqual(files.map(f=>[f.file,f.components]),[['settings.fig',4],['home.fig',0],['library.fig',5]]);
  assert.deepEqual(flows,[{
    fromFile:'settings.fig',fromStateId:open.id,sourceId:control.id,sourceName:'Save settings',
    trigger:'ON_HOVER',toFile:'home.fig',toStateId:start.id,destinationId:start.id,
  }]);
  for (const [file,doc] of outputs) {
    const nodes = [...doc.nodes.values()];
    for (const node of nodes.filter(n=>n.type==='INSTANCE')) {
      assert.equal(doc.getNode(node.componentId)?.type,'COMPONENT',file);
    }
    assert.ok(files.find(f=>f.file===file).bytes < data.byteLength);
    assert.ok(listPrototypeLinks(doc,doc.rootId).every(link=>!link.destinationMissing));
  }
  const area = outputs.get('settings.fig');
  assert.deepEqual(area.getPages().map(p=>p.name),['Settings','Components']);
  assert.equal(area.getNode(dark.id).parentId,set.id);
  assert.equal(area.getNode(light.id).parentId,set.id);
  assert.equal(area.getNode(shape.id).parentId,foundation.id);
  assert.ok(!area.getNode(unused.id) && !area.getNode(examples.id) && !area.getNode(start.id));
  assert.equal(area.images.size,0);
  const links = listPrototypeLinks(area,area.rootId);
  assert.equal(links.length,2);
  assert.equal(links[0].destinationId,done.id);
  assert.equal(links[0].transition,'DISSOLVE');
  assert.equal(links[1].navigation,'BACK');
  const landing = outputs.get('home.fig');
  assert.deepEqual(landing.getPages().map(p=>p.name),['Home']);
  assert.ok(landing.images.has(imageHash));
  assert.equal(listPrototypeLinks(landing,landing.rootId)[0].navigation,'CLOSE');
  const library = outputs.get('library.fig');
  assert.deepEqual(library.getPages().map(p=>p.name),['Components']);
  assert.ok(library.getNode(examples.id) && library.getNode(unused.id));
  assert.equal(library.images.size,0);
  await assert.rejects(exportAreas(source,{areas,componentsFile:'home.fig'}),/duplicate output/);
  await assert.rejects(exportAreas(source,{areas:[areas[0],{...areas[0],file:'other.fig'}]}),/duplicate area root/);
});
