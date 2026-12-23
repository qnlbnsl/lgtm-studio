// Build and open a disposable copy after removing the temporary product modules.
import { cp, mkdir, mkdtemp, readFile, rm, symlink, writeFile } from 'node:fs/promises';
import { spawn } from 'node:child_process';
import { tmpdir } from 'node:os';
import { basename, join, resolve } from 'node:path';

const root=resolve(import.meta.dirname,'../../..');
const copy=await mkdtemp(join(tmpdir(),'lgtm-debug-removal-'));
const run=(args,cwd,env=process.env)=>new Promise((resolve,reject)=>{
 const child=spawn(process.execPath,args,{cwd,env,stdio:'inherit'});
 child.on('error',reject);child.on('exit',code=>code===0?resolve():reject(new Error('removal check exited '+code)));
});
try {
 await mkdir(join(copy,'src'));
 for(const part of ['frontend','desktop']) {
  await cp(join(root,'src',part),join(copy,'src',part),{recursive:true,filter:path=>!['node_modules','dist','.cert','.debug-bin','local.json','test-results','playwright-report'].includes(basename(path))});
  await symlink(join(root,'src',part,'node_modules'),join(copy,'src',part,'node_modules'));
 }
 for(const name of ['package.json','pnpm-lock.yaml','pnpm-workspace.yaml'])await cp(join(root,name),join(copy,name));
 for(const name of ['node_modules','third_party'])await symlink(join(root,name),join(copy,name));
 for(const name of ['contracts','mock-server'])await symlink(join(root,'src',name),join(copy,'src',name));
 for(const [part,name] of [['desktop','main.mjs'],['frontend/src','main.ts']]) {
  const path=join(copy,'src',part,name);
  let text=await readFile(path,'utf8');
  text=text.replace(/^import \{ installDebugShipping \} from .*;\n/m,'').replace(/^installDebugShipping\(.*\);\n/m,'');
  if(part==='desktop') text=text.replace(/^import \{ debugPanel \} from .*;\n/m,'').replace(/^    debug = debugPanel\(.*\);$/m,'    debug = { attach() {}, registerSecret() {}, service() {} };');
  await writeFile(path,text);
 }
 await rm(join(copy,'src/desktop/debug-shipping.mjs'));
 await rm(join(copy,'src/frontend/src/debug-shipping.ts'));
 const manifest=join(copy,'src/desktop/package.json');
 const pkg=JSON.parse(await readFile(manifest,'utf8'));delete pkg.scripts['start-debug'];delete pkg.scripts['check-debug'];
 await writeFile(manifest,JSON.stringify(pkg,null,2)+'\n');
 await run(['--check','main.mjs'],join(copy,'src/desktop'));
 await run([join(root,'node_modules/vite/bin/vite.js'),'build'],join(copy,'src/frontend'));
 await run([join(root,'src/desktop/debug/desktop-acceptance.mjs')],root,{...process.env,LGTM_ACCEPTANCE_DESKTOP_ROOT:join(copy,'src/desktop'),LGTM_REMOVAL:'1',LGTM_ORDINARY_MS:'1000'});
} finally {
 await rm(copy,{recursive:true,force:true,maxRetries:20,retryDelay:100});
}
