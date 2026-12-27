import assert from 'node:assert/strict';
import { EventEmitter } from 'node:events';
import test from 'node:test';
import { installTray } from './tray.mjs';

function prevented(emitter, name) {
  const event = { defaultPrevented: false, preventDefault() { this.defaultPrevented = true; } };
  emitter.emit(name, event);
  return event.defaultPrevented;
}

function desktop(overrides = {}) {
  const app = new EventEmitter();
  const win = new EventEmitter();
  const calls = [], trays = [], prompts = [], errors = [];
  win.hide = () => calls.push('hide');
  // A helper registered before the tray must see cancellation synchronously.
  app.on('before-quit', event => {
    if (!event.defaultPrevented) calls.push('flush');
  });
  app.quit = () => {
    if (prevented(app, 'before-quit') || prevented(win, 'close')) return;
    app.emit('will-quit');
    calls.push('exit');
  };
  class Tray extends EventEmitter {
    constructor(icon) { super(); this.icon = icon; trays.push(this); }
    setToolTip(label) { this.tooltip = label; }
    setTitle(label) { this.title = label; }
    setContextMenu(menu) { this.menu = menu; }
    click(label) { return this.menu.find(item => item.label === label).click(); }
    destroy() { calls.push('destroy'); }
  }
  const dialog = {
    answer: async () => ({ response: 0 }),
    showMessageBox(options) { prompts.push(options); return this.answer(); },
    showErrorBox(title, detail) { errors.push({ title, detail }); },
  };
  const controller = installTray({
    app, Tray, dialog,
    Menu: { buildFromTemplate: items => items },
    nativeImage: {
      createFromBitmap(pixels, size) {
        return { pixels, size, setTemplateImage(value) { this.template = value; } };
      },
    },
    role: 'single', platform: 'win32',
    open: () => calls.push('open'),
    describeWork: async () => 'One agent is writing tests.',
    stop: async () => calls.push('stop'),
    ...overrides,
  });
  controller.track(win);
  return { app, win, trays, tray: trays[0], dialog, prompts, errors, calls, controller };
}

for (const platform of ['darwin', 'win32']) {
  test(`${platform} hides the window and reopens through one role-aware tray`, () => {
    const { app, win, trays, tray, calls, controller } = desktop({ platform });
    const { size, pixels, template } = tray.icon;
    assert.equal(pixels.length, size.width * size.height * 4);
    const alpha = pixels.filter((_, i) => i % 4 === 3);
    assert.ok(alpha.includes(255) && alpha.includes(0));
    assert.equal(Boolean(template), platform === 'darwin');
    assert.equal(tray.tooltip, 'lgtm-studio');
    controller.setRole('both');
    assert.equal(tray.tooltip, 'lgtm-studio · Server + Runner');
    if (platform === 'darwin') assert.equal(tray.title, tray.tooltip);
    assert.deepEqual(tray.menu[0], { label: tray.tooltip, enabled: false });
    assert.ok(prevented(win, 'close'));
    assert.ok(app.emit('window-all-closed'));
    tray.click('Open Studio');
    app.emit('second-instance');
    app.emit('activate');
    assert.deepEqual(calls, ['hide', 'open', 'open', 'open']);
    if (platform === 'win32') {
      tray.emit('click');
      assert.equal(calls.length, 5);
    }
    assert.equal(trays.length, 1);
  });
}

test('Cancel preserves the runner and allows another attempt through the application menu', async () => {
  const { app, tray, prompts, calls, dialog } = desktop({ role: 'client' });
  assert.equal(tray.tooltip, 'lgtm-studio · Runner');
  await tray.click('Quit');
  const prompt = prompts[0];
  assert.match(prompt.detail, /One agent is writing tests/);
  assert.match(prompt.detail, /remote server and other runners keep running/);
  assert.match(prompt.detail, /Unsaved edits/);
  assert.equal(prompt.buttons[prompt.defaultId], 'Cancel');
  assert.equal(prompt.cancelId, prompt.defaultId);
  assert.deepEqual(calls, []);
  dialog.answer = async () => ({ response: 2 });
  app.quit();
  await new Promise(setImmediate);
  assert.equal(prompts.length, 2);
  assert.deepEqual(calls, ['stop', 'flush', 'destroy', 'exit']);
});

