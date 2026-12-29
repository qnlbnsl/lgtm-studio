import { create, clone, type DescService } from '@bufbuild/protobuf';
import { Code, ConnectError } from '@connectrpc/connect';
import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import { WorkflowService, AgentProfileSchema, DefinitionKind, DefinitionScope } from '@lgtm/api/workflows';
import { WorkflowSchema } from '@lgtm/api/work';
import { AgentFilesService } from '@lgtm/api/agent_files';
import { AgentRole, AgentService } from '@lgtm/api/agents';
import { startWorkspace, waitingStartCall } from './start';
import { definitionRoutes, workflowSample, sampleProfiles, type Kept } from '../../../client/ui/e2e/support/studio/workflows';
import { website } from '../host/runtime';
import { startSteps } from './start-steps';

// Read-only harness keys from the product fixed.go. No start token is included.
const fixedDocuments = {
  "claude": "{\n  \"autoMemoryEnabled\": false,\n  \"disableClaudeAiConnectors\": true,\n  \"disableRemoteControl\": true,\n  \"remoteControlAtStartup\": false,\n  \"settingSources\": [\"user\"],\n  \"strictMcpConfig\": true,\n  \"syncClaudeAiSkills\": false,\n  \"syncClaudeAiPlugins\": false,\n  \"mcpServers\": {\n    \"lgtm\": \"the tools of LGTM Studio, for a start with tools\"\n  }\n}\n",
  "codex": "cli_auth_credentials_store = \"file\"\nnotify = []\nproject_doc_max_bytes = 0\n\n[mcp_servers.lgtm]\ntool_timeout_sec = 720\n",
  "antigravity": "{\n  \"agentMode\": \"the agent's permission level\",\n  \"toolPermission\": \"the agent's permission level\",\n  \"enableTerminalSandbox\": true,\n  \"permissions\": \"the agent's permission level\",\n  \"modelProvider\": \"the selected sign-in\"\n}\n",
  "cursor": "{\n  \"approvalMode\": \"the agent's permission level\",\n  \"attribution\": {\n    \"attributeCommitsToAgent\": false,\n    \"attributePRsToAgent\": false\n  },\n  \"editor\": \"LGTM Studio's editor settings\",\n  \"permissions\": \"the agent's permission level\",\n  \"version\": 1,\n  \"mcpServers\": {\n    \"lgtm-<a name of each agent>\": \"the tools of LGTM Studio, for a start with tools\"\n  }\n}\n"
};

