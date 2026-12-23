import { afterAll, afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { create } from '@bufbuild/protobuf';
import { AddonCatalogSchema, CreateMcpCallerResponseSchema, ListMcpCallersResponseSchema, RevokeMcpCallerResponseSchema } from '@lgtm/api/addons';
import { h, render } from 'preact';
import { AddonsPage } from '../src/screens/addons-page';
import { addonsOffered, createMcpCaller, listMcpCallers, revokeMcpCaller, watchAddons } from '../src/server/addons';
import * as sync from '../src/server/sync';
import type { State } from '../src/types';

vi.mock('../src/server/addons', async (original) => ({
  ...await original<typeof import('../src/server/addons')>(), addonsOffered: vi.fn(), watchAddons: vi.fn(),
  createMcpCaller: vi.fn(), listMcpCallers: vi.fn(), revokeMcpCaller: vi.fn(),
}));

afterAll(() => new Promise((done) => setTimeout(done, 60)));

describe('Studio MCP callers', () => {
  const project = { id: 'one', name: 'Project one', repo: 'repo' };
  let root: HTMLDivElement;

  function draw(on = true, projects = [project]) {
    const s = { repos: [{ id: 'repo', name: 'Repo' }], projects, machines: [], conn: { status: 'live' } } as State;
    vi.mocked(watchAddons).mockReturnValue(create(AddonCatalogSchema, { addons: [{
      id: 'studio-mcp', shipped: true, listed: true,
      manifest: { name: 'Studio MCP server', kind: 'control', may: ['projects.read', 'agents.read', 'tasks.write'] },
      installed: { effective: on ? 'on' : 'off', desired: on ? 'on' : 'off' },
    }] }));
    render(h(AddonsPage, { s, Switch: () => null }), root);
  }

  function button(text: string) {
    const found = [...root.querySelectorAll<HTMLButtonElement>('.mcp-callers button')].find((el) => el.textContent === text);
    if (!found) throw new Error('No button ' + text);
    return found;
  }

  async function choose(value: string) {
    root.querySelector<HTMLInputElement>('.mcp-callers input[value="' + value + '"]')!.click();
    await Promise.resolve();
  }

  beforeEach(() => {
    vi.stubGlobal('matchMedia', () => ({ matches: false, addEventListener() {}, removeEventListener() {} }));
    vi.spyOn(sync, 'captureSession').mockReturnValue({ url: 'https://studio.example/base', isCurrent: () => true } as sync.SessionScope);
    vi.mocked(addonsOffered).mockReturnValue(true);
    vi.mocked(listMcpCallers).mockResolvedValue(create(ListMcpCallersResponseSchema));
    root = document.createElement('div');
    document.body.append(root);
  });
  afterEach(() => {
    render(null, root);
    root.remove();
    vi.restoreAllMocks();
    vi.unstubAllGlobals();
    vi.resetAllMocks();
  });

  async function add() {
    draw();
    root.querySelector<HTMLButtonElement>('.addons-row-button')!.click();
    await vi.waitFor(() => button('Add caller'));
    button('Add caller').click();
    await vi.waitFor(() => expect(root.querySelector('.mcp-caller-form')).not.toBeNull());
    const input = root.querySelector<HTMLInputElement>('.mcp-caller-form .input')!;
    input.value = 'Client';
    input.dispatchEvent(new Event('input', { bubbles: true }));
    await Promise.resolve();
  }

  it('requires a permission and an explicit scope, then shows the token only until dismissed', async () => {
    vi.mocked(createMcpCaller).mockResolvedValue(create(CreateMcpCallerResponseSchema, {
      caller: { id: 'first', name: 'Client', permissions: ['projects.read'], projectIds: ['one'] }, token: 'test-only-value',
    }));
    await add();
    expect(root.textContent).toContain('https://studio.example/base/mcp');
    expect(root.querySelector('.mcp-callers input[value="tasks.write"]')).toBeNull();
    expect(button('Create token').disabled).toBe(true);
    await choose('projects.read');
    expect(button('Create token').disabled).toBe(true);
    await choose('selected');
    expect(button('Create token').disabled).toBe(true);
    await choose('one');
    expect(button('Create token').disabled).toBe(false);
    draw(true, []);
    expect(button('Create token').disabled).toBe(true);
    draw();
    button('Create token').click();
    await vi.waitFor(() => expect(root.querySelector('textarea')?.value).toBe('test-only-value'));
    expect(createMcpCaller).toHaveBeenCalledWith({ name: 'Client', permissions: ['projects.read'], projectIds: ['one'] });
    button('Done').click();
    await vi.waitFor(() => expect(root.querySelector('textarea')).toBeNull());
    expect(root.textContent).toContain('Repo / Project one');
    expect(root.innerHTML).not.toContain('test-only-value');
  });

  it('uses an empty scope only for an explicit grant to all projects, and revokes while suspended', async () => {
    vi.mocked(createMcpCaller).mockResolvedValue(create(CreateMcpCallerResponseSchema, {
      caller: { id: 'all', name: 'Client', permissions: ['agents.read'] }, token: 'one-time',
    }));
    vi.mocked(revokeMcpCaller).mockResolvedValue(create(RevokeMcpCallerResponseSchema));
    await add();
    await choose('all');
    expect(button('Create token').disabled).toBe(true);
    await choose('agents.read');
    button('Create token').click();
    await vi.waitFor(() => button('Done'));
    expect(createMcpCaller).toHaveBeenCalledWith({ name: 'Client', permissions: ['agents.read'], projectIds: [] });
    button('Done').click();
    await Promise.resolve();
    draw(false);
    expect(root.textContent).toContain('All projects');
    expect(root.textContent).toContain('Suspended');
    expect(root.textContent).not.toContain('Add caller');
    button('Revoke').click();
    await vi.waitFor(() => expect(root.textContent).toContain('Permanently revoke'));
    expect(revokeMcpCaller).not.toHaveBeenCalled();
    button('Revoke').click();
    await vi.waitFor(() => expect(revokeMcpCaller).toHaveBeenCalledWith({ id: 'all' }));
    await vi.waitFor(() => expect(root.querySelector('.mcp-caller')).toBeNull());
  });
});
