import { WEB_CONTRACT } from '@lgtm/api/revision';
import { AgentService } from '@lgtm/api/agents';
import { ClientService, ClientState, type WatchClientsResponseSchema } from '@lgtm/api/clients';
import { ProjectService } from '@lgtm/api/projects';
import { SessionService } from '@lgtm/api/session';
import { SignInKind, SignInMachineState, SignInService } from '@lgtm/api/signins';
import {
  AccountLimitSignal, UsageDimension, UsageFindingAction, UsageFindingState, UsageGuardrailScope, UsageService,
  type ActOnUsageFindingRequest, type ClearAccountUsageRestrictionRequest, type GetUsageRequest, type UsageFindingSchema, type WatchAccountUsageResponseSchema,
} from '@lgtm/api/usage';
import { timestampDate, timestampFromMs } from '@bufbuild/protobuf/wkt';
import type { MessageInitShape } from '@bufbuild/protobuf';
import { Code, ConnectError } from '@connectrpc/connect';
import { expect, type Page } from '@playwright/test';
import { controlledAgentWatch, serveAgentServer } from './support/agent-server';
import { controlledWatch, serveWebsite, test } from './support/repository-server';

// Stage 1, part 4, item s1-usage-web: the live Usage page, the bell's account warnings, the breakdown and the
// owner's actions on a finding, against a scripted server that offers the Usage service.
const exact = { exact: true };
// Wednesday 2 December 2026, 10:00 in Berlin. The week starts on Monday 30 November in the browser's time zone.
const NOW = Date.parse('2026-12-02T09:00:00Z');
const MIN = 60_000;
const ts = (ms: number) => timestampFromMs(ms);

const host = { id: 'host', name: 'Build box', state: ClientState.ONLINE, hostsServer: true, agentLimit: 4 };
const spare = { id: 'spare', name: 'Spare box', state: ClientState.ONLINE, agentLimit: 4 };
const folder = { id: 'usage-folder', clientId: host.id, resolvedPath: '/fixture/usage' };
const repository = { id: 'usage-repo', name: 'Usage repository', folders: [folder] };
const claudeId = 'a'.repeat(64);
const codexId = 'b'.repeat(64);
const namedSignInId = '7c5b409d-bac6-4e87-aeef-8b3011edb694';

type AccountFrame = MessageInitShape<typeof WatchAccountUsageResponseSchema>;
type AccountChange = NonNullable<AccountFrame['change']>;
type AccountInit = Extract<AccountChange, { case: 'saved' }>['value'];
const claude = (usedBasisPoints: number, observedAt = NOW - 2 * MIN): AccountInit => ({
  id: 'host/claude', accountId: claudeId, clientId: host.id, harness: 'claude', signedIn: true, observedAt: ts(observedAt), limits: [
    { key: 'five_hour', windowMinutes: 300, usedBasisPoints, observedAt: ts(observedAt), resetsAt: ts(NOW + 90 * MIN), signal: AccountLimitSignal.ALLOWED },
    { key: 'seven_day', windowMinutes: 10080, usedBasisPoints: 4000, observedAt: ts(observedAt), resetsAt: ts(NOW + 3 * 24 * 60 * MIN), signal: AccountLimitSignal.ALLOWED },
  ],
});
// A reading from an hour ago, and a percentage without a reset that is no longer known after 30 minutes.
const codex: AccountInit = {
  id: 'host/codex', accountId: codexId, clientId: host.id, harness: 'codex', signedIn: true, observedAt: ts(NOW - 60 * MIN), limits: [
    { key: 'codex/primary', windowMinutes: 300, usedBasisPoints: 9500, observedAt: ts(NOW - 60 * MIN), signal: AccountLimitSignal.ALLOWED },
  ],
};
const unread: AccountInit = { id: 'spare/claude', accountId: '', clientId: spare.id, harness: 'claude', signedIn: true, limits: [] };

