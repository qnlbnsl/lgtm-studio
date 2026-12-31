import { WEB_CONTRACT } from '@lgtm/api/revision';
import { fileURLToPath } from 'node:url';
import type { MessageInitShape } from '@bufbuild/protobuf';
import { Code } from '@connectrpc/connect';
import { AgentService, HarnessDescriptionFailure, PermissionLevel, type HarnessChoiceSchema } from '@lgtm/api/agents';
import { RunnerService, RunnerState } from '@lgtm/api/runners';
import { ProjectService } from '@lgtm/api/projects';
import { SessionService } from '@lgtm/api/session';
import { expect, test, type Page } from '@playwright/test';
import { controlledAgentWatch, serveAgentProbe, serveAgentServer } from './support/agent-server';
import type {} from './support/agent-choices.probe';

const entry = fileURLToPath(new URL('./support/agent-choices.probe.ts', import.meta.url));
const first = { id: 'desk', name: 'Desk machine', state: RunnerState.ONLINE };
const second = { id: 'laptop', name: 'Laptop machine', state: RunnerState.ONLINE };
const claude = { harness: 'claude' };
const defaultEffort = { id: 'default-balanced', label: 'Balanced effort' };
const firstModel = {
  id: 'model-z', label: 'First reported model',
  efforts: [{ id: 'precise', label: 'Precise effort' }, { id: 'fast', label: 'Fast effort' }],
};
const otherModel = { id: 'model-a', label: 'Second reported model', efforts: [{ id: 'brief', label: 'Brief effort' }] };
const laptopModel = { ...firstModel, efforts: [{ id: 'interactive', label: 'Interactive effort' }] };
const deskChoice = {
  id: 'record-91', runnerId: first.id, ...claude,
  signInId: 'studio-claude',
  result: { case: 'description', value: {
    signedIn: true, cut: true,
    modes: [{ id: 'bypassPermissions', label: 'Full access' }, { id: 'auto', label: 'Automatic review' }],
    defaultModelEfforts: [defaultEffort], models: [firstModel, otherModel],
  } },
} as const satisfies MessageInitShape<typeof HarnessChoiceSchema>;
const laptopChoice = {
  ...deskChoice, id: 'record-18', runnerId: second.id,
  result: { case: 'description', value: { ...deskChoice.result.value, cut: false, models: [laptopModel] } },
} as const satisfies MessageInitShape<typeof HarnessChoiceSchema>;
const antigravityModel = { id: 'gemini-4-hydrogen', label: 'Gemini 4 Hydrogen', efforts: [] };
const antigravityChoice = {
  id: 'record-32', runnerId: first.id, harness: 'antigravity',
  result: { case: 'description', value: {
    signedIn: true, modes: [{ id: 'accept-edits', label: 'Automatic review' }], models: [antigravityModel], defaultModelEfforts: [],
  } },
} as const satisfies MessageInitShape<typeof HarnessChoiceSchema>;
const antigravitySelection = { harness: 'antigravity', modelId: antigravityModel.id };
const codexChoice = {
  id: 'record-47', runnerId: first.id, harness: 'codex',
  result: { case: 'description', value: { ...deskChoice.result.value, modes: [{ id: 'agent', label: 'Agent' }] } },
} as const satisfies MessageInitShape<typeof HarnessChoiceSchema>;
const defaultChoice = { ...claude, permissionLevel: PermissionLevel.AUTOMATIC_REVIEW };

async function serveChoices(pageOrigin: string) {
  const watches = {
    machines: controlledAgentWatch(RunnerService.method.watchRunners),
    repositories: controlledAgentWatch(ProjectService.method.watchRepositories),
    projects: controlledAgentWatch(ProjectService.method.watchProjects),
    agents: controlledAgentWatch(AgentService.method.watchAgents),
    choices: controlledAgentWatch(AgentService.method.watchHarnessChoices),
  };
  const server = await serveAgentServer({
    pageOrigin,
    routes(router) {
      router.rpc(SessionService.method.getServer, () => ({
        product: 'lgtm-studio', contract: WEB_CONTRACT, signedIn: true,
        services: [ProjectService.typeName, AgentService.typeName],
      }));
      for (const watch of Object.values(watches)) watch.register(router);
    },
  });
  return { ...server, watches };
}

const choicesTest = test.extend<{ peer: Awaited<ReturnType<typeof serveChoices>> }>({
  peer: async ({ page }, use) => {
    const site = await serveAgentProbe(entry);
    try {
      const peer = await serveChoices(site.origin);
      try {
        const allowed = new Set([site.origin, peer.origin]);
        await page.route('**/*', (route) => allowed.has(new URL(route.request().url()).origin) ? route.continue() : route.abort());
        await page.addInitScript((origin) => { localStorage.setItem('lgtm:server', origin); }, peer.origin);
        await page.goto(site.origin);
        await use(peer);
      } finally {
        try {
          if (!page.isClosed()) await page.evaluate(() => window.agentChoicesProbe?.stop());
        } finally {
          await peer.stop();
        }
      }
    } finally {
      await site.stop();
    }
  },
});

