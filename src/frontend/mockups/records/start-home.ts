import { startWorkspace, waitingStartCall, refusedStartCall } from './start';
import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import { Code, ConnectError } from '@connectrpc/connect';
import { SettingsService } from '@lgtm/api/settings';
import { ProjectService } from '@lgtm/api/projects';
import { AgentService, AgentState } from '@lgtm/api/agents';
import { RequestService } from '@lgtm/api/requests';
import { HomeService } from '@lgtm/api/addons';
import { ChatService } from '@lgtm/api/chats';
import { SignInService } from '@lgtm/api/signins';
import { RunnerService } from '@lgtm/api/runners';

/** Invented records for Home and its linked reports. The website remains unchanged. */
export function startHome(page = '', state = 'default') {
  const server = startWorkspace();
  server.answer(SignInService.method.listRegistryAgents, () => ({ agents: [{ id: 'sample-helper', name: 'Orchard helper', version: '1.0.0' }] }));
  const at = timestampFromMs(Date.now() - 3600000);
  let enabled = state !== 'off', automaticReview = true, reviewRunnerId = 'studio';
  let approved = state === 'approved', dismissed = false;
  let reports: any[] = [{ id: 'sample-report', createdAt: at, agentId: 'threads-b1', projectId: 'console', repositoryId: 'lgtm', outcome: 'The console thread review finished.', whatWentWrong: 'A repeated review added no new evidence.', prevention: 'Check for changed inputs before another review.', improvement: 'Limit repeated automated review rounds.', agentSubmitted: true, category: 'workflow', assignments: ['2.1 Review the console thread'] }];
  const suggestion = { id: 'sample-suggestion', repositoryId: 'lgtm', category: 'workflow', suggestion: 'Limit repeated automated review rounds.', reportIds: ['sample-report'], evidenceCount: 1 };
  if (state === 'empty' && page !== 'global-projects') { reports = []; dismissed = true; }
  server.answer(SettingsService.method.listSessionReports, r => {
    const suggestions = enabled && !dismissed && r.approved === approved && (!r.repositoryId || r.repositoryId === suggestion.repositoryId) ? [suggestion] : [];
    return { enabled, automaticReview, reviewRunnerId, modelReviewState: 'completed',
      reports: reports.filter(x => (!r.repositoryId || x.repositoryId === r.repositoryId) && (!r.reportId || x.id === r.reportId) && (!r.query || x.outcome.toLowerCase().includes(r.query.toLowerCase()))),
      suggestions, suggestionCount: suggestions.length };
  })
    .answer(SettingsService.method.approveSessionSuggestion, () => { approved = true; return {}; })
    .answer(SettingsService.method.dismissSessionSuggestion, () => { dismissed = true; return {}; })
    .answer(SettingsService.method.configureSessionReports, r => { enabled = r.enabled; automaticReview = r.automaticReview; reviewRunnerId = r.reviewRunnerId; return {}; })
    .answer(SettingsService.method.reviewSessionReports, () => ({}))
    .answer(SettingsService.method.addSessionReport, r => { reports.push({ ...r, id: 'sample-manual', createdAt: at }); return {}; })
    .answer(SettingsService.method.deleteSessionReport, r => { reports = reports.filter(x => x.id !== r.id); return {}; });
  if (state === 'loading' && page === 'global-recommendations') waitingStartCall(server, SettingsService.method.listSessionReports);
  if (state === 'error') refusedStartCall(server, SettingsService.method.listSessionReports, Code.Unavailable);
  if (state === 'scope-dialog' || state === 'delete-dialog' || page === 'global-home' && state === 'empty') {
    // A stable key keeps saved capture addresses reproducible. Default always exists.
    const widgets = [{ key: 'studio/needs-attention', name: 'Needs attention', from: 'LGTM Studio', available: true, sizes: ['M', 'L'], size: 'L' }];
    let centers: any[] = [{ key: 'default', name: 'Default', origin: 'studio', shown: true, seeded: true, scope: {}, placements: [{ widget: widgets[0].key, size: 'L' }] }];
    if (state !== 'empty') centers.push({ key: 'own/sample-center', name: 'My command center', origin: 'person', shown: true, seeded: true, scope: {}, placements: [] });
    let nextCenter = 1;
    const listeners = new Set<() => void>();
    const publish = () => listeners.forEach(fn => fn());
    server.use(router => {
      router.rpc(HomeService.method.watchCommandCenters, async function* (_, { signal }) {
        let wake = () => {};
        const changed = () => wake();
        listeners.add(changed);
        signal.addEventListener('abort', changed);
        try {
          while (!signal.aborted) {
            yield { change: { case: 'all', value: { centers, widgets } } };
            await new Promise<void>(resolve => { wake = resolve; if (signal.aborted) resolve(); });
          }
        } finally { listeners.delete(changed); signal.removeEventListener('abort', changed); }
      });
      router.rpc(HomeService.method.saveCommandCenter, ({ center }) => {
        if (!center || !centers.some(c => c.key === center.key)) throw new ConnectError('Choose an existing sample command center.', Code.NotFound);
        centers = centers.map(c => c.key === center.key ? center : c);
        publish(); return {};
      });
      router.rpc(HomeService.method.deleteCommandCenter, ({ key }) => {
        if (key === 'default') throw new ConnectError('Default cannot be deleted.', Code.PermissionDenied);
        centers = centers.filter(c => c.key !== key); publish(); return {};
      });
      router.rpc(HomeService.method.createCommandCenter, ({ name }) => {
        if (!name.trim()) throw new ConnectError('Enter a command center name.', Code.InvalidArgument);
        const key = 'own/sample-center-' + nextCenter++;
        centers.push({ key, name: name.trim(), origin: 'person', shown: true, seeded: true, scope: {}, placements: [] });
        publish(); return { key };
      });
      return [HomeService.method.watchCommandCenters, HomeService.method.saveCommandCenter, HomeService.method.deleteCommandCenter, HomeService.method.createCommandCenter];
    });
  }
  if (state === 'loading' && page === 'global-home') waitingStartCall(server, HomeService.method.watchCommandCenters);
  if (state === 'empty' && (page === 'global-home' || page === 'global-projects')) {
    server.set(ProjectService.method.watchProjects, []).set(AgentService.method.watchAgents, []).set(RequestService.method.watchRequests, []);
    if (page === 'global-home') server.set(ProjectService.method.watchRepositories, []);
  }
  if (page === 'global-projects') {
    const projects = server.list<any>(ProjectService.method.watchProjects);
    if (state === 'archived') projects[projects.length - 1].archived = true;
    if (state === 'archive-dialog') server.set(AgentService.method.watchAgents, server.list<any>(AgentService.method.watchAgents).map(a => ({ ...a, state: AgentState.STOPPED })));
    server.answer(ProjectService.method.restoreProject, r => { server.change(ProjectService.method.watchProjects, r.projectId, { archived: false }); return { project: server.list<any>(ProjectService.method.watchProjects).find(p => p.id === r.projectId) }; });
    server.answer(ProjectService.method.archiveProject, r => { server.change(ProjectService.method.watchProjects, r.projectId, { archived: true }); return { project: server.list<any>(ProjectService.method.watchProjects).find(p => p.id === r.projectId) }; });
  }
  if (state === 'reconnecting') {
    const runners = server.list<any>(RunnerService.method.watchRunners);
    server.use(router => {
      router.rpc(RunnerService.method.watchRunners, async function* () {
        yield { change: { case: 'all', value: { runners } } };
        await new Promise(resolve => setTimeout(resolve, 60));
        throw new ConnectError('The sample connection was lost.', Code.Unavailable);
      });
      return [RunnerService.method.watchRunners];
    });
  }
  if (state === 'studio-chat') {
    (server as any).services = [...(server as any).services, ChatService];
    server.answer(ChatService.method.listChats, () => ({ chats: [] }));
  }
  return server;
}
