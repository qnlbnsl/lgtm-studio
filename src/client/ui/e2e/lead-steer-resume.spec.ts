// Item W6-1 of sprint 6: a message sent while the lead works, "Resume" on a stopped or failed lead, and the new sentences.
import { WEB_CONTRACT } from '@lgtm/api/revision';
import type { MessageInitShape } from '@bufbuild/protobuf';
import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import { Code, ConnectError } from '@connectrpc/connect';
import {
  AgentFailureReason, AgentRole, AgentService, AgentState, ThreadItemKind, ThreadNoteKind,
  type AgentSchema, type ThreadItemSchema,
} from '@lgtm/api/agents';
import { RunnerService, RunnerState } from '@lgtm/api/runners';
import { ProjectService } from '@lgtm/api/projects';
import { SessionService } from '@lgtm/api/session';
import { expect, type Page } from '@playwright/test';
import { controlledAgentUnary, controlledAgentWatch, serveAgentServer } from './support/agent-server';
import { serveWebsite, test } from './support/repository-server';

type Agent = MessageInitShape<typeof AgentSchema>;
type Item = MessageInitShape<typeof ThreadItemSchema>;
const exact = { exact: true };
const machine = { id: 'resume-machine', name: 'Resume machine', state: RunnerState.ONLINE, agentLimit: 3 };
const folder = { id: 'resume-folder', runnerId: machine.id, resolvedPath: '/fixture/resume' };
const repository = { id: 'resume-repository', name: 'Resume repository', mainBranch: 'main', folders: [folder] };
const project = {
  id: 'resume-project', name: 'Resume project', goal: 'Keep the goal of the resumed lead.',
  leadAgentId: 'resume-lead', repositoryId: repository.id, folderId: folder.id, runnerId: machine.id,
};
const lead = {
  id: project.leadAgentId, name: 'Resume lead', role: AgentRole.PROJECT_LEAD, projectId: project.id,
  runnerId: machine.id, harness: 'claude', holdsFolder: false,
  startedAt: timestampFromMs(Date.UTC(2026, 10, 30, 12)),
};
const choice = {
  id: 'resume-claude', runnerId: machine.id, harness: lead.harness,
  result: { case: 'description', value: { signedIn: true } } as const,
};

const working = (threadRevision: bigint, activeTurn: bigint): Agent =>
  ({ ...lead, holdsFolder: true, state: AgentState.WORKING, threadRevision, activeTurn });
const stopped = (threadRevision: bigint, canResume = true): Agent =>
  ({ ...lead, state: AgentState.STOPPED, threadRevision, canResume });
const text = (number: bigint, turn: bigint, threadRevision: bigint, kind: ThreadItemKind, value: string): Item =>
  ({ number, turn, threadRevision, kind, content: { case: 'text', value } });
const note = (number: bigint, turn: bigint, threadRevision: bigint, kind: ThreadNoteKind): Item =>
  ({ number, turn, threadRevision, kind: ThreadItemKind.NOTE, content: { case: 'note', value: { kind } } });
const goal = text(1n, 1n, 1n, ThreadItemKind.USER, project.goal);
const firstAnswer = text(2n, 1n, 2n, ThreadItemKind.AGENT, 'The first answer of the lead.');

async function servePeer(pageOrigin: string) {
  const clients = controlledAgentWatch(RunnerService.method.watchRunners);
  const repositories = controlledAgentWatch(ProjectService.method.watchRepositories);
  const projects = controlledAgentWatch(ProjectService.method.watchProjects);
  const agents = controlledAgentWatch(AgentService.method.watchAgents);
  const thread = controlledAgentWatch(AgentService.method.watchThread);
  const send = controlledAgentUnary(AgentService.method.sendMessage);
  const resume = controlledAgentUnary(AgentService.method.resumeAgent);
  let choicesClosed = 0;
  const server = await serveAgentServer({
    pageOrigin,
    routes(router) {
      router.rpc(SessionService.method.getServer, () => ({
        product: 'lgtm-studio', contract: WEB_CONTRACT, signedIn: true, services: [ProjectService.typeName, AgentService.typeName],
      }));
      for (const endpoint of [clients, repositories, projects, agents, thread, send, resume]) endpoint.register(router);
      // The choice watch ends at once, so a browser's six connections leave one free for the writes beside the thread.
      router.rpc(AgentService.method.watchHarnessChoices, async function* () {
        yield { change: { case: 'all', value: { choices: [choice] } } };
        choicesClosed++;
      });
    },
  });
  return { origin: server.origin, close: server.stop, clients, repositories, projects, agents, thread, send, resume,
    choicesClosed: () => choicesClosed };
}