test('concurrent quit requests share one prompt and wait for one local shutdown', async () => {
  const work = Promise.withResolvers(), answer = Promise.withResolvers(), stopped = Promise.withResolvers();
  const { controller, app, win, tray, prompts, calls, dialog } = desktop({
    role: 'server',
    describeWork: () => work.promise,
    stop: () => { calls.push('stop'); return stopped.promise; },
  });
  dialog.answer = () => answer.promise;
  const pending = controller.quit();
  app.quit();
  assert.equal(prompts.length, 0);
  work.resolve('Two runners are connected.');
  await new Promise(setImmediate);
  app.quit();
  assert.equal(prompts.length, 1);
  assert.equal(prompts[0].title, 'lgtm-studio · Server');
  assert.match(prompts[0].detail, /Two runners are connected/);
  answer.resolve({ response: 2 });
  await new Promise(setImmediate);
  app.quit();
  tray.click('Quit');
  app.emit('activate');
  app.emit('second-instance');
  assert.ok(prevented(win, 'close'));
  assert.deepEqual(calls, ['stop', 'hide']);
  stopped.resolve();
  await pending;
  assert.deepEqual(calls, ['stop', 'hide', 'flush', 'destroy', 'exit']);
  assert.equal(prompts.length, 1);
});

test('a stalled work query still offers a safe choice after five seconds', async t => {
  t.mock.timers.enable({ apis: ['setTimeout'] });
  const { controller, prompts, calls } = desktop({ describeWork: () => new Promise(() => {}) });
  const pending = controller.quit();
  t.mock.timers.tick(5000);
  await pending;
  assert.match(prompts[0].detail, /could not check/);
  assert.match(prompts[0].detail, /other machines .*lose their connection/);
  assert.deepEqual(calls, []);
});

test('a failed lookup warns that only the runner stops for Compose and client profiles', async () => {
  for (const profile of ['compose', 'client']) {
    const { controller, prompts } = desktop({
      profile, role: profile === 'compose' ? 'single' : 'client',
      describeWork: async () => { throw new Error(); },
    });
    await controller.quit();
    const server = profile === 'compose' ? 'Compose' : 'remote';
    assert.ok(prompts[0].detail.includes(`${server} server and other runners keep running`));
  }
});

test('failed work and shutdown checks warn without exposing raw errors', async () => {
  const fail = async () => { throw new Error('private-fixture-value'); };
  const { tray, dialog, prompts, errors, calls } = desktop({ describeWork: fail, stop: fail });
  dialog.answer = fail;
  await tray.click('Quit');
  assert.deepEqual(calls, []);
  assert.match(errors[0].detail, /still running/);
  dialog.answer = async () => ({ response: 2 });
  await tray.click('Quit');
  assert.match(prompts[1].detail, /may be interrupted/);
  assert.match(errors[1].detail, /local services/);
  assert.doesNotMatch(JSON.stringify({ prompts, errors }), /private-fixture-value/);
  assert.deepEqual(calls, ['flush', 'destroy', 'exit']);
});

test('a website-only viewer has no managed roles and quits without a prompt', () => {
  const { app, win, trays, calls, prompts } = desktop({ role: 'viewer' });
  assert.equal(trays.length, 0);
  assert.equal(prevented(win, 'close'), false);
  app.emit('second-instance');
  app.quit();
  assert.deepEqual(calls, ['open', 'flush', 'exit']);
  assert.equal(prompts.length, 0);
});

test('only a deliberate local menu action signs the window back in, including on desktops without a tray', async () => {
  let count = 0, views = 0;
  const menu = { append(item) { this.studio = item; } };
  const { tray, app, dialog, controller } = desktop({
    profile: 'local', signIn: () => { count++; }, showLogs: () => { views++; },
    MenuItem: class { constructor(options) { Object.assign(this, options); } },
    Menu: { getApplicationMenu: () => menu, setApplicationMenu: value => assert.equal(value, menu), buildFromTemplate: items => items },
  });
  app.emit('activate');
  tray.click('Open Studio');
  assert.equal(count, 0);
  tray.click('Sign in to local Studio');
  menu.studio.submenu[0].click();
  assert.equal(count, 2);
  tray.click('Show Personal logs');
  menu.studio.submenu.find(item => item.label === 'Show Personal logs').click();
  assert.equal(views, 2);
  assert.ok(!desktop({ profile: 'client' }).tray.menu.some(item => item.label === 'Show Personal logs'));
  dialog.answer = async () => ({ response: 2 });
  await controller.quit();
  tray.click('Sign in to local Studio');
  assert.equal(count, 2);
  assert.ok(!desktop({ profile: 'client' }).tray.menu.some(item => item.label === 'Sign in to local Studio'));
});

test('the tray stops a running installation and starts a stopped one', () => {
  const asked = [];
  const entry = (name, running) => ({ name, running, ...Object.fromEntries(['open', 'start', 'stop'].map(action => [action, () => asked.push(action + ' ' + name)])) });
  const { tray } = desktop({ installations: () => [entry('Personal', true), entry('one.example.org', false)] });
  const items = tray.menu.filter(item => item.submenu);
  assert.deepEqual(items.map(item => [item.label, item.submenu.map(action => action.label)]),
    [['Personal · Running', ['Open', 'Stop…']], ['one.example.org · Stopped', ['Open', 'Start']]]);
  for (const item of items) item.submenu[1].click();
  assert.deepEqual(asked, ['stop Personal', 'start one.example.org']);
});
