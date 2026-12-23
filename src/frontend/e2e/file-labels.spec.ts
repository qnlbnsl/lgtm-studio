// Labels on files, the archive of scratch files, and the request "Personal file" (item s2-rest-J-W of
// docs/specs/2026-12-02-rest-of-the-website-design.md, sprint J).
//
// The website is the real build. A fixture server answers the watches of one project, FileService with its labels and
// its archive, and the watches of requests, so each check sees what the website sent and what it drew. The paired
// checks J1 to J3 run the real server and runner; these checks cover the website's half of them.
import { WEB_CONTRACT } from '@lgtm/api/revision';
import type { MessageInitShape } from '@bufbuild/protobuf';
import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import { Code, ConnectError, type ConnectRouter, type HandlerContext } from '@connectrpc/connect';
import { AgentRole, AgentService, AgentState } from '@lgtm/api/agents';
import {
  CheckoutKind, FileEntryKind, FileKind, FileLabel, FileMark, FileService, GitService, WatchFileLabelsResponseSchema,
  type CheckoutRef, type FileEntry,
} from '@lgtm/api/checkouts';
import { RunnerService, RunnerState } from '@lgtm/api/runners';
import { ProjectService } from '@lgtm/api/projects';
import { RequestAction, RequestDecision, RequestService, RequestState, type RequestSchema } from '@lgtm/api/requests';
import { SessionService } from '@lgtm/api/session';
import { WorkService } from '@lgtm/api/work';
import { expect, type Page } from '@playwright/test';
import { controlledAgentWatch, serveAgentServer } from './support/agent-server';
import { serveWebsite, test } from './support/repository-server';

const exact = { exact: true };
const machine = { id: 'fl-machine', name: 'Labels machine', state: RunnerState.ONLINE, agentLimit: 4 };
const folder = { id: 'fl-folder', runnerId: machine.id, resolvedPath: '/fixture/fl' };
const repository = { id: 'fl-repo', name: 'Labels repository', mainBranch: 'main', folders: [folder] };
const project = { id: 'fl-project', name: 'Labels project', leadAgentId: 'fl-lead', repositoryId: repository.id, folderId: folder.id, runnerId: machine.id };
const lead = { id: project.leadAgentId, name: 'Project lead', projectId: project.id, runnerId: machine.id, role: AgentRole.PROJECT_LEAD, harness: 'claude', state: AgentState.IDLE, threadRevision: 1n };
const builder = { ...lead, id: 'fl-builder', name: 'Builder 1', role: AgentRole.BUILDER, startedByAgentId: lead.id, state: AgentState.WORKING };
const root = `/p/${project.id}`;

const leadRef = { place: { case: 'agentId', value: lead.id } } as const;
const mainRef = { place: { case: 'folderId', value: folder.id } } as const;
const checkouts = [
  { ref: mainRef, label: 'main', kind: CheckoutKind.MAIN, branch: 'main', runnerId: machine.id, runnerName: machine.name, readOnly: true, online: true },
  { ref: leadRef, label: 'lgtm/labels-project', kind: CheckoutKind.PROJECT, branch: 'lgtm/labels-project', runnerId: machine.id, runnerName: machine.name, agentId: lead.id, parentRef: 'main', online: true, projectId: project.id },
];

const text = (value: string) => new TextEncoder().encode(value);
const untilAborted = (signal: AbortSignal) => new Promise<void>((done) => {
  if (signal.aborted) done();
  else signal.addEventListener('abort', () => done(), { once: true });
});

type LabelChange = MessageInitShape<typeof WatchFileLabelsResponseSchema>;
interface Call { method: string; key: string | null; body: Record<string, unknown> }

// The request of a worker for a personal file. No standing rule answers it, so it has no rule options.
const personalRequest: MessageInitShape<typeof RequestSchema> & { id: string } = {
  id: 'req-personal', agentId: builder.id, projectId: project.id, runnerId: machine.id, turn: 1n, state: RequestState.OPEN,
  askedAt: timestampFromMs(Date.now() - 60_000),
  body: { case: 'permission', value: { action: RequestAction.PERSONAL_FILE, title: 'Read notes/private.md', subject: { case: 'files', value: { paths: ['notes/private.md'] } } } },
};