type Peer = Awaited<ReturnType<typeof servePeer>>;
const resumeTest = test.extend<{ peer: Peer }>({
  peer: async ({ page, website }, use) => {
    const web = await serveWebsite(website);
    const peer = await servePeer(web.origin);
    const allowed = new Set([web.origin, peer.origin]);
    await page.route('**/*', (route) => allowed.has(new URL(route.request().url()).origin) ? route.continue() : route.abort());
    try {
      await page.goto(web.origin);
      await page.evaluate((origin) => localStorage.setItem('lgtm:server', origin), peer.origin);
      await page.goto(web.origin + '/?visit=1#/p/' + project.id + '/end-result');
      await expect.poll(() => page.evaluate(() => Boolean(window.lgtm))).toBe(true);
      await use(peer);
    } finally {
      await Promise.all([peer.close(), web.stop()]);
    }
  },
});

const region = (page: Page) => page.getByRole('region', { name: lead.name, ...exact });
const toggle = (page: Page) => page.getByRole('button', { name: /^(Show|Hide) the conversation with the project lead$/i });
const box = (page: Page) => region(page).getByRole('textbox', { name: 'Message', ...exact });
const sendButton = (page: Page) => region(page).getByRole('button', { name: 'Send', ...exact });
const cancelButton = (page: Page) => region(page).getByRole('button', { name: 'Stop this reply', ...exact });
const resumeButton = (page: Page) => region(page).getByRole('button', { name: 'Resume', ...exact });

function saveAgent(peer: Peer, agent: Agent, snapshot = false) {
  peer.agents.attempts[0]!.send(snapshot
    ? { change: { case: 'all', value: { agents: [agent] } } }
    : { change: { case: 'saved', value: agent } });
}

function saveMachine(peer: Peer, state: RunnerState) {
  peer.clients.attempts[0]!.send({ change: { case: 'saved', value: { ...machine, state } } });
}

let order = 600n;
function saveItem(peer: Peer, item: Item) {
  peer.thread.attempts.at(-1)!.send({ change: { case: 'saved', value: item }, position: { value: order++ } });
}

/** Seeds the records, shows the lead's column and answers its thread watch with `items`. */
async function openLead(page: Page, peer: Peer, agent: Agent, items: Item[]) {
  await expect.poll(() => [peer.clients, peer.repositories, peer.projects, peer.agents].map(({ attempts }) => attempts.length),
    { message: 'The browser opened the four workspace watches.' }).toEqual([1, 1, 1, 1]);
  await expect.poll(() => peer.choicesClosed()).toBeGreaterThan(0);
  peer.clients.attempts[0]!.send({ change: { case: 'all', value: { runners: [machine] } } });
  peer.repositories.attempts[0]!.send({ change: { case: 'all', value: { repositories: [repository] } } });
  peer.projects.attempts[0]!.send({ change: { case: 'all', value: { projects: [project] } } });
  saveAgent(peer, agent, true);
  await expect(toggle(page)).toBeVisible();
  if (await toggle(page).getAttribute('aria-pressed') === 'false') await toggle(page).click();
  await expect(region(page)).toBeVisible();
  await expect.poll(() => peer.thread.calls.length, { message: 'The shown lead opened its thread watch.' }).toBe(1);
  peer.thread.attempts[0]!.send({ change: { case: 'all', value: { threadRevision: agent.threadRevision!, items } }, position: { value: 500n } });
}

async function call<T>(calls: readonly T[], index: number, label: string): Promise<T> {
  await expect.poll(() => calls.length, { message: label }).toBeGreaterThan(index);
  return calls[index]!;
}

