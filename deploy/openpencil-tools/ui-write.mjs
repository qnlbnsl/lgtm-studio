// A drawing transaction owns only the roots it opened. The OpenPencil exporter
// runs on small, complete archives. A delta from one of them is never itself a
// candidate file. Unselected records and assets always come from the original.
import { createHash } from 'node:crypto';
import { createZstdCompress } from 'node:zlib';
import { pipeline } from 'node:stream/promises';
import { SceneGraph, setIdSession } from '@open-pencil/scene-graph';
import { BUILTIN_IO_FORMATS, IORegistry } from '@open-pencil/core/io';
import { computeAllLayouts } from '@open-pencil/core/layout';
import { readFigFile } from '@open-pencil/core/io/formats/fig';
import { ByteBuffer } from '../kiwi/src/schema-runtime/index.ts';
import { writeFigArchive } from '../fig/src/archive/index.ts';
import { layoutArchive, decodeRecord, drawingSource, openDrawingReader, workingArchive } from './ui-read.mjs';
import { bound, DrawingReadError, releaseProjection, requireRead } from './ui-read-index.mjs';
import { importKey, matchesImport } from './ui-layout.mjs';
import { checkedRoots, snapshot, snapshots } from './ui-spec.mjs';

const check = (ok,message) => requireRead(ok,'unsupported',message);
const same = (a,b) => a.length===b.length && Buffer.compare(a,b)===0;
const MiB = 1024*1024;
const digest = data => createHash('sha256').update(data).digest('hex');
const encode = async graph => (await new IORegistry(BUILTIN_IO_FORMATS).writeDocument('fig',graph,{renderThumbnail:false})).data;
const decode = bytes => readFigFile(new Blob([bytes]),{populate:'all'});

function rootsOf(reader,jobs) {
  const roots = new Map(), ids = new Set(reader.headers());
  // A recorded component can live inside a library frame or variant set.
  // Keep nested screens out of the import inventory.
  for (const job of jobs) for (const id of [job.Node,...Object.values(job.Masters)]) {
    if (reader.record(id)?.type==='SYMBOL') ids.add(id);
  }
  for (const id of ids) {
    const {type} = reader.record(id);
    if (type!=='SYMBOL' && type!=='FRAME') continue;
    const record = decodeRecord(reader,id);
    if (record.resizeToFit || record.isStateGroup) continue;
    roots.set(id,{id,type,name:record.name ?? '',
      pluginData:(record.pluginData ?? []).map(p=>({pluginId:p.pluginID,key:p.key,value:p.value}))});
  }
  return roots;
}

function plan(reader,jobs) {
  const roots = rootsOf(reader,jobs), edited = new Set(), selected = new Set();
  for (const job of jobs) {
    const type = job.Kind==='component' ? 'SYMBOL' : 'FRAME';
    if (reader.has(job.Node)) {
      check(roots.has(job.Node),'The imported layer moved outside the board.');
      edited.add(job.Node);
    }
    if (job.Action==='capture') {
      for (const r of roots.values()) if (r.type===type && matchesImport(r,job.Key)) edited.add(r.id);
    } else {
      for (const flow of job.Flow.links) {
        const target = job.Targets?.[flow.destination_key];
        if (roots.has(target)) selected.add(target);
      }
    }
    for (const id of Object.values(job.Masters)) {
      check(roots.get(id)?.type==='SYMBOL','Missing master.');
      selected.add(id);
    }
  }
  const direct = [...edited].filter(id=>roots.get(id).type==='SYMBOL');
  const {masters,screens} = reader.dependents(direct);
  for (const id of [...edited,...masters]) selected.add(id);
  const groups = screens.filter(id=>!selected.has(id));
  const included = screens.filter(id=>selected.has(id)), enclosing = new Set();
  const touched = new Set([...selected,...groups]);
  // A nested master is also part of the surrounding frame's proof.
  for (const id of masters) {
    for (let p=reader.record(id).parent;p;p=reader.record(p).parent) {
      touched.add(p);
      const root = roots.get(p);
      // A stored screen guard covers nested definitions. Read the whole
      // screen for that guard, but keep unmarked library folders partial.
      if (root?.type==='FRAME' && (importKey(root) || / \[[a-f0-9]{12}\]$/i.test(root.name))) enclosing.add(p);
    }
  }
  return {edited,selected:[...selected],masters,groups,included,enclosing,still:[...roots.keys()].filter(id=>!touched.has(id))};
}

