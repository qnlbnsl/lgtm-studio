// Exercise the managed capture command through its local preview pipe. No application or editor is needed.
import test from 'node:test';
import assert from 'node:assert/strict';
import { createHash } from 'node:crypto';
import { studio } from './replay.mjs';

const capture = (html, script = {}) => studio({ capture: { route: '/', observe: true, ...script } }, () => ({
  status: 200, headers: { 'content-type': 'text/html' }, body: Buffer.from('<!doctype html>' + html).toString('base64'),
}));
const layers = root => [root, ...(root.children ?? []).flatMap(layers)];
const panel = `<style>aside::before { content: "panel" }</style>
  <aside data-lgtm-source="src/Panel.tsx#Panel">
    <button data-lgtm-source="src/atoms/Button.tsx#Button@primary">
      <svg width="16" height="16"><path d="M1 1H9V9Z"/></svg>Private words
    </button>
  </aside>`;
const hints = [
  { selector: 'aside', key: 'panel' },
  { selector: 'button', key: 'submit' },
  { selector: 'aside button', key: 'action' },
  { selector: 'button', key: 'submit' },
  { selector: 'svg', key: 'icon' },
];

test('the inventory precedes instance reduction, pseudo-elements and vector conversion', async () => {
  const { observations, spec } = await capture(panel, { instances: hints });
  const reversed = await capture(panel, { instances: hints.toReversed() });
  assert.deepEqual(observations, reversed.observations);
  assert.deepEqual(observations.map(({ shape, ...row }) => row), [
    { path: '0/0', tag: 'aside', source: 'src/Panel.tsx#Panel', hints: ['panel'] },
    { path: '0/0/0', tag: 'button', source: 'src/atoms/Button.tsx#Button@primary', hints: ['action', 'submit'] },
    { path: '0/0/0/0', tag: 'svg', hints: ['icon'] },
  ]);
  const marked = layers(spec).filter(n => n.occurrence);
  assert.deepEqual(marked.map(n => n.occurrence), observations.map(n => n.path));
  assert.deepEqual(marked.map(n => n.t), ['frame', 'frame', 'svg']);
  assert.ok(marked.every(n => n.click));
  assert.ok(!JSON.stringify(observations).includes('Private'));
});

test('a component can contain hinted and unhinted occurrences without losing its text properties', async () => {
  const { observations, spec } = await capture(panel, {
    selector: 'aside', instances: [hints[1]], defaults: [{ property: 'caption', value: 'panel' }],
  });
  assert.deepEqual(observations.map(n => n.path), ['0', '0/0', '0/0/0']);
  assert.equal(spec.occurrence, '0');
  assert.deepEqual(layers(spec).filter(n => n.occurrence).map(n => n.occurrence), observations.map(n => n.path));
  assert.ok(layers(spec).some(n => n.prop === 'caption'));
});

test('hidden and fully clipped children stay out while a partially visible control keeps its DOM index', async () => {
  const { observations, spec } = await capture(`
    <div style="position:relative;width:40px;height:30px;overflow:hidden">
      <button hidden>Hidden</button>
      <button style="position:absolute;left:40px">Clipped</button>
      <button style="width:80px">Shown</button>
    </div>
    <button style="visibility:hidden">Hidden</button>
    <div style="opacity:0"><button>Hidden</button></div>
    <button style="clip-path:inset(50%)">Hidden</button>`, { instances: [hints[1]] });
  const controls = observations.filter(n => n.tag === 'button');
  assert.equal(controls.length, 1);
  assert.equal(controls[0].path, '0/0/2');
  assert.equal(controls[0].clipped, true);
  assert.deepEqual(controls[0].hints, ['submit']);
  assert.ok(layers(spec).find(n => n.occurrence === '0/0/2'));
});

