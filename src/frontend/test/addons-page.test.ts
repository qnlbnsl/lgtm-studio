import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { create } from '@bufbuild/protobuf';
import { AddonCatalogSchema, AddonSchema } from '@lgtm/api/addons';
import { h, render } from 'preact';
import { AddonsPage, addonFilters, addonStateWord, activationDependencies, catalogCounts, permissionLines } from '../src/screens/addons-page';

import { addonsOffered, watchAddons } from '../src/server/addons';
import type { State } from '../src/types';

vi.mock('../src/server/addons', async (importOriginal) => ({
  ...await importOriginal<typeof import('../src/server/addons')>(),
  addonsOffered: vi.fn(),
  watchAddons: vi.fn(),
}));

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
    for (const [effective, word] of [['blocked', 'Blocked'], ['errored', 'Errored'], ['needs', 'Needs setup']] as const) {
      expect(addonStateWord(create(AddonSchema, { installed: { effective } }))).toBe(word);
    }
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
