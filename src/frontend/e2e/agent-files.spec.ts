// Stage 2, part 10, item s2-guard-web-files: the page "Agent files" of each level, the history of a level, the restart
// of changed agents, the approvals of a repository file with their entry on the bell, and the Setup of an agent's
// start in its thread, against a scripted server that offers the AgentFilesService.
import { mkdir, writeFile } from 'node:fs/promises';
import type { MessageInitShape } from '@bufbuild/protobuf';
import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import { Code, ConnectError } from '@connectrpc/connect';
import {
  AgentFilesService, LevelMode, RepositoryFileDecision,
  type LevelSchema, type RepositoryFileApprovalSchema, type SaveDocumentRequest, type SaveRoleTextRequest, type SaveSkillRequest,
  type SaveTextRequest, type RestoreLevelRevisionRequest, type SetToolSecretRequest, type ApproveRepositoryFileRequest, type RefuseRepositoryFileRequest,
} from '@lgtm/api/agent_files';
import { AgentRole, AgentService, AgentState, PermissionLevel, ThreadItemKind, ThreadNoteKind, type AgentSchema, type ThreadItemSchema } from '@lgtm/api/agents';
import { ClientService, ClientState } from '@lgtm/api/clients';
import { ProjectKind, ProjectService } from '@lgtm/api/projects';
import { SessionService } from '@lgtm/api/session';
import { expect, type Page } from '@playwright/test';
import { controlledAgentWatch, serveAgentServer } from './support/agent-server';
import { serveWebsite, test } from './support/repository-server';
import { checkShippedAgentFiles } from './support/shipped-agent-files';

type LevelInit = MessageInitShape<typeof LevelSchema>;
type ApprovalInit = MessageInitShape<typeof RepositoryFileApprovalSchema>;
type Agent = MessageInitShape<typeof AgentSchema>;
type Item = MessageInitShape<typeof ThreadItemSchema>;
const exact = { exact: true };
const NOW = Date.parse('2026-12-02T09:00:00Z');
const MIN = 60_000;
const ts = (ms: number) => timestampFromMs(ms);

const desk = { id: 'desk', name: 'Desk machine', state: ClientState.ONLINE, agentLimit: 4, harnessesScanned: true, harnesses: [{ harness: 'claude', version: '2.4.1' }] };
const folder = { id: 'af-folder', clientId: desk.id, resolvedPath: '/fixture/agent-files' };
const repository = { id: 'af-repo', name: 'Guard repository', mainBranch: 'main', folders: [folder] };
const project = {
  id: 'af-project', name: 'Guard project', goal: 'Show the agent files.', leadAgentId: 'af-lead',
  repositoryId: repository.id, folderId: folder.id, clientId: desk.id,
};
const lead: Agent = {
  id: project.leadAgentId, name: 'Guard lead', role: AgentRole.PROJECT_LEAD, projectId: project.id, clientId: desk.id,
  harness: 'claude', permissionLevel: PermissionLevel.AUTOMATIC_REVIEW, state: AgentState.IDLE, threadRevision: 1n, startedAt: ts(NOW - 30 * MIN),
};

const globalLevel: LevelInit = {
  revision: 3n, text: 'Be brief.', textMode: LevelMode.UNSPECIFIED, changedAt: ts(NOW - 5 * MIN), changedAgents: 2,
  documents: [{ harness: 'claude', text: '{"hooks": {}}', mode: LevelMode.UNSPECIFIED }],
  fixed: [
    { harness: 'claude', text: '{"disableRemoteControl": true, "autoMemoryEnabled": false}' },
    { harness: 'codex', text: 'project_doc_max_bytes = 0' },
  ],
  skills: [{ name: 'review', text: '---\nname: review\ndescription: Reviews a change.\n---\n', files: [] }],
};
const projectLevel: LevelInit = { projectId: project.id, revision: 1n, text: '', textMode: LevelMode.ADD, changedAt: ts(NOW - 5 * MIN) };
const repositoryLevel: LevelInit = { repositoryId: repository.id, revision: 1n, text: '', textMode: LevelMode.ADD, changedAt: ts(NOW - 5 * MIN) };

const sha = (byte: number) => new Uint8Array(32).fill(byte);
const approvedFile: ApprovalInit = {
  sha256: sha(1), name: 'AGENTS.md', decision: RepositoryFileDecision.APPROVED, text: 'Rule one.\nRule three.',
  seenAt: ts(NOW - 60 * MIN), decidedAt: ts(NOW - 50 * MIN),
};
const waitingFile: ApprovalInit = {
  sha256: sha(2), name: 'AGENTS.md', decision: RepositoryFileDecision.WAITING, text: 'Rule one.\nRule two.\nRule three.', seenAt: ts(NOW - 2 * MIN),
};

const levelId = (body: { projectId?: string | undefined; repositoryId?: string | undefined }) =>
  body.projectId ? 'p:' + body.projectId : body.repositoryId ? 'r:' + body.repositoryId : 'global';

const repositoryProject = { ...project, id: 'af-repository-project', kind: ProjectKind.REPOSITORY, leadAgentId: 'af-repository-agent' };
const repositoryAgent: Agent = { ...lead, id: repositoryProject.leadAgentId, projectId: repositoryProject.id, role: AgentRole.REPOSITORY_AGENT };