test('text and styling are not source evidence, while the child structure contributes to shape', async () => {
  const { observations } = await capture(`
    <button data-lgtm-source="../escape#Button">A</button>
    <button class="secret" style="color:red" data-lgtm-source="/private/Button.ts#Button">B</button>
    <button><b>A</b></button>`);
  const [one, two, three] = observations.filter(n => n.tag === 'button');
  assert.ok(one.shape);
  assert.equal(one.shape, two.shape);
  assert.notEqual(one.shape, three.shape);
  assert.ok(observations.every(n => !n.source));
  assert.ok(!JSON.stringify(observations).includes('secret'));
});

test('the inventory refuses oversized trees, including hidden branches, without returning a partial capture', async () => {
  await assert.rejects(capture('Visible<div hidden>' + '<span></span>'.repeat(17000) + '</div>'), /tooLarge/);
  await assert.rejects(capture('<div>'.repeat(150) + 'deep' + '</div>'.repeat(150)), /tooLarge/);
  await assert.rejects(capture('<style>button { width: 4px; height: 4px; padding: 0 }</style>' + '<button></button>'.repeat(4100)), /tooLarge/);
});

test('direct captures still reduce declared placements by default', async () => {
  const result = await capture(panel, { observe: undefined, instances: [hints[0]] });
  assert.equal(result.observations, undefined);
  assert.ok(layers(result.spec).some(n => n.t === 'instance' && n.of === 'panel'));
  assert.ok(layers(result.spec).every(n => !n.occurrence));
});

test('component selection retains the original clip from ancestors outside its root', async () => {
  const { observations } = await capture(`
    <div style="width:40px;overflow:clip">
      <section style="width:150px"><button style="margin-left:80px">Outside</button></section>
    </div>`, { selector: 'section' });
  assert.equal(observations.length, 1);
  assert.equal(observations[0].clipped, true);
});

test('a fixed control that escapes a clipped ancestor still has a stable interaction target', async () => {
  const { observations, spec } = await capture(`
    <div style="width:20px;overflow:hidden">
      Outer<button id="floating" style="position:fixed;top:40px;left:50px">Active</button>
    </div>`);
  const button = observations.find(n => n.tag === 'button');
  assert.equal(button.path, '0/0/0');
  assert.equal(button.clipped, undefined);
  assert.equal(layers(spec).find(n => n.occurrence === button.path).click, '#floating');
});

test('a vector shape groups equivalent paths without merging unrelated icons into one candidate', async () => {
  const { observations } = await capture(`
    <svg width="16" height="16"><path d="M1 1H9V9Z"/></svg>
    <svg width="22" height="22"><path fill="red" d="M1 1H9V9Z"/></svg>
    <svg width="16" height="16"><path d="M3 1L4 3H0Z"/></svg>`);
  assert.equal(observations.length, 3);
  assert.equal(observations[0].shape, observations[1].shape);
  assert.notEqual(observations[0].shape, observations[2].shape);
  assert.ok(!JSON.stringify(observations).includes('M1 1H9V9Z'));
});

test('a hinted part of an atomic vector remains observable without an editable layer', async () => {
  const { observations, spec } = await capture(panel, { instances: [{ key: 'glyph', selector: 'svg path' }] });
  const glyph = observations.find(n => n.tag === 'path');
  assert.deepEqual(glyph.hints, ['glyph']);
  assert.equal(glyph.atomic, true);
  assert.equal(observations.find(n => n.tag === 'svg').atomic, undefined);
  assert.ok(layers(spec).every(n => n.occurrence !== glyph.path));
});

test('a component with a separate outline keeps the occurrence on its whole root', async () => {
  const { spec } = await capture('<button style="overflow:hidden;outline:1px solid red">Save</button>', { selector: 'button' });
  assert.equal(spec.occurrence, '0');
  assert.equal(layers(spec).filter(n => n.occurrence === '0').length, 1);
});

test('hint conflicts and inventory bytes are bounded independently of the element count', async () => {
  const instances = Array.from({ length: 65 }, (_, i) => ({ selector: 'button', key: 'button-' + i }));
  await assert.rejects(capture('<button>Save</button>', { instances }), /tooLarge/);
  const many = '<style>button { width: 4px; height: 4px; padding: 0 }</style>' + '<button></button>'.repeat(3000);
  await assert.rejects(capture(many, { instances: ['a', 'b'].map(c => ({ selector: 'button', key: c.repeat(220) })) }), /tooLarge/);
});

