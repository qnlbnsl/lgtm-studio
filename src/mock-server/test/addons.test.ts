import assert from 'node:assert/strict';
import test, { type TestContext } from 'node:test';
import { Code, ConnectError, createClient, createRouterTransport } from '@connectrpc/connect';
import { AddonService, HomeService } from '@lgtm/api/addons';
import { SessionService } from '@lgtm/api/session';
import { createEngine, type EngineOptions } from '../src/engine.ts';

function sample(t: TestContext, options: EngineOptions = {}) {
  const transport = createRouterTransport(createEngine({ inPage: true, signedIn: true, ...options }).routes);
  const addons = createClient(AddonService, transport);
  const home = createClient(HomeService, transport);
  const session = createClient(SessionService, transport);

  async function watch<T>(open: (signal: AbortSignal) => AsyncIterable<T>) {
    const controller = new AbortController();
    const frames = open(controller.signal)[Symbol.asyncIterator]();
    t.after(() => controller.abort());
    return {
      async next() {
        const frame = await frames.next();
        assert.equal(frame.done, false, 'a sample watch stays open');
        return frame.value as T;
      },
      close() { controller.abort(); },
    };
  }

  async function catalog() {
    const feed = await watch((signal) => addons.watchAddons({}, { signal }));
    const { change } = await feed.next();
    feed.close();
    assert.equal(change.case, 'all');
    return change.value;
  }

  async function centers() {
    const feed = await watch((signal) => home.watchCommandCenters({}, { signal }));
    const { change } = await feed.next();
    feed.close();
    assert.equal(change.case, 'all');
    return change.value;
  }

  return { addons, home, session, watch, catalog, centers };
}
const fails = (code: Code) => (error: unknown) => error instanceof ConnectError && error.code === code;

test('both watches supply the region data for first run, Add-ons and Home', async (t) => {
  const api = sample(t);
  const discovered = await api.session.getServer({});
  assert.ok(discovered.services.includes(AddonService.typeName));
  assert.ok(discovered.services.includes(HomeService.typeName));
  const catalog = await api.catalog();
  assert.equal(catalog.addons.length, 15);
  assert.equal(catalog.index?.state, 'current');
  assert.ok(catalog.index.generated && catalog.index.readAt);
  assert.ok(catalog.recommended.includes('grok-bot'));
  assert.ok(catalog.recommended.every((id) => catalog.addons.some((addon) => addon.id === id)));
  for (const addon of catalog.addons) {
    const manifest = addon.manifest!;
    assert.ok(manifest.name && manifest.line && manifest.by && manifest.version && manifest.kind);
    assert.ok(manifest.provides);
    assert.ok(Array.isArray(manifest.may) && Array.isArray(manifest.needs) && Array.isArray(manifest.network));
    assert.equal(typeof addon.listed, 'boolean');
    assert.equal(addon.shipped, manifest.by === 'LGTM Studio');
    if (addon.installed) {
      const installation = addon.installed;
      if (addon.shipped) assert.equal(installation.origin, 'shipped');
      assert.ok(installation.version && installation.sourceLabel && installation.desired && installation.effective);
      assert.ok(installation.key && installation.runsOn?.where);
      assert.equal(typeof installation.madeByMe, 'boolean');
      assert.ok(Array.isArray(installation.missingNeeds));
    }
  }
  const local = catalog.addons.find((addon) => addon.id === 'my-queue');
  assert.equal(local?.installed?.madeByMe, true);
  const voice = catalog.addons.find((addon) => addon.id === 'studio-chatgpt-voice');
  assert.ok(voice?.shipped && voice.listed);
  assert.equal(voice.installed, undefined);
  assert.equal(voice.manifest?.key?.label, 'OpenAI API key');
  assert.match(voice.manifest?.key?.get ?? '', /^https:/);
  assert.equal(voice.manifest?.key?.pattern, '^sk-');
  const grok = catalog.addons.find((addon) => addon.id === 'grok-bot');
  assert.equal(grok?.manifest?.kind, 'control');
  assert.ok(grok.manifest.key?.inject?.host && grok.manifest.run?.where === 'machine' && grok.published);

  const snapshot = await api.centers();
  assert.deepEqual(snapshot.centers.map(({ name }) => name), ['Default', 'Release watch']);
  const [home, release] = snapshot.centers;
  assert.equal(home?.origin, 'studio');
  assert.equal(release?.by, 'tomas-lind');
  assert.deepEqual(release.scope?.repositoryIds, ['lgtm', 'billing-api']);
  assert.deepEqual(release.scope?.kinds, ['merge', 'failed']);
  assert.ok(snapshot.centers.every((center) => center.shown && center.seeded));
  assert.equal(snapshot.widgets.length, 12);
  const widgets = new Map(snapshot.widgets.map((widget) => [widget.key, widget]));
  assert.ok([...home!.placements, ...release.placements].every(({ widget, size }) =>
    widgets.get(widget)?.available && widgets.get(widget)?.sizes.includes(size)));
  assert.ok(snapshot.widgets.every((widget) => widget.name && widget.from && widget.sizes.includes(widget.size)));
  const attention = widgets.get('studio/needs-attention');
  assert.deepEqual(attention?.sizes, ['M', 'L']);
  assert.equal(attention.sample?.requests.length, 7);
  assert.ok(attention.sample.requests.every((request) => request.title && request.kind &&
    request.repository && request.project && request.agent && request.asked && request.age));
  assert.equal(widgets.get('release-watch/pull-requests')?.sampleOnly, true);
  assert.equal(widgets.get('spend-by-repository/spend')?.sample?.bars.length, 3);
  assert.equal(widgets.get('ci-runs/runs')?.view?.from, 'runs');
  assert.equal(widgets.get('ci-runs/runs')?.sample?.rows.length, 2);
});

