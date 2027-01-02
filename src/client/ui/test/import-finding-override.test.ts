import { create } from '@bufbuild/protobuf';
import { AgentPauseSchema } from '@lgtm/api/agents';
import { h, render } from 'preact';
import { act } from 'preact/test-utils';
import { expect, it, vi } from 'vitest';
import { Finding } from '../src/screens/import-center/finding-override';
import * as work from '../src/server/work-records';
import type { Project } from '../src/types';

it('records a finding decision while the project remains paused', async () => {
  const root = document.createElement('div');
  const record = vi.spyOn(work, 'overrideImportFinding').mockResolvedValue(true);
  const project = { id: 'p', kind: 'import', pause: create(AgentPauseSchema) } as Project;
  try {
    render(h(Finding, {
      project, index: 0, finding: 'Missing link.',
      input: {
        discovery: [], sprints: [], parts: [], estimates: [], cells: [], leftOut: [], requests: [],
        agentsWorking: 0, loaded: true, paused: true, reviewManifest: 'current', reviewBlocked: true,
      },
      row: { assignmentId: 'guide', reviewerId: 'worker', title: 'Guide', state: 'blocked', number: 1, findingIds: ['link'] },
    }), root);
    const click = () => act(() => root.querySelector('button')!.click());
    await click();
    const field = root.querySelector('textarea')!;
    field.value = 'Intentional omission.';
    await act(() => { field.dispatchEvent(new Event('input', { bubbles: true })); });
    await click();
    expect(record).not.toHaveBeenCalled();
    await click();
    expect(record).toHaveBeenCalledWith({
      projectId: 'p', manifest: 'current', assignmentId: 'guide', findingId: 'link', reason: field.value,
    });
  } finally {
    render(null, root);
    record.mockRestore();
  }
});