resumeTest('a message sent while the lead works joins its running turn', async ({ page, peer }) => {
  await openLead(page, peer, working(2n, 1n), [goal]);
  await expect(cancelButton(page)).toBeEnabled();

  await box(page).fill('Also read the tests.');
  await expect(sendButton(page), 'Send stays on while the lead works.').toBeEnabled();
  await expect(cancelButton(page), 'Stop this reply stays beside Send.').toBeVisible();
  await box(page).press('Enter');
  const sent = await call(peer.send.calls, 0, 'SendMessage during the turn');
  await expect(region(page).locator('[data-agent-activity]')).toContainText('Sending…');
  expect(sent.body).toMatchObject({ agentId: lead.id, text: 'Also read the tests.' });
  expect(sent.requestKey).toMatch(/\S/);
  expect(sent.reply({ turn: 1n, item: 2n })).toBe(true);
  await expect(box(page), 'The accepted message leaves the box.').toHaveValue('');

  saveItem(peer, text(2n, 1n, 3n, ThreadItemKind.USER, 'Also read the tests.'));
  await expect(region(page).getByText('Also read the tests.', exact)).toBeVisible();

  await box(page).fill('One more thing.');
  await expect(sendButton(page), 'A second message may join the same turn.').toBeEnabled();
  await sendButton(page).click();
  const second = await call(peer.send.calls, 1, 'A second SendMessage during the same turn');
  expect(second.body.text).toBe('One more thing.');
  expect(second.requestKey).not.toBe(sent.requestKey);
  expect(second.refuse(new ConnectError('Earlier messages have not reached the agent yet.', Code.FailedPrecondition))).toBe(true);
  await expect(page.getByText('Earlier messages have not reached the agent yet.', exact).last()).toBeVisible();
  await expect(box(page), 'A refused message stays in the box.').toHaveValue('One more thing.');
});

resumeTest('Resume continues a stopped lead with the text of the box, and without a message', async ({ page, peer }) => {
  await openLead(page, peer, stopped(3n), [goal, firstAnswer, note(3n, 1n, 3n, ThreadNoteKind.AGENT_STOPPED)]);
  await expect(region(page).getByText(lead.name + ' is stopped.', exact)).toBeVisible();
  await expect(resumeButton(page)).toBeEnabled();

  await box(page).fill('Carry on with the tests.');
  await resumeButton(page).click();
  const first = await call(peer.resume.calls, 0, 'ResumeAgent with the text of the box');
  await expect(region(page).locator('[data-agent-activity]')).toContainText('Starting');
  expect(first.body).toMatchObject({ agentId: lead.id, text: 'Carry on with the tests.' });
  expect(first.requestKey).toMatch(/\S/);
  expect(first.reply({ turn: 5n })).toBe(true);
  await expect(box(page), 'The accepted message leaves the box.').toHaveValue('');
  await expect(resumeButton(page), 'Resume stays off until the watch shows the resumed lead.').toBeDisabled();

  saveAgent(peer, { ...lead, state: AgentState.STARTING, threadRevision: 5n });
  saveItem(peer, note(4n, 3n, 4n, ThreadNoteKind.AGENT_RESUMED));
  saveItem(peer, text(5n, 5n, 5n, ThreadItemKind.USER, 'Carry on with the tests.'));
  await expect(region(page).getByText('The agent was resumed.', exact)).toBeVisible();
  await expect(resumeButton(page)).toHaveCount(0);

  saveAgent(peer, stopped(7n));
  saveItem(peer, note(6n, 5n, 7n, ThreadNoteKind.AGENT_STOPPED));
  await expect(resumeButton(page), 'A later stop offers Resume again.').toBeEnabled();
  await resumeButton(page).click();
  const second = await call(peer.resume.calls, 1, 'ResumeAgent with an empty box');
  expect(second.body.agentId).toBe(lead.id);
  expect(second.body.text, 'An empty box sends no message, so the server stores its carry-on message.').toBeUndefined();
  expect(second.requestKey).not.toBe(first.requestKey);
});