const amount = (tokens: bigint, priced = tokens, usd?: bigint) => ({ tokens, pricedTokens: priced, estimatedUsdMicros: usd });
const finding: MessageInitShape<typeof UsageFindingSchema> = {
  id: 'finding-1', repositoryId: repository.id, projectId: 'usage-project', stageKey: 'build', title: 'The review of task 3 ran three automated rounds',
  cause: 'Each round found a new major problem in the same file.', completedReviewRounds: 3, amount: amount(1_200_000n, 1_200_000n, 18_000_000n),
  from: ts(Date.parse('2026-10-01T08:00:00Z')), until: ts(Date.parse('2026-11-20T08:00:00Z')), state: UsageFindingState.OPEN,
  guardrail: { workflowStepKey: 'review', maxAutomatedReviewRounds: 2 },
};

const untilAborted = (signal: AbortSignal) => new Promise<void>((done) => {
  if (signal.aborted) done();
  else signal.addEventListener('abort', () => done(), { once: true });
});

const usageTest = test.extend<{ rig: Awaited<ReturnType<typeof peer>> & { websiteOrigin: string } }>({
  rig: async ({ page, website }, use) => {
    const web = await serveWebsite(website);
    try {
      const server = await peer(web.origin);
      try {
        const allowed = new Set([web.origin, server.origin]);
        await page.route('**/*', (route) => allowed.has(new URL(route.request().url()).origin) ? route.continue() : route.abort());
        await page.addInitScript((origin) => localStorage.setItem('lgtm:server', origin), server.origin);
        await page.clock.setFixedTime(NOW);
        await use({ ...server, websiteOrigin: web.origin });
      } finally {
        await server.close();
      }
    } finally {
      await web.stop();
    }
  },
});
usageTest.use({ timezoneId: 'Europe/Berlin', ignoreHTTPSErrors: true });

