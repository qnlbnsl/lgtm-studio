import { WEB_CONTRACT } from '@lgtm/api/revision';
import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import { Code, ConnectError, type ConnectRouter, type HandlerContext } from '@connectrpc/connect';
import { AgentRole, AgentService, AgentState } from '@lgtm/api/agents';
import { ArchitectureService } from '@lgtm/api/architecture';
import { RunnerService, RunnerState } from '@lgtm/api/runners';
import { DesignGroup, FieldMatch, MockStatus, MockupService, ScreenKind } from '@lgtm/api/mockups';
import { PreviewService } from '@lgtm/api/preview';
import { ProjectKind, ProjectService } from '@lgtm/api/projects';
import { SessionService } from '@lgtm/api/session';
import { TerminalService } from '@lgtm/api/terminals';
import { PhaseScope, WorkService } from '@lgtm/api/work';
import { expect, type Page } from '@playwright/test';
import { controlledAgentWatch, serveAgentServer } from './support/agent-server';
import { serveWebsite, test } from './support/repository-server';

const machine = { id: 'mock-machine', name: 'Drawing machine', state: RunnerState.ONLINE };
const folder = { id: 'mock-folder', runnerId: machine.id, resolvedPath: '/fixture/mockups' };
const repository = { id: 'mock-repo', name: 'Drawing repository', mainBranch: 'main', folders: [folder] };
const project = { id: 'mock-project', name: 'Drawing project', repositoryId: repository.id, folderId: folder.id, runnerId: machine.id, leadAgentId: 'mock-lead' };
const lead = { id: project.leadAgentId, name: 'Project lead', projectId: project.id, runnerId: machine.id, role: AgentRole.PROJECT_LEAD, harness: 'claude', state: AgentState.IDLE, threadRevision: 1n };
const display = 'https://127.0.0.1:18443';
// The recorded pages are at a path of the server.
const pages = '/frames/' + 'k'.repeat(52) + '/';
// A page of the server says when it has drawn something.
const recordedPage = '<h1>Recorded frame</h1><button onclick="this.textContent=42">Try</button>' +
  '<script>parent.postMessage("lgtm-frame-painted", "*")</script>';
const projectDesign = '/p/' + project.id + '/design';
const repositoryDesign = '/r/' + repository.id + '/design';
const exact = { exact: true };
const designPhase = { id: 'design', name: 'Design review', scope: PhaseScope.PROJECT, first: true };

function ended(signal: AbortSignal) {
  return new Promise<void>((resolve) => {
    if (signal.aborted) resolve();
    else signal.addEventListener('abort', () => resolve(), { once: true });
  });
}

const allServices = [ProjectService.typeName, AgentService.typeName, WorkService.typeName, MockupService.typeName];

