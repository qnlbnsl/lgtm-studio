// The records of a drawing file, without building its layers. A page that an import does not need stays in this form.
// The records say where a layer is, which pages use a component, and whether a save kept everything else.
import { inflateRawSync } from 'node:zlib';
import { ByteBuffer, compileSchema, decodeBinarySchema } from '../kiwi/src/schema-runtime/index.ts';
import { readFigArchiveParts } from '../fig/src/archive/index.ts';
import { scanMessage } from '../fig/src/record-patch/scan.ts';
import { figComponentUsePages } from '../fig/src/record-patch/pages.ts';
import { componentDependencies, slotContentDependencies } from '../fig/src/document/component/dependencies.ts';
import { resolveRoots } from './ui-spec.mjs';

const same = (a,b) => a===b || a.length===b.length && Buffer.compare(a,b)===0;

/** Reads `bytes`, an ArrayBuffer that nothing may write to afterwards. */
export function readRecords(bytes) {
  const parts = readFigArchiveParts(bytes);
  const codec = compileSchema(decodeBinarySchema(new ByteBuffer(inflateRawSync(parts.schemaDeflated))));
  const message = scanMessage(codec,parts.dataRaw,true), children = new Map();
  const all = new Map(message.records.map(r => [r.id,r]));
  for (const r of message.records) {
    if (!children.has(r.parent)) children.set(r.parent,[]);
    children.get(r.parent).push(r);
  }
  const type = codec.schema.definition(message.parts.find(p => p.kind==='records').type);
  const decode = r => codec.schema.decode(type,new ByteBuffer(r.value));
  function pageOf(id) {
    for (let r=all.get(id), seen=new Set(); r && !seen.has(r.id); r=all.get(r.parent)) {
      if (r.type==='CANVAS') return r.id;
      seen.add(r.id);
    }
  }
  // What stands on a page or in one of its sections, in the form in which ui-layout.mjs reads a layer.
  const roots = new Map();
  function root(r,page) {
    const record = decode(r);
    const kind = r.type==='SYMBOL' ? 'COMPONENT' : r.type!=='FRAME' ? r.type :
      record.isStateGroup ? 'COMPONENT_SET' : record.resizeToFit ? 'GROUP' : 'FRAME';
    roots.set(r.id,{ id:r.id,page,parentId:r.parent,type:kind,name:record.name ?? '',
      pluginData:(record.pluginData ?? []).map(p => ({ pluginId:p.pluginID,key:p.key,value:p.value })) });
    if (kind==='SECTION' && r.parent===page) for (const child of children.get(r.id) ?? []) root(child,page);
  }
  const pages = message.records.filter(r => r.type==='CANVAS');
  for (const page of pages) for (const child of children.get(page.id) ?? []) root(child,page.id);
  return { all,children,roots,pages:pages.map(p => ({ id:p.id,name:decode(p).name ?? '' })),pageOf,blobs:message.blobs,
    // The pages with instances of these components, also inside another component.
    usePages:ids => figComponentUsePages(message.records,ids),
    images:new Map([...parts.images,...parts.videos]) };
}

/** The records that differ between two files. Nothing if the second one did not keep each picture and outline of the first. */
export function changedRecords(before,after) {
  if (after.blobs.length<before.blobs.length || before.blobs.some((b,i) => !same(b,after.blobs[i]))) return;
  for (const [name,data] of before.images) if (!after.images.has(name) || !same(data,after.images.get(name))) return;
  const changed = new Set();
  for (const [id,r] of before.all) if (!after.all.has(id) || !same(r.value,after.all.get(id).value)) changed.add(id);
  for (const id of after.all.keys()) if (!before.all.has(id)) changed.add(id);
  return changed;
}

/** The layers that `checkedRoots` can vouch for, on the pages that `skip` does not name. */
export function knownRoots({ all,children,roots },skip) {
  const component = id => all.get(id)?.type==='SYMBOL' ? { id,type:'COMPONENT' } : null;
  const known = resolveRoots(component,(root,master)=>{
    const seen = new Set();
    function visit(r) {
      if (!r || seen.has(r.id)) return false;
      seen.add(r.id);
      if (r.type==='INSTANCE' && !r.symbolData?.symbolID) return false;
      if (r.type==='INSTANCE' || r.componentPropDefs) {
        // Follow actual swaps. Preferred choices are only suggestions. Slot
        // frames live outside this tree and need an expanded check.
        for (const id of componentDependencies(r,undefined,()=>{})) if (!master(id)) return false;
        if (slotContentDependencies(r).size) return false;
      }
      return (children.get(r.id) ?? []).every(visit);
    }
    return visit(all.get(root.id));
  });
  return [...roots.values()].filter(r => !skip.has(r.page) &&
    (r.type==='COMPONENT' || r.type==='FRAME') && known(r)).map(r => r.id);
}
