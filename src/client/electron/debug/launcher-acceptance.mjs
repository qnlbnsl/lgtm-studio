// Exercise the printed launcher in a disposable copy with headless Electron.
import assert from 'node:assert/strict';
import {createRequire} from 'node:module';
import { cp,mkdir,mkdtemp,readFile,readdir,rm,symlink,writeFile } from 'node:fs/promises';
import { spawn } from 'node:child_process';
import { createServer } from 'node:http';
import { dirname,join,resolve } from 'node:path';
// The folder that holds the built lgtm-debug-collector and lgtm-debug-forwarder.
const programs = process.env.LGTM_DEBUG_PROGRAMS || '/tmp';
const root=resolve(import.meta.dirname,'../../../..'), copy=await mkdtemp('/tmp/lgtm-launcher-');
const npm=process.env.LGTM_LAUNCHER_SMOKE_NPM||join(dirname(process.execPath),'npm');
let collector,child,server;
try {
 await mkdir(join(copy,'src'));
 for(const part of ['internal','client/electron'])await cp(join(root,'src',part),join(copy,'src',part),{recursive:true,filter:p=>!['node_modules','.debug-bin','local.json'].includes(p.split('/').at(-1))});
 for(const name of ['go.mod','go.sum'])await cp(join(root,name),join(copy,name));
 for(const name of ['contracts'])await symlink(join(root,'src',name),join(copy,'src',name));
 const electron=createRequire(join(root,'src/client/electron/package.json'))('electron');
 await mkdir(join(copy,'src/client/electron/node_modules/electron'),{recursive:true});
 const wrapper=join(copy,'headless-electron');
 await writeFile(wrapper,"#!/bin/sh\nexec '"+electron.replaceAll("'","'\\''")+"' --no-sandbox --disable-gpu --ozone-platform=headless \"$@\"\n",{mode:0o700});
 await writeFile(join(copy,'src/client/electron/node_modules/electron/package.json'),'{"type":"module"}');
 await writeFile(join(copy,'src/client/electron/node_modules/electron/index.js'),'export default '+JSON.stringify(wrapper)+';');
 await mkdir(join(copy,'src/client/electron/node_modules/.bin'));await symlink(wrapper,join(copy,'src/client/electron/node_modules/.bin/electron'));
 const manifest=join(copy,'src/client/electron/package.json'),pkg=JSON.parse(await readFile(manifest,'utf8'));pkg.main='smoke.mjs';await writeFile(manifest,JSON.stringify(pkg));
 await writeFile(join(copy,'src/client/electron/smoke.mjs'),`
import {app} from 'electron';
import {writeFileSync} from 'node:fs';
app.commandLine.appendSwitch('no-sandbox');app.commandLine.appendSwitch('disable-gpu');app.commandLine.appendSwitch('ozone-platform','headless');
await import('./main.mjs');
app.on('browser-window-created',(_event,win)=>win.webContents.once('did-finish-load',()=>{console.log('launcher main smoke');setTimeout(()=>{writeFileSync(process.env.SMOKE_REPORT,win.getTitle());app.quit()},Number(process.env.SMOKE_DURATION||2500))}));
`);
 server=createServer((req,res)=>{res.setHeader('content-type','text/html');res.end('<html><title>Smoke</title><script>console.log('+JSON.stringify('launcher renderer smoke\n')+')</script></html>')});await new Promise(r=>server.listen(0,'127.0.0.1',r));
 collector=spawn(join(programs,'lgtm-debug-collector'),['--dir',join(copy,'logs')],{stdio:['ignore','pipe','pipe']});let announcement='';collector.stdout.on('data',b=>announcement+=b);
 const end=Date.now()+10000;while(!announcement.includes('LGTM_DEBUG_CREDENTIAL\n')){if(Date.now()>end)throw Error('collector startup timed out');await new Promise(r=>setTimeout(r,25))}
 const destination=/--debug='([^']+)'/.exec(announcement)[1],pin=/--debug-pin='([^']+)'/.exec(announcement)[1],credential=/LGTM_DEBUG_CREDENTIAL'\n([^\n]+)/.exec(announcement)[1];
 await writeFile(join(copy,'src/client/electron/local.json'),JSON.stringify({debugDestination:destination,debug:{enabled:true,destination}}));
 const ordinary=spawn(npm,['run','start'],{cwd:join(copy,'src/client/electron'),env:{...process.env,SMOKE_REPORT:join(copy,'report'),SMOKE_DURATION:'30000',LGTM_DESKTOP_URL:'http://127.0.0.1:'+server.address().port,LGTM_DESKTOP_PASSWORD_FILE:'',LGTM_DEBUG_DESTINATION:destination,LGTM_DEBUG_PIN:pin,LGTM_DEBUG_CREDENTIAL_FILE:join(copy,'logs-credentials/credential'),LGTM_DEBUG_FORWARDER:join(copy,'must-not-start')},stdio:['ignore','pipe','pipe']});
 child=ordinary;let ordinaryErrors='';ordinary.stdout.resume();ordinary.stderr.on('data',b=>ordinaryErrors=(ordinaryErrors+b).slice(-4096));
 const ordinaryCode=await new Promise((resolve,reject)=>{const timer=setTimeout(()=>{ordinary.kill();reject(Error('ordinary launch timed out'))},45000);ordinary.on('exit',code=>{clearTimeout(timer);resolve(code)})});
 assert.equal(ordinaryCode,0,ordinaryErrors);assert.match(await readFile(join(copy,'report'),'utf8'),/Debug off/);
 let ordinarySessions=[];try{ordinarySessions=await readdir(join(copy,'logs/development'))}catch{}
 assert.equal(ordinarySessions.length,0,'ordinary npm start shipped output');
 child=spawn(npm,['run','start-debug','--','--debug='+destination,'--debug-pin='+pin,'--debug-credential-stdin'],{cwd:join(copy,'src/client/electron'),env:{...process.env,GOFLAGS:((process.env.GOFLAGS||'')+' -buildvcs=false').trim(),SMOKE_REPORT:join(copy,'report'),LGTM_DESKTOP_URL:'http://127.0.0.1:'+server.address().port,LGTM_DESKTOP_PASSWORD_FILE:''},stdio:['pipe','pipe','pipe']});
 let diagnostics='';child.stdout.on('data',b=>diagnostics=(diagnostics+b).slice(-8192));child.stderr.on('data',b=>diagnostics=(diagnostics+b).slice(-8192));child.stdin.end(credential+'\n');
 const code=await new Promise((resolve,reject)=>{const timer=setTimeout(()=>{child.kill();reject(Error('launcher timeout '+diagnostics))},30000);child.on('exit',code=>{clearTimeout(timer);resolve(code)})});
 assert.equal(code,0,diagnostics);assert.match(await readFile(join(copy,'report'),'utf8'),/Debug on .*Connected/);
 const sessions=await readdir(join(copy,'logs/development'));let output='';for(const session of sessions)for(const name of await readdir(join(copy,'logs/development',session)))output+=await readFile(join(copy,'logs/development',session,name),'utf8');
 assert.match(output,/launcher main smoke/);assert.match(output,/launcher renderer smoke/);assert.ok(!output.includes(credential));
 console.log('PASS: thirty-second npm start ignored stored and environment debug settings; npm run start-debug provisioned the printed credential through standard input, built the helper, and shipped both actual desktop sources.');
}finally{
 if(child?.exitCode===null)child.kill();if(collector?.exitCode===null){collector.kill();await new Promise(r=>collector.once('exit',r))}server?.close();await rm(copy,{recursive:true,force:true,maxRetries:20,retryDelay:100});
}
