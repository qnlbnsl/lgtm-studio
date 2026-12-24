// Files and Git of a project on a server (item s2-rest-A-W of docs/specs/2026-12-02-rest-of-the-website-design.md).
//
// The website is the real build. A fixture server answers the watches that a project needs, and FileService and
// GitService from files and a Git state in memory, so each check sees what the website sent and what it drew.
// The paired checks A1 to A8 run the real server and runner; these checks cover the website's half of them.
import { WEB_CONTRACT } from '@lgtm/api/revision';
import { createHash } from 'node:crypto';
import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import { Code, ConnectError, type ConnectRouter, type HandlerContext } from '@connectrpc/connect';
import { AgentRole, AgentService, AgentState } from '@lgtm/api/agents';
import {
  CheckoutKind, ConflictChoice, DiffSide, FileEntryKind, FileKind, FileMark, FileService, GitMergeOutcome, GitService,
  type CheckoutRef, type FileEntry,
} from '@lgtm/api/checkouts';
import { RunnerService, RunnerState } from '@lgtm/api/runners';
import { ProjectService } from '@lgtm/api/projects';
import { SessionService } from '@lgtm/api/session';
import { WorkService } from '@lgtm/api/work';
import { expect, type Page } from '@playwright/test';
import { controlledAgentWatch, serveAgentServer } from './support/agent-server';
import { serveWebsite, test } from './support/repository-server';

const exact = { exact: true };
const machine = { id: 'fg-machine', name: 'Files machine', state: RunnerState.ONLINE, agentLimit: 4 };
const folder = { id: 'fg-folder', runnerId: machine.id, resolvedPath: '/fixture/fg' };
const repository = { id: 'fg-repo', name: 'Files repository', mainBranch: 'main', folders: [folder] };
const project = { id: 'fg-project', name: 'Files project', leadAgentId: 'fg-lead', repositoryId: repository.id, folderId: folder.id, runnerId: machine.id };
const lead = { id: project.leadAgentId, name: 'Project lead', projectId: project.id, runnerId: machine.id, role: AgentRole.PROJECT_LEAD, harness: 'claude', state: AgentState.IDLE, threadRevision: 1n };
const teamLead = { id: 'fg-team-lead', name: 'Team lead', projectId: project.id, runnerId: machine.id, role: AgentRole.TEAM_LEAD, harness: 'claude', state: AgentState.IDLE, threadRevision: 1n, teamId: 'fg-team', startedByAgentId: lead.id };
const root = `/p/${project.id}`;

const leadRef = { place: { case: 'agentId', value: lead.id } } as const;
const teamRef = { place: { case: 'agentId', value: teamLead.id } } as const;
const mainRef = { place: { case: 'folderId', value: folder.id } } as const;
const checkouts = [
  { ref: mainRef, label: 'main', kind: CheckoutKind.MAIN, branch: 'main', runnerId: machine.id, runnerName: machine.name, readOnly: true, online: true },
  { ref: leadRef, label: 'lgtm/files-project', kind: CheckoutKind.PROJECT, branch: 'lgtm/files-project', runnerId: machine.id, runnerName: machine.name, agentId: lead.id, parentRef: 'main', online: true, projectId: project.id },
  { ref: teamRef, label: 'lgtm/files-project-team', kind: CheckoutKind.TEAM, branch: 'lgtm/files-project-team', runnerId: machine.id, runnerName: machine.name, agentId: teamLead.id, parentRef: 'lgtm/files-project', online: true, projectId: project.id },
];

// A small PNG picture: one pixel.
const png = Uint8Array.from(Buffer.from('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg==', 'base64'));
const big = Uint8Array.from({ length: 3 * 1024 * 1024 + 17 }, (_, i) => (i * 7) % 251);
const sha = (bytes: Uint8Array) => Uint8Array.from(createHash('sha256').update(bytes).digest());
const text = (value: string) => new TextEncoder().encode(value);
const untilAborted = (signal: AbortSignal) => new Promise<void>((done) => {
  if (signal.aborted) done();
  else signal.addEventListener('abort', () => done(), { once: true });
});
const keyOf = (ref: CheckoutRef | undefined) => ref?.place.case + ':' + ref?.place.value;

