// A projection has no ownership of omitted records. Only a validated patch
// against the original archive can become a saved file.
import { createHash } from 'node:crypto';
import { inflateRawSync, zstdCompressSync, zstdDecompressSync } from 'node:zlib';
import { readFigFile } from '@open-pencil/core/io/formats/fig';
import { figmaSchema } from '../kiwi/src/fig/index.ts';
import { ByteBuffer, compileSchema, encodeBinarySchema } from '../kiwi/src/schema-runtime/index.ts';
import { forEachOverrideRecord } from '../fig/src/instance-overrides/types.ts';
import { componentDependencies } from '../fig/src/document/component/dependencies.ts';
import { writeFigArchive } from '../fig/src/archive/index.ts';
import { readZipCentralDirectory, zipDirectoryRange, zipEntryStoredBytes, ZIP_TAIL_BYTES } from '../fig/src/zip/directory.ts';
import { DrawingReadError, bound, recordDirectory, releaseProjection, requireRead } from './ui-read-index.mjs';

const MiB = 1024 * 1024;
const invalid = (ok,message) => requireRead(ok,'invalid',message);
const supported = (ok,message) => requireRead(ok,'unsupported',message);
const digestOf = bytes => createHash('sha256').update(bytes).digest('hex');
const format = encodeBinarySchema(figmaSchema);
const {schema} = compileSchema(figmaSchema);
const recordType = schema.definition('NodeChange');
const spelling = guid => guid && guid.sessionID + ':' + guid.localID;
const maxRecord = 2*MiB;

function inflate(data,maximum,zstd = false) {
  try {
    const result = (zstd ? zstdDecompressSync : inflateRawSync)(data,{maxOutputLength:maximum});
    // Node buffers slice by reference. A short field must not retain the message.
    return new Uint8Array(result.buffer,result.byteOffset,result.byteLength);
  } catch (error) {
    if (error.code === 'ERR_BUFFER_TOO_LARGE') throw new DrawingReadError('limit','Inflated data exceeds the drawing limit.');
    throw new DrawingReadError('invalid','Cannot decompress the drawing.');
  }
}

// Only the archive layout and schema produced by the pinned import writer.
// Refuse an incompatible archive before its decoder could allocate a whole scene.
function archiveParts(bytes,limits) {
  const range = zipDirectoryRange(bytes.subarray(Math.max(0,bytes.length-ZIP_TAIL_BYTES)));
  invalid(range,'Invalid drawing archive.');
  bound(range.size,2*MiB,'Drawing archive directory is too large.');
  bound(range.entryCount,8192,'Too many drawing assets.');
  const directory = readZipCentralDirectory(bytes);
  invalid(directory?.complete,'Incomplete drawing archive.');
  const files = new Map();
  let size = 0;
  for (const entry of directory.entries) {
    invalid(!files.has(entry.name),'Duplicate archive entry.');
    supported(entry.method===0 || entry.method===8,'Unsupported archive compression.');
    supported(entry.name==='canvas.fig' || entry.name==='meta.json' || entry.name==='thumbnail.png' ||
      /^images\/[\da-f]{40}$/.test(entry.name),'Unsupported archive resource.');
    size += entry.size;
    bound(size,64*MiB,'Drawing assets exceed the byte limit.');
    const stored = zipEntryStoredBytes(bytes,entry);
    if (entry.method===0) invalid(entry.size===stored.length,'Incorrect archive length.');
    files.set(entry.name,() => {
      const data = entry.method===0 ? stored : inflate(stored,Math.max(1,entry.size));
      invalid(data.length===entry.size,'Incomplete archive entry.');
      return data;
    });
  }
  const canvas = files.get('canvas.fig')?.();
  invalid(canvas?.length >= 20,'Missing drawing data.');
  const view = Buffer.from(canvas.buffer,canvas.byteOffset,canvas.byteLength);
  supported(view.toString('ascii',0,8)==='fig-kiwi' && view.readUInt32LE(8)===101,'Unsupported drawing format.');
  const split = 16 + view.readUInt32LE(12);
  invalid(split + 4 <= canvas.length && split+4+view.readUInt32LE(split)===canvas.length,'Incorrect canvas length.');
  const schemaDeflated = canvas.subarray(16,split);
  supported(Buffer.compare(inflate(schemaDeflated,MiB),format)===0,'Unsupported drawing schema.');
  const maximum = bound(limits.maxInflated ?? 128*MiB, 128*MiB,'Invalid drawing byte limit.');
  const raw = inflate(canvas.subarray(split+4),maximum,view.readUInt32LE(split+4)===0xfd2fb528);
  return {files,schemaDeflated,raw};
}

