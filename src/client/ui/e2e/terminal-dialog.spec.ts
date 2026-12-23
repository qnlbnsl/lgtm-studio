import { WEB_CONTRACT } from '@lgtm/api/revision';
import { create, type MessageInitShape } from '@bufbuild/protobuf';
import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import { createClient, createRouterTransport } from '@connectrpc/connect';
import { AgentFailureReason, AgentRole, AgentSchema, AgentService, AgentState, type Agent } from '@lgtm/api/agents';
import { RunnerService } from '@lgtm/api/runners';
import { ProjectKind } from '@lgtm/api/projects';
import { RequestAction, RequestState, type RequestSchema } from '@lgtm/api/requests';
import { SessionService } from '@lgtm/api/session';
import { createEngine } from '@lgtm/mock-server/engine';
import { expect, type Page } from '@playwright/test';
import { interactiveSample, interactiveServices, registerInteractiveSample } from '../../../mock-server/src/interactive';
import { controlledAgentWatch, serveAgentServer } from './support/agent-server';
import { untilAborted } from './support/final-gaps-pages';
import { serveWebsite, test } from './support/repository-server';

// Issue 1931, rule 18 of the interactive parity design of 2026-12-04: an agent whose program waits at a dialog in its
// terminal waits for the owner. The sample's builder waits at a dialog, and the server's record carries its text.

const statement = 'Do you trust the files in this folder? · ❯ 1. Yes, proceed · 2. No, exit';
const exact = { exact: true };

interface Variant {
  /** The project is the repository's own project, and its lead is the repository agent. */
  repositoryProject?: boolean;
  /** The open requests of the lead. */
  requests?: MessageInitShape<typeof RequestSchema>[];
  /** The builder leads a team of its own, which the End result lists. */
  teamLead?: boolean;
  /** The project lead waits at a dialog as well. */
  leadDialog?: boolean;
  /** The builder ended with an error before it started. */
  workerFailed?: boolean;
}

const dialogTeam = { id: 'dialog-team', name: 'Dialog team' };

function sampleOf(variant: Variant) {
  let sample = interactiveSample();
  if (variant.repositoryProject) {
    sample = { ...sample, project: { ...sample.project, kind: ProjectKind.REPOSITORY }, lead: { ...sample.lead, role: AgentRole.REPOSITORY_AGENT } };
  }
  if (variant.leadDialog) {
    sample = { ...sample, lead: { ...sample.lead, terminalDialog: sample.dialogWorker.terminalDialog, terminalDialogSince: sample.dialogWorker.terminalDialogSince } };
  }
  if (variant.teamLead) sample = { ...sample, dialogWorker: { ...sample.dialogWorker, role: AgentRole.TEAM_LEAD, teamId: dialogTeam.id } };
  if (variant.workerFailed) {
    const { terminalDialog: _text, terminalDialogSince: _since, ...worker } = sample.dialogWorker;
    sample = { ...sample, dialogWorker: { ...worker, state: AgentState.FAILED, failure: { reason: AgentFailureReason.START_TIMED_OUT, beforeStart: true } } };
  }
  return sample;
}

async function sampleServer(pageOrigin: string, variant: Variant) {
  const sample = sampleOf(variant);
  let worker: Agent = create(AgentSchema, sample.dialogWorker);
  const agents = controlledAgentWatch(AgentService.method.watchAgents);
  const server = await serveAgentServer({ pageOrigin, tls: true, routes(router) {
    router.rpc(SessionService.method.getServer, () => ({ product: 'lgtm-studio', contract: WEB_CONTRACT, signedIn: true, services: interactiveServices }));
    router.rpc(RunnerService.method.watchRunners, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { runners: [sample.machine] } } };
      await untilAborted(signal);
    });
    agents.register(router);
    registerInteractiveSample(router, sample, { agents: false, requests: variant.requests ?? [],
      teams: variant.teamLead ? [{ ...dialogTeam, projectId: sample.project.id, leadAgentId: sample.dialogWorker.id }] : [] });
  } });
  return {
    server, sample,
    async snapshots() {
      await expect.poll(() => agents.attempts.at(-1)).toBeTruthy();
      agents.attempts.at(-1)!.send({ change: { case: 'all', value: { agents: [create(AgentSchema, sample.lead), worker] } } });
    },
    // The dialog closes: the server's record no longer carries it.
    closeDialog() {
      worker = { ...worker, terminalDialog: undefined, terminalDialogSince: undefined };
      agents.attempts.at(-1)!.send({ change: { case: 'saved', value: worker } });
    },
  };
}

async function withSample(page: Page, website: string, path: (sample: ReturnType<typeof interactiveSample>) => string,
  run: (rig: Awaited<ReturnType<typeof sampleServer>>) => Promise<void>, variant: Variant = {}) {
  const web = await serveWebsite(website);
  try {
    const rig = await sampleServer(web.origin, variant);
    try {
      await page.route('**/*', (route) => [web.origin, rig.server.origin].includes(new URL(route.request().url()).origin) ? route.continue() : route.abort());
      await page.addInitScript((address) => localStorage.setItem('lgtm:server', address), rig.server.origin);
      await page.goto(web.origin + '/#' + path(rig.sample));
      await rig.snapshots();
      await run(rig);
    } finally { await rig.server.stop(); }
  } finally { await web.stop(); }
}

