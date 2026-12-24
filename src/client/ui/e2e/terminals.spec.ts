// The terminals of a project on a server (item s2-rest-C-W of docs/specs/2026-12-02-rest-of-the-website-design.md).
//
// The website is the real build. A fixture server answers the watches that a project needs, the settings of the
// service, and TerminalService with shells held in memory: a shell echoes what it is sent. So each check sees what the
// website sent and what it drew. The paired checks C1 to C6 run the real server and runner; these checks cover the
// website's half of them.
import { WEB_CONTRACT } from '@lgtm/api/revision';
import type { MessageInitShape } from '@bufbuild/protobuf';
import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import { Code, ConnectError, type ConnectRouter, type HandlerContext } from '@connectrpc/connect';
import { AgentRole, AgentService, AgentState, ThreadItemKind } from '@lgtm/api/agents';
import { ChatService } from '@lgtm/api/chats';
import { CheckoutKind, FileService } from '@lgtm/api/checkouts';
import { RunnerService, RunnerState } from '@lgtm/api/runners';
import { ProjectService } from '@lgtm/api/projects';
import { SessionService } from '@lgtm/api/session';
import { SettingsService } from '@lgtm/api/settings';
import { TerminalService, TerminalState, type OwnerShellContextSchema } from '@lgtm/api/terminals';
import { WorkService } from '@lgtm/api/work';
import { expect, type BrowserContext, type Locator, type Page } from '@playwright/test';
import { controlledAgentWatch, serveAgentServer } from './support/agent-server';
import { serveWebsite, test } from './support/repository-server';

const exact = { exact: true };
const machine = { id: 'tt-machine', name: 'Terminal machine', state: RunnerState.ONLINE, agentLimit: 4, hostsServer: true };
const folder = { id: 'tt-folder', runnerId: machine.id, resolvedPath: '/fixture/tt' };
const repository = { id: 'tt-repo', name: 'Terminal repository', mainBranch: 'main', folders: [folder] };
const project = { id: 'tt-project', name: 'Terminal project', goal: 'Work in a shell.', leadAgentId: 'tt-lead', repositoryId: repository.id, folderId: folder.id, runnerId: machine.id, branch: 'lgtm/terminal-project' };
const agent = (id: string, name: string, role: AgentRole, threadRevision = 1n) =>
  ({ id, name, projectId: project.id, runnerId: machine.id, role, harness: 'claude', state: AgentState.IDLE, threadRevision });
const lead = agent('tt-lead', 'Project lead', AgentRole.PROJECT_LEAD);
const builder = { ...agent('tt-builder', 'Builder 1', AgentRole.BUILDER), startedByAgentId: lead.id };
const leadRef = { place: { case: 'agentId', value: lead.id } } as const;
const builderRef = { place: { case: 'agentId', value: builder.id } } as const;
const checkouts = [
  { ref: leadRef, label: 'lgtm/terminal-project', kind: CheckoutKind.PROJECT, branch: project.branch, runnerId: machine.id, runnerName: machine.name, agentId: lead.id, online: true, projectId: project.id },
  { ref: builderRef, label: 'lgtm/terminal-project-builder-1', kind: CheckoutKind.WORKER, branch: 'lgtm/terminal-project-builder-1', runnerId: machine.id, runnerName: machine.name, agentId: builder.id, online: true, projectId: project.id },
];
const root = `/p/${project.id}`;
const encoder = new TextEncoder();
const decoder = new TextDecoder();

const untilAborted = (signal: AbortSignal) => new Promise<void>((done) => {
  if (signal.aborted) done();
  else signal.addEventListener('abort', () => done(), { once: true });
});

// A stream that sends its first frames, then every frame that the fixture sends to it, until it is aborted or failed.
function stream<F>() {
  const subscribers = new Set<{ push(frame: F): void; fail(error: Error): void }>();
  return {
    send(frame: F) { for (const s of subscribers) s.push(frame); },
    fail(error: Error) { for (const s of [...subscribers]) s.fail(error); },
    async *open(first: F[], signal: AbortSignal, done?: () => void): AsyncGenerator<F> {
      const queue: F[] = [...first];
      let failure: Error | undefined;
      let wake = () => {};
      const subscriber = { push: (frame: F) => { queue.push(frame); wake(); }, fail: (error: Error) => { failure = error; wake(); } };
      subscribers.add(subscriber);
      try {
        while (!signal.aborted) {
          while (queue.length) yield queue.shift()!;
          if (failure) throw failure;
          await Promise.race([new Promise<void>((go) => { wake = go; }), untilAborted(signal)]);
        }
      } finally { subscribers.delete(subscriber); done?.(); }
    },
  };
}

interface Call { method: string; key: string | null; body: Record<string, unknown> }
type ShellContext = MessageInitShape<typeof OwnerShellContextSchema>;
interface Shell {
  record: { id: string; name: string; place: unknown; runnerId: string; folderLabel: string; state: TerminalState; openedAt: ReturnType<typeof timestampFromMs>; exitCode?: number };
  output: Uint8Array;
  holder: string | null;
  ownerShellContext?: ShellContext;
  frames: ReturnType<typeof stream<object>>;
}

