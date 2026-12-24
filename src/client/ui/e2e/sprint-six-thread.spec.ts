import { WEB_CONTRACT } from '@lgtm/api/revision';
import type { MessageInitShape } from '@bufbuild/protobuf';
import { AgentRole, AgentService, AgentState, ThreadItemKind, ToolKind, ToolStatus, type ThreadItemSchema } from '@lgtm/api/agents';
import { RunnerService, RunnerState } from '@lgtm/api/runners';
import { ProjectService } from '@lgtm/api/projects';
import { SessionService } from '@lgtm/api/session';
import { expect, type Locator, type Page } from '@playwright/test';
import { serveAgentServer } from './support/agent-server';
import { serveWebsite, test } from './support/repository-server';

type Item = MessageInitShape<typeof ThreadItemSchema>;
const machine = { id: 'history-machine', name: 'History machine', state: RunnerState.ONLINE };
const folder = { id: 'history-folder', runnerId: machine.id, resolvedPath: '/fixture/history' };
const repository = { id: 'history-repository', name: 'History repository', mainBranch: 'main', folders: [folder] };
const project = {
  id: 'history-project', name: 'History project', leadAgentId: 'history-lead',
  repositoryId: repository.id, folderId: folder.id, runnerId: machine.id,
};
const lead = {
  id: project.leadAgentId, name: 'History lead', role: AgentRole.PROJECT_LEAD, projectId: project.id,
  runnerId: machine.id, harness: 'claude', state: AgentState.IDLE,
};
const preview = 'Compile the fixture\nLast line of preview';
const output = 'Full output starts here\n' + 'x'.repeat(300 * 1024) + '\n<fixture> Full output ends here';
const untilAborted = (signal: AbortSignal) => new Promise<void>((done) => {
  if (signal.aborted) done();
  else signal.addEventListener('abort', () => done(), { once: true });
});

async function openThread(
  page: Page, website: string, items: Item[], history: Item[] = [], outputs = new Map<bigint, { text: string; cut: boolean }>(),
) {
  const web = await serveWebsite(website);
  const pageRequests: bigint[] = [];
  const outputRequests: bigint[] = [];
  const revision = items.at(-1)!.number!;
  const peer = await serveAgentServer({
    pageOrigin: web.origin,
    routes(router) {
      router.rpc(SessionService.method.getServer, () => ({
        product: 'lgtm-studio', contract: WEB_CONTRACT, signedIn: true, services: [ProjectService.typeName, AgentService.typeName],
      }));
      router.rpc(RunnerService.method.watchRunners, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { runners: [machine] } } };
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
      router.rpc(AgentService.method.watchAgents, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { agents: [{ ...lead, threadRevision: revision }] } } };
        await untilAborted(signal);
      });
      router.rpc(AgentService.method.watchThread, async function* ({ agentId }, { signal }) {
        expect(agentId).toBe(lead.id);
        yield { change: { case: 'all', value: { items, threadRevision: revision, hasOlderItems: history.length > 0 } } };
        await untilAborted(signal);
      });
      router.rpc(AgentService.method.watchHarnessChoices, async function* () {
        yield { change: { case: 'all', value: { choices: [] } } };
      });
      router.rpc(AgentService.method.listThreadItems, ({ agentId, before }) => {
        expect(agentId).toBe(lead.id);
        pageRequests.push(before);
        const older = history.filter(({ number }) => number! < before);
        return { items: older.slice(-200), hasOlderItems: older.length > 200 };
      });
      router.rpc(AgentService.method.getToolOutput, ({ agentId, item }) => {
        expect(agentId).toBe(lead.id);
        outputRequests.push(item);
        return outputs.get(item) ?? { text: output, cut: true };
      });
    },
  });
  const close = () => Promise.all([web.stop(), peer.stop()]);
  try {
    await page.route('**/*', (route) => {
      const origin = new URL(route.request().url()).origin;
      return origin === web.origin || origin === peer.origin ? route.continue() : route.abort();
    });
    await page.addInitScript((origin) => localStorage.setItem('lgtm:server', origin), peer.origin);
    await page.goto(web.origin + '/#/p/' + project.id + '/end-result');
    const toggle = page.getByRole('button', { name: /^(Show|Hide) the conversation with the project lead$/i });
    await expect(toggle).toBeVisible();
    if (await toggle.getAttribute('aria-pressed') === 'false') await toggle.click();
    const thread = page.getByRole('region', { name: lead.name, exact: true }).locator('.mc-thread');
    return { thread, pageRequests, outputRequests, close };
  } catch (error) {
    await close();
    throw error;
  }
}

function command(number: bigint, title: string, text: string, outputBytes: bigint): Item {
  return {
    number, turn: 1n, threadRevision: number, kind: ThreadItemKind.TOOLS,
    content: { case: 'tool', value: { title, kind: ToolKind.EXECUTE, preview: text, status: ToolStatus.COMPLETED, outputBytes } },
  };
}

