import { WEB_CONTRACT } from '@lgtm/api/revision';
import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import { Code, ConnectError, type HandlerContext } from '@connectrpc/connect';
import { AgentService } from '@lgtm/api/agents';
import { ChatService } from '@lgtm/api/chats';
import { RunnerService, RunnerState } from '@lgtm/api/runners';
import { ProjectService } from '@lgtm/api/projects';
import { SessionService } from '@lgtm/api/session';
import { SettingsService, UnfiledReason, type AddSessionReportRequest } from '@lgtm/api/settings';
import { expect } from '@playwright/test';
import { serveAgentServer } from './support/agent-server';
import { serveWebsite, test } from './support/repository-server';

const untilAborted = (signal: AbortSignal) => new Promise<void>((done) => {
  if (signal.aborted) done();
  else signal.addEventListener('abort', () => done(), { once: true });
});

async function reportsServer(pageOrigin: string, dashboard = false) {
  const approved = new Set<string>();
  type Content = { text: string; repositoryId: string; profile: string };
  const revisions: { number: number; content?: Content; received: number; lastAgentId: string }[] = [];
  const revise = (content?: Content) => revisions.unshift({ number: revisions.length + 1, received: 0, lastAgentId: '',
    content: content && { text: content.text, repositoryId: content.repositoryId, profile: content.profile } });
  const repos = ['shop', 'studio'].map(id => ({ id, name: id, mainBranch: 'main',
    folders: [{ id: 'folder-' + id, runnerId: 'machine', resolvedPath: '/checkout/' + id }] }));
  const keys: (string | null)[] = [];
  const record = (context: HandlerContext) => keys.push(context.requestHeader.get('Lgtm-Request-Key'));
  const configurations: { enabled: boolean; automaticReview: boolean }[] = [];
  const reads: { query: string; reportId: string }[] = [];
  const dismissed: string[] = [];
  const deleted: string[] = [];
  const lessons: Omit<AddSessionReportRequest, '$typeName'>[] = [];
  const when = timestampFromMs(Date.parse('2026-12-12T12:00:00Z'));
  const automatic = { id: 'automatic', createdAt: when, automatic: true, outcome: 'The agent stopped after a restart.', assignments: ['1.1 Review the parser', ''] };
  let reviews = 0;
  // A test can hold or refuse the next answers, and leave a model review queued.
  const answers: { read?: () => Promise<void>; configure?: () => Promise<void>; modelReviewState?: string } = {};
  const peer = await serveAgentServer({
    pageOrigin, tls: true,
    routes(router) {
      router.rpc(SessionService.method.getServer, () => ({
        product: 'lgtm-studio', contract: WEB_CONTRACT, signedIn: true, services: [ProjectService.typeName, SettingsService.typeName, ...(dashboard ? [AgentService.typeName, ChatService.typeName] : [])],
      }));
      router.rpc(RunnerService.method.watchRunners, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { runners: dashboard ? [{ id: 'machine', name: 'Desktop', state: RunnerState.ONLINE }] : [] } } };
        await untilAborted(signal);
      });
      router.rpc(ProjectService.method.watchRepositories, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { repositories: dashboard ? repos : [] } } };
        await untilAborted(signal);
      });
      router.rpc(SettingsService.method.watchServiceSettings, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { views: [{ settings: { revision: 1n, firstRunDone: true } }] } } };
        await untilAborted(signal);
      });
      router.rpc(ProjectService.method.watchProjects, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { projects: [] } } };
        await untilAborted(signal);
      });
      router.rpc(AgentService.method.watchAgents, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { agents: [] } } };
        await untilAborted(signal);
      });
      router.rpc(SettingsService.method.approveSessionSuggestion, ({ id, apply }, context) => {
        record(context);
        approved.add(id);
        if (apply) revise(apply);
        return {};
      });
      router.rpc(SettingsService.method.listInstructionChanges, () => ({
        changes: revisions.length ? [{ id: 'change', suggestion: 'Check shop before launch',
          revisions: revisions.map(r => ({ ...r, savedAt: when, lastReceivedAt: r.received ? when : undefined })) }] : [],
      }));
      router.rpc(SettingsService.method.saveInstructionChange, ({ revision, content }, context) => {
        record(context);
        expect(revision).toBe(revisions[0]?.number);
        revise(content);
        return {};
      });
      router.rpc(SettingsService.method.listSessionReports, async ({ query, reportId, suggestionOffset, repositoryId, approved: decided }) => {
        const saved = configurations.at(-1);
        if (dashboard) {
          const suggestions = repos.filter(r => (!repositoryId || repositoryId === r.id) && approved.has(r.id) === decided &&
            !dismissed.includes(r.id)).map(r => ({ id: r.id, suggestion: 'Check ' + r.id + ' before launch',
              category: 'product', repositoryId: r.id, reportIds: [r.id], evidenceCount: 1 }));
          return { enabled: true, suggestions, suggestionCount: suggestions.length,
            reports: reportId ? [{ id: reportId, repositoryId: reportId, outcome: 'Could not start ' + reportId }] : [] };
        }
        reads.push({ query, reportId });
        await answers.read?.();
        const lesson = lessons.at(-1);
        const all = lesson ? [{ ...lesson, id: 'manual', createdAt: when }, automatic] : [automatic];
        const reports = all.filter((row) => !deleted.includes(row.id) &&
          (reportId ? row.id === reportId : row.outcome.toLowerCase().includes(query.toLowerCase())));
        const suggestions = reviews && lesson && !deleted.includes('manual') && !dismissed.includes('manual')
          ? [{ id: 'manual', suggestion: lesson.improvement, reportIds: ['manual'] }] : [];
        if (suggestionOffset === 100) return { ...saved, modelReviewState: answers.modelReviewState, reports, suggestions: [{ id: 'prior', suggestion: 'Check the older step.', reportIds: ['manual'] }] };
        const unfiled = saved?.enabled ? [{ agentId: 'builder-1', reason: UnfiledReason.NO_ANSWER, recordedAt: when, assignments: ['1.2 Review the lexer', '1.3 Review the printer'] },
          { agentId: 'builder-2', reason: UnfiledReason.MACHINE_REMOVED, recordedAt: when }] : [];
        return { ...saved, modelReviewState: answers.modelReviewState, reports, suggestions, unfiled, hasMoreSuggestions: !!suggestions.length, lastReviewAt: reviews ? when : undefined };
      });
      router.rpc(SettingsService.method.configureSessionReports, async ({ enabled, automaticReview }, context) => {
        record(context);
        await answers.configure?.();
        configurations.push({ enabled, automaticReview });
        return {};
      });
      router.rpc(SettingsService.method.addSessionReport, ({ $typeName, ...body }, context) => {
        record(context);
        lessons.push(body);
        return {};
      });
      router.rpc(SettingsService.method.reviewSessionReports, (_, context) => {
        record(context);
        reviews++;
        return {};
      });
      router.rpc(SettingsService.method.dismissSessionSuggestion, ({ id }, context) => {
        record(context);
        dismissed.push(id);
        return {};
      });
      router.rpc(SettingsService.method.deleteSessionReport, ({ id }, context) => {
        record(context);
        deleted.push(id);
        return {};
      });
    },
  });
  return { ...peer, answers, approved, revisions, configurations, reads, lessons, deleted, dismissed, keys, automatic, reviews: () => reviews };
}

