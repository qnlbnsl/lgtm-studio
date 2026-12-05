import { create } from '@bufbuild/protobuf';
import { Code, ConnectError, type HandlerContext } from '@connectrpc/connect';
import { AgentSchema, AgentService, AgentState, RunModeChangeState } from '@lgtm/api/agents';
import { FileService } from '@lgtm/api/checkouts';
import { ClientService } from '@lgtm/api/clients';
import { HarnessSettingsService, InteractiveSupport, RunMode, type HarnessSettings } from '@lgtm/api/harness_settings';
import { ProjectService } from '@lgtm/api/projects';
import { SessionService } from '@lgtm/api/session';
import { TerminalService } from '@lgtm/api/terminals';
import { expect, type Page } from '@playwright/test';
import { interactiveSample } from '../../mock-server/src/interactive';
import { controlledAgentWatch, serveAgentServer } from './support/agent-server';
import { untilAborted } from './support/final-gaps-pages';
import { serveWebsite, test } from './support/repository-server';

const sample = interactiveSample();
const { repository, project, machine, otherMachine, choices, terminal } = sample;
const change = AgentService.method.changeAgentRunMode;
const button = (page: Page, name: string) => page.getByRole('button', { name, exact: true });

async function sampleServer(pageOrigin: string, initialMode: RunMode) {
  let agent = create(AgentSchema, { ...sample.lead, runMode: initialMode });
  let native = initialMode === RunMode.INTERACTIVE;
  let attachId = 0;
  const agents = controlledAgentWatch(AgentService.method.watchAgents);
  const terminals = controlledAgentWatch(TerminalService.method.watchTerminals);
  const handoffs: { key: string | null; agentId: string; mode: RunMode }[] = [];
  const input: string[] = [];
  const claims: string[] = [];
  const saves: HarnessSettings[] = [];
  let failTake = false;

  const publish = (runModeChange: RunModeChangeState, runMode = agent.runMode, state = agent.state) => {
    const runModeChangeCause = runModeChange === RunModeChangeState.FAILED ? 'The program did not become idle.' : undefined;
    agent = { ...agent, runModeChange, runModeChangeCause, runMode, state };
    agents.attempts.at(-1)?.send({ change: { case: 'saved', value: agent } });
  };
  const openNative = () => {
    native = true;
    terminals.attempts.at(-1)?.send({ change: { case: 'saved', value: terminal } });
  };

  const server = await serveAgentServer({ pageOrigin, tls: true, routes(router) {
    router.rpc(SessionService.method.getServer, () => ({
      product: 'lgtm-studio', contract: 1, signedIn: true,
      services: [ProjectService.typeName, AgentService.typeName, HarnessSettingsService.typeName, TerminalService.typeName, FileService.typeName],
    }));
    router.rpc(ClientService.method.watchClients, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { clients: [machine, otherMachine] } } };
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
    terminals.register(router);
    router.rpc(AgentService.method.watchHarnessChoices, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { choices } } };
      await untilAborted(signal);
    });
    router.rpc(AgentService.method.watchThread, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { threadRevision: 1n, items: [] } } };
      await untilAborted(signal);
    });
    router.rpc(FileService.method.listCheckouts, () => ({ checkouts: [sample.checkout] }));
    router.rpc(HarnessSettingsService.method.watchHarnessSettings, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { settings: [sample.settings] } } };
      await untilAborted(signal);
    });
    router.rpc(HarnessSettingsService.method.setHarnessSettings, ({ settings }, { requestHeader }) => {
      expect(requestHeader.get('Lgtm-Request-Key')).toBeTruthy();
      if (!settings) throw new ConnectError('Settings are required.', Code.InvalidArgument);
      saves.push(settings);
      return { settings: { ...settings, harnesses: settings.harnesses.map((entry) => ({
        ...entry, interactiveSupport: sample.settings.harnesses.find((item) => item.harness === entry.harness)?.interactiveSupport ?? InteractiveSupport.UNSPECIFIED,
      })) } };
    });
    router.rpc(change, (request, ctx) => {
      handoffs.push({ key: ctx.requestHeader.get('Lgtm-Request-Key'), agentId: request.agentId, mode: request.runMode });
      if (request.agentId !== agent.id) throw new ConnectError('The agent changed.', Code.FailedPrecondition);
      if (failTake) { failTake = false; throw new ConnectError('Fixture transport failed.', Code.Unavailable); }
      publish(RunModeChangeState.CHANGING);
      return {};
    });
    router.rpc(TerminalService.method.attachTerminal, async function* (_, { signal }) {
      yield { change: { case: 'attached', value: { attachId: 'attach-' + ++attachId } } };
      yield { change: { case: 'output', value: { data: new TextEncoder().encode('Sample harness conversation\r\n') } } };
      await untilAborted(signal);
    });
    router.rpc(TerminalService.method.takeOverTerminal, ({ attachId }) => {
      if (agent.runMode !== RunMode.INTERACTIVE) throw new ConnectError("The agent's terminal no longer takes keys.", Code.FailedPrecondition);
      claims.push(attachId);
      return {};
    });
    router.rpc(TerminalService.method.writeTerminal, ({ data }) => {
      input.push(new TextDecoder().decode(data));
      return {};
    });
    router.rpc(TerminalService.method.resizeTerminal, () => ({}));
  } });
  return { server, agents, terminals, handoffs, claims, input, saves, publish, openNative,
    failNextTake: () => { failTake = true; },
    async snapshots() {
      await expect.poll(() => agents.attempts.at(-1)).toBeTruthy();
      agents.attempts.at(-1)!.send({ change: { case: 'all', value: { agents: [agent] } } });
    },
    async terminalSnapshot() {
      await expect.poll(() => terminals.attempts.at(-1)).toBeTruthy();
      terminals.attempts.at(-1)!.send({ change: { case: 'all', value: { terminals: native ? [terminal] : [] } } });
    },
  };
}

