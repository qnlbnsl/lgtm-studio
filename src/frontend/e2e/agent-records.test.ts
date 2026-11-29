import { fileURLToPath } from 'node:url';
import { Code } from '@connectrpc/connect';
import { AgentRole, AgentState, HarnessDescriptionFailure } from '@lgtm/api/agents';
import { expect, test, type Page } from '@playwright/test';
import { holdDelivery, serveAgentProbe } from './support/agent-server';
import type {} from './support/agent-records.probe';

const entry = fileURLToPath(new URL('./support/agent-records.probe.ts', import.meta.url));
const repository = { id: 'repo', name: 'Record probe repository', mainBranch: 'main' };
const project = {
  id: 'project', repositoryId: repository.id, folderId: 'gone-folder', clientId: 'gone-machine',
  leadAgentId: 'lead', name: 'Name supplied by the server', goal: '  Keep this goal verbatim.\n\nKeep the second line.  ',
  branch: 'observed-branch',
};
const lead = {
  id: project.leadAgentId, projectId: project.id, clientId: project.clientId, role: AgentRole.PROJECT_LEAD,
  harness: 'claude', name: 'Fixture lead', state: AgentState.STARTING, holdsFolder: true, threadRevision: 17n,
};
const choice = {
  id: 'choice-for-gone-machine', clientId: project.clientId, harness: lead.harness,
  result: { case: 'description', value: { signedIn: true, cut: true } } as const,
};

const recordsTest = test.extend<{ openRecords: () => Promise<void> }>({
  openRecords: async ({ page }, use) => {
    const site = await serveAgentProbe(entry);
    try {
      await page.route('**/*', (route) => new URL(route.request().url()).origin === site.origin ? route.continue() : route.abort());
      await page.clock.install();
      await page.addInitScript({ content: `window.holdAgentRecordDelivery = (${holdDelivery.toString()});` });
      await use(async () => {
        await page.goto(site.origin);
        await page.evaluate((repository) => {
          const probe = window.agentRecordsProbe;
          probe.records = probe.standalone(repository);
        }, repository);
      });
    } finally {
      try {
        if (!page.isClosed()) await page.evaluate(() => window.agentRecordsProbe?.records?.stop());
      } finally {
        await site.stop();
      }
    }
  },
});

function read(page: Page, agentId = lead.id, projectId = project.id) {
  return page.evaluate(({ projectId, agentId }) => window.agentRecordsProbe.records!.read(projectId, agentId), { projectId, agentId });
}

async function consumed(page: Page, feed: 'projects' | 'agents' | 'choices', index = 0) {
  await expect.poll(() => page.evaluate(({ feed, index }) => {
    const attempt = window.agentRecordsProbe.records![feed].attempts[index];
    return !!attempt && attempt.sent === attempt.consumed;
  }, { feed, index }), { message: `The scripted ${feed} frame reaches the production record watch.` }).toBe(true);
}

recordsTest('record watches join only reciprocal leads', async ({ page, openRecords }) => {
  await openRecords();
  await expect.poll(() => page.evaluate(() => {
    const { projects, agents, choices } = window.agentRecordsProbe.records!;
    return [projects.attempts.length, agents.attempts.length, choices.attempts.length];
  }), { message: 'The standalone record binding opens the three collection watches.' }).toEqual([1, 1, 1]);

  await page.evaluate(({ project, lead }) => {
    const { agents, projects } = window.agentRecordsProbe.records!;
    agents.attempts[0]!.send({ change: { case: 'saved', value: lead } });
    projects.attempts[0]!.send({ change: { case: 'all', value: { projects: [project] } } });
  }, { project, lead });
  await consumed(page, 'agents');
  await consumed(page, 'projects');
  expect(await read(page)).toMatchObject({ initialized: false, ready: false, awaiting: true, project: undefined });

  // Neither side alone supplies the exact pair. Include a matching identifier with the wrong role.
  const mismatches = [
    { ...lead, id: 'unrelated-lead' },
    { ...lead, projectId: 'another-project' },
    { ...lead, role: AgentRole.UNSPECIFIED },
  ];
  for (const [index, agent] of mismatches.entries()) {
    await page.evaluate(({ agent, index }) => {
      window.agentRecordsProbe.records!.agents.attempts[0]!.send(index === 0
        ? { change: { case: 'all', value: { agents: [agent] } } }
        : { change: { case: 'saved', value: agent } });
    }, { agent, index });
    await consumed(page, 'agents');
    expect(await read(page)).toMatchObject({ initialized: true, ready: false, awaiting: true, project: undefined });
  }

  await page.evaluate((agent) => {
    window.agentRecordsProbe.records!.agents.attempts[0]!.send({ change: { case: 'saved', value: agent } });
  }, lead);
  await consumed(page, 'agents');
  const joined = await read(page);
  expect(joined).toMatchObject({
    ready: true, awaiting: false,
    agent: { id: lead.id, state: AgentState.STARTING, holdsFolder: true, threadRevision: 17n },
    project: { id: project.id, repo: repository.id, lead: lead.id, machine: lead.clientId,
      name: project.name, goal: project.goal, branch: project.branch, stage: 'Define' },
  });
  expect(Object.keys(joined.project?.assignment?.rows ?? {})).toEqual([]);
  expect(joined.subscription).toEqual(expect.any(String));
  expect((await read(page, 'unrelated-lead')).ready).toBe(false);
  expect((await read(page, lead.id, 'absent-project')).awaiting).toBe(false);

  for (const changed of [{ ...lead, harness: 'codex' }, { ...lead, clientId: 'another-machine' }, lead]) {
    await page.evaluate((agent) => {
      window.agentRecordsProbe.records!.agents.attempts[0]!.send({ change: { case: 'saved', value: agent } });
    }, changed);
    await consumed(page, 'agents');
    const projected = await read(page);
    expect(projected.ready).toBe(true);
    if (changed === lead) expect(projected.subscription).toBe(joined.subscription);
    else expect(projected.subscription).not.toBe(joined.subscription);
  }

  await page.evaluate((project) => {
    const { branch: _reportedBranch, ...detached } = project;
    const { projects } = window.agentRecordsProbe.records!;
    projects.attempts[0]!.send({ change: { case: 'saved', value: detached } });
  }, project);
  await consumed(page, 'projects');
  expect((await read(page)).project?.branch || undefined).toBeUndefined();

  await page.evaluate((id) => {
    window.agentRecordsProbe.records!.projects.attempts[0]!.send({ change: { case: 'removedId', value: id } });
  }, project.id);
  await consumed(page, 'projects');
  expect(await read(page)).toMatchObject({ ready: false, awaiting: false, project: undefined });
});

