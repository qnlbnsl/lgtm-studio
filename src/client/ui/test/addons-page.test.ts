import { afterAll, afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { create } from '@bufbuild/protobuf';
import { Code, ConnectError } from '@connectrpc/connect';
import { AddAddonResponseSchema, AddonCatalogSchema, AddonSchema, RemoveAddonKeyResponseSchema, SaveAddonKeyResponseSchema, StagedSchema } from '@lgtm/api/addons';
import { h, render } from 'preact';
import { AddonsPage, addonFilters, activationDependencies, catalogCounts } from '../src/screens/addons-page';
import { ApprovalPlan, addonAuthor, addonByline, addonStateWord, kindIconName, kindLabel, permissionLines } from '../src/screens/addons-shared';
import { addAddon, addonsOffered, removeAddonKey, saveAddonKey, watchAddons, type Addon } from '../src/server/addons';
import type { State } from '../src/types';

vi.mock('../src/server/addons', async (importOriginal) => ({
  ...await importOriginal<typeof import('../src/server/addons')>(),
  addAddon: vi.fn(),
  addonsOffered: vi.fn(),
  removeAddonKey: vi.fn(),
  saveAddonKey: vi.fn(),
  watchAddons: vi.fn(),
}));

// Preact schedules its effects with a 35 ms timer that calls cancelAnimationFrame. Let the last one
// run before the page environment is torn down, or the run reports an unhandled error.
afterAll(() => new Promise((done) => setTimeout(done, 60)));

const fixtures = [
  create(AddonSchema, { id: 'studio', listed: true, manifest: { name: 'Studio server', kind: 'control', by: 'Studio' }, installed: { effective: 'off' } }),
  create(AddonSchema, { id: 'voice', listed: true, manifest: { name: 'Live voice', kind: 'voice' }, installed: { effective: 'needs_key' } }),
  create(AddonSchema, { id: 'bot', listed: true, manifest: { name: 'Grok bot', line: 'Talk to Studio', kind: 'control', needs: [{ id: 'studio' }] }, installed: { effective: 'needs', missingNeeds: [{ id: 'studio', name: 'Studio server' }] } }),
  create(AddonSchema, { id: 'release', listed: true, manifest: { name: 'Release watch', kind: 'dashboard', by: 'Ada' }, installed: { effective: 'on', madeByMe: true } }),
  create(AddonSchema, { id: 'night', listed: true, manifest: { name: 'Night shift', kind: 'dashboard', by: 'Ada' } }),
  create(AddonSchema, { id: 'hidden', manifest: { name: 'Unlisted', kind: 'dashboard' } }),
];

describe('Add-ons page', () => {
  it('counts each filter using search and the other facet, even when the selected group is empty', () => {
    const result = addonFilters(fixtures, ' aDA ', 'setup', 'dashboard');
    expect(result.stateCounts).toEqual({ all: 2, on: 1, setup: 0, mine: 1 });
    expect(result.kindCounts).toEqual({ all: 0, control: 0, voice: 0, widget: 0, dashboard: 0 });
    expect(result.added).toEqual([]);
    expect(result.available).toEqual([]);
    const setup = addonFilters(fixtures, '', 'setup', 'all');
    expect(setup.added.map(({ id }) => id)).toEqual(['voice', 'bot']);
    expect(setup.kindCounts).toMatchObject({ all: 2, voice: 1, control: 1 });
    expect(addonFilters(fixtures, 'talk to studio', 'all', 'all').added.map(({ id }) => id)).toEqual(['bot']);
    expect(addonFilters(fixtures, 'dashboard', 'all', 'all').available.map(({ id }) => id)).toEqual(['night']);
  });

  it('counts only missing keys in the summary and gives each effective state its own words', () => {
    expect(catalogCounts(fixtures)).toEqual({ on: 1, keys: 1, available: 1 });
    expect(fixtures.slice(0, 5).map(addonStateWord)).toEqual(['Off', 'Needs a key', 'Needs Studio server', 'On', 'Available']);
    for (const [effective, word] of [['blocked', 'Blocked'], ['errored', 'Errored'], ['needs', 'Needs setup'], ['starting', 'Starting']] as const) {
      expect(addonStateWord(create(AddonSchema, { installed: { effective } }))).toBe(word);
    }
  });

  it('shows and searches the catalog attribution of a built-in add-on', () => {
    const builtin = create(AddonSchema, { id: 'voice', shipped: true, listed: true, manifest: { by: 'LGTM Studio' } });
    expect(addonAuthor(builtin)).toBe('Built in');
    expect(addonByline(builtin.shipped, builtin.manifest?.by)).toBe('Built in');
    expect(addonByline(false, 'Ada')).toBe('by Ada');
    expect(addonFilters([...fixtures, builtin], ' BUILT in ', 'all', 'all').available).toEqual([builtin]);
  });

  it('finds each unmet dependency once, including transitive dependencies and unknown IDs', () => {
    const root = create(AddonSchema, { id: 'root', manifest: { needs: [{ id: 'bot' }, { id: 'studio' }, { id: 'missing' }, { id: 'release' }, { id: 'root' }] } });
    expect(activationDependencies(root, new Map(fixtures.map((addon) => [addon.id, addon])))).toEqual([
      { id: 'bot', name: 'Grok bot' }, { id: 'studio', name: 'Studio server' }, { id: 'missing', name: 'missing' },
    ]);
  });

  it('generates a single ordered line for reads and keeps unknown permissions visible', () => {
    expect(permissionLines(['requests.read', 'projects.read', 'agents.control', 'projects.read', 'custom.power'])).toEqual([
      'Read projects and requests', 'Stop and resume agents', 'Permission: custom.power',
    ]);
  });

  it('uses the same four kind labels and icons for every Add-ons screen', () => {
    const kinds = ['control', 'voice', 'widget', 'dashboard'];
    expect(kinds.map(kindLabel)).toEqual(['Control', 'Voice', 'Widget', 'Dashboard']);
    expect(kinds.map(kindIconName)).toEqual(['plug', 'mic', 'chart-column', 'layout-grid']);
    expect(kindLabel('future')).toBe('future');
    expect(kindIconName('future')).toBe('plug');
  });

  it('renders all staged processes and names each destination and its available key information', () => {
    const root = document.createElement('div');
    const network = [
      { host: 'key.example.test', to: 'Vendor', sends: 'requests' },
      { host: 'public.example.test', to: 'Public API', sends: 'tasks' },
      { host: 'new.example.test', to: 'New host', sends: 'runs' },
    ];
    const bot = create(AddonSchema, {
      id: 'bot', manifest: { name: 'Grok bot', version: '1', network: network.slice(0, 2),
        key: { label: 'Vendor key', inject: { host: 'key.example.test' } } },
    });
    const plan = create(StagedSchema, {
      version: '1', activations: [{ id: 'bot', name: 'Grok bot' }, { id: 'studio', name: 'Studio server' }],
      newPermissions: ['projects.read', 'agents.control'], newNetwork: network,
      newProcesses: [{ id: 'bot', machineName: 'Buildbox' }, { id: 'studio', machineName: 'Buildbox' }],
      keysNeeded: ['bot'],
    });
    const addons = new Map([['bot', bot], ['studio', fixtures[0]!]]);
    render(h(ApprovalPlan, { plan, rootId: 'bot', addons }), root);
    expect([...root.querySelectorAll('li')].map((li) => li.textContent)).toEqual([
      'Grok bot', 'Studio server', 'Read projects', 'Stop and resume agents',
      'Run its own program on Buildbox (Grok bot)', 'Run its own program on Buildbox (Studio server)',
      'Send requests to Vendor (key.example.test) with your key',
      'Send tasks to Public API (public.example.test) without your key',
      'Send runs to New host (new.example.test). The plan does not say whether it receives your key.',
      'Vendor key for Grok bot',
    ]);
    render(h(ApprovalPlan, { plan: create(StagedSchema, { ...plan, version: '2' }), rootId: 'bot', addons }), root);
    expect(root.textContent).toContain('Revision 2');
    expect(root.textContent).toContain('Send requests to Vendor (key.example.test). The plan does not say whether it receives your key.');
    render(null, root);
  });
});

describe('Add-ons page catalog states', () => {
  const state = { machines: [], conn: { status: 'live' } } as State;
  let root: HTMLDivElement;

  function draw(s = state) {
    render(h(AddonsPage, { s, Switch: () => null }), root);
  }

  beforeEach(() => {
    vi.stubGlobal('matchMedia', () => ({ matches: false, addEventListener() {}, removeEventListener() {} }));
    vi.mocked(addonsOffered).mockReturnValue(true);
    vi.mocked(watchAddons).mockReturnValue(undefined);
    root = document.createElement('div');
    document.body.append(root);
  });

  afterEach(() => {
    render(null, root);
    root.remove();
    vi.unstubAllGlobals();
    vi.resetAllMocks();
  });

  it('keeps the table in place while loading, when the connection fails, and with an empty catalog', () => {
    draw();
    expect(root.querySelector('thead')).not.toBeNull();
    expect(root.querySelector('[role=status]')?.textContent).toBe('Loading add-ons…');
    draw({ ...state, conn: { status: 'offline', lastHeard: 0 } });
    expect(root.querySelector('[role=alert]')?.textContent).toBe('The add-on list could not be loaded.');
    expect([...root.querySelectorAll('button')].some((button) => button.textContent === 'Retry')).toBe(true);
    vi.mocked(watchAddons).mockReturnValue(create(AddonCatalogSchema));
    draw();
    expect(root.querySelector('[role=status]')?.textContent).toBe('There are no add-ons yet.');
    vi.mocked(addonsOffered).mockReturnValue(false);
    vi.mocked(watchAddons).mockReturnValue(undefined);
    draw();
    expect(root.textContent).toContain('Add-ons are unavailable on this server.');
  });

  it('keeps each group bounded when the catalog has a thousand records and unbroken names', async () => {
    const longName = 'A'.repeat(500);
    const addons = Array.from({ length: 1000 }, (_, index) => ({
      id: String(index), listed: true, manifest: { name: longName + index, kind: 'widget' },
      ...(index < 500 ? { installed: { desired: 'on', effective: 'on' } } : {}),
    }));
    vi.mocked(watchAddons).mockReturnValue(create(AddonCatalogSchema, { addons }));
    draw();
    expect(root.querySelectorAll('.addons-group')).toHaveLength(2);
    expect(root.querySelectorAll('.addons-row')).toHaveLength(80);
    const group = root.querySelectorAll('tbody')[1]!;
    expect(group.querySelector('.addons-row-button')?.textContent).toBe(longName + '500');
    const next = [...group.querySelectorAll('nav button')].find((button) => button.textContent === 'Next') as HTMLButtonElement;
    next.click();
    await vi.waitFor(() => expect(group.querySelector('.addons-row-button')?.textContent).toBe(longName + '540'));
    expect(group.querySelectorAll('.addons-row')).toHaveLength(40);
  });
});

describe('approval and keys on the Add-ons page', () => {
  const state = { machines: [], conn: { status: 'live' } } as State;
  let root: HTMLDivElement;

  function draw(addons: Addon[]) {
    vi.mocked(watchAddons).mockReturnValue(create(AddonCatalogSchema, { addons }));
    render(h(AddonsPage, { s: state, Switch: () => null }), root);
  }

  function button(text: string) {
    const control = [...root.querySelectorAll('button')].find((button) => button.textContent?.trim() === text);
    if (!control) throw new Error('Button missing: ' + text);
    return control;
  }

  beforeEach(() => {
    vi.stubGlobal('matchMedia', () => ({ matches: false, addEventListener() {}, removeEventListener() {} }));
    vi.mocked(addonsOffered).mockReturnValue(true);
    root = document.createElement('div');
    document.body.append(root);
  });

  afterEach(() => {
    render(null, root);
    root.remove();
    vi.unstubAllGlobals();
    vi.resetAllMocks();
  });

  it('keeps consent tied to the open plan as the catalog changes, then replaces a refused digest', async () => {
    const studio = fixtures[0]!;
    const bot = create(AddonSchema, { ...fixtures[2]!, installed: undefined });
    const rootActivation = { id: 'bot', name: 'Grok bot' };
    const before = create(StagedSchema, {
      digest: 'old-digest', activations: [rootActivation, { id: 'studio', name: 'Studio server' }],
    });
    const refreshed = create(StagedSchema, {
      digest: 'new-digest', activations: [rootActivation], newPermissions: ['agents.control'],
    });
    const add = vi.mocked(addAddon)
      .mockResolvedValueOnce(create(AddAddonResponseSchema, { staged: before }))
      .mockRejectedValueOnce(new ConnectError('The add-on approval has changed. Review it again.', Code.FailedPrecondition))
      .mockResolvedValueOnce(create(AddAddonResponseSchema, { staged: refreshed }))
      .mockResolvedValueOnce(create(AddAddonResponseSchema));
    draw([studio, bot]);
    root.querySelector<HTMLButtonElement>('button[aria-label="Add Grok bot"]')!.click();
    await vi.waitFor(() => expect(button('Add with Studio server')).toBeDefined());

    draw([create(AddonSchema, { ...studio, installed: { effective: 'on' } }), bot]);
    expect(root.querySelector('.addons-dependency')?.textContent).toContain('On');
    expect(button('Add with Studio server')).toBeDefined();
    expect(add).toHaveBeenCalledTimes(1);

    button('Add with Studio server').click();
    await vi.waitFor(() => expect(root.querySelector('[role=alert]')?.textContent).toContain('approval has changed'));
    const error = root.querySelector('[role=alert]')!;
    const heading = [...root.querySelectorAll('h3')].find((h) => h.textContent === 'What will turn on')!;
    expect(error.compareDocumentPosition(heading) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(root.textContent).toContain('Stop and resume agents');
    expect(add.mock.calls.map(([input]) => input.approve)).toEqual([undefined, 'old-digest', undefined]);

    root.querySelector<HTMLButtonElement>('.addons-panel-actions .primary')!.click();
    await vi.waitFor(() => expect(add.mock.calls[3]?.[0].approve).toBe('new-digest'));
  });

  it('keeps a pasted key until saving succeeds, then lets the person remove the saved key', async () => {
    const voice = create(AddonSchema, {
      ...fixtures[1]!,
      manifest: { ...fixtures[1]!.manifest!, key: { label: 'Voice key', vendor: 'Voice' } },
      installed: { desired: 'on', effective: 'needs_key', key: { has: false } },
    });
    const save = vi.mocked(saveAddonKey)
      .mockRejectedValueOnce(new ConnectError('The key could not be stored.', Code.Unavailable))
      .mockResolvedValueOnce(create(SaveAddonKeyResponseSchema));
    const remove = vi.mocked(removeAddonKey).mockResolvedValue(create(RemoveAddonKeyResponseSchema));
    draw([voice]);
    root.querySelector<HTMLButtonElement>('.addons-row-button')!.click();
    await vi.waitFor(() => expect(root.querySelector('#addons-key')).not.toBeNull());
    const input = root.querySelector<HTMLInputElement>('#addons-key')!;
    const key = 'sample-key-for-unit-test';
    input.value = key;
    input.dispatchEvent(new Event('input', { bubbles: true }));
    await vi.waitFor(() => expect(button('Save key').disabled).toBe(false));
    button('Save key').click();
    await vi.waitFor(() => expect(root.querySelector('[role=alert]')?.textContent).toContain('The key could not be saved'));
    expect(input.value).toBe(key);
    button('Save key').click();
    await vi.waitFor(() => expect(input.value).toBe(''));
    expect(save).toHaveBeenNthCalledWith(2, { id: 'voice', value: key });

    draw([create(AddonSchema, { ...voice, installed: { desired: 'on', effective: 'on', key: { has: true, hint: 'test' } } })]);
    button('Remove key').click();
    await vi.waitFor(() => expect(remove).toHaveBeenCalledWith({ id: 'voice' }));
    draw([voice]);
    expect(root.querySelector('.addons-switch-row')?.textContent).toContain('Needs a key');
    await vi.waitFor(() => expect(root.textContent).toContain('Key removed'));
  });
});