function fixture() {
  const calls: Call[] = [];
  const record = (method: string, context: HandlerContext, body: Record<string, unknown>) => {
    calls.push({ method, key: context.requestHeader.get('Lgtm-Request-Key'), body });
  };
  const state = { viewTool: false, nextWrite: undefined as 'outOfOrder' | 'lostReply' | undefined, settings: { revision: 1n, terminalsEnabled: false } as Record<string, unknown> & { revision: bigint }, thread: [] as object[] };
  const shells = new Map<string, Shell>();
  const terminalFeed = stream<object>();
  const settingsFeed = stream<object>();
  let attachments = 0; let opened = 0;

  const save = (shell: Shell) => terminalFeed.send({ change: { case: 'saved', value: shell.record } });
  const reportContext = (shell: Shell, snapshot: ShellContext) => {
    shell.ownerShellContext = snapshot;
    shell.frames.send({ change: { case: 'ownerShellContext', value: snapshot } });
  };
  const shellOf = (id: string) => {
    const shell = shells.get(id);
    if (!shell) throw new ConnectError('The terminal does not exist.', Code.NotFound);
    return shell;
  };
  const print = (shell: Shell, text: string) => {
    const bytes = encoder.encode(text);
    const offset = BigInt(shell.output.length);
    const next = new Uint8Array(shell.output.length + bytes.length);
    next.set(shell.output); next.set(bytes, shell.output.length);
    shell.output = next;
    shell.frames.send({ change: { case: 'output', value: { offset, data: bytes } } });
  };
  const make = (id: string, name: string, place: unknown, folderLabel: string, holder: string | null = null) => {
    const shell: Shell = {
      record: { id, name, place, runnerId: machine.id, folderLabel, state: TerminalState.OPEN, openedAt: timestampFromMs(Date.UTC(2026, 11, 2, 9) + opened++ * 1000) },
      output: new Uint8Array(), holder, frames: stream<object>(),
    };
    shells.set(id, shell);
    print(shell, `${name.toLowerCase().replace(/\s+/g, '-')} $ `);
    return shell;
  };

  function routes(router: ConnectRouter) {
    router.rpc(SessionService.method.getServer, () => ({
      product: 'lgtm-studio', contract: WEB_CONTRACT, signedIn: true,
      services: [ChatService.typeName, ProjectService.typeName, AgentService.typeName, WorkService.typeName, FileService.typeName, SettingsService.typeName, TerminalService.typeName],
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
    router.rpc(AgentService.method.watchHarnessChoices, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { choices: [] } } };
      await untilAborted(signal);
    });
    router.rpc(AgentService.method.watchThread, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { threadRevision: 1n, items: state.thread, hasOlderItems: false } }, position: { value: 1n } };
      await untilAborted(signal);
    });
    for (const method of [WorkService.method.watchSprints, WorkService.method.watchTasks, WorkService.method.watchChannels, WorkService.method.watchPosts,
      WorkService.method.watchProjectStages]) {
      controlledAgentWatch(method).register(router);
    }
    router.service(FileService, { listCheckouts: () => ({ checkouts }) });
    router.service(SettingsService, {
      watchServiceSettings: (_, { signal }) => settingsFeed.open([{ change: { case: 'all', value: { views: [{ settings: state.settings, effectivePublicAddress: 'https://127.0.0.1:9443' }] } } }], signal),
      setServiceSettings: (request, context) => {
        record('setServiceSettings', context, { baseRevision: request.baseRevision, settings: request.settings });
        state.settings = { ...request.settings, revision: state.settings.revision + 1n } as typeof state.settings;
        settingsFeed.send({ change: { case: 'saved', value: { settings: state.settings, effectivePublicAddress: 'https://127.0.0.1:9443' } } });
        return { settings: state.settings };
      },
    });
    router.service(TerminalService, {
      watchTerminals: (_, { signal }) => terminalFeed.open([{ change: { case: 'all', value: { terminals: [...shells.values()].map((x) => x.record) } } }], signal),
      openTerminal: (request, context) => {
        record('openTerminal', context, { place: request.place, name: request.name, cols: request.cols, rows: request.rows });
        if (!state.settings.terminalsEnabled) throw new ConnectError('Terminals are turned off in Settings.', Code.FailedPrecondition);
        const checkout = request.place?.checkout?.place;
        const label = checkouts.find((c) => checkout?.case === 'agentId' && c.ref.place.value === checkout.value)?.label ?? project.branch;
        const shell = make('tt-term-' + (shells.size + 1), request.name, request.place, label);
        save(shell);
        return { terminal: shell.record };
      },
      attachTerminal: (request, context) => {
        record('attachTerminal', context, { terminalId: request.terminalId, offset: request.offset });
        const shell = shellOf(request.terminalId);
        const attachId = 'tt-attach-' + ++attachments;
        if (shell.holder === null) shell.holder = attachId;
        const first: object[] = [{ change: { case: 'attached', value: {
          attachId, holdsInput: shell.holder === attachId, oldestOffset: 0n, ownerShellContext: shell.ownerShellContext,
        } } }];
        if (request.offset < BigInt(shell.output.length)) {
          first.push({ change: { case: 'output', value: { offset: request.offset, data: shell.output.subarray(Number(request.offset)) } } });
        }
        const mine = shell.frames;
        const frames = mine.open(first, context.signal, () => { if (shell.holder === attachId) shell.holder = null; });
        return (async function* () {
          for await (const frame of frames) {
            const change = (frame as { change: { case: string; value: unknown } }).change;
            // A change of the holder goes to every attachment, each with its own answer.
            if (change.case === 'holder') yield { change: { case: 'holdsInput', value: change.value === attachId } };
            else yield frame;
          }
        })();
      },
      reportTerminalView: (request, context) => {
        record('reportTerminalView', context, { terminalId: request.terminalId, attachId: request.attachId, view: request.view });
        return { toolReady: state.viewTool };
      },
      uploadTerminalImage: (request, context) => {
        record('uploadTerminalImage', context, { terminalId: request.terminalId, attachId: request.attachId, size: request.image.length });
        return { path: '/tmp/lgtm-term-123/clipboard-' + 'a'.repeat(32) + '.png' };
      },
      writeTerminal: (request, context) => {
        record('writeTerminal', context, { terminalId: request.terminalId, attachId: request.attachId, sequence: request.sequence, data: decoder.decode(request.data) });
        const shell = shellOf(request.terminalId);
        if (shell.holder !== request.attachId) throw new ConnectError('Another page holds this terminal.', Code.FailedPrecondition);
        const fault = state.nextWrite;
        state.nextWrite = undefined;
        if (fault === 'outOfOrder') throw new ConnectError('The input arrived out of order.', Code.Aborted);
        print(shell, decoder.decode(request.data).replace(/\r/g, '\r\n'));
        if (fault === 'lostReply') throw new ConnectError('Reply lost.', Code.Unavailable);
        return {};
      },
      resizeTerminal: (request, context) => {
        record('resizeTerminal', context, { terminalId: request.terminalId, attachId: request.attachId, cols: request.cols, rows: request.rows });
        return {};
      },
      takeOverTerminal: (request, context) => {
        record('takeOverTerminal', context, { terminalId: request.terminalId, attachId: request.attachId });
        const shell = shellOf(request.terminalId);
        shell.holder = request.attachId;
        shell.frames.send({ change: { case: 'holder', value: request.attachId } });
        return {};
      },
      renameTerminal: (request, context) => {
        record('renameTerminal', context, { terminalId: request.terminalId, name: request.name });
        const shell = shellOf(request.terminalId);
        shell.record = { ...shell.record, name: request.name };
        save(shell);
        return { terminal: shell.record };
      },
      closeTerminal: (request, context) => {
        record('closeTerminal', context, { terminalId: request.terminalId });
        const shell = shellOf(request.terminalId);
        shell.record = { ...shell.record, state: TerminalState.ENDED, exitCode: 0 };
        shell.frames.send({ change: { case: 'end', value: { exitCode: 0 } } });
        save(shell);
        return {};
      },
    });
  }
  return {
    routes, calls, state, shells, make, print, reportContext,
    callsOf: (method: string) => calls.filter((c) => c.method === method),
    /** Ends every attachment of a terminal as a dropped stream does. */
    drop(id: string) { shellOf(id).frames.fail(new ConnectError('The stream dropped.', Code.Unavailable)); },
  };
}