test.use({ ignoreHTTPSErrors: true });
test('Session reports keep evidence searchable after recording stops and separate dismissal from deletion', async ({ page, website }, info) => {
  const web = await serveWebsite(website);
  try {
    const server = await reportsServer(web.origin);
    try {
      if (info.project.name === 'phone') await page.setViewportSize({ width: 320, height: 720 });
      await page.addInitScript((origin) => localStorage.setItem('lgtm:server', origin), server.origin);
      await page.goto(web.origin + '/#/settings?section=reports');
      const pane = page.locator('.svc-pane');
      const fits = async () => {
        await expect.poll(() => pane.evaluate((el) => el.scrollWidth - el.clientWidth)).toBeLessThanOrEqual(1);
      };
      const button = (name: string) => pane.getByRole('button', { name, exact: true });
      const record = pane.getByRole('checkbox', { name: 'Record session reports' });
      const daily = pane.getByRole('checkbox', { name: 'Review daily' });
      await expect(pane.getByRole('heading', { name: 'Session reports', exact: true })).toBeVisible();
      await expect(record).not.toBeChecked();
      await expect(daily).toBeHidden();
      await expect(pane.getByText(server.automatic.outcome, { exact: true })).toBeVisible();
      await fits();
      expect(server.keys).toEqual([]);
      await record.click();
      await expect(record).toBeChecked();
      const missing = pane.getByRole('listitem').filter({ hasText: 'builder-1' });
      await expect(missing).toContainText('The agent did not answer in five minutes.');
      await expect(missing).toContainText('1.2 Review the lexer');
      await expect(missing).toContainText('1.3 Review the printer');
      await expect(pane.getByRole('listitem').filter({ hasText: 'builder-2' })).toContainText('The machine was removed before the report.');
      await expect(pane.getByText('1.1 Review the parser', { exact: true })).toBeVisible();
      await expect(pane.getByText('Work without a task', { exact: true })).toBeVisible();
      await fits();
      await expect(daily).toBeEnabled();
      await daily.click();
      await expect(daily).toBeChecked();
      await expect.poll(() => server.configurations).toEqual([
        { enabled: true, automaticReview: false }, { enabled: true, automaticReview: true },
      ]);

      const lesson = {
        outcome: 'The packaging check failed.',
        whatWentWrong: 'A prerequisite was missing.',
        prevention: 'Check the tools first.',
        improvement: 'Improve the setup skill for ' + 'a'.repeat(128),
      };
      const outcome = pane.getByLabel('Outcome', { exact: true });
      await button('Add notes to this session').click();
      await expect(outcome).toHaveValue(server.automatic.outcome);
      await button('Cancel').click();
      await button('Add report').click();
      await expect(outcome).toHaveValue('');
      await expect(button('Save report')).toBeDisabled();
      await outcome.fill('é'.repeat(1001));
      await button('Save report').click();
      await expect(pane.getByRole('alert')).toContainText('2,000 bytes');
      expect(server.lessons).toEqual([]);
      await outcome.fill(lesson.outcome);
      await page.getByLabel('What went wrong', { exact: true }).fill(lesson.whatWentWrong);
      await page.getByLabel('Prevention', { exact: true }).fill(lesson.prevention);
      await page.getByLabel('Suggested improvement', { exact: true }).fill(lesson.improvement);
      await fits();
      await page.getByRole('button', { name: 'Save report' }).click();
      await expect(pane.getByText(lesson.outcome, { exact: true })).toBeVisible();
      expect(server.lessons).toMatchObject([lesson]);
      expect(server.reviews()).toBe(0);
      await button('Review now').click();
      await expect(button('View report 1')).toBeVisible();
      expect(server.reviews()).toBe(1);
      await button('Older suggestions').click();
      await expect(pane.getByText('Check the older step.')).toBeVisible();
      await button('Newer suggestions').click();
      await expect(button('Older suggestions')).toBeVisible();
      await fits();

      // A suggestion must open its evidence even when the current search excludes that report.
      const search = pane.getByLabel('Search reports', { exact: true });
      await search.fill('é'.repeat(129));
      await button('Search').click();
      await expect(pane.getByRole('alert')).toContainText('256 bytes');
      expect(server.reads.at(-1)?.query).toBe('');
      await search.fill('restart');
      await button('Search').click();
      await expect(pane.getByText(lesson.outcome, { exact: true })).toHaveCount(0);
      expect(server.reads.at(-1)?.query).toBe('restart');
      await button('View report 1').click();
      await expect(page.getByText(lesson.outcome, { exact: true })).toBeVisible();
      expect(server.reads.at(-1)?.reportId).toBe('manual');
      await fits();
      await button('Back to results').click();
      await expect(pane.getByText(server.automatic.outcome, { exact: true })).toBeVisible();
      await expect(search).toHaveValue('restart');
      await button('Dismiss').click();
      await expect(button('Dismiss')).toHaveCount(0);
      expect(server.dismissed).toEqual(['manual']);
      expect(server.deleted).toEqual([]);

      await record.click();
      await expect(record).not.toBeChecked();
      await expect(daily).toBeHidden();
      await expect.poll(() => server.configurations.at(-1)).toEqual({ enabled: false, automaticReview: false });
      await search.fill('packaging');
      await button('Search').click();
      await expect.poll(() => server.reads.at(-1)).toEqual({ query: 'packaging', reportId: '' });
      await expect(pane.getByText(lesson.outcome, { exact: true })).toBeVisible();
      await button('Delete').click();
      const dialog = page.getByRole('dialog');
      await dialog.getByRole('button', { name: 'Cancel' }).click();
      expect(server.deleted).toEqual([]);
      await button('Delete').click();
      await dialog.getByRole('button', { name: 'Delete' }).click();
      await expect(pane.getByText(lesson.outcome, { exact: true })).toHaveCount(0);
      expect(server.deleted).toEqual(['manual']);
      expect(server.keys).toHaveLength(7);
      expect(server.keys.every(Boolean)).toBe(true);
      expect(new Set(server.keys).size).toBe(server.keys.length);
    } finally {
      await server.stop();
    }
  } finally {
    await web.stop();
  }
});