test('planned placement follows the observed path and refuses stale or incomplete evidence', async()=>{
  const html='<button data-lgtm-source="app.ts#Button">Save</button>';
  const { observations:[{path,source,shape}] }=await capture(html);
  const item={key:'save',path,source,shape};
  const apply=(dom,instances=[item])=>capture(dom,{observe:false,instances});
  const {spec}=await apply(html);
  assert.equal(layers(spec).find(n=>n.t==='instance')?.of,'save');
  const mapping = { ...item, selector:'button', anchor:'mapping' };
  const mapped = await apply(html,[mapping]);
  assert.equal(layers(mapped.spec).find(n=>n.t==='instance')?.of,'save');
  await assert.rejects(apply(html.replace('Button','Other'),[mapping]));
  await assert.rejects(apply('<b>moved</b>'+html));
  await assert.rejects(apply(html+html));
  await assert.rejects(apply(html.replace('Button','Other')));
  await assert.rejects(apply(html,[item,item]));
});

test('the saved screen retains a panel, a restyled button and its nested vector component', async()=>{
  const { replay }=await import('./replay.mjs');
  const html=`<style>body{margin:0}aside{width:180px;height:70px;background:#eee}button{display:block;padding:0;border:0;width:80px;height:32px;background:#1266ee}svg{display:block}</style>
    <aside data-lgtm-source="web/app.ts#Panel"><button data-lgtm-source="web/app.ts#Button">
    <svg width="16" height="16" data-lgtm-source="web/app.ts#Icon"><path d="M1 1H9V9Z"/></svg></button></aside>`;
  const state=async (selector,dom=html)=>{
    const {observations}=await capture(dom,{selector});
    const instances=observations.filter(row=>row.path!=='0').map(({path,shape,source})=>({path,shape,source,key:source.split('#')[1]}));
    return capture(dom,{selector,instances,observe:false});
  };
  const masters={Icon:await state('svg'),Button:await state('button',html.replace('#1266ee','#aa2211')),Panel:await state('aside')};
  const page=await state('');
  const custom=await state('', html.replace('#1266ee','#16aa46'));
  const [result,change]=await replay([{component:'page',state:'default',capture:page,masters},
    {component:'page',state:'custom',capture:custom,masters}],{jobs:1});
  assert.equal(result.error,undefined);
  assert.deepEqual(result.masterCounts, { Icon:{ linked:0, overrides:0 }, Button:{ linked:1, overrides:0 },
    Panel:{ linked:2, overrides:1 } });
  assert.deepEqual(result.savedCounts,{linked:3,overrides:0});
  assert.deepEqual(result.composition,result.savedCounts);
  assert.equal(change.error,undefined);
  assert.deepEqual(change.savedCounts,{linked:3,overrides:1});
  assert.deepEqual(change.composition,change.savedCounts);
  assert.equal(change.placement,true,change.problem);
  assert.equal(change.pass,true,JSON.stringify(change.regions).slice(0,400));
  assert.equal(result.placement,true,result.problem ?? JSON.stringify({...result,document:null,renders:null}).slice(0,600));
  assert.equal(result.pass,true,JSON.stringify(result.regions).slice(0,400));
});

test('a checked stylesheet rule survives a local restyle and anonymous utility classes provide no binding', async () => {
  const page = `<style>.order-button{display:block;color:blue}.flex{display:flex}</style>
    <button class="order-button">Save</button><button class="flex">Generic</button>`;
  const master = await capture(page, { selector: '.order-button' });
  const changed = page.replace('class="order-button"', 'class="order-button flex" style="color:red"').replace('Save', 'Now');
  const { observations } = await capture(changed);
  assert.match(master.observations[0].anchors[0], /^css:[a-f0-9]{64}$/);
  assert.deepEqual(observations[0].anchors, master.observations[0].anchors);
  assert.equal(observations[1].anchors, undefined);
  const [row] = observations;
  const binding = { path: row.path, source: 'src/Order.tsx#Button', shape: row.shape, key: 'save', anchor: row.anchors[0] };
  const place = html => capture(html, { observe: false, instances: [binding] });
  const { spec } = await place(changed);
  assert.equal(layers(spec).find(n => n.t === 'instance').of, 'save');
  await assert.rejects(place(changed.replaceAll('order-button', 'print-button')));
});