interface Recorded<T> { body: T; key: string | null }
async function peer(pageOrigin: string) {
  const agents = controlledAgentWatch(AgentService.method.watchAgents);
  const thread = controlledAgentWatch(AgentService.method.watchThread);
  const levels = new Map<string, LevelInit>([['global', globalLevel], ['p:' + project.id, projectLevel], ['r:' + repository.id, repositoryLevel]]);
  const streams = new Map<string, Set<(level: LevelInit) => void>>();
  const publish = (id: string, level: LevelInit) => { levels.set(id, level); for (const push of streams.get(id) ?? []) push(level); };
  const fileRows: ApprovalInit[] = [{ ...approvedFile }, { ...waitingFile }];
  const refusals = { document: [] as Code[], skill: [] as (Code | null)[] };
  const history = [
    { revision: 3n, changedAt: ts(NOW - 5 * MIN), changed: ['text'] },
    { revision: 2n, changedAt: ts(NOW - 10 * MIN), changed: ['document:claude'] },
    { revision: 1n, changedAt: ts(NOW - 20 * MIN), changed: ['text'] },
  ];
  const revisions = new Map<bigint, LevelInit>([
    [1n, { ...globalLevel, revision: 1n, text: 'Old rule.\nKeep it short.', documents: [] }],
    [2n, { ...globalLevel, revision: 2n, text: 'Old rule.\nKeep it short.' }],
    [3n, { ...globalLevel, revision: 3n, text: 'New rule.\nKeep it short.' }],
  ]);
  const calls = {
    text: [] as Recorded<SaveTextRequest>[], document: [] as Recorded<SaveDocumentRequest>[], skill: [] as Recorded<SaveSkillRequest>[],
    secret: [] as Recorded<SetToolSecretRequest>[], role: [] as Recorded<SaveRoleTextRequest>[], restore: [] as Recorded<RestoreLevelRevisionRequest>[],
    restart: [] as Recorded<unknown>[], approve: [] as Recorded<ApproveRepositoryFileRequest>[], refuse: [] as Recorded<RefuseRepositoryFileRequest>[], list: [] as string[], setup: [] as string[],
  };
  const key = (header: Headers) => header.get('Lgtm-Request-Key');
  const untilAborted = (signal: AbortSignal) => new Promise<void>((done) => {
    if (signal.aborted) done();
    else signal.addEventListener('abort', () => done(), { once: true });
  });
  const saved = (id: string, change: Partial<LevelInit>): LevelInit => {
    const level = levels.get(id)!;
    const next = { ...level, ...change, revision: (level.revision ?? 0n) + 1n };
    publish(id, next);
    return next;
  };
  const server = await serveAgentServer({
    pageOrigin, tls: true,
    routes(router) {
      router.rpc(SessionService.method.getServer, () => ({
        product: 'lgtm-studio', contract: 1, signedIn: true, services: [ProjectService.typeName, AgentService.typeName, AgentFilesService.typeName],
      }));
      router.rpc(ClientService.method.watchClients, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { clients: [desk] } } };
        await untilAborted(signal);
      });
      router.rpc(ProjectService.method.watchRepositories, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { repositories: [repository] } } };
        await untilAborted(signal);
      });
      router.rpc(ProjectService.method.watchProjects, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { projects: [project, repositoryProject] } } };
        await untilAborted(signal);
      });
      router.rpc(AgentService.method.watchHarnessChoices, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { choices: [] } } };
        await untilAborted(signal);
      });
      for (const endpoint of [agents, thread]) endpoint.register(router);
      router.rpc(AgentFilesService.method.watchLevel, async function* (body, { signal }) {
        const id = levelId(body);
        const queue: LevelInit[] = [];
        let wake: (() => void) | null = null;
        const push = (level: LevelInit) => { queue.push(level); wake?.(); };
        if (!streams.has(id)) streams.set(id, new Set());
        streams.get(id)!.add(push);
        try {
          yield { change: { case: 'all', value: { levels: [levels.get(id)!] } }, position: { value: 1n } };
          while (!signal.aborted) {
            if (!queue.length) await new Promise<void>((done) => { wake = done; signal.addEventListener('abort', () => done(), { once: true }); });
            wake = null;
            while (queue.length) yield { change: { case: 'saved', value: queue.shift()! }, position: { value: 2n } };
          }
        } finally {
          streams.get(id)!.delete(push);
        }
      });
      router.rpc(AgentFilesService.method.saveText, (body, context) => {
        calls.text.push({ body, key: key(context.requestHeader) });
        return { level: saved(levelId(body), { text: body.text, textMode: body.mode }) };
      });
      router.rpc(AgentFilesService.method.saveDocument, (body, context) => {
        calls.document.push({ body, key: key(context.requestHeader) });
        const refused = refusals.document.shift();
        if (refused !== undefined) throw new ConnectError('The level changed.', refused);
        const id = levelId(body);
        const others = (levels.get(id)!.documents ?? []).filter((d) => d.harness !== body.harness);
        return { level: saved(id, { documents: [...others, { harness: body.harness, text: body.text, mode: body.mode }] }) };
      });
      router.rpc(AgentFilesService.method.saveSkill, (body, context) => {
        calls.skill.push({ body, key: key(context.requestHeader) });
        const refused = refusals.skill.shift();
        if (refused) throw new ConnectError('The level changed.', refused);
        const id = levelId(body);
        const others = (levels.get(id)!.skills ?? []).filter((x) => x.name !== body.name);
        return { level: saved(id, { skills: [...others, { name: body.name, text: body.text, files: body.files, roles: body.roles }] }) };
      });
      router.rpc(AgentFilesService.method.watchToolSecrets, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { secrets: [{ name: 'GITHUB_TOKEN', changedAt: ts(NOW - 3 * MIN) }] } }, position: { value: 1n } };
        await untilAborted(signal);
      });
      router.rpc(AgentFilesService.method.setToolSecret, (body, context) => { calls.secret.push({ body, key: key(context.requestHeader) }); return {}; });
      router.rpc(AgentFilesService.method.watchRoleTexts, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { roles: [
          { role: AgentRole.PROJECT_LEAD, shippedText: 'You lead the project.' },
          { role: AgentRole.BUILDER, shippedText: 'You build one task.', text: 'You build one task, with tests.', changedAt: ts(NOW - MIN) },
        ] } }, position: { value: 1n } };
        await untilAborted(signal);
      });
      router.rpc(AgentFilesService.method.saveRoleText, (body, context) => {
        calls.role.push({ body, key: key(context.requestHeader) });
        return { role: { role: body.role, shippedText: 'You build one task.', ...(body.text !== undefined && { text: body.text }) } };
      });
      router.rpc(AgentFilesService.method.listLevelHistory, () => ({ revisions: history }));
      router.rpc(AgentFilesService.method.getLevelRevision, (body) => {
        const level = revisions.get(body.revision);
        if (!level) throw new ConnectError('No such revision.', Code.NotFound);
        return { level };
      });
      router.rpc(AgentFilesService.method.restoreLevelRevision, (body, context) => {
        calls.restore.push({ body, key: key(context.requestHeader) });
        return { level: saved(levelId(body), { text: revisions.get(body.revision)!.text ?? '' }) };
      });
      router.rpc(AgentFilesService.method.restartChangedAgents, (body, context) => {
        calls.restart.push({ body, key: key(context.requestHeader) });
        return { marked: 2 };
      });
      router.rpc(AgentFilesService.method.listRepositoryFileApprovals, (body) => {
        calls.list.push(body.repositoryId);
        return { approvals: body.repositoryId === repository.id ? fileRows : [] };
      });
      router.rpc(AgentFilesService.method.approveRepositoryFile, (body, context) => {
        calls.approve.push({ body, key: key(context.requestHeader) });
        const row = fileRows.find((r) => r.sha256 && Buffer.from(r.sha256).equals(Buffer.from(body.sha256)));
        if (row) Object.assign(row, { decision: RepositoryFileDecision.APPROVED, decidedAt: ts(NOW) });
        return {};
      });
      router.rpc(AgentFilesService.method.refuseRepositoryFile, (body, context) => {
        calls.refuse.push({ body, key: key(context.requestHeader) });
        const row = fileRows.find((r) => r.sha256 && Buffer.from(r.sha256).equals(Buffer.from(body.sha256)));
        if (row) Object.assign(row, { decision: RepositoryFileDecision.REFUSED, decidedAt: ts(NOW) });
        return {};
      });
      router.rpc(AgentFilesService.method.getAgentSetup, (body) => {
        calls.setup.push(body.agentId);
        return {
          machineId: desk.id, filesApplied: true, filesSha256: sha(4),
          startId: 'start-7', instructions: 'You are the project lead.\n\nBe brief.', changedSince: true, composedAt: ts(NOW - 10 * MIN),
          files: [{ path: 'settings.json', text: '{"hooks": {}}' }, { path: 'skills/review/SKILL.md', text: '---\nname: review\n---\n' }],
          fixed: [{ path: 'settings.json', text: '{"disableRemoteControl": true}' }],
          repositoryFile: { name: 'CLAUDE.md', size: 40_000n, sha256: sha(3), given: false },
        };
      });
    },
  });
  return { origin: server.origin, close: server.stop, agents, thread, calls, publish, refusals, fileRows };
}