function fixture(services: string[], importing: boolean) {
  const at = timestampFromMs(Date.now() - 3600_000);
  const screens = [
    { id: 'inbox', name: 'Inbox', kind: ScreenKind.PHONE, rev: 2, status: MockStatus.CHANGED, states: ['Empty'], updatedAt: at, comments: [
      { id: '1', at, text: 'The owner asked for a filter.' },
      { id: '2', at, text: 'Added the filter.', agentId: lead.id, replyTo: '1', rev: 2 },
    ] as { id?: string; at: typeof at; text: string; agentId?: string; replyTo?: string; rev?: number }[] },
    { id: 'settings', name: 'Account settings', kind: ScreenKind.DESKTOP, rev: 1, status: MockStatus.DRAFT, updatedAt: at },
  ];
  const change = { id: 'inbox-change', screenId: 'inbox', fromRev: 1, toRev: 2, at, agentId: 'designer', seen: false };
  const work = {
    revision: 2, screens, changes: [change], components: [{ id: 'filter', name: 'Filter button', real: true, hasDemo: true, sourcePath: 'src/Filter.tsx', screenIds: ['inbox'] }],
    fields: [
      { entity: 'request', name: 'title', match: FieldMatch.MATCHES, sample: 'Review this change', screenIds: ['inbox'] },
      { entity: 'request', name: 'group', match: FieldMatch.DIFFERS, sample: 'Personal', screenIds: ['settings'] },
    ], approvedAt: undefined as typeof at | undefined,
    comments: [{ id: '3', at, text: 'Keep the whole design calm.' }, { id: '4', at, text: 'Calmer colours on every screen.', agentId: lead.id, replyTo: '3' }],
  };
  const file = {
    exists: false, path: 'design/main.pen', modifiedAt: at,
    flows: [{ screen: 'Inbox', state: 'Empty', path: 'design/empty.html' }],
    components: [{ name: 'Filter button', group: 'Controls', rows: ['Small'], columns: ['Pressed'], property: 'State', demoPath: 'design/filter.html' }],
    values: [{ group: DesignGroup.PALETTE, name: 'Accent', designValue: '#123456', websiteValue: '#654321' }, { group: DesignGroup.SPACE, name: 'Inset', designValue: '8px', websiteValue: '12px' }],
  };
  let skipFileRecord = false;
  const calls: { method: string; key: string | null; body: Record<string, unknown> }[] = [];
  const record = (method: string, ctx: HandlerContext, body: Record<string, unknown>) =>
    calls.push({ method, key: ctx.requestHeader.get('Lgtm-Request-Key'), body });
  const watchers = new Set<() => void>();
  const changed = () => { for (const wake of watchers) wake(); };
  async function* follow<T>(signal: AbortSignal, read: (first: boolean) => T) {
    let wake = () => {};
    const listener = () => wake();
    const stop = ended(signal);
    watchers.add(listener);
    try {
      for (let first = true; !signal.aborted; first = false) {
        const next = new Promise<void>((done) => { wake = done; });
        yield read(first);
        await Promise.race([next, stop]);
      }
    } finally { watchers.delete(listener); }
  }

  function routes(router: ConnectRouter) {
    router.rpc(SessionService.method.getServer, () => ({
      product: 'lgtm-studio', contract: WEB_CONTRACT, signedIn: true,
      services,
    }));
    router.rpc(RunnerService.method.watchRunners, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { runners: [machine] } } };
      await ended(signal);
    });
    router.rpc(ProjectService.method.watchRepositories, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { repositories: [repository] } } };
      await ended(signal);
    });
    router.rpc(ProjectService.method.watchProjects, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { projects: [importing ? { ...project, kind: ProjectKind.IMPORT, importScopeReady: true } : project] } } };
      await ended(signal);
    });
    router.rpc(AgentService.method.watchAgents, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { agents: [lead] } } };
      await ended(signal);
    });
    router.rpc(AgentService.method.watchHarnessChoices, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { choices: [] } } };
      await ended(signal);
    });
    controlledAgentWatch(WorkService.method.watchSprints).register(router);
    controlledAgentWatch(WorkService.method.watchTasks).register(router);
    controlledAgentWatch(WorkService.method.watchChannels).register(router);
    controlledAgentWatch(WorkService.method.watchPosts).register(router);
    controlledAgentWatch(AgentService.method.watchThread).register(router);
    router.rpc(WorkService.method.getWorkflow, () => ({ workflow: {
      version: 1, name: 'Drawing workflow', moves: [], phases: [designPhase, { id: 'plan', name: 'Plan', scope: PhaseScope.PROJECT }],
    } }));
    router.rpc(WorkService.method.watchProjectStages, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { stages: [{ id: project.id, phaseId: designPhase.id, phaseEnteredAt: at }] } } };
      await ended(signal);
    });
    router.rpc(TerminalService.method.watchTerminals, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { terminals: [] } } };
      await ended(signal);
    });
    router.rpc(PreviewService.method.watchPreviews, async function* (r, ctx) {
      record('watchPreviews', ctx, r);
      yield { change: { case: 'all', value: { previews: [] } } };
      await ended(ctx.signal);
    });
    router.service(MockupService, {
      watchMockups: (r, ctx) => {
        record('watchMockups', ctx, r);
        const read = () => r.repositoryId ? {
          revision: 1, screens: [screens[0]!], components: work.components, uses: [{ screenId: 'inbox', projectIds: [project.id] }],
        } : work;
        return follow(ctx.signal, (first) => first
          ? { change: { case: 'all', value: { states: [read()] } } }
          : { change: { case: 'saved', value: read() } });
      },
      openMockFrame: (r, ctx) => {
        record('openMockFrame', ctx, r);
        const rev = r.rev ?? 'latest-' + (r.repositoryId ? 1 : work.revision);
        return { frame: { id: String(calls.length), url: pages + [r.screenId || r.componentId, rev, r.state ?? 'default'].join('/') } };
      },
      releaseMockFrame: (r, ctx) => { record('releaseMockFrame', ctx, r); return {}; },
      markMockChangesSeen: (r, ctx) => { record('markMockChangesSeen', ctx, r); change.seen = true; changed(); return {}; },
      sendMockFeedback: (r, ctx) => {
        record('sendMockFeedback', ctx, r);
        if (r.text === 'Try again') throw new ConnectError('The machine is not connected.', Code.Unavailable);
        screens.find((screen) => screen.id === r.screenId)?.comments?.push({ at, text: r.text });
        changed();
        return {};
      },
      approveScreen: (r, ctx) => { record('approveScreen', ctx, r); screens[0]!.status = MockStatus.APPROVED; changed(); return {}; },
      approveDesign: (r, ctx) => {
        record('approveDesign', ctx, r);
        for (const screen of screens) screen.status = MockStatus.APPROVED;
        work.approvedAt = at; changed(); return {};
      },
      watchDesignFile: (r, ctx) => {
        record('watchDesignFile', ctx, r);
        return follow(ctx.signal, (first) => first
          ? { change: { case: 'all', value: { files: [file.exists ? file : { exists: false }] } } }
          : { change: { case: 'saved', value: file } });
      },
      createDesignFile: (r, ctx) => {
        record('createDesignFile', ctx, r);
        if (!skipFileRecord) { file.exists = true; changed(); }
        skipFileRecord = false;
        return {};
      },
      openDesignEditor: (r, ctx) => { record('openDesignEditor', ctx, r); return { frame: { id: 'editor', url: display + '/editor' } }; },
    });
  }
  return {
    routes, callsOf: (method: string) => calls.filter((c) => c.method === method),
    setDesign: (design: Partial<typeof work>) => { Object.assign(work, design); changed(); },
    acknowledgeNextDesignFileWithoutRecording: () => { skipFileRecord = true; },
  };
}

