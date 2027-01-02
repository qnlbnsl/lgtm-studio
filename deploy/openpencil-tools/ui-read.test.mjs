import test from 'node:test';
import assert from 'node:assert/strict';
import { recordDirectory } from './ui-read-index.mjs';

const rows = [
  ['doc','DOCUMENT'], ['page','CANVAS','doc'], ['section','SECTION','page'],
  ['other','FRAME','section','c'], ['screen','FRAME','section','a'],
  ['button','INSTANCE','screen','a','buttonDef'], ['link','TEXT','screen','b',null,['detail']],
  ['library','CANVAS','doc'], ['buttonDef','SYMBOL','library'], ['icon','INSTANCE','buttonDef','a','iconDef'],
  ['iconDef','SYMBOL','library'], ['vector','VECTOR','iconDef'], ['detail','FRAME','page','z',null,['screen']],
  ['otherChild','TEXT','other']
];

function directory(records = rows, limits) {
  const table = recordDirectory(records.length, limits);
  for (const [i,[id,type,parent,position,master,links,overrides]] of records.entries())
    table.add({id,type,parent,position,master,links,overrides,start:i*5,end:i*5+5});
  return table.finish();
}

test('a screen reads nested definitions, ancestors and cyclic navigation without unrelated siblings', () => {
  const d = directory();
  assert.deepEqual(d.children('section'), ['screen','other']);
  assert.deepEqual(d.users('iconDef'), ['icon']);
  assert.deepEqual(d.users('detail'), ['link']);
  assert.equal(d.record('other').position,'c');
  assert.equal(d.record('screen').start,20);
  const first = d.select(['screen']);
  assert.equal(first.length, rows.length-2);
  assert(!first.includes('other'));
  assert(!first.includes('otherChild'));
  assert(first.includes('vector'));
  assert(first.includes('detail'));
  assert(!d.select(['other']).includes('screen'));
  assert.deepEqual(d.select(['screen','screen']), first);
});

test('duplicate records, broken ownership and wrong definition types fail explicitly', () => {
  for (const bad of [
    ['screen','FRAME','page'], ['orphan','FRAME','absent'], ['self','FRAME','self'],
    ['use','INSTANCE','page','a','screen']
  ]) assert.throws(()=>directory([...rows,bad]),{ code:'invalid' });
  assert.throws(()=>directory().select(['missing']),{ code:'invalid' });
  assert.throws(()=>directory().select(['page']),{ code:'unsupported' });
  assert.throws(()=>directory([...rows,['loop','INSTANCE','iconDef','a','buttonDef']]).select(['screen']),{code:'invalid'});
});

test('a large expansion cannot hide behind a small number of stored records', () => {
  const repeated = [...rows,...Array.from({length:12},(_,i)=>['copy'+i,'INSTANCE','screen','c'+i,'buttonDef'])];
  assert.throws(()=>directory(rows,{maxRecords:2}),{code:'limit'});
  assert.throws(()=>directory(rows,{maxSelected:4}).select(['screen']),{code:'limit'});
  assert.throws(()=>directory(repeated,{maxExpanded:32}).select(['screen']),{code:'limit'});
  assert.throws(()=>directory(rows,{maxDepth:2}).select(['screen']),{code:'limit'});
});

test('partial layout ancestors and corrupt byte ranges cannot enter a selection', () => {
  const d = directory([...rows,['inner','FRAME','screen','d']]);
  assert.throws(()=>d.select(['inner']),{code:'unsupported'});
  assert(d.select(['screen']).includes('inner'));
  assert.throws(()=>d.select([]),{code:'invalid'});
  const t = recordDirectory(1);
  assert.throws(()=>t.add({id:'doc',type:'DOCUMENT',start:1,end:1}),{code:'invalid'});
});

test('caller mutations cannot change the directory or a later read', () => {
  const d = directory();
  const info = d.record('link');
  info.links.push('other');
  d.children('section').reverse();
  d.users('buttonDef').pop();
  assert.deepEqual(d.record('link').links,['detail']);
  assert(!d.select(['screen']).includes('other'));
  assert.deepEqual(d.children('section'),['screen','other']);
  assert.deepEqual(d.users('buttonDef'),['button']);
});

