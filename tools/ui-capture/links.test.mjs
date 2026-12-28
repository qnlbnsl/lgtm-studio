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
