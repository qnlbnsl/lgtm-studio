import { Code, ConnectError } from '@connectrpc/connect';
import type { DescMethod, DescService } from '@bufbuild/protobuf';
import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import { StudioServer } from '../host/runtime';
import { workspace } from './shared';
import { NotificationService, NotifyEvent, NotifyCarrier, DeliveryState } from '@lgtm/api/notifications';
import { ConnectionService, GithubMode, GithubAccountKind } from '@lgtm/api/connections';
import { AgentFilesService, LevelMode, RepositoryFileDecision } from '@lgtm/api/agent_files';
import { DiagnosticsService, DiagnosticEvent } from '@lgtm/api/diagnostics';
import { UsageService, UsageDimension, UsageFindingState } from '@lgtm/api/usage';
import { RunnerService, RunnerInvitationState } from '@lgtm/api/runners';
import { SettingsService } from '@lgtm/api/settings';
import { AgentRole, AgentService } from '@lgtm/api/agents';
import { ProjectService } from '@lgtm/api/projects';

export type DiagnosticsState = 'off' | 'records' | 'waiting' | 'denied' | 'failed';
export interface StartOptions { diagnostics?: DiagnosticsState }
const at = (minutes = 0) => timestampFromMs(Date.now() - minutes * 60_000);
const aborted = (signal: AbortSignal) => new Promise<void>(resolve => {
  if (signal.aborted) resolve(); else signal.addEventListener('abort', () => resolve(), { once: true });
});

/** Explicitly empties an intentionally empty collection for an empty-state page. */
export function emptyStartList(server: StudioServer, method: DescMethod): StudioServer {
  if (method.methodKind !== 'server_streaming') throw new Error('emptyStartList requires a watch: ' + method.name);
  // The caller is explicitly drawing the empty state of this collection.
  return server.set(method, []);
}
/** Holds a unary reply or a watch's first snapshot until its caller aborts. */
export function waitingStartCall(server: StudioServer, method: DescMethod): StudioServer {
  return server.use(router => {
    if (method.methodKind === 'server_streaming') router.rpc(method, async function* (_, { signal }) { await aborted(signal); });
    else if (method.methodKind === 'unary') router.rpc(method, async (_, { signal }) => { await aborted(signal); throw new ConnectError('Sample call canceled', Code.Canceled); });
    else throw new Error('Unsupported waiting call: ' + method.name);
    return [method];
  });
}
/** Refuses a unary call or watch with a real failure, never a missing-handler gap. */
export function refusedStartCall(server: StudioServer, method: DescMethod, code = Code.Unavailable): StudioServer {
  if (code === Code.Unimplemented) throw new Error('Unimplemented is a mockup gap; choose a real refusal code.');
  return server.use(router => {
    if (method.methodKind === 'server_streaming') router.rpc(method, async function* () { throw new ConnectError('Invented sample refusal', code); });
    else if (method.methodKind === 'unary') router.rpc(method, () => { throw new ConnectError('Invented sample refusal', code); });
    else throw new Error('Unsupported refused call: ' + method.name);
    return [method];
  });
}
/** Selects Diagnostics capture state; its real checkbox can enable or disable capture. */
export function diagnosticsState(server: StudioServer, state: DiagnosticsState): StudioServer {
  if (state === 'denied' || state === 'failed') return refusedStartCall(server, DiagnosticsService.method.queryDiagnostics, state === 'denied' ? Code.PermissionDenied : Code.Unavailable);
  let enabled = state !== 'off';
  return server.answer(DiagnosticsService.method.setDiagnostics, request => { enabled = request.enabled; return {}; })
    .answer(DiagnosticsService.method.queryDiagnostics, request => ({ enabled, records: enabled && state !== 'waiting' && (!request.runnerId || request.runnerId === 'studio') && !request.agentId ? [
      { unixMillis: BigInt(Date.now() - 30_000), event: DiagnosticEvent.HEARTBEAT_RECEIVED, runnerId: 'studio', eventNumber: 42n, goroutines: 18 },
      { unixMillis: BigInt(Date.now() - 60_000), event: DiagnosticEvent.CAPTURE_STARTED },
    ] : [] }));
}

