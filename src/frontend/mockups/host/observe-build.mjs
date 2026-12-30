// Temporary local page fixtures for the assigned import acceptance checks.
import {mkdir,writeFile,readFile,readdir,rename,rm} from 'node:fs/promises';
import {resolve} from 'node:path';
import {spawnSync} from 'node:child_process';
import {createHash,randomUUID} from 'node:crypto';
import assert from 'node:assert/strict';
const root=resolve('src/frontend/mockups');
const a='probe-'+randomUUID(), b='probe-'+randomUUID();
const folderA=resolve(root,'pages',a),folderB=resolve(root,'pages',b);
const page='review-'+randomUUID(),next=page+'-renamed';
async function snapshot(folder,base=folder){const out={};for(const e of await readdir(folder,{withFileTypes:true})){const f=resolve(folder,e.name);if(e.isDirectory())Object.assign(out,await snapshot(f,base));else out[f.slice(base.length+1)]=createHash('sha256').update(await readFile(f)).digest('hex');}return out;}
function build(team){return spawnSync(process.execPath,[root+'/host/build.mjs','--team',team],{encoding:'utf8'});}
const before=await snapshot(root+'/site');
try {
 await mkdir(folderA);await mkdir(folderB);
 await writeFile(folderA+'/'+page+'.ts',"import './probe.css'; document.body.dataset.probe='ready';");
 await writeFile(folderA+'/probe.css','.probe { color: rgb(12, 34, 56); }');
 let run=build(a);assert.equal(run.status,0,run.stderr);
 const html=await readFile(root+'/site/'+page+'.html','utf8');
 assert(html.indexOf('./assets/'+a+'/style.css')>html.indexOf('./assets/shared/style.css'));
 assert((await readFile(root+'/site/assets/'+a+'/style.css','utf8')).includes('.probe'));
 console.log('Team CSS emitted and linked after shared CSS: passed.');
 await rename(folderA+'/'+page+'.ts',folderA+'/'+next+'.ts');
 run=build(a);assert.equal(run.status,0,run.stderr);
 await assert.rejects(readFile(root+'/site/'+page+'.html'));
 assert((await readFile(root+'/site/'+next+'.html','utf8')).includes(next+'.js'));
 console.log('Rename removes obsolete owned HTML: passed.');
 await writeFile(folderB+'/'+next+'.ts','document.body.dataset.probe="duplicate";');
 const collisionBefore=await snapshot(root+'/site');run=build(a);assert.notEqual(run.status,0);
 assert(run.stderr.includes('Duplicate page '+next));
 assert.deepEqual(await snapshot(root+'/site'),collisionBefore);
 console.log('Duplicate cross-team name refused before any output changes: passed (expected build exit '+run.status+').');
} finally {
 await rm(folderA,{recursive:true,force:true});await rm(folderB,{recursive:true,force:true});
 for(const name of [a,b]){await rm(root+'/site/assets/'+name,{recursive:true,force:true});await rm(root+'/site/static/'+name,{recursive:true,force:true});}
 for(const name of [page,next])await rm(root+'/site/'+name+'.html',{force:true});
}
assert.deepEqual(await snapshot(root+'/site'),before);
console.log('Temporary fixtures removed; original site checksums restored.');