let installed = true;
try { import.meta.resolve('@open-pencil/core/io'); }
catch { installed = false; }
test('the packaged reader agrees with OpenPencil on saved drawings', {
  skip:!installed && 'Requires the OpenPencil build workspace.'
}, async () => {
  const {verifyDrawingReader} = await import('./ui-read-verify.mjs');
  await verifyDrawingReader();
});

test('a large proof request partitions by closure size and cannot attest an oversized screen',async()=>{
  const { proveSelections }=await import('./ui-read-index.mjs');
  const d=directory(rows,{maxSelected:7});
  const calls=[];
  const reader={async read(ids) {
    const selected=d.select(ids);
    calls.push([...ids]);
    return {graph:new Set(selected)};
  }};
  const prove=graph=>id=>graph.has(id) ? [id,'common'] : [];
  const ids=['screen','other','iconDef'];
  const result=await proveSelections(reader,ids,prove);
  assert.deepEqual(result,['other','common','iconDef']);
  assert.deepEqual(calls,[['other'],['iconDef']]);
  assert.deepEqual(ids,['screen','other','iconDef']);
  await assert.rejects(proveSelections(reader,['other','missing'],prove),/Unknown drawing root/);
});

test('a write reserves sibling positions without visiting their children or following clicks', () => {
  const d = directory();
  const selected = d.select(['screen'],{layout:true,links:false});
  assert(selected.includes('other'));
  assert(!selected.includes('otherChild'));
  assert.throws(()=>d.select(['button']),{code:'unsupported'});
  const branch = d.select(['button'],{branches:true,links:'headers'});
  assert(branch.includes('screen') && branch.includes('vector') && !branch.includes('link'));
  assert.deepEqual(d.dependents(['iconDef']),{masters:['iconDef','buttonDef'],screens:['screen']});
  assert.equal(d.owner('otherChild'),'other');
  assert.deepEqual(d.select(['detail'],{links:false}).includes('screen'),false);
  assert.deepEqual(d.select([],{layout:true}).includes('button'),false);
  assert.throws(()=>directory([...rows,['loop','INSTANCE','iconDef','a','buttonDef']]).dependents(['iconDef']),
    { code:'invalid' });
});

test('a bad or oversized check does not discard valid siblings or change result order',async()=>{
  const { checkSelections, DrawingReadError } = await import('./ui-read-index.mjs');
  const jobs = ['other','screen','moved','iconDef','detail'].map(Node=>({Node,Masters:{}}));
  const index = directory(rows,{maxSelected:7});
  const reader = {has:id=>id==='moved' || index.has(id),async read(ids) {
    if (ids.includes('moved')) throw new DrawingReadError('unsupported','Moved board.');
    return {graph:new Set(index.select(ids))};
  }};
  const seen = [];
  await checkSelections(reader,jobs,(group,projection,error)=>{
    for (const job of group) seen.push([job.Node,error?.code ?? projection.graph.has(job.Node)]);
  });
  assert.deepEqual(seen,[['other',true],['screen','limit'],['moved','unsupported'],['iconDef',true],['detail','limit']]);
  await assert.rejects(checkSelections({...reader,read:async()=>{throw Error('unexpected');}},jobs,()=>{}),/unexpected/);
});

test('checks follow only direct links while keeping the next navigation header',()=>{
  const d = directory([...rows.filter(r=>r[0]!=='detail'),['detail','FRAME','page','z',null,['other']]]);
  const selected = d.select(['screen'],{links:'direct'});
  assert(selected.includes('detail') && selected.includes('other'));
  assert(!selected.includes('otherChild'));
  assert(d.select(['screen','detail'],{links:'direct'}).includes('otherChild'));
  const moved = directory([...rows,['inner','FRAME','other','a']]);
  assert.throws(()=>moved.select(['inner','screen'],{links:'direct'}),{code:'unsupported'});
});

test('a full check request over the record limit reads every screen in bounded groups',async()=>{
  const {checkSelections} = await import('./ui-read-index.mjs');
  const jobs = Array.from({length:64},(_,i)=>({Node:'screen'+i,Masters:{}}));
  const records = [['doc','DOCUMENT'],['page','CANVAS','doc']];
  for (const {Node} of jobs) {
    records.push([Node,'FRAME','page']);
    for (let i=0;i<199;i++) records.push([Node+'-'+i,'RECTANGLE',Node]);
  }
  const index = directory(records);
  const reader = {has:index.has, read:(ids,options)=>index.select(ids,options)};
  const seen = [];
  await checkSelections(reader,jobs,(group,projection)=>{
    assert.equal(projection.length,2+200*group.length);
    assert(projection.length<=12000);
    seen.push(...group);
  });
  assert.deepEqual(seen,jobs);
});