type Fixture = ReturnType<typeof fixture>;
const terminalTest = test.extend<{ site: { origin: string; server: Fixture } }>({
  site: async ({ context, website }, use) => {
    const web = await serveWebsite(website);
    try {
      const server = fixture();
      const peer = await serveAgentServer({ pageOrigin: web.origin, tls: true, routes: server.routes });
      try {
        await allow(context, [web.origin, peer.origin], peer.origin);
        await use({ origin: web.origin, server });
      } finally {
        await peer.stop();
      }
    } finally {
      await web.stop();
    }
  },
});
async function allow(context: BrowserContext, origins: string[], serverOrigin: string) {
  const allowed = new Set(origins);
  await context.route('**/*', (route) => allowed.has(new URL(route.request().url()).origin) ? route.continue() : route.abort());
  await context.addInitScript((origin) => localStorage.setItem('lgtm:server', origin), serverOrigin);
}
terminalTest.use({ ignoreHTTPSErrors: true });
terminalTest.beforeEach(({}, info) => {
  terminalTest.skip(info.project.name === 'phone' && !info.title.startsWith('Super chat'), 'The phone draws the same panel; the desktop run checks the extra keys at a narrow width.');
});

const panel = (page: Page) => page.getByRole('region', { name: 'Terminal', ...exact });
const shown = (page: Page) => panel(page).locator('.term-host:not([hidden]) .xterm-rows');
const sidebarTerminal = (page: Page) => page.locator('.side-top').getByRole('button', { name: 'Terminal' });
const written = (server: Fixture, terminalId: string) => server.callsOf('writeTerminal').filter((c) => c.body.terminalId === terminalId);
const turnOn = (server: Fixture) => { server.state.settings = { ...server.state.settings, terminalsEnabled: true }; };

terminalTest('an open xterm applies font preferences and sends its new dimensions', async ({ page, site }) => {
  turnOn(site.server);
  await page.goto(`${site.origin}/#${root}/conversation`);
  await sidebarTerminal(page).click();
  await panel(page).getByRole('button', { name: 'New session' }).first().click();
  await page.getByRole('menuitem', { name: /lgtm\/terminal-project-builder-1 · Terminal machine/ }).click();
  await expect(shown(page)).toContainText('terminal-1 $');
  await expect(shown(page)).toHaveCSS('font-size', '13px');
  await expect(shown(page)).toHaveCSS('font-variant-ligatures', 'none');
  const resized = () => site.server.callsOf('resizeTerminal').at(-1)?.body;
  await expect.poll(resized).toBeDefined();
  const before = resized();

  await page.evaluate(() => {
    const { act } = window.lgtm as unknown as { act: typeof import('../src/actions') };
    act.setPref('terminalFontName', 'MesloLGS NF');
    act.setPref('termFont', 15);
    act.setPref('terminalLigatures', true);
  });
  await expect(shown(page)).toHaveCSS('font-family', /^["']?MesloLGS NF["']?, ["']?JetBrains Mono/);
  await expect(shown(page)).toHaveCSS('font-size', '15px');
  await expect(shown(page)).toHaveCSS('font-variant-ligatures', 'normal');
  await expect(shown(page)).toHaveCSS('font-feature-settings', '"calt", "liga"');
  await expect.poll(() => resized()?.cols).toBeLessThan(Number(before?.cols));
  await expect(shown(page)).toContainText('terminal-1 $');
  expect(site.server.callsOf('openTerminal')).toHaveLength(1);

  await page.evaluate(() => {
    const { act } = window.lgtm as unknown as { act: typeof import('../src/actions') };
    act.setPref('terminalFontName', 'Font "quoted"; } </style>');
  });
  await expect(shown(page)).toHaveCSS('font-family', /Font.*quoted.*} <\/style>.*JetBrains Mono/);
  await expect(shown(page)).toContainText('terminal-1 $');
  await expect(page.getByRole('main')).toBeVisible();
});

