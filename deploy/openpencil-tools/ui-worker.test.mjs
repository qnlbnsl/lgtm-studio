import assert from 'node:assert/strict';
import { mkdtemp, rm, writeFile, readFile } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join, resolve } from 'node:path';
import { spawnSync } from 'node:child_process';
import { test } from 'node:test';

const bundle = process.env.IMPORT_WORKER;
test('the installed runner draws, reopens, checks and reuses the saved result', {skip:!bundle}, async t => {
  const home = await mkdtemp(join(tmpdir(),'import-worker-'));
  t.after(()=>rm(home,{recursive:true,force:true}));
  const run = (script,input) => {
    const worker = spawnSync(process.execPath,['--permission','--allow-fs-read='+resolve(bundle),'--allow-fs-read='+home,
      '--allow-fs-write='+home,'--disallow-code-generation-from-strings',join(resolve(bundle),script+'.mjs')],{cwd:home,input,encoding:'utf8',timeout:30000});
    assert.equal(worker.status,0,worker.stderr.slice(-1200));
    return worker.stdout.trim().split('\n').filter(Boolean).map(s=>JSON.parse(s));
  };
  const job = { Action:'capture',Kind:'component',Key:'one',Name:'Button',Masters:{},Links:{},Capture:{script:{},
    spec:{t:'frame',name:'Button',x:0,y:0,w:40,h:20,bg:'#ffaa00',picture:{x:0,y:0,w:40,h:20,
    backdrop:'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII='}}}};
  const request = async value => writeFile(join(home,'arguments.json'),JSON.stringify(value));
  await request({ Action:'capture',Jobs:[job],Check:true });
  assert.equal(run('ui-worker','new\nrun\n')[1].saved,true);
  assert.equal(run('ui-worker','reopen\nconfirm\n')[1].check,true);
  run('ui-check','');
  const result = JSON.parse(await readFile(join(home,'result.json')));
  assert.ok(result.drawings[0].node && result.checks[0].placement,JSON.stringify(result).slice(0,512));
  await request({Action:'prove', Proofs:{ [result.drawings[0].node]:result.checks[0].proof }});
  const replies = run('ui-worker','reopen\nrun\nrun\n');
  assert.equal(replies.length,3);
  assert.deepEqual(JSON.parse(await readFile(join(home,'result.json'))).unchanged,[result.drawings[0].node]);
});
