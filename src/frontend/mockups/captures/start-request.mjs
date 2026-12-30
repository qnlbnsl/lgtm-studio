// Builds the capture requests of the start screens from the committed lists. It writes no file of the repository.
// node start-request.mjs <folder of the lists> <folder of shared files> <output folder> <list_id prefix> <list names, comma> [screen/state,... to leave out]
// The shared files are shared-keys.json and shared-open-failures.json. They lie beside this script, so in this folder:
// node start-request.mjs . . <output folder> <list_id prefix> <list names, comma>
// FIRST=<screen/state,...> puts states at the beginning. ONLY=<screen/state,...> keeps only these states, in this order.
// A capture opens the page at `start` of start-keys.json if it is there, otherwise at `route`. `route` is the address at the end.
// It leaves out the shared masters without a passed check, and every pulsing dot of the sidebar. These parts are drawn from the page.
// 24 entries of start-workflows.json name the still dot working-field for the pulsing dot (PULSE below). If the pulsing master
// comes back, these entries must name it before PULSE is removed here.
import fs from 'node:fs';import path from 'node:path';
const [lists,masters,out,prefix,names,skipArg='']=process.argv.slice(2);
const show=(folder,f)=>{const file=path.join(folder,f);try{return JSON.parse(fs.readFileSync(file,'utf8'))}catch(error){console.error(`${file}: ${error.message}`);process.exit(1)}};
const keys=show(masters,'shared-keys.json'),open=new Set(show(masters,'shared-open-failures.json').map(x=>x.key));
const pages=new Map(show(lists,'start-keys.json').map(x=>[x.screen+'/'+x.state,x]));
const skip=new Set(skipArg.split(',').filter(Boolean));const omitted=[];
const PULSE='#app > div > aside > div:nth-of-type(4) > nav > div:nth-of-type(1) > div > span:nth-of-type(1)';
const OMIT=i=>i.component==='shared-status-dot'&&i.selector===PULSE||/^(shared-status-dot\/working-pulse-(field|dusk)|shared-studio-triggers\/(?!empty).*|shared-tool-body\/(output|expanded)(-.*)?|shared-field\/textarea-dusk|shared-cited\/.*single-paragraph.*)$/.test(i.component+'/'+i.state);
const bad=[];const states=[];
for(const n of names.split(','))for(const s of show(lists,`start-${n}.json`))for(const t of s.states){
  const id=(s.screen??s.id)+'/'+t.name;if(skip.has(id))continue;
  const p=pages.get(id);if(!p){bad.push('no page key '+id);continue}
  const script={route:p.start??p.route};
  for(const k of ['clicks','focus','hover'])if(t[k]?.length)script[k]=t[k];
  if((t.clicks??[]).length>12||(t.instances??[]).length>128)bad.push('limit '+id);
  const inst=(t.instances??[]).filter(i=>{const o=OMIT(i);if(o)omitted.push(id+' '+i.component+'/'+i.state);return !o}).map(i=>{const key=keys[i.component]?.states?.[i.state];
    if(!key)bad.push(`no master ${i.component}/${i.state} in ${id}`);
    if(open.has(key))bad.push(`open master ${i.component}/${i.state} in ${id}`);
    return {key,selector:i.selector,...(i.overrides?.length?{overrides:i.overrides}:{})}});
  if(inst.length)script.instances=inst;states.push({id,s:{key:p.key,script}});
}
const F=(process.env.FIRST??'').split(',').filter(Boolean),O=(process.env.ONLY??'').split(',').filter(Boolean);
if(O.length){const m=O.map(k=>states.find(x=>x.id===k)??(bad.push('missing '+k),null)).filter(Boolean);states.splice(0,states.length,...m)}
for(const k of F.reverse()){const i=states.findIndex(x=>x.id===k);if(i<0)bad.push('missing '+k);else states.unshift(...states.splice(i,1))}
fs.mkdirSync(out,{recursive:true});let part=[],size=0,no=0;
const flush=()=>{if(!part.length)return;no++;const f=`${out}/${prefix}-${no}.json`;fs.writeFileSync(f,JSON.stringify({list_id:`${prefix}-${no}`,states:part.map(x=>x.s)}));console.log(f,part.length,'states',fs.statSync(f).size,'bytes',part[0].id,'..',part.at(-1).id);part=[];size=0};
for(const x of states){const b=Buffer.byteLength(JSON.stringify(x.s))+1;if(b>58000)bad.push('too large '+x.id);if(size+b>58000||part.length===128)flush();part.push(x);size+=b}
flush();const c={};for(const b of bad){const k=b.replace(/ in .*/,'');c[k]=(c[k]??0)+1}
console.log(states.length,'states, problems:',bad.length,c);const oc={};for(const o of omitted){const k=o.split(' ')[1];oc[k]=(oc[k]??0)+1}console.log('left out',omitted.length,oc);process.exit(bad.length?1:0);