resumeTest('the owner reads why a stopped lead cannot resume on a full machine, and keeps the message', async ({ page, peer }) => {
  await openLead(page, peer, stopped(3n), [goal, firstAnswer, note(3n, 1n, 3n, ThreadNoteKind.AGENT_STOPPED)]);
  await box(page).fill('How did you do it?');
  await resumeButton(page).click();
  const first = await call(peer.resume.calls, 0, 'ResumeAgent on the full machine');
  const full = 'The machine has reached its agent limit.';
  expect(first.refuse(new ConnectError(full, Code.FailedPrecondition))).toBe(true);
  await expect(page.getByText(full, exact).last()).toBeVisible();
  await expect(box(page)).toHaveValue('How did you do it?');
  await expect(resumeButton(page)).toBeEnabled();
  await resumeButton(page).click();
  const second = await call(peer.resume.calls, 1, 'ResumeAgent after a place is free');
  expect(second.body).toMatchObject({ agentId: lead.id, text: 'How did you do it?' });
  expect(second.reply({ turn: 5n })).toBe(true);
  await expect(box(page)).toHaveValue('');
});

resumeTest('Repair and resume is available only for a failed managed checkout', async ({ page, peer }) => {
  const { startedAt: _started, ...unstarted } = lead;
  const failed: Agent = {
    ...unstarted, state: AgentState.FAILED, threadRevision: 2n, canResume: true,
    failure: { beforeStart: true, reason: AgentFailureReason.FOLDER_CHANGED },
  };
  await openLead(page, peer, failed, [goal]);
  await expect(resumeButton(page)).toBeEnabled();
  const repair = region(page).getByRole('button', { name: 'Repair and resume', exact: true });
  await expect(repair).toHaveCount(0);
  saveAgent(peer, { ...failed, branch: 'lgtm/test', worktreePath: '/worktrees/test' });
  await expect(region(page).getByText(/restore a missing Git registration/)).toBeVisible();
  await expect(repair).toBeEnabled();
  saveMachine(peer, RunnerState.OFFLINE);
  await expect(repair).toBeDisabled();
  saveMachine(peer, RunnerState.ONLINE);
  await repair.click();
  const first = await call(peer.resume.calls, 0, 'ResumeAgent for the managed checkout');
  expect(first.body.agentId).toBe(lead.id);
  expect(first.body.text).toBeUndefined();
  expect(first.reply({ turn: 3n })).toBe(true);
  await expect(repair).toBeDisabled();
});

resumeTest('A withdrawn model is visible before anyone tries Resume', async ({ page, peer }) => {
  const crashed: Agent = {
    ...lead, state: AgentState.FAILED, threadRevision: 2n,
    failure: { beforeStart: false, reason: AgentFailureReason.PROCESS_ENDED },
  };
  await openLead(page, peer, crashed, [goal, note(2n, 1n, 2n, ThreadNoteKind.AGENT_FAILED)]);
  saveAgent(peer, { ...crashed, failure: { beforeStart: false, reason: AgentFailureReason.MODEL_UNAVAILABLE } });
  await expect(region(page).getByText('The saved model assignment is no longer available.', exact)).toBeVisible();
  expect(peer.resume.calls).toHaveLength(0);
});