terminalTest('Remote access turns terminals on, and the panel says when they are off', async ({ page, site }) => {
  await page.goto(`${site.origin}/#${root}/conversation`);
  await sidebarTerminal(page).click();
  await expect(panel(page)).toContainText('Terminals are turned off in Settings.');
  await panel(page).getByRole('link', { name: 'Open Service settings', ...exact }).click();
  const terminals = page.getByRole('switch', { name: 'Project terminal', ...exact });
  await expect(terminals).toHaveAttribute('aria-checked', 'false');
  await terminals.click();
  await expect(terminals).toHaveAttribute('aria-checked', 'true');
  const saved = site.server.callsOf('setServiceSettings').at(-1)!;
  expect(saved.body.settings).toMatchObject({ terminalsEnabled: true });
  expect(saved.key, 'A change carries a request key.').toMatch(/^[0-9a-f]{32}$/);

  // Control and the backtick key open the panel of the project; it now offers a session.
  await page.goto(`${site.origin}/#${root}/conversation`);
  await expect(panel(page)).toContainText('No open sessions');
  await page.keyboard.press('Control+Backquote');
  await expect(panel(page)).toHaveCount(0);
  await page.keyboard.press('Control+Backquote');
  await expect(panel(page).getByRole('button', { name: 'New session' })).toBeVisible();
});

terminalTest('A terminal opens in a checkout, shows its output, takes keys, and is renamed and closed', async ({ page, site }) => {
  turnOn(site.server);
  await page.goto(`${site.origin}/#${root}/conversation`);
  await sidebarTerminal(page).click();
  await panel(page).getByRole('button', { name: 'New session' }).first().click();
  await page.getByRole('menuitem', { name: /lgtm\/terminal-project-builder-1 · Terminal machine/ }).click();
  await expect.poll(() => site.server.callsOf('openTerminal').length).toBe(1);
  const open = site.server.callsOf('openTerminal')[0]!;
  expect(open.key).toMatch(/^[0-9a-f]{32}$/);
  expect(open.body).toMatchObject({ name: 'Terminal 1', place: { place: { case: 'projectId', value: project.id }, checkout: builderRef } });
  await expect(panel(page).getByRole('tab', { name: 'Terminal 1' })).toHaveAttribute('aria-selected', 'true');
  await expect(shown(page)).toContainText('terminal-1 $');

  // The keys go in order, each call with the next sequence number of the attachment.
  await panel(page).locator('.term-host:not([hidden]) .xterm').click();
  await page.keyboard.type('echo hi');
  await page.keyboard.press('Enter');
  await expect(shown(page)).toContainText('terminal-1 $ echo hi');
  await expect.poll(() => written(site.server, 'tt-term-1').map((c) => c.body.data).join('')).toBe('echo hi\r');
  const writes = written(site.server, 'tt-term-1');
  expect(writes.map((c) => c.body.sequence)).toEqual(writes.map((_, i) => BigInt(i + 1)));
  expect(new Set(writes.map((c) => c.body.attachId)).size).toBe(1);
  expect(site.server.callsOf('resizeTerminal').length, 'The page that holds the input sends its size.').toBeGreaterThan(0);

  // At a phone's width the extra keys send what a keyboard would: Control and C is an interrupt.
  await page.setViewportSize({ width: 800, height: 900 });
  await panel(page).getByRole('button', { name: 'Ctrl', ...exact }).click();
  await expect(panel(page).getByRole('button', { name: 'Ctrl', ...exact })).toHaveAttribute('aria-pressed', 'true');
  await page.keyboard.type('c');
  await expect.poll(() => written(site.server, 'tt-term-1').at(-1)?.body.data).toBe('\x03');
  await page.setViewportSize({ width: 1280, height: 900 });

  // Closing the panel leaves the terminal; opening it again goes on from the output the page has.
  const attaches = () => site.server.callsOf('attachTerminal').filter((c) => c.body.terminalId === 'tt-term-1');
  await page.keyboard.press('Control+Backquote');
  await expect(panel(page)).toHaveCount(0);
  await page.keyboard.press('Control+Backquote');
  await expect.poll(() => attaches().length).toBe(2);
  expect(attaches()[1]!.body.offset).toBe(BigInt(site.server.shells.get('tt-term-1')!.output.length));
  await expect(shown(page)).toContainText('terminal-1 $ echo hi');

  await panel(page).getByRole('button', { name: 'Session actions' }).click();
  await page.getByRole('menuitem', { name: 'Rename session' }).click();
  await page.getByLabel('Name', exact).fill('Build shell');
  await page.getByRole('button', { name: 'Rename', ...exact }).click();
  await expect(panel(page).getByRole('tab', { name: 'Build shell' })).toBeVisible();
  expect(site.server.callsOf('renameTerminal')[0]).toMatchObject({ body: { terminalId: 'tt-term-1', name: 'Build shell' }, key: expect.stringMatching(/^[0-9a-f]{32}$/) });

  await panel(page).getByRole('button', { name: 'Close Build shell', ...exact }).click();
  await expect.poll(() => site.server.callsOf('closeTerminal').length).toBe(1);
  expect(site.server.callsOf('closeTerminal')[0]!.key).toMatch(/^[0-9a-f]{32}$/);
  await expect(panel(page)).toContainText('No open sessions');
});

