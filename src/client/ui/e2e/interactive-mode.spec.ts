import { WEB_CONTRACT } from '@lgtm/api/revision';
import { create } from '@bufbuild/protobuf';
import { Code, ConnectError } from '@connectrpc/connect';
import { AgentSchema, AgentService, AgentState, RunModeChangeState } from '@lgtm/api/agents';
import { FileService } from '@lgtm/api/checkouts';
import { RunnerService } from '@lgtm/api/runners';
import { HarnessSettingsService, InteractiveSupport, RunMode, type HarnessSettings } from '@lgtm/api/harness_settings';
import { ProjectKind, ProjectService, type CreateProjectRequest } from '@lgtm/api/projects';
import { SessionService } from '@lgtm/api/session';
import { TerminalService } from '@lgtm/api/terminals';
import { expect, type Page } from '@playwright/test';
import { interactiveSample } from '../../../mock-server/src/interactive';
import { controlledAgentWatch, serveAgentServer } from './support/agent-server';
import { untilAborted } from './support/final-gaps-pages';
import { serveWebsite, test } from './support/repository-server';

const sample = interactiveSample();
const { repository, project, machine, otherMachine, terminal } = sample;
// The lead and its machine report must describe the same Studio account.
const claudeAccount = 'studio-claude';
const choices = sample.choices.map((choice) => choice.harness === 'claude'
  ? { ...choice, signInId: claudeAccount }
  : choice);
const change = AgentService.method.changeAgentRunMode;
const button = (page: Page, name: string) => page.getByRole('button', { name, exact: true });