async function peer(pageOrigin: string) {
  const clients = controlledWatch<MessageInitShape<typeof WatchClientsResponseSchema>>();
  const accounts = controlledWatch<AccountFrame>();
  let accountRows: Map<string, AccountInit> | undefined;
  const sendAccountChange = (frame: { change: AccountChange }) => {
    const { change } = frame;
    if (change.case === 'all') accountRows = new Map(change.value.accounts?.map((row) => [row.id!, row]));
    else if (change.case === 'saved') accountRows?.set(change.value.id!, change.value);
    else if (change.case === 'removedId') accountRows?.delete(change.value);
    accounts.attempts.at(-1)?.send(frame);
  };
  const agents = controlledAgentWatch(AgentService.method.watchAgents);
  const thread = controlledAgentWatch(AgentService.method.watchThread);
  const checks: string[] = [];
  const usage: GetUsageRequest[] = [];
  const actions: { body: ActOnUsageFindingRequest; key: string | null }[] = [];
  const clears: { body: ClearAccountUsageRestrictionRequest; key: string | null }[] = [];
  // How many of the next actions the server refuses.
  const refusals = { next: 0 };
  let current = { ...finding };
  let offersSignIns = false;
  // HTTP/2, as behind the owner's proxy: the page's watches and a write exceed the six connections of HTTP/1.1.
  const server = await serveAgentServer({
    pageOrigin,
    tls: true,
    routes(router) {
      router.rpc(SessionService.method.getServer, () => ({
        product: 'lgtm-studio', contract: WEB_CONTRACT, signedIn: true,
        services: [ProjectService.typeName, AgentService.typeName, UsageService.typeName, ...(offersSignIns ? [SignInService.typeName] : [])],
      }));
      router.rpc(ClientService.method.watchClients, (_, { signal }) => clients.read(signal));
      router.rpc(ProjectService.method.watchRepositories, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { repositories: [repository] } } };
        await untilAborted(signal);
      });
      router.rpc(ProjectService.method.watchProjects, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { projects: [] } } };
        await untilAborted(signal);
      });
      router.rpc(AgentService.method.watchHarnessChoices, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { choices: [] } } };
        await untilAborted(signal);
      });
      for (const endpoint of [agents, thread]) endpoint.register(router);
      router.rpc(UsageService.method.watchAccountUsage, (_, { signal }) => {
        const stream = accounts.read(signal);
        // The server starts each new watch with its latest account rows.
        if (accountRows) accounts.attempts.at(-1)!.send({ change: { case: 'all', value: { accounts: [...accountRows.values()] } } });
        return stream;
      });
      router.rpc(SignInService.method.checkSignIn, (body) => { checks.push(body.signInId); return {}; });
      router.rpc(SignInService.method.watchSignIns, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { signIns: [{
          id: namedSignInId, name: 'Claude subscription', harness: 'claude', enabled: true, kind: SignInKind.SUBSCRIPTION,
          machines: [{ clientId: host.id, state: SignInMachineState.WORKS }],
          limits: claude(10_000).limits,
        }] } } };
        await untilAborted(signal);
      });
      router.rpc(UsageService.method.clearAccountUsageRestriction, (body, context) => {
        clears.push({ body, key: context.requestHeader.get('Lgtm-Request-Key') });
        if (clears.length === 1) throw new ConnectError('The request timed out.', Code.Unavailable);
        if (body.observationRevision === '3') throw new ConnectError('The account or its usage restriction has changed.', Code.FailedPrecondition);
        return { cleared: true };
      });
      router.rpc(UsageService.method.getUsage, (request) => {
        usage.push(request);
        const total = amount(4_000_000n, 3_000_000n, 30_000_000n);
        const parent = request.filters.length ? amount(1_000_000n, 1_000_000n, 9_000_000n) : total;
        const groups = {
          [UsageDimension.PROJECT]: [
            { key: 'usage-project', label: 'Usage project', amount: amount(3_000_000n, 2_000_000n, 21_000_000n) },
            { key: 'other-project', label: 'Other project', amount: amount(1_000_000n, 1_000_000n, 9_000_000n) },
          ],
          [UsageDimension.STAGE]: [{ key: 'build', label: 'Build', amount: amount(750_000n, 750_000n, 6_000_000n) }, { key: '', label: 'Unassigned', amount: amount(250_000n, 250_000n, 3_000_000n) }],
          [UsageDimension.ACCOUNT]: [{ key: claudeId, label: 'Claude Code on Build box', amount: amount(3_000_000n, 3_000_000n, 30_000_000n) }, { key: codexId, label: 'Codex on Build box', amount: amount(600_000n, 0n) }, { key: unread.id, label: 'claude · Spare box', amount: amount(400_000n, 0n) }],
          [UsageDimension.AGENT]: [{ key: 'agent-1', label: 'Reviewer 1', amount: amount(1_200_000n, 1_200_000n, 18_000_000n) }],
        }[request.groupBy as UsageDimension.PROJECT] ?? [];
        return { periodTotal: total, parentTotal: parent, groups };
      });
      router.rpc(UsageService.method.listUsageFindings, ({ handled }) => {
        const isHandled = current.state !== UsageFindingState.OPEN;
        return { findings: handled === isHandled ? [current] : [] };
      });
      router.rpc(UsageService.method.actOnUsageFinding, (body, context) => {
        actions.push({ body, key: context.requestHeader.get('Lgtm-Request-Key') });
        if (refusals.next > 0) {
          refusals.next--;
          throw new ConnectError('The finding changed.', Code.FailedPrecondition);
        }
        const state = { [UsageFindingAction.APPLY]: UsageFindingState.APPLIED, [UsageFindingAction.DISMISS]: UsageFindingState.DISMISSED }[body.action as UsageFindingAction.APPLY] ?? UsageFindingState.OPEN;
        current = { ...current, state };
        return { finding: current };
      });
    },
  });
  return { origin: server.origin, close: server.stop, clients, accounts: { ...accounts, send: sendAccountChange }, agents, usage, actions, checks, clears, refusals,
    offerSignIns: () => { offersSignIns = true; } };
}

async function enter(page: Page, rig: Awaited<ReturnType<typeof peer>> & { websiteOrigin: string }, path: string) {
  await page.goto(`${rig.websiteOrigin}/#${path}`);
  await expect.poll(() => rig.clients.attempts.length).toBe(1);
  await expect.poll(() => rig.agents.attempts.length).toBe(1);
  rig.agents.attempts[0]!.send({ change: { case: 'all', value: { agents: [] } } });
  rig.clients.attempts[0]!.send({ change: { case: 'all', value: { clients: [host, spare] } } });
  await expect.poll(() => rig.accounts.attempts.length).toBe(1);
  return rig.accounts;
}