// An open call draws its whole title in a block of its own, above the preview of the output.
const previewOf = (call: Locator) => call.locator('pre:not([tabindex])');

test('a tool shows its kind and preview and fetches the whole output on opening', async ({ page, website }) => {
  // A preview without any stored output offers nothing more to open.
  const short = command(1n, 'A short command', 'café', 0n);
  const long = command(2n, 'Build the fixture', preview, BigInt(output.length));
  const rig = await openThread(page, website, [short, long]);
  try {
    await rig.thread.locator('.mc-act > summary').click();
    const longCall = rig.thread.locator('li').filter({ hasText: 'Build the fixture' });
    await expect(longCall.getByText('Execute', { exact: true })).toBeVisible();
    await longCall.locator('summary').click();
    await expect(previewOf(longCall)).toHaveText(preview);
    const shortCall = rig.thread.locator('li').filter({ hasText: 'A short command' });
    await shortCall.locator('summary').click();
    await expect(previewOf(shortCall)).toHaveText('café');
    await expect(shortCall.getByRole('button', { name: 'Open whole output' })).toHaveCount(0);
    expect(rig.outputRequests).toEqual([]);

    const open = longCall.getByRole('button', { name: 'Open whole output' });
    await open.click();
    const panel = page.getByRole('dialog', { name: 'Whole output' });
    await expect(panel).toBeVisible();
    await expect(panel.getByText('The output was cut short.')).toBeVisible();
    expect(await panel.locator('pre').evaluate((pre, fullText) => pre.textContent === fullText, output)).toBe(true);
    expect(rig.outputRequests).toEqual([2n]);
    await page.keyboard.press('Escape');
    await expect(panel).toHaveCount(0);
    await expect(open).toBeFocused();
  } finally {
    await rig.close();
  }
});

test('a short output whose preview starts with a place line can still be opened whole', async ({ page, website }) => {
  // The runner's preview is the command line followed by the last 8 lines, so it is longer than the 60 bytes of the
  // whole output, yet the first 4 lines appear only in the whole output.
  const commandLine = 'cd src/client/ui && pnpm exec playwright test sprint-six-thread.spec.ts --project desktop';
  const lines = Array.from({ length: 12 }, (_, index) => 'ln' + String(index + 1).padStart(2, '0'));
  const whole = lines.map((line) => line + '\n').join('');
  const tail = [commandLine, ...lines.slice(-8)].join('\n');
  const run = command(1n, 'Run the browser checks', tail, BigInt(whole.length));
  const rig = await openThread(page, website, [run], [], new Map([[1n, { text: whole, cut: false }]]));
  try {
    expect(whole.length).toBe(60);
    expect(tail.length).toBeGreaterThan(whole.length);
    // A run of one call draws the call itself as the run.
    const call = rig.thread.locator('.mc-act').filter({ hasText: 'Run the browser checks' });
    await call.locator('summary').first().click();
    await expect(previewOf(call)).toHaveText(tail);
    await call.getByRole('button', { name: 'Open whole output' }).click();
    const panel = page.getByRole('dialog', { name: 'Whole output' });
    await expect(panel.locator('pre')).toHaveText(whole);
    await expect(panel.getByText('The output was cut short.')).toHaveCount(0);
    expect(rig.outputRequests).toEqual([1n]);
  } finally {
    await rig.close();
  }
});

test('scrolling to the top loads 1,300 items in order and keeps the first visible message in place', async ({ page, website }) => {
  const labels = Array.from({ length: 1300 }, (_, index) => 'History message ' + (index + 1));
  const items = labels.map((value, index): Item => {
    const number = BigInt(index + 1);
    return { number, turn: number, threadRevision: number, kind: ThreadItemKind.USER, content: { case: 'text', value } };
  });
  const rig = await openThread(page, website, items.slice(-500), items.slice(0, -500));
  try {
    const messages = rig.thread.locator('.mc-msg.mine');
    await expect(messages).toHaveCount(500);
    expect(rig.pageRequests).toEqual([]);

    for (const before of [801, 601, 401, 201]) {
      const offset = await rig.thread.evaluate((thread) => {
        thread.scrollTop = 0;
        return thread.querySelector('.mc-msg.mine')!.getBoundingClientRect().top - thread.getBoundingClientRect().top;
      });
      await expect(messages.first()).toHaveText(labels[before - 201]!);
      const oldFirst = messages.filter({ has: page.getByText(labels[before - 1]!, { exact: true }) });
      const after = await oldFirst.evaluate((row) => row.getBoundingClientRect().top - row.closest('.mc-thread')!.getBoundingClientRect().top);
      expect(Math.abs(after - offset)).toBeLessThanOrEqual(2);
    }

    await expect(messages).toHaveText(labels);
    await expect(rig.thread.locator('[data-older]')).toHaveCount(0);
    expect(rig.pageRequests).toEqual([801n, 601n, 401n, 201n]);
    expect(rig.outputRequests).toEqual([]);
  } finally {
    await rig.close();
  }
});