function resolve(page: Page, machineId: string, selection: { harness: string; modelId?: string; effortId?: string } = claude) {
  return page.evaluate(({ machineId, selection }) => window.agentChoicesProbe.resolve(machineId, selection), { machineId, selection });
}

function options(page: Page, machineId: string) {
  return page.evaluate((id) => window.agentChoicesProbe.options(id), machineId);
}

function records(page: Page) {
  return page.evaluate(() => window.agentChoicesProbe.records());
}

choicesTest('real choices keep option presence and the standalone permission', async ({ page, peer }) => {
  const { machines, repositories, projects, agents, choices } = peer.watches;
  await expect.poll(() => Object.values(peer.watches).map(({ attempts }) => attempts.length), {
    message: 'Standalone discovery opens the production workspace streams.',
  }).toEqual([1, 1, 1, 1, 1]);
  machines.attempts[0]!.send({ change: { case: 'all', value: { runners: [first, second] } } });
  repositories.attempts[0]!.send({ change: { case: 'all', value: { repositories: [] } } });
  projects.attempts[0]!.send({ change: { case: 'all', value: { projects: [] } } });
  agents.attempts[0]!.send({ change: { case: 'all', value: { agents: [] } } });
  await expect.poll(() => page.evaluate(() => window.agentChoicesProbe.workspace())).toEqual({ ready: true });

  await test.step('A second whole list on the open agents watch keeps the workspace ready.', async () => {
    agents.attempts[0]!.send({ change: { case: 'all', value: { agents: [] } } });
    await page.waitForTimeout(700);
    expect(await page.evaluate(() => window.agentChoicesProbe.workspace())).toEqual({ ready: true });
    expect(agents.attempts).toHaveLength(1);
  });

  const selection = { ...claude, modelId: firstModel.id, effortId: firstModel.efforts[0]!.id };
  const save = (value: MessageInitShape<typeof HarnessChoiceSchema>) => {
    choices.attempts[0]!.send({ change: { case: 'saved', value } });
  };

  await test.step('The initial choice watch has no current snapshot.', async () => {
    expect(await records(page)).toBeUndefined();
    expect.soft(await options(page, first.id)).toEqual([]);
    expect.soft(await resolve(page, first.id)).toBeUndefined();
  });

  await test.step('A machine-only Claude login cannot be chosen for a lead.', async () => {
    const local = { ...deskChoice, signInId: undefined };
    choices.attempts[0]!.send({ change: { case: 'all', value: { choices: [local, codexChoice] } } });
    await expect.poll(() => records(page)).toHaveLength(2);
    expect(await options(page, first.id)).toMatchObject([codexChoice]);
    expect(await resolve(page, first.id)).toBeUndefined();
  });

  await test.step('A usable cut list preserves explicit fields and the standalone permission.', async () => {
    choices.attempts[0]!.send({ change: { case: 'all', value: { choices: [laptopChoice, antigravityChoice, deskChoice] } } });
    await expect.poll(() => records(page)).toMatchObject([laptopChoice, antigravityChoice, deskChoice]);
    expect.soft(await options(page, first.id), 'Selectable records keep their identifiers and follow the website harness order.').toMatchObject([deskChoice, antigravityChoice]);
    expect.soft(await options(page, second.id)).toMatchObject([laptopChoice]);
    expect.soft(await resolve(page, first.id, antigravitySelection)).toEqual({ ...antigravitySelection, permissionLevel: PermissionLevel.AUTOMATIC_REVIEW });
    expect.soft(await resolve(page, first.id, { ...antigravitySelection, effortId: defaultEffort.id })).toBeUndefined();
    expect.soft((await resolve(page, first.id))?.permissionLevel, 'Normal standalone startup selects Automatic review.').toBe(PermissionLevel.AUTOMATIC_REVIEW);
    expect.soft(await resolve(page, first.id), 'Adapter defaults leave both optional values absent.').toEqual(defaultChoice);
    expect.soft(await resolve(page, first.id, { ...claude, effortId: defaultEffort.id })).toEqual({ ...defaultChoice, effortId: defaultEffort.id });
    expect.soft(await resolve(page, first.id, selection)).toEqual({ ...defaultChoice, ...selection });
    expect.soft(await resolve(page, first.id, { ...claude, effortId: selection.effortId })).toBeUndefined();
    expect.soft(await resolve(page, first.id, { ...selection, effortId: defaultEffort.id })).toBeUndefined();
  });

  await test.step('Changing machine or model scopes the effort to the new selection.', async () => {
    expect.soft(await resolve(page, second.id, selection)).toBeUndefined();
    const laptopSelection = { ...selection, effortId: laptopModel.efforts[0]!.id };
    expect.soft(await resolve(page, second.id, laptopSelection)).toEqual({ ...defaultChoice, ...laptopSelection });
    expect.soft(await resolve(page, first.id, laptopSelection)).toBeUndefined();
    expect.soft(await resolve(page, first.id, { ...selection, modelId: otherModel.id })).toBeUndefined();
    expect.soft(await resolve(page, first.id, { ...claude, modelId: otherModel.id })).toEqual({ ...defaultChoice, modelId: otherModel.id });
  });

  await test.step('A watched replacement withdraws explicit choices on only its own machine.', async () => {
    const remaining = { ...otherModel, efforts: [] };
    const withdrawn = {
      ...deskChoice,
      result: { case: 'description', value: { ...deskChoice.result.value, models: [remaining], defaultModelEfforts: [] } },
    } satisfies MessageInitShape<typeof HarnessChoiceSchema>;
    const otherSelection = { ...claude, modelId: otherModel.id, effortId: otherModel.efforts[0]!.id };
    expect.soft(await resolve(page, first.id, otherSelection)).toEqual({ ...defaultChoice, ...otherSelection });
    save(withdrawn);
    await expect.poll(() => records(page)).toMatchObject([laptopChoice, antigravityChoice, withdrawn]);
    expect.soft(await options(page, first.id)).toMatchObject([withdrawn, antigravityChoice]);
    expect.soft(await resolve(page, first.id, selection), 'A withdrawn model stays unavailable when explicitly selected.').toBeUndefined();
    // Issue 1757: the same holds when the effort is left at the harness default.
    expect.soft(await resolve(page, first.id, { ...claude, modelId: firstModel.id }),
      'A withdrawn model stays unavailable with the effort left at the harness default.').toBeUndefined();
    expect.soft(await resolve(page, first.id, otherSelection), 'A retained model loses a withdrawn effort.').toBeUndefined();
    expect.soft(await resolve(page, first.id, { ...claude, effortId: defaultEffort.id })).toBeUndefined();
    expect.soft(await resolve(page, first.id, { ...claude, modelId: otherModel.id })).toEqual({ ...defaultChoice, modelId: otherModel.id });
    expect.soft(await resolve(page, second.id)).toEqual(defaultChoice);
  });

  await test.step('Signed-out and failed descriptions withdraw only their own harness on that machine.', async () => {
    const unusable = [
      { ...deskChoice, result: { case: 'description', value: { ...deskChoice.result.value, signedIn: false } } },
      { ...deskChoice, result: { case: 'failure', value: HarnessDescriptionFailure.ADAPTER_MISSING } },
    ] as const;
    for (const replacement of unusable) {
      save(replacement);
      await expect.poll(() => records(page)).toMatchObject([laptopChoice, antigravityChoice, replacement]);
      expect.soft(await options(page, first.id)).toMatchObject([antigravityChoice]);
      expect.soft(await resolve(page, first.id)).toBeUndefined();
      expect.soft(await options(page, second.id)).toMatchObject([laptopChoice]);
      expect.soft(await resolve(page, second.id)).toEqual(defaultChoice);
    }
  });

  await test.step('A restarted watch withholds old choices until its replacement snapshot.', async () => {
    choices.attempts[0]!.send(Code.Aborted);
    await expect.poll(() => choices.attempts.length).toBe(2);
    expect(await records(page)).toBeUndefined();
    expect.soft(await options(page, second.id)).toEqual([]);
    expect.soft(await resolve(page, second.id)).toBeUndefined();

    choices.attempts[1]!.send({ change: { case: 'all', value: { choices: [] } } });
    await expect.poll(() => records(page)).toEqual([]);
    expect.soft(await options(page, second.id)).toEqual([]);
    expect.soft(await resolve(page, second.id)).toBeUndefined();

    choices.attempts[1]!.send({ change: { case: 'saved', value: deskChoice } });
    await expect.poll(() => records(page)).toMatchObject([deskChoice]);
    expect.soft(await options(page, first.id)).toMatchObject([deskChoice]);
    expect.soft(await resolve(page, first.id, selection)).toEqual({ ...defaultChoice, ...selection });
    expect.soft(await resolve(page, second.id)).toBeUndefined();
  });

  await test.step('A signed-in Codex description is selectable beside Claude Code on its machine.', async () => {
    choices.attempts[1]!.send({ change: { case: 'saved', value: codexChoice } });
    await expect.poll(() => records(page)).toMatchObject([deskChoice, codexChoice]);
    expect.soft(await options(page, first.id)).toMatchObject([deskChoice, codexChoice]);
    const codex = { harness: 'codex', modelId: firstModel.id, effortId: firstModel.efforts[1]!.id };
    expect.soft(await resolve(page, first.id, codex)).toEqual({ ...codex, permissionLevel: PermissionLevel.AUTOMATIC_REVIEW });
    expect.soft(await resolve(page, first.id, selection)).toEqual({ ...defaultChoice, ...selection });
    expect.soft(await resolve(page, second.id, codex)).toBeUndefined();
  });
});