interface Call { method: string; key: string | null; body: Record<string, unknown> }

function fixture() {
  const files = new Map<string, Map<string, Uint8Array | 'folder'>>();
  const seed = () => new Map<string, Uint8Array | 'folder'>([
    ['README.md', text('# Files project\n\nThe first line.\n')], ['src', 'folder'], ['src/app.ts', text('export const answer = 42;\n')],
    ['docs', 'folder'], ['docs/logo.png', png], ['docs/drawing.svg', text('<svg xmlns="http://www.w3.org/2000/svg"/>')],
    ['dist', 'folder'], ['dist/bundle.zip', big],
  ]);
  for (const c of checkouts) files.set(keyOf(c.ref), seed());
  const calls: Call[] = [];
  const state = {
    machine: RunnerState.ONLINE as RunnerState, offline: false, merge: false, conflictResolved: false,
    blockers: ['An agent of the team is working.'], commits: 0,
  };
  const machineListeners = new Set<() => void>();
  const record = (method: string, context: HandlerContext, body: Record<string, unknown>) => {
    calls.push({ method, key: context.requestHeader.get('Lgtm-Request-Key'), body });
  };
  const checkoutFiles = (ref: CheckoutRef | undefined) => {
    if (state.offline) throw new ConnectError('The machine is not connected.', Code.Unavailable);
    const tree = files.get(keyOf(ref));
    if (!tree) throw new ConnectError('The checkout is not known.', Code.NotFound);
    return tree;
  };
  const writable = (ref: CheckoutRef | undefined) => {
    const tree = checkoutFiles(ref);
    if (ref?.place.case === 'folderId') throw new ConnectError('The main checkout is read-only here.', Code.FailedPrecondition);
    return tree;
  };
  const mark = (path: string) => path === 'src/app.ts' ? FileMark.MODIFIED : path === 'src' ? FileMark.MODIFIED : FileMark.CLEAN;
  const kindOf = (path: string) => path.endsWith('.png') ? FileKind.IMAGE : path.endsWith('.zip') || path.endsWith('.svg') ? FileKind.BINARY : FileKind.TEXT;
  const media = (path: string) => path.endsWith('.png') ? 'image/png' : path.endsWith('.zip') ? 'application/zip' : path.endsWith('.svg') ? 'text/xml; charset=utf-8' : 'text/plain; charset=utf-8';
  const patch = '@@ -1,2 +1,3 @@ export\n-export const answer = 41;\n+export const answer = 42;\n+export const question = 6 * 7;\n context line\n';
  const history = Array.from({ length: 45 }, (_, i) => ({
    hash: (i + 1).toString(16).padStart(40, 'a'), parents: [(i + 2).toString(16).padStart(40, 'a')], authorName: i % 2 ? 'Project lead' : 'Kim Builder',
    authorTime: timestampFromMs(Date.parse('2026-12-01T12:00:00Z') - i * 60_000), subject: `Commit number ${i + 1}`, refs: i === 0 ? ['lgtm/files-project'] : [],
  }));
  function routes(router: ConnectRouter) {
    router.rpc(SessionService.method.getServer, () => ({
      product: 'lgtm-studio', contract: WEB_CONTRACT, signedIn: true,
      services: [ProjectService.typeName, AgentService.typeName, WorkService.typeName, FileService.typeName, GitService.typeName],
    }));
    router.rpc(RunnerService.method.watchRunners, async function* (_, { signal }) {
      let wake = () => {};
      const listener = () => wake();
      machineListeners.add(listener);
      try {
        while (!signal.aborted) {
          yield { change: { case: 'all', value: { runners: [{ ...machine, state: state.machine }] } } };
          await Promise.race([new Promise<void>((done) => { wake = done; }), untilAborted(signal)]);
        }
      } finally { machineListeners.delete(listener); }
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
      yield { change: { case: 'all', value: { agents: [lead, teamLead] } } };
      await untilAborted(signal);
    });
    router.rpc(AgentService.method.watchHarnessChoices, async function* () {
      yield { change: { case: 'all', value: { choices: [] } } };
    });
    for (const method of [WorkService.method.watchSprints, WorkService.method.watchTasks, WorkService.method.watchChannels, WorkService.method.watchPosts, AgentService.method.watchThread]) {
      controlledAgentWatch(method).register(router);
    }

    router.service(FileService, {
      listCheckouts: () => ({ checkouts: checkouts.map((c) => ({ ...c, online: !state.offline })) }),
      listFolder: ({ checkout, path }) => {
        const tree = checkoutFiles(checkout);
        const prefix = path ? path + '/' : '';
        const entries: Partial<FileEntry>[] = [...tree].filter(([p]) => p.startsWith(prefix) && !p.slice(prefix.length).includes('/'))
          .map(([p, v]) => ({ name: p.slice(prefix.length), kind: v === 'folder' ? FileEntryKind.FOLDER : FileEntryKind.FILE, size: v === 'folder' ? 0n : BigInt(v.length), mark: mark(p) }))
          .sort((a, b) => (a.kind === b.kind ? (a.name! < b.name! ? -1 : 1) : a.kind === FileEntryKind.FOLDER ? -1 : 1));
        return { entries };
      },
      searchFiles: ({ checkout, query }) => ({ paths: [...checkoutFiles(checkout)].filter(([p, v]) => v !== 'folder' && p.toLowerCase().includes(query.toLowerCase())).map(([p]) => p) }),
      readFile: ({ checkout, path, offset }) => {
        const bytes = checkoutFiles(checkout).get(path);
        if (!bytes || bytes === 'folder') throw new ConnectError('The file does not exist.', Code.NotFound);
        const data = bytes.slice(Number(offset), Number(offset) + 1024 * 1024);
        return {
          details: { size: BigInt(bytes.length), mediaType: media(path), kind: kindOf(path), sha256: sha(bytes), readOnly: checkout?.place.case === 'folderId', modifiedAt: timestampFromMs(Date.now()) },
          data, more: Number(offset) + data.length < bytes.length,
        };
      },
      writeFile: ({ checkout, path, baseSha256, text: value }, context) => {
        record('writeFile', context, { path, text: value });
        const tree = writable(checkout);
        const bytes = tree.get(path) as Uint8Array;
        if (Buffer.compare(sha(bytes), baseSha256) !== 0) throw new ConnectError('The file changed since you opened it.', Code.Aborted);
        const next = text(value);
        tree.set(path, next);
        return { sha256: sha(next) };
      },
      createEntry: ({ checkout, path, kind }, context) => {
        record('createEntry', context, { path, kind });
        const tree = writable(checkout);
        if (tree.has(path)) throw new ConnectError('The path already exists.', Code.AlreadyExists);
        tree.set(path, kind === FileEntryKind.FOLDER ? 'folder' : new Uint8Array());
        return {};
      },
      renameEntry: ({ checkout, fromPath, toPath }, context) => {
        record('renameEntry', context, { fromPath, toPath });
        const tree = writable(checkout);
        for (const [p, v] of [...tree]) if (p === fromPath || p.startsWith(fromPath + '/')) { tree.delete(p); tree.set(toPath + p.slice(fromPath.length), v); }
        return {};
      },
      deleteEntry: ({ checkout, path, expectedEntries }, context) => {
        record('deleteEntry', context, { path, expectedEntries });
        const tree = writable(checkout);
        const inside = [...tree.keys()].filter((p) => p.startsWith(path + '/') && !p.slice(path.length + 1).includes('/'));
        if (tree.get(path) === 'folder' && inside.length !== expectedEntries) throw new ConnectError('The folder changed since you opened it.', Code.Aborted);
        for (const p of [...tree.keys()]) if (p === path || p.startsWith(path + '/')) tree.delete(p);
        return {};
      },
    });

    router.service(GitService, {
      getGitStatus: ({ checkout }) => {
        checkoutFiles(checkout);
        const changes = [
          { path: 'src/app.ts', index: 'M', worktree: ' ', added: 2, deleted: 1, binary: false },
          { path: 'README.md', index: ' ', worktree: 'M', added: 3, deleted: 0, binary: false },
          { path: 'docs/new.md', oldPath: 'docs/old.md', index: 'R', worktree: ' ', added: 0, deleted: 0, binary: false },
          { path: 'notes.txt', index: '?', worktree: '?', binary: false },
        ];
        return {
          status: {
            branch: checkout?.place.value === teamLead.id ? 'lgtm/files-project-team' : 'lgtm/files-project', head: 'a'.repeat(40), ahead: 2, behind: 1,
            changes: state.merge ? [{ path: 'src/app.ts', index: 'U', worktree: 'U', binary: false }] : changes,
            ...(state.merge && { merge: { fromRef: 'main', conflicted: state.conflictResolved ? [] : ['src/app.ts'] } }),
          },
        };
      },
      getGitDiff: ({ path, side }) => ({ binary: false, large: path === 'README.md' && side === DiffSide.UNSTAGED, patch: path === 'README.md' ? '' : patch }),
      listCommits: ({ after }) => {
        const start = after ? history.findIndex((c) => c.hash === after) + 1 : 0;
        return { commits: history.slice(start, start + 30), more: start + 30 < history.length };
      },
      getCommit: ({ commit }) => {
        const info = history.find((c) => c.hash === commit)!;
        return { commit: info, body: info.subject + '\n\nThe body of the commit.', files: [{ path: 'src/app.ts', index: 'M', worktree: ' ', added: 2, deleted: 1, binary: false }] };
      },
      stageFiles: (request, context) => { record('stageFiles', context, { paths: request.paths, all: request.all, unstage: request.unstage }); return {}; },
      discardChanges: (request, context) => { record('discardChanges', context, { paths: request.paths, all: request.all }); return {}; },
      commitChanges: (request, context) => {
        record('commitChanges', context, { message: request.message, onlyPaths: request.onlyPaths });
        writable(request.checkout);
        return { commit: (++state.commits).toString(16).padStart(40, 'c') };
      },
      updateFromBase: (request, context) => {
        record('updateFromBase', context, {});
        writable(request.checkout);
        state.merge = true; state.conflictResolved = false;
        return { result: { outcome: GitMergeOutcome.CONFLICTS, conflicted: ['src/app.ts'] } };
      },
      checkIntegration: () => ({ blockers: state.blockers }),
      integrateTeam: (request, context) => {
        record('integrateTeam', context, { teamId: request.teamId });
        if (state.blockers.length) throw new ConnectError('The team cannot be integrated yet.', Code.FailedPrecondition);
        return { result: { outcome: GitMergeOutcome.MERGED, commit: 'd'.repeat(40) } };
      },
      getConflict: () => ({
        parts: [
          { part: { case: 'agreed', value: { lines: ['// The first line.'] } } },
          { part: { case: 'block', value: { ours: ['export const answer = 42;'], base: ['export const answer = 41;'], theirs: ['export const answer = 40;'] } } },
        ],
        fingerprint: Uint8Array.from([1, 2, 3]),
      }),
      resolveConflict: (request, context) => {
        record('resolveConflict', context, { path: request.path, choices: request.choices, markOnly: request.markOnly, fingerprint: [...request.fingerprint] });
        state.conflictResolved = true;
        return {};
      },
      finishMerge: (request, context) => {
        record('finishMerge', context, { abort: request.abort });
        state.merge = false;
        return request.abort ? {} : { commit: 'e'.repeat(40) };
      },
    });
  }
  return {
    routes, calls, state, files,
    setMachine(value: RunnerState) { state.machine = value; for (const l of machineListeners) l(); },
    callsOf: (method: string) => calls.filter((c) => c.method === method),
  };
}

