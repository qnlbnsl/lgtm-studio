import test from 'node:test';
import assert from 'node:assert/strict';
import { studio } from './replay.mjs';

test('a positional link waits for hover, focus and the source placements', async () => {
  const html = `<!doctype html><a href="#help">Help</a>
    <button onmouseenter="document.querySelector('input').hidden=false">Load</button>
    <input hidden onfocus="setTimeout(()=>document.body.insertAdjacentHTML('afterbegin','<a id=inbox href=#inbox>Inbox</a>'),400)">`;
  const result = await studio({
    capture:{route:'/demo', hover:'button', focus:'input', instances:[{key:'inbox', selector:'#inbox'}]},
    linkClick:'body>:nth-child(1)',
  }, () => ({status:200, headers:{'content-type':'text/html'}, body:Buffer.from(html).toString('base64')}));
  assert.equal(result.landed, '/demo#inbox');
});

test('a screen keeps the accessible dialog title and measures the room for a redraw', async () => {
  const capture = title => studio({capture:{route:'/demo'}}, () => ({
    status:200, headers:{'content-type':'text/html'}, body:Buffer.from(`<!doctype html>
      <style>h2 { flex:1; overflow-wrap:anywhere; font-size:16px } .head { display:flex; width:240px }</style>
      <div id="dialog" role="dialog" aria-label="${title}"><div class="head"><h2>${title}</h2><button>Close</button></div></div>
      <div style="width:40px;overflow:hidden"><p style="width:200px">Clipped heading</p></div>`).toString('base64'),
  }));
  const first = await capture('Merge branch'), next = await capture('Merge ready'), wide = await capture('Merge ready '.repeat(10));
  const all = spec => [spec,...(spec.children ?? []).flatMap(all)];
  const label = ({spec}) => all(spec).find(n => n.t==='text' && n.text.startsWith('Merge'));
  assert.deepEqual(first.state,next.state);
  assert.deepEqual(first.spec.labels,[['#dialog','Merge branch']]);
  assert.deepEqual(next.spec.labels,[['#dialog','Merge ready']]);
  assert.ok(label(first).room>label(first).w);
  assert.equal(label(first).room,label(next).room);
  assert.ok(label(wide).lines>1);
  assert.equal(label(wide).room,undefined);
  const clipped = all(first.spec).find(n => n.text==='Clipped heading');
  assert.equal(clipped.lines,1);
  assert.equal(clipped.room,undefined);
});

test('interaction evidence distinguishes an identical looking link with another destination', async () => {
  const take = href => studio({capture:{route:'/demo'}}, () => ({
    status:200, headers:{'content-type':'text/html'}, body:Buffer.from(`<!doctype html><a href="${href}">Open</a>`).toString('base64'),
  }));
  const left = await take('/inbox'), right = await take('/sent');
  assert.equal(left.browser,right.browser);
  assert.deepEqual(left.state,right.state);
  assert.notEqual(left.spec.controls,right.spec.controls);
});