test('A saved card keeps the button shadow and only the three changed backgrounds override their masters', async()=>{
  const {replay}=await import('./replay.mjs');
  const css='<style>body{margin:0;background:white}aside{width:180px;padding:14px;background:#eee}button{display:block;padding:0;border:0;width:80px;height:32px;background:#1266ee}</style>';
  const card='<aside><button style="box-shadow:0 2px 4px #0003,inset 0 0 0 3px red"></button></aside>';
  const gradient='<button id="unchanged" style="background:linear-gradient(30deg,#ff0000,#00ff00)"></button>';
  const state=(body,script)=>capture(css+body,{observe:false,...script});
  const masters={
    Button:await state('<button></button>',{selector:'button'}),
    Gradient:await state(gradient,{selector:'button'}),
    Card:await state(card,{selector:'aside',instances:[{selector:'button',key:'Button'}]}),
  };
  const screen=await state(card+'<button id="ghost" style="background:transparent"></button>'+
    '<button id="half" style="background:rgba(0,0,255,.5)"></button>'+
    '<button id="flat" style="background:#888"></button>'+gradient,
    {instances:[{selector:'aside',key:'Card'},{selector:'aside button',key:'Button'},
      {selector:'#ghost',key:'Button'},{selector:'#half',key:'Button'},
      {selector:'#flat',key:'Gradient'},{selector:'#unchanged',key:'Gradient'}]});
  const copies=layers(screen.spec).filter(n=>n.t==='instance');
  assert.equal(copies[0].boxes[0].solid,'#1266ee');
  assert.deepEqual(copies.slice(1).map(n=>n.solid),[null,'rgba(0,0,255,0.5)','#888888',undefined]);
  const [result]=await replay([{component:'page',state:'styles',capture:screen,masters}],{jobs:1});
  assert.equal(result.error,undefined);
  assert.equal(result.placement,true,result.problem);
  assert.deepEqual(result.savedCounts,{linked:6,overrides:3});
  assert.deepEqual(result.composition,result.savedCounts);
  assert.equal(result.pass,true,JSON.stringify(result.regions).slice(0,400));
});

test('compound rules distinguish button variants and do not nominate utility selectors', async () => {
  const { observations: [a, b, c, d, e] } = await capture(`
    <style>.btn{display:block}.btn.primary{color:red}button.ghost.btn{color:blue}.px-4.rounded{color:green}</style>
    <button class="btn primary">A</button><button class="btn ghost">B</button><button class="btn">C</button>
    <button class="rounded px-4">D</button><button class="primary btn px-4">E</button>`);
  assert.equal(a.anchors.length, 2);
  assert.equal(b.anchors.length, 2);
  assert.deepEqual(a.anchors.filter(t => b.anchors.includes(t)), c.anchors);
  assert.equal(d.anchors, undefined);
  assert.deepEqual(a.anchors, e.anchors);
});