const check = test.extend<{ services: string[]; importing: boolean; site: { origin: string; server: string; peer: ReturnType<typeof fixture> } }>({
  services: [allServices, { option: true }],
  importing: [false, { option: true }],
  site: async ({ page, website, services, importing }, use) => {
    const web = await serveWebsite(website);
    const peer = fixture(services, importing);
    try {
      const server = await serveAgentServer({ pageOrigin: web.origin, tls: true, routes: peer.routes });
      try {
        await page.route('**/*', (route) => {
          const url = new URL(route.request().url());
          if (url.origin === display || url.origin === server.origin && url.pathname.startsWith(pages)) return route.fulfill({ contentType: 'text/html', body: recordedPage });
          return url.origin === server.origin || url.origin === web.origin ? route.continue() : route.abort();
        });
        await page.addInitScript((origin) => localStorage.setItem('lgtm:server', origin), server.origin);
        await use({ origin: web.origin, server: server.origin, peer });
      } finally { await server.stop(); }
    } finally { await web.stop(); }
  },
});
check.use({ ignoreHTTPSErrors: true });
const nav = (page: Page) => page.getByRole('navigation', { name: 'Design views' });
const source = (page: Page) => page.getByRole('combobox', { name: 'Preview source', ...exact });
const active = (page: Page) => nav(page).locator('a[aria-current="page"]');
const editorFrame = (page: Page) => page.locator('iframe[title="OpenPencil"]');
const keyed = (call: { key: string | null } | undefined) => expect(call?.key).toMatch(/^[0-9a-f]{32}$/);

check('mockups open on demand with states, revisions, components and field filters', async ({ page, site }) => {
  await page.goto(site.origin + '/#' + projectDesign + '/screens');
  const inbox = page.getByRole('row').filter({ hasText: 'Inbox' });
  await expect(inbox).toContainText('Changed');
  await expect(inbox).toContainText('2');
  expect(site.peer.callsOf('openMockFrame')).toHaveLength(0);
  await inbox.getByRole('button', { name: 'Inbox preview', ...exact }).click();
  await expect(page.frameLocator('iframe[title="Inbox preview"]').getByRole('heading')).toHaveText('Recorded frame');
  await inbox.getByRole('link', { name: 'Inbox', ...exact }).click();
  await page.getByRole('button', { name: 'Desktop', ...exact }).click();
  const screen = page.frameLocator('iframe[title="Inbox preview"]');
  await screen.getByRole('button', { name: 'Try' }).click();
  await expect(screen.getByRole('button')).toHaveText('42');
  await expect(page.getByRole('link', { name: 'src/Filter.tsx' })).toHaveAttribute('href', '#/p/' + project.id + '/files?f=src%2FFilter.tsx');
  await expect(page.locator('iframe[title="Inbox preview"]')).toHaveCSS('width', '1180px');
  await page.getByRole('combobox', { name: 'State', ...exact }).selectOption('Empty');
  await expect(page.locator('iframe[title="Inbox preview"]')).toHaveAttribute('src', site.server + pages + 'inbox/latest-2/Empty');
  await expect(page.locator('iframe[title="Inbox preview"]')).toHaveAttribute('sandbox', 'allow-scripts allow-popups allow-forms');
  await page.getByRole('link', { name: 'Next screen', ...exact }).click();
  await expect(page.locator('iframe[title="Account settings preview"]')).toHaveAttribute('src', site.server + pages + 'settings/latest-2/default');

  await expect(active(page)).toHaveText('Previews');
  await source(page).selectOption({ label: 'Changes' });
  await expect(page).toHaveURL(site.origin + '/#' + projectDesign + '/changes');
  await expect(active(page)).toHaveText('Previews');
  await page.getByRole('button', { name: 'Compare', ...exact }).click();
  await expect(page.locator('iframe[src="' + site.server + pages + 'inbox/1/default"]')).toBeVisible();
  await expect(page.locator('iframe[src="' + site.server + pages + 'inbox/2/default"]')).toBeVisible();
  await page.getByRole('button', { name: 'Mark seen', ...exact }).click();
  await expect(page.getByRole('button', { name: 'Mark seen', ...exact })).toHaveCount(0);
  const seen = site.peer.callsOf('markMockChangesSeen')[0];
  expect(seen?.body).toMatchObject({ projectId: project.id, changeIds: ['inbox-change'] });
  keyed(seen);

  await source(page).selectOption({ label: 'Components' });
  const component = page.getByRole('row').filter({ hasText: 'Filter button' });
  await expect(component).toContainText('Inbox');
  await expect(component.getByRole('link', { name: 'src/Filter.tsx' })).toBeVisible();
  await component.getByRole('button', { name: 'Filter button preview' }).click();
  await expect(page.locator('iframe[title="Filter button preview"]')).toBeVisible();
  const demo = page.frameLocator('iframe[title="Filter button preview"]');
  await demo.getByRole('button', { name: 'Try' }).click();
  await expect(demo.getByRole('button')).toHaveText('42');
  await source(page).selectOption({ label: 'Data' });
  await page.getByRole('button', { name: /^Differs/ }).click();
  await expect(page.getByRole('row').filter({ hasText: 'request.group' })).toContainText('Account settings');
  await expect(page.getByText('request.title', exact)).toHaveCount(0);
  await expect.poll(() => site.peer.callsOf('releaseMockFrame').length).toBeGreaterThanOrEqual(6);
});

