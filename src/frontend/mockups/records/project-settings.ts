import type { StudioServer } from '../host/runtime';
import { Code, ConnectError } from '@connectrpc/connect';
import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import { PreviewService, PreviewState } from '@lgtm/api/preview';
import { AgentFilesService, LevelMode } from '@lgtm/api/agent_files';
import { AgentService, AgentState } from '@lgtm/api/agents';
import { RequestService } from '@lgtm/api/requests';
import { DefinitionKind, DefinitionScope, WorkflowRunState, WorkflowService } from '@lgtm/api/workflows';
import { ProjectService } from '@lgtm/api/projects';
const own = (id: string | undefined) => { if (id !== 'console') throw new ConnectError('Another area owns these settings.', Code.Unimplemented); };
// Read-only harness keys matching the server projection in agentfiles/fixed.go.
const fixedDocuments = [
  {
    "harness": "claude",
    "text": "{\n  \"autoMemoryEnabled\": false,\n  \"disableClaudeAiConnectors\": true,\n  \"disableRemoteControl\": true,\n  \"remoteControlAtStartup\": false,\n  \"settingSources\": [\"user\"],\n  \"strictMcpConfig\": true,\n  \"syncClaudeAiSkills\": false,\n  \"syncClaudeAiPlugins\": false,\n  \"mcpServers\": {\n    \"lgtm\": \"the tools of LGTM Studio, for a start with tools\"\n  }\n}\n"
  },
  {
    "harness": "codex",
    "text": "cli_auth_credentials_store = \"file\"\nnotify = []\nproject_doc_max_bytes = 0\n\n[mcp_servers.lgtm]\ntool_timeout_sec = 720\n"
  },
  {
    "harness": "antigravity",
    "text": "{\n  \"agentMode\": \"the agent's permission level\",\n  \"toolPermission\": \"the agent's permission level\",\n  \"enableTerminalSandbox\": true,\n  \"permissions\": \"the agent's permission level\",\n  \"modelProvider\": \"the selected sign-in\"\n}\n"
  },
  {
    "harness": "cursor",
    "text": "{\n  \"approvalMode\": \"the agent's permission level\",\n  \"attribution\": {\n    \"attributeCommitsToAgent\": false,\n    \"attributePRsToAgent\": false\n  },\n  \"editor\": \"LGTM Studio's editor settings\",\n  \"permissions\": \"the agent's permission level\",\n  \"version\": 1,\n  \"mcpServers\": {\n    \"lgtm-<a name of each agent>\": \"the tools of LGTM Studio, for a start with tools\"\n  }\n}\n"
  }
];
export function add(server: StudioServer) {
  const consoleProject = server.list<any>(ProjectService.method.watchProjects).find(project => project.id === 'console');
  server.change(ProjectService.method.watchProjects, 'console', { settings: { ...consoleProject.settings, checkAction: '.github/workflows/check.yml' } });
  server.save(PreviewService.method.watchPreviews, { id: 'console-website', projectId: 'console', name: 'Console website', command: 'pnpm dev', port: 5173, runnerId: 'studio', runnerName: 'Workstation', branch: 'feature/console', state: PreviewState.STOPPED });
  server.save(AgentFilesService.method.watchLevel, { id: 'console-level', projectId: 'console', repositoryId: undefined, supportsSkillRoles: true, fixed: fixedDocuments, revision: 1n, text: 'Keep the project navigation visible. Describe each completed change.', textMode: LevelMode.ADD, changedAt: timestampFromMs(Date.now() - 3600000), documents: [{ harness: 'claude', text: '{"env":{"SAMPLE_CONSOLE":"1"}}', mode: LevelMode.ADD }], skills: [] });
  server.answer(ProjectService.method.setProjectSettings, ({ projectId, settings }) => { own(projectId); server.change(ProjectService.method.watchProjects, projectId, { settings }); return { project: server.list<any>(ProjectService.method.watchProjects).find(p => p.id === projectId) }; });
  server.answer(ProjectService.method.updateProject, ({ projectId, ...fields }) => { own(projectId); const changes = Object.fromEntries(Object.entries(fields).filter(([,value]) => value !== undefined)); server.change(ProjectService.method.watchProjects, projectId, changes); return { project: server.list<any>(ProjectService.method.watchProjects).find(p => p.id === projectId) }; });
  server.answer(ProjectService.method.deleteProject, ({ projectId }) => { own(projectId); server.remove(ProjectService.method.watchProjects, projectId); return {}; });
}
export function settingsState(server: StudioServer, screen: string, state: string) {
  if (screen === 'workflow') {
    // The shared definition fixture has no run. Supply one on this page only,
    // while preserving its definitions and every other workflow handler.
    const routes = server.routes;
    Object.assign(server, { routes: (router: Parameters<typeof routes>[0]) => routes({
      ...router,
      service(service, implementation, options) {
        if (service.typeName === WorkflowService.typeName) {
          const original = implementation as any;
          implementation = {
          ...implementation,
          async listDefinitions(request, context) {
            const response = await original.listDefinitions(request, context);
            return { ...response, entries: response.entries.map(entry => entry.ref?.id === 'build-loop' ? { ...entry, name: 'Build loop' } : entry) };
          },
          async *watchWorkflowRun(request, context) {
            own(request.projectId);
            yield { change: { case: 'all', value: { runs: [{
              id: 'console-settings-run', projectId: 'console', number: 1,
              workflow: { kind: DefinitionKind.WORKFLOW, scope: DefinitionScope.SHIPPED, repositoryId: '', id: 'build-loop' },
              workflowVersion: 0, workflowName: 'Build loop', state: WorkflowRunState.OPEN,
              startedAt: timestampFromMs(Date.UTC(2026, 0, 1)),
            }] } } };
            await new Promise<void>(done => { if (context.signal.aborted) done(); else context.signal.addEventListener('abort', () => done(), { once: true }); });
          },
        };
        }
        return router.service(service, implementation, options);
      },
    }) });
  }
  if (state === 'delete-dialog') {
    server.change(ProjectService.method.watchProjects, 'console', { archived: true });
    for (const agent of server.list<any>(AgentService.method.watchAgents).filter(a => a.projectId === 'console')) server.change(AgentService.method.watchAgents, agent.id, { state: AgentState.STOPPED });
    server.set(RequestService.method.watchRequests, server.list<any>(RequestService.method.watchRequests).filter(r => r.projectId !== 'console'));
  }
  if (screen === 'previews' && state === 'empty') server.set(PreviewService.method.watchPreviews, server.list<any>(PreviewService.method.watchPreviews).filter(p => p.projectId !== 'console'));
  if (screen === 'agent-files' && state === 'empty') server.save(AgentFilesService.method.watchLevel, { id: 'console-level', projectId: 'console', repositoryId: undefined, revision: 0n, text: '', documents: [], skills: [], supportsSkillRoles: true, fixed: fixedDocuments });
}
