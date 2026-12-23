// A disposable, headless Electron check of the actual development entry point.
// Run after building the two Go programs; no existing stack is contacted.
import assert from 'node:assert/strict';
import { spawn } from 'node:child_process';
import { createServer } from 'node:http';
import { createServer as createTLSServer } from 'node:https';
import { existsSync } from 'node:fs';
import { mkdtemp, readFile, readdir, rm, writeFile, mkdir } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join, resolve } from 'node:path';
import { createRequire } from 'node:module';
import { PRODUCT, WEB_CONTRACT } from '../contract.mjs';
import { setTimeout as delay } from 'node:timers/promises';

// The folder that holds the built lgtm-debug-collector and lgtm-debug-forwarder.
const programs = process.env.LGTM_DEBUG_PROGRAMS || '/tmp';
const root = resolve(import.meta.dirname, '../../../..');
const desktop = process.env.LGTM_ACCEPTANCE_DESKTOP_ROOT || join(root, 'src/client/electron');
const require = createRequire(join(desktop, 'package.json'));
const electron = require('electron');
const directory = await mkdtemp(join(tmpdir(), 'lgtm-desktop-acceptance-'));
let collector = spawn(join(programs,'lgtm-debug-collector'), ['--dir', join(directory, 'logs')], { stdio: ['ignore', 'pipe', 'pipe'] });
let announcement = '', collectorErrors = '';
collector.stdout.on('data', b => announcement += b);
collector.stderr.on('data', b => collectorErrors += b);
const waitFor = async (fn, timeout = 10000) => { const start = Date.now(); while (!fn()) { if (Date.now() - start > timeout) throw new Error('acceptance timeout: ' + collectorErrors); await delay(25); } };
let server, stalled;
const fixture = join(desktop, '.debug-bin', 'acceptance-entry-'+process.pid+'.mjs');
try {
 await waitFor(() => announcement.includes('LGTM_DEBUG_CREDENTIAL\n'));
 const destination = /--debug='([^']+)'/.exec(announcement)[1];
 const pin = /--debug-pin='([^']+)'/.exec(announcement)[1];
 const token = /LGTM_DEBUG_CREDENTIAL'\n([^\n]+)/.exec(announcement)[1];
 const tokenFile = join(directory, 'credential');
 const passwordFile = join(directory, 'password');
 const password = 'synthetic/+=development-password';
 await writeFile(tokenFile, token, { mode: 0o600 }); await writeFile(passwordFile, password, { mode: 0o600 });
 let signIns = 0;
 server = createServer(async (request, response) => {
  if (request.url.startsWith('/lgtm.v1.SessionService/')) {
   response.setHeader('content-type', 'application/json');
   if (request.url.endsWith('GetServer')) return response.end(JSON.stringify({ product: PRODUCT, contract: WEB_CONTRACT, signedIn: request.headers.cookie?.includes('session=synthetic-cookie') || false }));
   let body = ''; for await (const chunk of request) body += chunk;
   assert.equal(JSON.parse(body).password, password); signIns++;
   response.setHeader('set-cookie', 'session=synthetic-cookie; HttpOnly; SameSite=Strict; Path=/');
   return response.end(JSON.stringify({ result: 'SIGN_IN_RESULT_SIGNED_IN' }));
  }
  response.setHeader('content-type', 'text/html');
  response.end('<html><head><title>Fixture website</title></head><body><input id="input"/><script>console.log("renderer startup output");setInterval(()=>{window.maxGap=Math.max(window.maxGap||0,performance.now()-(window.lastBeat||performance.now()));window.lastBeat=performance.now();window.beats=(window.beats||0)+1},100)</script></body></html>');
 });
 await new Promise(resolve => server.listen(0, '127.0.0.1', resolve));
 await mkdir(join(desktop, '.debug-bin'), { recursive: true });
 await writeFile(fixture, `
import { app, BrowserWindow } from 'electron';
import { writeFileSync } from 'node:fs';
let maxGap=0,last=performance.now(),ticks=0;
const timer=setInterval(()=>{const now=performance.now();maxGap=Math.max(maxGap,now-last);last=now;ticks++},100);
await import('../main.mjs');
app.on('browser-window-created',(_event,win)=>{
 let sampled=false;
 win.webContents.on('did-finish-load',()=>{
  if(sampled)return;sampled=true;
  setTimeout(async()=>{
   console.log('main arbitrary '+process.env.TEST_TEXT);
   if(process.env.TEST_RECOVER==='1')setTimeout(()=>{win.webContents.forcefullyCrashRenderer();setTimeout(()=>win.webContents.reload(),200)},1800);
   await win.webContents.executeJavaScript('console.log('+JSON.stringify('renderer arbitrary '+process.env.TEST_TEXT)+')');
   await win.webContents.executeJavaScript('document.querySelector("#input").value="responsive"');
   if(process.env.TEST_PRODUCE==='1'){
    let produced=0;const producer=setInterval(()=>{
      const renderer=[];
      for(let n=0;n<17 && produced<5000;n++,produced++){
        const line='outage-record '+produced+' '+'.'.repeat(['full','kill'].includes(process.env.TEST_FAILURE)?1800:430);
        if(produced%2)renderer.push(line);else console.log(line);
      }
      if(renderer.length)void win.webContents.executeJavaScript('for(const text of '+JSON.stringify(renderer)+')console.log(text)');
      if(produced===5000)clearInterval(producer);
    },100);
   }
  },1000);
  setTimeout(async()=>{
   const title=win.getTitle();const beats=await win.webContents.executeJavaScript('window.beats');const rendererMaxGap=await win.webContents.executeJavaScript('window.maxGap');
   win.webContents.reload();
   setTimeout(()=>{writeFileSync(process.env.TEST_REPORT,JSON.stringify({title,afterReload:win.getTitle(),maxGap,rendererMaxGap,ticks,beats,quitRequestedAt:Date.now()}));clearInterval(timer);if(process.env.TEST_NOQUIT!=='1')app.quit()},700);
  },Number(process.env.TEST_DURATION));
 });
});
`);
 let text = 'λ'.repeat(5998) + password + '\nError: synthetic stack\n    at synthetic-tool (source.ts:4)\n';
 text += 'λ'.repeat(Math.floor((98303 - Buffer.byteLength(text)) / 2));
 text += 'x'.repeat(98303 - Buffer.byteLength(text)) + '\n';
 assert.equal(Buffer.byteLength(text), 96 * 1024);
 const run = async (name, flags, duration) => {
  const report = join(directory, name + '.json');
  const userData=join(directory,name);
  const child = spawn(electron, ['--no-sandbox', '--disable-gpu', '--ozone-platform=headless', '--user-data-dir='+userData, fixture, '--', ...flags], {
   cwd: desktop, env: { ...process.env, LGTM_DESKTOP_URL: `http://127.0.0.1:${server.address().port}`, LGTM_DESKTOP_PASSWORD_FILE: passwordFile, LGTM_DEBUG_FORWARDER: process.env.LGTM_DESKTOP_FAILURE==='blocked'?join(programs,'lgtm-debug-blocked-helper'):join(programs,'lgtm-debug-forwarder'), LGTM_DEBUG_DESTINATION: destination, LGTM_DEBUG_PIN: pin, LGTM_DEBUG_CREDENTIAL_FILE: tokenFile, TEST_TEXT: process.env.LGTM_DESKTOP_OUTAGE==='1'||process.env.LGTM_DESKTOP_FAILURE?'':text, TEST_REPORT: report, TEST_DURATION: String(duration), TEST_PRODUCE: name==='active'?(process.env.LGTM_DESKTOP_FAILURE?'1':process.env.LGTM_DESKTOP_OUTAGE || ''):'', TEST_FAILURE:process.env.LGTM_DESKTOP_FAILURE||'',TEST_NOQUIT:name==='active'&&process.env.LGTM_DESKTOP_FAILURE==='kill'?'1':'',TEST_RECOVER:name==='active'&&process.env.LGTM_DESKTOP_OUTAGE!=='1'&&!process.env.LGTM_DESKTOP_FAILURE?'1':'' }, stdio: ['ignore', 'pipe', 'pipe'],
  });
  let secondary;
  if(name==='active'&&process.env.LGTM_DESKTOP_OUTAGE!=='1'&&!process.env.LGTM_DESKTOP_FAILURE)setTimeout(()=>{
    secondary=spawn(electron,['--no-sandbox','--disable-gpu','--ozone-platform=headless','--user-data-dir='+userData,fixture,'--','--debug=127.0.0.1:1'],{cwd:desktop,env:{...process.env,LGTM_DESKTOP_URL:`http://127.0.0.1:${server.address().port}`,TEST_REPORT:join(directory,'second.json'),TEST_DURATION:'1000'},stdio:'ignore'});
  },2000);
  let outputBytes=0,errors='';child.stdout.on('data',b=>outputBytes+=b.length);child.stderr.on('data',b=>{errors=(errors+b).slice(-4096)});
  let killTimer;
  if(name==='active'&&process.env.LGTM_DESKTOP_FAILURE==='kill')killTimer=setInterval(()=>{if(existsSync(report)){clearInterval(killTimer);child.kill('SIGKILL')}},20);
  const result = await new Promise(resolve=>child.once('exit',(code,signal)=>resolve({code,signal})));
  if(name==='active'&&process.env.LGTM_DESKTOP_FAILURE==='kill')assert.equal(result.signal,'SIGKILL');else assert.equal(result.code,0,JSON.stringify(result)+' '+errors);
  const value=JSON.parse(await readFile(report,'utf8'));value.shippingQuitMs=Date.now()-value.quitRequestedAt;return value;
 };
 const ordinary=await run('ordinary',[],Number(process.env.LGTM_ORDINARY_MS || 30000));
 if(process.env.LGTM_REMOVAL==='1'){ assert.doesNotMatch(ordinary.title,/Debug/);assert.ok(signIns>0);console.log(JSON.stringify({removal:true,ordinary,signIns,passed:true})); } else {
 assert.match(ordinary.title,/Debug off/);assert.match(ordinary.afterReload,/Debug off/);
 let senderFiles=[];try{senderFiles=await readdir(join(directory,'logs','development'))}catch{}
 assert.equal(senderFiles.length,0,'ordinary launch shipped records');
 let reconnect;
 if(process.env.LGTM_DESKTOP_FAILURE){
   collector.kill('SIGTERM');await new Promise(resolve=>collector.once('exit',resolve));
   if(process.env.LGTM_DESKTOP_FAILURE==='stall'){
     const key=await readFile(join(directory,'logs-credentials','key.pem')),cert=await readFile(join(directory,'logs-credentials','certificate.pem'));
     stalled=createTLSServer({key,cert},(req,res)=>req.resume());
     await new Promise(resolve=>stalled.listen(Number(destination.split(':').at(-1)),'127.0.0.1',resolve));
   }
 }

 if(process.env.LGTM_DESKTOP_OUTAGE==='1'){
   collector.kill('SIGTERM');await new Promise(resolve=>collector.once('exit',resolve));
   reconnect=setTimeout(()=>{collector=spawn(join(programs,'lgtm-debug-collector'),['--listen',destination,'--dir',join(directory,'logs')],{stdio:['ignore','ignore','pipe']});collector.stderr.on('data',b=>collectorErrors+=b)},31000);
 }
 if(process.env.LGTM_DESKTOP_INVALID==='1') {
  for(const [name,flags,error] of [
   ['missing-host',['--debug=:4'],/destination host/],
   ['invalid-port',['--debug=localhost:0'],/destination port/],
   ['duplicate',['--debug=localhost:4','--debug=localhost:5'],/duplicate/],
   ['public',['--debug=8.8.8.8:4'],/policy/],
   ['pin',['--debug='+destination,'--debug-pin=sha256/'+'A'.repeat(43)+'=','--debug-credential-file='+tokenFile],/certificate pin mismatch/],
  ]) {
   const result=await run(name,flags,4000);
   assert.match(result.title,/Debug unavailable/);assert.match(result.title,error);
   let files=[];try{files=await readdir(join(directory,'logs','development'))}catch{}
   assert.equal(files.length,0,'rejected destination received payload');
  }
  console.log(JSON.stringify({invalidDestinations:true,passed:true}));
 } else {
 const active=await run('active',['--debug='+destination,'--debug-pin='+pin,'--debug-credential-file='+tokenFile],process.env.LGTM_DESKTOP_FAILURE?(['full','kill'].includes(process.env.LGTM_DESKTOP_FAILURE)?35000:12000):process.env.LGTM_DESKTOP_OUTAGE==='1'?56000:5000);
 if(process.env.LGTM_DESKTOP_FAILURE){
   assert.match(active.title,/Debug on/);
   const losses=title=>Number(/(\d+) input chunks/.exec(title)[1]);
   assert.ok(losses(active.afterReload)>=losses(active.title),'cumulative input loss decreased');
   if(['full','kill'].includes(process.env.LGTM_DESKTOP_FAILURE)){const bytes=Number(/(\d+) buffered bytes/.exec(active.title)[1]);assert.ok(bytes>8*1024*1024-65536);assert.ok(bytes<=8.5*1024*1024);}
assert.ok(active.maxGap<250);assert.ok(active.rendererMaxGap<250);assert.ok(active.shippingQuitMs<=2000,JSON.stringify(active));
   console.log(JSON.stringify({failure:process.env.LGTM_DESKTOP_FAILURE,ordinary,active,signIns,passed:true}));
 } else {
 assert.match(active.title,/Debug on.*Connected/);assert.match(active.afterReload,/Debug on/);
 if(process.env.LGTM_DESKTOP_OUTAGE!=='1')assert.match(active.title,/Relaunch required/);
 const sessions=await readdir(join(directory,'logs','development'));assert.equal(sessions.length,1);
 const received=new Set();
 const files=await readdir(join(directory,'logs','development',sessions[0]));
 for(const component of ['desktop','renderer']){
  const content=await readFile(join(directory,'logs','development',sessions[0],component+'.jsonl'),'utf8');
  assert.ok(!content.includes(password));assert.ok(!content.includes('synthetic-cookie'));
  const records=content.trim().split('\n').map(JSON.parse);const groups=new Map();
  for(const r of records){const m=/^outage-record (\d+)/.exec(r.message||'');if(m)received.add(Number(m[1]));const a=groups.get(r.messageId)||[];a.push(r);groups.set(r.messageId,a)}
  const messages=[...groups.values()].map(a=>a.sort((x,y)=>(x.fragmentIndex||0)-(y.fragmentIndex||0)).map(x=>x.message||'').join(''));
  const expected = (component === 'desktop' ? 'main arbitrary ' : 'renderer arbitrary ') + (process.env.LGTM_DESKTOP_OUTAGE==='1'?'':text.replaceAll(password, '[REDACTED]')) + (component === 'desktop' ? '\n' : '');
  assert.ok(messages.includes(expected), component + ' full output differs from redacted source');
  assert.ok(content.trim().split('\n').every(x => Buffer.byteLength(x + '\n') <= 16 * 1024 + 80));
 }
 if(process.env.LGTM_DESKTOP_OUTAGE==='1')assert.equal(received.size,5000);
 if(process.env.LGTM_DESKTOP_OUTAGE!=='1'){
  const again=await run('ordinary-again',[],1000);assert.match(again.title,/Debug off/);assert.equal((await readdir(join(directory,'logs','development'))).length,1);
  const debugAgain=await run('debug-again',['--debug='+destination,'--debug-pin='+pin,'--debug-credential-file='+tokenFile],2000);assert.match(debugAgain.title,/Debug on/);assert.equal((await readdir(join(directory,'logs','development'))).length,2);
 }
 console.log(JSON.stringify({ordinary,active,signIns,files,outageRecords:received.size,passed:true}));
 }
 }
} } finally {
 collector.kill('SIGTERM'); server?.close();stalled?.closeAllConnections();stalled?.close(); await rm(fixture,{force:true}); await rm(directory,{recursive:true,force:true,maxRetries:20,retryDelay:100});
}