check('open screen previews follow a new design with unchanged screen revisions', async ({ page, site }) => {
  await page.goto(site.origin + '/#' + projectDesign + '/screens');
  const inbox = page.getByRole('row').filter({ hasText: 'Inbox' });
  const preview = page.locator('iframe[title="Inbox preview"]');
  await inbox.getByRole('button', { name: 'Inbox preview', ...exact }).click();
  await expect(preview).toHaveAttribute('src', site.server + pages + 'inbox/latest-2/default');
  site.peer.setDesign({ revision: 3 });
  await expect(preview).toHaveAttribute('src', site.server + pages + 'inbox/latest-3/default');

  await inbox.getByRole('link', { name: 'Inbox', ...exact }).click();
  await page.getByRole('combobox', { name: 'State', ...exact }).selectOption('Empty');
  await expect(preview).toHaveAttribute('src', site.server + pages + 'inbox/latest-3/Empty');
  site.peer.setDesign({ revision: 4 });
  await expect(preview).toHaveAttribute('src', site.server + pages + 'inbox/latest-4/Empty');
  await expect(page.getByText('Revision 2', exact).first()).toBeVisible();
});

check('the owner can approve a recorded design with no screens', async ({ page, site }) => {
  site.peer.setDesign({ revision: 0, screens: [], changes: [], components: [], fields: [], comments: [] });
  await page.goto(site.origin + '/#' + projectDesign + '/screens');
  const approve = page.getByRole('button', { name: 'Approve design', ...exact });
  await expect(approve).toBeDisabled();
  site.peer.setDesign({ revision: 3 });
  await expect(approve).toBeEnabled();
  await approve.click();
  await page.getByRole('dialog').getByRole('button', { name: 'Approve design', ...exact }).click();
  await expect(page.getByText('Approved', exact)).toBeVisible();
  await expect(approve).toHaveCount(0);
  const call = site.peer.callsOf('approveDesign')[0];
  expect(call?.body).toMatchObject({ projectId: project.id, revision: 3 });
  keyed(call);
});

check('feedback and approval use the project and reflect server updates', async ({ page, site }) => {
  await page.goto(site.origin + '/#' + projectDesign + '/screen/inbox');
  await expect(page.getByText('The owner asked for a filter.', exact)).toBeVisible();
  const comment = page.getByRole('textbox', { name: 'Comment', ...exact });
  const send = page.locator('.mk-comments').getByRole('button', { name: 'Send', ...exact });
  await comment.fill('Try again');
  await send.click();
  await expect(page.getByText('The machine is not connected.', exact)).toBeVisible();
  await expect(comment).toHaveValue('Try again');
  await comment.fill('Add a clear button.');
  await send.click();
  await expect(page.getByText('Add a clear button.', exact)).toBeVisible();
  const screenFeedback = site.peer.callsOf('sendMockFeedback').at(-1);
  expect(screenFeedback?.body).toMatchObject({ projectId: project.id, screenId: 'inbox', text: 'Add a clear button.' });
  keyed(screenFeedback);
  await page.getByRole('button', { name: 'Approve', ...exact }).click();
  await expect(page.getByText('Approved', exact)).toBeVisible();
  keyed(site.peer.callsOf('approveScreen')[0]);
  expect(site.peer.callsOf('approveScreen')[0]?.body).toMatchObject({ projectId: project.id, screenId: 'inbox', rev: 2 });

  await page.getByRole('link', { name: 'Edit design', ...exact }).click();
  await expect(page).toHaveURL(site.origin + '/#' + projectDesign);
  await expect(editorFrame(page)).toHaveAttribute('src', display + '/editor');
  expect(site.peer.callsOf('openDesignEditor')[0]?.body).toMatchObject({ projectId: project.id, repositoryId: '' });

  await nav(page).getByRole('link', { name: 'Previews', ...exact }).click();
  await page.getByRole('button', { name: 'Request changes', ...exact }).click();
  await page.getByRole('textbox', { name: 'Requested change', ...exact }).fill('Review the whole design.');
  await page.getByRole('dialog').getByRole('button', { name: 'Send', ...exact }).click();
  const dialog = page.getByRole('dialog');
  await expect(dialog).toHaveCount(0);
  const designFeedback = site.peer.callsOf('sendMockFeedback').at(-1);
  expect(designFeedback?.body).toMatchObject({ projectId: project.id, text: 'Review the whole design.' });
  expect(designFeedback?.body.screenId).toBeUndefined();
  keyed(designFeedback);
  const phase = page.getByRole('navigation', { name: 'Project views', ...exact }).getByRole('link', { name: /^Status/ }).locator('.tab-word');
  await expect(phase).toHaveText(designPhase.name);
  await page.getByRole('button', { name: 'Approve design', ...exact }).click();
  await expect(dialog.getByText('The project moves to Plan', { exact: false })).toHaveCount(0);
  await dialog.getByRole('button', { name: 'Approve design', ...exact }).click();
  const toast = page.locator('.toasts .toast');
  await expect(toast).toHaveText('You approved the design.');
  await expect(page.getByRole('button', { name: 'Approve design', ...exact })).toHaveCount(0);
  await expect(phase).toHaveText(designPhase.name);
  keyed(site.peer.callsOf('approveDesign')[0]);
  expect(site.peer.callsOf('approveDesign')[0]?.body).toMatchObject({ projectId: project.id, revision: 2 });
});