terminalTest('A second page watches until it takes over, and a broken stream or a reload reattaches', async ({ page, context, site }) => {
  turnOn(site.server);
  const shell = site.server.make('tt-term-1', 'Terminal 1', { place: { case: 'projectId', value: project.id }, checkout: leadRef }, project.branch);
  site.server.print(shell, 'npm test\r\n42 passed\r\n');
  await page.goto(`${site.origin}/#${root}/conversation`);
  await sidebarTerminal(page).click();
  await expect(shown(page)).toContainText('42 passed');

  const other = await context.newPage();
  await other.goto(`${site.origin}/#${root}/conversation`);
  await expect(panel(other)).toContainText('Another page holds this terminal.');
  await expect(shown(other)).toContainText('42 passed');
  await panel(other).locator('.term-host:not([hidden]) .xterm').click();
  await other.keyboard.type('ls');
  await other.waitForTimeout(100);
  expect(written(site.server, 'tt-term-1'), 'The keys of a page that does not hold the input are not sent.').toHaveLength(0);

  await panel(other).getByRole('button', { name: 'Take over', ...exact }).click();
  await expect(panel(page)).toContainText('Another page holds this terminal.');
  await expect(panel(other)).not.toContainText('Another page holds this terminal.');
  const takeOver = site.server.callsOf('takeOverTerminal')[0]!;
  await other.keyboard.type('ls');
  await expect.poll(() => written(site.server, 'tt-term-1').map((c) => c.body.data).join('')).toBe('ls');
  expect(written(site.server, 'tt-term-1')[0]!.body.attachId).toBe(takeOver.body.attachId);

  // A dropped stream is opened again from the offset the page reached.
  const attaches = () => site.server.callsOf('attachTerminal');
  const before = attaches().length;
  site.server.drop('tt-term-1');
  await expect.poll(() => attaches().length).toBe(before + 2);
  const length = BigInt(shell.output.length);
  expect(attaches().slice(before).map((c) => c.body.offset)).toEqual([length, length]);

  // A reload attaches from the start, and the screen shows the kept output again.
  await other.reload();
  await expect(shown(other)).toContainText('42 passed');
  expect(attaches().at(-1)!.body.offset).toBe(0n);
  await other.close();
});

terminalTest('"Paste in terminal" puts a command of an agent\'s message at the prompt of a new terminal without running it', async ({ page, site }) => {
  turnOn(site.server);
  site.server.state.thread = [
    { number: 1n, turn: 1n, threadRevision: 1n, kind: ThreadItemKind.AGENT, content: { case: 'text', value: 'Run the checks:\n\n```sh\ngit status\npnpm test\n```\n\nThen tell me.' } },
  ];
  await page.goto(`${site.origin}/#${root}/conversation`);
  const message = page.locator('.msg', { hasText: 'Run the checks:' });
  await expect(message).toContainText('Then tell me.');
  await message.getByRole('button', { name: 'Paste in terminal', ...exact }).click();
  await expect.poll(() => site.server.callsOf('openTerminal').length).toBe(1);
  expect(site.server.callsOf('openTerminal')[0]!.body).toMatchObject({ name: 'Terminal 1', place: { place: { case: 'projectId', value: project.id } } });
  await expect.poll(() => written(site.server, 'tt-term-1').map((c) => c.body.data).join('')).toBe('git status && pnpm test');
  await expect(shown(page)).toContainText('terminal-1 $ git status && pnpm test');
});

terminalTest('Owner terminal context comes from the shell stream and is replayed for another page', async ({ page, context, site }) => {
  turnOn(site.server);
  const shell = site.server.make('tt-term-owner', builder.name, { place: { case: 'projectId', value: project.id }, checkout: builderRef }, checkouts[1]!.label);
  site.server.reportContext(shell, { directory: '/fixture/tt', startingDirectory: true });
  await page.goto(`${site.origin}/#${root}/conversation`);
  await sidebarTerminal(page).click();
  const status = (p: Page) => panel(p).locator('.term-status');
  await expect(status(page)).toContainText('Starting directory');
  await expect(status(page)).not.toContainText(checkouts[1]!.label);
  const checkout = { directory: '/fixture/tt/work', gitRef: { case: 'branch', value: 'feature/confirmed' } } as const;
  site.server.reportContext(shell, checkout);
  await expect(status(page)).toContainText(checkout.directory);
  await expect(status(page)).toContainText('feature/confirmed');
  await expect(status(page)).not.toContainText('Starting directory');
  site.server.reportContext(shell, { ...checkout, command: 'sleep' });
  site.server.print(shell, 'working\r\n');
  await expect(status(page)).toContainText(/Running.+sleep/i);
  await expect(shown(page)).toContainText('working');

  const other = await context.newPage();
  await other.goto(`${site.origin}/#${root}/conversation`);
  await expect(status(other)).toContainText(/Running.+sleep/i);
  await expect(panel(other).getByRole('tab', { name: 'Builder 1', ...exact })).toBeVisible();
  await expect(panel(other)).toContainText('Another page holds this terminal.');
  await panel(other).getByRole('button', { name: 'Session actions' }).click();
  await expect(panel(other).getByRole('menuitem', { name: 'Take over agent session', ...exact })).toHaveCount(0);
  await other.keyboard.press('Escape');
  await panel(other).getByRole('button', { name: 'Take over', ...exact }).click();
  await expect.poll(() => site.server.callsOf('takeOverTerminal').length).toBe(1);
  await expect(other.getByRole('dialog')).toHaveCount(0);
  site.server.print(shell, '^C\r\nfixture $ ');
  site.server.reportContext(shell, checkout);
  for (const view of [page, other]) {
    await expect(shown(view)).toContainText('fixture $');
    await expect(status(view)).not.toContainText(/Running.+sleep/i);
    await expect(status(view)).toContainText('feature/confirmed');
  }
  await other.close();
});

