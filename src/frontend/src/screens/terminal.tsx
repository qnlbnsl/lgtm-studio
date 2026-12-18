// The Terminal tab: shell sessions in a project's worktrees. The shell is a small
// pretend one, with a file tree, a few commands that print believable output, a command
// that streams, and a modal editor that takes over the whole grid.
import { useState, useEffect, useLayoutEffect, useRef } from 'preact/hooks';
import { superChatSelection } from './super-chat-selection';
import { copyText } from '../secure-context';
import { clampTerminalSize, maxTerminalSize, minTerminalSize, terminalFontStack } from '../font-preferences';
import { Icon, cx, update, notify, href, ago, store, useNow, persist, remember, uid, clamp, useMedia } from '../lib';
import { teamsOf, teamName, agentsOfTeam, machineOf, repoOf, mainOf, byId, MAIN } from '../data';
import * as act from '../actions';
import { Menu, Avatar, Dialog, registerDialog } from '../ui';
import { TerminalLaunch } from '../terminal-launch';
import type { Id, Ms, Project, Route, State, Team } from '../types';
import type { SeededSlices } from '../data';
import { t } from '../texts';
import { measureXterm, newXterm } from '../live/terminal';
import type { Terminal as XTerminal } from '@xterm/xterm';
import * as srv from '../server/terminals';
import { captureSession } from '../server/sync';
import { filesOffered, ordered, placeView, refKey } from '../server/checkouts';
import { serviceSettings, settingsOffered } from '../server/settings';
import { useAgentSessions } from './agent-session';

/** One piece of a line: its text, and the classes that colour it. */
type Seg = [text: string, classes?: string];
type TermLine = Seg[];
/** A streamed line: the wait before it, in milliseconds, and the line. */
type Step = [delay: number, line: string | TermLine];
interface VimState {
  path: string; name: string; lines: string[]; row: number; col: number; top: number; mode: 'normal' | 'insert' | 'command';
  cmd: string; pending: string; dirty: boolean; msg: string | null; err?: boolean;
}
interface Watching { agent: Id; cmd: string; done: boolean; startedAt: Ms; finishedAt?: Ms }
/** A pretend shell session. */
export interface TermSession {
  id: Id; name: string | null; machine: Id; host: string; root: string; cwd: string; branch: string; main: string; fs: Record<string, string>;
  lines: TermLine[]; input: string; pos: number; history: string[]; hIdx: number | null; stash?: string;
  running: { label: string; timer: ReturnType<typeof setTimeout> | null } | null; exit: number;
  status: 'open' | 'dropped' | 'offline' | 'reconnecting' | string; watching: Watching | null; vim: VimState | null; openedAt: Ms; droppedAt?: Ms;
}
export interface ProjectTerminals { sessions: TermSession[]; active: Id | null; pasted?: number }
/** The Terminal tab's slice of the store. */
export interface TerminalState { byProject: Record<Id, ProjectTerminals> }
interface Worktree { label?: string; root: string; branch: string; machine: Id; team?: Team; status?: string }
interface Key { key: string; ctrl?: boolean }

// ---- lines ---------------------------------------------------------------------
// A line is a list of [text, classes] pieces. `out` also accepts a plain string.
const MAX_LINES = 1500;
function out(sess: TermSession, ...lines: (string | TermLine)[]): void {
  for (const l of lines) sess.lines.push(typeof l === 'string' ? [[l]] : l);
  if (sess.lines.length > MAX_LINES) sess.lines.splice(0, sess.lines.length - MAX_LINES);
}
const base = (p: string): string => p.split('/').pop()!;

// ---- the pretend file tree --------------------------------------------------------
function files(root: string, project: Project, branch: string): Record<string, string> {
  const f: Record<string, string> = {};
  const put = (path: string, text: string) => { f[root + '/' + path] = text; };
  put('README.md', `# ${base(root)}\n\nWorktree for ${project.name}, on branch ${branch}.\n\nRun \`pnpm test\` for the unit tests.\nRun \`pnpm check\` for the full run that a merge needs.\n`);
  put('package.json', `{\n  "name": "lgtm",\n  "private": true,\n  "type": "module",\n  "scripts": {\n    "test": "vitest run",\n    "typecheck": "tsc --noEmit",\n    "check": "pnpm typecheck && vitest run --project full"\n  },\n  "engines": { "node": ">=26" }\n}\n`);
  put('pnpm-workspace.yaml', 'packages:\n  - packages/*\n');
  put('tsconfig.json', '{\n  "compilerOptions": {\n    "strict": true,\n    "module": "nodenext",\n    "target": "es2024",\n    "noEmit": true\n  },\n  "include": ["packages/*/src", "packages/*/test"]\n}\n');
  put('.nvmrc', '26\n');
  put('docs/features.md', '# Feature list\n\n- Fold the sidebar into a 48 pixel rail.\n- Open an agent thread from the board.\n- Count open requests the same way everywhere.\n');
  put('packages/web/package.json', '{\n  "name": "@lgtm/web",\n  "private": true,\n  "scripts": { "test": "vitest run" }\n}\n');
  put('packages/web/src/shell/Sidebar.tsx', `import { Rail } from './Rail';\nimport { openCount } from './attention';\n\nexport function Sidebar({ folded, projects }: SidebarProps) {\n  if (folded) return <Rail count={openCount(projects)} />;\n  return (\n    <aside className="sidebar" aria-label="Navigation">\n      <ProjectTree projects={projects} />\n    </aside>\n  );\n}\n`);
  put('packages/web/src/shell/Rail.tsx', `export function Rail({ count }: { count: number }) {\n  return (\n    <nav className="rail" aria-label="Navigation">\n      <RailLink to="/home" icon="house" pip={count > 0} />\n    </nav>\n  );\n}\n`);
  put('packages/web/src/shell/attention.ts', `import type { Project, Request } from '@lgtm/client';\n\n// A request held by a lead does not count for the owner.\nexport function openCount(projects: Project[]): number {\n  return projects.flatMap((p) => p.requests).filter(needsOwner).length;\n}\n\nconst needsOwner = (r: Request) => r.status === 'open' && r.heldBy === null;\n`);
  put('packages/web/src/shell/attention.test.ts', `import { expect, test } from 'vitest';\nimport { openCount } from './attention';\n\ntest('a request held by a lead is not counted', () => {\n  expect(openCount([projectWith({ heldBy: 'lead' })])).toBe(0);\n});\n`);
  put('packages/client/package.json', '{\n  "name": "@lgtm/client",\n  "private": true\n}\n');
  put('packages/client/src/socket.ts', `export function reconnect(socket: Socket, wait = 250): Promise<void> {\n  return closed(socket).then(() => open(socket, wait));\n}\n`);
  put('packages/client/test/reconnect.test.ts', `import { expect, test } from 'vitest';\nimport { reconnect } from '../src/socket';\n\ntest('reconnect waits for the socket to close', async () => {\n  const socket = fakeSocket();\n  await reconnect(socket);\n  expect(socket.opened).toBe(2);\n});\n`);
  return f;
}
function norm(path: string): string {
  const parts: string[] = [];
  for (const p of path.split('/')) {
    if (!p || p === '.') continue;
    if (p === '..') { if (parts.length > 1) parts.pop(); } else parts.push(p);
  }
  return parts.join('/') || '~';
}
function resolve(sess: TermSession, arg: string | undefined): string | null {
  if (!arg) return sess.cwd;
  if (arg === '~' || arg.startsWith('~/')) return norm(arg);
  if (arg.startsWith('/')) return null;
  return norm(sess.cwd + '/' + arg);
}
const isFile = (sess: TermSession, p: string | null): p is string => p != null && Object.hasOwn(sess.fs, p);
const isDir = (sess: TermSession, p: string | null): p is string => p != null && (p === '~' || Object.keys(sess.fs).some((k) => k.startsWith(p + '/')));
function list(sess: TermSession, dir: string) {
  const seen = new Map<string, { name: string; dir: boolean; size: number }>();
  for (const k of Object.keys(sess.fs)) {
    if (!k.startsWith(dir + '/')) continue;
    const rest = k.slice(dir.length + 1); const name = rest.split('/')[0]!;
    if (!seen.has(name)) seen.set(name, { name, dir: rest.includes('/'), size: rest.includes('/') ? 4096 : sess.fs[k]!.length });
  }
  return [...seen.values()].sort((a, b) => a.name.localeCompare(b.name));
}
const inRepo = (sess: TermSession): boolean => !!sess.branch && (sess.cwd === sess.root || sess.cwd.startsWith(sess.root + '/'));
const shortDir = (sess: TermSession): string => (sess.cwd === '~' ? '~' : base(sess.cwd));
function promptLine(sess: TermSession): TermLine {
  return [[sess.host, 'tc-g tc-b'], [' '], [shortDir(sess), 'tc-bl tc-b'], ...(inRepo(sess) ? [[' ‹' + sess.branch + '›', 'tc-m'] as Seg] : []), [' % ', sess.exit ? 'tc-r tc-b' : 'tc-m']];
}

// ---- commands that stream ----------------------------------------------------------
function stream(sess: TermSession, label: string, steps: Step[], exit = 0, after?: () => void): void {
  let i = 0;
  const next = () => {
    if (!sess.running) return;
    if (i >= steps.length) { sess.running = null; sess.exit = exit; after?.(); notify(); return; }
    const [delay, line] = steps[i++]!;
    sess.running.timer = act.sampleLater(() => { out(sess, line); notify(); next(); }, delay);
  };
  sess.running = { label, timer: null };
  next();
}
function stopRunning(sess: TermSession): void {
  if (!sess.running) return;
  clearTimeout(sess.running.timer ?? undefined); sess.running = null;
}
const TEST_FILES: [file: string, tests: number, ms: number][] = [
  ['packages/web/src/shell/attention.test.ts', 14, 38], ['packages/web/src/shell/Sidebar.test.tsx', 22, 141], ['packages/web/src/shell/Rail.test.tsx', 9, 77],
  ['packages/web/src/thread/Thread.test.tsx', 41, 312], ['packages/web/src/thread/draft.test.ts', 12, 19], ['packages/web/src/board/columns.test.ts', 27, 44],
  ['packages/web/src/board/SprintCard.test.tsx', 18, 126], ['packages/web/src/requests/answer.test.ts', 33, 58], ['packages/client/test/reconnect.test.ts', 9, 903],
  ['packages/client/test/socket.test.ts', 46, 221], ['packages/client/test/routes.test.ts', 64, 87], ['packages/engine/test/board/kinds.test.ts', 117, 164],
];
const stamp = () => new Date().toTimeString().slice(0, 8);
function testSteps(sess: TermSession, { pace = 260, fail = false, total = 412 } = {}): Step[] {
  const steps: Step[] = [
    [120, ''], [40, [[`> lgtm-studio@0.9.0 ${fail ? 'check' : 'test'} ${sess.root}`, 'tc-m']]], [40, [[`> ${fail ? 'pnpm typecheck && vitest run --project full' : 'vitest run'}`, 'tc-m']]], [pace * 2, ''],
    [60, [[' RUN ', 'tc-inv tc-bl'], [' ' + sess.root, 'tc-m']]], [pace, ''],
  ];
  for (const [file, n, ms] of TEST_FILES) {
    const bad = fail && file.includes('reconnect');
    steps.push([pace + Math.round(ms / 3), bad
      ? [[' ❯ ', 'tc-r'], [file], [` (${n} tests | `, 'tc-m'], ['1 failed', 'tc-r'], [')', 'tc-m'], [` ${ms}ms`, 'tc-y']]
      : [[' ✓ ', 'tc-g'], [file], [` (${n} tests)`, 'tc-m'], [` ${ms}ms`, ms > 300 ? 'tc-y' : 'tc-m']]]);
  }
  if (fail) {
    steps.push([pace * 3, [[' ✓ ', 'tc-g'], ['… 1,187 more files', 'tc-m']]], [200, ''],
      [40, [[' FAIL ', 'tc-inv tc-r'], [' packages/client/test/reconnect.test.ts > reconnect waits for the socket to close', 'tc-r']]],
      [40, [[t('terminal.test_steps.assertionerror_expected_1_to_be_2'), 'tc-r tc-b']]], [40, [['  - Expected  ', 'tc-g'], ['2', 'tc-g']]], [40, [['  + Received  ', 'tc-r'], ['1', 'tc-r']]],
      [40, [[' ❯ packages/client/test/reconnect.test.ts:7:25', 'tc-bl']]], [200, ''],
      [40, [[(" " + t('terminal.test_steps.test_files') + "  "), 'tc-m'], ['1 failed', 'tc-r tc-b'], [' | ', 'tc-m'], ['1,198 passed', 'tc-g tc-b'], [' (1,199)', 'tc-m']]],
      [40, [[("      " + t('terminal.test_steps.tests') + "  "), 'tc-m'], ['1 failed', 'tc-r tc-b'], [' | ', 'tc-m'], ['7,803 passed', 'tc-g tc-b'], [' (7,804)', 'tc-m']]],
      [40, [[("   " + t('terminal.test_steps.start_at') + "  "), 'tc-m'], [stamp()]]], [40, [[("   " + t('terminal.test_steps.duration') + "  "), 'tc-m'], ['6 min 12 s']]], [40, ''],
      [40, [[' ELIFECYCLE ', 'tc-inv tc-r'], [(" " + t('terminal.test_steps.command_failed_with_exit_code_1')), 'tc-r']]]);
  } else {
    steps.push([pace * 2, ''],
      [40, [[(" " + t('terminal.test_steps.test_files') + "  "), 'tc-m'], [`${TEST_FILES.length} passed`, 'tc-g tc-b'], [` (${TEST_FILES.length})`, 'tc-m']]],
      [40, [[("      " + t('terminal.test_steps.tests') + "  "), 'tc-m'], [`${total} passed`, 'tc-g tc-b'], [` (${total})`, 'tc-m']]],
      [40, [[("   " + t('terminal.test_steps.start_at') + "  "), 'tc-m'], [stamp()]]], [40, [[("   " + t('terminal.test_steps.duration') + "  "), 'tc-m'], ['6.21s']]], [40, '']);
  }
  return steps;
}