function reserveIds(reader) {
  // The generator normally picks a random session per process. A projected
  // graph cannot see an id collision on an omitted page. Reserve a whole
  // unused session, then also check every added record against the directory.
  let session = Number.parseInt(reader.digest.slice(0,8),16) % 0x7ffffffe + 2;
  while (reader.sessionUsed(session)) session = session===0x7fffffff ? 2 : session+1;
  setIdSession(session);
}

function recordBytes(reader,id) {
  const r = reader.record(id);
  return drawingSource(reader).raw.subarray(r.start,r.end);
}

function validateImages(source) {
  for (const [name,read] of source.files) if (name.startsWith('images/')) {
    check(name==='images/'+createHash('sha1').update(read()).digest('hex'),'A drawing image has an invalid name.');
  }
}

function stageRecords(reader,stage,before,after,mayEdit,peers) {
  const was = drawingSource(before), now = drawingSource(after);
  const earlier = was.blobs, next = now.blobs;
  if (earlier) check(next && next.count>=earlier.count &&
    same(earlier.data,next.data.subarray(0,earlier.data.length)),'The exporter changed an existing drawing resource.');
  if ((next?.count ?? 0)>(earlier?.count ?? 0)) stage.tail = now.raw.slice(now.end);
  for (const [name,read] of was.files) if (name.startsWith('images/')) {
    check(now.files.has(name) && same(read(),now.files.get(name)()),'The exporter changed a drawing image.');
  }
  for (const [name,read] of now.files) if (name.startsWith('images/') && !was.files.has(name)) {
    const data = read();
    check(name==='images/'+createHash('sha1').update(data).digest('hex'),'An added image has an invalid name.');
    const existing = drawingSource(reader).files.get(name)?.() ?? stage.images.get(name);
    if (existing) check(same(existing,data),'A drawing image already has this name.');
    else stage.images.set(name,data.slice());
  }
  const parents = new Set();
  for (const id of new Set([...before.ids(),...after.ids()])) {
    const old = before.record(id), saved = after.record(id);
    if (saved && old && same(recordBytes(before,id),recordBytes(after,id))) continue;
    // Bounds-only layout records cannot replace the original object.
    if (old?.type==='RECTANGLE' && (peers?.has(id) || reader.owner(id)===id && reader.record(id)?.type!=='FRAME')) {
      check(saved?.type===old.type && old.parent===saved.parent && old.position===saved.position,'The edit moved unrelated canvas content.');
      continue;
    }
    check(old || !reader.has(id),'New layer collides with an existing identifier.');
    check(!stage.changes.has(id) && mayEdit(id,old,saved),'The exporter changed a layer outside this edit.');
    for (const target of saved?.links ?? []) {
      check(after.has(target) || !before.has(target) && (reader.has(target) || old?.links.includes(target)),
        'The edit would add a missing navigation destination.');
    }
    if (!saved) {
      for (const child of reader.children(id)) check(before.has(child),'A deletion would orphan an unloaded layer.');
      for (const user of reader.users(id)) {
        // A layout placeholder has the right ID but omits its references.
        // Only a real source that removed the old edge can permit deletion.
        const references = record => record?.master===id || record?.swaps?.includes(id) || record?.links.includes(id);
        check(references(before.record(user)) && !references(after.record(user)),
          'A deletion would break an existing drawing reference.');
      }
    }
    if (old?.parent!==saved?.parent || old?.position!==saved?.position) {
      if (old) parents.add(old.parent);
      if (saved) parents.add(saved.parent);
    }
    const data = saved && recordBytes(after,id);
    if (data) bound(stage.bytes+=data.length,32*MiB,'Drawing edits exceed the transaction limit.');
    stage.changes.set(id,data ? data.slice() : null);
  }
  for (const id of parents) {
    check(reader.children(id).every(before.has),'Missing siblings during a structural edit.');
    const siblings = after.children(id), positions = new Set(siblings.map(child=>after.record(child).position));
    check(positions.size===siblings.length && !positions.has(undefined),'The exporter produced an ambiguous sibling order.');
  }
}