function destinations(interactions,targets=new Set()) {
  function visit(actions,depth) {
    bound(depth,96,'Navigation action is too deep.');
    for (const action of actions ?? []) {
      if (action.transitionNodeID) targets.add(spelling(action.transitionNodeID));
      for (const group of action.conditionalActions ?? []) visit(group.actions,depth+1);
    }
  }
  for (const item of interactions) if (!item.isDeleted) visit(item.actions,1);
  return targets;
}

// Read only identity, ownership, ordering, and reference fields during the scan.
// Skip fields before decoding to validate the enclosing byte range first.
function indexRecord(cursor,table) {
  const start = cursor.offset;
  let id,type,parent,position,master,links,overrides,swaps;
  for (let tag=cursor.readVarUint(); tag; tag=cursor.readVarUint()) {
    const field = recordType.byId[tag];
    invalid(field,'Invalid record field.');
    switch (field.name) {
      case 'guid': id = spelling(schema.read(field,cursor)); break;
      case 'type': type = field.definition.names[cursor.readVarUint()]; break;
      case 'parentIndex': {
        const value = schema.read(field,cursor);
        parent = spelling(value.guid);
        position = value.position;
        break;
      }
      case 'componentPropDefs':
      case 'componentPropAssignments':
      case 'symbolData':
      case 'prototypeInteractions': {
        const offset = cursor.offset;
        schema.skip(field,cursor);
        invalid(cursor.offset<=cursor.length,'Incomplete drawing record.');
        bound(cursor.offset-offset,maxRecord,'Drawing reference field is too large.');
        const value = schema.read(field,new ByteBuffer(cursor.bytes.subarray(offset,cursor.offset)));
        if (field.name==='prototypeInteractions') links = destinations(value,links);
        else {
          // Index hidden swap targets even on omitted layers. The full
          // override check belongs to the projection that needs the instance.
          if (field.name==='symbolData') {
            master = spelling(value.symbolID);
            // A click on a layer override still protects its destination
            // against deletion, even when its instance stays unloaded.
            if (value.symbolOverrides?.length) forEachOverrideRecord({symbolData:value},(record,override)=>{
              if (override?.overriddenSymbolID) (swaps ??= []).push(spelling(override.overriddenSymbolID));
              if (record.prototypeInteractions) links = destinations(record.prototypeInteractions,links);
            });
          }
          for (const target of componentDependencies({[field.name]:value},undefined,()=>{})) {
            if (target!==master) (overrides ??= new Set()).add(target);
          }
        }
        break;
      }
      default: schema.skip(field,cursor);
    }
  }
  invalid(cursor.offset<=cursor.length,'Incomplete drawing record.');
  bound(cursor.offset-start,maxRecord,'Drawing record is too large.');
  if (swaps) {
    // Keep repeated uses of the same replacement for the expansion bound.
    for (const target of swaps) overrides?.delete(target);
    overrides = swaps.concat([...(overrides ?? [])]);
  }
  table.add({id,type,parent,position,master,links:links && [...links],overrides,start,end:cursor.offset});
}