test('only the owner location identifies a React 19 component root', async () => {
  const { observations } = await capture(`
    <button>A</button><button>B</button><button>C</button><button>D</button><button>E</button>
    <script>
      for (const [i, el] of document.querySelectorAll('button').entries()) {
        const owner = {type:{name:'Button'}};
        const fiber = el.__reactFiber$test = owner.child = {
          return:owner, _debugOwner:owner, _debugStack:{stack:
            'Error: react-stack-top-frame\\n    at jsxDEV (https://studio.invalid/runtime.js:9:4)\\n    at Button (https://studio.invalid/src/' +
            (i===2 ? 'Two' : 'One') + '.tsx?t=' + i + ':3:10)\\n    at renderWithHooks (https://studio.invalid/runtime.js:1:2)'}
        };
        if (i === 3) fiber.sibling = {};
        if (i === 4) fiber.return = {};
      }
    </script>`);
  const [a,b,c,d,e] = observations;
  assert.match(a.anchors[0], /^component:[a-f0-9]{64}$/);
  assert.deepEqual(a.anchors, b.anchors);
  assert.ok(c.anchors.every(t => !a.anchors.includes(t)));
  assert.equal(d.anchors, undefined);
  assert.equal(e.anchors, undefined);
  assert.ok(!JSON.stringify(observations).includes('One'));
});

test('icon paths identify icons without forcing another button variant', async () => {
  const { observations: [a, first, b, second] } = await capture(`
    <button><svg width="16" height="16"><path d="M1 1H9V9Z"/></svg></button>
    <button><svg width="16" height="16"><path d="M3 1L4 3H0Z"/></svg></button>`);
  assert.equal(a.shape, b.shape);
  assert.notEqual(first.shape, second.shape);
});

test('a saved button can swap its nested icon without losing either component link', async () => {
  const { replay } = await import('./replay.mjs');
  const icon = (key, path) => `<svg width="24" height="24" data-lgtm-source="src/icons.ts#${key}"><path d="${path}"/></svg>`;
  const square = icon('Square', 'M1 1H23V23H1Z'), triangle = icon('Triangle', 'M12 1L23 23H1Z');
  const state = async (glyph, selector = '') => {
    const html = `<style>body{margin:0}button{display:block;padding:0;border:0;width:80px;height:32px;background:#1266ee}svg{display:block}</style>
      <button data-lgtm-source="src/Button.ts#Button">${glyph}</button>`;
    const { observations } = await capture(html, {selector});
    const instances = observations.filter(o => o.path !== '0').map(({path,shape,source}) => ({path,shape,source,key:source.split('#')[1]}));
    return capture(html, {selector,instances,observe:false});
  };
  const masters = { Square: await state(square, 'svg'), Triangle: await state(triangle, 'svg'), Button: await state(square, 'button') };
  const [result] = await replay([{component:'page',state:'changed',capture:await state(triangle),masters}], {jobs:1});
  assert.equal(result.error, undefined);
  assert.equal(result.placement, true, result.problem);
  assert.equal(result.savedCounts.linked, 2);
  assert.equal(result.pass, true, JSON.stringify(result.regions).slice(0, 400));
});

test('React 19 server-relative URLs are scoped to the approved application', async () => {
  const markup = '<!doctype html><button>Buy</button><script>const owner={type:{name:"Button"}};document.querySelector("button").__reactFiber$={_debugOwner:owner,return:owner,_debugStack:{stack:"Error\\n    at Button (https://studio.invalid/src/Button.tsx:5:9)"}}</script>';
  const anchors = async (component, scheme) => (await studio({capture:{route:'/',observe:true},checkout:{component}}, () => ({
    status:200, headers:{'content-type':'text/html'}, body:Buffer.from(markup.replace('https://studio.invalid/', scheme)).toString('base64'),
  }))).observations[0].anchors;
  for (const scheme of ['https://studio.invalid/','webpack-internal:///./']) {
    const web = await anchors('apps/web',scheme), admin = await anchors('apps/admin',scheme);
    assert.ok(web.length > 0 && admin.length > 0 && web.every(token => !admin.includes(token)), scheme);
  }
});