type Fixture = ReturnType<typeof fixture>;
const filesTest = test.extend<{ site: { origin: string; server: Fixture } }>({
  site: async ({ page, website }, use) => {
    const web = await serveWebsite(website);
    try {
      const server = fixture();
      const peer = await serveAgentServer({ pageOrigin: web.origin, tls: true, routes: server.routes });
      try {
        const allowed = new Set([web.origin, peer.origin]);
        await page.route('**/*', (route) => allowed.has(new URL(route.request().url()).origin) ? route.continue() : route.abort());
        await page.addInitScript((origin) => localStorage.setItem('lgtm:server', origin), peer.origin);
        await use({ origin: web.origin, server });
      } finally {
        await peer.stop();
      }
    } finally {
      await web.stop();
    }
  },
});
filesTest.use({ ignoreHTTPSErrors: true });
filesTest.beforeEach(({}, info) => {
  filesTest.skip(info.project.name === 'phone', 'The phone draws the same views as two pages; the desktop run covers the calls.');
});

const tree = (page: Page) => page.getByRole('tree');
const row = (page: Page, name: string) => tree(page).getByRole('button', { name, ...exact });
const toast = (page: Page) => page.locator('.toasts');

async function openFiles(page: Page, origin: string, query = '') {
  await page.goto(`${origin}/#${root}/files${query}`);
  await expect(row(page, 'README.md')).toBeVisible();
}