for (const { button, notice, importExisting } of [
  { button: 'Create design file', notice: 'Design file requested', importExisting: false },
  { button: 'Import existing design file', notice: 'Design import requested', importExisting: true },
]) {
  check(`${button} can be retried after the agent request is acknowledged without a file`, async ({ page, site }) => {
    site.peer.acknowledgeNextDesignFileWithoutRecording();
    await page.goto(site.origin + '/#' + repositoryDesign + '/file');
    const request = page.getByRole('button', { name: button, ...exact });
    await request.click();
    await expect(page.locator('.toasts .toast').getByText(notice, exact)).toBeVisible();
    await expect(page.getByText('design/main.pen', exact)).toHaveCount(0);
    await expect(request).toBeEnabled();

    expect(site.peer.callsOf('openDesignEditor')).toHaveLength(0);
    await request.click();
    await expect(editorFrame(page)).toBeVisible();
    await page.locator('summary').filter({ hasText: 'Design details' }).click();
    await expect(page.getByText('design/main.pen', exact)).toBeVisible();
    const calls = site.peer.callsOf('createDesignFile');
    expect(calls).toHaveLength(2);
    for (const call of calls) {
      expect(call.body).toMatchObject({ repositoryId: repository.id, importExisting });
      keyed(call);
    }
    expect(calls[0]?.key).not.toBe(calls[1]?.key);
  });
}

check('closing a background browser tab preserves the active address draft', async ({ page, site }) => {
  await page.addInitScript(() => {
    let receive = (_state: unknown) => {};
    let active = 1;
    let tabs = [{ id: 1, title: 'First site' }, { id: 2, title: 'Second site' }];
    Object.defineProperty(window, 'studioBrowser', { value: {
      listen(fn: typeof receive) { receive = fn; return () => {}; },
      command(name: string, id?: number) {
        if (name !== 'start' && name !== 'select' && name !== 'remove') return;
        if (name === 'select' && id !== undefined) active = id;
        if (name === 'remove') tabs = tabs.filter((tab) => tab.id !== id);
        receive({ active, tabs, url: `https://example.test/${active}`, loading: false, back: false, forward: false, error: '' });
      },
    } });
  });
  await page.goto(site.origin + '/#' + projectDesign + '/browser');
  const address = page.getByRole('textbox', { name: 'Website address' });
  await expect(address).toHaveValue('https://example.test/1');
  await address.fill('first draft');
  await page.getByRole('button', { name: 'Second site', ...exact }).click();
  await expect(address).toHaveValue('https://example.test/2');
  await address.fill('https://example.test/draft');
  const closeBackground = page.getByRole('button', { name: 'Close tab First site', ...exact });
  await closeBackground.click();
  await expect(closeBackground).toHaveCount(0);
  await expect(address).toHaveValue('https://example.test/draft');
});

check.describe('on a server that offers mockups without previews or maps', () => {
  check.use({ services: [ProjectService.typeName, AgentService.typeName, WorkService.typeName, MockupService.typeName] });

  check('the project Design opens, and replies show under the comments they answer', async ({ page, site }) => {
    await page.goto(site.origin + '/#' + projectDesign + '/screens');
    const design = page.locator('.mk-comments');
    await expect(design.getByText('Keep the whole design calm.', exact)).toBeVisible();
    const designReply = design.locator('li.mk-reply');
    await expect(designReply).toContainText('Calmer colours on every screen.');
    await expect(designReply).toContainText(lead.name);

    await page.goto(site.origin + '/#' + projectDesign + '/screen/inbox');
    const reply = page.locator('.mk-comments li.mk-reply');
    await expect(reply).toContainText('Added the filter.');
    await expect(reply).toContainText('Revision 2');
    await reply.getByRole('button', { name: 'Compare', ...exact }).click();
    await expect(reply.locator('iframe[src="' + site.server + pages + 'inbox/1/default"]')).toBeVisible();
    await expect(reply.locator('iframe[src="' + site.server + pages + 'inbox/2/default"]')).toBeVisible();
  });
});