test('a clipped card retains its footer vector when the scroll region hides the whole icon', async () => {
  const markup = '<style>body{margin:0}div{height:20px;overflow:hidden}section{height:60px;padding-top:32px;box-sizing:border-box}</style>' +
    '<div><section data-lgtm-source="src/Card.tsx#Card"><svg width="16" height="16"><path d="M1 1H9V9Z"/></svg></section></div>';
  const master = await capture(markup.replace('20px','60px'), {selector:'section'});
  const {observations:[card,icon],spec} = await capture(markup);
  assert.equal(card.clipped,true);
  assert.equal(icon?.shape,master.observations[1].shape);
  assert.ok(icon.atomic && icon.clipped);
  assert.ok(layers(spec).every(n => n.occurrence !== icon.path));
  const linked = markup.replace('<svg ', '<svg data-lgtm-source="src/Icon.tsx#Icon" ');
  const { observations } = await capture(linked);
  const instances = observations.map(({source,path,shape}) => ({key:source.split('#')[1],source,path,shape}));
  const placed = await capture(linked, {observe:false,instances});
  assert.equal(layers(placed.spec).find(n => n.t==='instance').boxes[0].of,'Icon');
  await assert.rejects(capture(linked, {observe:false,instances:instances.slice(0,1)}));
});

const sha = value => createHash('sha256').update(value).digest('hex');
const component = family => 'component:' + sha('component:source:' + family);
const resource = (value, type = 'text/html') => ({
  status: 200, headers: {'content-type': type}, body: Buffer.from(value).toString('base64'),
});

test('Next webpack layers preserve route groups, server owners and separate application styles', async () => {
  const page = `<link rel="stylesheet" href="/styles.css">
    <button class="btn primary">Save</button><section>Card</section><button class="border-input bg-card bg-sidebar">Plain</button>
    <script>
      const owner = {type:{name:'Button'}}, server = {name:'Card'};
      document.querySelector('button').__reactFiber$test = {
        _debugOwner:owner, return:owner, _debugStack:{stack:
          '    at Button (webpack-internal:///(app-pages-browser)/./app/(shop)/[id]/button.jsx:9:87)'}
      };
      document.querySelector('section').__reactFiber$test = {
        _debugOwner:server, _debugInfo:[server], return:{type:'main'}, _debugStack:{stack:
          '    at Card (about://React/Server/webpack-internal:///(rsc)/./components/card.jsx?6:9:87)'}
      };
    </script>`;
  const css = '.btn{display:block}.btn.primary{color:red}.border-input{color:black}.bg-card{color:blue}.bg-sidebar{color:green}';
  const rows = async app => (await studio({capture:{route:'/',observe:true}, checkout:{component:app}},
    ({target}) => target === '/styles.css' ? resource(css, 'text/css') : resource(page))).observations;
  const [button, card, plain] = await rows('apps/web');
  const [admin] = await rows('apps/admin');
  assert.ok(button.anchors.includes(component('apps/web/app/(shop)/[id]/button.jsx#Button')));
  assert.deepEqual(card.anchors, [component('apps/web/components/card.jsx#Card')]);
  assert.equal(button.anchors.filter(a => a.startsWith('css:')).length, 2);
  assert.ok(admin.anchors.every(a => !button.anchors.includes(a)));
  assert.equal(plain.anchors, undefined);
});

test('Next Turbopack chunks resolve to the same checked client and server sources across routes', async () => {
  const prefix = '/checkout/';
  const checkout = {component:'.',length:prefix.length,digest:sha(prefix)};
  for (const route of ['first','second']) {
    const chunk = '/_next/static/chunks/_' + route + '._.js';
    const server = '.next/dev/server/chunks/ssr/[root]__' + route + '.js';
    const requests = [];
    const html = `<button>Save</button><section>Panel</section><script src="${chunk}"></script>`;
    const code = `
      const owner = {type:{name:'Button'}}, server = {name:'Card'};
      document.querySelector('button').__reactFiber$test = {
        _debugOwner:owner, return:owner, _debugStack:{stack:
          '    at Button (https://studio.invalid${chunk}?secret:15:214)'}
      };
      document.querySelector('section').__reactFiber$test = {
        _debugOwner:server, _debugInfo:[server], return:{type:'main'}, _debugStack:{stack:
          '    at Card (about://React/Server/file://${prefix}${server}?secret:15:214)'}
      };`;
    const {observations} = await studio({capture:{route:'/' + route, observe:true},checkout}, ({target}) => {
      if (target === '/' + route) return resource(html);
      if (target === chunk) return resource(code, 'application/javascript');
      requests.push(target);
      const file = target === chunk + '.map' ? 'button' : 'card';
      return resource(JSON.stringify({version:3, sources:[], sections:[{offset:{line:14,column:0},
        map:{version:3,sources:['file://' + prefix + 'components/' + file + '.jsx'], names:[], mappings:'AAAA'}}]}), 'application/json');
    });
    assert.deepEqual(requests.sort(), [chunk + '.map', '/__nextjs_source-map?filename=' + encodeURIComponent(server)].sort());
    assert.deepEqual(observations[0].anchors, [component('components/button.jsx#Button')]);
    assert.deepEqual(observations[1].anchors, [component('components/card.jsx#Card')]);
    assert.doesNotMatch(JSON.stringify(observations), /secret|checkout|\.next|\.jsx/);
  }
});