filesTest('Files lists the checkouts, folders first, finds a file, and opens text, a picture and other files', async ({ page, site }) => {
  await openFiles(page, site.origin);
  // The lead's worktree comes first, then the team's, then the main checkout.
  await page.locator('.fx-pick').click();
  const menu = page.getByRole('menu');
  await expect(menu.getByRole('menuitemradio')).toHaveText([/^lgtm\/files-project(?!-)/, /^lgtm\/files-project-team/, /^main/]);
  await page.keyboard.press('Escape');
  // Folders come first, with the mark of a change inside them.
  await expect(tree(page).locator(':scope > li > .fx-row')).toHaveText(['dist', 'docs', 'src', 'README.md']);
  await expect(row(page, 'src Has changes')).toBeVisible();
  await expect(row(page, 'docs')).toBeVisible();
  await row(page, 'src Has changes').click();
  await expect(tree(page).getByRole('button', { name: /^app\.ts\b/ }).locator('.fx-st')).toHaveText('M');
  // A search finds a file by part of its name.
  await page.getByRole('textbox', { name: 'Go to file', ...exact }).fill('LOGO');
  await page.locator('.fx-found').getByRole('button', { name: /docs\/logo\.png/ }).click();
  await expect(page.getByRole('img', { name: 'docs/logo.png', ...exact })).toBeVisible();
  // A text file opens in the editor.
  await page.goto(`${site.origin}/#${root}/files?f=README.md`);
  await expect(page.getByRole('textbox', { name: /README\.md/ })).toContainText('The first line.');
  // An SVG file and a ZIP file show their size, their type and a download.
  await page.goto(`${site.origin}/#${root}/files?f=docs%2Fdrawing.svg`);
  await expect(page.locator('.fx-main')).toContainText('Binary file');
  await expect(page.locator('.fx-main')).toContainText('text/xml');
  await page.goto(`${site.origin}/#${root}/files?f=dist%2Fbundle.zip`);
  await expect(page.locator('.fx-main')).toContainText('application/zip');
  const [download] = await Promise.all([page.waitForEvent('download'), page.locator('.fx-state').getByRole('button', { name: 'Download', ...exact }).click()]);
  const path = await download.path();
  const { readFile } = await import('node:fs/promises');
  expect(Buffer.from(sha(await readFile(path))).toString('hex'), 'A 3 MiB download arrives whole.').toBe(Buffer.from(sha(big)).toString('hex'));
});