terminalTest('Super chat resumes only the requested session in a fresh machine terminal and reconnects without replaying the command', async ({ page, site }) => {
  turnOn(site.server);
  await page.goto(`${site.origin}/#${root}/conversation`);
  const launcher = page.getByRole('button', { name: 'Open Studio chat' });
  await launcher.click();
  const chat = page.getByRole('dialog', { name: 'Studio chat' });
  await chat.getByRole('button', { name: 'Super chat' }).click();
  const start = chat.getByRole('button', { name: 'Open on Terminal machine' });
  const session = chat.getByLabel('Session ID (optional)');
  await session.fill('id && echo injected');
  await expect(start).toBeDisabled();
  expect(site.server.callsOf('openTerminal')).toHaveLength(0);
  const id = '11111111-2222-3333-4444-555555555555';
  await session.fill(id);
  await start.click();
  await expect.poll(() => written(site.server, 'tt-term-1').map((c) => c.body.data).join('')).toBe('codex resume ' + id + '\r');
  expect(site.server.callsOf('openTerminal')[0]!.body).toMatchObject({ place: { place: { case: 'runnerId', value: machine.id } } });
  await expect(chat.locator('.xterm-rows')).toBeVisible();
  await chat.getByRole('button', { name: 'Minimize Super chat' }).click();
  await expect(chat).toBeHidden();
  site.server.print(site.server.shells.get('tt-term-1')!, 'still working');
  await page.getByRole('button', { name: 'Restore Super chat' }).click();
  await expect(chat.locator('.xterm-rows')).toContainText('still working');
  expect(site.server.callsOf('attachTerminal')).toHaveLength(1);
  expect(site.server.callsOf('openTerminal')).toHaveLength(1);
  await chat.getByRole('button', { name: 'Close Studio chat' }).click();
  await launcher.click();
  await expect.poll(() => site.server.callsOf('attachTerminal').length).toBe(2);
  await expect(chat.locator('.xterm-rows')).toBeVisible();
  expect(written(site.server, 'tt-term-1')).toHaveLength(1);
  await chat.locator('.xterm-helper-textarea').evaluate((area) => {
    const clipboardData = new DataTransfer();
    clipboardData.items.add(new File([new Uint8Array([1, 2, 3])], 'ignored.png', { type: 'image/png' }));
    clipboardData.setData('text/plain', 'do not type the text alternative');
    area.dispatchEvent(new ClipboardEvent('paste', { clipboardData, bubbles: true, cancelable: true }));
  });
  await expect.poll(() => written(site.server, 'tt-term-1')[1]?.body.data).toBe('/tmp/lgtm-term-123/clipboard-' + 'a'.repeat(32) + '.png ');
  expect(site.server.callsOf('uploadTerminalImage')[0]?.body).toMatchObject({ terminalId: 'tt-term-1', size: 3 });
  expect(site.server.callsOf('closeTerminal')).toHaveLength(0);
  await chat.getByRole('button', { name: 'Close session' }).click();
  await chat.getByRole('button', { name: 'End process' }).click();
  await expect(start).toBeVisible();
  expect(site.server.callsOf('closeTerminal')).toHaveLength(1);
});

terminalTest('Super chat recovers from rejected input and a lost image path reply without replay', async ({ page, site }) => {
  turnOn(site.server);
  await page.goto(`${site.origin}/#${root}/conversation`);
  await page.getByRole('button', { name: 'Open Studio chat' }).click();
  const chat = page.getByRole('dialog', { name: 'Studio chat' });
  await chat.getByRole('button', { name: 'Super chat' }).click();
  await chat.getByRole('button', { name: 'Open on Terminal machine' }).click();
  const writes = () => written(site.server, 'tt-term-1').map((call) => call.body);
  const area = chat.locator('.xterm-helper-textarea');
  const warning = chat.getByText(/Check the last line before pressing Enter/);
  await expect.poll(() => writes().length).toBe(1);
  await area.focus();
  site.server.state.nextWrite = 'outOfOrder';
  await page.keyboard.insertText('a'.repeat(4100));
  await expect(warning).toBeVisible();
  await expect.poll(() => site.server.callsOf('resizeTerminal').at(-1)?.body.attachId).toBe('tt-attach-2');
  await area.focus();
  await page.keyboard.type('x');
  await expect(warning).toBeHidden();
  expect(writes()[2]).toMatchObject({ attachId: 'tt-attach-2', sequence: 1n, data: 'x' });

  site.server.state.nextWrite = 'lostReply';
  await area.evaluate((input) => {
    const clipboardData = new DataTransfer();
    clipboardData.items.add(new File([new Uint8Array([1, 2, 3])], 'ignored.png', { type: 'image/png' }));
    input.dispatchEvent(new ClipboardEvent('paste', { clipboardData, bubbles: true, cancelable: true }));
  });
  await expect(warning).toBeVisible();
  await expect.poll(() => site.server.callsOf('resizeTerminal').at(-1)?.body.attachId).toBe('tt-attach-3');
  await area.focus();
  await page.keyboard.type('y');
  await expect(warning).toBeHidden();
  expect(writes()[3]).toMatchObject({ sequence: 2n, data: expect.stringContaining('clipboard-') });
  expect(writes()[4]).toMatchObject({ attachId: 'tt-attach-3', sequence: 1n, data: 'y' });
  expect(writes()).toHaveLength(5);
  expect(site.server.callsOf('openTerminal')).toHaveLength(1);
  expect(site.server.callsOf('closeTerminal')).toHaveLength(0);
  expect(site.server.callsOf('takeOverTerminal')).toHaveLength(0);
});

terminalTest('Super chat keeps the replay gap notice outside the prompt and resumes at the next byte', async ({ page, site }) => {
  turnOn(site.server);
  await page.goto(`${site.origin}/#${root}/conversation`);
  const launcher = page.getByRole('button', { name: 'Open Studio chat' });
  await launcher.click();
  const chat = page.getByRole('dialog', { name: 'Studio chat' });
  await chat.getByRole('button', { name: 'Super chat' }).click();
  await chat.getByRole('button', { name: 'Open on Terminal machine' }).click();
  const rows = chat.locator('.xterm-rows');
  await expect(rows).toBeVisible();
  const shell = site.server.shells.get('tt-term-1')!;
  // The runner skipped a range while the program had the cursor in its input area.
  shell.output = new Uint8Array(shell.output.length + 500);
  site.server.print(shell, 'live prompt');
  await expect(rows).toContainText('live prompt');
  const notice = 'Earlier output is no longer kept.';
  await expect(chat.getByRole('img', { name: notice, exact: true })).toBeVisible();
  await expect(rows).not.toContainText(notice);
  await chat.getByRole('button', { name: 'Close Studio chat' }).click();
  await launcher.click();
  await expect.poll(() => site.server.callsOf('attachTerminal')[1]?.body.offset).toBe(BigInt(shell.output.length));
  await expect(rows).not.toContainText('live promptlive prompt');
});

