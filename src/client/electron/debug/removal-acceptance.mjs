// Build and open a disposable copy after removing the temporary product modules.
import { cp, mkdir, mkdtemp, readFile, rm, symlink, writeFile } from 'node:fs/promises';
import { spawn } from 'node:child_process';
import { tmpdir } from 'node:os';
import { basename, join, resolve } from 'node:path';

const root=resolve(import.meta.dirname,'../../../..');
const copy=await mkdtemp(join(tmpdir(),'lgtm-debug-removal-'));
const run=(args,cwd,env=process.env)=>new Promise((resolve,reject)=>{
 const child=spawn(process.execPath,args,{cwd,env,stdio:'inherit'});
 child.on('error',reject);child.on('exit',code=>code===0?resolve():reject(new Error('removal check exited '+code)));
});
try {
 await mkdir(join(copy,'src/client'),{recursive:true});
 for(const part of ['ui','electron']) {
  await cp(join(root,'src/client',part),join(copy,'src/client',part),{recursive:true,filter:path=>!['node_modules','dist','.cert','.debug-bin','local.json','test-results','playwright-report'].includes(basename(path))});
  await symlink(join(root,'src/client',part,'node_modules'),join(copy,'src/client',part,'node_modules'));
 }
 for(const name of ['package.json','pnpm-lock.yaml','pnpm-workspace.yaml'])await cp(join(root,name),join(copy,name));
 for(const name of ['node_modules','third_party'])await symlink(join(root,name),join(copy,name));
 for(const name of ['contracts','mock-server'])await symlink(join(root,'src',name),join(copy,'src',name));
 for(const [part,name] of [['electron','main.mjs'],['ui/src','main.ts']]) {
  const path=join(copy,'src/client',part,name);
  let text=await readFile(path,'utf8');
  text=text.replace(/^import \{ installDebugShipping \} from .*;\n/m,'').replace(/^installDebugShipping\(.*\);\n/m,'');
  if(part==='electron') text=text.replace(/^import \{ debugPanel \} from .*;\n/m,'').replace(/^    debug = debugPanel\(.*\);$/m,'    debug = { attach() {}, release() {}, registerSecret() {}, service() {} };');
  await writeFile(path,text);
 }
 await rm(join(copy,'src/client/electron/debug-shipping.mjs'));
 await rm(join(copy,'src/client/ui/src/debug-shipping.ts'));
 const manifest=join(copy,'src/client/electron/package.json');
 const pkg=JSON.parse(await readFile(manifest,'utf8'));delete pkg.scripts['start-debug'];delete pkg.scripts['check-debug'];
 await writeFile(manifest,JSON.stringify(pkg,null,2)+'\n');
 await run(['--check','main.mjs'],join(copy,'src/client/electron'));
 await run([join(root,'node_modules/vite/bin/vite.js'),'build'],join(copy,'src/client/ui'));
 await run([join(root,'src/client/electron/debug/desktop-acceptance.mjs')],root,{...process.env,LGTM_ACCEPTANCE_DESKTOP_ROOT:join(copy,'src/client/electron'),LGTM_REMOVAL:'1',LGTM_ORDINARY_MS:'1000'});
} finally {
 await rm(copy,{recursive:true,force:true,maxRetries:20,retryDelay:100});
}
