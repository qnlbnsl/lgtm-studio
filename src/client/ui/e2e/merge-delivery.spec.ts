import { WEB_CONTRACT } from '@lgtm/api/revision';
import { ActionService } from '@lgtm/api/actions';
import { AgentRole, AgentService, AgentState } from '@lgtm/api/agents';
import { CheckoutKind, FileService, GitService } from '@lgtm/api/checkouts';
import { RunnerService, RunnerState } from '@lgtm/api/runners';
import { ProjectKind, ProjectMergeState, ProjectService, type ProjectMergeSchema } from '@lgtm/api/projects';
import { SessionService } from '@lgtm/api/session';
import type { MessageInitShape } from '@bufbuild/protobuf';
import { expect } from '@playwright/test';
import { serveAgentServer } from './support/agent-server';
import { serveWebsite, test } from './support/repository-server';

const branch = 'lgtm/merge-delivery';
const head = '2'.repeat(40);
const url = 'https://github.com/Octo/shop/pull/12';
const online = { id: 'machine', name: 'Machine', state: RunnerState.ONLINE, agentLimit: 4, hostsServer: true };
const folder = { id: 'folder', runnerId: online.id, resolvedPath: '/fixture/repository' };
const lead = { id: 'lead', runnerId: online.id, projectId: 'delivery', name: 'Lead', role: AgentRole.PROJECT_LEAD, state: AgentState.IDLE, harness: 'claude' };
const refusal = 'GitHub cannot merge this pull request. Check for conflicts or required checks.';
const sync = 'The local base checkout was fast-forwarded.';

const waitForClose = (signal: AbortSignal) => new Promise<void>((done) => {
  if (signal.aborted) done();
  else signal.addEventListener('abort', () => done(), { once: true });
});

test.use({ ignoreHTTPSErrors: true });
test('Git displays a pull request, keeps the merge refusal open, and shows the local sync', async ({ page, website }, info) => {
  test.skip(info.project.name === 'phone', 'The desktop run covers the same delivery states.');
  const web = await serveWebsite(website);
  const approvals: string[] = [];
  const pull = { number: 12n, url, state: 'OPEN', title: 'Deliver the review', body: 'The reviewed changes.' };
  type ProjectMerge = MessageInitShape<typeof ProjectMergeSchema>;
  let merge: ProjectMerge = { target: 'main', state: ProjectMergeState.WAITING_FOR_OWNER, deliveryPending: true };
  type Wake = (merge: ProjectMerge) => void;
  const listeners = new Set<Wake>();
  const publish = (patch: MessageInitShape<typeof ProjectMergeSchema>) => {
    merge = { ...merge, ...patch };
    for (const wake of listeners) wake(merge);
  };
  const project = (current: ProjectMerge) => ({
    id: lead.projectId, name: 'Delivery', leadAgentId: lead.id, runnerId: online.id, folderId: folder.id,
    repositoryId: 'repository', kind: ProjectKind.WORK, mergeTarget: 'main', branch, merge: current,
  });
  try {
    const peer = await serveAgentServer({ pageOrigin: web.origin, tls: true, routes(router) {
      router.rpc(SessionService.method.getServer, () => ({
        product: 'lgtm-studio', contract: WEB_CONTRACT, signedIn: true,
        services: [ProjectService.typeName, AgentService.typeName, FileService.typeName, GitService.typeName, ActionService.typeName],
      }));
      router.rpc(RunnerService.method.watchRunners, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { runners: [online] } } };
        await waitForClose(signal);
      });
      router.rpc(ProjectService.method.watchRepositories, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { repositories: [{ id: 'repository', name: 'Repository', mainBranch: 'main', folders: [folder] }] } } };
        await waitForClose(signal);
      });
      router.rpc(ProjectService.method.watchProjects, async function* (_, { signal }) {
        let seen = merge;
        yield { change: { case: 'all', value: { projects: [project(seen)] } } };
        while (!signal.aborted) {
          if (seen === merge) {
            let wake: Wake = () => {};
            try {
              await Promise.race([new Promise<ProjectMerge>((resolve) => { wake = resolve; listeners.add(wake); }), waitForClose(signal)]);
            } finally { listeners.delete(wake); }
          }
          if (signal.aborted) return;
          seen = merge;
          yield { change: { case: 'saved', value: project(seen) } };
        }
      });
      router.rpc(ProjectService.method.approveMerge, ({ reviewedHead }) => {
        approvals.push(reviewedHead);
        if (approvals.length === 1) publish({ deliveryPending: false, deliveryError: refusal });
        else publish({
          state: ProjectMergeState.MERGED, deliveryError: '', mergeCommit: '3'.repeat(40), localSync: sync,
          delivery: { method: { case: 'github', value: { ...pull, state: 'MERGED' } } },
        });
        return { project: project(merge) };
      });
      router.rpc(AgentService.method.watchAgents, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { agents: [lead] } } };
        await waitForClose(signal);
      });
      router.rpc(AgentService.method.watchHarnessChoices, async function* () {
        yield { change: { case: 'all', value: { choices: [] } } };
      });
      router.rpc(AgentService.method.watchThread, async function* (_, { signal }) { await waitForClose(signal); });
      router.rpc(FileService.method.listCheckouts, () => ({ checkouts: [{
        ref: { place: { case: 'agentId', value: lead.id } }, label: branch, kind: CheckoutKind.PROJECT, branch,
        runnerId: online.id, runnerName: online.name, agentId: lead.id, parentRef: 'main', online: true, projectId: lead.projectId,
      }] }));
      router.rpc(GitService.method.getGitStatus, () => ({ status: { branch, head, ahead: 1, changes: [] } }));
      router.rpc(GitService.method.listCommits, () => ({ commits: [] }));
      router.rpc(ActionService.method.getMergeEvidence, () => ({ branch, target: 'main', head, files: 1 }));
    } });
    try {
      const allowed = new Set([web.origin, peer.origin]);
      await page.route('**/*', (route) => allowed.has(new URL(route.request().url()).origin) ? route.continue() : route.abort());
      await page.addInitScript((origin) => localStorage.setItem('lgtm:server', origin), peer.origin);
      await page.goto(`${web.origin}/#/p/delivery/git`);
      await page.getByRole('button', { name: 'Open merge review', exact: true }).click();
      const dialog = page.getByRole('dialog');
      const approve = dialog.getByRole('button', { name: 'Approve without evidence' });
      await expect(dialog.getByText('Preparing the GitHub pull request.')).toBeVisible();
      await expect(approve).toBeDisabled();
      publish({ deliveryPending: false, publishedHead: head, delivery: { method: { case: 'github', value: pull } } });
      await expect(dialog.getByRole('link', { name: '#12' })).toHaveAttribute('href', url);
      await expect(dialog).toContainText('GitHub pull request #12 · OPEN');
      await approve.click();
      await expect(dialog.getByRole('alert')).toHaveText(refusal);
      await approve.click();
      await expect(dialog.getByText(sync)).toBeVisible();
      await dialog.getByRole('button', { name: 'Close', exact: true }).last().click();
      // The Git controls share the row style, so the merge row is the one that names the pull request.
      const mergeRow = page.locator('.git-integrate').filter({ hasText: 'GitHub pull request #12' });
      await expect(mergeRow).toContainText('GitHub pull request #12 · MERGED');
      await expect(mergeRow).toContainText(sync);
      expect(approvals).toEqual([head, head]);
    } finally { await peer.stop(); }
  } finally { await web.stop(); }
});