test.use({ ignoreHTTPSErrors: true });

test('The chat page and the bell show the dialog at which an interactive agent waits', async ({ page, website }, info) => {
  test.skip(info.project.name === 'phone', 'The phone hides the conversation behind a button; the desktop run checks the page head.');
  await withSample(page, website, ({ project, dialogWorker }) => `/p/${project.id}/conversation/${dialogWorker.id}`, async (rig) => {
    const head = page.locator('.chat-head');
    const shown = head.getByRole('status').filter({ hasText: statement });
    const terminal = head.getByRole('button', { name: 'Open terminal', ...exact });
    await expect(shown).toBeVisible();
    await expect(terminal).toBeVisible();
    const [above, button] = [await shown.boundingBox(), await terminal.boundingBox()];
    expect(above!.y + above!.height, 'The statement stands above the button to the terminal.').toBeLessThanOrEqual(button!.y + 1);
    // The status bar names the state as the roster does (review round 1, finding 7).
    await expect(page.locator('[data-agent-activity] .warn-text', { hasText: /^Question$/ })).toBeVisible();

    const bell = page.locator('.topbar button.bell');
    await expect(bell).toHaveAccessibleName('1 · 1 open request');
    await bell.click();
    await expect(page.getByRole('menuitem', { name: `Builder 1: ${statement}` })).toHaveCount(1);
    await page.keyboard.press('Escape');

    rig.closeDialog();
    await expect(shown).toHaveCount(0);
    await expect(terminal).toBeVisible();
    await expect(bell).toHaveAccessibleName('No open requests');
    await expect(page.locator('[data-agent-activity] .warn-text', { hasText: /^Question$/ })).toHaveCount(0);
  });
});

test('The agents list shows an agent that waits at a dialog as waiting for input', async ({ page, website }) => {
  await withSample(page, website, ({ project }) => `/p/${project.id}/agents`, async (rig) => {
    const name = rig.sample.dialogWorker.name;
    const waiting = page.getByRole('region', { name: 'Waiting for input' });
    await expect(waiting.getByRole('link', { name, ...exact })).toBeVisible();
    await expect(waiting.getByText(statement.split(' · ')[0]!)).toBeVisible();

    rig.closeDialog();
    await expect(waiting.getByRole('link', { name, ...exact })).toHaveCount(0);
    await expect(page.getByRole('region', { name: 'Working' }).getByRole('link', { name, ...exact })).toBeVisible();
  });
});

// Review round 1, finding 7: the project tree and the team's table show the worker at its dialog as the roster does.
test('The project tree and the team table show a worker at a dialog as a question', async ({ page, website }, info) => {
  test.skip(info.project.name === 'phone', 'The phone hides the project tree; the desktop run checks it.');
  await withSample(page, website, ({ project, lead }) => `/p/${project.id}/team/${lead.id}`, async (rig) => {
    const name = rig.sample.dialogWorker.name;
    await page.getByRole('button', { name: `Expand ${rig.sample.repository.name}`, ...exact }).click();
    const folded = page.getByRole('button', { name: `Expand ${rig.sample.project.name}`, ...exact });
    if (await folded.isVisible()) await folded.click();
    const tree = page.locator('.tree-row.agent', { hasText: name }).locator('.state');
    const cell = page.getByRole('table', { name: 'Agents of the team' }).getByRole('row', { name: new RegExp(name) }).getByRole('cell').nth(1);
    await expect(tree).toHaveText('Question');
    await expect(cell).toHaveText('Question');

    rig.closeDialog();
    await expect(tree).not.toHaveText('Question');
    await expect(cell).not.toHaveText('Question');
  });
});

// Review round 1, finding 8: the bell's entry of a worker in a repository's own project opens that worker's terminal on
// the repository's page.
test('The bell entry of a repository worker opens its terminal', async ({ page, website }, info) => {
  test.skip(info.project.name === 'phone', 'The phone keeps the terminal panel closed; the desktop run checks it.');
  await withSample(page, website, () => '/home', async (rig) => {
    const { repository, dialogWorker } = rig.sample;
    const bell = page.locator('.topbar button.bell');
    await bell.click();
    await page.getByRole('menuitem', { name: `${dialogWorker.name}: ${statement}` }).click();
    await expect(page).toHaveURL(new RegExp(`#/r/${repository.id}$`));
    await expect(page.getByRole('tab', { name: dialogWorker.name })).toHaveAttribute('aria-selected', 'true');
  }, { repositoryProject: true });
});