check('the repository shows projects changing a screen and the recorded design file', async ({ page, site }) => {
  await page.goto(site.origin + '/#' + repositoryDesign + '/screens');
  const projectLink = page.getByRole('row').filter({ hasText: 'Inbox' }).getByRole('link', { name: project.name, ...exact });
  await expect(projectLink).toHaveAttribute('href', '#' + projectDesign + '/screen/inbox');
  expect(site.peer.callsOf('watchMockups')[0]?.body).toMatchObject({ repositoryId: repository.id, projectId: '' });
  await nav(page).getByRole('link', { name: 'OpenPencil', ...exact }).click();
  await page.getByRole('button', { name: 'Create design file', ...exact }).click();
  await expect(editorFrame(page)).toBeVisible();
  keyed(site.peer.callsOf('createDesignFile')[0]);
  await nav(page).getByRole('link', { name: 'Previews', ...exact }).click();
  await expect(page.getByRole('button', { name: 'Inbox / Empty', ...exact })).toBeVisible();
  await page.goto(site.origin + '/#' + repositoryDesign + '/file/components/controls');
  await expect(page.getByText('Filter button', exact)).toBeVisible();
  await expect(page.getByText('Pressed', exact)).toBeVisible();
  await page.goto(site.origin + '/#' + repositoryDesign + '/file/palette/colour');
  const accent = page.getByRole('row').filter({ hasText: 'Accent' });
  await expect(accent).toContainText('#123456');
  await expect(accent).toContainText('#654321');
  await expect(active(page)).toHaveText('OpenPencil');
  await expect(editorFrame(page)).toHaveAttribute('src', display + '/editor');
  await expect(editorFrame(page)).toHaveAttribute('sandbox', /allow-same-origin/);
  expect(site.peer.callsOf('openDesignEditor')[0]?.body).toMatchObject({ repositoryId: repository.id, projectId: '' });
});

check('the design editor shows itself while one of its files is still on its way', async ({ page, site }) => {
  await page.route(display + '/**', (route) => route.request().url().endsWith('/never.png') ? new Promise<void>(() => {})
    : route.fulfill({ contentType: 'text/html', body: '<h1>Editor</h1><img src="/never.png">' }));
  await page.goto(site.origin + '/#' + projectDesign + '/screen/inbox');
  await page.getByRole('link', { name: 'Edit design', ...exact }).click();
  const editor = page.locator('.dz-live');
  await expect(editor.frameLocator('iframe').getByRole('heading', { name: 'Editor' })).toBeVisible();
  await expect(editor.getByRole('status')).toHaveCount(0);
});

check('the place of a screen shows Loading until its page has loaded, also after a change of state', async ({ page, site }) => {
  const held: (() => void)[] = [];
  await page.route(site.server + pages + '**', async (route) => {
    await new Promise<void>((done) => { held.push(done); });
    await route.fulfill({ contentType: 'text/html', body: '<h1>Slow page</h1>' });
  });
  await page.goto(site.origin + '/#' + projectDesign + '/screen/inbox');
  const stage = page.locator('.mk-frame');
  const loading = stage.getByRole('status').filter({ hasText: 'Loading' });
  const heading = page.frameLocator('iframe[title="Inbox preview"]').getByRole('heading');
  for (const state of ['', 'Empty']) {
    if (state) await page.getByRole('combobox', { name: 'State', ...exact }).selectOption(state);
    await expect.poll(() => held.length).toBe(1);
    await expect(loading).toBeVisible();
    // The text keeps its size when the screen is drawn small.
    expect((await loading.evaluate((el) => parseFloat(getComputedStyle(el).fontSize) * el.getBoundingClientRect().width / (el as HTMLElement).offsetWidth))).toBeGreaterThan(11);
    held.pop()!();
    // The page has finished loading, but it has drawn nothing yet.
    await expect(heading).toHaveCount(1);
    await page.waitForTimeout(200);
    await expect(loading).toBeVisible();
    await heading.evaluate(() => parent.postMessage('lgtm-frame-painted', '*'));
    await expect(loading).toHaveCount(0);
    await expect(heading).toBeVisible();
  }
});

check('the repository lists the recorded components with their previews', async ({ page, site }) => {
  await page.goto(site.origin + '/#' + repositoryDesign + '/screens');
  await expect(nav(page).getByRole('link')).toHaveText(['OpenPencil', 'Previews']);
  await expect(source(page).locator('option')).toHaveText(['Recorded mockups', 'Components']);
  await source(page).selectOption({ label: 'Components' });
  await expect(page).toHaveURL(new RegExp(repositoryDesign + '/components$'));
  await expect(active(page)).toHaveText('Previews');
  await expect(page.getByRole('row').filter({ hasText: 'Filter button' })).toContainText('Inbox');
  await page.getByRole('button', { name: 'Filter button preview', ...exact }).click();
  await expect(page.frameLocator('iframe[title="Filter button preview"]').getByRole('heading')).toHaveText('Recorded frame');
  // The components of the design file keep their own address.
  await page.goto(site.origin + '/#' + repositoryDesign + '/components/controls');
  await expect(active(page)).toHaveText('OpenPencil');
});

