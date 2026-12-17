import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import { ActionRole, ActionService, RunState } from '@lgtm/api/actions';
import { ProjectMergeState, ProjectService } from '@lgtm/api/projects';
import { ReviewSeriesKind, ReviewSeriesState, SprintLane, TaskState, WorkService } from '@lgtm/api/work';
import { expect } from '@playwright/test';
import { controlledAgentWatch, serveAgentServer } from './support/agent-server';
import { project, projectRoot, registerHandoverWorkspace, untilAborted } from './support/final-gaps-pages';
import { serveWebsite, test } from './support/repository-server';

const finished = projectRoot + '/status/result';
const deliveredHead = '3d2b1ac' + 'a'.repeat(33);
const earlierHead = '4e5f6b9' + 'b'.repeat(33);
const pullRequest = {
  number: 27n, url: 'https://github.com/example/project/pull/27', title: 'Deliver the reports', state: 'open',
};
const delivered = { id: 'reports-sprint', projectId: project.id, name: 'Reports', goal: 'The detailed delivery requirements live on the sprint.', label: '1', number: 1, lane: SprintLane.DONE, statements: [1] };
const stage = { id: project.id, phaseId: 'handover', endResult: {
  revision: 1, agreed: true, statements: [{ number: 1, text: 'Reports are ready.' }, { number: 2, text: 'Exports are ready.' }],
} };
const merge = {
  state: ProjectMergeState.WAITING_FOR_OWNER, publishedHead: deliveredHead, target: 'main',
  delivery: { method: { case: 'github' as const, value: pullRequest } },
};
const run = {
  id: 'earlier-test-run', projectId: project.id, branch: project.branch, commit: earlierHead,
  role: ActionRole.FULL_RUN, state: RunState.PASSED, createdAt: timestampFromMs(2000),
};

test.use({ ignoreHTTPSErrors: true });

test('Finished follows recorded delivery, review and merge evidence', async ({ page, website }) => {
  const web = await serveWebsite(website);
  const projects = controlledAgentWatch(ProjectService.method.watchProjects);
  const stages = controlledAgentWatch(WorkService.method.watchProjectStages);
  const runs = controlledAgentWatch(ActionService.method.watchActionRuns);
  const server = await serveAgentServer({ pageOrigin: web.origin, tls: true, routes(router) {
    registerHandoverWorkspace(router, [ActionService.typeName, WorkService.typeName]);
    projects.register(router);
    stages.register(router);
    runs.register(router);
    router.rpc(WorkService.method.getWorkflow, () => ({}));
    router.rpc(WorkService.method.watchSprints, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { sprints: [delivered] } } };
      await untilAborted(signal);
    });
    router.rpc(WorkService.method.watchTasks, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { tasks: [
        { id: 'export-task', projectId: project.id, sprintId: delivered.id, label: '1.3', title: 'Verify export on a phone', state: TaskState.BLOCKED },
      ] } } };
      await untilAborted(signal);
    });
    router.rpc(WorkService.method.watchReviews, async function* (_, { signal }) {
      const at = timestampFromMs(1000);
      yield { change: { case: 'all', value: { series: [{
        id: 'reports-review', projectId: project.id, sprintId: delivered.id, kind: ReviewSeriesKind.PRODUCT,
        state: ReviewSeriesState.CLEAN, rounds: [{ number: 1, openedAt: at, closedAt: at }],
      }] } } };
      await untilAborted(signal);
    });
  } });

  try {
    await page.addInitScript((origin) => localStorage.setItem('lgtm:server', origin), server.origin);
    await page.goto(web.origin + '/#' + finished);
    await expect.poll(() => projects.attempts.length).toBe(1);
    projects.attempts[0]!.send({ change: { case: 'all', value: { projects: [{ ...project, merge }] } } });
    await expect.poll(() => stages.attempts.length).toBe(1);
    stages.attempts[0]!.send({ change: { case: 'all', value: { stages: [stage] } } });
    await expect.poll(() => runs.attempts.length).toBe(1);
    runs.attempts[0]!.send({ change: { case: 'all', value: { runs: [run] } } });

    await expect(page.getByRole('heading', { name: 'Finished', exact: true })).toBeVisible();
    await expect(page.getByRole('link', { name: '1 Reports' })).toHaveAttribute('href', '#' + projectRoot + '/sprint/' + delivered.id);
    await expect(page.locator('.wf-built')).not.toContainText(delivered.goal);
    const evidence = page.getByRole('region', { name: 'Evidence' });
    await expect(evidence).toContainText('Earlier commit 4e5f6b9');
    await expect(evidence).toContainText('Product review · Round 1 · Clean');
    await expect(evidence.getByRole('link', { name: 'Rounds' })).toHaveAttribute('href', '#' + projectRoot + '/status/review?series=reports-review&round=1');
    const open = page.getByRole('region', { name: 'Open items' });
    await expect(open).toContainText('Exports are ready.');
    await expect(open).not.toContainText('Reports are ready.');
    await expect(open.getByRole('link', { name: '1.3 Verify export on a phone' })).toHaveAttribute('href', '#' + projectRoot + '/sprint/' + delivered.id + '/tasks/export-task');
    const integration = page.getByRole('region', { name: 'Integration' });
    await expect(integration.getByRole('link', { name: 'Deliver the reports #27' })).toHaveAttribute('href', pullRequest.url);
    await expect(integration).toContainText('Merge waiting');

    runs.attempts[0]!.send({ change: { case: 'saved', value: { ...run, id: 'delivered-test-run', commit: deliveredHead, createdAt: timestampFromMs(1000) } } });
    projects.attempts[0]!.send({ change: { case: 'saved', value: { ...project, merge: {
      ...merge, state: ProjectMergeState.MERGED, delivery: { method: { case: 'github', value: { ...pullRequest, state: 'merged' } } },
    } } } });
    await expect(evidence).toContainText('Delivered head 3d2b1ac');
    await expect(evidence.getByRole('link', { name: 'Runs' })).toHaveAttribute('href', '#' + projectRoot + '/actions?run=delivered-test-run');
    await expect(integration.getByText('Merged', { exact: true })).toBeVisible();

    stages.attempts[0]!.send({ change: { case: 'saved', value: { ...stage, phaseId: 'running' } } });
    projects.attempts[0]!.send({ change: { case: 'saved', value: { ...project, merge: {
      state: ProjectMergeState.MERGED, target: 'main', localSync: 'The local target was updated.',
      delivery: { method: { case: 'localReason', value: 'Integrated locally.' } },
    } } } });
    await expect(integration).toContainText('Integrated locally.');
    await expect(integration).toContainText('The local target was updated.');
    await expect(integration.getByRole('link')).toHaveCount(0);
    await expect(page.getByRole('navigation', { name: 'Status views' }).getByRole('link', { name: 'End result', exact: true }))
      .toHaveAttribute('href', '#' + projectRoot + '/end-result');
    await expect(page).toHaveURL(web.origin + '/#' + finished);
    expect(projects.calls).toHaveLength(1);
  } finally {
    await server.stop();
    await web.stop();
  }
});