async function withSample(page: Page, website: string, mode: RunMode, run: (rig: Awaited<ReturnType<typeof sampleServer>>, origin: string) => Promise<void>) {
  const web = await serveWebsite(website);
  try {
    const rig = await sampleServer(web.origin, mode);
    try {
      await page.route('**/*', (route) => [web.origin, rig.server.origin].includes(new URL(route.request().url()).origin) ? route.continue() : route.abort());
      await page.addInitScript((address) => localStorage.setItem('lgtm:server', address), rig.server.origin);
      await run(rig, web.origin);
    } finally { await rig.server.stop(); }
  } finally { await web.stop(); }
}

test.use({ ignoreHTTPSErrors: true });

test('Harness defaults offer Interactive only with reported support', async ({ page, website }) => {
  await withSample(page, website, RunMode.ACP, async (rig, origin) => {
    await page.goto(origin + '/#/harnesses');
    await rig.snapshots();
    const claude = page.getByRole('region', { name: 'Claude Code', exact: true });
    const codex = page.getByRole('region', { name: 'Codex', exact: true });
    const cursor = page.getByRole('region', { name: 'Cursor', exact: true });
    await expect(claude.getByRole('group', { name: 'Field machine' })).toContainText('This machine does not support Interactive.');
    await expect(codex.getByLabel('Run mode').locator('option', { hasText: 'Interactive' })).toBeDisabled();
    await expect(codex.getByLabel('Run mode')).toHaveAccessibleDescription('Interactive has not been verified for this harness.');
    await expect(cursor.getByLabel('Run mode')).toHaveValue(String(RunMode.INTERACTIVE));
    await expect(cursor.getByLabel('Run mode')).toHaveAccessibleDescription('No machine reports support for Interactive.');
    await claude.getByLabel('Run mode').selectOption(String(RunMode.INTERACTIVE));
    await expect(claude.getByLabel('Run mode')).toHaveValue(String(RunMode.INTERACTIVE));
    await expect(claude.getByLabel('Default model')).toHaveValue('sonnet');
    await expect(claude.getByLabel('Default effort')).toHaveValue('high');
    expect(rig.saves[0]?.harnesses.find((entry) => entry.harness === 'claude')).toMatchObject({
      runMode: RunMode.INTERACTIVE, modelId: 'sonnet', effortId: 'high', interactiveSupport: InteractiveSupport.UNSPECIFIED,
    });
  });
});

async function openPanel(page: Page, origin: string, rig: Awaited<ReturnType<typeof sampleServer>>) {
  await page.goto(`${origin}/#/p/${project.id}/conversation`);
  await rig.snapshots();
  await page.locator('.side-top').getByRole('button', { name: /^Terminal/ }).click();
  await rig.terminalSnapshot();
}