test('an instance on a canvas participates in bounded selection and master updates',()=>{
  const d = directory([...rows,['loose','INSTANCE','page','x','buttonDef']]);
  assert.deepEqual(new Set(d.dependents(['iconDef']).screens),new Set(['screen','loose']));
  const layout = d.select([],{layout:true,links:false});
  assert(layout.includes('loose'));
  assert(!layout.includes('vector'));
  assert(d.select(['loose'],{branches:true}).includes('vector'));
  assert(!layout.includes('otherChild'));
});

test('a broken reference blocks only a selection that needs it',async()=>{
  // Forward references, including broken ones, must not reserve record slots.
  const d = directory([
    ['goneLink','TEXT','other','a',null,['absent','absent2','4294967295:4294967295']],
    ['broken','INSTANCE','other','b','deleted'], ...rows,
    ['unset','RECTANGLE','detail','b',null,['4294967295:4294967295']]
  ]);
  assert.equal(d.has('absent'),false);
  assert.equal([...d.ids()].length,d.size);
  assert.deepEqual(d.record('unset').links,[]);
  assert.deepEqual(d.record('goneLink').links,['absent','absent2']);
  assert.equal(d.record('broken').master,'deleted');
  assert(d.select(['screen']).includes('detail'));
  assert.throws(()=>d.select(['other'],{links:false}),/Missing instance definition/);
  const link = directory([...rows,['bad','TEXT','other','a',null,['gone']]]);
  assert(link.select(['other'],{links:false}).includes('bad'));
  assert.throws(()=>link.select(['other']),/Missing navigation destination/);
  const {proveSelections} = await import('./ui-read-index.mjs');
  const reader = {read:ids=>({graph:new Set(d.select(ids))})};
  assert.deepEqual(await proveSelections(reader,['screen','other'],g=>id=>g.has(id)?[id]:[]),['screen']);
});

test('nested sections and library frames keep transitive component users',()=>{
  const d = directory([...rows,['nest','SECTION','section'],['placed','INSTANCE','nest','a','buttonDef'],
    ['folder','FRAME','page'],['variant','SYMBOL','folder'],['inner','INSTANCE','variant','a','buttonDef'],
    ['placed2','INSTANCE','other','a','variant']]);
  assert.equal(d.owner('placed'),'placed');
  assert.equal(d.owner('inner'),'variant');
  assert.deepEqual(d.dependents(['buttonDef']).masters,['buttonDef','variant']);
  assert.deepEqual(new Set(d.dependents(['buttonDef']).screens),new Set(['screen','other','placed']));
  assert(d.select(['other']).includes('variant'));
  assert(!d.select(['other']).includes('placed'));
});

test('instance swaps follow the replacement and keep its original definition',()=>{
  const d=directory([...rows,['swapped','SYMBOL','library'],['shape','VECTOR','swapped'],
    ['user','INSTANCE','other','b','buttonDef',null,['swapped']]]);
  assert.deepEqual(d.dependents(['swapped']),{masters:['swapped'],screens:['other']});
  assert.deepEqual(d.users('swapped'),['user']);
  const branch=d.select(['user'],{branches:true});
  assert(branch.includes('shape') && branch.includes('buttonDef') && !branch.includes('otherChild'));
  assert(!d.select(['screen']).includes('swapped'));
  const repeats=directory([...rows,['copy','INSTANCE','other','a','buttonDef',null,Array(15).fill('iconDef')]],{maxExpanded:24});
  assert.throws(()=>repeats.select(['other']),{code:'limit'});
  const cycle=directory([...rows,['def','SYMBOL','library'],['bad','INSTANCE','iconDef','a','def',null,['iconDef']]]);
  assert.throws(()=>cycle.select(['other','iconDef']),{code:'invalid'});
  const broken=directory([...rows,['bad','INSTANCE','other','b','buttonDef',null,['missing']]]);
  assert.throws(()=>broken.select(['other']),{code:'unsupported'});
});