export function workflowWorkspace(screen: string, state: string) {
  const server = startWorkspace();
  // Keep the shared addon and model routes, replacing only its workflow engine.
  const internals = server as any;
  internals.extras = internals.extras.map((register: any) => (router: any) => register({
    service: (service: DescService, handlers: unknown) => { if (service.typeName !== WorkflowService.typeName) router.service(service, handlers); },
    rpc: (method: any, handler: unknown) => { if (method.parent.typeName !== WorkflowService.typeName) router.rpc(method, handler); },
  }).filter((method: any) => method.parent.typeName !== WorkflowService.typeName));
  const sample = workflowSample();
  const places = new Map<string, Kept[]>();
  const flow = clone(WorkflowSchema, sample.shipped); flow.name = 'Orchard build loop';
  places.set('service', [1, 2, 3].map(version => {
    const workflow = clone(WorkflowSchema, flow);
    workflow.settings!.stuckPoints = version === 1 ? 6 : version === 2 ? 9 : flow.settings!.stuckPoints;
    return { version, savedAt: Date.now() - (4 - version) * 3600000, workflow };
  }));
  for (let i = 0; i < 8; i++) {
    const profile = create(AgentProfileSchema, { ...sampleProfiles[(i + 1) % 4], id: i ? 'sample-agent-' + i : 'builder', name: i ? 'Orchard specialist ' + i : 'Orchard builder' });
    if (screen === 'global-agent-profile' && state === 'problems' && !i) profile.prompt = '';
    places.set('1//' + profile.id, [{ version: 1, savedAt: Date.now() - 3600000, profile }]);
  }
  places.set('1//team-lead', [{ version: 1, savedAt: Date.now() - 3600000,
    profile: create(AgentProfileSchema, { ...sampleProfiles[0], id: 'team-lead', name: 'Team lead', label: 'Team lead',
      purpose: 'Coordinates the Orchard builders and reviewers', prompt: 'Coordinate the assigned team, review its plan, and report its checked result.' }) }]);
  const engine = definitionRoutes({ shipped: () => sample.shipped, places, repositories: server.list<any>({ parent: { typeName: 'lgtm.v1.ProjectService' }, name: 'WatchRepositories' } as any) });
  const methods = new Map<string, any>();
  engine.register({ service: (service: DescService, handlers: any) => {
    for (const method of service.methods) methods.set(method.localName, handlers[method.localName]);
  } } as any);
  let conflicted = false;
  server.use(router => {
    for (const method of WorkflowService.methods) {
      let handler = methods.get(method.localName);
      if (method.localName === 'listDefinitions') {
        const list = handler;
        const usedProfiles = new Set(flow.agents.map(agent => agent.profile));
        handler = (request: unknown, context: unknown) => {
          const response = list(request, context);
          response.entries = response.entries.map((entry: any) => ({ ...entry,
            runs: entry.ref.kind === DefinitionKind.WORKFLOW && entry.ref.scope === DefinitionScope.GLOBAL && entry.ref.id === 'build-loop' ? 3
              : entry.ref.kind === DefinitionKind.AGENT && usedProfiles.has(entry.ref.id)
                && !(entry.ref.id === 'builder' && entry.ref.scope === DefinitionScope.SHIPPED) ? 3 : 0,
          }));
          return response;
        };
      }
      if (screen !== 'global-agent-files' && state === 'error' && method.localName === (screen === 'global-workflows' ? 'listDefinitions' : 'getDefinition')) handler = () => { throw new ConnectError('The sample definition store is unavailable.', Code.Unavailable); };
      if (screen !== 'global-agent-files' && state === 'loading' && method.localName === (screen === 'global-workflows' ? 'listDefinitions' : 'getDefinition')) handler = async (_: unknown, ctx: any) => { await new Promise(resolve => ctx.signal.addEventListener('abort', resolve, { once: true })); throw new ConnectError('Canceled', Code.Canceled); };
      if (screen === 'global-workflow-editor' && state === 'conflict' && method.localName === 'saveDefinition') handler = () => {
        if (!conflicted) { places.get('service')!.push({ version: 4, savedAt: Date.now(), workflow: clone(WorkflowSchema, flow) }); conflicted = true; }
        throw new ConnectError('Another editor saved a newer version.', Code.Aborted);
      };
      router.rpc(method as any, handler);
    }
    return WorkflowService.methods;
  });
  const level: any = { ...server.list<any>(AgentFilesService.method.watchLevel)[0],
    // Revision 2 predates the builder's three-hour-old start and includes its skill.
    changedAt: timestampFromMs(Date.now() - 4 * 3600000),
    fixed: Object.entries(fixedDocuments).map(([harness, text]) => ({ harness, text })) };
  server.set(AgentFilesService.method.watchLevel, [level]);
  const roles = [AgentRole.PROJECT_LEAD, AgentRole.BUILDER, AgentRole.TEST_WRITER, AgentRole.REVIEWER, AgentRole.TEAM_LEAD, AgentRole.REPOSITORY_AGENT].map(role => ({ id: String(role), role, shippedText: 'Follow the agreed scope, check the affected behavior, and describe the evidence.' }));
  server.set(AgentFilesService.method.watchRoleTexts, roles);
  server.set(AgentFilesService.method.watchToolSecrets, server.list<any>(AgentFilesService.method.watchToolSecrets).map(row => ({ ...row, id: row.name })));
  const revisions = new Map<bigint, any>([
    [1n, structuredClone({ ...level, revision: 1n, text: 'Explain the change.', skills: [], changedAt: timestampFromMs(Date.now() - 86400000) })],
    [2n, structuredClone(level)],
  ]);
  const history = [
    { revision: 2n, changedAt: level.changedAt, changed: ['text', 'skill:sample-review'] },
    { revision: 1n, changedAt: revisions.get(1n).changedAt, changed: ['text'] },
  ];
  // Setup is a snapshot of the Claude builder's start, independent of later edits.
  const builder = server.list<any>(AgentService.method.watchAgents).find(agent => agent.id === 'threads-b1')!;
  const setup = {
    instructions: roles.find(role => role.role === AgentRole.BUILDER)!.shippedText + '\n\n' + level.text,
    machineId: builder.runnerId, composedAt: builder.startedAt,
    files: [{ path: 'settings.json', text: JSON.stringify(JSON.parse(level.documents.find((doc: any) => doc.harness === 'claude').text), null, 2) + '\n' },
      { path: 'skills/sample-review/SKILL.md', text: level.skills[0].text }],
    fixed: [{ path: 'session/new', text: fixedDocuments.claude }],
    filesSha256: new Uint8Array(32).fill(4), filesApplied: true,
  };
  const save = (change: object) => {
    Object.assign(level, change, { revision: level.revision + 1n, changedAt: timestampFromMs(Date.now()) });
    revisions.set(level.revision, structuredClone(level));
    history.unshift({ revision: level.revision, changedAt: level.changedAt, changed: Object.keys(change).map(key => key === 'skills' ? 'skill:sample-review' : key) });
    server.save(AgentFilesService.method.watchLevel, level); return { level };
  };
  server.answer(AgentFilesService.method.saveText, r => save({ text: r.text, textMode: r.mode }))
    .answer(AgentFilesService.method.saveDocument, r => save({ documents: [...level.documents.filter((d: any) => d.harness !== r.harness), { harness: r.harness, text: r.text, mode: r.mode }] }))
    .answer(AgentFilesService.method.saveSkill, r => save({ skills: [...level.skills.filter((s: any) => s.name !== r.name), { name: r.name, text: r.text, files: r.files, roles: r.roles }] }))
    .answer(AgentFilesService.method.removeSkill, r => save({ skills: level.skills.filter((s: any) => s.name !== r.name) }))
    .answer(AgentFilesService.method.listLevelHistory, () => ({ revisions: history }))
    .answer(AgentFilesService.method.getLevelRevision, r => ({ level: revisions.get(r.revision) }))
    .answer(AgentFilesService.method.restoreLevelRevision, r => {
      const before = revisions.get(r.revision);
      if (!before) throw new ConnectError('The sample revision does not exist.', Code.NotFound);
      return save({ text: before.text, textMode: before.textMode, documents: structuredClone(before.documents), skills: structuredClone(before.skills) });
    })
    .answer(AgentFilesService.method.saveRoleText, r => { const role = roles.find(x => x.role === r.role)!; Object.assign(role, { text: r.text }); server.save(AgentFilesService.method.watchRoleTexts, role); return { role }; })
    .answer(AgentFilesService.method.setToolSecret, r => { server.save(AgentFilesService.method.watchToolSecrets, { id: r.name, name: r.name, changedAt: timestampFromMs(Date.now()) }); return {}; })
    .answer(AgentFilesService.method.removeToolSecret, r => { server.remove(AgentFilesService.method.watchToolSecrets, r.name); return {}; })
    .answer(AgentFilesService.method.getAgentSetup, () => setup);
  if (screen === 'global-agent-files' && state === 'loading') waitingStartCall(server, AgentFilesService.method.watchLevel);
  return server;
}