filesTest('Files saves, refuses a file that changed, commits one file, and creates, renames and deletes', async ({ page, site }) => {
  await openFiles(page, site.origin, '?f=README.md');
  const editor = page.getByRole('textbox', { name: /README\.md/ });
  await expect(editor).toContainText('The first line.');
  await editor.click();
  await page.keyboard.press('ControlOrMeta+End');
  await page.keyboard.type('A line of the owner.');
  await page.getByRole('button', { name: 'Save', ...exact }).click();
  await expect(toast(page)).toContainText('Saved README.md');
  expect(new TextDecoder().decode(site.server.files.get('agentId:fg-lead')!.get('README.md') as Uint8Array)).toContain('A line of the owner.');
  const save = site.server.callsOf('writeFile')[0]!;
  expect(save.key, 'A save carries a request key.').toMatch(/^[0-9a-f]{32}$/);
  // An agent changes the file, and the next save is refused and shows both versions.
  site.server.files.get('agentId:fg-lead')!.set('README.md', text('# Changed by the agent\n'));
  await editor.click();
  await page.keyboard.type(' More.');
  await page.getByRole('button', { name: 'Save', ...exact }).click();
  await expect(page.getByRole('alert').filter({ hasText: 'The file changed since you opened it.' })).toBeVisible();
  await expect(page.getByRole('region', { name: 'On disk', ...exact })).toContainText('Changed by the agent');
  await expect(page.getByRole('region', { name: 'Your version', ...exact })).toContainText('More.');
  // A changed file commits by itself.
  await page.goto(`${site.origin}/#${root}/files?f=src%2Fapp.ts`);
  await page.getByRole('button', { name: 'Commit', ...exact }).click();
  await page.getByRole('textbox', { name: 'Commit message', ...exact }).fill('Change the answer');
  await page.getByRole('dialog').getByRole('button', { name: 'Commit', ...exact }).click();
  await expect(toast(page)).toContainText('Committed app.ts');
  expect(site.server.callsOf('commitChanges')[0]!.body).toEqual({ message: 'Change the answer', onlyPaths: ['src/app.ts'] });
  // A file and a folder are created, the file moves into the folder, and the folder is deleted.
  const create = async (item: string, path: string) => {
    await page.getByRole('button', { name: 'New file or folder', ...exact }).click();
    await page.getByRole('menuitem', { name: item, ...exact }).click();
    await page.getByRole('textbox', { name: 'Path', ...exact }).fill(path);
    await page.getByRole('dialog').getByRole('button', { name: 'Create', ...exact }).click();
  };
  await create('New file', 'notes.md');
  await expect(toast(page)).toContainText('Created notes.md');
  await create('New folder', 'drafts');
  await expect(row(page, 'drafts')).toBeVisible();
  await create('New file', 'README.md');
  await expect(page.getByRole('dialog').getByRole('alert')).toHaveText('The path already exists.');
  await page.getByRole('dialog').getByRole('button', { name: 'Cancel', ...exact }).click();
  await page.goto(`${site.origin}/#${root}/files?f=notes.md`);
  await page.getByRole('button', { name: 'More', ...exact }).click();
  await page.getByRole('menuitem', { name: 'Rename or move', ...exact }).click();
  await page.getByRole('textbox', { name: 'Path', ...exact }).fill('drafts/notes.md');
  await page.getByRole('dialog').getByRole('button', { name: 'Rename or move', ...exact }).click();
  await expect(toast(page)).toContainText('Moved notes.md to drafts/notes.md');
  await expect(page).toHaveURL(/f=drafts%2Fnotes\.md$/);
  // The folder the page showed held one entry; the folder is deleted with that number.
  await row(page, 'drafts').click();
  await page.getByRole('button', { name: 'New file or folder', ...exact }).click();
  await page.getByRole('menuitem', { name: 'Delete drafts', ...exact }).click();
  await expect(page.getByRole('dialog')).toContainText('drafts and the 1 entry in it are deleted.');
  await page.getByRole('dialog').getByRole('button', { name: 'Delete', ...exact }).click();
  await expect(toast(page)).toContainText('Deleted drafts');
  expect(site.server.callsOf('deleteEntry').at(-1)!.body).toEqual({ path: 'drafts', expectedEntries: 1 });
  await expect(row(page, 'drafts')).toHaveCount(0);
});