/** Returns a fresh, linked sample workspace for every start, global and settings page. */
export function startWorkspace(options: StartOptions = {}): StudioServer {
  const server = workspace();
  // StudioServer has no public offer() method. Extend only this fresh fixture's discovery
  // list; its own routes() then registers the services, and use() can override any watch.
  const discovery = server as unknown as { services: readonly DescService[] };
  discovery.services = [...discovery.services, NotificationService, ConnectionService, AgentFilesService, DiagnosticsService];
  const notifications = [
    { id: 'start-question', title: 'The console layout is ready for a decision', event: NotifyEvent.QUESTION, route: '/home', read: false, createdAt: at(10), state: DeliveryState.SENT, deliveries: [{ carrier: NotifyCarrier.NTFY, state: DeliveryState.SENT, at: at(10) }] },
    { id: 'start-failed', title: 'A sample delivery needs a retry', event: NotifyEvent.AGENT_FAILED, route: '/machines', read: false, createdAt: at(20), state: DeliveryState.FAILED, deliveries: [{ carrier: NotifyCarrier.NTFY, state: DeliveryState.FAILED, reason: 'The sample relay was unavailable.', at: at(20) }] },
  ];
  server.set(NotificationService.method.watchNotifications, notifications)
    .set(NotificationService.method.watchNotificationSettings, [{ revision: 1n, ntfy: { enabled: true, server: 'https://notify.invalid', topic: 'sample-work', tokenSet: false }, events: [NotifyEvent.QUESTION, NotifyEvent.AGENT_FAILED], quiet: { on: false, start: '22:00', end: '07:00', timeZone: 'UTC' } }])
    .answer(NotificationService.method.markNotificationsRead, request => { for (const row of notifications) if (request.all || request.ids.includes(row.id)) { row.read = true; server.save(NotificationService.method.watchNotifications, row); } return {}; })
    .answer(NotificationService.method.retryNotification, request => { const row = notifications.find(n => n.id === request.id); if (row) { row.state = DeliveryState.SENT; row.deliveries = [{ carrier: NotifyCarrier.NTFY, state: DeliveryState.SENT, at: at() }]; server.save(NotificationService.method.watchNotifications, row); } return {}; })
    .answer(NotificationService.method.sendTestNotification, () => ({ accepted: true }))
    .answer(NotificationService.method.setNotificationSettings, request => { const settings = { ...request.settings!, revision: request.baseRevision + 1n }; server.set(NotificationService.method.watchNotificationSettings, [settings]); server.save(NotificationService.method.watchNotificationSettings, settings); return { settings }; });
  const accounts = [{ login: 'sample-orchard', connectedBy: GithubMode.TOKEN, kind: GithubAccountKind.ORGANIZATION, repositoryCount: 3, connectedAt: at(1440) }];
  server.answer(ConnectionService.method.listGitHubAccounts, () => ({ accounts, modeInUse: GithubMode.TOKEN }))
    .answer(ConnectionService.method.searchGitHubRepositories, () => ({ repositories: server.list<any>(ProjectService.method.watchRepositories).map(r => ({ login: accounts[0].login, fullName: accounts[0].login + '/' + r.name, repositoryId: r.id, description: 'Invented sample repository', defaultBranch: r.mainBranch, httpsLink: 'https://code.invalid/' + r.id })) }));
  const level = { revision: 2n, text: 'Explain the change and check the affected behavior.', textMode: LevelMode.UNSPECIFIED, changedAt: at(30), supportsSkillRoles: true,
    documents: [{ harness: 'claude', text: '{"hooks": {}}', mode: LevelMode.ADD }, { harness: 'codex', text: '# Invented sample configuration' , mode: LevelMode.ADD }],
    skills: [{ name: 'sample-review', text: '---\nname: sample-review\ndescription: Review a sample change.\n---\nCheck the affected behavior and describe the evidence.', files: [] }] };
  server.set(AgentFilesService.method.watchLevel, [level])
    .set(AgentFilesService.method.watchToolSecrets, [{ name: 'SAMPLE_TOOL_TOKEN', changedAt: at(30) }])
    .set(AgentFilesService.method.watchRoleTexts, [{ role: AgentRole.BUILDER, shippedText: 'Build the assigned task and check its result.' }])
    .answer(AgentFilesService.method.listRepositoryFileApprovals, () => ({ approvals: [{ sha256: new Uint8Array(32).fill(3), name: "AGENTS.md", decision: RepositoryFileDecision.APPROVED, text: "Check the affected behavior.", seenAt: at(60), decidedAt: at(30) }] }))
    .answer(AgentFilesService.method.listLevelHistory, () => ({ revisions: [{ revision: 2n, changedAt: at(30), changed: ['text', 'skill:sample-review'] }, { revision: 1n, changedAt: at(1440), changed: ['text'] }] }))
    .answer(AgentFilesService.method.getLevelRevision, request => ({ level: { ...level, revision: request.revision, text: request.revision === 1n ? 'Explain the change.' : level.text } }));
  const amount = { tokens: 184000n, pricedTokens: 184000n, estimatedUsdMicros: 920000n, turnsWithoutTokenCounts: 1n };
  // Distinct sample account identities keep per-machine totals additive.
  const usageAccounts = server.list<any>(UsageService.method.watchAccountUsage).map(row => ({ ...row, accountId: row.id }));
  server.set(UsageService.method.watchAccountUsage, usageAccounts);
  const quarter = { ...amount, tokens: 46000n, pricedTokens: 46000n, estimatedUsdMicros: 230000n, turnsWithoutTokenCounts: 0n };
  const finding = { id: 'sample-loop', repositoryId: 'lgtm', projectId: 'console', stageKey: 'build', title: 'Repeated review rounds', cause: 'The sample review repeated checks after an unchanged result.', completedReviewRounds: 4, amount, from: at(1440), until: at(), state: UsageFindingState.OPEN, guardrail: { workflowStepKey: 'review', maxAutomatedReviewRounds: 2 } };
  server.answer(UsageService.method.getUsage, request => {
    const groups = request.groupBy === UsageDimension.PROJECT ? [{ key: 'console', label: server.list<{ id: string; name: string }>(ProjectService.method.watchProjects).find(row => row.id === 'console')!.name }] : request.groupBy === UsageDimension.STAGE ? [{ key: 'build', label: 'Build' }] : request.groupBy === UsageDimension.ACCOUNT ? usageAccounts.map(row => ({ key: row.accountId, label: row.harness + ' · ' + row.runnerId })) : request.groupBy === UsageDimension.AGENT ? [{ key: 'threads-b1', label: server.list<{ id: string; name: string }>(AgentService.method.watchAgents).find(row => row.id === 'threads-b1')!.name }] : [];
    const filtered = request.filters.some(filter => filter.dimension === UsageDimension.ACCOUNT) ? quarter : amount;
    return { periodTotal: amount, parentTotal: filtered, groups: groups.map(group => ({ ...group, amount: request.groupBy === UsageDimension.ACCOUNT ? quarter : filtered })) };
  }).answer(UsageService.method.listUsageFindings, request => ({ findings: request.handled === (finding.state !== UsageFindingState.OPEN) ? [finding] : [] }))
    .answer(UsageService.method.actOnUsageFinding, request => { finding.state = request.action === 1 ? UsageFindingState.APPLIED : request.action === 2 ? UsageFindingState.DISMISSED : UsageFindingState.OPEN; return { finding }; });
  const reports = [{ id: 'sample-report', createdAt: at(60), agentId: 'threads-b1', projectId: 'console', repositoryId: 'lgtm', outcome: 'The console thread review finished.', whatWentWrong: 'A repeated review added no new evidence.', prevention: 'Check for changed inputs before another review.', improvement: 'Limit repeated automated review rounds.', agentSubmitted: true, category: 'workflow', assignments: ['2.1 Review the console thread'] }];
  const suggestions = [{ id: 'sample-suggestion', repositoryId: 'lgtm', category: 'workflow', suggestion: 'Limit repeated automated review rounds.', reportIds: ['sample-report'], evidenceCount: 1 }];
  server.answer(SettingsService.method.listSessionReports, request => ({ enabled: true, automaticReview: true, lastReviewAt: at(15), reports: reports.filter(r => (!request.reportId || request.reportId === r.id) && (!request.repositoryId || request.repositoryId === r.repositoryId) && (!request.query || r.outcome.toLowerCase().includes(request.query.toLowerCase()))), suggestions: request.approved ? [] : suggestions.filter(s => !request.repositoryId || request.repositoryId === s.repositoryId), suggestionCount: request.approved ? 0 : suggestions.length, reviewRunnerId: 'studio', modelReviewState: 'completed' }));
  const invitations = [{ id: 'sample-invitation', hostName: 'Sample notebook', hostKey: new Uint8Array(32).fill(7), state: RunnerInvitationState.OPEN, requestedAt: at(5) }];
  server.answer(RunnerService.method.listRunnerInvitations, () => ({ invitations }))
    .answer(RunnerService.method.requestRunnerInvitation, () => ({ invitation: invitations[0] }))
    .answer(RunnerService.method.cancelRunnerInvitation, request => { const row = invitations.find(i => i.id === request.id); if (row) row.state = RunnerInvitationState.CANCELED; return {}; });
  return diagnosticsState(server, options.diagnostics ?? 'records');
}
