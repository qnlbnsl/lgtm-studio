import { Code, ConnectError } from '@connectrpc/connect';
import type { DescMethodUnary, DescMessage } from '@bufbuild/protobuf';
import { workspace } from '../../../client/ui/e2e/support/studio/workspace';
import { prepare, website, type StudioServer } from '../host/runtime';
import { GitService, FileService, RepositorySetupRead } from '@lgtm/api/checkouts';
import { ArchitectureService } from '@lgtm/api/architecture';
import { ChatService } from '@lgtm/api/chats';
import { ActionService } from '@lgtm/api/actions';
import { TestService } from '@lgtm/api/tests';
import { PreviewService } from '@lgtm/api/preview';
import { AgentFilesService } from '@lgtm/api/agent_files';
import { HarnessSettingsService } from '@lgtm/api/harness_settings';
import { AttachmentService } from '@lgtm/api/attachments';
import { AgentService } from '@lgtm/api/agents';
import { RunnerService } from '@lgtm/api/runners';
import { SettingsService } from '@lgtm/api/settings';
import { SignInService } from '@lgtm/api/signins';
import { UsageService } from '@lgtm/api/usage';
import { RequestService } from '@lgtm/api/requests';
import { TerminalService } from '@lgtm/api/terminals';
import { WorkService } from '@lgtm/api/work';
import { ConnectionService } from '@lgtm/api/connections';

const areas = import.meta.glob('./project-*.ts', { eager: true }) as Record<string, { add(server: StudioServer): void }>;
export function projectServer(): StudioServer {
  const services = [GitService, ChatService, ActionService, TestService, PreviewService, AgentFilesService, HarnessSettingsService, AttachmentService, ArchitectureService, ConnectionService];
  const server = workspace({ services });
  const answer = server.answer;
  type Handler = Parameters<StudioServer['answer']>[1];
  let sharing = false;
  // Include answers installed by workspace before this wrapper was attached.
  server.answer = function (method, handler) {
    const key = method.parent.typeName + '/' + method.name;
    const earlier = server['unary'].get(key)?.answer as Handler | undefined;
    const next: Handler = sharing && earlier ? async (request, context) => {
      try { return await handler(request, context); }
      catch (error) {
        if (!(error instanceof ConnectError) || error.code !== Code.Unimplemented) throw error;
        return earlier(request, context);
      }
    } : handler;
    return answer.call(this, method as DescMethodUnary<DescMessage, DescMessage>, next) as typeof this;
  };
  server.answer(ConnectionService.method.listGitHubPulls, () => ({ pulls: [], more: false }))
    .answer(RunnerService.method.listRunnerInvitations, () => ({}))
    .answer(SettingsService.method.listSessionReports, () => ({}))
    .answer(UsageService.method.getUsage, () => ({ periodTotal: { tokens: 12500n, pricedTokens: 12500n, estimatedUsdMicros: 48000n }, parentTotal: { tokens: 12500n } }))
    .answer(UsageService.method.listUsageFindings, () => ({}))
    .answer(AgentFilesService.method.listRepositoryFileApprovals, () => ({ approvals: [] }))
    .answer(FileService.method.repositorySetup, ({ action }) => {
      if (action) throw new ConnectError('Outside the repository sample.', Code.Unimplemented);
      return { state: 'ready', commit: 'c'.repeat(40), summary: 'The sample console workspace.', inventory: { head: 'c'.repeat(40), branch: 'master', setupRead: RepositorySetupRead.VALID, summary: 'The sample console workspace.' } };
    })
    .answer(ActionService.method.getRepositoryFullRunTrend, () => ({ weeks: [] }));
  // Every intentionally empty list is explicit. Area records replace these defaults.
  for (const service of services) for (const method of service.methods) {
    if (method.methodKind === 'server_streaming' && method.output.oneofs.some(one => one.localName === 'change' && one.fields.some(field => field.localName === 'all'))) server.set(method as any, []);
  }
  server.set(FileService.method.watchFileLabels, [])
    .set(RequestService.method.watchRules, [])
    .set(SignInService.method.watchSignInMethods, [])
    .set(TerminalService.method.watchTerminals, [])
    .set(WorkService.method.watchReviews, []);
  const accounts = server.list<any>(SignInService.method.watchSignIns).flatMap(signIn => signIn.machines.map(({ runnerId }: { runnerId: string }) => ({
    id: runnerId + '-' + signIn.harness, runnerId, harness: signIn.harness, accountId: signIn.id, signInId: signIn.id, signedIn: true, observedAt: signIn.limits[0]?.observedAt, limits: signIn.limits,
  })));
  server.set(UsageService.method.watchAccountUsage, accounts);
  for (const agent of server.list<any>(AgentService.method.watchAgents)) server.change(AgentService.method.watchAgents, agent.id, { signInId: agent.harness + '-work' });
  sharing = true;
  try { for (const name of Object.keys(areas).sort()) areas[name].add(server); }
  finally { server.answer = answer; }
  return server;
}

/** Wait for a real product control; fail visibly in the console if it never arrives. */
export async function control(selector: string): Promise<HTMLElement> {
  for (let attempt = 0; attempt < 300; attempt++) {
    const element = document.querySelector<HTMLElement>(selector);
    if (element && element.getClientRects().length && !(element as HTMLButtonElement).disabled) return element;
    await new Promise(resolve => setTimeout(resolve, 50));
  }
  throw new Error('Preview control did not appear: ' + selector);
}
export async function projectPage(route: string, change?: (server: StudioServer) => void, clicks: string[] = []) {
  // Reset every saved product preference, including sidebar folding and pane sizes.
  // Use Storage.key so this also works with the host's memory-storage fallback.
  for (let i = localStorage.length - 1; i >= 0; i--) {
    const key = localStorage.key(i);
    if (key?.startsWith('lgtm-mock:')) localStorage.removeItem(key);
  }
  prepare('light', route);
  localStorage.setItem('lgtm-mock:termOpen', 'false');
  localStorage.setItem('lgtm-mock:gitDiffMode', JSON.stringify('unified'));
  const server = projectServer();
  change?.(server);
  await website(server);
  for (const selector of clicks) (await control(selector)).click();
  return server;
}
export const untilAborted = (signal: AbortSignal) => new Promise<void>(resolve => {
  if (signal.aborted) resolve(); else signal.addEventListener('abort', () => resolve(), { once: true });
});