function scan(raw,limits) {
  const cursor = new ByteBuffer(raw), fields = schema.definition('Message').byId;
  let start,body,end,table,blobs;
  for (let tag=cursor.readVarUint(); tag; tag=cursor.readVarUint()) {
    const field = fields[tag];
    invalid(field,'Invalid drawing field.');
    if (field.name==='nodeChanges') {
      invalid(!table,'Repeated record list.');
      start = cursor.offset;
      const count = cursor.readVarUint();
      body = cursor.offset;
      invalid(count && count<=raw.length-cursor.offset,'Invalid drawing record count.');
      table = recordDirectory(count,limits);
      for (let i=0; i<count; i++) {
        indexRecord(cursor,table);
        // A large stream of transient Kiwi headers can otherwise outlive the
        // entire scan on a host with a much larger heap than the job budget.
        if ((i & 65535) === 65535) releaseProjection();
      }
      end = cursor.offset;
    } else {
      if (field.name==='blobs') {
        supported(end && !blobs,'Unsupported blob table position.');
        const count = cursor.readVarUint(), at = cursor.offset;
        bound(count+1,500001,'Too many drawing resources.');
        const entry = {...field,isArray:false};
        for (let i=0;i<count;i++) schema.skip(entry,cursor);
        blobs = {count,data:raw.subarray(at,cursor.offset)};
      } else {
        supported(!table && ['type','sessionID','ackID'].includes(field.name),'Unsupported drawing message.');
        schema.skip(field,cursor);
      }
    }
  }
  invalid(table && cursor.offset===raw.length,'Incomplete drawing message.');
  bound(start+raw.length-end,32*MiB,'Drawing resource table is too large.');
  return {start,body,end,blobs,directory:table.finish()};
}

const plain = new Set(['DOCUMENT','CANVAS','SECTION','FRAME','SYMBOL','INSTANCE','RECTANGLE',
  'ROUNDED_RECTANGLE','ELLIPSE','TEXT','VECTOR','LINE','STAR','REGULAR_POLYGON','BOOLEAN_OPERATION',
  'VARIABLE','VARIABLE_SET']);
const unsafe = /^(styleIdFor|inherit.*StyleID|sharedStyle|sharedSymbol|overrideStash|isSlot|customEffectId|sourceNodeId|video|animatedImage|animationTimeline|keyframeTrack)/;

// Override paths, vector regions and text ranges can carry their own references.
// Decline features for which the compact index does not yet know every edge.
function dependencies(record,directory,images) {
  supported(plain.has(record.type),'Unsupported drawing layer.');
  function visit(value,depth) {
    if (!value || typeof value!=='object' || ArrayBuffer.isView(value)) return;
    bound(depth,96,'Drawing field is too deep.');
    if (Array.isArray(value)) {
      for (const child of value) visit(child,depth+1);
      return;
    }
    for (const [field,child] of Object.entries(value)) {
      if (unsafe.test(field) && child && (!Array.isArray(child) || child.length)) {
        throw new DrawingReadError('unsupported','Unsupported drawing dependency: '+field);
      }
      if (field==='prototypeInteractions') for (const item of child) {
        if (item.isDeleted) continue;
        for (const action of item.actions ?? []) {
          supported(!action.conditionalActions?.length &&
            (action.transitionNodeID || action.connectionType==='URL' ||
              ['BACK','CLOSE'].includes(action.navigationType ?? action.connectionType)),
            'Unsupported navigation action.');
        }
      }
      if (field==='componentPropDefs' || field==='componentPropAssignments' || field==='componentPropRefs') {
        for (const item of child) {
          supported(!['SLOT','INSTANCE_SWAP'].includes(item.type) && !item.value?.guidValue &&
            !item.varValue?.value?.symbolIdValue && !item.varValue?.value?.slotContentValue,
            'Slots and swaps require additional definitions.');
        }
      }
      if (field==='image' || field==='imageThumbnail') {
        supported(child.hash?.length===20,'Unsupported image reference.');
        images.add('images/'+Buffer.from(child.hash).toString('hex'));
      }
      if (directory && (field==='alias' || field==='variableSetID')) {
        invalid(child.guid && directory.has(spelling(child.guid)),'Missing variable or collection.');
      }
      if (value!==record && (field==='symbolData' || field==='prototypeInteractions')) {
        throw new DrawingReadError('unsupported','Unsupported nested override.');
      }
      visit(child,depth+1);
    }
  }
  visit(record,1);
}