// Coalesce adjacent untouched records. Pass them to the compressor as views of
// the original message. Never build a second uncompressed copy of the file.
async function assemble(reader,stage) {
  const {raw,start,body,end,files,schemaDeflated} = drawingSource(reader);
  const replacements = [], added = [];
  let count = reader.size;
  for (const [id,bytes] of stage.changes) {
    const row = reader.record(id);
    if (!row) { added.push(bytes); count++; }
    else { replacements.push({...row,bytes}); if (!bytes) count--; }
  }
  bound(count,500000,'Too many drawing records.');
  const size = new ByteBuffer();
  size.writeVarUint(count);
  replacements.sort((a,b)=>a.start-b.start);
  function* parts() {
    yield raw.subarray(0,start);
    yield size.toUint8Array();
    let offset = body;
    for (const row of replacements) {
      if (offset<row.start) yield raw.subarray(offset,row.start);
      if (row.bytes) yield row.bytes;
      offset = row.end;
    }
    yield raw.subarray(offset,end);
    yield* added;
    yield stage.tail ?? raw.subarray(end);
  }
  function* slices() {
    for (const bytes of parts()) {
      for (let offset=0;offset<bytes.length;offset+=MiB) yield bytes.subarray(offset,offset+MiB);
    }
  }
  const compressed = [];
  let total = 0;
  // Figma requires the frame to declare its uncompressed size. Count the
  // byte ranges before sending them to the streaming encoder.
  let pledgedSrcSize = 0;
  for (const bytes of parts()) bound(pledgedSrcSize+=bytes.length,128*MiB,'Edited drawing exceeds the byte limit.');
  await pipeline(slices(),createZstdCompress({pledgedSrcSize}),async chunks => {
    for await (const data of chunks) {
      bound(total+=data.length,64*MiB,'Compressed drawing exceeds the byte limit.');
      compressed.push(data);
    }
  });
  const images = [...stage.images].map(([name,data])=>({name,data}));
  for (const [name,read] of files) if (name.startsWith('images/')) images.push({name,data:read()});
  const meta = files.get('meta.json')?.(), thumbnailPNG = files.get('thumbnail.png')?.();
  check(meta && thumbnailPNG,'Missing import archive metadata.');
  const metaJSON = new TextDecoder().decode(meta);
  check(same(Buffer.from(metaJSON),meta),'Invalid import archive metadata.');
  return writeFigArchive({schemaDeflated,kiwiData:Buffer.concat(compressed),compress:bytes=>bytes,images,thumbnailPNG,metaJSON});
}

// Compare the actual instance hierarchy after the save. An unmodified owner
// override can otherwise hide old derived dimensions behind a current master.
function geometry(graph,ids) {
  const hash = createHash('sha256');
  function visit(n) {
    hash.update(JSON.stringify([n.id,n.type,n.componentId,...[n.x,n.y,n.width,n.height,n.opacity].map(Math.fround)]));
    for (const child of graph.getChildren(n.id)) visit(child);
  }
  for (const id of ids) visit(graph.getNode(id));
  return hash.digest('hex');
}

function capture(graph,ids,jobs,guarded) {
  const prior = checkedRoots(graph,jobs);
  return { ids,prior:ids.map(id=>prior.get(id)),
    guards:ids.map(id=>guarded.has(id) ? snapshots(graph,graph.getNode(id)) : null) };
}

// Only the changed placements need re-exporting. If a parent sizes or lays
// out children together it is the smallest safe branch, with every sibling.
// A full root is still required to advance the owner's edit guard.
function placements(reader,masters,screens) {
  const users = new Map(screens.map(id=>[id,[]]));
  for (const master of masters) for (const id of reader.users(master)) {
    const owner = reader.owner(id), list = users.get(owner);
    const instance = reader.record(id);
    if (!list || instance.master!==master && !instance.swaps?.includes(master)) continue;
    let branch = id;
    for (let p=instance.parent;id!==owner;p=reader.record(p).parent) {
      const parent = decodeRecord(reader,p);
      check(parent.type==='FRAME','Unsupported instance ancestor.');
      if (parent.resizeToFit || parent.stackMode && parent.stackMode!=='NONE') branch = p;
      if (p===owner) break;
    }
    list.push({id,branch,master});
  }
  return users;
}

