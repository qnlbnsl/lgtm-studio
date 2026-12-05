import { create } from '@bufbuild/protobuf';
import { AgentSchema, AgentService, PermissionLevel, type Agent } from '@lgtm/api/agents';
import { FileService } from '@lgtm/api/checkouts';
import { ClientService } from '@lgtm/api/clients';
import { HarnessSettingsService } from '@lgtm/api/harness_settings';
import { ProjectService } from '@lgtm/api/projects';
import { RequestService } from '@lgtm/api/requests';
import { WorkService } from '@lgtm/api/work';
import { SessionService } from '@lgtm/api/session';
import { TerminalService } from '@lgtm/api/terminals';
import { expect, type Page } from '@playwright/test';
import { interactiveSample } from '../../mock-server/src/interactive';
import { controlledAgentWatch, serveAgentServer } from './support/agent-server';
import { untilAborted } from './support/final-gaps-pages';
import { serveWebsite, test } from './support/repository-server';

// Issue 1931, rule 18 of the interactive parity design of 2026-12-04: an agent whose program waits at a dialog in its
// terminal waits for the owner. The sample's builder waits at a dialog, and the server's record carries its text.

const sample = interactiveSample();
const { repository, project, machine, choices, lead, dialogWorker } = sample;
const statement = 'Do you trust the files in this folder? · ❯ 1. Yes, proceed · 2. No, exit';
const exact = { exact: true };

async function sampleServer(pageOrigin: string) {
  let worker: Agent = create(AgentSchema, dialogWorker);
  const agents = controlledAgentWatch(AgentService.method.watchAgents);
  const server = await serveAgentServer({ pageOrigin, tls: true, routes(router) {
    router.rpc(SessionService.method.getServer, () => ({
      product: 'lgtm-studio', contract: 1, signedIn: true,
      services: [ProjectService.typeName, AgentService.typeName, HarnessSettingsService.typeName, TerminalService.typeName, FileService.typeName,
        WorkService.typeName, RequestService.typeName],
    }));
    router.rpc(ClientService.method.watchClients, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { clients: [machine] } } };
      await untilAborted(signal);
    });
    router.rpc(ProjectService.method.watchRepositories, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { repositories: [repository] } } };
      await untilAborted(signal);
    });
    router.rpc(ProjectService.method.watchProjects, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { projects: [project] } } };
      await untilAborted(signal);
    });
    agents.register(router);
    router.rpc(TerminalService.method.watchTerminals, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { terminals: [sample.dialogTerminal] } } };
      await untilAborted(signal);
    });
    router.rpc(AgentService.method.watchHarnessChoices, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { choices } } };
      await untilAborted(signal);
    });
    router.rpc(AgentService.method.watchThread, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { threadRevision: 1n, items: [...sample.thread] } } };
      await untilAborted(signal);
    });
    router.rpc(FileService.method.listCheckouts, () => ({ checkouts: [sample.checkout] }));
    router.rpc(WorkService.method.getWorkflow, () => ({}));
    router.rpc(WorkService.method.watchTeams, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { teams: [{ id: lead.id, projectId: project.id, name: project.name, leadAgentId: lead.id }] } } };
      await untilAborted(signal);
    });
    for (const [method, field] of [[WorkService.method.watchSprints, 'sprints'], [WorkService.method.watchTasks, 'tasks'],
      [WorkService.method.watchChannels, 'channels'], [WorkService.method.watchPosts, 'posts'], [RequestService.method.watchRequests, 'requests']] as const) {
      router.rpc(method, async function* (_: unknown, { signal }: { signal: AbortSignal }) {
        yield { change: { case: 'all', value: { [field]: [] } } };
        await untilAborted(signal);
      } as never);
    }
    router.rpc(RequestService.method.watchPermissionSettings, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { settings: [{ leadLevel: PermissionLevel.AUTOMATIC_REVIEW, workerLevel: PermissionLevel.AUTOMATIC_REVIEW, rulesAnswer: true }] } } };
      await untilAborted(signal);
    });
    router.rpc(HarnessSettingsService.method.watchHarnessSettings, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { settings: [sample.settings] } } };
      await untilAborted(signal);
    });
  } });
  return {
    server,
    async snapshots() {
      await expect.poll(() => agents.attempts.at(-1)).toBeTruthy();
      agents.attempts.at(-1)!.send({ change: { case: 'all', value: { agents: [create(AgentSchema, lead), worker] } } });
    },
    // The dialog closes: the server's record no longer carries it.
    closeDialog() {
      worker = { ...worker, terminalDialog: undefined, terminalDialogSince: undefined };
      agents.attempts.at(-1)!.send({ change: { case: 'saved', value: worker } });
    },
  };
}

async function withSample(page: Page, website: string, path: string, run: (rig: Awaited<ReturnType<typeof sampleServer>>) => Promise<void>) {
  const web = await serveWebsite(website);
  try {
    const rig = await sampleServer(web.origin);
    try {
      await page.route('**/*', (route) => [web.origin, rig.server.origin].includes(new URL(route.request().url()).origin) ? route.continue() : route.abort());
      await page.addInitScript((address) => localStorage.setItem('lgtm:server', address), rig.server.origin);
      await page.goto(web.origin + '/#' + path);
      await rig.snapshots();
      await run(rig);
    } finally { await rig.server.stop(); }
  } finally { await web.stop(); }
}

test.use({ ignoreHTTPSErrors: true });

test('The chat page and the bell show the dialog at which an interactive agent waits', async ({ page, website }, info) => {
  test.skip(info.project.name === 'phone', 'The phone hides the conversation behind a button; the desktop run checks the page head.');
  await withSample(page, website, `/p/${project.id}/conversation/${dialogWorker.id}`, async (rig) => {
    const head = page.locator('.chat-head');
    const shown = head.getByRole('status').filter({ hasText: statement });
    const terminal = head.getByRole('button', { name: 'Open terminal', ...exact });
    await expect(shown).toBeVisible();
    await expect(terminal).toBeVisible();
    const [above, button] = [await shown.boundingBox(), await terminal.boundingBox()];
    expect(above!.y + above!.height, 'The statement stands above the button to the terminal.').toBeLessThanOrEqual(button!.y + 1);

    const bell = page.locator('.topbar button.bell');
    await expect(bell).toHaveAccessibleName('1 open request');
    await bell.click();
    await expect(page.getByRole('menuitem', { name: `Builder 1: ${statement}` })).toHaveCount(1);
    await page.keyboard.press('Escape');

    rig.closeDialog();
    await expect(shown).toHaveCount(0);
    await expect(terminal).toBeVisible();
    await expect(bell).toHaveAccessibleName('No open requests');
  });
});

test('The agents list shows an agent that waits at a dialog as waiting for input', async ({ page, website }) => {
  await withSample(page, website, `/p/${project.id}/agents`, async (rig) => {
    const waiting = page.getByRole('region', { name: 'Waiting for input' });
    await expect(waiting.getByRole('link', { name: dialogWorker.name, ...exact })).toBeVisible();
    await expect(waiting.getByText(statement.replaceAll(' · ', '\n').split('\n')[0]!)).toBeVisible();

    rig.closeDialog();
    await expect(waiting.getByRole('link', { name: dialogWorker.name, ...exact })).toHaveCount(0);
    await expect(page.getByRole('region', { name: 'Working' }).getByRole('link', { name: dialogWorker.name, ...exact })).toBeVisible();
  });
});