filesTest('the main checkout opens read-only in Files', async ({ page, site }) => {
  await openFiles(page, site.origin, '?f=README.md');
  await page.locator('.fx-pick').click();
  await page.getByRole('menuitemradio', { name: /^main\b/ }).click();
  await expect(page.locator('.fx-mach')).toContainText('Read-only');
  await expect(page.getByRole('textbox', { name: /README\.md/ })).toHaveAttribute('contenteditable', 'false');
  await expect(page.getByRole('button', { name: 'Save', ...exact })).toHaveCount(0);
  await expect(page.getByRole('button', { name: 'New file or folder', ...exact })).toHaveCount(0);
});

filesTest('Git shows a checkout, its diffs in unified and split view, and its history in pages', async ({ page, site }) => {
  await page.goto(`${site.origin}/#${root}/git`);
  const bar = page.locator('.git-bar');
  await expect(bar).toContainText('lgtm/files-project');
  await expect(bar).toContainText('Files machine');
  await expect(bar.locator('.git-ab')).toHaveText('21');
  // Staged and unstaged changes with their line counts, and a rename.
  const groups = page.locator('.git-groups');
  await expect(groups.locator('.git-group').first()).toContainText('Staged');
  await expect(groups.getByRole('button', { name: 'app.ts src', ...exact })).toBeVisible();
  await expect(groups.getByRole('button', { name: 'new.md docs', ...exact })).toBeVisible();
  await groups.getByRole('button', { name: 'app.ts src', ...exact }).click();
  await expect(page.locator('.diff-head .git-counts')).toHaveText('+2−1');
  await expect(page.locator('table.diff.unified')).toContainText('export const question = 6 * 7;');
  await page.getByRole('button', { name: 'Split', ...exact }).click();
  await expect(page.locator('table.diff.split')).toContainText('export const answer = 41;');
  // A patch of more than 2 MiB holds no lines and is marked large.
  await groups.getByRole('button', { name: 'README.md', ...exact }).click();
  await expect(page.locator('.git-detail')).toContainText('The change is larger than 2 MiB.');
  // History lists 30 commits, then the next ones.
  await page.getByRole('button', { name: 'History', ...exact }).click();
  await expect(page.locator('.git-log > li')).toHaveCount(30);
  await page.getByRole('button', { name: 'Older commits', ...exact }).click();
  await expect(page.locator('.git-log > li')).toHaveCount(45);
  await page.locator('.git-log').getByRole('button', { name: /Commit number 2\b/ }).click();
  await expect(page.locator('.commit-head')).toContainText('The body of the commit.');
  await expect(page.locator('.commit-files')).toContainText('src/app.ts');
  await expect(page.locator('.commit-files table.diff')).toContainText('export const answer = 42;');
});