const iso = (ms: number) => new Date(ms).toISOString();
const period = (request: GetUsageRequest) => [iso(timestampDate(request.from!).getTime()), iso(timestampDate(request.until!).getTime())];

usageTest('the Harnesses account menu clears its rendered restriction and follows fresh provider refusals', async ({ page, rig }) => {
  rig.offerSignIns();
  const watch = await enter(page, rig, '/harnesses');
  const restricted = {
    ...claude(10_000), id: 'sign-in/' + namedSignInId, signInId: namedSignInId, clientId: '',
    ordinaryUsageAllowed: false, observationRevision: '1',
  };
  watch.send({ change: { case: 'all', value: { accounts: [restricted] } } });
  const account = page.getByRole('group', { name: 'Claude subscription', ...exact });
  const menu = account.getByRole('button', { name: 'Actions for Claude subscription' });
  const clear = page.getByRole('menuitem', { name: 'Account works again', ...exact });
  const status = account.getByText('Limit reached', exact);
  const fullWindow = account.getByRole('img', { name: '100 percent used' });
  await expect(status).toBeVisible();
  await expect(fullWindow).toBeVisible();
  await menu.click();
  await clear.click();
  await expect(page.getByText('The request timed out.', exact)).toBeVisible();
  await menu.click();
  await clear.click();
  await expect(page.getByText('LGTM Studio cleared the recorded usage restriction.', exact)).toBeVisible();
  expect(rig.clears).toHaveLength(2);
  expect(rig.clears[1]?.body).toMatchObject({ accountRowId: restricted.id, accountId: claudeId, observationRevision: '1' });
  expect(rig.clears[1]?.key).toBeTruthy();
  expect(rig.clears[1]?.key).toBe(rig.clears[0]?.key);
  await expect(status).toBeVisible();
  watch.send({ change: { case: 'saved', value: { ...restricted, observationRevision: '2', ordinaryUsageAllowed: undefined, limits: [] } } });
  await expect(status).toHaveCount(0);
  await expect(fullWindow).toHaveCount(0);
  await menu.click();
  await expect(clear).toHaveCount(0);
  await page.keyboard.press('Escape');
  watch.send({ change: { case: 'saved', value: { ...restricted, observationRevision: '3' } } });
  await expect(status).toBeVisible();
  await expect(status).toHaveAttribute('data-tip', 'The provider stopped ordinary usage.');
  await menu.click();
  await clear.click();
  await expect(page.getByText('The account or its usage restriction has changed.', exact)).toBeVisible();
  await expect(status).toBeVisible();
  expect(rig.clears[2]?.body.observationRevision).toBe('3');
  expect(rig.clears[2]?.key).not.toBe(rig.clears[1]?.key);
});