function fixture() {
  // The same files in every checkout. Paths that Git tracks are listed in `tracked`.
  const files = new Map<string, Uint8Array | 'folder'>([
    ['README.md', text('# Labels project\n')], ['notes', 'folder'], ['notes/private.md', text('A private note.\n')],
    ['notes/todo.md', text('A list.\n')], ['scratch', 'folder'], ['scratch/tmp.txt', text('Scratch.\n')],
  ]);
  const tracked = new Set(['README.md', 'notes', 'notes/private.md']);
  const labels = new Map<string, FileLabel>([['notes', FileLabel.PERSONAL]]);
  const archive = [
    { path: 'scratch/old.txt', size: 12n, changedAt: timestampFromMs(Date.parse('2026-11-20T10:00:00Z')) },
    { path: 'scratch/taken.txt', size: 7n, changedAt: timestampFromMs(Date.parse('2026-11-21T10:00:00Z')) },
  ];
  const calls: Call[] = [];
  const watchers = new Set<(change: LabelChange) => void>();
  const record = (method: string, context: HandlerContext, body: Record<string, unknown>) => {
    calls.push({ method, key: context.requestHeader.get('Lgtm-Request-Key'), body });
  };
  const known = (ref: CheckoutRef | undefined) => {
    if (!checkouts.some((c) => c.ref.place.case === ref?.place.case && c.ref.place.value === ref?.place.value)) {
      throw new ConnectError('The checkout is not known.', Code.NotFound);
    }
  };
  const push = (change: LabelChange) => { for (const send of watchers) send(change); };
  function routes(router: ConnectRouter) {
    router.rpc(SessionService.method.getServer, () => ({
      product: 'lgtm-studio', contract: WEB_CONTRACT, signedIn: true,
      services: [ProjectService.typeName, AgentService.typeName, WorkService.typeName, FileService.typeName, GitService.typeName, RequestService.typeName],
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
      yield { change: { case: 'all', value: { agents: [lead, builder] } } };
      await untilAborted(signal);
    });
    router.rpc(AgentService.method.watchHarnessChoices, async function* () {
      yield { change: { case: 'all', value: { choices: [] } } };
    });
    router.rpc(RequestService.method.watchRequests, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { requests: [personalRequest] } } };
      await untilAborted(signal);
    });
    router.rpc(RequestService.method.watchPermissionSettings, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { settings: [{ rulesAnswer: false }] } } };
      await untilAborted(signal);
    });
    router.rpc(RequestService.method.answerRequest, (request, context) => {
      record('answerRequest', context, { requestId: request.requestId, answer: request.answer.case, value: request.answer.value, ruleOption: request.ruleOption });
      return {};
    });
    for (const method of [WorkService.method.watchSprints, WorkService.method.watchTasks, WorkService.method.watchChannels, WorkService.method.watchPosts, AgentService.method.watchThread]) {
      controlledAgentWatch(method).register(router);
    }

    router.service(FileService, {
      listCheckouts: () => ({ checkouts }),
      listFolder: ({ checkout, path }) => {
        known(checkout);
        const prefix = path ? path + '/' : '';
        const entries: Partial<FileEntry>[] = [...files].filter(([p]) => p.startsWith(prefix) && !p.slice(prefix.length).includes('/'))
          .map(([p, v]) => ({
            name: p.slice(prefix.length), kind: v === 'folder' ? FileEntryKind.FOLDER : FileEntryKind.FILE, size: v === 'folder' ? 0n : BigInt(v.length),
            mark: tracked.has(p) ? FileMark.CLEAN : FileMark.UNTRACKED, label: labels.get(p) ?? FileLabel.UNSPECIFIED, tracked: tracked.has(p),
          }))
          .sort((a, b) => (a.kind === b.kind ? (a.name! < b.name! ? -1 : 1) : a.kind === FileEntryKind.FOLDER ? -1 : 1));
        return { entries };
      },
      readFile: ({ checkout, path }) => {
        known(checkout);
        const bytes = files.get(path);
        if (!bytes || bytes === 'folder') throw new ConnectError('The file does not exist.', Code.NotFound);
        return {
          details: { size: BigInt(bytes.length), mediaType: 'text/plain; charset=utf-8', kind: FileKind.TEXT, sha256: new Uint8Array(32), readOnly: checkout?.place.case === 'folderId', modifiedAt: timestampFromMs(Date.now()) },
          data: bytes, more: false,
        };
      },
      setFileLabel: ({ repositoryId, path, label }, context) => {
        record('setFileLabel', context, { repositoryId, path, label });
        if (repositoryId !== repository.id) throw new ConnectError('The repository is not known.', Code.NotFound);
        if (label === FileLabel.SCRATCH && tracked.has(path)) throw new ConnectError('The file is in Git.', Code.FailedPrecondition);
        if (label === FileLabel.UNSPECIFIED) { labels.delete(path); push({ change: { case: 'removedId', value: path } }); }
        else { labels.set(path, label); push({ change: { case: 'saved', value: { path, label } } }); }
        return {};
      },
      watchFileLabels: async function* ({ repositoryId }, { signal }) {
        calls.push({ method: 'watchFileLabels', key: null, body: { repositoryId } });
        const queue: LabelChange[] = [{ change: { case: 'all', value: { paths: [...labels].map(([path, label]) => ({ path, label })) } } }];
        let wake = () => {};
        const send = (change: LabelChange) => { queue.push(change); wake(); };
        watchers.add(send);
        try {
          while (!signal.aborted) {
            while (queue.length) yield queue.shift()!;
            await Promise.race([new Promise<void>((done) => { wake = done; }), untilAborted(signal)]);
          }
        } finally { watchers.delete(send); }
      },
      listArchive: ({ checkout }, context) => {
        record('listArchive', context, { checkout: checkout?.place.value });
        known(checkout);
        return { files: archive };
      },
      restoreArchived: ({ checkout, path }, context) => {
        record('restoreArchived', context, { checkout: checkout?.place.value, path });
        if (path === 'scratch/taken.txt') throw new ConnectError('The path already exists.', Code.AlreadyExists);
        const at = archive.findIndex((f) => f.path === path);
        if (at < 0) throw new ConnectError('The file is not in the archive.', Code.NotFound);
        archive.splice(at, 1);
        files.set(path, text('Restored.\n'));
        return {};
      },
    });
  }
  return {
    routes, calls, labels, push,
    callsOf: (method: string) => calls.filter((c) => c.method === method),
  };
}