test('first run adds Grok with the Studio MCP server and handles keys, needs and removal', async (t) => {
  const api = sample(t, { freshAddons: true });
  const feed = await api.watch((signal) => api.addons.watchAddons({}, { signal }));
  const opening = (await feed.next()).change;
  assert.equal(opening.case, 'all');
  assert.deepEqual(opening.value.addons.filter((a) => a.installed).map((a) => [a.id, a.installed?.effective]), [['studio-mcp', 'off']]);

  const id = 'grok-bot';
  const { staged } = await api.addons.addAddon({ id });
  assert.deepEqual(staged?.activations.map((a) => [a.id, a.name]),
    [[id, 'Grok bot'], ['studio-mcp', 'Studio MCP server']]);
  assert.ok(staged.keysNeeded.includes(id) && staged.newNetwork.length && staged.newProcesses.length);
  assert.equal((await api.catalog()).addons.find((a) => a.id === id)?.installed, undefined);
  await assert.rejects(api.addons.addAddon({ id, approve: 'old' }), fails(Code.FailedPrecondition));
  await api.addons.addAddon({ id, approve: staged.digest });
  const deltas = [(await feed.next()).change, (await feed.next()).change];
  assert.ok(deltas.some((change) => change.case === 'saved' && change.value.id === 'studio-mcp' && change.value.installed?.effective === 'on'));
  assert.ok(deltas.some((change) => change.case === 'saved' && change.value.id === id && change.value.installed?.effective === 'needs_key'));
  feed.close();

  const get = async (addonId = id) => (await api.catalog()).addons.find((addon) => addon.id === addonId);
  const value = 'sample-value-for-test-9620';
  await api.addons.saveAddonKey({ id, value });
  const running = await get();
  assert.equal(running?.installed?.effective, 'on');
  assert.equal(running?.installed?.key?.hint, '9620');
  assert.equal(running?.installed?.runsOn?.machineName, 'Buildbox');
  assert.ok(running?.installed?.status);
  assert.ok(!JSON.stringify(running).includes(value));
  await api.addons.setAddonOn({ id: 'studio-mcp', on: false });
  const waiting = (await get())?.installed;
  assert.equal(waiting?.effective, 'needs');
  assert.equal(waiting?.missingNeeds[0]?.name, 'Studio MCP server');
  await api.addons.setAddonOn({ id: 'studio-mcp', on: true });
  assert.equal((await get())?.installed?.effective, 'on');
  const move = { id, on: true, machineId: 'offline' };
  const needsApproval = await api.addons.setAddonOn(move);
  assert.ok(needsApproval.staged?.digest);
  await api.addons.setAddonOn({ ...move, approve: needsApproval.staged.digest });
  const stopped = (await get())?.installed;
  assert.equal(stopped?.effective, 'errored');
  assert.equal(stopped?.problem, 'This sample machine is unavailable.');
  await api.addons.removeAddonKey({ id });
  assert.equal((await get())?.installed?.key?.has, false);
  assert.equal((await get())?.installed?.effective, 'needs_key');
  await api.addons.removeAddon({ id });
  assert.equal((await get())?.installed, undefined);
  await assert.rejects(api.addons.removeAddon({ id: 'studio-mcp' }), fails(Code.FailedPrecondition));

  const other = sample(t, { freshAddons: true });
  assert.equal((await other.catalog()).addons.find((addon) => addon.id === 'studio-mcp')?.installed?.effective, 'off');
});