filesTest('Git stages, discards and commits with request keys', async ({ page, site }) => {
  await page.goto(`${site.origin}/#${root}/git`);
  const groups = page.locator('.git-groups');
  await expect(groups).toContainText('README.md');
  // A file's own actions show on its row.
  await groups.locator('.git-file', { hasText: 'README.md' }).hover();
  await page.getByRole('button', { name: 'Stage README.md', ...exact }).click();
  await expect.poll(() => site.server.callsOf('stageFiles').length).toBe(1);
  await page.getByRole('button', { name: 'Unstage all', ...exact }).click();
  await expect.poll(() => site.server.callsOf('stageFiles').length).toBe(2);
  expect(site.server.callsOf('stageFiles').map((c) => c.body)).toEqual([
    { paths: ['README.md'], all: false, unstage: false }, { paths: [], all: true, unstage: true },
  ]);
  // An untracked file has no discard of its own.
  await groups.locator('.git-file', { hasText: 'notes.txt' }).hover();
  await expect(page.getByRole('button', { name: 'Stage notes.txt', ...exact })).toBeVisible();
  await expect(page.getByRole('button', { name: 'Discard changes to notes.txt', ...exact })).toHaveCount(0);
  await groups.locator('.git-file', { hasText: 'README.md' }).hover();
  await page.getByRole('button', { name: 'Discard changes to README.md', ...exact }).click();
  await page.getByRole('dialog').getByRole('button', { name: 'Discard', ...exact }).click();
  await expect.poll(() => site.server.callsOf('discardChanges').length).toBe(1);
  expect(site.server.callsOf('discardChanges')[0]!.body).toEqual({ paths: ['README.md'], all: false });
  await page.getByRole('textbox', { name: 'Commit message', ...exact }).fill('Commit the staged work');
  await page.locator('.git-commit').getByRole('button', { name: 'Commit', ...exact }).click();
  await expect(toast(page)).toContainText('Committed');
  const commit = site.server.callsOf('commitChanges')[0]!;
  expect(commit.body).toEqual({ message: 'Commit the staged work', onlyPaths: [] });
  expect(new Set(site.server.calls.map((c) => c.key)).size, 'Every change has its own request key.').toBe(site.server.calls.length);
});

filesTest('Git unstages both paths of a rename', async ({ page, site }) => {
  await page.goto(`${site.origin}/#${root}/git`);
  const rename = page.locator('.git-groups .git-file', { hasText: 'new.md' });
  await rename.hover();
  await rename.getByRole('button', { name: 'Unstage new.md', ...exact }).click();
  await expect.poll(() => site.server.callsOf('stageFiles').map((c) => c.body)).toEqual([
    { paths: ['docs/new.md', 'docs/old.md'], all: false, unstage: true },
  ]);
});

