import assert from 'node:assert/strict';
import { EventEmitter } from 'node:events';
import test from 'node:test';
import { parseDebugArgs, installDebugShipping, boundedInput } from '../desktop/debug-shipping.mjs';

test('ordinary launch ignores stored and environment configuration', async () => {
  let children = 0;
  const app = new EventEmitter();
  const shipping = installDebugShipping({ app, argv: ['electron', '.'], env: { LGTM_DEBUG_DESTINATION: '127.0.0.1:4', LGTM_DEBUG_PIN: 'pin' }, spawnHelper: () => { children++; } });
  assert.equal(typeof shipping, 'function');
  assert.equal(shipping.state(), 'Debug off');
  assert.equal(shipping.url(new URL('https://localhost/')).search, '');
  assert.equal(children, 0);
  await shipping.dispose();
});
test('flags reject missing host, bad port, duplicate and public destinations', () => {
  for (const args of [['--debug=:4'], ['--debug=x:0'], ['--debug=x:65536'], ['--debug=x:3', '--debug=x:4'], ['--debug=8.8.8.8:3'], ['--debug=http://x:3'], ['--debug'], ['--debug=[::]:3']]) assert.throws(() => parseDebugArgs(args, {}), /debug|destination|port|host|public/i);
  assert.equal(parseDebugArgs(['--debug=[::1]:456', '--debug-pin=sha256/'+'A'.repeat(43)+'=', '--debug-credential-file=file'], {}).destination, '[::1]:456');
});
test('bounded nonblocking input never queues a second write without consumption', () => {
 const writes = []; const pipe = { write: x => { writes.push(x); return false; }, writableLength: 0, destroyed: false };
 const input = boundedInput(pipe, 'generation');
 const frame = { process: 'a'.repeat(32), component: 'desktop', messageId: 'b'.repeat(32), message: 'x'.repeat(128*1024), final: true };
 assert.equal(input.send(frame), true);
 assert.equal(input.send(frame), false);
 assert.equal(input.pending()[0] <= 256*1024, true);
 input.consume([Buffer.byteLength(writes[0]), 0]);
 pipe.writableLength = 0;
 assert.equal(input.send(frame), true);
 input.revoke();
 assert.equal(input.send(frame), false);
});
test('second invocation reports relaunch without changing the first launch', async () => {
 const app = new EventEmitter(); const ship=installDebugShipping({app, argv:[], env:{}});
 app.emit('second-instance', {}, ['--debug=127.0.0.1:9']);
 assert.match(ship.state(), /Debug off.*relaunch/i);
 await ship.dispose();
});

test('input preserves escape-heavy 96-kibibyte messages inside both source budgets', () => {
 const writes=[];const pipe={write:x=>{writes.push(x);return false},writableLength:0,destroyed:false};
 const input=boundedInput(pipe,'generation');const text='\n'.repeat(96*1024);
 for(const component of ['desktop','renderer']) assert.equal(input.send({component,messageId:'b'.repeat(32),message:text,final:true}),true);
 for(const line of writes)assert.equal(Buffer.from(JSON.parse(line).messageBase64,'base64').toString('utf8'),text);
 assert.ok(input.pending().every(n=>n<=256*1024));
});

test('input credits include early output that has not moved into the pipe', () => {
 const pipe={write:()=>true,writableLength:0,destroyed:false};
 const input=boundedInput(pipe,'generation');
 assert.equal(input.send({component:'desktop',message:'x'.repeat(96*1024),final:true},80*1024),false);
 assert.equal(input.send({component:'desktop',message:'x'.repeat(96*1024),final:true},0),true);
});

test('input loss counters remain cumulative while reports travel through the pipe', () => {
 const writes=[];const pipe={write:x=>{writes.push(x);return true},writableLength:0,destroyed:false};
 const input=boundedInput(pipe,'generation');input.noteLoss(3,30);
 assert.equal(input.send({component:'desktop',message:'ordinary',final:true}),true);
 assert.deepEqual(input.losses(),{chunks:3,bytes:30});
 input.consume([Buffer.byteLength(writes[0]),0]);
 assert.deepEqual(input.losses(),{chunks:3,bytes:30});
 assert.equal(JSON.parse(writes[0]).inputDrops,3);
 input.send({component:'desktop',message:'next',final:true});
 assert.equal(JSON.parse(writes[1]).inputDrops,0);
});