// ---- the shell ---------------------------------------------------------------------
const HELP = [
  ['ls [-l] [folder]', t('terminal.help.list_a_folder')], ['cd <folder>', t('terminal.help.change_folder')], ['pwd', t('terminal.help.print_the_current_folder')], ['cat <file>', t('terminal.help.print_a_file')],
  ['vim <file>', t('terminal.help.edit_a_file')], ['git status', t('terminal.help.show_changed_files')], ['git log --oneline', t('terminal.help.show_recent_commits')], ['git branch', t('terminal.help.show_branches')],
  ['pnpm test', t('terminal.help.run_the_unit_tests')], ['pnpm check', t('terminal.help.run_the_full_suite')], ['pnpm typecheck', t('terminal.help.check_the_types')], ['history', t('terminal.help.show_earlier_commands')],
  ['clear', t('terminal.help.clear_the_screen')], ['exit', t('terminal.help.close_this_session')],
];
const LOG = [
  ['4be2d65', t('terminal.log.ls_a01_15_count_open_requests')], ['a91c0f3', t('terminal.log.ls_a01_14_fold_the_sidebar')],
  ['7d02e1b', t('terminal.log.ls_a01_24_wait_for_the')], ['55e1bbd', t('terminal.log.merge_ls_a01_1_navigation_foundation')],
  ['5e12347', 'test(web): budget the serial navigation journey'], ['79cd51d', t('terminal.log.recover_committed_first_projects_after_reload')],
  ['2c4f8aa', t('terminal.log.ls_a01_1_breadcrumbs_follow_the')], ['0b7de92', t('terminal.log.ls_a01_1_routes_for_projects')],
];
function gitCmd(sess: TermSession, args: string[]): number {
  if (!inRepo(sess)) { out(sess, 'fatal: not a git repository (or any of the parent directories): .git'); return 128; }
  const sub = args[0];
  if (sub === 'status') {
    out(sess, t('terminal.git_cmd.on_branch', { branch: sess.branch }), t('terminal.git_cmd.your_branch_is_ahead_of_origin', { branch: sess.branch }), '  (use "git push" to publish your local commits)', '',
      'Changes not staged for commit:', '  (use "git add <file>..." to update what will be committed)',
      [['\tmodified:   packages/web/src/shell/Sidebar.tsx', 'tc-r']], [['\tmodified:   packages/web/src/shell/attention.ts', 'tc-r']], '',
      'Untracked files:', '  (use "git add <file>..." to include in what will be committed)', [['\tpackages/web/src/shell/Rail.tsx', 'tc-r']], '',
      'no changes added to commit (use "git add" and/or "git commit -a")');
    return 0;
  }
  if (sub === 'log') {
    LOG.forEach(([hash, text], i) => out(sess, args.includes('--oneline')
      ? [[hash, 'tc-y'], ...(i === 0 ? [[' (', 'tc-y'], ['HEAD -> ', 'tc-bl tc-b'], [sess.branch, 'tc-g tc-b'], [')', 'tc-y']] as Seg[] : []), [' ' + text]]
      : [[`commit ${hash}  `, 'tc-y'], [text]]));
    return 0;
  }
  if (sub === 'branch') { out(sess, [['* ', 'tc-g'], [sess.branch, 'tc-g']], '  ' + sess.main); return 0; }
  if (sub === 'diff') {
    out(sess, [[' packages/web/src/shell/Sidebar.tsx   | 14 '], ['+++++++++', 'tc-g'], ['-----', 'tc-r']], [[' packages/web/src/shell/attention.ts  |  6 '], ['++++', 'tc-g'], ['--', 'tc-r']], ' 2 files changed, 13 insertions(+), 7 deletions(-)');
    return 0;
  }
  if (!sub) { out(sess, 'usage: git <command> [<args>]', '', 'Try: git status, git log --oneline, git branch, git diff --stat'); return 1; }
  out(sess, t('terminal.git_cmd.git_sub_is_not_available_in', { sub }));
  return 1;
}
function exec(sess: TermSession, raw: string, { onExit }: { onExit?: () => void } = {}): void {
  out(sess, [...promptLine(sess), [raw]]);
  const line = raw.trim();
  if (!line) return;
  if (sess.history[sess.history.length - 1] !== line) sess.history.push(line);
  sess.hIdx = null;
  const [cmd, ...args] = line.split(/\s+/);
  const flags = args.filter((a) => a.startsWith('-')); const rest = args.filter((a) => !a.startsWith('-'));
  let exit = 0;
  if (cmd === 'clear') { sess.lines = []; }
  else if (cmd === 'pwd') out(sess, sess.cwd);
  else if (cmd === 'whoami') out(sess, 'lgtm');
  else if (cmd === 'date') out(sess, new Date().toString());
  else if (cmd === 'echo') out(sess, args.join(' ').replace(/^["']|["']$/g, ''));
  else if (cmd === 'history') sess.history.forEach((h, i) => out(sess, [[String(i + 1).padStart(5) + '  ', 'tc-m'], [h]]));
  else if (cmd === 'help') { out(sess, t('terminal.exec.commands_in_this_session'), ''); for (const [c, what] of HELP) out(sess, [['  ' + c.padEnd(20), 'tc-bl'], [what, 'tc-m']]); out(sess, '', [['Keys: Up and Down for history, Tab to complete, Ctrl+C to stop, Ctrl+L to clear.', 'tc-m']]); }
  else if (cmd === 'cd') {
    const to = resolve(sess, rest[0] || sess.root);
    if (isDir(sess, to)) sess.cwd = to;
    else { out(sess, isFile(sess, to) ? `cd: not a directory: ${rest[0]}` : `cd: no such file or directory: ${rest[0]}`); exit = 1; }
  }
  else if (cmd === 'ls' || cmd === 'll') {
    const to = resolve(sess, rest[0]); const long = cmd === 'll' || flags.some((f) => f.includes('l')); const all = flags.some((f) => f.includes('a'));
    if (isFile(sess, to)) out(sess, rest[0]);
    else if (!isDir(sess, to)) { out(sess, `ls: ${rest[0]}: No such file or directory`); exit = 1; }
    else {
      const items = list(sess, to).filter((x) => all || !x.name.startsWith('.'));
      if (long) {
        out(sess, [[`total ${items.length * 8}`, 'tc-m']]);
        for (const x of items) out(sess, [[(x.dir ? 'drwxr-xr-x' : '-rw-r--r--') + '  1 lgtm lgtm ', 'tc-m'], [String(x.size).padStart(5) + ' Nov 10 20:37 ', 'tc-m'], [x.name + (x.dir ? '/' : ''), x.dir ? 'tc-bl tc-b' : '']]);
      } else if (items.length) {
        out(sess, items.flatMap((x, i) => [[x.name + (x.dir ? '/' : ''), x.dir ? 'tc-bl tc-b' : ''], ...(i < items.length - 1 ? [['   '] as Seg] : [])]));
      }
    }
  }
  else if (cmd === 'cat') {
    if (!rest.length) { out(sess, 'usage: cat <file>'); exit = 1; }
    for (const a of rest) {
      const p = resolve(sess, a);
      if (isFile(sess, p)) out(sess, ...sess.fs[p]!.replace(/\n$/, '').split('\n'));
      else { out(sess, isDir(sess, p) ? `cat: ${a}: Is a directory` : `cat: ${a}: No such file or directory`); exit = 1; }
    }
  }
  else if (cmd === 'vim' || cmd === 'vi' || cmd === 'nvim') {
    const p = resolve(sess, rest[0] || 'untitled.txt');
    if (isDir(sess, p)) { out(sess, `vim: "${rest[0]}" is a directory`); exit = 1; }
    else {
      const fresh = !isFile(sess, p);
      sess.vim = { path: p!, name: rest[0] || 'untitled.txt', lines: fresh ? [''] : sess.fs[p]!.replace(/\n$/, '').split('\n'), row: 0, col: 0, top: 0, mode: 'normal', cmd: '', pending: '', dirty: false, msg: null };
      sess.vim.msg = fresh ? `"${sess.vim.name}" [New]` : `"${sess.vim.name}" ${sess.vim.lines.length}L, ${sess.fs[p]!.length}B`;
    }
  }
  else if (cmd === 'git') exit = gitCmd(sess, args);
  else if (cmd === 'pnpm' || cmd === 'npm') {
    const script = args[0] === 'run' ? args[1] : args[0];
    if (!inRepo(sess)) { out(sess, [[' ERR_PNPM_NO_IMPORTER_MANIFEST_FOUND ', 'tc-inv tc-r'], [(" " + t('terminal.exec.no_package_json_was_found_in', { cwd: sess.cwd })), 'tc-r']]); exit = 1; }
    else if (script === 'test') { stream(sess, 'pnpm test', testSteps(sess), 0); return; }
    else if (script === 'check') { stream(sess, 'pnpm check', testSteps(sess, { pace: 200, fail: true }), 1); return; }
    else if (script === 'typecheck') { stream(sess, 'pnpm typecheck', [[120, ''], [40, [[`> lgtm-studio@0.9.0 typecheck ${sess.root}`, 'tc-m']]], [40, [['> tsc --noEmit', 'tc-m']]], [1700, '']], 0); return; }
    else if (script === 'install' || script === 'i') { stream(sess, 'pnpm install', [[300, t('terminal.exec.lockfile_is_up_to_date_resolution')], [500, t('terminal.exec.already_up_to_date')], [200, [[t('terminal.exec.done_in_1_1s'), 'tc-m']]]], 0); return; }
    else { out(sess, [[' ERR_PNPM_NO_SCRIPT ', 'tc-inv tc-r'], [(" " + t('terminal.exec.missing_script', { script: script || '' })), 'tc-r']], '', 'Scripts in this package: test, typecheck, check'); exit = 1; }
  }
  else if (cmd === 'exit') { onExit?.(); return; }
  else { out(sess, `zsh: command not found: ${cmd}`); exit = 127; }
  sess.exit = exit;
}
function complete(sess: TermSession): void {
  const before = sess.input.slice(0, sess.pos); const word = before.split(' ').pop()!;
  if (!before.includes(' ')) {
    const hits = ['cat', 'cd', 'clear', 'exit', 'git', 'help', 'history', 'ls', 'pnpm', 'pwd', 'vim'].filter((c) => c.startsWith(word));
    if (hits.length === 1) insert(sess, hits[0]!.slice(word.length) + ' ');
    return;
  }
  const cut = word.lastIndexOf('/'); const dirPart = cut >= 0 ? word.slice(0, cut + 1) : ''; const stem = word.slice(cut + 1);
  const dir = resolve(sess, dirPart || '.'); if (!isDir(sess, dir)) return;
  const hits = list(sess, dir).filter((x) => x.name.startsWith(stem));
  if (hits.length === 1) insert(sess, hits[0]!.name.slice(stem.length) + (hits[0]!.dir ? '/' : ' '));
  else if (hits.length > 1) {
    let common = hits[0]!.name; for (const h of hits) while (!h.name.startsWith(common)) common = common.slice(0, -1);
    if (common.length > stem.length) insert(sess, common.slice(stem.length));
    else { out(sess, [...promptLine(sess), [sess.input]], hits.flatMap((x): Seg[] => [[x.name + (x.dir ? '/' : ''), x.dir ? 'tc-bl tc-b' : ''], ['   ']])); }
  }
}
function insert(sess: TermSession, text: string): void { sess.input = sess.input.slice(0, sess.pos) + text + sess.input.slice(sess.pos); sess.pos += text.length; }

// ---- the editor that takes over the grid ----------------------------------------------
function vimKey(sess: TermSession, k: Key): boolean {
  const v = sess.vim!; const key = k.key; const line = () => v.lines[v.row]!;
  const fix = () => { v.row = clamp(v.row, 0, v.lines.length - 1); v.col = clamp(v.col, 0, Math.max(0, line().length - (v.mode === 'insert' ? 0 : 1))); };
  if (v.mode === 'command') {
    if (key === 'Escape') { v.mode = 'normal'; v.cmd = ''; }
    else if (key === 'Backspace') { if (v.cmd) v.cmd = v.cmd.slice(0, -1); else v.mode = 'normal'; }
    else if (key === 'Enter') {
      const c = v.cmd.trim(); v.cmd = ''; v.mode = 'normal';
      const write = () => { sess.fs[v.path] = v.lines.join('\n') + '\n'; v.dirty = false; v.msg = `"${v.name}" ${v.lines.length}L, ${sess.fs[v.path].length}B written`; };
      const quit = () => { sess.vim = null; sess.exit = 0; };
      if (c === 'w') write();
      else if (c === 'wq' || c === 'x') { write(); quit(); }
      else if (c === 'q!') quit();
      else if (c === 'q') { if (v.dirty) { v.msg = t('terminal.vim_key.e37_no_write_since_last_change'); v.err = true; return true; } quit(); }
      else if (/^\d+$/.test(c)) { v.row = clamp(Number(c) - 1, 0, v.lines.length - 1); v.col = 0; }
      else if (c) { v.msg = t('terminal.vim_key.e492_not_an_editor_command_c', { c }); v.err = true; return true; }
    }
    else if (key.length === 1 && !k.ctrl) v.cmd += key;
    else return false;
    v.err = false; return true;
  }
  if (v.mode === 'insert') {
    if (key === 'Escape') { v.mode = 'normal'; v.col = Math.max(0, v.col - 1); v.msg = null; }
    else if (key === 'Enter') { const l = line(); v.lines.splice(v.row, 1, l.slice(0, v.col), l.slice(v.col)); v.row++; v.col = 0; v.dirty = true; }
    else if (key === 'Backspace') {
      if (v.col > 0) { const l = line(); v.lines[v.row] = l.slice(0, v.col - 1) + l.slice(v.col); v.col--; v.dirty = true; }
      else if (v.row > 0) { const prev = v.lines[v.row - 1]!; v.col = prev.length; v.lines.splice(v.row - 1, 2, prev + line()); v.row--; v.dirty = true; }
    }
    else if (key === 'Tab') { v.lines[v.row] = line().slice(0, v.col) + '  ' + line().slice(v.col); v.col += 2; v.dirty = true; }
    else if (key === 'ArrowLeft') v.col--; else if (key === 'ArrowRight') v.col++;
    else if (key === 'ArrowUp') v.row--; else if (key === 'ArrowDown') v.row++;
    else if (key.length === 1 && !k.ctrl) { v.lines[v.row] = line().slice(0, v.col) + key + line().slice(v.col); v.col++; v.dirty = true; }
    else return false;
    fix(); return true;
  }
  // normal mode
  const pend = v.pending; v.pending = ''; v.err = false;
  if (key === ':') { v.mode = 'command'; v.cmd = ''; v.msg = null; return true; }
  if (key === 'i') { v.mode = 'insert'; v.msg = null; }
  else if (key === 'a') { v.mode = 'insert'; v.col = Math.min(line().length, v.col + 1); v.msg = null; return true; }
  else if (key === 'A') { v.mode = 'insert'; v.col = line().length; v.msg = null; return true; }
  else if (key === 'o') { v.lines.splice(v.row + 1, 0, ''); v.row++; v.col = 0; v.mode = 'insert'; v.dirty = true; v.msg = null; }
  else if (key === 'O') { v.lines.splice(v.row, 0, ''); v.col = 0; v.mode = 'insert'; v.dirty = true; v.msg = null; }
  else if (key === 'h' || key === 'ArrowLeft' || key === 'Backspace') v.col--;
  else if (key === 'l' || key === 'ArrowRight' || key === ' ') v.col++;
  else if (key === 'j' || key === 'ArrowDown' || key === 'Enter') v.row++;
  else if (key === 'k' || key === 'ArrowUp') v.row--;
  else if (key === '0' || key === 'Home') v.col = 0;
  else if (key === '$' || key === 'End') v.col = line().length;
  else if (key === 'G') v.row = v.lines.length - 1;
  else if (key === 'g') { if (pend === 'g') v.row = 0; else v.pending = 'g'; }
  else if (key === 'w') { const m = line().slice(v.col + 1).search(/(?<=\W)\w/); if (m >= 0) v.col += m + 1; else if (v.row < v.lines.length - 1) { v.row++; v.col = 0; } }
  else if (key === 'x') { if (line().length) { v.lines[v.row] = line().slice(0, v.col) + line().slice(v.col + 1); v.dirty = true; } }
  else if (key === 'd') { if (pend === 'd') { v.lines.splice(v.row, 1); if (!v.lines.length) v.lines.push(''); v.dirty = true; } else v.pending = 'd'; }
  else if (key === 'Escape') { /* stays in normal mode */ }
  else return key.length === 1 && !k.ctrl;
  fix(); return true;
}

// One key, from the keyboard or from the phone key row. Returns true when it was used.
function press(sess: TermSession, k: Key, ctx: { close: (x: TermSession) => void }): boolean {
  if (sess.status !== 'open' || sess.watching) return false;
  const key = k.key;
  if (sess.vim) return vimKey(sess, k);
  if (k.ctrl) {
    const c = key.toLowerCase();
    if (c === 'c') { if (sess.running) { stopRunning(sess); out(sess, [['^C', 'tc-m']]); sess.exit = 130; } else { out(sess, [...promptLine(sess), [sess.input + '^C']]); sess.input = ''; sess.pos = 0; } return true; }
    if (c === 'l') { sess.lines = []; return true; }
    if (sess.running) return false;
    if (c === 'u') { sess.input = sess.input.slice(sess.pos); sess.pos = 0; return true; }
    if (c === 'a') { sess.pos = 0; return true; }
    if (c === 'b') { sess.pos = Math.max(0, sess.pos - 1); return true; }
    if (c === 'e') { sess.pos = sess.input.length; return true; }
    if (c === 'w') { const cut = sess.input.slice(0, sess.pos).replace(/\S+\s*$/, ''); sess.input = cut + sess.input.slice(sess.pos); sess.pos = cut.length; return true; }
    if (c === 'd' && !sess.input) { ctx.close(sess); return true; }
    return false;
  }
  if (sess.running) return key.length === 1 || key === 'Enter';
  if (key === 'Enter') { const raw = sess.input; sess.input = ''; sess.pos = 0; exec(sess, raw, { onExit: () => ctx.close(sess) }); }
  else if (key === 'Backspace') { if (sess.pos > 0) { sess.input = sess.input.slice(0, sess.pos - 1) + sess.input.slice(sess.pos); sess.pos--; } }
  else if (key === 'Delete') sess.input = sess.input.slice(0, sess.pos) + sess.input.slice(sess.pos + 1);
  else if (key === 'ArrowLeft') sess.pos = Math.max(0, sess.pos - 1);
  else if (key === 'ArrowRight') sess.pos = Math.min(sess.input.length, sess.pos + 1);
  else if (key === 'Home') sess.pos = 0;
  else if (key === 'End') sess.pos = sess.input.length;
  else if (key === 'ArrowUp') {
    if (!sess.history.length) return true;
    if (sess.hIdx == null) { sess.stash = sess.input; sess.hIdx = sess.history.length; }
    sess.hIdx = Math.max(0, sess.hIdx - 1); sess.input = sess.history[sess.hIdx]!; sess.pos = sess.input.length;
  }
  else if (key === 'ArrowDown') {
    if (sess.hIdx == null) return true;
    sess.hIdx++;
    if (sess.hIdx >= sess.history.length) { sess.hIdx = null; sess.input = sess.stash || ''; } else sess.input = sess.history[sess.hIdx]!;
    sess.pos = sess.input.length;
  }
  else if (key === 'Tab') complete(sess);
  else if (key === 'Escape') { /* nothing to cancel at the prompt */ }
  else if (key.length === 1) insert(sess, key);
  else return false;
  return true;
}

// ---- sessions --------------------------------------------------------------------
const slugOf = (t: string): string => t.toLowerCase().replace(/[^a-z0-9]+/g, '-').replace(/^-|-$/g, '');
function makeSession(s: State, project: Project, { machine, root, branch, status = 'open' }: Worktree): TermSession {
  const m = machineOf(s, machine); const repo = repoOf(s, project);
  return {
    id: uid('term'), name: null, machine, host: m.name.toLowerCase(), root, cwd: root, branch, main: repo?.main || 'main',
    // A machine's workspace is no repository. It holds the folder of each repository that is on the machine.
    fs: repo ? files(root, project, branch) : Object.fromEntries(s.repos.filter((r) => r.folders[machine]).map((r) => [`${r.folders[machine]}/README.md`, `# ${r.name}\n`])),
    lines: [], input: '', pos: 0, history: [], hIdx: null, running: null, exit: 0, status, watching: null, vim: null, openedAt: Date.now(),
  };
}
const sessionLabel = (s: State, x: TermSession): string => x.name || t('terminal.session_label.machine_and_root', { machine: String(machineOf(s, x.machine)?.name), root: base(x.root) });
function worktrees(s: State, project: Project): Worktree[] {
  const list: Worktree[] = [{ label: project.name, root: project.folder, branch: project.branch, machine: project.machine }];
  for (const t of teamsOf(s, project.id)) list.push({ label: teamName(t), root: `${project.folder}-${slugOf(t.area || t.stage)}`, branch: t.branch, machine: project.machine, team: t });
  return list;
}
function ensure(s: State, project: Project): ProjectTerminals {
  const all = s.terminal.byProject;
  if (all[project.id]) return all[project.id];
  const wts = worktrees(s, project);
  const first = makeSession(s, project, wts[0]!);
  exec(first, repoOf(s, project) ? 'git status' : 'ls');
  const sessions = [first];
  // A worktree where a builder is working opens as a session that watches the builder's command.
  const busy = wts.find((w) => w.team && agentsOfTeam(s, w.team.id).some((a) => a.role === 'builder' && a.state === 'working'));
  if (busy) {
    const builder = agentsOfTeam(s, busy.team!.id).find((a) => a.role === 'builder' && a.state === 'working')!;
    const w = makeSession(s, project, busy);
    w.watching = { agent: builder.id, cmd: 'pnpm test', done: false, startedAt: Date.now() };
    out(w, [...promptLine(w), ['pnpm test']]);
    stream(w, 'pnpm test', testSteps(w, { pace: 1500 }), 0, () => { w.watching!.done = true; w.watching!.finishedAt = Date.now(); });
    sessions.push(w);
  }
  const other = s.machines.find((m) => m.status === 'online' && m.id !== project.machine);
  const second = wts.filter((w) => w.team && w !== busy)[0];
  if (other && second) {
    const d = makeSession(s, project, { ...second, machine: other.id, root: `${other.workspace}/${repoOf(s, project).name}/.worktrees/${base(second.root)}`, status: 'dropped' });
    exec(d, 'git log --oneline'); d.droppedAt = Date.now() - 4 * 60_000;
    sessions.push(d);
  }
  const off = s.machines.find((m) => m.status !== 'online');
  if (off && wts.length > 1) {
    const o = makeSession(s, project, { machine: off.id, root: `${off.workspace}/${repoOf(s, project).name}`, branch: repoOf(s, project).main, status: 'offline' });
    exec(o, 'ls'); sessions.push(o);
  }
  all[project.id] = { sessions, active: first.id };
  return all[project.id];
}
// ---- where a terminal opens --------------------------------------------------------
// The owner decided on 2026-11-24 that a terminal opens where the agent of the open place works.
// A project's terminal opens in the project's worktree. A repository's terminal opens in its main
// checkout, on the machine that holds it. Outside both, the owner chooses the place. The server only
// passes the session on, so a machine that runs nothing but the server is never a place.
const MACHINE = 'machine:';
/** The place a terminal outside a project opens in: a repository's main checkout, or a machine's workspace. */
export function termPlace(s: State, id: string | null | undefined): Project | null {
  if (!id) return null;
  if (id.startsWith(MAIN)) { const r = byId(s.repos, id.slice(MAIN.length)); return r && Object.keys(r.folders).length ? mainOf(s, r) : null; }
  const m = id.startsWith(MACHINE) ? byId(s.machines, id.slice(MACHINE.length)) : undefined;
  return m ? { id, repo: '', name: m.name, prefix: '', goal: '', stage: 'Machine', phase: '', branch: '', folder: m.workspace, machine: m.id, lead: '', createdAt: 0 } : null;
}
function TerminalWhere({ s }: { s: State }) {
  const open = (id: string) => { update((st) => { st.ui.termPlace = id; }); act.setPref('termOpen', true); act.closeDialog(); };
  const repos = s.repos.filter((r) => Object.keys(r.folders).length);
  return <Dialog title={t('terminal.terminal_where.open_a_terminal_in')} onClose={act.closeDialog} foot={<button type="button" class="btn" onClick={act.closeDialog}>{t('terminal.terminal_where.cancel')}</button>}>
    <div class="tw" role="group" aria-label={t('terminal.terminal_where.repositories')}>
      <h3>{t('terminal.terminal_where.repositories')}</h3>
      {repos.length === 0 && <p class="muted" data-empty>{t('terminal.terminal_where.no_repositories')}</p>}
      {repos.map((r) => { const place = mainOf(s, r); const m = machineOf(s, place.machine); const off = m?.status !== 'online';
        return <button type="button" key={r.id} class="menu-item" disabled={off} onClick={() => open(place.id)}>
          <Icon name="folder-git-2" size={15} class="faint" />
          <span class="mono">{r.name}</span>
          <span class="muted truncate grow">{m?.name}{' · '}<span class="mono">{place.folder}</span></span>
          {off && <span class="faint">{t('terminal.terminal_where.offline')}</span>}
        </button>; })}
    </div>
    <div class="tw" role="group" aria-label={t('terminal.terminal_where.machines')}>
      <h3>{t('terminal.terminal_where.machines')}</h3>
      {s.machines.map((m) => <button type="button" key={m.id} class="menu-item" disabled={m.status !== 'online'} onClick={() => open(MACHINE + m.id)}>
        <Icon name="server" size={15} class="faint" />
        <span>{m.name}</span>
        <span class="muted mono truncate grow">{m.workspace}</span>
        {m.status !== 'online' && <span class="faint">{t('terminal.terminal_where.offline')}</span>}
      </button>)}
    </div>
  </Dialog>;
}
registerDialog('terminal-where', TerminalWhere);
/** The terminal panel under a view, with the button that closes it. */
export function TerminalPanel({ s, place, onClose }: { s: State; place: Project; onClose?: () => void }) {
  return <section class="wt-term" aria-label={t('terminal.terminal_panel.terminal')}>
    <button type="button" class="icon-btn wt-close" aria-label={t('terminal.terminal_panel.close_the_terminal')} title={t('terminal.terminal_panel.close_the_terminal')} onClick={() => { act.setPref('termOpen', false); onClose?.(); }}><Icon name="x" size={14} /></button>
    <TerminalTab key={place.id} s={s} project={place} />
  </section>;
}
export function seedTerminal(state: Omit<State, SeededSlices> & { terminal?: TerminalState }): void {
  state.terminal = { byProject: {} };
}

// ---- the tab ---------------------------------------------------------------------
function Line({ segs }: { segs: TermLine }) {
  return <div class="tl">{segs.length ? segs.map(([t, c]) => (c ? <span class={c}>{t}</span> : t)) : ' '}</div>;
}
function withCursor(text: string, pos: number, show: boolean) {
  if (!show) return text;
  return <>{text.slice(0, pos)}<span class="cur">{text[pos] || ' '}</span>{text.slice(pos + 1)}</>;
}
function VimScreen({ v, rows, focused }: { v: VimState; rows: number; focused: boolean }) {
  const body = Math.max(3, rows - 1);
  if (v.row < v.top) v.top = v.row; else if (v.row >= v.top + body) v.top = v.row - body + 1;
  const shown = v.lines.slice(v.top, v.top + body);
  const status = v.mode === 'command' ? <>:{v.cmd}<span class="cur"> </span></>
    : v.mode === 'insert' ? <span class="tc-b">-- INSERT --</span>
    : v.msg ? <span class={v.err ? 'tc-inv tc-r' : ''}>{v.msg}</span> : '';
  return <div class="term-alt" style={{ '--rows': body }}>
    {shown.map((l, i) => <div class="tl">{v.top + i === v.row && v.mode !== 'command' ? withCursor(l, v.col, true) : (l || ' ')}</div>)}
    {Array.from({ length: Math.max(0, body - shown.length) }, () => <div class="tl tc-bl">~</div>)}
    <div class="tl vim-status">
      <span class="grow">{status}</span>
      <span class="tc-m">{v.dirty ? '[+] ' : ''}{v.row + 1},{v.col + 1}</span>
      <span class="tc-m">
        {v.top === 0 ? (v.lines.length <= body ? 'All' : 'Top') : v.top + body >= v.lines.length ? 'Bot' : Math.round((v.top / Math.max(1, v.lines.length - body)) * 100) + '%'}
      </span>
    </div>
  </div>;
}
const KEYS: [label: string, key: string, name?: string][] = [
  [t('terminal.keyboard.esc'), 'Escape'], [t('terminal.keyboard.tab'), 'Tab'], [t('terminal.keyboard.ctrl'), 'ctrl'], [t('terminal.keyboard.left_arrow'), 'ArrowLeft', t('terminal.keyboard.left')], [t('terminal.keyboard.down_arrow'), 'ArrowDown', t('terminal.keyboard.down')], [t('terminal.keyboard.up_arrow'), 'ArrowUp', t('terminal.keyboard.up')], [t('terminal.keyboard.right_arrow'), 'ArrowRight', t('terminal.keyboard.right')],
  [t('terminal.keyboard.pipe_symbol'), '|', t('terminal.keyboard.pipe')], [t('terminal.keyboard.slash_symbol'), '/', t('terminal.keyboard.slash')], [t('terminal.keyboard.dash_symbol'), '-', t('terminal.keyboard.dash')], [t('terminal.keyboard.tilde_symbol'), '~', t('terminal.keyboard.tilde')], [t('terminal.keyboard.colon_symbol'), ':', t('terminal.keyboard.colon')],
];

// Put a command at the prompt of a session the owner can type in. Nothing runs until the owner presses Enter.
export function pasteCommand(s: State, project: Project, text: string): void {
  update(() => {
    const term = ensure(s, project); const free = (x: TermSession | undefined): x is TermSession => !!x && x.status === 'open' && !x.watching && !x.running && !x.vim;
    let sess = term.sessions.find((x) => x.id === term.active);
    if (!free(sess)) sess = term.sessions.find(free);
    if (!sess) { sess = makeSession(s, project, worktrees(s, project)[0]); term.sessions.push(sess); }
    term.active = sess.id; sess.input = text.trim().split('\n').map((l) => l.trim()).filter(Boolean).join(' && '); sess.pos = sess.input.length;
    term.pasted = (term.pasted || 0) + 1;
  });
}

function copyOutput(s: State, text: string): void {
  const scope = captureSession();
  const current = () => store.state === s && (!scope || scope.isCurrent());
  copyText(text).then(
    () => { if (current()) act.toast(t('terminal.terminal_tab.copied_the_session_output')); },
    () => { if (current()) act.toast(t('terminal.terminal_tab.copying_is_blocked_in_this_browser'), 'error'); },
  );
}

export function TerminalTab({ s, project }: { s: State; project: Project; route?: Route }) {
  const term = ensure(s, project);
  const sess: TermSession | undefined = term.sessions.find((x) => x.id === term.active) || term.sessions[0];
  const now = useNow(15_000);
  const phone = useMedia('(max-width: 860px)');
  const screen = useRef<HTMLDivElement>(null); const input = useRef<HTMLTextAreaElement>(null); const probe = useRef<HTMLSpanElement>(null); const stick = useRef(true);
  const [focused, setFocused] = useState(false);
  const [ctrl, setCtrl] = useState(false);
  const [dim, setDim] = useState({ cols: 80, rows: 24 });
  const fs = s.prefs.termFont;
  const fontFamily = terminalFontStack(s.prefs.terminalFontName);
  const setFont = (n: number) => act.setPref('termFont', clampTerminalSize(n));

  const select = (id: Id) => update(() => { term.active = id; });
  const remove = (x: TermSession) => update(() => {
    stopRunning(x);
    const i = term.sessions.indexOf(x); term.sessions.splice(i, 1);
    if (term.active === x.id) term.active = (term.sessions[i] || term.sessions[i - 1])?.id || null;
  });
  const close = (x: TermSession) => {
    const busy = x.status === 'open' && !x.watching && (x.running || x.vim?.dirty);
    if (!busy) return remove(x);
    act.confirm({
      title: t('terminal.terminal_tab.close_session_label', { session_label: sessionLabel(s, x) }), action: t('terminal.terminal_tab.close_session'),
      body: x.running ? t('terminal.terminal_tab.label_is_still_running_in_this', { label: x.running.label }) : t('terminal.terminal_tab.name_has_changes_that_are_not', { name: x.vim!.name }),
      lost: [x.running ? t('terminal.close_session.unfinished_label', { label: x.running.label }) : t('terminal.terminal_tab.your_edits_to_name', { name: x.vim!.name })], onConfirm: () => remove(x),
    });
  };
  const open = (w: Worktree) => update(() => { const n = makeSession(s, project, w); term.sessions.push(n); term.active = n.id; });
  const rename = (x: TermSession) => act.openDialog({
    type: 'rename', title: t('terminal.rename_session.rename_session'), value: sessionLabel(s, x), taken: term.sessions.filter((y) => y !== x).map((y) => sessionLabel(s, y)),
    note: t('terminal.rename_session.the_name_is_only_a_label_for_this'), onRename: (v: string) => update(() => { x.name = v; }),
  });
  const reconnect = (x: TermSession) => {
    update(() => { x.status = 'reconnecting'; });
    act.sampleLater(() => update(() => { x.status = 'open'; out(x, [[t('terminal.terminal_tab.reconnected_to_name_the_session_kept', { name: machineOf(s, x.machine).name }), 'tc-m']]); }), 1100);
  };
  const takeOver = (x: TermSession) => {
    const w = x.watching!;
    const a = s.agents.find((y) => y.id === w.agent);
    const go = () => update(() => { if (x.running) { stopRunning(x); out(x, [['^C', 'tc-m']]); x.exit = 130; } x.watching = null; focus(); });
    if (w.done) return go();
    act.confirm({
      title: t('terminal.terminal_tab.take_over_this_session'), action: t('terminal.terminal_tab.take_over'),
      body: a?.name ? t('terminal.terminal_tab.name_is_running_cmd_here_taking', { name: String(a?.name), cmd: w.cmd }) : t('terminal.terminal_tab.the_agent_is_running_cmd_here', { cmd: w.cmd }),
      lost: [t('terminal.take_session.unfinished_command', { command: w.cmd }), t('terminal.take_session.notice', { agent: a?.name || t('terminal.take_session.the_agent') })], onConfirm: go,
    });
  };
  const copyAll = (x: TermSession) => {
    const text = x.lines.map((l) => l.map(([t]) => t).join('')).join('\n');
    copyOutput(s, text);
  };

  const focus = () => { if (!String(getSelection())) input.current?.focus({ preventScroll: true }); };
  const send = (k: Key) => { if (!sess) return false; const used = press(sess, k, { close }); if (used) { stick.current = true; notify(); } return used; };
  const onKeyDown = (e: KeyboardEvent) => {
    if (e.metaKey || e.isComposing) return;
    const c = e.key.toLowerCase();
    // Control and B belongs to the terminal, as DESIGN.md says, so the page's shortcut to fold the sidebar does not see it.
    if (e.ctrlKey && c === 'b' && !e.shiftKey && !e.altKey) e.stopPropagation();
    else if (e.ctrlKey && (c === 'k' || c === 'v' || c === 'r' || e.shiftKey)) return;
    if (e.ctrlKey && c === 'c' && String(getSelection())) return;
    if (e.key === 'Tab' && e.shiftKey) return;
    const k = { key: e.key, ctrl: e.ctrlKey || ctrl };
    if (ctrl && e.key.length === 1) setCtrl(false);
    if (send(k) || (e.key.length === 1 && !e.ctrlKey) || e.key === 'Tab') e.preventDefault();
  };
  // Phone keyboards deliver text as input events, not key events.
  const onInput = (e: Event) => { const ta = e.target as HTMLTextAreaElement; const text = ta.value; ta.value = ''; for (const ch of text) send(ch === '\n' ? { key: 'Enter' } : { key: ch, ctrl }); if (ctrl) setCtrl(false); };
  const onPaste = (e: ClipboardEvent) => { e.preventDefault(); const text = (e.clipboardData?.getData('text') || '').replace(/\r/g, ''); for (const ch of text.split('\n')[0]) send({ key: ch }); };
  const tapKey = (k: string) => { if (k === 'ctrl') return setCtrl(!ctrl); send({ key: k, ctrl }); if (ctrl) setCtrl(false); focus(); };

  // Measure the grid: how many columns and rows fit at this size.
  useLayoutEffect(() => {
    const el = screen.current; if (!el) return;
    const measure = () => {
      const cw = (probe.current?.getBoundingClientRect().width || fs * 6) / 10; const lh = Math.round(fs * 1.45);
      const cs = getComputedStyle(el);
      const cols = Math.max(20, Math.floor((el.clientWidth - parseFloat(cs.paddingLeft) - parseFloat(cs.paddingRight)) / cw));
      const rows = Math.max(6, Math.floor((el.clientHeight - parseFloat(cs.paddingTop) - parseFloat(cs.paddingBottom)) / lh));
      setDim((d) => (d.cols === cols && d.rows === rows ? d : { cols, rows }));
    };
    measure();
    const ro = new ResizeObserver(measure); ro.observe(el);
    document.fonts?.ready.then(measure);
    return () => ro.disconnect();
  }, [fs, fontFamily, sess?.id, !!sess]);
  useLayoutEffect(() => { const el = screen.current; if (el && stick.current && !sess?.vim) el.scrollTop = el.scrollHeight; });
  useEffect(() => { stick.current = true; if (!phone) focus(); }, [sess?.id]);
  // A pasted command waits at the prompt with the keyboard on it.
  useEffect(() => { if (term.pasted) { stick.current = true; input.current?.focus({ preventScroll: true }); } }, [term.pasted]);

  const options = worktrees(s, project).flatMap((w): { value: string; label: string; folder: string; reason: string | null; worktree: Worktree }[] => {
    const repo = repoOf(s, project);
    return s.machines.filter(m => m.id === w.machine || (!w.team && repo?.folders?.[m.id])).map(m => ({
      value: w.root + ':' + m.id, label: w.label + ' · ' + m.name,
      folder: m.id === w.machine ? w.root : repo.folders[m.id],
      reason: m.status !== 'online' ? m.name + ' is offline' : null,
      worktree: m.id === w.machine ? w : { machine: m.id, root: repo.folders[m.id]!, branch: repo.main },
    }));
  });
  const newSession = (className = 'icon-btn', iconOnly = true) => <TerminalLaunch options={options} onOpen={(value) => { const place = options.find(option => option.value === value); if (place) open(place.worktree); }} className={className} iconOnly={iconOnly} />;

  if (!sess) {
    return <div class="term">
      <div class="term-none">
        <Icon name="square-terminal" size={22} class="faint" />
        <strong>{t('terminal.terminal_tab.no_open_sessions')}</strong>
        {newSession('btn primary', false)}
      </div>
    </div>;
  }

  const m = machineOf(s, sess.machine);
  const live = sess.status === 'open' && !sess.watching;
  const watcher = sess.watching && s.agents.find((a) => a.id === sess.watching!.agent);
  const dotOf = (x: TermSession) => (x.status === 'offline' ? 'failed' : x.status !== 'open' ? 'waiting' : x.running ? 'working pulse' : 'working');
  const stateWord = sess.status === 'offline' ? t('terminal.terminal_tab.machine_offline') : sess.status === 'dropped' ? t('terminal.terminal_tab.disconnected') : sess.status === 'reconnecting' ? t('terminal.terminal_tab.reconnecting')
    : sess.watching ? t('terminal.terminal_tab.watching') : sess.vim ? t('terminal.session.vim_mode', { mode: sess.vim.mode === 'insert' ? t('terminal.session.vim_insert') : t('terminal.session.vim_normal') }) : sess.running ? t('terminal.terminal_tab.running_label', { label: sess.running.label }) : t('terminal.terminal_tab.ready');

  return <div class="term" style={{ '--term-lh': Math.round(fs * 1.45) + 'px' }}>
    <div class="term-tabs">
      <div class="term-tablist" role="tablist" aria-label={t('terminal.terminal_tab.terminal_sessions')}>
        {term.sessions.map((x) => <div key={x.id} class={cx('term-tab', x.id === sess.id && 'on')}>
          <button type="button" role="tab" aria-selected={x.id === sess.id} class="term-tab-main" onClick={() => select(x.id)} onDblClick={() => rename(x)} title={x.root}>
            {x.watching ? <Icon name="eye" size={13} class="faint" /> : <i class={cx('dot', dotOf(x))} />}
            <span class="truncate">{sessionLabel(s, x)}</span>
          </button>
          <button type="button" class="icon-btn sm term-tab-x" aria-label={t('terminal.terminal_tab.close_session_label_2', { session_label: sessionLabel(s, x) })} onClick={() => close(x)}>
            <Icon name="x" size={12} />
          </button>
        </div>)}
      </div>
      {newSession()}
      <span class="grow" />
      <div class="term-tools">
        <div class="term-font not-phone" role="group" aria-label={t('terminal.terminal_tab.text_size')}>
          <button type="button" class="icon-btn" aria-label={t('terminal.terminal_tab.smaller_text')} data-tip={t('terminal.terminal_tab.smaller_text')} disabled={fs <= minTerminalSize} onClick={() => setFont(fs - 1)}>
            <Icon name="minus" size={14} />
          </button>
          <span class="num">{fs}</span>
          <button type="button" class="icon-btn" aria-label={t('terminal.terminal_tab.larger_text')} data-tip={t('terminal.terminal_tab.larger_text')} disabled={fs >= maxTerminalSize} onClick={() => setFont(fs + 1)}>
            <Icon name="plus" size={14} />
          </button>
        </div>
        <Menu class="icon-btn" label={t('terminal.terminal_tab.session_actions')} align="end" width={230} trigger={<Icon name="ellipsis" size={16} />} items={[
          { label: t('terminal.terminal_tab.rename_session'), icon: 'pencil', onSelect: () => rename(sess) },
          { label: t('terminal.terminal_tab.copy_all_output'), icon: 'copy', onSelect: () => copyAll(sess) },
          { label: t('terminal.terminal_tab.clear_scrollback'), icon: 'rotate-ccw', disabled: !!sess.vim, onSelect: () => update(() => { sess.lines = []; }) },
          ...(phone ? [{ sep: true }, { label: t('terminal.terminal_tab.larger_text'), icon: 'plus', disabled: fs >= maxTerminalSize, onSelect: () => setFont(fs + 1) }, { label: t('terminal.terminal_tab.smaller_text'), icon: 'minus', disabled: fs <= minTerminalSize, onSelect: () => setFont(fs - 1) }] : []),
          { sep: true },
          { label: t('terminal.terminal_tab.close_session'), icon: 'x', danger: true, onSelect: () => close(sess) },
        ]} />
      </div>
    </div>
    {sess.watching && <div class="term-bar watch">
      {watcher && <Avatar agent={watcher} s={s} size="sm" />}
      <span class="grow">
        {sess.watching.done
        ? <>
          {(ago(sess.watching.finishedAt!, now) === 'now') ? t('terminal.terminal_tab.name_finished_cmd_just_now_the', { name: <b>{watcher?.name}</b>, cmd: <span class="mono">{sess.watching.cmd}</span> }) : t('terminal.terminal_tab.name_finished_cmd_ago_the_session', { name: <b>{watcher?.name}</b>, cmd: <span class="mono">{sess.watching.cmd}</span>, ago: ago(sess.watching.finishedAt!, now) })}
        </>
        : <>{t('terminal.terminal_tab.name_is_running_cmd_you_are', { name: <b>{watcher?.name}</b>, cmd: <span class="mono">{sess.watching.cmd}</span> })}</>}
      </span>
      <button type="button" class="btn sm" onClick={() => takeOver(sess)}>{t('terminal.terminal_tab.take_over')}</button>
    </div>}
    {sess.status === 'dropped' && <div class="term-bar warn">
      <Icon name="wifi-off" size={14} />
      <span class="grow">
        {t('terminal.terminal_tab.the_connection_to_name_dropped_ago', { b: (children) => <b>{children}</b>, name: m.name, ago: ago(sess.droppedAt!, now) })}
      </span>
      <button type="button" class="btn sm" onClick={() => reconnect(sess)}>
        <Icon name="refresh-cw" size={13} />
        <span>{t('terminal.terminal_tab.reconnect')}</span>
      </button>
    </div>}
    {sess.status === 'reconnecting' && <div class="term-bar"><Icon name="loader-circle" size={14} class="term-spin" /><span class="grow">{t('terminal.terminal_tab.reconnecting_to_name', { name: m.name })}</span></div>}
    {sess.status === 'offline' && <div class="term-bar error">
      <Icon name="server" size={14} />
      <span class="grow">
        <b>{t('terminal.terminal_tab.name_is_offline', { name: m.name })}</b>
        {(" " + t('terminal.terminal_tab.it_was_last_seen_ago_this', { ago: ago(m.lastSeen, now) }))}
      </span>
      <a class="btn sm" href={href('/machines')}>{t('terminal.terminal_tab.open_machines')}</a>
    </div>}
    <div ref={screen} class={cx('term-screen', sess.vim && 'alt', focused && live && 'focused', !live && !sess.watching && 'stale')} onClick={focus} onScroll={(e) => { const el = e.currentTarget; stick.current = el.scrollHeight - el.scrollTop - el.clientHeight < 24; }}>
      <span ref={probe} class="term-probe" aria-hidden="true">{t('terminal.terminal_tab.mmmmmmmmmm')}</span>
      <textarea ref={input} class="term-input" aria-label={t('terminal.terminal_tab.terminal_input_for_session_label', { session_label: sessionLabel(s, sess) })} autocapitalize="off" autocomplete="off" autocorrect="off" spellcheck={false} readonly={!live} onKeyDown={onKeyDown} onInput={onInput} onPaste={onPaste} onFocus={() => setFocused(true)} onBlur={() => setFocused(false)} />
      {sess.vim ? <VimScreen v={sess.vim} rows={dim.rows} focused={focused} /> : <div class="term-lines" role="log" aria-live="off">
        {sess.lines.map((l, i) => <Line key={i} segs={l} />)}
        {sess.status === 'open' && (sess.running
          ? <div class="tl">
            {!sess.watching && <span class="cur"> </span>}
            {sess.watching && !sess.watching.done ? <span class="tc-m term-wait">▍</span> : ' '}
          </div>
          : <div class="tl">
            {promptLine(sess).map(([t, c]) => <span class={c}>{t}</span>)}
            {withCursor(sess.input, sess.pos, !sess.watching)}
          </div>)}
      </div>}
    </div>
    <div class="term-keys only-phone-keys" role="group" aria-label={t('terminal.terminal_tab.extra_keys')}>
      {KEYS.map(([label, key, name]) => <button type="button" key={label} aria-label={name || label} aria-pressed={key === 'ctrl' ? ctrl : undefined} disabled={!live} onPointerDown={(e) => e.preventDefault()} onClick={() => tapKey(key)}>
        {label}
      </button>)}
    </div>
    <div class="term-status">
      <span class={cx('term-state', sess.status !== 'open' && (sess.status === 'offline' ? 'error-text' : 'warn-text'))}>
        <i class={cx('dot', dotOf(sess))} />
        {stateWord}
      </span>
      <span class="term-cwd mono grow" title={sess.cwd}>{sess.cwd}</span>
      <span class="mono not-phone"><Icon name="git-branch" size={12} /> {sess.branch}</span>
      <span class="not-phone">{project.shell || t('terminal.terminal_tab.zsh')}</span>
      <span class="mono num">{dim.cols}×{dim.rows}</span>
    </div>
  </div>;
}

// ---- the terminals of the Go server (stage 2, part 9, sprint C) ---------------------------------------------
// The shell is the machine's real shell, drawn by xterm.js. The server lists the terminals, and the panel shows those of
// one place: a project, a repository or a machine. The page attaches to every open terminal of the place while the panel
// is shown, and keeps each terminal's screen in memory, so a switch or a reopened panel goes on from the output it has.

/** The place of the panel on a server: the place of an address, or the place the owner chose on another page. */
export function serverTermPlace(s: State, id: string | null | undefined): srv.Place | null {
  if (!id) return null;
  if (id.startsWith('repository:')) {
    const r = byId(s.repos, id.slice('repository:'.length));
    return r?.folderRecords?.length ? { repositoryId: r.id } : null;
  }
  if (id.startsWith('machine:')) { const m = byId(s.machines, id.slice('machine:'.length)); return m ? { clientId: m.id } : null; }
  return null;
}

/** The screen of one terminal: its xterm.js renderer, the output that arrived before it loaded, and where it reached. */
interface Screen { xterm?: XTerminal; pending: (string | Uint8Array)[]; offset: bigint; ctrl: boolean; size: { cols: number; rows: number } }
const screens = new Map<string, Screen>();
const screenOf = (id: string): Screen => {
  let screen = screens.get(id);
  if (!screen) { screen = { pending: [], offset: 0n, ctrl: false, size: { cols: 80, rows: 24 } }; screens.set(id, screen); }
  return screen;
};
const draw = (screen: Screen, data: string | Uint8Array) => { if (screen.xterm) screen.xterm.write(data); else screen.pending.push(data); };
/** The terminal the owner chose last in each place. */
const chosen = new Map<string, string>();
/** Ended terminals that the owner closed on this page. The server keeps an ended terminal in its list for 10 minutes. */
const dismissed = new Set<string>();
const PHONE_KEYS: [label: string, text: string | null, name?: string][] = [
  [t('terminal.keyboard.esc'), '\x1b'], [t('terminal.keyboard.tab'), '\t'], [t('terminal.keyboard.ctrl'), null], [t('terminal.keyboard.left_arrow'), '\x1b[D', t('terminal.keyboard.left')], [t('terminal.keyboard.down_arrow'), '\x1b[B', t('terminal.keyboard.down')], [t('terminal.keyboard.up_arrow'), '\x1b[A', t('terminal.keyboard.up')], [t('terminal.keyboard.right_arrow'), '\x1b[C', t('terminal.keyboard.right')],
  [t('terminal.keyboard.pipe_symbol'), '|', t('terminal.keyboard.pipe')], [t('terminal.keyboard.slash_symbol'), '/', t('terminal.keyboard.slash')], [t('terminal.keyboard.dash_symbol'), '-', t('terminal.keyboard.dash')], [t('terminal.keyboard.tilde_symbol'), '~', t('terminal.keyboard.tilde')], [t('terminal.keyboard.colon_symbol'), ':', t('terminal.keyboard.colon')],
];
/** Control and a letter, as a terminal sends it. */
const withCtrl = (text: string): string => (text.length === 1 && /[@-_a-z]/i.test(text) ? String.fromCharCode(text.toUpperCase().charCodeAt(0) & 31) : text);
function screenText(xterm: XTerminal): string {
  const buffer = xterm.buffer.active; const lines: string[] = [];
  for (let row = 0; row < buffer.length; row++) lines.push(buffer.getLine(row)?.translateToString(true) ?? '');
  return lines.join('\n').replace(/\n+$/, '');
}

/** "Paste in terminal" on a server: the panel of the project opens and writes the command at the prompt, without Enter. */
export function pasteServerCommand(projectId: Id, command: string): void {
  srv.queuePaste(projectId, command);
  act.setPref('termOpen', true);
}

let wantedAgentTerminal: { scope: ReturnType<typeof captureSession>; key: string; agentId: string } | undefined;

/** Opens the panel and selects the agent's terminal when its record arrives. */
export function openServerAgentTerminal(place: srv.Place, agentId: string): void {
  wantedAgentTerminal = { scope: captureSession(), key: srv.placeKey(place), agentId };
  act.setPref('termOpen', true);
}

/** Where a new terminal of a place can open, as the control "New session" lists it. */
interface ServerOption { value: string; label: string; folder: string; reason: string | null; place: srv.Place }
function serverOptions(s: State, place: srv.Place): ServerOption[] {
  const offline = (clientId: string) => { const m = byId(s.machines, clientId); return !m || m.status === 'online' ? null : t('terminal.terminal_tab.name_is_offline', { name: m.name }); };
  if ('clientId' in place) {
    const m = byId(s.machines, place.clientId);
    return [{ value: 'machine', label: m?.name ?? place.clientId, folder: m?.workspace ?? '', reason: offline(place.clientId), place }];
  }
  if ('repositoryId' in place) {
    const r = byId(s.repos, place.repositoryId);
    return (r?.folderRecords ?? []).map((f) => ({
      value: 'f:' + f.id, label: `${r!.name} · ${byId(s.machines, f.clientId)?.name ?? f.clientId}`, folder: f.resolvedPath, reason: offline(f.clientId),
      place: { repositoryId: place.repositoryId, checkout: { place: { case: 'folderId', value: f.id } } } as srv.Place,
    }));
  }
  const project = byId(s.projects, place.projectId);
  const view = filesOffered() ? placeView({ projectId: place.projectId }) : undefined;
  if (view?.checkouts.length) {
    return ordered(view.checkouts).filter((c) => c.ref).map((c) => ({
      value: refKey(c.ref), label: `${c.label} · ${c.clientName}`, folder: c.branch ?? c.label, reason: c.online ? null : t('terminal.terminal_tab.name_is_offline', { name: c.clientName }),
      place: { projectId: place.projectId, checkout: c.ref } as srv.Place,
    }));
  }
  // Without the list of checkouts, a terminal opens in the lead's worktree, which the server chooses.
  const m = project && byId(s.machines, project.machine);
  return [{ value: 'lead', label: `${project?.name ?? place.projectId}${m ? ' · ' + m.name : ''}`, folder: project?.branch ?? '', reason: project ? offline(project.machine) : null, place: { projectId: place.projectId } }];
}

function ownerContext(terminal: srv.Terminal, attachment: srv.Attachment | undefined) {
  if (terminal.agentId) return undefined;
  return attachment?.state === 'attached' ? attachment.ownerShellContext : attachment?.ownerShellContext ?? terminal.ownerShellContext;
}

/** One terminal's renderer. It fills its host, follows the host's size, and sends the keys of a page that holds the input. */
function ServerScreen({ terminal, attachment, active, onSize, fontFamily, fontSize, onSelection }: {
  onSelection?: (term?: XTerminal) => void;
  terminal: srv.Terminal; attachment: srv.Attachment | undefined; active: boolean; onSize: () => void; fontFamily: string; fontSize: number;
}) {
  const host = useRef<HTMLDivElement>(null);
  const screen = screenOf(terminal.id);
  const [ready, setReady] = useState(!!screen.xterm);
  const att = useRef(attachment); att.current = attachment;
  const acceptsInput = !!attachment?.acceptsInput();
  useEffect(() => {
    if (screen.xterm) return;
    let gone = false;
    void newXterm({ cols: screen.size.cols, rows: screen.size.rows, fontFamily, fontSize, macOptionClickForcesSelection: !!onSelection, scrollback: 5000 }).then((xterm) => {
      if (gone || screen.xterm) { xterm.dispose(); return; }
      // Control and the backtick key belong to the page, and so do pasting and copying a selection.
      xterm.attachCustomKeyEventHandler((e) => !(e.ctrlKey && (e.code === 'Backquote' || (e.key.toLowerCase() === 'v' && !e.altKey) || (e.key.toLowerCase() === 'c' && (e.shiftKey || xterm.hasSelection())))));
      const send = (text: string) => {
        if (screen.ctrl) { text = withCtrl(text); screen.ctrl = false; notify(); }
        srv.attachmentOf(terminal.id)?.write(text);
      };
      xterm.onData(send);
      xterm.onBinary((text) => srv.attachmentOf(terminal.id)?.write(Uint8Array.from(text, (c) => c.charCodeAt(0) & 255)));
      screen.xterm = xterm;
      for (const data of screen.pending.splice(0)) xterm.write(data);
      setReady(true);
    });
    return () => { gone = true; };
  }, [terminal.id]);
  useLayoutEffect(() => {
    const el = host.current; const xterm = screen.xterm;
    if (!el || !xterm || !active) return undefined;
    xterm.options.fontFamily = fontFamily;
    xterm.options.fontSize = fontSize;
    if (!xterm.element) xterm.open(el); else if (xterm.element.parentElement !== el) el.appendChild(xterm.element);
    const fit = () => {
      const measured = measureXterm(el, xterm, fontSize);
      if (!measured) return;
      const size = srv.fitSize(measured.cols, measured.rows);
      if (xterm.cols !== size.cols || xterm.rows !== size.rows) { xterm.resize(size.cols, size.rows); screen.size = size; onSize(); }
      att.current?.resize(size.cols, size.rows);
    };
    fit();
    const observer = new ResizeObserver(fit); observer.observe(el);
    let current = true;
    void document.fonts?.ready.then(() => { if (current) fit(); });
    return () => { current = false; observer.disconnect(); };
  }, [terminal.id, active, ready, fontFamily, fontSize, attachment, acceptsInput]);
  useLayoutEffect(() => {
    if (active && ready && !matchMedia('(max-width: 860px)').matches) screen.xterm?.focus();
  }, [terminal.id, active, ready, attachment, acceptsInput]);
  useLayoutEffect(() => {
    if (active && ready && onSelection && screen.xterm?.element) return superChatSelection(screen.xterm, onSelection);
  }, [active, ready, terminal.id, onSelection]);
  // Disable keys while the attachment cannot write.
  useEffect(() => { if (screen.xterm) screen.xterm.options.disableStdin = !acceptsInput; });
  return <div ref={host} class="term-host" hidden={!active} aria-label={t('terminal.terminal_tab.terminal_input_for_session_label', { session_label: terminal.name })} />;
}

/** The terminals of one place on a server. */
function ServerTerminals({ s, place }: { s: State; place: srv.Place }) {
  const termFont = s.prefs.termFont;
  const fontFamily = terminalFontStack(s.prefs.terminalFontName);
  const key = srv.placeKey(place);
  const all = srv.terminalsOf(place);
  // Repository agents use their project's terminal record even on the repository page.
  const repoProjectId = 'repositoryId' in place ? byId(s.agents, byId(s.repos, place.repositoryId)?.agent)?.project : undefined;
  const repositoryAgentTerminals = repoProjectId ? srv.terminalsOf({ projectId: repoProjectId })?.filter((x) => x.agentId) : undefined;
  const list = all && [...all, ...(repositoryAgentTerminals ?? [])].filter((x) => !dismissed.has(x.id) && !isOwnerChat(x));
  const now = useNow(15_000);
  const phone = useMedia('(max-width: 860px)');
  const [opening, setOpening] = useState(false);
  const [, redraw] = useState(0);
  const settingsRecord = settingsOffered() ? serviceSettings() : undefined;
  const off = !!settingsRecord && !settingsRecord.settings.terminalsEnabled;
  const remembered = chosen.get(key) ?? persist<string | null>('termActive:' + key, null);
  const wanted = wantedAgentTerminal?.scope === captureSession() && wantedAgentTerminal?.key === key
    ? list?.find((x) => x.agentId === wantedAgentTerminal?.agentId && x.state === srv.TerminalState.OPEN) : undefined;
  const sess = wanted ?? list?.find((x) => x.id === remembered) ?? list?.find((x) => x.state === srv.TerminalState.OPEN) ?? list?.[0];
  const select = (id: string) => { chosen.set(key, id); remember('termActive:' + key, id); redraw((n) => n + 1); };
  useLayoutEffect(() => {
    if (!wanted) return;
    wantedAgentTerminal = undefined;
    select(wanted.id);
  }, [wanted?.id]);
  const interactive = useAgentSessions(s, place, list, select);
  const openIds = (list ?? []).filter((x) => x.state === srv.TerminalState.OPEN).map((x) => x.id);

  // The page attaches to every open terminal of the place while the panel is shown, and leaves them when it closes.
  const attached = useRef(new Set<string>());
  useEffect(() => {
    for (const id of openIds) {
      if (attached.current.has(id) && srv.attachmentOf(id)) continue;
      const screen = screenOf(id);
      attached.current.add(id);
      srv.attach(id, screen.offset, {
        output: (data) => { screen.offset += BigInt(data.length); draw(screen, data); },
        lost: () => draw(screen, `\r\n\x1b[2m${t('terminals.output_lost')}\x1b[0m\r\n`),
      });
    }
    for (const id of [...attached.current]) {
      if (openIds.includes(id)) continue;
      attached.current.delete(id);
      const left = srv.attachmentOf(id);
      if (left && left.state !== 'ended') { screenOf(id).offset = left.offset; left.stop(); }
    }
  }, [openIds.join(',')]);
  useEffect(() => () => {
    for (const id of attached.current) { const left = srv.attachmentOf(id); if (left) { screenOf(id).offset = left.offset; left.stop(); } }
    attached.current.clear();
  }, [key]);

  const open = async (target: srv.Place): Promise<srv.Terminal | undefined> => {
    if (opening) return undefined;
    setOpening(true);
    try {
      const size = screens.get(sess?.id ?? '')?.size ?? { cols: 80, rows: 24 };
      const made = await srv.openTerminal(target, srv.nextName(all ?? []), size.cols, size.rows);
      if (made) select(made.id);
      return made;
    } catch (error) {
      act.toast(srv.failure(error), 'error');
      return undefined;
    } finally { setOpening(false); }
  };

  // A command from a message waits at the prompt of a terminal of the project that holds the input, or of a new one.
  const pasteOpening = useRef(false);
  useEffect(() => {
    if (!('projectId' in place) || !srv.pasteWaiting(place) || !list || off) return;
    const ready = (x: srv.Terminal) => { const a = srv.attachmentOf(x.id); return !x.agentId && a?.acceptsInput() ? a : undefined; };
    const open = list.filter((x) => !x.agentId && x.state === srv.TerminalState.OPEN);
    const target = (sess && ready(sess) ? sess : open.find((x) => ready(x)));
    if (target) {
      const text = srv.takePaste(place);
      if (text) { ready(target)!.write(text); select(target.id); screens.get(target.id)?.xterm?.focus(); }
      pasteOpening.current = false;
      return;
    }
    // Wait while an attachment is being made; then open a terminal of the project's own.
    if (open.some((x) => { const a = srv.attachmentOf(x.id); return !a || a.state === 'attaching'; }) || pasteOpening.current || opening) return;
    pasteOpening.current = true;
    void open_(place);
  });
  const open_ = (target: srv.Place) => open(target).then((made) => { if (!made) { srv.takePaste(target); pasteOpening.current = false; } });

  if (off) {
    return <div class="term">
      <div class="term-none">
        <Icon name="square-terminal" size={22} class="faint" />
        <strong>{t('terminals.turned_off')}</strong>
        <a class="btn" href={href('/settings?section=remote')}>{t('live.terminal.live_terminal_tab.open_service_settings')}</a>
      </div>
    </div>;
  }
  if (!list) return <div class="term" aria-busy="true" />;
  const options = serverOptions(s, place);
  const launch = (className: string, iconOnly: boolean) => <TerminalLaunch options={options} disabled={opening} className={className} iconOnly={iconOnly}
    onOpen={(value) => { const option = options.find((o) => o.value === value); if (option) void open(option.place); }} />;
  if (!sess) {
    return <div class="term">
      {interactive.menu && <div class="term-tabs">{interactive.menu}</div>}
      {interactive.orphaned}
      <div class="term-none">
        <Icon name="square-terminal" size={22} class="faint" />
        <strong>{t('terminal.terminal_tab.no_open_sessions')}</strong>
        {launch('btn primary', false)}
      </div>
    </div>;
  }

  const att = srv.attachmentOf(sess.id);
  const screen = screenOf(sess.id);
  const m = byId(s.machines, sess.clientId);
  const shell = ownerContext(sess, att);
  const directory = shell?.directory;
  const ref = shell?.gitRef;
  const gitLabel = ref?.case === 'branch' ? ref.value
    : ref?.case === 'detachedHead' ? t('terminals.detached_head', { head: ref.value.slice(0, 12) }) : '';
  const ended = sess.state === srv.TerminalState.ENDED || att?.state === 'ended';
  const exit = att?.exitCode ?? sess.exitCode;
  const offline = !ended && !!m && m.status !== 'online';
  const reconnecting = !ended && !offline && att?.state === 'reconnecting';
  const live = !ended && !!att?.acceptsInput();
  const watching = !sess.agentId && !ended && att?.state === 'attached' && !live;
  const agentStatus = !ended && interactive.statusOf(sess);
  const running = !ended && !offline && att?.state === 'attached' && shell?.command;
  const dotOf = (x: srv.Terminal) => {
    const a = srv.attachmentOf(x.id);
    return x.state === srv.TerminalState.ENDED || a?.state === 'ended' ? 'failed' : a?.state === 'attached' ? 'working' : 'waiting';
  };
  const stateWord = ended ? t('live.terminal.live_terminal_tab.ended') : offline ? t('terminal.terminal_tab.machine_offline') : reconnecting || att?.state === 'attaching' ? t('terminal.terminal_tab.reconnecting')
    : running ? t('terminal.terminal_tab.running_label', { label: running })
      : watching ? t('terminal.terminal_tab.watching') : t('terminal.terminal_tab.ready');
  const setFont = (n: number) => act.setPref('termFont', clampTerminalSize(n));
  const close = async (x: srv.Terminal) => {
    const left = list.filter((y) => y.id !== x.id);
    const after = left[Math.max(0, list.indexOf(x) - 1)];
    if (x.state !== srv.TerminalState.ENDED) {
      try { await srv.closeTerminal(x.id); } catch (error) { act.toast(srv.failure(error), 'error'); return; }
    }
    // A closed terminal leaves the panel, though the server lists it for 10 minutes more.
    dismissed.add(x.id);
    srv.attachmentOf(x.id)?.stop();
    screens.get(x.id)?.xterm?.dispose(); screens.delete(x.id);
    if (after) select(after.id); else redraw((k) => k + 1);
  };
  const rename = (x: srv.Terminal) => {
    const scope = captureSession();
    const current = () => store.state === s && !!scope?.isCurrent() && s.dialog === dialog;
    const dialog = {
      type: 'rename', title: t('terminal.terminal_tab.rename_session'), value: x.name, waitForReply: true,
      taken: list.filter((y) => y !== x).map((y) => y.name),
      onRename: async (name: string) => {
        if (!current()) return false;
        try {
          await srv.renameTerminal(x.id, name);
          return current();
        } catch (error) {
          if (current()) act.toast(srv.failure(error), 'error');
          return false;
        }
      },
    };
    act.openDialog(dialog);
  };
  const copyAll = () => {
    const text = screen.xterm ? screenText(screen.xterm) : '';
    copyOutput(s, text);
  };
  // The keyboard goes to the terminal once the input is this page's.
  const takeOver = () => {
    void att?.takeOver().then(() => screen.xterm?.focus());
  };
  const tapKey = (text: string | null) => {
    if (text === null) { screen.ctrl = !screen.ctrl; redraw((k) => k + 1); return; }
    const sent = screen.ctrl ? withCtrl(text) : text;
    if (screen.ctrl) { screen.ctrl = false; redraw((k) => k + 1); }
    att?.write(sent);
    screen.xterm?.focus();
  };

  return <div class="term">
    <div class="term-tabs">
      <div class="term-tablist" role="tablist" aria-label={t('terminal.terminal_tab.terminal_sessions')}>
        {list.map((x) => <div key={x.id} class={cx('term-tab', x.id === sess.id && 'on')}>
          <button type="button" role="tab" aria-selected={x.id === sess.id} class="term-tab-main" onClick={() => select(x.id)} onDblClick={x.agentId ? undefined : () => rename(x)} title={ownerContext(x, srv.attachmentOf(x.id))?.directory}>
            <i class={cx('dot', dotOf(x))} />
            <span class="truncate">{x.name}</span>
          </button>
          {!x.agentId && <button type="button" class="icon-btn sm term-tab-x" aria-label={t('terminal.terminal_tab.close_session_label_2', { session_label: x.name })} onClick={() => void close(x)}>
            <Icon name="x" size={12} />
          </button>}
        </div>)}
      </div>
      {launch('icon-btn', true)}
      {interactive.menu}
      <span class="grow" />
      <div class="term-tools">
        <div class="term-font not-phone" role="group" aria-label={t('terminal.terminal_tab.text_size')}>
          <button type="button" class="icon-btn" aria-label={t('terminal.terminal_tab.smaller_text')} data-tip={t('terminal.terminal_tab.smaller_text')} disabled={termFont <= minTerminalSize} onClick={() => setFont(termFont - 1)}>
            <Icon name="minus" size={14} />
          </button>
          <span class="num">{termFont}</span>
          <button type="button" class="icon-btn" aria-label={t('terminal.terminal_tab.larger_text')} data-tip={t('terminal.terminal_tab.larger_text')} disabled={termFont >= maxTerminalSize} onClick={() => setFont(termFont + 1)}>
            <Icon name="plus" size={14} />
          </button>
        </div>
        <Menu class="icon-btn" label={t('terminal.terminal_tab.session_actions')} align="end" width={230} trigger={<Icon name="ellipsis" size={16} />} items={[
          ...(!sess.agentId ? [{ label: t('terminal.terminal_tab.rename_session'), icon: 'pencil', disabled: ended, onSelect: () => rename(sess) }] : []),
          { label: t('terminal.terminal_tab.copy_all_output'), icon: 'copy', onSelect: copyAll },
          { label: t('terminal.terminal_tab.clear_scrollback'), icon: 'rotate-ccw', disabled: !screen.xterm || screen.xterm.buffer.active.type === 'alternate', onSelect: () => screen.xterm?.clear() },
          ...(phone ? [{ sep: true }, { label: t('terminal.terminal_tab.larger_text'), icon: 'plus', disabled: termFont >= maxTerminalSize, onSelect: () => setFont(termFont + 1) }, { label: t('terminal.terminal_tab.smaller_text'), icon: 'minus', disabled: termFont <= minTerminalSize, onSelect: () => setFont(termFont - 1) }] : []),
          ...(!sess.agentId ? [{ sep: true }, { label: t('terminal.terminal_tab.close_session'), icon: 'x', danger: true, onSelect: () => void close(sess) }] : []),
        ]} />
      </div>
    </div>
    {interactive.orphaned}
    {agentStatus}
    {watching && <div class="term-bar watch" role="status">
      <Icon name="monitor" size={14} />
      <span class="grow">{t('terminals.another_page')}</span>
      <button type="button" class="btn sm" onClick={takeOver}>{t('terminal.terminal_tab.take_over')}</button>
    </div>}
    {reconnecting && m && <div class="term-bar" role="status"><Icon name="loader-circle" size={14} class="term-spin" /><span class="grow">{t('terminal.terminal_tab.reconnecting_to_name', { name: m.name })}</span></div>}
    {offline && m && <div class="term-bar error" role="status">
      <Icon name="server" size={14} />
      <span class="grow">
        <b>{t('terminal.terminal_tab.name_is_offline', { name: m.name })}</b>
        {m.lastSeen ? (" " + t('terminal.terminal_tab.it_was_last_seen_ago_this', { ago: ago(m.lastSeen, now) })) : ''}
      </span>
      <a class="btn sm" href={href('/machines')}>{t('terminal.terminal_tab.open_machines')}</a>
    </div>}
    {ended && <div class="term-bar warn" role="status">
      <Icon name="square-terminal" size={14} />
      <span class="grow">{att?.error || (exit !== undefined ? t('terminals.ended_with', { code: exit }) : t('terminals.ended'))}</span>
    </div>}
    {!ended && att?.error && <div class="term-bar error" role="status">{att.error}</div>}
    {list.map((x) => <ServerScreen key={x.id} terminal={x} attachment={srv.attachmentOf(x.id)} active={x.id === sess.id} onSize={() => redraw((k) => k + 1)} fontFamily={fontFamily} fontSize={termFont} />)}
    <div class="term-keys only-phone-keys" role="group" aria-label={t('terminal.terminal_tab.extra_keys')}>
      {PHONE_KEYS.map(([label, text, name]) => <button type="button" key={label} aria-label={name || label} aria-pressed={text === null ? screen.ctrl : undefined} disabled={!live}
        onPointerDown={(e) => e.preventDefault()} onClick={() => tapKey(text)}>{label}</button>)}
    </div>
    <div class="term-status">
      <span class={cx('term-state', (ended || offline) && 'error-text', (reconnecting || watching) && 'warn-text')}>
        <i class={cx('dot', dotOf(sess))} />
        {stateWord}
      </span>
      <span class="term-cwd mono grow" title={directory}>
        {directory && (shell?.startingDirectory ? t('terminals.starting_directory', { directory }) : directory)}
      </span>
      {gitLabel && <span class="mono" title={ref?.value}>
        <Icon name="git-branch" size={12} />
        <span class="term-cwd">{gitLabel}</span>
      </span>}
      {m && <span class="not-phone">{m.name}</span>}
      <span class="mono num">{screen.size.cols}×{screen.size.rows}</span>
    </div>
  </div>;
}

/** The terminal panel under a view on a server, with the button that closes it. */
export function ServerTerminalPanel({ s, place, onClose }: { s: State; place: srv.Place; onClose?: () => void }) {
  return <section class="wt-term" aria-label={t('terminal.terminal_panel.terminal')}>
    <button type="button" class="icon-btn wt-close" aria-label={t('terminal.terminal_panel.close_the_terminal')} title={t('terminal.terminal_panel.close_the_terminal')} onClick={() => { act.setPref('termOpen', false); onClose?.(); }}><Icon name="x" size={14} /></button>
    <ServerTerminals key={srv.placeKey(place)} s={s} place={place} />
  </section>;
}

// Outside a project and a repository, the owner chooses a repository's main checkout or a machine.
function ServerTerminalWhere({ s }: { s: State }) {
  const open = (id: string) => { update((st) => { st.ui.termPlace = id; }); act.setPref('termOpen', true); act.closeDialog(); };
  const repos = s.repos.filter((r) => r.folderRecords?.length);
  return <Dialog title={t('terminal.terminal_where.open_a_terminal_in')} onClose={act.closeDialog} foot={<button type="button" class="btn" onClick={act.closeDialog}>{t('terminal.terminal_where.cancel')}</button>}>
    <div class="tw" role="group" aria-label={t('terminal.terminal_where.repositories')}>
      <h3>{t('terminal.terminal_where.repositories')}</h3>
      {repos.length === 0 && <p class="muted" data-empty>{t('terminal.terminal_where.no_repositories')}</p>}
      {repos.map((r) => { const f = r.folderRecords![0]!; const m = byId(s.machines, f.clientId); const off = m?.status !== 'online';
        return <button type="button" key={r.id} class="menu-item" disabled={off} onClick={() => open('repository:' + r.id)}>
          <Icon name="folder-git-2" size={15} class="faint" />
          <span class="mono">{r.name}</span>
          <span class="muted truncate grow">{m?.name}{' · '}<span class="mono">{f.resolvedPath}</span></span>
          {off && <span class="faint">{t('terminal.terminal_where.offline')}</span>}
        </button>; })}
    </div>
    <div class="tw" role="group" aria-label={t('terminal.terminal_where.machines')}>
      <h3>{t('terminal.terminal_where.machines')}</h3>
      {s.machines.map((m) => <button type="button" key={m.id} class="menu-item" disabled={m.status !== 'online'} onClick={() => open('machine:' + m.id)}>
        <Icon name="server" size={15} class="faint" />
        <span>{m.name}</span>
        <span class="muted mono truncate grow">{m.workspace}</span>
        {m.status !== 'online' && <span class="faint">{t('terminal.terminal_where.offline')}</span>}
      </button>)}
    </div>
  </Dialog>;
}
registerDialog('server-terminal-where', ServerTerminalWhere);

// Only one panel can mount the same xterm. Keep named host sessions in Super chat.
export const ownerChatPrefix = 'Super chat · ';
export function isOwnerChat(x: srv.Terminal) {
  return !x.agentId && x.place?.place.case === 'clientId' && x.place.place.value === x.clientId &&
    x.name.startsWith(ownerChatPrefix) && /^(Codex|Claude) · [0-9a-f]{1,8}$/.test(x.name.slice(ownerChatPrefix.length));
}

export async function endOwnerChat(id: string) {
  await srv.closeTerminal(id);
  srv.attachmentOf(id)?.stop();
  screens.get(id)?.xterm?.dispose();
  screens.delete(id);
}

// An owner session uses the same input lease, output replay and terminal
// renderer as the Terminal panel. Detaching never stops the owner's process.
export function OwnerChatTerminal({ terminal, s, visible, takeCommand, onSelection, onGap }: {
  onGap: (id: string) => void;
  onSelection: (term?: XTerminal) => void;
  visible: boolean;
  terminal: srv.Terminal; s: State; takeCommand: () => string | undefined;
}) {
  const id = terminal.id;
  const [uploads, setUploads] = useState(0);
  const [attachment, setAttachment] = useState<srv.Attachment>();
  const [, redraw] = useState(0);
  useEffect(() => {
    if (srv.attachmentOf(id)) return;
    const screen = screenOf(id);
    const mine = srv.attach(id, screen.offset, {
      output: (bytes) => { screen.offset += BigInt(bytes.length); draw(screen, bytes); },
      // Only terminal bytes belong in the emulator. Inserting a notice at the
      // current cursor overwrites the running program's prompt and colors.
      lost: (offset) => { screen.offset = offset; onGap(id); },
    });
    setAttachment(mine);
    return () => { mine.stop(); };
  }, [id]);
  const live = !!attachment?.acceptsInput();
  useEffect(() => {
    if (!attachment || !live || !attachment.acceptsInput()) return;
    const command = takeCommand();
    if (command && !attachment.ownerShellContext?.command) attachment.write(command + '\r');
  }, [attachment, attachment?.state, live]);
  if (!attachment || srv.attachmentOf(id) !== attachment) return <p role="status" class="studio-setup">{t('super.attached')}</p>;
  function paste(e: ClipboardEvent) {
    const images = Array.from(e.clipboardData?.files ?? []).filter((f) => f.type.startsWith('image/'));
    if (!images.length) return;
    e.stopPropagation();
    e.preventDefault();
    if (!visible || !attachment?.acceptsInput()) return;
    for (const image of images) {
      setUploads((n) => n + 1);
      void attachment.pasteImage(image).finally(() => setUploads((n) => n - 1));
    }
  }
  return <div class="term" onPasteCapture={paste}>
    {uploads > 0 && <span role="status" class="term-bar">{t('super.image_uploading')}</span>}
    {attachment.error && <span role="alert" class="term-bar error">{attachment.error}</span>}
    {!live && <div class="term-bar" role="status">{attachment.state === 'attached'
      ? <button class="btn sm" onClick={() => void attachment.takeOver()}>{t('terminal.terminal_tab.take_over')}</button>
      : t('terminal.terminal_tab.reconnecting')}</div>}
    <ServerScreen terminal={terminal} attachment={attachment} active={visible} onSelection={onSelection} onSize={() => redraw((n) => n + 1)}
      fontFamily={terminalFontStack(s.prefs.terminalFontName)} fontSize={s.prefs.termFont} />
    <div class="term-keys only-phone-keys">
      {PHONE_KEYS.map(([label, text]) => <button key={label} disabled={!live} onClick={() => {
        const screen = screenOf(id);
        if (text === null) { screen.ctrl = !screen.ctrl; redraw((n) => n+1); return; }
        attachment.write(screen.ctrl ? withCtrl(text) : text); screen.ctrl = false;
      }}>{label}</button>)}
    </div>
  </div>;
}