// Review round 1, finding 9: the requests keep their cap of six and the Home link, and the dialog stays selectable.
test('The bell keeps a dialog selectable beside its cap of requests', async ({ page, website }) => {
  const sample = interactiveSample();
  const requests = Array.from({ length: 7 }, (_, i) => ({
    id: `req-${i}`, agentId: sample.lead.id, projectId: sample.project.id, runnerId: sample.machine.id, turn: 1n, state: RequestState.OPEN,
    askedAt: timestampFromMs(Date.now() - (30 + i) * 60_000), threadItem: BigInt(i + 1),
    body: { case: 'permission' as const, value: { action: RequestAction.EXECUTE, title: `Run step ${i}`, subject: { case: 'command' as const, value: `make step-${i}` }, folder: '/fixture/interactive' } },
  }));
  await withSample(page, website, () => '/home', async (rig) => {
    const bell = page.locator('.topbar button.bell');
    await expect(bell).toHaveAccessibleName('8 · 8 open requests');
    await bell.click();
    await expect(page.getByRole('menuitem', { name: `${rig.sample.dialogWorker.name}: ${statement}` })).toHaveCount(1);
    await expect(page.getByRole('menuitem', { name: /^Permission|^Approval/ })).toHaveCount(6);
    await expect(page.getByRole('menuitem', { name: 'View all 7' })).toHaveCount(1);
  }, { requests });
});

// Review round 1, finding 10: the mock server serves the sample's builder at its dialog through its own registration.
test('The mock server serves the sample builder at its dialog', async () => {
  const transport = createRouterTransport(createEngine({ inPage: true, signedIn: true, pace: 0, interactive: true }).routes);
  const server = await createClient(SessionService, transport).getServer({});
  expect(server.services).toEqual(expect.arrayContaining([AgentService.typeName]));
  const controller = new AbortController();
  try {
    const watch = createClient(AgentService, transport).watchAgents({}, { signal: controller.signal })[Symbol.asyncIterator]();
    const first = (await watch.next()).value?.change;
    const builder = first?.case === 'all' ? first.value.agents.find((agent) => agent.id === 'interactive-builder') : undefined;
    expect(builder?.terminalDialog).toContain('Do you trust the files in this folder?');
  } finally { controller.abort(); }
  const plain = createClient(SessionService, createRouterTransport(createEngine({ inPage: true, signedIn: true, pace: 0 }).routes));
  expect((await plain.getServer({})).services).not.toContain(AgentService.typeName);
});

// Review round 2, finding 6: the command center's Workers and the End result's teams show a worker at a dialog as the
// roster does, and the repository's command center shows its project lead's dialog on the lead's tag.
test('The command center shows a worker at a dialog as a question', async ({ page, website }) => {
  await withSample(page, website, ({ project }) => `/p/${project.id}/center`, async (rig) => {
    const row = page.getByRole('region', { name: 'Workers', ...exact }).getByRole('listitem').filter({ hasText: rig.sample.dialogWorker.name });
    await expect(row.locator('.warn-text', { hasText: /^Question$/ })).toBeVisible();
    rig.closeDialog();
    await expect(row.getByText('Working', exact)).toBeVisible();
    await expect(row.locator('.warn-text')).toHaveCount(0);
  });
});

test('The End result shows a team lead at a dialog as a question', async ({ page, website }) => {
  await withSample(page, website, ({ project }) => `/p/${project.id}/end-result`, async (rig) => {
    const row = page.getByRole('list', { name: 'Teams' }).getByRole('listitem').filter({ hasText: dialogTeam.name });
    await expect(row.locator('.warn-text', { hasText: /^Question$/ })).toBeVisible();
    rig.closeDialog();
    await expect(row.getByText('Working', exact)).toBeVisible();
  }, { teamLead: true });
});

test('The repository command center shows a project lead at a dialog as a question', async ({ page, website }) => {
  await withSample(page, website, ({ repository }) => `/r/${repository.id}/center`, async (rig) => {
    const row = page.locator('.cc-row', { hasText: rig.sample.project.name });
    await expect(row.locator('.tag.warn-text', { hasText: /^Question$/ })).toBeVisible();
  }, { leadDialog: true });
});

// Review round 2, finding 10: a worker that ended with an error errored, in the tree, the team's table and the chat header.
test('A worker that ended with an error shows as errored', async ({ page, website }, info) => {
  test.skip(info.project.name === 'phone', 'The phone hides the project tree; the desktop run checks it.');
  await withSample(page, website, ({ project, lead }) => `/p/${project.id}/team/${lead.id}`, async (rig) => {
    const name = rig.sample.dialogWorker.name;
    await page.getByRole('button', { name: `Expand ${rig.sample.repository.name}`, ...exact }).click();
    const folded = page.getByRole('button', { name: `Expand ${rig.sample.project.name}`, ...exact });
    if (await folded.isVisible()) await folded.click();
    await expect(page.locator('.tree-row.agent', { hasText: name }).locator('.state')).toHaveText('Errored');
    await expect(page.getByRole('table', { name: 'Agents of the team' }).getByRole('row', { name: new RegExp(name) }).getByRole('cell').nth(1)).toHaveText('Errored');
    await page.evaluate((path) => { location.hash = path; }, `#/p/${rig.sample.project.id}/conversation/${rig.sample.dialogWorker.id}`);
    await expect(page.locator('[data-agent-activity]').getByText('Errored', exact)).toBeVisible();
    await expect(page.getByText('Failed', exact)).toHaveCount(0);
  }, { workerFailed: true });
});
