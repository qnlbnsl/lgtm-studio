import { create } from '@bufbuild/protobuf';
import { Code, ConnectError, type HandlerContext } from '@connectrpc/connect';
import { AgentControl, AgentSchema, AgentService, AgentState } from '@lgtm/api/agents';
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
const methods = { take: AgentService.method.takeOverAgent, back: AgentService.method.giveBackAgent };
const button = (page: Page, name: string) => page.getByRole('button', { name, exact: true });

async function sampleServer(pageOrigin: string, initialMode: RunMode) {
  let agent = create(AgentSchema, { ...sample.lead, runMode: initialMode });
  let native = initialMode === RunMode.INTERACTIVE;
  let attachId = 0;
  const agents = controlledAgentWatch(AgentService.method.watchAgents);
  const terminals = controlledAgentWatch(TerminalService.method.watchTerminals);
  const handoffs: { method: string; key: string | null; agentId: string; revision: bigint; mode?: RunMode }[] = [];
  const input: string[] = [];
  const claims: string[] = [];
  const saves: HarnessSettings[] = [];
  let failTake = false;

  const publish = (control: AgentControl, runMode = agent.runMode, state = agent.state) => {
    agent = { ...agent, control, runMode, state, controlRevision: agent.controlRevision + 1n };
    agents.attempts.at(-1)?.send({ change: { case: 'saved', value: agent } });
  };
  const openNative = () => {
    native = true;
    terminals.attempts.at(-1)?.send({ change: { case: 'saved', value: terminal } });
  };
  const record = (method: string, ctx: HandlerContext, request: { agentId: string; controlRevision: bigint }, mode?: RunMode) => {
    handoffs.push({ method, key: ctx.requestHeader.get('Lgtm-Request-Key'), agentId: request.agentId, revision: request.controlRevision, mode });
    if (request.agentId !== agent.id || request.controlRevision !== agent.controlRevision) throw new ConnectError('The agent changed.', Code.FailedPrecondition);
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
    router.rpc(AgentService.method.takeOverAgent, (request, ctx) => {
      record(methods.take.name, ctx, request);
      if (failTake) { failTake = false; throw new ConnectError('Fixture transport failed.', Code.Unavailable); }
      publish(AgentControl.TAKING_OVER);
      return { controlRevision: agent.controlRevision };
    });
    router.rpc(AgentService.method.giveBackAgent, (request, ctx) => {
      record(methods.back.name, ctx, request, request.runMode);
      if (request.runMode === RunMode.INTERACTIVE) return { controlRevision: agent.controlRevision + 1n };
      publish(AgentControl.GIVING_BACK);
      return { controlRevision: agent.controlRevision };
    });
    router.rpc(TerminalService.method.attachTerminal, async function* (_, { signal }) {
      yield { change: { case: 'attached', value: { attachId: 'attach-' + ++attachId } } };
      yield { change: { case: 'output', value: { data: new TextEncoder().encode('Sample harness conversation\r\n') } } };
      await untilAborted(signal);
    });
    router.rpc(TerminalService.method.takeOverTerminal, ({ attachId }) => {
      if (agent.control !== AgentControl.OWNER) throw new ConnectError('The agent holds this terminal.', Code.FailedPrecondition);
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

test('An ACP takeover waits for the owner state and the terminal before claiming input', async ({ page, website }, info) => {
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
    expect(rig.handoffs.map(({ method, agentId, revision }) => ({ method, agentId, revision }))).toEqual(
      Array.from({ length: 2 }, () => ({ method: methods.take.name, agentId: sample.lead.id, revision: 1n })),
    );
    expect(rig.handoffs[0]?.key).toBeTruthy();
    expect(rig.handoffs[0]?.key).toBe(rig.handoffs[1]?.key);
    rig.openNative();
    await expect(page.getByRole('tab', { name: terminal.name })).toBeVisible();
    expect(rig.claims).toHaveLength(0);
    rig.publish(AgentControl.OWNER, RunMode.INTERACTIVE);
    await expect(button(page, 'Give back')).toBeVisible();
    expect(rig.claims).toEqual(['attach-1']);
    await button(page, 'Give back').click();
    await page.getByRole('dialog', { name: 'Give back' }).getByRole('button', { name: 'Resume in Agent Client Protocol (ACP)', exact: true }).click();
    await expect(page.getByText('Giving Project lead’s session back…', { exact: true })).toBeVisible();
    expect(rig.handoffs.at(-1)).toMatchObject({ method: methods.back.name, agentId: sample.lead.id, revision: 3n, mode: RunMode.ACP, key: expect.any(String) });
    rig.publish(AgentControl.GIVE_BACK_FAILED);
    await expect(page.getByText('Giving back Project lead’s session failed.', { exact: true })).toBeVisible();
  });
});

test('An Interactive terminal starts read-only and can be given back in Interactive', async ({ page, website }, info) => {
  test.skip(info.project.name === 'phone', 'The desktop run checks the terminal keyboard.');
  await withSample(page, website, RunMode.INTERACTIVE, async (rig, origin) => {
    await openPanel(page, origin, rig);
    const input = page.locator('.term-host .xterm-helper-textarea');
    await expect(page.getByText('Watching Project lead’s session. Input is disabled.', { exact: true })).toBeVisible();
    await input.press('a');
    expect(rig.input).toEqual([]);
    await expect(button(page, 'Close Project lead')).toHaveCount(0);
    await button(page, 'Take over agent session').click();
    const take = page.getByRole('dialog', { name: 'Take over agent session' });
    await expect(take).toContainText('The harness keeps running.');
    await take.getByRole('button', { name: 'Take over agent session' }).click();
    await expect.poll(() => rig.handoffs.length).toBe(1);
    rig.publish(AgentControl.OWNER);
    await expect(button(page, 'Give back')).toBeVisible();
    await input.press('b');
    await expect.poll(() => rig.input.join('')).toBe('b');
    await button(page, 'Give back').click();
    const receipt = page.waitForResponse((response) => response.url().endsWith('/' + methods.back.name) && response.ok());
    await page.getByRole('dialog', { name: 'Give back' }).getByRole('button', { name: 'Keep Interactive', exact: true }).click();
    await receipt;
    await expect(page.getByText('Giving Project lead’s session back…', { exact: true })).toBeVisible();
    await input.press('c');
    await expect(page.locator('.term-keys button').first()).toBeDisabled();
    rig.publish(AgentControl.GIVING_BACK);
    rig.publish(AgentControl.AGENT, RunMode.INTERACTIVE, AgentState.IDLE);
    await expect(page.getByText('Watching Project lead’s session. Input is disabled.', { exact: true })).toBeVisible();
    expect(rig.input).toEqual(['b']);
    expect(rig.handoffs.at(-1)).toMatchObject({ method: methods.back.name, mode: RunMode.INTERACTIVE });
  });
});