type Rig = Awaited<ReturnType<typeof peer>> & { websiteOrigin: string };
const filesTest = test.extend<{ rig: Rig }>({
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
filesTest.use({ ignoreHTTPSErrors: true });

async function enter(page: Page, rig: Rig, path: string) {
  await page.goto(`${rig.websiteOrigin}/#${path}`);
  // The website is built and started for each test, which takes longer than the default poll on a loaded machine.
  await expect.poll(() => rig.agents.attempts.length, { timeout: 20_000 }).toBe(1);
  rig.agents.attempts[0]!.send({ change: { case: 'all', value: { agents: [lead] } } });
}
async function recorded<T>(list: readonly T[], index: number, label: string): Promise<T> {
  await expect.poll(() => list.length, { message: label }).toBeGreaterThan(index);
  return list[index]!;
}
const part = (page: Page, title: string) => page.getByRole('region', { name: title, ...exact });

filesTest('the global agent files show all four sets of fixed keys and Antigravity uses managed permissions', async ({ page, rig }) => {
  rig.publish('global', {
    ...globalLevel,
    documents: [...globalLevel.documents!, { harness: 'antigravity', text: '{}\n' }],
    fixed: [
      ...globalLevel.fixed!,
      { harness: 'antigravity', text: '{"enableTerminalSandbox":true}' },
      { harness: 'cursor', text: '{"mcpServers":{"lgtm":{}}}' },
    ],
  });
  await enter(page, rig, '/agent-files');
  await checkShippedAgentFiles(page);
});

filesTest('the global page saves the text and a document, names a reserved key, shows LGTM Studio\'s keys, and restarts the changed agents', async ({ page, rig }) => {
  await enter(page, rig, '/agent-files');
  await expect(page.getByRole('heading', { name: 'Agent files', ...exact })).toBeVisible();
  const text = page.getByRole('textbox', { name: 'Guardrail text', ...exact });
  await expect(text).toHaveValue('Be brief.');
  // The global level has no level above it, so it offers no mode.
  await expect(page.getByRole('combobox', { name: 'Mode of Guardrail text', ...exact })).toHaveCount(0);

  await text.fill('Be brief.\nRun the tests.');
  await part(page, 'Guardrail text').getByRole('button', { name: 'Save', ...exact }).click();
  const savedText = await recorded(rig.calls.text, 0, 'SaveText reached the server.');
  expect(savedText.body).toMatchObject({ baseRevision: 3n, text: 'Be brief.\nRun the tests.', mode: LevelMode.UNSPECIFIED });
  expect(savedText.body.projectId).toBeUndefined();
  expect(savedText.key, 'The change carries a request key.').toBeTruthy();
  await expect(part(page, 'Guardrail text').getByRole('status')).toHaveText('Saved');

  // Every harness has a document, and LGTM Studio's own keys are shown beside it, read-only.
  const claude = part(page, 'Claude Code settings');
  for (const title of ['Claude Code settings', 'Codex configuration', 'Antigravity CLI settings', 'Cursor settings']) await expect(part(page, title)).toBeVisible();
  await expect(claude.getByRole('group', { name: 'LGTM Studio\'s keys of Claude Code settings', ...exact })).toContainText('"disableRemoteControl": true');
  await expect(part(page, 'Codex configuration').getByRole('group', { name: 'LGTM Studio\'s keys of Codex configuration', ...exact })).toContainText('project_doc_max_bytes = 0');
  await expect(part(page, 'Antigravity CLI settings').getByText('None', exact)).toBeVisible();
  const antigravity = part(page, 'Antigravity CLI settings');
  await antigravity.getByRole('textbox', { name: 'Antigravity CLI settings', ...exact }).fill('{"agentMode":"plan"}');
  await expect(antigravity.getByRole('alert')).toHaveText('Reserved by LGTM Studio: agentMode');
  await expect(antigravity.getByRole('button', { name: 'Save', ...exact })).toBeDisabled();
  await antigravity.getByRole('textbox').fill('{"theme":"dark"}');
  await expect(antigravity.getByRole('alert')).toContainText('Studio cannot apply the Antigravity setting “theme”.');
  await expect(antigravity.getByRole('button', { name: 'Save', ...exact })).toBeDisabled();
  await antigravity.getByRole('textbox').fill('{"colorScheme":"dark"}');
  await expect(antigravity.getByRole('button', { name: 'Save', ...exact })).toBeEnabled();

  const editor = claude.getByRole('textbox', { name: 'Claude Code settings', ...exact });
  await editor.fill('{"model": "opus"}');
  await expect(claude.getByRole('alert')).toHaveText('Reserved by LGTM Studio: model');
  await expect(claude.getByRole('button', { name: 'Save', ...exact })).toBeDisabled();
  const codex = part(page, 'Codex configuration');
  await codex.getByRole('textbox', { name: 'Codex configuration', ...exact }).fill('[mcp_servers.lgtm]\ncommand = "x"');
  await expect(codex.getByRole('alert')).toHaveText('Reserved by LGTM Studio: mcp_servers.lgtm');

  // A save from an older revision is refused, and the next Save names the newest revision.
  await editor.fill('{"permissions": {"allow": ["Bash(ls)"]}}');
  await expect(claude.getByRole('alert')).toHaveCount(0);
  rig.publish('global', { ...globalLevel, revision: 5n, text: 'Be brief.\nRun the tests.' });
  await expect(page.getByRole('textbox', { name: 'Guardrail text', ...exact })).toHaveValue('Be brief.\nRun the tests.');
  rig.refusals.document.push(Code.Aborted);
  await claude.getByRole('button', { name: 'Save', ...exact }).click();
  const stale = await recorded(rig.calls.document, 0, 'The first SaveDocument');
  expect(stale.body).toMatchObject({ harness: 'claude', baseRevision: 4n, text: '{"permissions": {"allow": ["Bash(ls)"]}}' });
  await expect(claude.getByRole('alert')).toHaveText('Not saved: changed since it was opened');
  await claude.getByRole('button', { name: 'Save', ...exact }).click();
  expect((await recorded(rig.calls.document, 1, 'The second SaveDocument')).body).toMatchObject({ harness: 'claude', baseRevision: 5n });
  await expect(claude.getByRole('status')).toHaveText('Saved');

  const restart = page.getByRole('button', { name: /^Restart changed agents/ });
  await expect(restart).toContainText('2');
  await restart.click();
  await recorded(rig.calls.restart, 0, 'RestartChangedAgents reached the server.');
  await expect(page.getByText('2 agents start again', exact)).toBeVisible();
  rig.publish('global', { ...globalLevel, revision: 7n, changedAgents: 0 });
  await expect(restart).toBeDisabled();
});

filesTest('skills, secrets and role texts are saved from the global page, and a secret\'s value is never shown', async ({ page, rig }) => {
  await enter(page, rig, '/agent-files');
  const skills = part(page, 'Skills');
  await skills.getByRole('textbox', { name: 'Skill name', ...exact }).fill('Bad Name');
  await expect(skills.getByRole('button', { name: 'Add skill', ...exact })).toBeDisabled();
  await skills.getByRole('textbox', { name: 'Skill name', ...exact }).fill('release');
  await skills.getByRole('button', { name: 'Add skill', ...exact }).click();
  const fresh = skills.getByRole('group', { name: 'Skill release', ...exact });
  await fresh.getByRole('textbox', { name: 'SKILL.md', ...exact }).fill('---\nname: release\ndescription: Cuts a release.\n---\nRun the script.');
  await fresh.getByLabel('Add files to release', exact).setInputFiles({ name: 'run.sh', mimeType: 'text/plain', buffer: Buffer.from('#!/bin/sh\necho release\n') });
  await fresh.getByRole('checkbox', { name: 'run.sh is a program', ...exact }).check();
  await fresh.getByRole('button', { name: 'Save', ...exact }).click();
  const skill = await recorded(rig.calls.skill, 0, 'SaveSkill reached the server.');
  expect(skill.body).toMatchObject({ baseRevision: 3n, name: 'release', text: '---\nname: release\ndescription: Cuts a release.\n---\nRun the script.' });
  expect(skill.body.files.map((f) => [f.path, f.program, Buffer.from(f.content).toString()])).toEqual([['run.sh', true, '#!/bin/sh\necho release\n']]);
  // The saved skill joins the list from the watch, and the editor of the new skill closes.
  await expect(skills.locator('summary').filter({ hasText: /^release/ })).toBeVisible();
  await expect(skills.getByRole('group', { name: 'Skill release', ...exact })).toHaveCount(0);

  const secrets = part(page, 'Secrets');
  await expect(secrets.getByText('GITHUB_TOKEN', exact)).toBeVisible();
  await secrets.getByRole('textbox', { name: 'Secret name', ...exact }).fill('npm token');
  await expect(secrets.getByText('A name is capital letters, digits and underscores, at most 64 bytes.', exact)).toBeVisible();
  await secrets.getByRole('textbox', { name: 'Secret name', ...exact }).fill('NPM_TOKEN');
  const value = 'npm_fixture_value_123';
  await secrets.getByLabel('Secret value', exact).fill(value);
  await secrets.getByRole('button', { name: 'Add secret', ...exact }).click();
  const secret = await recorded(rig.calls.secret, 0, 'SetToolSecret reached the server.');
  expect(secret.body).toMatchObject({ name: 'NPM_TOKEN', value });
  expect(secret.key).toBeTruthy();
  await expect(secrets.getByLabel('Secret value', exact)).toHaveValue('');
  expect(await page.content(), 'The page holds no form of the secret\'s value.').not.toContain(value);

  const roles = part(page, 'Roles');
  await roles.getByText('Builder', exact).click();
  const builder = roles.getByRole('textbox', { name: 'Text of Builder', ...exact });
  await expect(builder).toHaveValue('You build one task, with tests.');
  await builder.fill('You build one task, tests first.');
  await roles.getByRole('button', { name: 'Save', ...exact }).click();
  expect((await recorded(rig.calls.role, 0, 'SaveRoleText')).body).toMatchObject({ role: AgentRole.BUILDER, text: 'You build one task, tests first.' });
  await roles.getByRole('button', { name: 'Restore shipped text', ...exact }).click();
  const restored = await recorded(rig.calls.role, 1, 'Restore shipped text');
  expect(restored.body.role).toBe(AgentRole.BUILDER);
  expect(restored.body.text, 'An absent text restores the shipped text.').toBeUndefined();
});

filesTest('a project\'s page adds to or replaces its repository, and a waiting repository file is approved from the bell', async ({ page, rig }) => {
  await enter(page, rig, `/p/${project.id}/settings/agent-files`);
  const mode = page.getByRole('combobox', { name: 'Mode of Guardrail text', ...exact });
  await expect(mode.locator('option')).toHaveText(['Add to repository', 'Replace repository']);
  await mode.selectOption({ label: 'Replace repository' });
  await page.getByRole('textbox', { name: 'Guardrail text', ...exact }).fill('Only this project.');
  await part(page, 'Guardrail text').getByRole('button', { name: 'Save', ...exact }).click();
  const savedText = await recorded(rig.calls.text, 0, 'SaveText of the project');
  expect(savedText.body).toMatchObject({ projectId: project.id, baseRevision: 1n, text: 'Only this project.', mode: LevelMode.REPLACE });
  await expect(page.getByRole('combobox', { name: 'Mode of Claude Code settings', ...exact }).locator('option')).toHaveText(['Add to repository', 'Replace repository']);

  // The waiting file of the project's repository is on the page with its text and its difference from the approved text.
  const files = part(page, 'Repository file');
  const waiting = files.getByRole('group', { name: 'AGENTS.md 020202020202', ...exact });
  await expect(waiting).toContainText('Waiting');
  const diff = waiting.getByLabel('Difference of AGENTS.md from the approved text', exact);
  await expect(diff.locator('[data-kind="add"]')).toHaveText(['+ Rule two.']);
  await expect(diff.locator('[data-kind="del"]')).toHaveCount(0);
  await expect(files.getByRole('group', { name: 'AGENTS.md 010101010101', ...exact }).getByRole('button', { name: 'Withdraw approval', ...exact })).toBeVisible();

  // The bell holds one entry for it, which opens the repository's settings.
  const bell = page.getByRole('button', { name: /1 repository file waits for approval/ });
  await expect(bell).toBeVisible();
  await bell.click();
  await page.getByRole('menuitem', { name: /Let agents use this repository.s instructions file\?/ }).click();
  await expect(page).toHaveURL(new RegExp(`#/r/${repository.id}/settings$`));
  const repoFiles = part(page, 'Repository file');
  await expect(repoFiles.getByRole('group', { name: 'AGENTS.md 020202020202', ...exact })).toContainText('Waiting');
  await expect(page.getByRole('combobox', { name: 'Mode of Guardrail text', ...exact }).locator('option')).toHaveText(['Add to global', 'Replace global']);
  await repoFiles.getByRole('group', { name: 'AGENTS.md 020202020202', ...exact }).getByRole('button', { name: 'Approve', ...exact }).click();
  const approval = await recorded(rig.calls.approve, 0, 'ApproveRepositoryFile reached the server.');
  expect(approval.body.repositoryId).toBe(repository.id);
  expect(Buffer.from(approval.body.sha256)).toEqual(Buffer.from(sha(2)));
  expect(approval.key).toBeTruthy();
  await expect(repoFiles.getByRole('group', { name: 'AGENTS.md 020202020202', ...exact })).toContainText('Approved');
  await expect(page.getByRole('button', { name: /repository file waits for approval/ })).toHaveCount(0);
});

filesTest('History lists the revisions with their parts, compares two of them line by line, and restores one', async ({ page, rig }) => {
  await enter(page, rig, '/agent-files');
  await page.getByRole('button', { name: 'History', ...exact }).click();
  const dialog = page.getByRole('dialog', { name: 'History', ...exact });
  const list = dialog.getByRole('list', { name: 'Revisions', ...exact });
  await expect(list.getByRole('group', { name: 'Revision 3', ...exact })).toContainText('Guardrail text');
  await expect(list.getByRole('group', { name: 'Revision 3', ...exact })).toContainText('Current');
  await expect(list.getByRole('group', { name: 'Revision 2', ...exact })).toContainText('Claude Code settings');

  await dialog.getByRole('combobox', { name: 'From', ...exact }).selectOption({ label: 'Revision 1' });
  await dialog.getByRole('combobox', { name: 'To', ...exact }).selectOption({ label: 'Revision 3' });
  const text = dialog.getByLabel('Difference of Guardrail text', exact);
  await expect(text.locator('[data-kind="del"]')).toHaveText(['- Old rule.']);
  await expect(text.locator('[data-kind="add"]')).toHaveText(['+ New rule.']);
  await expect(text.locator('[data-kind="same"]')).toHaveText(['  Keep it short.']);
  // Revision 1 had no Claude Code document, so its difference adds the whole document.
  await expect(dialog.getByLabel('Difference of Claude Code settings', exact).locator('[data-kind="add"]')).toHaveText(['+ {"hooks": {}}']);

  await list.getByRole('group', { name: 'Revision 1', ...exact }).getByRole('button', { name: 'Restore', ...exact }).click();
  const restore = await recorded(rig.calls.restore, 0, 'RestoreLevelRevision reached the server.');
  expect(restore.body).toMatchObject({ baseRevision: 3n, revision: 1n });
  expect(restore.body.projectId).toBeUndefined();
  expect(restore.key).toBeTruthy();
});

filesTest('"Setup" in a thread shows what the start received with LGTM Studio\'s keys, and a restart\'s note reads in the thread', async ({ page, rig }) => {
  await enter(page, rig, `/p/${project.id}/conversation/${lead.id}`);
  await expect.poll(() => rig.thread.attempts.length, { timeout: 20_000 }).toBeGreaterThan(0);
  const goal: Item = { number: 1n, turn: 1n, threadRevision: 1n, kind: ThreadItemKind.USER, content: { case: 'text', value: project.goal } };
  const renewed: Item = { number: 2n, turn: 1n, threadRevision: 2n, kind: ThreadItemKind.NOTE, content: { case: 'note', value: { kind: ThreadNoteKind.SETUP_RENEWED } } };
  rig.thread.attempts.at(-1)!.send({ change: { case: 'all', value: { threadRevision: 2n, items: [goal, renewed] } }, position: { value: 500n } });
  await expect(page.getByText('The agent started again with the new setup.', exact)).toBeVisible();

  await page.getByRole('button', { name: 'Agent actions', ...exact }).first().click();
  await page.getByRole('menuitem', { name: 'Setup', ...exact }).click();
  const dialog = page.getByRole('dialog', { name: 'Setup · Guard lead', ...exact });
  await expect(dialog.getByText('Changed since this start', exact)).toBeVisible();
  await expect(dialog.getByText('Managed files applied on Desk machine', exact)).toBeVisible();
  await expect(dialog.getByText('File revision 040404040404', exact)).toBeVisible();
  expect(rig.calls.setup).toEqual([lead.id]);
  await expect(dialog.getByRole('region', { name: 'Instructions', ...exact })).toContainText('You are the project lead.');
  await expect(dialog.getByRole('region', { name: 'Repository file', ...exact })).toContainText('CLAUDE.md · 40,000 bytes · Not given: too large');
  await expect(dialog.getByLabel('skills/review/SKILL.md', exact)).toContainText('name: review');
  await expect(dialog.getByRole('region', { name: 'LGTM Studio\'s keys', ...exact }).getByLabel('LGTM Studio\'s keys of settings.json', exact)).toContainText('"disableRemoteControl": true');
});

const permission = "Let agents use this repository's instructions file?";
async function showRepositoryConversation(page: Page) {
  const show = page.getByRole('button', { name: 'Show the conversation with the repository agent', ...exact });
  if (await show.count()) await show.click();
}

filesTest('the repository conversation opens the file without approving and shares approval with the fallback', async ({ page, rig }) => {
  await enter(page, rig, `/r/${repository.id}/center`);
  rig.agents.attempts.at(-1)!.send({ change: { case: 'all', value: { agents: [repositoryAgent] } } });
  await showRepositoryConversation(page);
  const conversation = page.getByRole('group', { name: permission, ...exact });
  await expect(conversation).toContainText('This repository has an instructions file, AGENTS.md.');
  await expect(conversation.getByRole('button', { name: 'Approve', ...exact })).toBeVisible();
  await expect(conversation.getByRole('button', { name: 'Refuse', ...exact })).toBeVisible();
  await expect(conversation.locator('pre')).toHaveCount(0);
  await conversation.getByRole('button', { name: 'Open file', ...exact }).click();
  await expect(conversation.locator('pre').first()).toHaveText(waitingFile.text!);
  expect(rig.calls.approve).toHaveLength(0);
  expect(rig.calls.refuse).toHaveLength(0);
  await conversation.getByRole('button', { name: 'Approve', ...exact }).click();
  const approved = await recorded(rig.calls.approve, 0, 'The conversation approves the existing content.');
  expect(approved.body.repositoryId).toBe(repository.id);
  expect(Buffer.from(approved.body.sha256)).toEqual(Buffer.from(sha(2)));
  await expect(conversation).toHaveCount(0);
  await expect(page.getByRole('button', { name: /repository file waits for approval/ })).toHaveCount(0);
  // Changed text produces a fresh request, even after the earlier content was approved.
  rig.fileRows.push({ ...waitingFile, sha256: sha(3), text: 'Run the changed tests.' });
  await expect(conversation).toBeVisible({ timeout: 10_000 });
  await page.goto(`${rig.websiteOrigin}/#/home`);
  const fallback = page.getByRole('row').filter({ hasText: permission });
  await fallback.getByRole('button', { name: `Show ${permission}`, ...exact }).click();
  await page.getByRole('button', { name: 'Refuse', ...exact }).click();
  expect((await recorded(rig.calls.refuse, 0, 'The fallback refuses the changed content.')).body.sha256).toEqual(sha(3));
  await page.goto(`${rig.websiteOrigin}/#/r/${repository.id}/center`);
  await expect(conversation).toHaveCount(0);
});

filesTest('an instructions request appears when the repository agent starts later and refusal clears the fallback', async ({ page, rig }) => {
  rig.fileRows.splice(0);
  await enter(page, rig, `/r/${repository.id}/center`);
  await showRepositoryConversation(page);
  const conversation = page.getByRole('group', { name: permission, ...exact });
  await expect(conversation).toHaveCount(0);
  // Import completed without a signed-in harness. The first agent's report later supplies the file.
  rig.fileRows.push({ ...waitingFile });
  rig.agents.attempts.at(-1)!.send({ change: { case: 'all', value: { agents: [repositoryAgent] } } });
  await expect(conversation).toBeVisible({ timeout: 10_000 });
  await conversation.getByRole('button', { name: 'Refuse', ...exact }).click();
  expect((await recorded(rig.calls.refuse, 0, 'The conversation refuses the existing content.')).body.sha256).toEqual(sha(2));
  await expect(conversation).toHaveCount(0);
  await expect(page.getByRole('button', { name: /repository file waits for approval/ })).toHaveCount(0);
  await page.goto(`${rig.websiteOrigin}/#/home`);
  await expect(page.getByRole('row').filter({ hasText: permission })).toHaveCount(0);
});

filesTest('Home search finds an instructions permission by its filename and repository', async ({ page, rig }) => {
  await enter(page, rig, '/home');
  const row = page.getByRole('row').filter({ hasText: permission });
  await expect(row).toHaveCount(1);
  const search = page.getByRole('textbox', { name: 'Search requests', ...exact });
  for (const term of [waitingFile.name!, repository.name]) {
    await search.fill(term);
    await expect(row).toHaveCount(1);
  }
  await search.fill('no such request');
  await expect(row).toHaveCount(0);
});

filesTest('a folder import previews packages and assigns only selected skills to worker roles', async ({ page, rig }, info) => {
  rig.publish('global', { ...globalLevel, supportsSkillRoles: true });
  await enter(page, rig, '/agent-files');
  const skills = part(page, 'Skills');
  const folder = info.outputPath('packages');
  const source = '---\r\nname: build-check\r\ndescription: >-\r\n  Inspect changes\r\n  before publishing.\r\nmetadata:\r\n  name: ignored\r\n---\r\n' + 'x'.repeat(17_000);
  const files = {
    'build/SKILL.md': source,
    'build/references/guide.md': 'Guide',
    'build/scripts/run.sh': '#!/bin/sh',
    'build/.env': 'excluded',
    'build/node_modules/not-part-of-the-skill.js': 'excluded',
    'build/nested/SKILL.md': '---\nname: nested\ndescription: |\n  A separate skill.\n---\n',
    'conflict/SKILL.md': '---\nname: review\ndescription: Already exists.\n---',
    'invalid/SKILL.md': '---\nname: no-description\ndescription: >\n---',
    'invalid-path/SKILL.md': '---\nname: bad-path\ndescription: Bad path.\n---',
    'invalid-path/bad file': 'cannot be saved',
    'duplicate-a/SKILL.md': '---\nname: duplicate\ndescription: First.\n---',
    'duplicate-b/SKILL.md': '---\nname: duplicate\ndescription: Second.\n---',
  };
  for (const [name, content] of Object.entries(files)) {
    await mkdir(folder + '/' + name.slice(0, name.lastIndexOf('/')), { recursive: true });
    await writeFile(folder + '/' + name, content);
  }
  await skills.getByLabel('Choose a folder', exact).setInputFiles(folder);
  await expect(skills.getByText('Inspect changes before publishing.', exact)).toBeVisible();
  await expect(skills.getByLabel('Import review', exact)).toBeDisabled();
  await expect(skills.getByText(/needs a name and a description/)).toBeVisible();
  await expect(skills.getByLabel('Import bad-path', exact)).toBeDisabled();
  const duplicates = skills.getByLabel('Import duplicate', exact);
  await duplicates.first().check();
  await duplicates.last().check();
  await expect(duplicates.first()).not.toBeChecked();
  await duplicates.last().uncheck();
  await skills.getByLabel('Import build-check', exact).check();
  await skills.getByLabel('Import nested', exact).check();
  await skills.getByRole('checkbox', { name: 'Builder', ...exact }).check();
  await skills.getByRole('checkbox', { name: 'Test writer', ...exact }).check();
  await skills.getByText(/^Preview build-check/).click();
  await expect(skills.getByText('references/guide.md', exact)).toBeVisible();
  expect(await skills.evaluate((el) => el.scrollWidth <= el.clientWidth + 1)).toBe(true);
  expect(rig.calls.skill).toHaveLength(0);
  await skills.getByRole('button', { name: 'Import 2 skills' }).click();
  await expect(skills.getByRole('status')).toHaveText('Imported 2 skills.');
  expect(rig.calls.skill.map(({ body: x }) => [x.name, x.baseRevision, x.roles])).toEqual([
    ['build-check', 3n, [AgentRole.BUILDER, AgentRole.TEST_WRITER]],
    ['nested', 4n, [AgentRole.BUILDER, AgentRole.TEST_WRITER]],
  ]);
  const first = rig.calls.skill[0]!.body;
  expect(first.text).toBe(source);
  expect(first.files.map((x) => [x.path, x.program, Buffer.from(x.content).toString()])).toEqual([
    ['references/guide.md', false, 'Guide'], ['scripts/run.sh', false, '#!/bin/sh'],
  ]);
  await skills.locator('summary').filter({ hasText: /^build-check/ }).click();
  const editor = skills.getByRole('group', { name: 'Skill build-check', ...exact });
  await expect(editor.getByLabel('Builder', exact)).toBeChecked();
  await editor.getByLabel('scripts/run.sh is a program', exact).check();
  await editor.getByRole('button', { name: 'Save', ...exact }).click();
  expect((await recorded(rig.calls.skill, 2, 'Editing a file retains the assignment.')).body.roles).toEqual(first.roles);
  await expect(editor.getByRole('status')).toHaveText('Saved');
  await editor.getByLabel('All roles', exact).check();
  await editor.getByRole('button', { name: 'Save', ...exact }).click();
  expect((await recorded(rig.calls.skill, 3, 'Removing restrictions is explicit.')).body).toMatchObject({ replaceRoles: true, roles: [] });
});

filesTest('a single skill can be imported on an older server with a visible all-roles warning', async ({ page, rig }) => {
  await enter(page, rig, '/agent-files');
  const skills = part(page, 'Skills');
  await skills.getByLabel('Choose SKILL.md', exact).setInputFiles({
    name: 'SKILL.md', mimeType: 'text/markdown', buffer: Buffer.from('---\nname: demo\ndescription: Example.\n---'),
  });
  await expect(skills.getByText(/server applies each skill to all roles/)).toBeVisible();
  await expect(skills.getByLabel('Builder', exact)).toHaveCount(0);
  rig.refusals.skill.push(Code.Aborted);
  await skills.getByRole('button', { name: 'Import 1 skill' }).click();
  await expect(skills.getByRole('alert')).toBeVisible();
  await expect(skills.getByLabel('Import demo', exact)).toBeChecked();
  await skills.getByRole('button', { name: 'Import 1 skill' }).click();
  await expect(skills.getByRole('status')).toHaveText('Imported 1 skill.');
  expect(rig.calls.skill[1]!.body).toMatchObject({ name: 'demo', roles: [], replaceRoles: false });
});

filesTest('a selected hidden folder and standard skill folders import without hidden payloads', async ({ page, rig }, info) => {
  await enter(page, rig, '/agent-files');
  const skills = part(page, 'Skills');
  const root = info.outputPath('.workspace');
  for (const [dir, name] of [
    ['.claude/skills/check', 'check'], ['.codex/skills/draft', 'draft'], ['.agents/skills/plan', 'plan'],
    ['.git/skills/ignore', 'git-data'], ['.private/skills/ignore', 'hidden'], ['node_modules/example', 'dependency'],
    ['.claude/cache/ignore', 'cache'], ['.agents/skills/plan/__pycache__/ignore', 'bytecode'],
  ]) {
    await mkdir(root + '/' + dir, { recursive: true });
    await writeFile(root + '/' + dir + '/SKILL.md', '---\nname: ' + name + '\ndescription: Example.\n---');
  }
  const check = root + '/.claude/skills/check';
  for (const file of ['references/guide.md', '.claude/skills/unowned.md', '.hidden/value.txt', '.git/config']) {
    await mkdir(check + '/' + file.slice(0, file.lastIndexOf('/')), { recursive: true });
    await writeFile(check + '/' + file, file);
  }
  await skills.getByLabel('Choose a folder', exact).setInputFiles(root);
  await expect(skills.locator('.af-package b')).toHaveText(['plan', 'check', 'draft']);
  await skills.getByLabel('Import check', exact).check();
  await skills.getByRole('button', { name: 'Import 1 skill' }).click();
  const saved = await recorded(rig.calls.skill, 0, 'The selected skill was saved.');
  expect(saved.body.files.map((f) => f.path)).toEqual(['references/guide.md']);
});

filesTest('retrying a stale text edit preserves a role restriction saved in another tab', async ({ page, rig }) => {
  rig.publish('global', { ...globalLevel, supportsSkillRoles: true });
  await enter(page, rig, '/agent-files');
  const skills = part(page, 'Skills');
  await skills.locator('summary').filter({ hasText: /^review/ }).click();
  const editor = skills.getByRole('group', { name: 'Skill review', ...exact });
  await expect(editor.getByLabel('All roles', exact)).toBeChecked();
  await expect(editor.getByText(/Project side chats receive/)).toBeVisible();
  const text = '---\nname: review\ndescription: Updated.\n---\nRead the changes.';
  await editor.getByLabel('SKILL.md', exact).fill(text);
  rig.publish('global', { ...globalLevel, supportsSkillRoles: true, revision: 4n,
    skills: [{ ...globalLevel.skills![0]!, roles: [AgentRole.REVIEWER] }] });
  await expect(editor.getByLabel('Reviewer', exact)).toBeChecked();
  rig.refusals.skill.push(Code.Aborted);
  const save = editor.getByRole('button', { name: 'Save', ...exact });
  await save.click();
  await expect(editor.getByRole('alert')).toBeVisible();
  expect(rig.calls.skill[0]!.body).toMatchObject({ baseRevision: 3n, replaceRoles: false });
  await save.click();
  await expect(editor.getByRole('status')).toHaveText('Saved');
  expect(rig.calls.skill[1]!.body).toMatchObject({ baseRevision: 4n, roles: [AgentRole.REVIEWER], replaceRoles: false, text });
});
