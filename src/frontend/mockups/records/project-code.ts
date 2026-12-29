import { actionWorkflowTexts } from './project-actions';
import type { StudioServer } from '../host/runtime';
import { Code, ConnectError } from '@connectrpc/connect';
import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import { CheckoutKind, DiffSide, FileEntryKind, FileKind, FileMark, FileService, GitService } from '@lgtm/api/checkouts';
import { ProjectService, ProjectMergeState } from '@lgtm/api/projects';
import { RunnerService, RunnerState } from '@lgtm/api/runners';
import { SettingsService } from '@lgtm/api/settings';
import { TerminalService, TerminalState } from '@lgtm/api/terminals';
import { ActionService } from '@lgtm/api/actions';
// Keep area modules independent of project.ts so eager discovery has no circular dependency.
const untilAborted = (signal: AbortSignal) => new Promise<void>(resolve => {
  if (signal.aborted) resolve(); else signal.addEventListener('abort', () => resolve(), { once: true });
});
const bytes = (s: string) => new TextEncoder().encode(s);
const at = () => timestampFromMs(Date.now() - 60000);
const ref = (value: string, main = false) => ({ place: main ? { case: 'folderId' as const, value } : { case: 'agentId' as const, value } });
const checkouts = [
  { ref: ref('console-lead'), kind: CheckoutKind.PROJECT, label: 'feature/console', branch: 'feature/console', agentId: 'console-lead', projectId: 'console', parentRef: 'master' },
  { ref: ref('threads-b1'), kind: CheckoutKind.WORKER, label: 'feature/thread-view', branch: 'feature/thread-view', agentId: 'threads-b1', projectId: 'console', parentRef: 'feature/console' },
  { ref: ref('lgtm-studio', true), kind: CheckoutKind.MAIN, label: 'master', branch: 'master', readOnly: true },
].map(c => ({ ...c, runnerId: 'studio', runnerName: 'Workstation', online: true }));
// Master, branch HEAD and working files are separate snapshots. Committed changes
// touch different paths from the five pending edits, including the untracked file.
const masterFiles = new Map<string, string>([
  ...Object.entries(actionWorkflowTexts),
  ['README.md', '# Agent console\n\nA place to work.\n'],
  ['src/app.ts', 'export const greeting = "Hello";\n'],
  ['src/theme.ts', 'export const inset = 12;\nexport const rowHeight = 32;\n'],
  ['docs/guide.md', '# Guide\nChoose a project to begin.\n'],
  ['src/state.ts', 'export const initialState = { selectedProject: null };\n'],
  ['src/routes.ts', 'export const projectTabs = ["Files", "Git", "Status"];\n'],
  ['docs/decisions.md', '# Decisions\nKeep the project navigation visible.\n'],
  ['assets/README.md', '# Assets\nLocal illustrations belong here.\n'],
  ['package.json', '{"name":"sample-console","private":true}\n'],
]);
const aheadCommits = [
  { subject: 'Describe the navigation and local assets', authorName: 'Maya Okafor', minutes: 10, edits: [
    { path: 'src/routes.ts', before: masterFiles.get('src/routes.ts')!, after: 'export const projectTabs = ["Files", "Git", "Status", "Messages"];\n' },
    { path: 'docs/decisions.md', before: masterFiles.get('docs/decisions.md')!, after: '# Decisions\nKeep the project navigation visible.\nUse the same tabs for every project.\n' },
    { path: 'assets/README.md', before: masterFiles.get('assets/README.md')!, after: '# Assets\nKeep illustrations beside the interface.\n' },
  ] },
  { subject: 'Remember the selected project', authorName: 'Builder 1', minutes: 40, edits: [
    { path: 'src/state.ts', before: masterFiles.get('src/state.ts')!, after: 'export const initialState = { selectedProject: "console" };\n' },
    { path: 'package.json', before: masterFiles.get('package.json')!, after: '{"name":"sample-console","private":true,"version":"0.1.0"}\n' },
  ] },
];
const headFiles = new Map(masterFiles);
for (const commit of [...aheadCommits].reverse()) for (const edit of commit.edits) headFiles.set(edit.path, edit.after);
const edits = [
  { path: 'README.md', index: 'M', worktree: ' ', before: headFiles.get('README.md')!, after: '# Agent console\n\nA clear place to follow the work.\n' },
  { path: 'src/app.ts', index: ' ', worktree: 'M', before: headFiles.get('src/app.ts')!, after: 'export const greeting = "Welcome";\n' },
  { path: 'src/theme.ts', index: 'M', worktree: ' ', before: headFiles.get('src/theme.ts')!, after: 'export const inset = 16;\nexport const rowHeight = 32;\n' },
  { path: 'docs/guide.md', index: ' ', worktree: 'M', before: headFiles.get('docs/guide.md')!, after: '# Guide\nChoose a project to begin.\nOpen its Files tab to explore the workspace.\n' },
  { path: 'src/thread.ts', index: '?', worktree: '?', before: '', after: 'export function threadTitle(subject: string) {\n  return subject.trim() || "New thread";\n}\n' },
];
const lines = (text: string) => text ? text.replace(/\n$/, '').split('\n') : [];
function diff(before: string, after: string) {
  const old = lines(before), next = lines(after);
  let start = 0, end = 0;
  while (start < old.length && start < next.length && old[start] === next[start]) start++;
  while (end < old.length - start && end < next.length - start && old[old.length - end - 1] === next[next.length - end - 1]) end++;
  const deleted = old.length - start - end, added = next.length - start - end;
  const body = [...old.slice(0, start).map(line => ' ' + line), ...old.slice(start, old.length - end).map(line => '-' + line), ...next.slice(start, next.length - end).map(line => '+' + line), ...old.slice(old.length - end).map(line => ' ' + line)];
  return { added, deleted, patch: `@@ -${old.length ? 1 : 0},${old.length} +${next.length ? 1 : 0},${next.length} @@\n${body.join('\n')}\n` };
}
const files = new Map(headFiles);
for (const edit of edits) files.set(edit.path, edit.after);
const changes = edits.map(({ path, index, worktree, before, after }) => {
  const { added, deleted } = diff(before, after);
  return { path, index, worktree, added, deleted };
});
const history = () => [
  ...aheadCommits,
  { subject: 'Keep the application entry and shared state', authorName: 'Build lead', minutes: 90, edits: ['src/app.ts', 'src/theme.ts', 'src/state.ts', 'src/routes.ts'].map(path => ({ path, before: '', after: masterFiles.get(path)! })) },
  { subject: 'Document the navigation decisions', authorName: 'Maya Okafor', minutes: 180, edits: [{ path: 'docs/decisions.md', before: '', after: masterFiles.get('docs/decisions.md')! }] },
  { subject: 'Start the console workspace', authorName: 'Project lead', minutes: 240, edits: ['README.md', 'docs/guide.md', 'assets/README.md', 'package.json', ...Object.keys(actionWorkflowTexts)].map(path => ({ path, before: '', after: masterFiles.get(path)! })) },
].map((entry, i) => ({
  ...entry, hash: String.fromCharCode(97 + i).repeat(40), parents: i < 4 ? [String.fromCharCode(98 + i).repeat(40)] : [],
  authorTime: timestampFromMs(Date.now() - entry.minutes * 60000), refs: i === 0 ? ['feature/console'] : i === 2 ? ['master'] : [],
}));
const branchEdits = aheadCommits.flatMap(commit => commit.edits);
const mergeTotals = branchEdits.reduce((total, edit) => {
  const { added, deleted } = diff(edit.before, edit.after);
  return { added: total.added + added, deleted: total.deleted + deleted };
}, { added: 0, deleted: 0 });
const isMain = (checkout: { place?: { case?: string } } | undefined) => checkout?.place?.case === 'folderId';
const checkoutFiles = (checkout: Parameters<typeof isMain>[0]) => isMain(checkout) ? masterFiles : files;
const checkoutHistory = (checkout: Parameters<typeof isMain>[0]) => isMain(checkout) ? history().slice(2) : history();
const branchAhead = 2;
export function add(server: StudioServer) {
  server.answer(FileService.method.listCheckouts, ({ repositoryId }) => ({ checkouts: repositoryId ? checkouts.filter(c => c.kind === CheckoutKind.MAIN) : checkouts }));
  server.answer(FileService.method.listFolder, ({ checkout, path }) => {
    const tree = new Map<string, string | null>([['.github', null], ['.github/workflows', null], ['src', null], ['docs', null], ['assets', null], ...checkoutFiles(checkout)]);
    return { entries: [...tree].filter(([p]) => p.startsWith(path ? path + '/' : '') && !p.slice(path ? path.length + 1 : 0).includes('/')).map(([p, text]) => {
      const edit = !isMain(checkout) && edits.find(edit => edit.path === p);
      return { name: p.split('/').pop(), kind: text === null ? FileEntryKind.FOLDER : FileEntryKind.FILE, size: BigInt(text?.length ?? 0), mark: edit ? edit.index === '?' ? FileMark.UNTRACKED : FileMark.MODIFIED : FileMark.CLEAN, tracked: !edit || edit.index !== '?' };
    }) };
  });
  server.answer(FileService.method.readFile, ({ checkout, path }) => {
    const text = checkoutFiles(checkout).get(path);
    if (text === undefined) throw new ConnectError('The file does not exist.', Code.NotFound);
    return { details: { size: BigInt(bytes(text).length), kind: FileKind.TEXT, mediaType: 'text/plain', sha256: bytes('sample-fingerprint'), modifiedAt: at() }, data: bytes(text) };
  });
  server.answer(FileService.method.searchFiles, ({ checkout, query }) => ({ paths: [...checkoutFiles(checkout).keys()].filter(path => path.toLowerCase().includes(query.toLowerCase())) }));
  server.answer(FileService.method.listArchive, () => ({ files: [{ path: 'notes/sketch.md', changedAt: at(), size: 128n }] }));
  server.answer(GitService.method.getGitStatus, ({ checkout }) => ({ status: { branch: checkout?.place.case === 'folderId' ? 'master' : 'feature/console', head: checkoutHistory(checkout)[0].hash, ahead: isMain(checkout) ? 0 : branchAhead, behind: 0, changes: isMain(checkout) ? [] : changes } }));
  server.answer(GitService.method.getGitDiff, ({ checkout, path, side, commit }) => {
    const edit = side === DiffSide.COMMIT
      ? checkoutHistory(checkout).find(entry => entry.hash === commit)?.edits.find(edit => edit.path === path)
      : !isMain(checkout) && edits.find(edit => edit.path === path);
    if (!edit) throw new ConnectError('The changed file does not exist.', Code.NotFound);
    return { patch: diff(edit.before, edit.after).patch };
  });
  server.answer(GitService.method.listCommits, ({ checkout }) => ({ commits: checkoutHistory(checkout) }));
  server.answer(GitService.method.getCommit, ({ checkout, commit }) => {
    const entry = checkoutHistory(checkout).find(entry => entry.hash === commit);
    if (!entry) throw new ConnectError('The commit does not exist.', Code.NotFound);
    return { commit: entry, body: entry.subject + '\n\nA small step toward a readable workspace.', files: entry.edits.map(edit => {
      const { added, deleted } = diff(edit.before, edit.after);
      return { path: edit.path, index: edit.before ? 'M' : 'A', worktree: ' ', added, deleted };
    }) };
  });
  server.answer(GitService.method.checkIntegration, () => ({ blockers: [] }));
  server.answer(GitService.method.getConflict, () => ({ fingerprint: bytes('conflict'), parts: [{ part: { case: 'block', value: { ours: ['A clear place to follow the work.'], base: ['A place to work.'], theirs: ['Follow every project here.'] } } }] }));
  server.answer(ActionService.method.getMergeEvidence, () => ({ head: 'a'.repeat(40), branch: 'feature/console', target: 'master', files: new Set(branchEdits.map(edit => edit.path)).size, added: BigInt(mergeTotals.added), deleted: BigInt(mergeTotals.deleted) }));
  for (const method of [TerminalService.method.resizeTerminal, TerminalService.method.reportTerminalView]) server.answer(method, () => ({}));
  server.use(router => {
    router.rpc(TerminalService.method.attachTerminal, async function* ({ terminalId, offset }, { signal }) {
      if (server.list<any>(RunnerService.method.watchRunners).find(m => m.id === 'studio')?.state === RunnerState.OFFLINE) throw new ConnectError('The machine is not connected.', Code.Unavailable);
      yield { change: { case: 'attached', value: { attachId: 'sample-attachment', holdsInput: true, oldestOffset: 0n } } };
      const terminal = server.list<any>(TerminalService.method.watchTerminals).find(terminal => terminal.id === terminalId);
      const main = terminal?.place?.place.case === 'repositoryId';
      const data = bytes(`Sample shell\r\n$ git status\r\nOn branch ${main ? 'master' : 'feature/console'}\r\n${main ? 0 : changes.length} files changed\r\n$ `);
      yield { change: { case: 'output', value: { offset, data: data.slice(Number(offset)) } } };
      await untilAborted(signal);
    });
    return [TerminalService.method.attachTerminal];
  });
}
export function codeState(server: StudioServer, screen: string, state: string) {
  if (state === 'offline') {
    server.change(RunnerService.method.watchRunners, 'studio', { state: RunnerState.OFFLINE, lastSeen: timestampFromMs(Date.now() - 12 * 60000) });
    server.answer(GitService.method.getGitStatus, () => { throw new ConnectError('The machine is not connected.', Code.Unavailable); });
  }
  if (screen === 'files' && state === 'offline') server.answer(FileService.method.readFile, () => { throw new ConnectError('The machine is not connected.', Code.Unavailable); });
  if (screen === 'git') {
    if (state === 'clean') server.answer(GitService.method.getGitStatus, () => ({ status: { branch: 'feature/console', head: 'a'.repeat(40), ahead: branchAhead, behind: 0, changes: [] } }));
    if (state === 'no-worktrees') server.answer(FileService.method.listCheckouts, () => ({ checkouts: [] }));
    if (state === 'no-commits') server.answer(GitService.method.listCommits, () => ({ commits: [] }));
    if (state === 'error') server.answer(FileService.method.listCheckouts, () => { throw new ConnectError('The checkout could not be read.', Code.Internal); });
    if (state === 'conflict') server.answer(GitService.method.getGitStatus, () => ({ status: { branch: 'feature/console', head: 'a'.repeat(40), ahead: branchAhead, behind: 1, changes: [{ path: 'README.md', index: 'U', worktree: 'U' }], merge: { fromRef: 'master', conflicted: ['README.md'] } } }));
    if (state === 'merge-review-dialog') server.change(ProjectService.method.watchProjects, 'console', { merge: { target: 'master', state: ProjectMergeState.WAITING_FOR_OWNER } });
  }
  // Files and Git read unary calls, not watches. Keep their actual read open until abort.
  if (state === 'reading') server.answer(FileService.method.listCheckouts, async (_, { signal }) => { await untilAborted(signal); return {}; });
  if (screen === 'terminal') {
    const settings = server.list<any>(SettingsService.method.watchServiceSettings)[0];
    server.set(SettingsService.method.watchServiceSettings, [{ ...settings, settings: { ...settings.settings, terminalsEnabled: true } }]);
    server.set(TerminalService.method.watchTerminals, ['projectId', 'repositoryId'].map((key, i) => ({ id: 'sample-shell-' + i, name: 'Shell', place: { place: { case: key, value: key === 'projectId' ? 'console' : 'lgtm' } }, runnerId: 'studio', folderLabel: key === 'repositoryId' ? 'master' : 'feature/console', state: state === 'ended' ? TerminalState.ENDED : TerminalState.OPEN, openedAt: at(), ...(state === 'ended' && { exitCode: 0 }) })));
  }
}