resumeTest('Resume waits for the server and the machine, and names a missing session', async ({ page, peer }) => {
  const { startedAt: _started, ...unstarted } = lead;
  const signedOut: Agent = {
    ...unstarted, state: AgentState.FAILED, threadRevision: 2n, canResume: false, resumeOpensNewSession: true,
    failure: { beforeStart: true, reason: AgentFailureReason.SIGNED_OUT },
  };
  await openLead(page, peer, signedOut, [goal]);
  await expect(region(page).getByText(lead.name + ' errored while starting.', exact)).toBeVisible();
  await expect(resumeButton(page), 'Resume is off while the server would refuse it.').toBeDisabled();

  saveAgent(peer, { ...signedOut, canResume: true });
  await expect(resumeButton(page), 'Resume opens once the harness is signed in.').toBeEnabled();
  saveMachine(peer, RunnerState.OFFLINE);
  await expect(resumeButton(page), 'Resume is off while the machine is offline.').toBeDisabled();
  saveMachine(peer, RunnerState.ONLINE);
  await expect(resumeButton(page)).toBeEnabled();

  saveAgent(peer, {
    ...lead, state: AgentState.FAILED, threadRevision: 3n, canResume: true, resumeOpensNewSession: true,
    failure: { beforeStart: false, reason: AgentFailureReason.SESSION_MISSING },
  });
  // The column shows a record once the thread holds the items of its revision.
  saveItem(peer, note(2n, 1n, 3n, ThreadNoteKind.AGENT_FAILED));
  await expect(region(page).getByText(
    'The harness could not find the saved conversation. Resume opens a new session with the original goal.', exact)).toBeVisible();

  await box(page).fill('Start over from the goal.');
  await resumeButton(page).click();
  const refused = await call(peer.resume.calls, 0, 'ResumeAgent of the lead without its session');
  expect(refused.body).toMatchObject({ agentId: lead.id, text: 'Start over from the goal.' });
  expect(refused.refuse(new ConnectError('The harness is not signed in on the machine.', Code.FailedPrecondition))).toBe(true);
  await expect(page.getByText('The harness is not signed in on the machine.', exact).last()).toBeVisible();
  await expect(box(page), 'A refused resume keeps the box.').toHaveValue('Start over from the goal.');
  await expect(resumeButton(page), 'A refused resume may be tried again.').toBeEnabled();
});

resumeTest('a resume retried after a lost reply waits for the machine and belongs to the stop it was sent for', async ({ page, peer }) => {
  await openLead(page, peer, stopped(3n), [goal, firstAnswer, note(3n, 1n, 3n, ThreadNoteKind.AGENT_STOPPED)]);
  await expect(region(page).getByText('Resume continues from its last turn.', exact), 'A stopped lead continues its session.')
    .toBeVisible();
  await box(page).fill('Carry on after the lost reply.');
  await resumeButton(page).click();
  const lost = await call(peer.resume.calls, 0, 'The first ResumeAgent');
  expect(lost.refuse(new ConnectError('The fixture lost the reply.', Code.DeadlineExceeded))).toBe(true);
  await expect(box(page), 'A resume without an answer keeps the box.').toHaveValue('Carry on after the lost reply.');
  await expect(resumeButton(page), 'The same resume may be sent again.').toBeEnabled();

  saveMachine(peer, RunnerState.OFFLINE);
  await expect(resumeButton(page), 'A retry is off while the machine is offline.').toBeDisabled();
  saveMachine(peer, RunnerState.ONLINE);
  await expect(resumeButton(page)).toBeEnabled();
  saveAgent(peer, stopped(3n, false));
  await expect(resumeButton(page), 'A retry is off while the server would refuse a resume.').toBeDisabled();
  saveAgent(peer, stopped(3n));
  await resumeButton(page).click();
  const retry = await call(peer.resume.calls, 1, 'The retry of the same resume');
  expect(retry.requestKey, 'A retry for the same stop keeps its key.').toBe(lost.requestKey);
  expect(retry.refuse(new ConnectError('The fixture lost the reply again.', Code.DeadlineExceeded))).toBe(true);
  await expect(resumeButton(page)).toBeEnabled();

  // Another tab resumes the lead, and it stops again: the box's text now resumes the newer stop under a new key.
  saveAgent(peer, { ...lead, state: AgentState.STARTING, threadRevision: 5n });
  saveItem(peer, note(4n, 3n, 4n, ThreadNoteKind.AGENT_RESUMED));
  saveItem(peer, text(5n, 5n, 5n, ThreadItemKind.USER, 'Carry on from the other tab.'));
  await expect(resumeButton(page)).toHaveCount(0);
  saveAgent(peer, stopped(7n));
  saveItem(peer, note(6n, 5n, 7n, ThreadNoteKind.AGENT_STOPPED));
  await expect(resumeButton(page)).toBeEnabled();
  await expect(box(page)).toHaveValue('Carry on after the lost reply.');
  await resumeButton(page).click();
  const fresh = await call(peer.resume.calls, 2, 'ResumeAgent for the newer stop');
  expect(fresh.body).toMatchObject({ agentId: lead.id, text: 'Carry on after the lost reply.' });
  expect(fresh.requestKey, 'The newer stop gets a new key, not the earlier start receipt.').not.toBe(lost.requestKey);
});
