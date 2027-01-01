import assert from 'node:assert/strict';
import { readFile, writeFile } from 'node:fs/promises';
import { join } from 'node:path';
import test from 'node:test';
import { keepDrawings } from './drawings.mjs';

// A process that holds the text of its file. A job names what it does in `Action`.
function tools(changes = {}) {
  const started = [], limit = { open:2,quiet:60_000,memory:100,free:10,job:60_000,...changes };
  let active = 0;
  function start(script,dir) {
    const { promise:exited,resolve:exit } = Promise.withResolvers(), dead = exited.then(() => { throw Error('stopped'); });
    dead.catch(() => {});
    const tool = { script,exited,killed:false,jobs:0,held:undefined,kill() { tool.killed = true; exit(1); } };
    const steps = {
      async open(file) { tool.held = file ? await readFile(file,'utf8') : ''; return {}; },
      async run(dir) {
        const { Action:action,memory = 1,wait } = JSON.parse(await readFile(join(dir,'arguments.json')));
        assert.equal(tool.busy ?? false,false,'Two jobs ran on one drawing.');
        tool.busy = true;
        tools.most = Math.max(tools.most ?? 0,++active);
        if (wait) await Promise.race([wait==='ever' ? new Promise(() => {}) : new Promise(r => setTimeout(r,wait)),dead]).finally(() => active--);
        else active--;
        tool.busy = false;
        tool.jobs++;
        if (action==='crash') { tool.kill(); await dead; }
        if (action==='animated') return { whole:true };
        if (action==='capture') { await writeFile(join(dir,'edited.fig'),tool.held+'+'); return { saved:true }; }
        await writeFile(join(dir,'result.json'),JSON.stringify({ saw:tool.held }));
        return { memory,check:action==='check',spent:action==='spent' };
      },
      async whole(dir) { await writeFile(join(dir,'edited.fig'),tool.held+' whole'); return { saved:true }; },
      async confirm(dir) { await writeFile(join(dir,'result.json'),JSON.stringify({ saw:tool.held })); return { memory:1 }; },
    };
    tool.ask = (step,argument) => Promise.race([steps[step](argument),dead]);
    started.push(tool);
    if (script==='ui-check.mjs') exit(changes.check ?? 0);
    return tool;
  }
  const drawings = keepDrawings({ start,limit,free:() => changes.available ?? 1000 });
  const run = (Action,file,{ signal = new AbortController().signal,...more } = {}) =>
    drawings.run({ Action,...more },file && new Blob([file]),Action==='capture' || Action==='animated',signal);
  const opened = () => started.filter(t => t.script==='ui-open.mjs');
  return { drawings,run,opened,alive:() => opened().filter(t => !t.killed) };
}

test('a drawing stays open for the next job on the same file', async t => {
  const { drawings,run,opened } = tools();
  t.after(drawings.close);
  for (let i=0;i<3;i++) assert.deepEqual((await run('check','A')).result,{ saw:'A' });
  assert.equal(opened().length,1);
  assert.equal(opened()[0].jobs,3);
});

test('a changed file is never answered from the open drawing', async t => {
  const { drawings,run,opened } = tools();
  t.after(drawings.close);
  await run('prove','A');
  assert.deepEqual((await run('prove','A, edited outside')).result,{ saw:'A, edited outside' });
  assert.equal(opened().length,2);
});

test('a save is read from its file by another process, which then stays open', async t => {
  const { drawings,run,opened,alive } = tools();
  t.after(drawings.close);
  const { result,document } = await run('capture','A');
  assert.deepEqual([result.saw,await document.text()],['A+','A+']);
  assert.equal(opened()[0].killed,true);
  // The reply can be lost. The server then sends the file from before the save again.
  assert.equal((await run('prove','A')).result.saw,'A');
  assert.equal((await run('prove','A+')).result.saw,'A+');
  assert.equal(opened().length,3);
  assert.equal(alive().length,2);
});

test('a save of the whole file starts again in a process that loads every page', async t => {
  const { drawings,run,opened,alive } = tools();
  t.after(drawings.close);
  await run('prove','A');
  assert.equal(await (await run('animated','A')).document.text(),'A whole');
  assert.equal(opened().length,3);
  assert.equal(alive().length,1);
});

test('a job that does not end well discards the drawing', async t => {
  for (const [name,action,more,changes] of [
    ['crash','crash'],['a failed check','check',{},{ check:1 }],['time limit','prove',{ wait:'ever' },{ job:50 }],
    ['cancel','prove',{ wait:'ever',signal:AbortSignal.timeout(50) }],['cancel before the start','prove',{ signal:AbortSignal.abort() }],
  ]) await t.test(name,async t => {
    const { drawings,run,alive } = tools(changes);
    t.after(drawings.close);
    await run('prove','A');
    await assert.rejects(run(action,'A',more));
    assert.equal(alive().length,0);
    assert.equal(drawings.open,0);
    assert.equal((await run('prove','A')).result.saw,'A');
  });
});

test('jobs on one drawing never share a process, and two drawings run side by side', async t => {
  const { drawings,run,opened } = tools();
  t.after(drawings.close);
  await run('prove','A');
  tools.most = 0;
  await Promise.all([run('prove','A',{ wait:50 }),run('prove','A',{ wait:50 })]);
  assert.equal(opened().length,2);
  await Promise.all([run('prove','A',{ wait:50 }),run('prove','B',{ wait:50 })]);
  assert.equal(tools.most,2);
});

test('an unused, a large or a third drawing closes', async t => {
  await t.test('quiet',async () => {
    const { drawings,run,alive } = tools({ quiet:20 });
    await run('prove','A');
    assert.equal(alive().length,1);
    await new Promise(r => setTimeout(r,60));
    assert.deepEqual([alive().length,drawings.open],[0,0]);
  });
  await t.test('memory of the process',async () => {
    const { run,alive } = tools();
    await run('prove','A',{ memory:101 });
    assert.equal(alive().length,0);
  });
  await t.test('memory of the machine',async () => {
    const { run,alive } = tools({ available:9 });
    await run('prove','A');
    assert.equal(alive().length,0);
  });
  await t.test('a process with the fonts of a capture',async () => {
    const { run,alive } = tools();
    await run('spent','A');
    assert.equal(alive().length,0);
  });
  await t.test('the oldest of three',async t => {
    const { drawings,run,alive } = tools();
    t.after(drawings.close);
    for (const file of ['A','B','A','C']) await run('prove',file);
    assert.deepEqual(alive().map(t => t.held),['A','C']);
  });
});