filesTest('Git updates into a conflict, resolves it per block, continues, and integrates a team after its blockers', async ({ page, site }) => {
  await page.goto(`${site.origin}/#${root}/git`);
  await page.locator('.git-integrate').getByRole('button', { name: 'Update from base', ...exact }).click();
  await expect(toast(page)).toContainText('The merge stopped on 1 conflicted file.');
  await expect(page.getByRole('button', { name: /^Conflicts/ })).toHaveAttribute('aria-pressed', 'true');
  const block = page.locator('.cf-block');
  await expect(block.locator('.cf-pane.ours')).toContainText('export const answer = 42;');
  await expect(block.locator('.cf-pane.base')).toContainText('export const answer = 41;');
  await expect(block.locator('.cf-pane.theirs')).toContainText('export const answer = 40;');
  await block.getByRole('button', { name: 'Use theirs', ...exact }).click();
  await expect(block.locator('.cf-pane.result')).toContainText('export const answer = 40;');
  await page.getByRole('button', { name: 'Mark resolved', ...exact }).click();
  await expect.poll(() => site.server.callsOf('resolveConflict').length).toBe(1);
  expect(site.server.callsOf('resolveConflict')[0]!.body).toEqual({ path: 'src/app.ts', choices: [ConflictChoice.THEIRS], markOnly: false, fingerprint: [1, 2, 3] });
  await page.getByRole('button', { name: 'Continue merge', ...exact }).click();
  await expect(toast(page)).toContainText('Merge finished');
  expect(site.server.callsOf('finishMerge')[0]!.body).toEqual({ abort: false });
  // The team's worktree lists the blocker, and integrates once it is gone.
  await page.locator('.git-pick').click();
  await page.getByRole('menuitemradio', { name: /^lgtm\/files-project-team\b/ }).click();
  const strip = page.locator('.git-integrate');
  await expect(strip.getByRole('list', { name: 'Blockers', ...exact })).toHaveText('An agent of the team is working.');
  const integrate = strip.getByRole('button', { name: 'Integrate into lgtm/files-project', ...exact });
  await expect(integrate).toBeDisabled();
  // The blockers are read again with each status; choosing the checkout again reads its status.
  site.server.state.blockers = [];
  await page.locator('.git-pick').click();
  await page.getByRole('menuitemradio', { name: /^lgtm\/files-project\b(?!-)/ }).click();
  await page.locator('.git-pick').click();
  await page.getByRole('menuitemradio', { name: /^lgtm\/files-project-team\b/ }).click();
  await expect(integrate).toBeEnabled();
  await integrate.click();
  await expect(toast(page)).toContainText('Merged');
  expect(site.server.callsOf('integrateTeam')[0]!.body).toEqual({ teamId: 'fg-team' });
});

filesTest('a machine that is not connected leaves the listing in place and says so', async ({ page, site }) => {
  await openFiles(page, site.origin);
  site.server.state.offline = true;
  site.server.setMachine(RunnerState.OFFLINE);
  await expect(page.locator('.fx-note')).toHaveText('The machine is not connected.');
  await expect(row(page, 'README.md'), 'The last listing stays.').toBeVisible();
  await page.goto(`${site.origin}/#${root}/git`);
  await expect(page.locator('.git-bar')).toContainText('The machine is not connected.');
  site.server.state.offline = false;
  site.server.setMachine(RunnerState.ONLINE);
  await expect(page.locator('.git-bar')).not.toContainText('The machine is not connected.');
  await page.goto(`${site.origin}/#${root}/files`);
  await expect(page.locator('.fx-note')).toHaveCount(0);
  await expect(row(page, 'README.md')).toBeVisible();
});

filesTest('Tab leaves the Files editor and its keyboard focus is visible', async ({ page, site }) => {
  await openFiles(page, site.origin, '?f=README.md');
  const editor = page.getByRole('textbox', { name: /Contents of README.md/i });
  await editor.focus();
  await expect(editor).toBeFocused();
  await expect.soft(page.locator('.cm-editor')).toHaveCSS('outline-width', '2px', { timeout: 1000 });
  await page.keyboard.press('Tab');
  await expect(editor).not.toBeFocused({ timeout: 1000 });
});