async function sampleServer(pageOrigin: string, initialMode: RunMode) {
  let agent = create(AgentSchema, { ...sample.lead, signInId: claudeAccount, runMode: initialMode });
  let native = initialMode === RunMode.INTERACTIVE;
  let attachId = 0;
  const agents = controlledAgentWatch(AgentService.method.watchAgents);
  const terminals = controlledAgentWatch(TerminalService.method.watchTerminals);
  const modeChanges: { key: string | null; agentId: string; mode: RunMode }[] = [];
  const input: string[] = [];
  const claims: string[] = [];
  const saves: HarnessSettings[] = [];
  const leads: Pick<CreateProjectRequest, 'runnerId' | 'repositoryId' | 'kind' | 'harness' | 'runMode'>[] = [];
  let inputClosed = false;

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
      product: 'lgtm-studio', contract: WEB_CONTRACT, signedIn: true,
      services: [ProjectService.typeName, AgentService.typeName, HarnessSettingsService.typeName, TerminalService.typeName, FileService.typeName],
    }));
    router.rpc(RunnerService.method.watchRunners, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { runners: [machine, otherMachine] } } };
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
      yield { change: { case: 'all', value: { threadRevision: 1n, items: [...sample.thread] } } };
      await untilAborted(signal);
    });
    router.rpc(FileService.method.repositorySetup, () => ({ state: "ready" }));
    router.rpc(FileService.method.listCheckouts, () => ({ checkouts: [sample.checkout] }));
    router.rpc(HarnessSettingsService.method.watchHarnessSettings, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { settings: [{ ...sample.settings, harnesses: sample.settings.harnesses.map((entry) =>
        entry.harness === 'claude' ? { ...entry, runMode: RunMode.INTERACTIVE } : entry) }] } } };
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
    router.rpc(ProjectService.method.createProject, ({ runnerId, repositoryId, kind, harness, runMode }) => {
      leads.push({ runnerId, repositoryId, kind, harness, runMode });
      return { projectId: project.id, leadAgentId: agent.id };
    });
    router.rpc(change, (request, ctx) => {
      modeChanges.push({ key: ctx.requestHeader.get('Lgtm-Request-Key'), agentId: request.agentId, mode: request.runMode });
      if (request.agentId !== agent.id) throw new ConnectError('The agent changed.', Code.FailedPrecondition);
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
      if (inputClosed) throw new ConnectError("The agent's terminal no longer takes keys.", Code.FailedPrecondition);
      input.push(new TextDecoder().decode(data));
      return {};
    });
    router.rpc(TerminalService.method.resizeTerminal, () => ({}));
  } });
  return { server, agents, terminals, modeChanges, claims, input, saves, publish, openNative, leads,
    closeInput: () => { inputClosed = true; },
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
    await claude.getByLabel('Run mode').selectOption(String(RunMode.ACP));
    await claude.getByLabel('Run mode').selectOption(String(RunMode.INTERACTIVE));
    await expect(claude.getByLabel('Run mode')).toHaveValue(String(RunMode.INTERACTIVE));
    await expect(claude.getByLabel('Default model')).toHaveValue('sonnet');
    await expect(claude.getByLabel('Default effort')).toHaveValue('high');
    expect(rig.saves.at(-1)?.harnesses.find((entry) => entry.harness === 'claude')).toMatchObject({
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

test('Run mode changes both ways and an errored change can be retried', async ({ page, website }, info) => {
  test.skip(info.project.name === 'phone', 'The desktop run checks the same terminal controls.');
  await withSample(page, website, RunMode.ACP, async (rig, origin) => {
    await openPanel(page, origin, rig);
    const openChange = async () => {
      await button(page, 'Agent sessions').click();
      await page.getByRole('menuitem', { name: 'Project lead · Change to Interactive', exact: true }).click();
    };
    const dialog = page.getByRole('dialog', { name: 'Change run mode' });
    await openChange();
    await expect(dialog).toContainText('The conversation continues in the harness’s own terminal program.');
    await expect(dialog).toContainText('The running turn stops before it finishes.');
    await expect(dialog.getByRole('button', { name: 'Change to Interactive' })).toHaveClass(/danger/);
    await dialog.getByRole('button', { name: 'Cancel' }).click();
    expect(rig.modeChanges).toHaveLength(0);
    rig.publish(RunModeChangeState.NONE, RunMode.ACP, AgentState.IDLE);
    await expect(page.locator('[data-agent-activity]')).toContainText('Idle');
    await openChange();
    await expect(dialog.getByText('The running turn stops before it finishes.')).toHaveCount(0);
    await expect(dialog.getByRole('button', { name: 'Change to Interactive' })).not.toHaveClass(/danger/);
    await dialog.getByRole('button', { name: 'Change to Interactive' }).click();
    await expect(page.locator('.wt-term')).toContainText('Run mode is changing');
    expect(rig.modeChanges).toEqual([{ agentId: sample.lead.id, mode: RunMode.INTERACTIVE, key: expect.any(String) }]);
    rig.openNative();
    rig.publish(RunModeChangeState.NONE, RunMode.INTERACTIVE);
    const toACP = 'Change to Agent Client Protocol (ACP)';
    await button(page, toACP).click();
    await expect(dialog).toContainText('The terminal program closes when it is idle.');
    await expect(dialog).toContainText('The conversation continues in Agent Client Protocol (ACP) mode.');
    await expect(dialog).toContainText('Unsent text in the terminal’s input box is discarded.');
    await dialog.getByRole('button', { name: toACP, exact: true }).click();
    await expect(page.locator('.wt-term')).toContainText('Run mode is changing');
    expect(rig.modeChanges.at(-1)).toMatchObject({ agentId: sample.lead.id, mode: RunMode.ACP });
    rig.publish(RunModeChangeState.FAILED);
    await expect(page.locator('.wt-term')).toContainText('Run mode change errored. The program did not become idle.');
    await button(page, toACP).click();
    await dialog.getByRole('button', { name: toACP, exact: true }).click();
    await expect.poll(() => rig.modeChanges.length).toBe(3);
    expect(rig.modeChanges[2]?.key).not.toBe(rig.modeChanges[1]?.key);
    rig.publish(RunModeChangeState.NONE, RunMode.ACP);
    await expect(page.locator('.wt-term')).not.toContainText('Run mode is changing');
  });
});

test('Agent terminals send keys as soon as they attach and show a refusal', async ({ page, website }, info) => {
  test.skip(info.project.name === 'phone', 'The desktop run checks the terminal keyboard.');
  await withSample(page, website, RunMode.INTERACTIVE, async (rig, origin) => {
    await openPanel(page, origin, rig);
    const input = page.locator('.term-host .xterm-helper-textarea');
    await expect(page.locator('.term-state')).toHaveText('Ready');
    await expect(page.locator('.wt-term .term-bar.watch')).toHaveCount(0);
    await expect(button(page, 'Take over')).toHaveCount(0);
    await input.press('a');
    await expect.poll(() => rig.input.join('')).toBe('a');
    expect(rig.claims).toEqual([]);
    rig.closeInput();
    await input.press('b');
    await expect(page.locator('.wt-term .term-bar.error')).toContainText("The agent's terminal no longer takes keys.");
    expect(rig.input).toEqual(['a']);
  });
});

test('Interactive chat keeps the thread and read-back values and opens its terminal', async ({ page, website }) => {
  await withSample(page, website, RunMode.INTERACTIVE, async (rig, origin) => {
    await page.goto(`${origin}/#/p/${project.id}/conversation/${sample.lead.id}`);
    await rig.snapshots();
    const header = page.locator('.chat-head');
    await expect(header).toContainText('Interactive · Claude Code · Sonnet · High · Automatic review');
    await expect(page.getByText('The sample conversation is still here.')).toBeVisible();
    await expect(page.locator('.chat-main .composer')).toHaveCount(0);
    await header.getByRole('button', { name: 'Agent actions' }).click();
    await expect(page.getByRole('menuitem', { name: /compact|model|effort|permission/i })).toHaveCount(0);
    await page.keyboard.press('Escape');
    await header.getByRole('button', { name: 'Open terminal', exact: true }).click();
    await rig.terminalSnapshot();
    await expect(page.getByRole('tab', { name: terminal.name })).toHaveAttribute('aria-selected', 'true');
  });
});

test('Interactive lead settings show the reported values as text', async ({ page, website }) => {
  await withSample(page, website, RunMode.INTERACTIVE, async (rig, origin) => {
    await page.goto(`${origin}/#/p/${project.id}/settings/agents`);
    await rig.snapshots();
    const settings = page.locator('.svc-project');
    await expect(settings.getByRole('cell', { name: 'Sonnet', exact: true })).toBeVisible();
    await expect(settings.getByRole('cell', { name: 'High', exact: true })).toBeVisible();
    await expect(settings.getByText('Automatic review', { exact: true })).toBeVisible();
    await expect(settings.getByRole('combobox', { name: /lead (model|effort)|project lead/i })).toHaveCount(0);
  });
});

test('New project follows the harness default until the run mode is chosen', async ({ page, website }) => {
  await withSample(page, website, RunMode.ACP, async (rig, origin) => {
    await page.goto(origin + '/#/projects');
    await rig.snapshots();
    await page.locator('.main').getByRole('button', { name: 'New project', exact: true }).click();
    const dialog = page.getByRole('dialog', { name: 'New project' });
    const mode = dialog.getByLabel('Run mode');
    const harness = async (name: string) => {
      await dialog.getByRole('button', { name: /\(Harness\)$/ }).click();
      await page.getByRole('menuitemradio', { name, exact: true }).click();
    };
    await expect(mode).toHaveValue(String(RunMode.INTERACTIVE));
    await dialog.getByLabel('Run on').selectOption(otherMachine.id);
    await expect(mode).toHaveValue(String(RunMode.ACP));
    await expect(mode).toHaveAccessibleDescription('This machine does not support Interactive.');
    await expect(mode.locator('option', { hasText: 'Interactive' })).toHaveCount(0);
    await dialog.getByLabel('Run on').selectOption(machine.id);
    await expect(mode).toHaveValue(String(RunMode.INTERACTIVE));
    await harness('Codex');
    await expect(mode).toHaveValue(String(RunMode.ACP));
    await expect(mode.locator('option', { hasText: 'Interactive' })).toHaveCount(0);
    await harness('Claude Code');
    await expect(mode).toHaveValue(String(RunMode.INTERACTIVE));
    await mode.selectOption(String(RunMode.ACP));
    await harness('Codex');
    await harness('Claude Code');
    await expect(mode).toHaveValue(String(RunMode.ACP));
    await dialog.getByLabel('Goal').fill('Review the sample repository.');
    await dialog.getByRole('button', { name: 'Create project' }).click();
    await expect.poll(() => rig.leads).toEqual([{
      runnerId: machine.id, repositoryId: repository.id, kind: ProjectKind.UNSPECIFIED, harness: 'claude', runMode: RunMode.ACP,
    }]);
  });
});

test('Start repository agent sends the run mode that its form shows', async ({ page, website }, info) => {
  test.skip(info.project.name === 'phone', 'The desktop run checks the same form.');
  await withSample(page, website, RunMode.ACP, async (rig, origin) => {
    await page.goto(`${origin}/#/r/${repository.id}`);
    await rig.snapshots();
    const column = page.locator('section.mc-talk[aria-label="Repository agent"]');
    await column.getByRole('button', { name: 'Settings', exact: true }).click();
    const mode = column.getByLabel('Run mode');
    await expect(mode).toHaveValue(String(RunMode.INTERACTIVE));
    const harness = column.getByLabel('Harness', { exact: true });
    await expect(harness.locator('option:checked')).toHaveText('Claude Code');
    await harness.selectOption('codex');
    await expect(harness.locator('option:checked')).toHaveText('Codex');
    await expect(mode).toHaveValue(String(RunMode.ACP));
    await expect(mode).toHaveAccessibleDescription('Interactive has not been verified for this harness.');
    await column.getByLabel('Harness', { exact: true }).selectOption('claude');
    await expect(mode).toHaveValue(String(RunMode.INTERACTIVE));
    await column.getByLabel('Message', { exact: true }).fill('Read the repository.');
    await column.getByRole('button', { name: 'Send', exact: true }).click();
    await expect.poll(() => rig.leads).toEqual([{
      runnerId: machine.id, repositoryId: repository.id, kind: ProjectKind.REPOSITORY, harness: 'claude', runMode: RunMode.INTERACTIVE,
    }]);
  });
});