test('both catalogs offer built-in voice until it is added and offer it again after removal', async (t) => {
  for (const freshAddons of [true, false]) {
    const api = sample(t, { freshAddons });
    const id = 'studio-chatgpt-voice';
    const opening = await api.catalog();
    assert.deepEqual(opening.addons.filter((addon) => addon.installed).map(({ id, installed }) => [id, installed?.effective]), freshAddons
      ? [['studio-mcp', 'off']]
      : [['studio-mcp', 'off'], ['release-watch', 'on'], ['spend-by-repository', 'on'], ['my-queue', 'on']]);
    const getVoice = async () => (await api.catalog()).addons.find((addon) => addon.id === id);
    const voice = await getVoice();
    assert.ok(voice?.shipped && voice.listed);
    assert.equal(voice.installed, undefined);
    const { staged } = await api.addons.addAddon({ id });
    assert.ok(staged?.digest);
    await api.addons.addAddon({ id, approve: staged.digest });
    assert.equal((await getVoice())?.installed?.effective, 'needs_key');
    await api.addons.removeAddon({ id });
    const available = await getVoice();
    assert.ok(available?.shipped && available.listed);
    assert.equal(available.installed, undefined);
    await assert.rejects(api.addons.removeAddon({ id: 'studio-mcp' }), fails(Code.FailedPrecondition));
  }
});

test('saves placement, order, size and scope and preserves a disabled dashboard layout', async (t) => {
  const api = sample(t);
  const id = 'release-watch';
  const feed = await api.watch((signal) => api.home.watchCommandCenters({}, { signal }));
  await feed.next();
  const { key } = await api.home.createCommandCenter({ name: 'Review room' });
  const created = (await feed.next()).change;
  assert.equal(created.case, 'saved');
  assert.equal(created.value.key, key);
  await api.home.saveCommandCenter({
    center: { key, placements: [{ widget: 'studio/needs-attention', size: 'L' },
      { widget: 'studio/working-now', size: 'M' }] },
  });
  const placed = (await feed.next()).change;
  assert.equal(placed.case, 'saved');
  assert.equal(placed.value.placements.length, 2);
  await api.home.saveCommandCenter({
    center: { key, placements: [placed.value.placements[1]!, { widget: 'studio/needs-attention', size: 'M' }],
      scope: { repositoryIds: ['lgtm'], kinds: ['approval'] } },
  });
  const arranged = (await feed.next()).change;
  assert.equal(arranged.case, 'saved');
  assert.deepEqual(arranged.value.placements.map(({ widget, size }) => [widget, size]),
    [['studio/working-now', 'M'], ['studio/needs-attention', 'M']]);
  assert.deepEqual(arranged.value.scope?.repositoryIds, ['lgtm']);
  assert.deepEqual(arranged.value.scope?.kinds, ['approval']);
  await assert.rejects(api.home.saveCommandCenter({
    center: { key, placements: [{ widget: 'studio/needs-attention', size: 'S' }] },
  }), fails(Code.InvalidArgument));
  await api.home.saveCommandCenter({ center: { key, scope: arranged.value.scope, placements: arranged.value.placements.slice(1) } });
  const trimmed = (await feed.next()).change;
  assert.equal(trimmed.case, 'saved');
  assert.equal(trimmed.value.placements.length, 1);

  const release = (await api.centers()).centers.find((center) => center.key === id + '/release')!;
  await api.addons.setAddonOn({ id, on: false });
  const hidden = (await feed.next()).change;
  assert.equal(hidden.case, 'saved');
  assert.equal(hidden.value.shown, false);
  assert.deepEqual(hidden.value.placements, release.placements);
  const registry = (await feed.next()).change;
  assert.equal(registry.case, 'all');
  assert.ok(registry.value.widgets.filter((widget) => widget.addonId === id).every((widget) => !widget.available));

  await api.addons.setAddonOn({ id, on: true });
  const reenabled = (await feed.next()).change;
  assert.equal(reenabled.case, 'saved');
  assert.equal(reenabled.value.shown, true);
  assert.deepEqual(reenabled.value.placements, release.placements);
  await feed.next(); // Registry replacement.
  await api.addons.removeAddon({ id });
  assert.deepEqual((await feed.next()).change, { case: 'removedId', value: release.key });
  await feed.next(); // Registry replacement.
  await api.home.deleteCommandCenter({ key });
  assert.deepEqual((await feed.next()).change, { case: 'removedId', value: key });
  feed.close();
});