// A partition is only retried before staging any of its records.
async function groups(ids,size,prepare,accept) {
  async function batch(part) {
    let data;
    try {
      data = await prepare(part);
    } catch (error) {
      if (!(error instanceof DrawingReadError) || error.code!=='limit' || part.length===1) throw error;
      const middle = Math.floor(part.length/2);
      await batch(part.slice(0,middle));
      await batch(part.slice(middle));
      return;
    }
    await accept(data,part);
  }
  for (let i=0;i<ids.length;i+=size) {
    await batch(ids.slice(i,i+size));
    releaseProjection();
  }
}

// Compare at the precision stored by the archive. A fractional width from
// a capture can otherwise trigger a resize on every recolour.
const sizeChanged = (old,node) => old?.x!==Math.fround(node.width) || old?.y!==Math.fround(node.height);

// OpenPencil deliberately leaves the size of a hugging instance to layout.
// A nested component can therefore resize its master without moving a copy.
function layoutInstance(reader,graph,user,master) {
  const node = graph.getNode(user);
  // A resized swap can move the label inside a fixed-width button even
  // when its outside dimensions and the original definition stay the same.
  if (node.layoutMode==='NONE') return;
  if (node.componentId===master && node.primaryAxisSizing!=='HUG' && node.counterAxisSizing!=='HUG') return;
  const old = decodeRecord(reader,master).size, current = graph.getNode(master);
  if (sizeChanged(old,current)) computeAllLayouts(graph,user);
}

// The recorded user can be a button with a swapped icon. Its own
// component ID names the button. Check the effective children too,
// since a simultaneous recapture can change or remove the swap.
function usesDefinition(reader,graph,instance,master) {
  if (instance?.type!=='INSTANCE') return false;
  const record = reader.record(instance.id);
  if (record.master!==instance.componentId) return false;
  if (record.master===master) return true;
  const uses = n => n.componentId===master || graph.getChildren(n.id).some(uses);
  return record.swaps?.includes(master) && uses(instance);
}

// A screen in the primary projection needs the same reflow as a screen
// loaded in a later group. The capture may have replaced a former instance.
function layoutUsers(reader,graph,users,ids) {
  const reflow = new Set();
  for (const screen of ids) for (const {id,branch,master} of users.get(screen)) {
    const node = graph.getNode(id);
    if (!usesDefinition(reader,graph,node,master)) continue;
    layoutInstance(reader,graph,id,master);
    if (id!==branch && sizeChanged(decodeRecord(reader,id).size,node)) reflow.add(branch);
  }
  for (const branch of reflow) computeAllLayouts(graph,branch);
  return reflow;
}

function layoutChanges(before,users,ids,reflow) {
  const allowed = new Set(reflow);
  for (const id of allowed) for (const child of before.children(id)) allowed.add(child);
  for (const screen of ids) for (const user of users.get(screen)) allowed.add(user.id);
  // Layout can move a sibling but cannot delete, reorder or reparent it.
  return (id,old,saved)=>allowed.has(id) && saved && old &&
    old.parent===saved.parent && old.position===saved.position && old.type===saved.type;
}

const branchRead = {links:'headers',branches:true};
async function dependents(reader,stage,work,jobs,proof,{groupSize=16,progress}) {
  if (!work.groups.length && !work.enclosing.size) return;
  bound(groupSize,64,'Invalid dependent group size.');
  // Include every changed definition and the complete definitions it now uses.
  const library = new Set([...work.masters,...jobs.flatMap(j=>Object.values(j.Masters))]);
  const extra = [...stage.changes.keys()].filter(id=>!reader.has(id) && library.has(stage.owners.get(id)));
  const users = placements(reader,work.masters,work.groups);
  const moved = work.enclosing;
  proof.branches = [];
  await groups(work.groups,groupSize,async ids=>{
    const branches = [...new Set(ids.flatMap(id=>users.get(id).map(user=>user.branch)))];
    const selected = reader.select([...branches,...library],branchRead);
    const data = workingArchive(reader,[...selected,...extra],stage);
    const before = openDrawingReader(data);
    before.select([...branches,...library],branchRead);
    return {before,branches,graph:await decode(data)};
  },async ({before,branches,graph},ids)=>{
    for (const id of work.masters) graph.syncInstances(id);
    // Instance synchronization does not run auto-layout. A size change can
    // move siblings and resize a hugging ancestor. Only recompute complete
    // layout branches, and leave stored geometry alone for a style-only edit.
    const owners = new Map(branches.map(branch=>[branch,reader.owner(branch)]));
    const reflow = layoutUsers(reader,graph,users,ids);
    const shape = geometry(graph,branches);
    const after = openDrawingReader(await encode(graph));
    const permitted = layoutChanges(before,users,ids,reflow);
    stageRecords(reader,stage,before,after,permitted);

    // A nested edit often leaves every placement's own values intact. The
    // persistent guard hashes an instance once and deliberately stops there.
    // Compare all guard encodings on the complete branch. A different
    // encoding requires the full screen guard on both sides of the save.
    async function stamps(index) {
      const {graph} = await index.read(branches,branchRead);
      return [...owners.keys()].map(id=>snapshots(graph,graph.getNode(id)).join());
    }
    const prior = await stamps(reader), current = await stamps(after);
    const changes = new Set([...owners.values()].filter((_,i)=>prior[i]!==current[i]));
    for (const id of changes) if (reader.record(id).type==='FRAME') moved.add(id);
    proof.branches.push({branches,geometry:shape});
    progress?.();
  });

  // A changed dependency already invalidates a previous proof for its
  // screens. The much smaller persistent edit guard ignores inherited children.
  await groups([...moved],Math.min(groupSize,6),ids=>reader.read(ids,{links:'headers'}),({graph},ids)=>{
    proof.groups.push({ids,guardOnly:true,guards:ids.map(id=>snapshots(graph,graph.getNode(id)))});
  });
}