check('a design editor whose display port is out of reach says so and can be tried again', async ({ page, site }) => {
  let reachable = false;
  await page.route(display + '/**', (route) => reachable ? route.fallback() : route.abort('connectionrefused'));
  await page.goto(site.origin + '/#' + repositoryDesign + '/file');
  await page.getByRole('button', { name: 'Create design file', ...exact }).click();
  const warning = page.getByRole('alert').filter({ hasText: 'The frame is unavailable.' });
  await expect(warning).toBeVisible();
  await expect(editorFrame(page)).toHaveCount(0);
  await expect.poll(() => site.peer.callsOf('releaseMockFrame').length).toBe(1);
  reachable = true;
  await warning.getByRole('button').click();
  await expect(editorFrame(page)).toHaveAttribute('src', display + '/editor');
});

check.describe('an import project', () => {
  check.use({ importing: true });

  check('shows Design once it has recorded a screen', async ({ page, site }) => {
    const design = page.getByRole('navigation', { name: 'Project views' }).getByRole('link', { name: 'Design', ...exact });
    site.peer.setDesign({ revision: 0, screens: [] });
    await page.goto(site.origin + '/#/p/' + project.id + '/questions');
    await expect(page.getByRole('navigation', { name: 'Project views' }).getByRole('link', { name: 'Map', ...exact })).toBeVisible();
    await expect.poll(() => site.peer.callsOf('watchMockups').length).toBeGreaterThan(0);
    await expect(design).toHaveCount(0);
    site.peer.setDesign({ revision: 3, screens: [{ id: 'inbox', name: 'Inbox', kind: ScreenKind.PHONE, rev: 2, status: MockStatus.DRAFT, states: ['Empty'], updatedAt: timestampFromMs(Date.now()), comments: [] }] });
    await design.click();
    await expect(design).toHaveAttribute('aria-current', 'page');
    await expect(page.getByRole('navigation', { name: 'Project views' }).getByRole('link').first()).toHaveAccessibleName('Import center');
    await expect(active(page)).toHaveText('OpenPencil');
    await nav(page).getByRole('link', { name: 'Previews', ...exact }).click();
    await page.getByRole('button', { name: 'Inbox preview', ...exact }).click();
    await expect(page.frameLocator('iframe[title="Inbox preview"]').getByRole('heading')).toHaveText('Recorded frame');
    await page.getByRole('navigation', { name: 'Project views' }).getByRole('link', { name: 'Map', ...exact }).click();
    await expect(design).not.toHaveAttribute('aria-current', 'page');
  });
});

check.describe('Design with the desktop browser and architecture available', () => {
  check.use({ services: [...allServices, ArchitectureService.typeName, PreviewService.typeName] });

  check('the project opens OpenPencil inline, preserves edits across previews and releases on exit', async ({ page, site }) => {
    await page.addInitScript(() => {
      Object.defineProperty(window, 'studioBrowser', { value: { listen: () => () => {}, command: () => {} } });
    });
    await page.goto(site.origin + '/#' + projectDesign);
    const top = page.getByRole('navigation', { name: 'Project views', ...exact });
    await expect(top.getByRole('link').first()).toHaveAccessibleName('Command center');
    await expect(top.getByRole('link', { name: 'Design', ...exact })).toHaveAttribute('aria-current', 'page');
    await expect(nav(page).getByRole('link')).toHaveText(['OpenPencil', 'Previews', 'Architecture', 'Browser']);
    await expect(active(page)).toHaveText('OpenPencil');
    const editor = editorFrame(page);
    await expect(editor).toBeVisible();
    await expect(page.getByRole('dialog')).toHaveCount(0);
    await expect(editor).toHaveAttribute('sandbox', 'allow-scripts allow-popups allow-forms allow-same-origin allow-downloads');
    await expect(editor).toHaveAttribute('referrerpolicy', 'no-referrer');
    const edit = editor.contentFrame().getByRole('button');
    await edit.click();
    await expect(edit).toHaveText('42');

    await nav(page).getByRole('link', { name: 'Previews', ...exact }).click();
    await expect(page).toHaveURL(site.origin + '/#' + projectDesign + '/previews');
    await expect(active(page)).toHaveText('Previews');
    await expect(editor).toBeHidden();
    await expect.poll(() => site.peer.callsOf('watchPreviews').length).toBe(1);
    await expect(source(page).locator('option')).toHaveText(['Running product', 'Recorded mockups', 'Components', 'Changes', 'Data']);
    await source(page).selectOption({ label: 'Recorded mockups' });
    await expect(page).toHaveURL(site.origin + '/#' + projectDesign + '/screens');
    await expect(page.getByRole('link', { name: 'Inbox', ...exact })).toBeVisible();
    await expect(active(page)).toHaveText('Previews');
    await nav(page).getByRole('link', { name: 'OpenPencil', ...exact }).click();
    await expect(editor).toBeVisible();
    await expect(edit).toHaveText('42');
    expect(site.peer.callsOf('openDesignEditor')).toHaveLength(1);
    expect(site.peer.callsOf('openDesignEditor')[0]?.body).toMatchObject({ projectId: project.id, repositoryId: '' });
    expect(site.peer.callsOf('releaseMockFrame')).toHaveLength(0);

    await page.evaluate(() => { location.hash = '#/home'; });
    await expect(editor).toHaveCount(0);
    await expect.poll(() => site.peer.callsOf('releaseMockFrame').map(({ body }) => body.id)).toEqual(['editor']);
    await page.locator('.topbar .bell').click();
    await expect(page.getByRole('menu')).toBeVisible();
  });
});

