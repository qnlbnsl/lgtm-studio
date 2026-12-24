import assert from 'node:assert/strict';
import { test } from 'node:test';
import { collectorAddress, debugPanel, logBuffer, serviceEvent } from './debug-panel.mjs';

test('private collector addresses require a literal IP and valid port', () => {
  for (const address of ['127.0.0.1:444', '[::1]:80', '10.2.3.4:65535', '[fd00::1]:9443', '172.16.0.1:7']) {
    assert.equal(collectorAddress(address), address);
  }
  for (const address of [null, 'localhost:80', 'example.com:443', '8.8.8.8:443', '10.0.0.5:0', '127.0.0.1:99999',
    '192.168.1.1', '10.0.0.5:80/path', '169.254.1.1:443', '[::ffff:808:808]:123', '172.32.0.1:1']) {
    assert.equal(collectorAddress(address), undefined);
  }
});
test('viewer limits rows and bytes, skips unchanged reads and clears', () => {
  const logs = logBuffer();
  logs.append(Array.from({ length: 1005 }, (_, i) => ({ message: String(i) })));
  const first = logs.read();
  assert.equal(first.rows[0].message, '5');
  assert.equal(logs.read(first.revision).rows, undefined);
  logs.append(Array(101).fill({ message: 'λ'.repeat(6000) }));
  assert.ok(logs.read().rows.length <= 87);
  logs.clear();
  assert.deepEqual(logs.read().rows, []);
  assert.equal(logs.read().removed, 0);
});
test('local service events exclude arbitrary data and free text', () => {
  assert.deepEqual(serviceEvent(JSON.stringify({ msg: 'clone_failed', level: 'WARN', status: 401, credential: 'secret', count: 'private' })),
    { level: 'warn', message: 'clone_failed status=401' });
  const login = serviceEvent(JSON.stringify({ msg: 'sign_in_attempt_ended', harness: 'fixture', outcome: 'refused',
    sign_in_id: 'private', refusal_rule: 'profile', message: 'secret' }));
  assert.equal(login.message, 'sign_in_attempt_ended harness=fixture outcome=refused refusal_rule=profile');
  assert.equal(serviceEvent('password'), undefined);
  assert.equal(serviceEvent('{"msg":"here is a password"}'), undefined);
});
test('only Studio main frame can request capture and only native confirmation can start it', async () => {
  let handle, allow = false, current, sends = 0;
  const host = { mainFrame: { url: 'studio' }, isDestroyed: () => false, ipc: { handle(_name, handler) { handle = handler; } } };
  const panel = debugPanel({
    app: { whenReady: () => Promise.resolve() },
    session: { defaultSession: { webRequest: { onCompleted() {}, onErrorOccurred() {} } } },
    ownAddress: url => url === 'studio',
    dialog: { showMessageBox: async () => ({ response: allow ? 1 : 0 }), showOpenDialog: async () => ({ filePaths: ['private.json'] }) },
    install({ config }) {
      current = config;
      return { sessionID: config && 'id', destination: config?.destination, status: () => ({}), dispose() {}, record() { sends++; } };
    },
  });
  panel.attach({ webContents: host });
  const send = (action, value) => handle({ senderFrame: host.mainFrame }, action, value);
  assert.equal(await handle({ senderFrame: { url: 'studio' } }, 'enable'), undefined);
  host.mainFrame.url = 'other';
  assert.equal(await send('enable'), undefined);
  host.mainFrame.url = 'studio';
  assert.equal((await send('show')).showing, false);
  assert.equal((await send('enable')).enabled, false);
  allow = true;
  assert.equal((await send('enable')).enabled, true);
  assert.equal((await send('connect', 'public:22')).failure, 'address');
  allow = false;
  assert.equal((await send('connect', '127.0.0.1:5555')).remote, false);
  allow = true;
  const result = await send('connect', '127.0.0.1:5555');
  assert.equal(result.remote, true);
  assert.equal(JSON.stringify(result).includes('private.json'), false);
  assert.equal(current.pairingFile, 'private.json');
  assert.equal((await send('disconnect')).remote, false);
  assert.equal((await send('disable')).enabled, false);
  panel.service('server', '{"msg":"ignored"}');
  assert.equal(sends, 3);
});