test('unloaded, external and unverified React chunk locations never cause source map requests', async () => {
  const requests = [];
  const html = `<button>A</button><button>B</button><button>C</button>
    <script>
      const urls = ['https://other.invalid/_next/static/chunks/x.js','https://studio.invalid/_next/static/chunks/unloaded.js',
        'about://React/Server/file:///outside/.next/dev/server/chunks/ssr/secret.js'];
      document.querySelectorAll('button').forEach((el,i) => {
        const owner = {type:{name:'Button'}};
        el.__reactFiber$test = {return:owner,_debugOwner:owner,_debugStack:{stack:'    at Button (' + urls[i] + ':1:2)'}};
      });
    </script>`;
  const {observations} = await studio({capture:{route:'/',observe:true},checkout:{component:'.',length:9,digest:sha('/managed/')}},
    ({target}) => {requests.push(target); return resource(html);});
  assert.deepEqual(requests, ['/']);
  assert.ok(observations.every(row => row.anchors?.length === 1 && row.anchors[0] === 'owner:' + sha('owner:name:Button')));
});

test('only the document’s Next request can receive an initial debug stream', async () => {
  const id = 'A12345678901234567890', packets = [];
  const html = `<button>Ready</button><script>
    self.__next_r="${id}";
    const other = new WebSocket('wss://studio.invalid/_next/webpack-hmr?id=B12345678901234567890');
    const channel = new WebSocket('wss://studio.invalid/_next/webpack-hmr?id=' + self.__next_r);
    channel.binaryType = 'arraybuffer';
    channel.onopen = () => channel.send('must stay in the browser');
    channel.onmessage = event => {
      if (new Uint8Array(event.data)[0] === 0) document.querySelector('button').id = 'hydrated';
    };
  </script>`;
  await studio({capture:{route:'/',observe:true,selector:'#hydrated'}}, message => {
    if (message.target === '/') return resource(html);
    packets.push(message);
    return {debugChunks:[Buffer.from([0,id.length,...Buffer.from(id)]).toString('base64')]};
  });
  assert.deepEqual(packets, [{nextDebug:id}]);
});

test('only-child React wrappers keep each creation site, including a provider and a forwarded ref', async () => {
  const { observations: [button, label, slot, inner] } = await capture(`
    <button>Save</button><label>Label</label><a href="/">Go</a><span class="x">Inner</span>
    <script>
      function edge(child, parent, owner, name) {
        parent.child = child;
        Object.assign(child, {return:parent, _debugOwner:owner, _debugStack:{stack:
          '    at exports.jsxDEV (https://studio.invalid/runtime.js:1:2)\\n    at ' + name + ' (https://studio.invalid/app/ui.jsx:4:8)'}});
      }
      const fiber = selector => document.querySelector(selector).__reactFiber$test = {};
      const ref = {type:{displayName:'RefButton',render:{name:'_c6'}}};
      edge(fiber('button'),ref,ref,'_c6');
      const wrapper = {type:{name:'Field'}}, primitive = {type:{name:'Label'}}, provider = {type:{}};
      edge(fiber('label'),primitive,primitive,'Label');
      edge(primitive,provider,wrapper,'Field');
      edge(provider,wrapper,wrapper,'Field');
      const link = fiber('a');
      link._debugInfo = [{name:'Button',env:'Server'},{name:'Slot',env:'Server'}];
      edge(fiber('span'),{type:'div'},wrapper,'Field');
    </script>`);
  assert.deepEqual(button.anchors, [component('app/ui.jsx#RefButton')]);
  assert.deepEqual(label.anchors, ['Field', 'Label'].map(n => component('app/ui.jsx#' + n)).sort());
  assert.deepEqual(slot.anchors, ['Button', 'Slot'].map(n => 'owner:' + sha('owner:name:' + n)).sort());
  assert.equal(inner.anchors, undefined);
});