test('native secrets including rotations are registered ahead of early capture and after a helper restart', async () => {
  const app = new EventEmitter();
  app.whenReady = () => Promise.resolve();
  const nativeSecrets = new Set(['fixture-password']);
  for (let i = 0; i < 2; i++) {
    const frames = [];
    const helper = new EventEmitter();
    helper.stdin = Object.assign(new EventEmitter(), {
      write: line => { frames.push(JSON.parse(line)); return true; },
      end: () => queueMicrotask(() => helper.emit('exit', 0)),
    });
    for (const name of ['stdout', 'stderr']) helper[name] = Object.assign(new EventEmitter(), { setEncoding() {} });
    const shipping = installDebugShipping({ app, config: { destination: '' }, nativeSecrets, spawnHelper: () => helper });
    try {
      shipping.record('desktop', 'early');
      await new Promise(setImmediate);
      await new Promise(setImmediate);
      assert.deepEqual(frames.filter(f => f.secrets).flatMap(f => f.secrets), [...nativeSecrets]);
      assert.ok(frames.findIndex(f => f.messageBase64) >= nativeSecrets.size);
      nativeSecrets.add('rotated-' + i);
      shipping.register('rotated-' + i);
      assert.deepEqual(frames.at(-1).secrets, ['rotated-' + i]);
    } finally { await shipping.dispose(); }
  }
});

test('startup input expires while cookie screening is stalled', async () => {
 const realInterval=globalThis.setInterval,realNow=performance.now;
 let watchdog,killed=false;
 globalThis.setInterval=fn=>{watchdog=fn;return {unref(){}}};
 const app=new EventEmitter();app.whenReady=()=>Promise.resolve();
 const pipe=new EventEmitter();pipe.write=()=>true;pipe.end=()=>queueMicrotask(()=>helper.emit('exit',0));
 const helper=new EventEmitter();helper.stdin=pipe;
 for(const channel of ['stdout','stderr']){helper[channel]=new EventEmitter();helper[channel].setEncoding=()=>{}}
 helper.kill=()=>{killed=true;helper.emit('exit',1)};
 const cookies=new EventEmitter();cookies.get=()=>new Promise(()=>{});
 let shipping;
 try {
  shipping=installDebugShipping({app,session:{defaultSession:{cookies}},argv:['--debug=127.0.0.1:9','--debug-pin=sha256/'+'A'.repeat(43)+'=','--debug-credential-file=file'],env:{},spawnHelper:()=>helper});
  globalThis.setInterval=realInterval;
  const win=new EventEmitter();win.webContents=new EventEmitter();win.setTitle=()=>{};win.isDestroyed=()=>false;win.loadURL=()=>{};
  app.emit('browser-window-created',{},win);
  win.webContents.emit('console-message',{message:'bounded early output',level:'info'});
  await new Promise(setImmediate);await new Promise(setImmediate);
  performance.now=()=>realNow.call(performance)+60000;
  watchdog();
  assert.equal(killed,true);assert.match(shipping.state(),/startup input expired/);
 } finally {
  performance.now=realNow;globalThis.setInterval=realInterval;await shipping?.dispose();
 }
});

test('the temporary module owns the second-invocation exit', () => {
 const app=new EventEmitter();let exited;
 app.requestSingleInstanceLock=()=>false;app.exit=code=>{exited=code};
 const dispose=installDebugShipping({app,argv:['--debug=invalid'],env:{}});
 assert.equal(exited,0);assert.equal(typeof dispose,'function');
});

test('a desktop launch can attach to the same explicit session as server and runner', () => {
 const base=['--debug=localhost:456','--debug-pin=sha256/'+'A'.repeat(43)+'=','--debug-credential-file=file'];
 assert.equal(parseDebugArgs([...base,'--debug-session='+'a'.repeat(32)],{}).session,'a'.repeat(32));
 assert.throws(()=>parseDebugArgs([...base,'--debug-session=invalid'],{}),/session/);
});