/** Stage every change before emitting one candidate. A thrown error or a
 * stopped process cannot have published an earlier group. */
export async function editDrawing(reader,jobs,mutate,options={}) {
  if (!reader) {
    const graph = new SceneGraph();
    const result = await mutate(graph);
    if (result.changed) {
      const data = await encode(graph);
      return {...result,data,proof:{digest:digest(data),still:[],groups:[{ids:result.edits.map(e=>e.id),guards:[]}]}};
    }
    return {...result,graph};
  }
  validateImages(drawingSource(reader));
  reserveIds(reader);
  const work = plan(reader,jobs);
  const stage = {changes:new Map(),images:new Map(),owners:new Map(),bytes:0};
  const proof = {still:work.still,groups:[]};
  async function primary() {
    const peers = new Set();
    const ids = reader.select(work.selected,{layout:true,links:false,peers});
    const data = layoutArchive(reader,ids,peers);
    const graph = await decode(data);
    const guards = new Set(work.masters.filter(id=>!work.edited.has(id)));
    for (const id of work.included) guards.add(id);
    for (const id of work.selected) if (work.enclosing.delete(id)) guards.add(id);
    const part = capture(graph,work.selected,jobs,guards);
    const result = await mutate(graph);
    if (!result.changed) return {...result,graph};
    // Update from the innermost master out. A resized child can change a
    // hugging component's bounds before its own copies are synchronized.
    const resized = new Set();
    for (const id of work.masters) {
      if (resized.has(id)) computeAllLayouts(graph,id);
      graph.syncInstances(id);
      for (const user of reader.users(id)) {
        const instance = graph.getNode(user);
        if (!usesDefinition(reader,graph,instance,id) ||
            reader.record(reader.owner(user))?.type!=='SYMBOL') continue;
        layoutInstance(reader,graph,user,id);
        const old = decodeRecord(reader,user).size;
        if (sizeChanged(old,instance)) resized.add(reader.owner(user));
      }
    }
    const users = placements(reader,work.masters,work.included);
    const reflow = layoutUsers(reader,graph,users,work.included);
    if (reflow.size) part.layout = {ids:[...reflow],geometry:geometry(graph,reflow)};
    // A frame used as a library folder is only a header. If a component
    // can move its siblings we cannot safely change its bounds in isolation.
    for (const id of work.masters) {
      const parent = reader.record(id).parent;
      if (reader.record(parent).type!=='FRAME') continue;
      const old = decodeRecord(reader,id).size, current = graph.getNode(id);
      if (current && !sizeChanged(old,current)) continue;
      const folder = decodeRecord(reader,parent);
      check(!folder.resizeToFit && (!folder.stackMode || folder.stackMode==='NONE'),
        'Resizing a component requires its complete layout frame.');
    }
    const before = openDrawingReader(data), after = openDrawingReader(await encode(graph));
    const permitted = layoutChanges(before,users,work.included,reflow);
    const allowed = new Set([...work.edited,...work.masters]);
    stageRecords(reader,stage,before,after,(id,old,saved)=>{
      if (!old) stage.owners.set(id,after.owner(id));
      if (old?.type==='SECTION' || !old && ['SECTION','CANVAS'].includes(saved?.type)) return true;
      if (!old && result.edits.some(edit=>edit.id===after.owner(id))) return true;
      return allowed.has(before.owner(id)) || allowed.has(after.owner(id)) || permitted(id,old,saved);
    },peers);
    if (work.groups.length) {
      const reopened = await after.read(work.masters,{links:'headers'});
      const now = checkedRoots(reopened.graph,jobs);
      if (work.masters.every(id=>now.has(id) && now.get(id)===part.prior[work.selected.indexOf(id)])) {
        proof.still.push(...work.groups);
        work.groups = [];
      }
    }
    for (const {id} of result.edits) if (!part.ids.includes(id)) part.ids.push(id);
    proof.groups.push(part);
    return result;
  }
  const result = await primary();
  if (!result.changed) return result;
  if (work.groups.length) releaseProjection();
  await dependents(reader,stage,work,jobs,proof,options);
  const data = await assemble(reader,stage);
  proof.digest = digest(data);
  return {...result,data,proof};
}