for (const offered of [true, false]) {
  check.describe(offered ? 'With the terminal panel' : 'With the terminal unavailable', () => {
    check.use({ services: offered ? [...allServices, TerminalService.typeName] : allServices });

    for (const [scope, path] of [['project', projectDesign], ['repository', repositoryDesign]] as const) {
      check(`toggling the terminal preserves unsaved edits in the ${scope} drawing`, async ({ page, site }) => {
        await page.goto(site.origin + '/#' + path);
        if (path === repositoryDesign) await page.getByRole('button', { name: 'Create design file', ...exact }).click();
        const editor = editorFrame(page);
        const edit = editor.contentFrame().getByRole('button');
        await edit.click();
        await edit.evaluate(() => window.parent.postMessage({ type: 'lgtm-design-dirty', dirty: true }, '*'));

        // The shortcut belongs to Studio, so move focus out of the editor first.
        await nav(page).getByRole('link', { name: 'OpenPencil', ...exact }).focus();
        await page.keyboard.press('Control+Backquote');
        const panel = offered ? page.getByRole('region', { name: 'Terminal', ...exact })
          : page.getByText('The terminal is not connected yet', exact);
        await expect(panel).toBeVisible();
        await expect(edit).toHaveText('42');
        if (offered) await panel.getByRole('button', { name: 'Close the terminal', ...exact }).click();
        else await page.keyboard.press('Control+Backquote');
        await expect(panel).toHaveCount(0);
        await expect(editor).toBeVisible();
        await expect(edit).toHaveText('42');
        expect(site.peer.callsOf('openDesignEditor')).toHaveLength(1);
        expect(site.peer.callsOf('releaseMockFrame')).toHaveLength(0);
      });
    }
  });
}

check('only leaving Design asks to discard changes reported by OpenPencil', async ({ page, site }) => {
  await page.goto(site.origin + '/#' + projectDesign);
  const editor = editorFrame(page);
  const edit = editor.contentFrame().getByRole('button');
  await edit.click();
  const prompts: string[] = [];
  let leave = false;
  page.on('dialog', async (dialog) => {
    prompts.push(dialog.type());
    if (leave) await dialog.accept();
    else await dialog.dismiss();
  });
  await edit.evaluate(() => window.parent.postMessage({ type: 'lgtm-design-dirty', dirty: true }, '*'));
  await nav(page).getByRole('link', { name: 'Previews', ...exact }).click();
  await expect(active(page)).toHaveText('Previews');
  await expect(editor).toBeHidden();
  expect(prompts).toEqual([]);

  // The parent page cannot clear the editor's dirty state.
  await page.evaluate(() => window.postMessage({ type: 'lgtm-design-dirty', dirty: false }, '*'));
  await page.evaluate(() => { location.hash = '#/home'; });
  await expect.poll(() => prompts).toEqual(['confirm']);
  await expect(page).toHaveURL(site.origin + '/#' + projectDesign + '/screens');
  await nav(page).getByRole('link', { name: 'OpenPencil', ...exact }).click();
  await expect(edit).toHaveText('42');
  expect(site.peer.callsOf('releaseMockFrame')).toHaveLength(0);
  expect(site.peer.callsOf('openDesignEditor')).toHaveLength(1);

  leave = true;
  await page.evaluate(() => { location.hash = '#/home'; });
  await expect(editor).toHaveCount(0);
  expect(prompts).toEqual(['confirm', 'confirm']);
  await expect.poll(() => site.peer.callsOf('releaseMockFrame').map(({ body }) => body.id)).toEqual(['editor']);
});

check('the OpenPencil tab returns to the same repository drawing from project previews', async ({ page, site }) => {
  const drawing = projectDesign + '/file';
  await page.goto(site.origin + '/#' + drawing);
  await page.getByRole('button', { name: 'Create design file', ...exact }).click();
  const edit = editorFrame(page).contentFrame().getByRole('button');
  await edit.click();
  await edit.evaluate(() => window.parent.postMessage({ type: 'lgtm-design-dirty', dirty: true }, '*'));
  await nav(page).getByRole('link', { name: 'Previews', ...exact }).click();
  await expect(active(page)).toHaveText('Previews');
  const editor = nav(page).getByRole('link', { name: 'OpenPencil', ...exact });
  await expect(editor).toHaveAttribute('href', '#' + drawing);
  await editor.click();
  await expect(edit).toHaveText('42');
  expect(site.peer.callsOf('openDesignEditor')).toHaveLength(1);
  expect(site.peer.callsOf('releaseMockFrame')).toHaveLength(0);
});