test('deep React trees keep source evidence and the nearest distinct names within the runner limit', async () => {
  const { observations: [button, main] } = await capture(`
    <button class="order-button">Save</button><main>Content</main>
    <style>.order-button { color: red }</style>
    <script>
      for (const el of document.querySelectorAll('button,main')) {
        let child = el.__reactFiber$test = {};
        for (let i = 0; i < 24; i++) {
          const source = i === 23 && el.localName === 'button';
          const parent = {type: {name: source ? 'SaveButton' : 'Provider' + Math.max(0, i - 1)}};
          child.return = child._debugOwner = parent;
          if (source) child._debugSource = {fileName:'src/buttons.jsx', lineNumber:1};
          child = parent;
        }
      }
    </script>`);
  const names = n => Array.from({length:n}, (_, i) => 'owner:' + sha('owner:name:Provider' + i));
  const css = button.anchors.find(t => t.startsWith('css:'));
  assert.ok(css);
  assert.deepEqual(button.anchors, [component('src/buttons.jsx#SaveButton'), css, ...names(14)].sort());
  assert.deepEqual(main.anchors, names(16).sort());
});

test('provider names yield to source evidence across a large page', async () => {
  const { observations } = await capture(`
    <style>button { appearance: none; background: #123456; border: 0; width: 4px; height: 4px; padding: 0 }</style>
    ${'<button></button>'.repeat(900)}
    <script>
      for (const el of document.querySelectorAll('button')) {
        let child = el.__reactFiber$test = {};
        for (let i = 0; i < 18; i++) {
          const parent = {type: {name: i === 17 ? 'Button' : 'Layout' + i}};
          child.return = child._debugOwner = parent;
          if (i === 17) child._debugSource = {fileName:'src/button.jsx', lineNumber:1};
          child = parent;
        }
      }
    </script>`);
  assert.equal(observations.length, 900);
  const definition = component('src/button.jsx#Button');
  assert.ok(observations[0].anchors.length < 16);
  assert.ok(observations[0].anchors.includes(definition));
  for (const row of observations) assert.deepEqual(row.anchors, observations[0].anchors);
  assert.ok(Buffer.byteLength(JSON.stringify(observations)) <= 1024 * 1024);
});

test('replay refuses a mapped wrapper when the selected definition disappears', async () => {
  const html = `<button style="appearance:none">Open</button><script>
    const button = {type:{name:'Button'}}, trigger = {type:{name:'DialogTrigger'}};
    document.querySelector('button').__reactFiber$test = {
      return: button, _debugOwner: button, _debugSource: {fileName:'ui/button.jsx'}
    };
    Object.assign(button, {return:trigger, _debugOwner:trigger, _debugSource:{fileName:'ui/dialog.jsx'}});
  </script>`;
  const {observations:[{path,shape}]} = await capture(html);
  const replay = dom => capture(dom, {observe:false, instances:[{
    path, shape, key:'open', source:'ui/dialog.jsx#DialogTrigger@default', anchor:'mapping', selector:'button'
  }]});
  await replay(html);
  await assert.rejects(replay(html.replace('ui/dialog.jsx','ui/other.jsx')));
});