terminalTest('Super chat respects the terminal switch', async ({ page, site }) => {
  await page.goto(`${site.origin}/#${root}/conversation`);
  await page.getByRole('button', { name: 'Open Studio chat' }).click();
  const chat = page.getByRole('dialog', { name: 'Studio chat' });
  await chat.getByRole('button', { name: 'Super chat' }).click();
  await expect(chat).toContainText('This server has terminals turned off.');
  await expect(chat.getByRole('button', { name: /Open on/ })).toHaveCount(0);
  expect(site.server.callsOf('openTerminal')).toHaveLength(0);
});

terminalTest('Super chat opens the native Claude picker without a session ID', async ({ page, site }) => {
  turnOn(site.server);
  site.server.state.viewTool = true;
  await page.goto(`${site.origin}/#${root}/conversation`);
  await page.getByRole('button', { name: 'Open Studio chat' }).click();
  const chat = page.getByRole('dialog', { name: 'Studio chat' });
  await chat.getByRole('button', { name: 'Super chat' }).click();
  await chat.locator('select').filter({ has: page.locator('option[value="claude"]') }).selectOption('claude');
  await chat.getByRole('button', { name: 'Open on Terminal machine' }).click();
  await expect.poll(() => written(site.server, 'tt-term-1').map((c) => c.body.data).join('')).toBe('claude --resume --mcp-config "$STUDIO_VIEW_CLAUDE"\r');
});

terminalTest('a resized Super chat fits its terminal and remembers its size across reloads', async ({ page, site }) => {
  turnOn(site.server);
  await page.setViewportSize({ width: 1380, height: 940 });
  await page.goto(`${site.origin}/#${root}/conversation`);
  const chat = page.getByRole('dialog', { name: 'Studio chat' });
  const open = async () => {
    await page.getByRole('button', { name: 'Open Studio chat' }).click();
    await chat.getByRole('button', { name: 'Super chat' }).click();
  };
  await open();
  await chat.getByRole('button', { name: 'Open on Terminal machine' }).click();
  await expect(chat.locator('.xterm-rows')).toBeVisible();
  const resized = () => site.server.callsOf('resizeTerminal').at(-1)?.body;
  await expect.poll(() => resized()?.cols).toBeTruthy();
  const start = resized()!;
  const corner = chat.getByRole('button', { name: 'Resize Super chat', exact: true });
  const box = (await corner.boundingBox())!;
  await page.mouse.move(box.x + 11, box.y + 11);
  await page.mouse.down();
  await page.mouse.move(box.x + 171, box.y + 111, { steps: 5 });
  await page.mouse.up();
  await expect(chat).toHaveCSS('width', '760px');
  await expect(chat).toHaveCSS('height', '680px');
  await expect.poll(() => Number(resized()?.cols)).toBeLessThan(Number(start.cols));
  await expect.poll(() => Number(resized()?.rows)).toBeLessThan(Number(start.rows));
  await corner.press('ArrowLeft');
  await expect(chat).toHaveCSS('width', '776px');
  await expect.poll(() => page.evaluate(() => JSON.parse(localStorage.getItem('lgtm-mock:superChatSize') ?? 'null'))).toEqual({ width: 776, height: 680 });
  await page.reload();
  await open();
  await expect(chat).toHaveCSS('width', '776px');
  await expect(chat).toHaveCSS('height', '680px');
  await page.setViewportSize({ width: 640, height: 560 });
  await expect.poll(async () => (await chat.boundingBox())!.x).toBeGreaterThanOrEqual(0);
  await page.setViewportSize({ width: 1380, height: 940 });
  await corner.dblclick();
  await expect(chat).toHaveCSS('width', '920px');
  await expect(chat).toHaveCSS('height', '780px');
});

terminalTest('Super chat moves independently from the launcher and stays reachable', async ({ page, site }, info) => {
  turnOn(site.server);
  await page.goto(`${site.origin}/#${root}/conversation`);
  const launcher = page.getByRole('button', { name: 'Open Studio chat' });
  const restore = page.getByRole('button', { name: 'Restore Super chat' });
  const chat = page.getByRole('dialog', { name: 'Studio chat' });
  const drag = async (handle: Locator, dx: number, dy: number) => {
    const box = (await handle.boundingBox())!;
    const x = box.x + box.width / 2, y = box.y + box.height / 2;
    await page.mouse.move(x, y);
    await page.mouse.down();
    await page.mouse.move(x + dx, y + dy, { steps: 5 });
    await page.mouse.up();
  };
  const start = (await launcher.boundingBox())!;
  await drag(launcher, -120, -80);
  await expect(chat).toBeHidden();
  const moved = { ...start, x: start.x - 120, y: start.y - 80 };
  expect(await launcher.boundingBox()).toEqual(moved);
  await page.reload();
  await expect.poll(() => launcher.boundingBox()).toEqual(moved);
  await launcher.click();
  await chat.getByRole('button', { name: 'Super chat' }).click();
  const title = chat.locator('.studio-bar h2');
  const initial = (await chat.boundingBox())!;
  const phone = info.project.name === 'phone';
  await drag(title, -110, -60);
  const position = phone ? initial : { ...initial, x: initial.x - 110, y: initial.y - 60 };
  expect(await chat.boundingBox()).toEqual(position);
  await chat.getByRole('button', { name: 'Minimize Super chat' }).click();
  const pill = (await restore.boundingBox())!;
  expect(pill.y).toBe(moved.y);
  await drag(restore, 35, 50);
  await expect(chat).toBeHidden();
  expect(await restore.boundingBox()).toEqual({ ...pill, x: pill.x + 35, y: pill.y + 50 });
  await restore.click();
  expect(await chat.boundingBox()).toEqual(position);
  if (phone) return;
  await page.reload();
  await launcher.click();
  await chat.getByRole('button', { name: 'Super chat' }).click();
  expect(await chat.boundingBox()).toEqual(position);
  const bar = chat.locator('.studio-bar');
  await bar.press('ArrowLeft');
  expect((await chat.boundingBox())!.x).toBe(position.x - 16);
  await page.setViewportSize({ width: 600, height: 490 });
  await expect(chat).toBeInViewport({ ratio: 1 });
  await page.setViewportSize({ width: 1440, height: 900 });
  await bar.press('Home');
  await expect.poll(() => chat.boundingBox()).toEqual(initial);
});

