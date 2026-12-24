import { create } from '@bufbuild/protobuf';
import { RepositorySetupResponseSchema } from '@lgtm/api/checkouts';
import { h, render } from 'preact';
import { afterEach, expect, it, vi } from 'vitest';
import { StudioTriggers } from '../src/screens/studio-triggers';

const root = document.createElement('div');
const workflow = '.github/workflows/test.yml';
const event = 'studio:task_completed';
afterEach(() => render(null, root));

it('stages only the chosen pairs and shows additions, changes and removal in import', async () => {
  const stage = vi.fn();
  const data = create(RepositorySetupResponseSchema, { inventory: { head: 'checkout', studioWorkflows: [{ path: workflow }] } });
  render(h(StudioTriggers, { data, disabled: false, stage }), root);
  root.querySelector('button')!.click();
  await vi.waitFor(() => expect(root.querySelector('pre')?.textContent).toContain('+ {"event":"studio:task_completed"'));
  expect(stage).toHaveBeenLastCalledWith([{ event, workflow }]);
  const select = root.querySelector('select')!;
  select.value = 'studio:merge_finished';
  select.dispatchEvent(new Event('change', { bubbles: true }));
  await vi.waitFor(() => expect(root.querySelector('pre')?.textContent).toContain('studio:merge_finished'));
  root.querySelector('button')!.click();
  await vi.waitFor(() => expect(root.querySelector('pre')).toBeNull());
  expect(stage).toHaveBeenLastCalledWith([]);
});

it('marks a renamed workflow, shows both sides of the edit and locks a feature branch', async () => {
  const data = create(RepositorySetupResponseSchema, { mainCheckout: true, state: 'ready',
    inventory: { head: 'checkout', summary: 'Project', actionTriggers: [{ event, workflow }],
      studioWorkflows: [{ path: '.github/workflows/renamed.yml' }] } });
  render(h(StudioTriggers, { data, disabled: false }), root);
  expect(root.textContent).toContain('Missing or renamed workflow');
  expect(root.textContent).not.toContain('Approve trigger');
  const select = root.querySelectorAll('select')[1]!;
  select.selectedIndex = 1;
  select.dispatchEvent(new Event('change', { bubbles: true }));
  await vi.waitFor(() => expect(root.querySelector('pre')?.textContent).toContain('- {"event":"studio:task_completed"'));
  expect(root.querySelector('pre')?.textContent).toContain('renamed.yml');
  render(h(StudioTriggers, { data: { ...data, mainCheckout: false }, disabled: false }), root);
  expect(root.querySelector('fieldset')!.disabled).toBe(true);
});

it('keeps withdrawal available on a dirty feature branch without a setup and during import', () => {
  const data = create(RepositorySetupResponseSchema, {
    inventory: { branch: 'feature', changed: true },
    approvedTriggers: [{ trigger: { event, workflow }, revision: 'approved' }],
  });
  render(h(StudioTriggers, { data, folder: 'folder', disabled: true }), root);
  expect(root.textContent).toContain('Approved at approved');
  const button = [...root.querySelectorAll('button')].find(b => b.textContent === 'Withdraw trigger');
  expect(button?.matches(':disabled')).toBe(false);
  data.approvedTriggers[0]!.setupChanged = true;
  render(h(StudioTriggers, { data, folder: 'folder', disabled: true }), root);
  expect(root.textContent).toContain('Setup changed');
  expect(root.textContent).not.toContain('Approved at');
});

it('labels expired deliveries separately from skipped workflow steps', async () => {
  const actions = await import('../src/server/actions');
  expect(actions.runStateWord({ state: actions.RunState.SKIPPED, tests: undefined })).toBe('Not run');
  expect(actions.stateWord(actions.RunState.SKIPPED, undefined)).toBe('Skipped');
});