// Re-expand in the disposable read projection. Comparing two exports
// alone would accept an already stale user of a changed definition.
export function verifyUsers(graph,roots) {
  const definitions = new Set();
  const collect = n => {
    if (n.type==='INSTANCE' && !definitions.has(n.componentId)) {
      const master = graph.getNode(n.componentId);
      check(master?.type==='COMPONENT','Missing instance definition after saving.');
      collect(master);
      definitions.add(master.id);
    }
    for (const child of graph.getChildren(n.id)) collect(child);
  };
  for (const id of roots) collect(graph.getNode(id));
  if (!definitions.size) return;
  function fingerprint() {
    const hash = createHash('sha256');
    function visit(n) {
      hash.update(JSON.stringify([n.id,n.type,n.componentId,n.visible,n.text,n.fills,n.strokes,n.effects,
        n.styleRuns,n.strokeWeight,n.fontSize,n.fontFamily,n.cornerRadius,n.clipsContent,
        // Coordinates are measured placement data. Synchronizing restores
        // the master's origin. Verify them against the saved geometry instead.
        ...[n.width,n.height,n.rotation,n.opacity].map(Math.fround)]));
      for (const child of graph.getChildren(n.id)) visit(child);
    }
    for (const id of roots) visit(graph.getNode(id));
    return hash.digest('hex');
  }
  const original = fingerprint();
  for (const id of definitions) graph.syncInstances(id);
  check(original===fingerprint(),'A saved instance differs from its component and local overrides.');
}

export async function verifyEdits(reader,proof,jobs) {
  check(reader.digest===proof.digest,'The candidate changed before verification.');
  const unchanged = [...proof.still], moved = {};
  async function branch(part) {
    const {graph} = await reader.read(part.branches,branchRead);
    check(part.geometry===geometry(graph,part.branches),
      'A component user did not retain its updated geometry.');
    verifyUsers(graph,part.branches);
  }
  async function compare(part) {
    const ids = part.ids.filter(reader.has);
    if (!ids.length) return;
    const {graph} = await reader.read(ids,{links:'headers'});
    if (part.layout) check(geometry(graph,part.layout.ids)===part.layout.geometry,
      'A selected screen did not retain its updated geometry.');
    const now = part.prior && checkedRoots(graph,jobs);
    for (const [i,id] of part.ids.entries()) {
      if (part.prior?.[i] && now.get(id)===part.prior[i]) unchanged.push(id);
      const before = part.guards[i];
      if (!before) continue;
      const after = snapshot(graph,graph.getNode(id));
      if (before.some(hash=>hash!==after)) moved[id]=[...before,after];
    }
    // A guard covers the entire containing screen, including unrelated
    // instances that the edit did not touch. All dependent branches were
    // already checked against their definitions above.
    if (!part.guardOnly) verifyUsers(graph,ids);
  }
  for (const part of proof.branches ?? []) {
    await branch(part);
    releaseProjection();
  }
  for (const part of proof.groups) {
    await compare(part);
    if (proof.groups.length>1) releaseProjection();
  }
  return {unchanged,...(Object.keys(moved).length && {moved})};
}