test('Session report settings keep a choice through slow saves, failed reads and background reads', async ({ page, website }) => {
  const web = await serveWebsite(website);
  try {
    const server = await reportsServer(web.origin);
    try {
      await page.addInitScript((origin) => localStorage.setItem('lgtm:server', origin), server.origin);
      await page.goto(web.origin + '/#/settings?section=reports');
      const pane = page.locator('.svc-pane');
      const record = pane.getByRole('checkbox', { name: 'Record session reports' });
      const daily = pane.getByRole('checkbox', { name: 'Review daily' });
      const gate = () => {
        let open = () => {};
        const passed = new Promise<void>((done) => { open = done; });
        return { open, passed };
      };
      await expect(record).not.toBeChecked();

      // A slow save shows the choice at once, and a failed read after it does not take the choice back.
      const save = gate();
      server.answers.configure = () => save.passed;
      await record.click();
      await expect(daily).toBeVisible();
      await expect(record).toBeChecked();
      await expect(record).toBeDisabled();
      expect(server.configurations).toEqual([]);
      server.answers.read = () => Promise.reject(new ConnectError('The read failed.', Code.Internal));
      save.open();
      await expect(pane.getByRole('alert')).toContainText('could not load');
      await expect(record).toBeChecked();
      await expect(record).toBeEnabled();
      server.answers.read = undefined;
      server.answers.modelReviewState = 'queued';
      await pane.getByRole('button', { name: 'Try again' }).click();
      await expect(pane.getByRole('alert')).toHaveCount(0);

      // A click during the scheduled read is saved, and the older answer of that read changes nothing.
      const read = gate();
      server.answers.read = () => read.passed;
      const before = server.reads.length;
      await expect.poll(() => server.reads.length, { timeout: 10_000 }).toBeGreaterThan(before);
      await expect(daily).toBeEnabled();
      server.answers.read = undefined;
      await daily.click();
      await expect(daily).toBeChecked();
      await expect.poll(() => server.configurations.at(-1)).toEqual({ enabled: true, automaticReview: true });
      read.open();
      await page.waitForTimeout(300);
      await expect(daily).toBeChecked();

      // A refused save shows the saved choice again.
      server.answers.configure = () => Promise.reject(new ConnectError('Choose a machine first.', Code.InvalidArgument));
      await daily.click();
      await expect(pane.getByRole('alert')).toContainText('Choose a machine first.');
      await expect(daily).toBeChecked();
      expect(server.configurations).toHaveLength(2);
      expect(new Set(server.keys).size).toBe(server.keys.length);
    } finally { await server.stop(); }
  } finally { await web.stop(); }
});