test('A change to Interactive waits for the new run mode and the terminal before claiming input', async ({ page, website }, info) => {
  test.skip(info.project.name === 'phone', 'The desktop run checks the same terminal controls.');
  await withSample(page, website, RunMode.ACP, async (rig, origin) => {
    await openPanel(page, origin, rig);
    await button(page, 'Agent sessions').click();
    await page.getByRole('menuitem', { name: 'Take over Project lead’s session', exact: true }).click();
    const dialog = page.getByRole('dialog', { name: 'Take over agent session' });
    await expect(dialog).toContainText('The running turn stops before it finishes.');
    await dialog.getByRole('button', { name: 'Cancel' }).click();
    expect(rig.handoffs).toHaveLength(0);

    for (const fail of [true, false]) {
      if (fail) rig.failNextTake();
      await button(page, 'Agent sessions').click();
      await page.getByRole('menuitem', { name: 'Take over Project lead’s session', exact: true }).click();
      await dialog.getByRole('button', { name: 'Take over agent session' }).click();
      if (fail) await expect(page.getByText('The server did not answer.', { exact: true })).toBeVisible();
    }
    await expect(page.getByText('Taking over Project lead’s session…', { exact: true })).toBeVisible();
    expect(rig.handoffs.map(({ agentId, mode }) => ({ agentId, mode }))).toEqual(
      Array.from({ length: 2 }, () => ({ agentId: sample.lead.id, mode: RunMode.INTERACTIVE })),
    );
    expect(rig.handoffs[0]?.key).toBeTruthy();
    expect(rig.handoffs[0]?.key).toBe(rig.handoffs[1]?.key);
    rig.openNative();
    await expect(page.getByRole('tab', { name: terminal.name })).toBeVisible();
    expect(rig.claims).toHaveLength(0);
    rig.publish(RunModeChangeState.NONE, RunMode.INTERACTIVE);
    await expect(button(page, 'Give back')).toBeVisible();
    expect(rig.claims).toEqual(['attach-1']);
    await button(page, 'Give back').click();
    await page.getByRole('dialog', { name: 'Give back' }).getByRole('button', { name: 'Resume in Agent Client Protocol (ACP)', exact: true }).click();
    await expect(page.getByText('Giving Project lead’s session back…', { exact: true })).toBeVisible();
    expect(rig.handoffs.at(-1)).toMatchObject({ agentId: sample.lead.id, mode: RunMode.ACP, key: expect.any(String) });
    rig.publish(RunModeChangeState.FAILED);
    await expect(page.getByText('Giving back Project lead’s session failed.', { exact: true })).toBeVisible();
  });
});

test('An Interactive terminal has no holder: the page claims it and its keys stop during a change', async ({ page, website }, info) => {
  test.skip(info.project.name === 'phone', 'The desktop run checks the terminal keyboard.');
  await withSample(page, website, RunMode.INTERACTIVE, async (rig, origin) => {
    await openPanel(page, origin, rig);
    const input = page.locator('.term-host .xterm-helper-textarea');
    await expect(page.getByText('Another page holds this terminal.', { exact: true })).toBeVisible();
    await input.press('a');
    expect(rig.input).toEqual([]);
    await expect(button(page, 'Close Project lead')).toHaveCount(0);
    await expect(button(page, 'Take over agent session')).toHaveCount(0);
    await button(page, 'Take over').click();
    await expect(button(page, 'Give back')).toBeVisible();
    expect(rig.handoffs).toHaveLength(0);
    await input.press('b');
    await expect.poll(() => rig.input.join('')).toBe('b');
    await button(page, 'Give back').click();
    const receipt = page.waitForResponse((response) => response.url().endsWith('/' + change.name) && response.ok());
    await page.getByRole('dialog', { name: 'Give back' }).getByRole('button', { name: 'Resume in Agent Client Protocol (ACP)', exact: true }).click();
    await receipt;
    await expect(page.getByText('Giving Project lead’s session back…', { exact: true })).toBeVisible();
    await input.press('c');
    await expect(page.locator('.term-keys button').first()).toBeDisabled();
    rig.publish(RunModeChangeState.NONE, RunMode.ACP, AgentState.IDLE);
    expect(rig.input).toEqual(['b']);
    expect(rig.handoffs).toEqual([expect.objectContaining({ agentId: sample.lead.id, mode: RunMode.ACP })]);
  });
});