for (const platform of ['MacIntel', 'Linux x86_64']) {
  terminalTest('Super chat copies just the selected lines while the program tracks the mouse on ' + platform, async ({ page, site }, info) => {
    terminalTest.skip(info.project.name === 'phone', 'Uses a hardware mouse and keyboard.');
    turnOn(site.server);
    await page.context().grantPermissions(['clipboard-read', 'clipboard-write']);
    await page.addInitScript((name) => Object.defineProperty(navigator, 'platform', { value: name }), platform);
    await page.goto(site.origin + '/#' + root + '/conversation');
    await page.getByRole('button', { name: 'Open Studio chat' }).click();
    const chat = page.getByRole('dialog', { name: 'Studio chat' });
    await chat.getByRole('button', { name: 'Super chat' }).click();
    await chat.getByRole('button', { name: 'Open on Terminal machine' }).click();
    const writes = () => written(site.server, 'tt-term-1').map(c => c.body.data).join('');
    await expect.poll(writes).toContain('codex resume --all\r');
    const initial = writes();
    const copy = chat.getByRole('button', { name: 'Copy selection' });
    await expect(copy).toBeDisabled();
    const shell = site.server.shells.get('tt-term-1')!;
    site.server.print(shell, '\x1b[?1049h\x1b[?1002h\x1b[?1006h\x1b[2J\x1b[Hskip printf one\r\n  printf two skip');
    const screen = chat.locator('.xterm-screen');
    await expect(screen).toContainText('printf two');
    const box = (await screen.boundingBox())!;
    const row = (await screen.locator('.xterm-rows > div').first().boundingBox())!;
    const cols = Number(site.server.callsOf('resizeTerminal').at(-1)?.body.cols ?? 80);
    const x = (col: number) => box.x + (col + 0.1) * box.width / cols;
    const y = (line: number) => box.y + (line + 0.5) * row.height;
    await page.mouse.move(x(5), y(0));
    await page.mouse.down();
    await page.mouse.move(x(12), y(1), { steps: 8 });
    await page.mouse.up();
    await expect(copy).toBeEnabled();
    const snippet = 'printf one\n  printf two';
    for (const shortcut of [platform === 'MacIntel' ? 'Meta+c' : 'Control+c', 'Control+Shift+c', 'button']) {
      await page.evaluate(() => navigator.clipboard.writeText('old'));
      if (shortcut === 'button') await copy.click();
      else await page.keyboard.press(shortcut);
      await expect.poll(() => page.evaluate(() => navigator.clipboard.readText())).toBe(snippet);
    }
    expect(writes()).toBe(initial);
    await page.mouse.click(x(4), y(1));
    await expect.poll(writes).toContain('\x1b[<0;5;2M\x1b[<0;5;2m');
    site.server.print(shell, '\x1b[?1002l');
    await expect(chat.locator('.xterm')).not.toHaveClass(/enable-mouse-events/);
    // A plain connection over the local network may lack navigator.clipboard.
    await page.evaluate(() => Object.defineProperty(navigator, 'clipboard', { configurable: true, value: undefined }));
    site.server.print(shell, '\x1b[2J\x1b[Hnormal prompt');
    await expect(screen).toContainText('normal prompt');
    await page.mouse.move(x(0), y(0));
    await page.mouse.down();
    await page.mouse.move(x(6), y(0), { steps: 3 });
    await page.mouse.up();
    await expect(copy).toBeEnabled();
    await copy.click();
    await page.evaluate(() => Reflect.deleteProperty(navigator, 'clipboard'));
    await expect.poll(() => page.evaluate(() => navigator.clipboard.readText())).toBe('normal');
    await page.mouse.click(x(1), y(0));
    await expect(copy).toBeDisabled();
    await page.keyboard.press('Control+c');
    await expect.poll(writes).toContain('\x03');
  });
}

terminalTest('Super chat shares only the current Studio route and can stop sharing without restarting', async ({ page, site }) => {
  turnOn(site.server);
  site.server.state.viewTool = true;
  await page.goto(site.origin + '/#' + root + '/conversation');
  await page.getByRole('button', { name: 'Open Studio chat' }).click();
  const chat = page.getByRole('dialog', { name: 'Studio chat' });
  await chat.getByRole('button', { name: 'Super chat' }).click();
  await chat.getByRole('button', { name: 'Open on Terminal machine' }).click();
  const writes = () => written(site.server, 'tt-term-1').map(c => c.body.data).join('');
  const command = 'codex -c "$STUDIO_VIEW_CODEX" resume --all\r';
  await expect.poll(writes).toBe(command);
  const latest = () => site.server.callsOf('reportTerminalView').at(-1)?.body.view;
  await expect.poll(latest).toMatchObject({ page: 'conversation', projectId: project.id, repositoryId: repository.id });
  await page.evaluate(target => { location.hash = target; }, root + '/design/data?filter=private-marker');
  await expect.poll(latest).toMatchObject({ page: 'design', subpage: 'data' });
  expect(JSON.stringify(site.server.callsOf('reportTerminalView').map(c => c.body))).not.toContain('private-marker');
  const toggle = chat.getByRole('button', { name: 'Share current Studio page' });
  await toggle.click();
  await expect.poll(latest).toBeUndefined();
  await toggle.click();
  await expect.poll(latest).toMatchObject({ page: 'design', subpage: 'data' });
  expect(writes()).toBe(command);
});