type Fixture = ReturnType<typeof fixture>;
const labelsTest = test.extend<{ site: { origin: string; server: Fixture } }>({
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
labelsTest.use({ ignoreHTTPSErrors: true });
labelsTest.beforeEach(({}, info) => {
  labelsTest.skip(info.project.name === 'phone', 'The phone draws the same views as two pages; the desktop run covers the calls.');
});

const tree = (page: Page) => page.getByRole('tree');
const row = (page: Page, name: string) => tree(page).locator('.fx-row').filter({ has: page.locator('.truncate', { hasText: new RegExp(`^${name.replace('.', '\\.')}$`) }) });
const toast = (page: Page) => page.locator('.toasts');
const chooseCheckout = async (page: Page, name: RegExp) => {
  await page.locator('.fx-pick').click();
  await page.getByRole('menuitemradio', { name }).click();
};

async function openFiles(page: Page, origin: string, query = '') {
  await page.goto(`${origin}/#${root}/files${query}`);
  await expect(row(page, 'README.md')).toBeVisible();
}

labelsTest('the tree shows the labels of the repository, and the owner labels a file and removes its label', async ({ page, site }) => {
  await openFiles(page, site.origin, '?f=README.md');
  await expect.poll(() => site.server.callsOf('watchFileLabels').map((c) => c.body)).toEqual([{ repositoryId: repository.id }]);
  // A labelled folder carries its label, and a tracked path under it carries the mark "In Git".
  await expect(row(page, 'notes').locator('.fx-label')).toHaveText('Personal');
  await expect(row(page, 'notes').locator('.fx-tracked')).toHaveText('In Git');
  await row(page, 'notes').click();
  await expect(row(page, 'private.md').locator('.fx-tracked')).toHaveText('In Git');
  await expect(row(page, 'private.md').locator('.fx-label'), 'The folder holds the label, not each file in it.').toHaveCount(0);
  await expect(row(page, 'todo.md').locator('.fx-tracked'), 'An untracked file has no mark.').toHaveCount(0);
  await expect(row(page, 'README.md').locator('.fx-label')).toHaveCount(0);

  // The owner labels a file in the lead's worktree.
  await page.getByRole('button', { name: 'More', ...exact }).click();
  await expect(page.getByRole('menuitemradio', { name: 'No label', ...exact })).toHaveAttribute('aria-checked', 'true');
  await page.getByRole('menuitemradio', { name: 'Personal', ...exact }).click();
  await expect.poll(() => site.server.callsOf('setFileLabel').map((c) => c.body)).toEqual([
    { repositoryId: repository.id, path: 'README.md', label: FileLabel.PERSONAL },
  ]);
  expect(site.server.callsOf('setFileLabel')[0]!.key, 'A label carries a request key.').toMatch(/^[0-9a-f]{32}$/);
  await expect(toast(page)).toContainText('Labelled README.md Personal');
  await expect(row(page, 'README.md').locator('.fx-label')).toHaveText('Personal');
  const head = page.locator('.fx-head');
  await expect(head.locator('.fx-label')).toHaveText('Personal');
  await expect(head.locator('.fx-tracked'), 'A labelled file that Git tracks is marked.').toHaveText('In Git');

  // Every checkout of the repository shows the same labels.
  await chooseCheckout(page, /^main\b/);
  await expect(page.locator('.fx-mach')).toContainText('Read-only');
  await expect(row(page, 'README.md').locator('.fx-label')).toHaveText('Personal');
  await expect(row(page, 'notes').locator('.fx-label')).toHaveText('Personal');

  // The owner removes the label, also in the main checkout.
  await page.getByRole('button', { name: 'More', ...exact }).click();
  await expect(page.getByRole('menuitemradio', { name: 'Personal', ...exact })).toHaveAttribute('aria-checked', 'true');
  await page.getByRole('menuitemradio', { name: 'No label', ...exact }).click();
  await expect.poll(() => site.server.callsOf('setFileLabel').at(-1)?.body).toEqual({ repositoryId: repository.id, path: 'README.md', label: FileLabel.UNSPECIFIED });
  await expect(toast(page)).toContainText('Removed the label of README.md');
  await expect(row(page, 'README.md').locator('.fx-label')).toHaveCount(0);
  await expect(head.locator('.fx-label')).toHaveCount(0);

  // A label removed elsewhere leaves the tree through the watch.
  site.server.labels.delete('notes');
  site.server.push({ change: { case: 'removedId', value: 'notes' } });
  await expect(row(page, 'notes').locator('.fx-label')).toHaveCount(0);
});

labelsTest('a scratch label on a tracked file is refused, and a folder of the main checkout is labelled', async ({ page, site }) => {
  await openFiles(page, site.origin, '?f=README.md');
  await page.getByRole('button', { name: 'More', ...exact }).click();
  await page.getByRole('menuitemradio', { name: 'Scratch', ...exact }).click();
  await expect(toast(page)).toContainText('The file is in Git.');
  await expect(row(page, 'README.md').locator('.fx-label')).toHaveCount(0);

  // A folder of the main checkout, which is read-only, takes a label from its own menu.
  await chooseCheckout(page, /^main\b/);
  await row(page, 'scratch').click();
  await page.getByRole('button', { name: 'Label scratch', ...exact }).click();
  await page.getByRole('menuitemradio', { name: 'Scratch', ...exact }).click();
  await expect.poll(() => site.server.callsOf('setFileLabel').at(-1)?.body).toEqual({ repositoryId: repository.id, path: 'scratch', label: FileLabel.SCRATCH });
  await expect(row(page, 'scratch').locator('.fx-label')).toHaveText('Scratch');
  await expect(row(page, 'tmp.txt').locator('.fx-tracked'), 'An untracked scratch file has no mark.').toHaveCount(0);

  // A folder of a worktree takes a label from the menu of new entries.
  await chooseCheckout(page, /^lgtm\/labels-project\b/);
  await row(page, 'notes').click();
  await page.getByRole('button', { name: 'New file or folder', ...exact }).click();
  await expect(page.getByRole('menuitemradio', { name: 'Personal', ...exact })).toHaveAttribute('aria-checked', 'true');
  await page.keyboard.press('Escape');
});

labelsTest('the archive lists the scratch files of the main checkout, and Restore moves one back', async ({ page, site }) => {
  await openFiles(page, site.origin);
  await page.locator('.fx-pick').click();
  await page.getByRole('menuitem', { name: 'Scratch archive', ...exact }).click();
  const dialog = page.getByRole('dialog');
  const list = dialog.getByRole('list', { name: 'Scratch archive', ...exact });
  await expect(list.getByRole('listitem')).toHaveCount(2);
  await expect(list).toContainText('scratch/old.txt');
  await expect(list).toContainText('20/11/2026');
  expect(site.server.callsOf('listArchive').map((c) => c.body)).toEqual([{ checkout: folder.id }]);
  // A path that is taken keeps the file in the archive and says why.
  await dialog.getByRole('button', { name: 'Restore scratch/taken.txt', ...exact }).click();
  await expect(dialog.getByRole('alert')).toHaveText('The path already exists.');
  await expect(list.getByRole('listitem')).toHaveCount(2);
  await dialog.getByRole('button', { name: 'Restore scratch/old.txt', ...exact }).click();
  await expect(toast(page)).toContainText('Restored scratch/old.txt');
  await expect(list.getByRole('listitem')).toHaveCount(1);
  const restores = site.server.callsOf('restoreArchived');
  expect(restores.map((c) => c.body)).toEqual([{ checkout: folder.id, path: 'scratch/taken.txt' }, { checkout: folder.id, path: 'scratch/old.txt' }]);
  expect(restores[1]!.key).toMatch(/^[0-9a-f]{32}$/);
  await dialog.getByRole('button', { name: 'Close', ...exact }).click();
  await row(page, 'scratch').click();
  await expect(row(page, 'old.txt'), 'The restored file is listed again.').toBeVisible();
});

labelsTest('a request for a personal file shows its action and path, and has no standing answer', async ({ page, site }) => {
  await page.goto(`${site.origin}/#${root}/questions/${personalRequest.id}`);
  const doc = page.locator('article.qd');
  await expect(doc.getByRole('heading', { name: 'Personal file', ...exact })).toBeVisible();
  await expect(doc.getByText('notes/private.md', exact)).toBeVisible();
  await expect(doc.getByRole('button', { name: 'Deny', ...exact })).toBeVisible();
  await expect(doc.getByRole('button', { name: 'More ways to allow', ...exact }), 'No standing rule answers this action.').toHaveCount(0);
  await expect(doc.getByRole('button', { name: 'More ways to deny', ...exact })).toHaveCount(0);
  await doc.getByRole('button', { name: 'Allow', ...exact }).click();
  await expect.poll(() => site.server.callsOf('answerRequest').map((c) => c.body)).toEqual([
    { requestId: personalRequest.id, answer: 'decision', value: RequestDecision.ALLOW, ruleOption: undefined },
  ]);
});