test('Recommendations open evidence and keep repository decisions separate on Home and Command center', async ({ page, website }, info) => {
  const web = await serveWebsite(website);
  try {
    const server = await reportsServer(web.origin, true);
    try {
      if (info.project.name === 'phone') await page.setViewportSize({ width: 320, height: 720 });
      await page.addInitScript((origin) => localStorage.setItem('lgtm:server', origin), server.origin);
      await page.goto(web.origin + '/#/home');
      await page.getByRole('link', { name: /Recommendations.*2/ }).click();
      const list = page.locator('.rec-list');
      await expect(list.locator('article')).toHaveCount(2);
      await list.getByRole('combobox').selectOption('shop');
      await expect(list.locator('article')).toHaveCount(1);
      await list.getByRole('button', { name: '1 report' }).click();
      await expect(list.getByText('Could not start shop')).toBeVisible();
      await list.getByRole('button', { name: 'Discuss' }).click();
      await expect(list.locator('textarea')).toHaveValue(/read-only/);
      await list.getByRole('button', { name: 'Cancel' }).click();
      await list.getByRole('button', { name: 'Approve', exact: true }).click();
      const form = list.locator('.rec-change');
      const wording = form.getByLabel('Text for the agents');
      await expect(wording).toHaveValue('Check shop before launch');
      await expect(form.getByLabel('Repository', { exact: true })).toHaveValue('shop');
      await wording.fill('Run the launch check first.');
      await form.getByLabel('Agents', { exact: true }).selectOption('test-writer');
      await form.getByRole('button', { name: 'Apply to agents' }).click();
      await expect.poll(() => server.approved.has('shop')).toBe(true);
      expect(server.revisions).toMatchObject([{ content: { text: 'Run the launch check first.', repositoryId: 'shop', profile: 'test-writer' } }]);
      await list.getByRole('button', { name: 'Approved', exact: true }).click();
      const applied = list.locator('.rec-applied article');
      await expect(applied).toContainText('Test writer');
      await expect(applied).toContainText('No agent has received it yet');
      await info.attach('applied', { body: await page.screenshot(), contentType: 'image/png' });
      Object.assign(server.revisions[0]!, { received: 1, lastAgentId: 'tester-1' });
      await applied.getByRole('button', { name: 'Edit' }).click();
      await wording.fill('Run the launch check twice.');
      await form.getByLabel('Repository', { exact: true }).selectOption('');
      await form.getByRole('button', { name: 'Save revision' }).click();
      await expect(applied).toContainText('Revision 2');
      await expect(applied).toContainText('All repositories');
      await applied.getByRole('button', { name: 'History' }).click();
      await applied.getByRole('listitem').getByRole('button', { name: 'Restore this revision' }).click();
      await expect(applied).toContainText('Revision 3');
      await expect(applied).toContainText('Run the launch check first.');
      Object.assign(server.revisions[0]!, { received: 1, lastAgentId: 'tester-1' });
      await list.getByRole('button', { name: 'Pending', exact: true }).click();
      await list.getByRole('button', { name: 'Approved', exact: true }).click();
      await expect(applied).toContainText('Received by 1 start, last by tester-1');
      await applied.getByRole('button', { name: 'Withdraw' }).click();
      await expect(applied).toContainText('Withdrawn');
      expect(server.revisions[0]!.content).toBeUndefined();
      await list.getByRole('button', { name: 'Start work' }).click();
      await expect(list.locator('textarea')).toHaveValue(/implement/);
      expect(await list.evaluate(el => el.scrollWidth - el.clientWidth)).toBeLessThanOrEqual(1);
      await page.goto(web.origin + '/#/r/studio/center');
      const widget = page.getByRole('region', { name: 'Recommendations' });
      await expect(widget.getByText('Check studio before launch')).toBeVisible();
      await expect(widget.locator('article')).toHaveCount(1);
      await widget.getByRole('button', { name: 'Dismiss' }).click();
      await expect(widget.locator('article')).toHaveCount(0);
      expect(server.dismissed).toEqual(['studio']);
      expect(server.keys.every(Boolean)).toBeTruthy();
    } finally { await server.stop(); }
  } finally { await web.stop(); }
});