recordsTest('record watches fence retired attempts', async ({ page, openRecords }) => {
  await openRecords();
  await expect.poll(() => page.evaluate(() => window.agentRecordsProbe.records!.agents.attempts.length),
    { message: 'The production record binding opens the Agent watch.' }).toBe(1);
  await page.evaluate(({ project, lead }) => {
    const { agents, projects } = window.agentRecordsProbe.records!;
    projects.attempts[0]!.send({ change: { case: 'all', value: { projects: [project] } } });
    agents.attempts[0]!.send({ change: { case: 'all', value: { agents: [lead] } } });
  }, { project, lead });
  await expect.poll(async () => (await read(page)).ready).toBe(true);

  await page.evaluate(({ lead, working }) => {
    const probe = window.agentRecordsProbe.records!;
    probe.rememberAttempt(lead.id);
    probe.agents.attempts[0]!.send({ change: { case: 'saved', value: { ...lead, state: working } } });
  }, { lead, working: AgentState.WORKING });
  await consumed(page, 'agents');
  expect(await read(page)).toMatchObject({ sameAttempt: true, agent: { state: AgentState.WORKING } });

  await page.evaluate(({ lead, aborted }) => {
    const probe = window.agentRecordsProbe.records!;
    probe.hold();
    probe.agents.attempts[0]!.send({ change: { case: 'saved', value: { ...lead, name: 'Retired attempt marker' } } });
    probe.agents.attempts[0]!.send(aborted);
  }, { lead, aborted: Code.Aborted });
  await expect.poll(() => page.evaluate(() => window.agentRecordsProbe.records!.held())).toBe(true);
  await consumed(page, 'agents');
  await page.clock.runFor(1000);
  await expect.poll(() => page.evaluate(() => window.agentRecordsProbe.records!.agents.attempts.length)).toBe(2);
  expect(await read(page)).toMatchObject({ initialized: false, ready: false, awaiting: true });

  await page.evaluate((lead) => {
    window.agentRecordsProbe.records!.agents.attempts[1]!.send({ change: { case: 'all', value: { agents: [lead] } } });
  }, { ...lead, name: 'Replacement attempt marker', state: AgentState.IDLE });
  await consumed(page, 'agents', 1);
  expect(await read(page)).toMatchObject({ ready: true, sameAttempt: false, agent: { name: 'Replacement attempt marker' } });
  expect.soft(await page.evaluate(() => window.agentRecordsProbe.records!.release()),
    'A decoded callback of the retired attempt returns false after the new snapshot.').toBe(false);
  expect(await read(page)).toMatchObject({ ready: true, agent: { name: 'Replacement attempt marker' } });

  await page.evaluate((id) => {
    window.agentRecordsProbe.records!.agents.attempts[1]!.send({ change: { case: 'removedId', value: id } });
  }, lead.id);
  await consumed(page, 'agents', 1);
  expect(await read(page)).toMatchObject({ initialized: true, ready: false, awaiting: true, agent: undefined });
});

recordsTest('record watches retain generated choice changes', async ({ page, openRecords }) => {
  await openRecords();
  await expect.poll(() => page.evaluate(() => window.agentRecordsProbe.records!.choices.attempts.length),
    { message: 'The production record binding opens the harness choices watch.' }).toBe(1);
  await page.evaluate((choice) => {
    window.agentRecordsProbe.records!.choices.attempts[0]!.send({ change: { case: 'saved', value: choice } });
  }, choice);
  await consumed(page, 'choices');
  expect((await read(page)).choices).toBeUndefined();

  await page.evaluate((choice) => {
    window.agentRecordsProbe.records!.choices.attempts[0]!.send({ change: { case: 'all', value: { choices: [choice] } } });
  }, choice);
  await consumed(page, 'choices');
  expect((await read(page)).choices).toMatchObject([choice]);

  const unavailable = { ...choice, result: { case: 'failure', value: HarnessDescriptionFailure.ADAPTER_MISSING } as const };
  await page.evaluate((choice) => {
    window.agentRecordsProbe.records!.choices.attempts[0]!.send({ change: { case: 'saved', value: choice } });
  }, unavailable);
  await consumed(page, 'choices');
  expect((await read(page)).choices).toMatchObject([unavailable]);

  await page.evaluate((id) => {
    window.agentRecordsProbe.records!.choices.attempts[0]!.send({ change: { case: 'removedId', value: id } });
  }, choice.id);
  await consumed(page, 'choices');
  expect((await read(page)).choices).toEqual([]);
});