export async function mountWorkflow(screen: string, state: string) {
  await website(workflowWorkspace(screen, state));
  if (screen === 'global-workflows') {
    if (state === 'no-match') await startSteps([{ selector: '.wfb-filter', action: 'type', value: 'No matching orchard definition' }]);
    if (state === 'new-dialog') await startSteps([{ selector: '.wfb-list .page-head .primary', action: 'click' }, { selector: '#wfb-copy-name' }]);
  }
  if (screen === 'global-workflow-editor') {
    if (state === 'step-picker') await startSteps([{ selector: '.wfb-editor-tools > .btn', action: 'click' }, { selector: '.wfb-next-list' }]);
    if (state === 'conflict') await startSteps([{ selector: '#wfb-name', action: 'type', value: 'Orchard loop revised' }, { selector: '.wfb-desktop-save .primary', action: 'click' }, { selector: '.wfb-conflict' }]);
  }
  if (screen === 'global-agent-files') {
    if (state === 'history-dialog') await startSteps([{ selector: '.af-head > button:nth-of-type(2)', action: 'click' }, { selector: '.af-revisions' }]);
    // AgentFilesPage has no Setup control. Open the product's registered dialog directly.
    if (state === 'setup-dialog') { await startSteps([{ selector: '#af-text-input' }]); const { openSetup } = await import('../../../client/ui/src/agent-files'); openSetup('threads-b1'); }
    if (state === 'import-problem') {
      await startSteps([{ selector: '.af-import input[accept=".md"]' }]);
      const input = document.querySelector<HTMLInputElement>('.af-import input[accept=".md"]')!;
      const data = new DataTransfer(); data.items.add(new File(['This invented skill has no frontmatter.'], 'SKILL.md', { type: 'text/markdown' })); input.files = data.files; input.dispatchEvent(new Event('change', { bubbles: true }));
      await startSteps([{ selector: '.af-package .svc-err' }]);
    }
  }
}