test('sample source, template, refresh, caller and update calls finish with session state', async (t) => {
  const api = sample(t);
  const before = (await api.catalog()).index!.readAt;
  await api.addons.addAddon({ id: 'ci-runs' });
  await api.addons.checkForAddonUpdates({});
  const checked = await api.catalog();
  assert.notDeepEqual(checked.index?.readAt, before);
  assert.equal(checked.addons.find((addon) => addon.id === 'ci-runs')?.offer?.version, '2.1.0');
  await api.addons.updateAddon({ id: 'ci-runs' });
  assert.equal((await api.catalog()).addons.find((addon) => addon.id === 'ci-runs')?.installed?.version, '2.1.0');

  const { id, staged } = await api.addons.addAddonFromSource({ gitLink: 'https://example.com/sample-widget.git' });
  assert.ok(staged?.digest);
  await api.addons.addAddon({ id, approve: staged.digest });
  const imported = (await api.catalog()).addons.find((addon) => addon.id === id);
  assert.equal(imported?.installed?.origin, 'git');
  assert.equal(imported?.installed?.effective, 'on');
  const template = await api.addons.createFromTemplate({ name: 'Morning', kind: 'dashboard', machineId: 'studio', folder: 'addons' });
  assert.deepEqual((await api.addons.refreshFolderAddon({ id: template.id })).errors, []);
  await api.addons.setAddonOn({ id: template.id, on: true });
  assert.ok((await api.centers()).centers.some((center) => center.key === template.id + '/home'));
  const mcp = { id: 'studio-mcp', on: true };
  const { staged: mcpPlan } = await api.addons.setAddonOn(mcp);
  assert.ok(mcpPlan);
  await api.addons.setAddonOn({ ...mcp, approve: mcpPlan.digest });
  const { caller, token } = await api.addons.createMcpCaller({ name: 'Sample caller', permissions: ['requests.read'] });
  assert.ok(token && caller);
  const listed = await api.addons.listMcpCallers({});
  assert.deepEqual(listed.callers, [caller]);
  assert.ok(!JSON.stringify(listed, (_key, value: unknown) => typeof value === 'bigint' ? value.toString() : value).includes(token));
  await api.addons.revokeMcpCaller({ id: caller.id });
  assert.deepEqual((await api.addons.listMcpCallers({})).callers, []);
});

test('both services require a session', async (t) => {
  const api = sample(t, { signedIn: false });
  await assert.rejects(api.catalog(), fails(Code.Unauthenticated));
  await assert.rejects(api.centers(), fails(Code.Unauthenticated));
  await assert.rejects(api.addons.addAddon({ id: 'ci-runs' }), fails(Code.Unauthenticated));
  await assert.rejects(api.home.createCommandCenter({ name: 'Refused' }), fails(Code.Unauthenticated));
});