usageTest('accounts show their windows, and the bell warns once for an account near its limit until a lower reading', async ({ page, rig }) => {
  const watch = await enter(page, rig, '/home');
  watch.send({ change: { case: 'all', value: { accounts: [claude(9200), codex, unread] } } });

  // One bell entry names the account and its window, and a repeated report adds none.
  const bell = page.locator('.topbar .bell');
  await expect(bell).toHaveAccessibleName('1 · 1 account near its limit, No open requests');
  await bell.click();
  const warning = page.getByRole('menuitem', { name: /Claude Code on Build box/ });
  await expect(warning).toHaveCount(1);
  await expect(warning).toContainText('5 hours · 92 percent used');
  // The Codex reading has no reset and is an hour old, so its percentage is no longer known.
  await expect(page.getByRole('menuitem', { name: /Codex on Build box/ })).toHaveCount(0);
  await page.keyboard.press('Escape');
  watch.send({ change: { case: 'saved', value: claude(9200, NOW - MIN) } });
  await bell.click();
  await expect(page.getByRole('menuitem', { name: /Claude Code on Build box/ })).toHaveCount(1);
  await page.getByRole('menuitem', { name: /Claude Code on Build box/ }).click();
  await expect(page).toHaveURL(/#\/usage\?account=host%2Fclaude$/);

  // The account row opens, with each window's share left, its reset and the time of the reading.
  await expect(page.getByRole('heading', { name: 'Usage', ...exact })).toBeVisible();
  const accounts = page.getByRole('region', { name: 'Accounts', ...exact });
  const row = accounts.locator('#usg-acc-host\\/claude');
  await expect(row).toHaveClass(/usg-here/);
  await expect(row).toHaveClass(/usg-warns/);
  await expect(row).toContainText('Build box');
  await expect(row).toContainText('5 hours');
  await expect(row).toContainText('8% left');
  await expect(row).toContainText('Resets in 1 hr 30 min');
  await expect(row).toContainText('7 days');
  await expect(row).toContainText('60% left');
  await expect(row).toContainText('Read 1 min ago');
  const codexRow = accounts.locator('#usg-acc-host\\/codex');
  await expect(codexRow).toContainText('Not known');
  await expect(codexRow).toContainText('Read 1 hr ago · stale');
  await expect(accounts.locator('#usg-acc-spare\\/claude')).toContainText('No reading yet');
  await expect(accounts.locator('#usg-acc-spare\\/claude')).toContainText('Spare box');

  // A fresh reading below the threshold clears the warning.
  watch.send({ change: { case: 'saved', value: claude(3000, NOW - 1000) } });
  await expect(row).toContainText('70% left');
  await expect(row).not.toHaveClass(/usg-warns/);
  await expect(bell).toHaveAccessibleName('No open requests');
  await bell.click();
  await expect(page.getByRole('menuitem', { name: /Claude Code on Build box/ })).toHaveCount(0);
  await page.keyboard.press('Escape');

  // A watch that reconnects while the Usage page is open still receives account changes.
  const attempts = rig.accounts.attempts.length;
  rig.accounts.attempts[attempts - 1]!.send('end');
  await expect.poll(() => rig.accounts.attempts.length).toBeGreaterThan(attempts);

  // A removed machine's account leaves the page.
  watch.send({ change: { case: 'removedId', value: 'spare/claude' } });
  watch.send({ change: { case: 'saved', value: claude(2900, NOW) } });
  await expect(row).toContainText('71% left');
  await expect(accounts.locator('#usg-acc-spare\\/claude')).toHaveCount(0);
});

usageTest('the periods use the browser\'s days, and the breakdown drills from project to stage with each share of its parent', async ({ page, rig }) => {
  const watch = await enter(page, rig, '/usage');
  watch.send({ change: { case: 'all', value: { accounts: [claude(3000), codex, unread] } } });
  await expect(page.getByRole('heading', { name: 'Usage', ...exact })).toBeVisible();

  // This week is the default and starts on Monday in Berlin.
  await expect.poll(() => rig.usage.some((r) => r.groupBy === UsageDimension.PROJECT)).toBe(true);
  const week = rig.usage.find((r) => r.groupBy === UsageDimension.PROJECT)!;
  expect(period(week)).toEqual(['2026-11-29T23:00:00.000Z', '2026-12-06T23:00:00.000Z']);
  expect(rig.usage.find((r) => r.groupBy === UsageDimension.ACCOUNT)).toBeTruthy();
  await expect(page.locator('.usg-total')).toContainText('4.0M tokens');
  await expect(page.locator('.usg-total')).toContainText('$30');
  await expect(page.locator('.usg-total')).toContainText('75% priced');

  // The accounts show their share of the recorded tokens. An account of unknown identity has its
  // turns under its row's key (finding m2 of review s1-conform-account-usage), and its harness sums them.
  const accounts = page.getByRole('region', { name: 'Accounts', ...exact });
  await expect(accounts.locator('#usg-acc-host\\/claude')).toContainText('75%');
  await expect(accounts.locator('#usg-acc-host\\/codex')).toContainText('15%');
  await expect(accounts.locator('#usg-acc-spare\\/claude')).toContainText('400K');
  await expect(accounts.locator('#usg-acc-spare\\/claude')).toContainText('10%');
  await expect(accounts.locator('tr.usg-group').filter({ hasText: 'Claude Code' })).toContainText('85%');

  const before = rig.usage.length;
  await page.getByRole('button', { name: 'Today', ...exact }).click();
  await expect.poll(() => rig.usage.slice(before).find((r) => r.groupBy === UsageDimension.PROJECT)).toBeTruthy();
  expect(period(rig.usage.slice(before).find((r) => r.groupBy === UsageDimension.PROJECT)!)).toEqual(['2026-12-01T23:00:00.000Z', '2026-12-02T23:00:00.000Z']);
  const today = rig.usage.length;
  await page.getByRole('button', { name: '30 days', ...exact }).click();
  await expect.poll(() => rig.usage.slice(today).find((r) => r.groupBy === UsageDimension.PROJECT)).toBeTruthy();
  expect(period(rig.usage.slice(today).find((r) => r.groupBy === UsageDimension.PROJECT)!)).toEqual(['2026-11-02T23:00:00.000Z', '2026-12-02T23:00:00.000Z']);

  // A project opens into its stages, filtered by the project.
  const breakdown = page.getByRole('region', { name: 'Breakdown', ...exact });
  const projectRow = breakdown.getByRole('row').filter({ hasText: 'Usage project' });
  await expect(projectRow).toContainText('3.0M');
  await expect(projectRow).toContainText('75%');
  await expect(projectRow).toContainText('partly priced');
  const drill = rig.usage.length;
  await projectRow.getByRole('button', { name: 'Open Usage project', ...exact }).click();
  await expect.poll(() => rig.usage.slice(drill).find((r) => r.groupBy === UsageDimension.STAGE)).toBeTruthy();
  const stages = rig.usage.slice(drill).find((r) => r.groupBy === UsageDimension.STAGE)!;
  expect(stages.filters.map((f) => [f.dimension, f.key])).toEqual([[UsageDimension.PROJECT, 'usage-project']]);
  const buildRow = breakdown.getByRole('row').filter({ hasText: 'Build' }).filter({ hasNotText: 'Usage project' });
  await expect(buildRow).toContainText('75%');
  await expect(breakdown.getByRole('row').filter({ hasText: 'Unassigned' })).toContainText('25%');

  // The breakdown can start with the agent.
  const byAgent = rig.usage.length;
  await breakdown.getByRole('button', { name: 'Agent', ...exact }).click();
  await expect.poll(() => rig.usage.slice(byAgent).find((r) => r.groupBy === UsageDimension.AGENT && r.filters.length === 0)).toBeTruthy();
  await expect(breakdown.getByRole('row').filter({ hasText: 'Reviewer 1' })).toBeVisible();
});

usageTest('a finding opens its breakdown, is applied to one repository with a request key, and is reopened from Handled', async ({ page, rig }) => {
  const watch = await enter(page, rig, '/usage');
  watch.send({ change: { case: 'all', value: { accounts: [] } } });
  const findings = page.getByRole('region', { name: 'Findings', ...exact });
  await expect(findings.getByText(finding.title!, exact)).toBeVisible();
  await expect(findings.getByText(finding.cause!, exact)).toBeVisible();
  await expect(findings).toContainText('3 automated review rounds');
  await expect(findings).toContainText('At most 2 automated review rounds of review');

  // The measured breakdown is limited to the finding's turns and its stored interval.
  const before = rig.usage.length;
  await findings.getByRole('button', { name: 'Show breakdown', ...exact }).click();
  await expect.poll(() => rig.usage.slice(before).find((r) => r.findingId === finding.id)).toBeTruthy();
  const drill = rig.usage.slice(before).find((r) => r.findingId === finding.id)!;
  expect(period(drill)).toEqual(['2026-10-01T08:00:00.000Z', '2026-11-20T08:00:00.000Z']);
  expect(drill.filters.map((f) => [f.dimension, f.key])).toEqual([[UsageDimension.PROJECT, 'usage-project'], [UsageDimension.STAGE, 'build']]);
  await expect(page.getByRole('region', { name: 'Breakdown', ...exact }).getByRole('row').filter({ hasText: 'Reviewer 1' })).toBeVisible();

  // Apply waits for a scope, and then names it.
  await expect(findings.getByRole('button', { name: /^Apply/ })).toBeDisabled();
  await findings.getByRole('button', { name: repository.name, ...exact }).click();
  await findings.getByRole('button', { name: `Apply to ${repository.name}`, ...exact }).click();
  await expect.poll(() => rig.actions.length).toBe(1);
  expect(rig.actions[0]!.body.findingId).toBe(finding.id);
  expect(rig.actions[0]!.body.action).toBe(UsageFindingAction.APPLY);
  expect(rig.actions[0]!.body.scope).toBe(UsageGuardrailScope.REPOSITORY);
  expect(rig.actions[0]!.key).toMatch(/^[0-9a-f]{32}$/);
  await expect(findings.getByText(finding.title!, exact)).toHaveCount(0);

  // The handled list shows the finding, and it can be reopened.
  await findings.getByRole('button', { name: 'Show handled findings', ...exact }).click();
  await expect(findings.getByText(finding.title!, exact)).toBeVisible();
  await expect(findings).toContainText('Guardrail applied');
  await findings.getByRole('button', { name: 'Reopen', ...exact }).click();
  await expect.poll(() => rig.actions.length).toBe(2);
  expect(rig.actions[1]!.body.action).toBe(UsageFindingAction.REOPEN);
  expect(rig.actions[1]!.body.scope).toBe(UsageGuardrailScope.UNSPECIFIED);
  expect(rig.actions[1]!.key).not.toBe(rig.actions[0]!.key);
  await findings.getByRole('button', { name: 'Hide handled findings', ...exact }).click();
  await expect(findings.getByRole('button', { name: 'Dismiss', ...exact })).toBeVisible();
  await findings.getByRole('button', { name: 'Dismiss', ...exact }).click();
  await expect.poll(() => rig.actions.length).toBe(3);
  expect(rig.actions[2]!.body.action).toBe(UsageFindingAction.DISMISS);
});

usageTest('a refused action on a finding is sent again as a new request', async ({ page, rig }, info) => {
  test.skip(info.project.name === 'phone', 'The call is the same on a phone.');
  const watch = await enter(page, rig, '/usage');
  watch.send({ change: { case: 'all', value: { accounts: [] } } });
  const findings = page.getByRole('region', { name: 'Findings', ...exact });
  const dismiss = findings.getByRole('button', { name: 'Dismiss', ...exact });
  rig.refusals.next = 1;
  await dismiss.click();
  await expect.poll(() => rig.actions.length).toBe(1);
  await expect(page.getByText('The finding changed.', exact)).toBeVisible();
  await dismiss.click();
  await expect.poll(() => rig.actions.length).toBe(2);
  expect(rig.actions[1]!.body.action).toBe(UsageFindingAction.DISMISS);
  expect(rig.actions[1]!.key).not.toBe(rig.actions[0]!.key);
});

usageTest('a limit refresh waits for the signed-in account reading and leaves token share separate', async ({ page, rig }) => {
  rig.offerSignIns();
  const watch = await enter(page, rig, '/usage');
  const account = { ...claude(3000), id: 'sign-in/' + namedSignInId, signInId: namedSignInId, clientId: '' };
  watch.send({ change: { case: 'all', value: { accounts: [{ ...account, limits: [], observedAt: undefined }, codex] } } });
  const accounts = page.getByRole('region', { name: 'Accounts', ...exact });
  await expect(accounts).toContainText('Token share');
  await expect(accounts).toContainText('Plan limits');
  const refresh = accounts.getByRole('button', { name: 'Refresh limits', ...exact });
  await refresh.click();
  await expect.poll(() => rig.checks).toEqual([namedSignInId]);
  await expect(accounts.getByRole('button', { name: 'Checking limits…' })).toBeDisabled();
  watch.send({ change: { case: 'saved', value: account } });
  await expect(accounts).toContainText('70% left');
  await expect(refresh).toBeEnabled();
});