function project(archive,scan,ids,stage) {
  const {raw,files,schemaDeflated} = archive;
  const {start,end,directory} = scan;
  const count = new ByteBuffer();
  const rows = stage ? ids.filter(id=>stage.changes.get(id)!==null) : ids;
  count.writeVarUint(rows.length);
  const chunks = [raw.subarray(0,start),count.toUint8Array()], assets = new Set();
  let size = 0;
  for (const id of rows) {
    const range = directory.record(id);
    const bytes = stage?.changes.get(id) ?? raw.subarray(range.start,range.end);
    size += bytes.length;
    bound(size,16*MiB,'Selected records exceed the drawing limit.');
    dependencies(schema.decode(recordType,new ByteBuffer(bytes)),directory,assets);
    chunks.push(bytes);
  }
  // The blob table is indexed by ordinal. Keep its original order and bytes.
  chunks.push(stage?.tail ?? raw.subarray(end));
  const images = [...assets].map(name => {
    const data = stage?.images.get(name) ?? files.get(name)?.();
    invalid(data,'Missing drawing image.');
    return {name,data};
  });
  return writeFigArchive({schemaDeflated, kiwiData:Buffer.concat(chunks), compress:zstdCompressSync, images,
    thumbnailPNG:new Uint8Array(), metaJSON:'{}'});
}

function readError(error) {
  return error instanceof DrawingReadError ? error :
    new DrawingReadError('invalid','Cannot read the selected drawing records.');
}

// Private to the reader and its transaction. Byte ranges are immutable views.
const sources = new WeakMap();
export const drawingSource = reader => sources.get(reader);

export function decodeRecord(reader,id) {
  const {raw} = drawingSource(reader);
  const range = reader.record(id);
  return schema.decode(recordType,new ByteBuffer(raw.subarray(range.start,range.end)));
}

// Loose content only contributes bounds and order to the layout pass.
// Its original records stay in the archive. Actual dependent instances
// are read with their definitions later, in bounded groups.
export function layoutArchive(reader,ids,peers) {
  const changes = new Map();
  for (const id of [...reader.headers(),...peers]) {
    if (!peers.has(id) && ['FRAME','SYMBOL','SECTION'].includes(reader.record(id).type)) continue;
    const {guid,parentIndex,size,transform,name,visible} = decodeRecord(reader,id);
    const buffer = new ByteBuffer();
    schema.encode(recordType,{guid,parentIndex,size,transform,name,visible,type:'RECTANGLE'},buffer);
    changes.set(id,buffer.toUint8Array());
  }
  return workingArchive(reader,ids,{changes,images:new Map()});
}

export function workingArchive(reader,ids,stage) {
  const source = drawingSource(reader);
  return project(source,source,ids,stage);
}

/** One reader per digest. Discard on mismatch. Never reuse a returned graph. */
export function openDrawingReader(input,limits = {}) {
  try {
    const bytes = input instanceof ArrayBuffer ? new Uint8Array(input) : input;
    invalid(bytes instanceof Uint8Array,'Expected drawing bytes.');
    bound(bytes.length,Math.min(limits.maxBytes ?? 64*MiB,64*MiB),'Drawing file is too large.');
    const digest = digestOf(bytes);
    const archive = archiveParts(new Uint8Array(bytes),limits);
    const index = scan(archive.raw,limits);
    if (index.directory.size>65535) releaseProjection();
    const {directory} = index;
    const reader = {...directory,digest,matches:value=>digest===digestOf(value instanceof ArrayBuffer?new Uint8Array(value):value),
      async read(roots,options) {
        try {
          const selected = directory.select(roots,options);
          const data = project(archive,index,selected);
          if (data.length>MiB) releaseProjection();
          const graph = await readFigFile(new Blob([data]),{populate:'all'});
          for (const id of selected) {
            const type = directory.record(id).type;
            if (type!=='DOCUMENT' && type!=='VARIABLE' && type!=='VARIABLE_SET') invalid(graph.getNode(id),'Incomplete drawing projection.');
          }
          return {graph,selected:selected.length,total:directory.size};
        } catch (error) {
          throw readError(error);
        }
      }
    };
    sources.set(reader,{...archive,...index});
    return reader;
  } catch (error) {
    throw readError(error);
  }
}
