import * as liveGit from '../live/git';
import { copyText } from '../secure-context';
import { live, refuse } from '../lib';
// The project's Git tab: worktrees, changes, diffs, commits, history, conflicts and integration.
// Standalone mode uses sample data. Live actions run through the authenticated engine.
import { useState, useEffect, useMemo } from 'preact/hooks';
import { Icon, cx, update, ago, useNow, persist, remember, useMedia, href, swap, useRoute, MIN, HOUR, DAY } from '../lib';
import { byId, agentOf, leadOf, teamOf, teamName, machineOf, placePath, isMain } from '../data';
import * as act from '../actions';
import { Avatar, Back, OwnerAvatar, Menu, Empty, ListResizer, Dialog, MergeFacts, registerDialog } from '../ui';
import type { ComponentChildren } from 'preact';
import type { DialogState, Id, Ms, State, Project, Team, MergeEvidence, MergeDelivery } from '../types';
import { t as tx } from '../texts';
import { timestampMs } from '@bufbuild/protobuf/wkt';
import { ProjectMergeState, type ProjectMerge } from '@lgtm/api/projects';
import * as co from '../server/checkouts';
import { captureSession, projectRecord, reason } from '../server/sync';
import * as actions from '../server/actions';
import { approveMerge } from '../server/repositories';
import { generateCommitMessage, serviceSettings, settingsOffered } from '../server/settings';

// ---- the Git records --------------------------------------------------------------
// The sample seeds these records, and the live website writes the same shapes from the engine.
// Fields marked live only are read only when the page is connected.
export interface GitLine { t: 'add' | 'del' | 'ctx'; o?: number | undefined; n?: number | undefined; text: string }
export interface Hunk { oldStart: number; newStart: number; oldCount?: number; newCount?: number; label: string; lines: GitLine[] }
/** A changed file in a worktree or in a commit. */
export interface GitFile {
  id: Id; path: string; status: 'M' | 'A' | 'D' | 'R' | 'C' | string; staged: boolean; kind: 'text' | 'binary' | 'large' | string;
  /** The hunks of a text file. A large file has none until it is shown, and a binary file never has any. */
  hunks?: Hunk[] | null; add?: number | null; del?: number | null;
  oldPath?: string | undefined; size?: string; byOwner?: boolean;
  /** Live only: a conflicted path, whether its diff was read, and why it could not be. */
  conflict?: boolean; loaded?: boolean; diffError?: string; conflictError?: string; truncated?: boolean;
  /** On a server: a file that Git does not track, and the read of its patch. */
  untracked?: boolean; load?: () => void;
}
export interface GitCommit {
  hash: string; subject: string; body?: string; author: Id; ts: Ms; files: GitFile[]; refs: string[]; merge?: boolean;
  /** Live only: whether the commit's files were read. */
  loaded?: boolean;
  /** On a server: the read of the commit's message and files. */
  load?: () => void;
}
export type ConflictChoice = 'ours' | 'theirs' | 'both';
/** Lines both sides agree on, between two conflicts. */
export interface ConflictContext { id?: undefined; start: number; ctx: string[]; choice?: undefined; hunk?: undefined }
export interface ConflictBlock {
  id: string; choice: ConflictChoice | null; ours: string[]; base: string[]; theirs: string[];
  /** Live only: the conflict's place in the engine's list. */
  hunk?: number; start?: undefined; ctx?: undefined;
}
export type ConflictPart = ConflictContext | ConflictBlock;
export interface ConflictSelection { path: string; head: string; fingerprint: string; choices: (ConflictChoice | null)[] }
export interface ConflictFile {
  id: Id; path: string; resolved: boolean; parts: ConflictPart[];
  /** Live only: the version of the conflict the choices apply to, and whether it was read. */
  selection?: ConflictSelection | undefined; fingerprint?: string; loaded?: boolean; conflictError?: string;
  /** On a server: the read of the file in parts, and a file too large to show in parts. */
  load?: () => void; tooLarge?: boolean;
}
export interface MergeState { from: string; by: Id | null; startedAt: Ms | null; files: ConflictFile[] }
/** Live only: the open or decided merge review of a project branch. */
export interface GitReview {
  id: Id; kind: string; project: Id; agent: Id; worktreeId?: Id; destinationId?: Id; title: string;
  source?: string; target?: string; head: string; baseHead: string; status: string; outcome?: string;
  answer?: string; answeredAt?: Ms | null; createdAt: Ms; brief?: string; body?: string; notice?: string | null;
  delivery?: MergeDelivery | null; localSync?: string | null; prTitle?: string;
  evidence: MergeEvidence; files?: GitFile[]; truncated?: boolean;
}
export interface Worktree {
  id: Id; repo: Id; kind: 'base' | 'project' | 'team' | 'agent' | string; branch: string; parent: string | null;
  machine: Id; folder: string; files: GitFile[]; commits: GitCommit[];
  /** Commits ahead of the parent, and behind it. The live website does not always know how far behind. */
  ahead: number; behind: number | null; merge: MergeState | null;
  owner: Id | null; team: Id | null; project: Id | null;
  merged?: Ms | null; stale?: boolean; integratedAt?: Ms;
  /** Live only: the engine's view of the checkout. */
  parentId?: Id | null; head?: string; mergeHead?: string | null; review?: GitReview; reviewLoaded?: boolean;
  ready?: boolean; truncated?: boolean; historyTruncated?: boolean; gitError?: string | null;
  /** On a server: the checkout's key, its machine's name, its state and its history. */
  serverKey?: string; machineName?: string; offline?: boolean; busy?: boolean; readOnly?: boolean;
  historyLoaded?: boolean; historyReading?: boolean; moreHistory?: boolean; historyError?: string; statusReads?: number;
}
export type GitTabName = 'changes' | 'history' | 'conflicts';
/** What the Git tab shows for one worktree: the view, the open file or commit, and the draft message. */
export interface GitView { tab?: GitTabName; file?: Id | null; commit?: string | null; cfile?: Id | null; message?: string }
export type GitUi = Record<Id, GitView>;
type DiffMode = 'unified' | 'split';

// ---- sample diffs ---------------------------------------------------------------
// Written in unified form. A header reads "@@ -old +new @@ label"; the counts are worked out.
const DIFFS = {
  sidebar: `@@ -1 +1 @@
 import { useState } from 'react';
-import { NavRail } from './NavRail';
+import { Rail } from './Rail';
+import { useAttention } from './useAttention';
 import { ProjectTree } from './ProjectTree';
 import type { Project } from '@lgtm/api';

@@ -18 +19 @@ export function Sidebar({ projects, current }: SidebarProps) {
   const [folded, setFolded] = useState(readFolded);
-  const waiting = projects.filter((p) => p.requests.length > 0).length;
+  const attention = useAttention(projects);

   const toggle = () => {
     setFolded((f) => {
       writeFolded(!f);
       return !f;
     });
   };

-  if (folded) return <NavRail projects={projects} onOpen={toggle} />;
+  if (folded) {
+    return <Rail projects={projects} attention={attention} onOpen={toggle} />;
+  }

   return (
     <aside className="sidebar" aria-label="Projects">
@@ -44 +48 @@ export function Sidebar({ projects, current }: SidebarProps) {
       <header className="sidebar-head">
         <Brand />
-        {waiting > 0 && <span className="count">{waiting}</span>}
+        {attention.total > 0 && (
+          <span className="count" aria-label={attention.label}>
+            {attention.total}
+          </span>
+        )}
         <button type="button" className="icon-btn" aria-label="Fold the sidebar" onClick={toggle}>
           <PanelLeft size={16} />
         </button>
       </header>
-      <ProjectTree projects={projects} current={current} />
+      <ProjectTree projects={projects} current={current} counts={attention.byProject} />
     </aside>
   );
 }`,
  sidebarCss: `@@ -12 +12 @@ .sidebar {
   display: flex;
   flex-direction: column;
   width: var(--sidebar-width, 264px);
+  min-width: 0;
   background: var(--color-sidebar);
   border-right: 1px solid var(--color-line);
 }
@@ -31 +32 @@ .sidebar-head {
-.sidebar.folded { width: 56px; }
-.sidebar.folded .label { display: none; }
+.rail {
+  display: grid;
+  grid-auto-rows: var(--row);
+  justify-items: center;
+  width: 48px;
+  padding-block: var(--space-2);
+}
+.rail .pip {
+  position: absolute;
+  inset: 4px 4px auto auto;
+  width: 7px;
+  height: 7px;
+  border-radius: 50%;
+  background: var(--color-warn);
+}`,
  useAttention: `@@ -0 +1 @@
+import { useMemo } from 'react';
+import type { Project } from '@lgtm/api';
+
+export interface Attention {
+  total: number;
+  label: string;
+  byProject: Record<string, number>;
+}
+
+// Counts every open request once, under the project that owns it.
+export function useAttention(projects: readonly Project[]): Attention {
+  return useMemo(() => {
+    const byProject: Record<string, number> = {};
+    let total = 0;
+    for (const project of projects) {
+      const open = project.requests.filter((r) => r.status === 'open').length;
+      byProject[project.id] = open;
+      total += open;
+    }
+    const label = total === 1 ? '1 request needs you' : total + ' requests need you';
+    return { total, label, byProject };
+  }, [projects]);
+}`,
  rail: `@@ -1 +1 @@
 import type { Project } from '@lgtm/api';
+import type { Attention } from './useAttention';

-interface NavRailProps {
+interface RailProps {
   projects: readonly Project[];
+  attention: Attention;
   onOpen: () => void;
 }

-export function NavRail({ projects, onOpen }: NavRailProps) {
+export function Rail({ projects, attention, onOpen }: RailProps) {
   return (
-    <nav className="sidebar folded">
+    <nav className="rail" aria-label="Projects">
       <button type="button" className="icon-btn" aria-label="Open the sidebar" onClick={onOpen}>`,
  legacy: `@@ -1 +0 @@
-// Kept for the old two-column layout. Nothing imports it since the navigation foundation.
-export const LEGACY_NAV = [
-  { id: 'threads', label: 'Threads' },
-  { id: 'board', label: 'Board' },
-  { id: 'roster', label: 'Roster' },
-] as const;
-
-export type LegacyNavId = (typeof LEGACY_NAV)[number]['id'];`,
  sidebarTest: `@@ -22 +22 @@ describe('Sidebar', () => {
     expect(screen.getByRole('navigation', { name: 'Projects' })).toBeVisible();
   });

+  it('counts a request once when two agents share a project', () => {
+    render(<Sidebar projects={[withRequests('console', 3)]} current="console" />);
+    expect(screen.getByLabelText('3 requests need you')).toHaveTextContent('3');
+  });
+
   it('folds into a rail and remembers it', async () => {
     const user = userEvent.setup();
     render(<Sidebar projects={projects} current="console" />);
-    await user.click(screen.getByRole('button', { name: 'Fold' }));
+    await user.click(screen.getByRole('button', { name: 'Fold the sidebar' }));
     expect(localStorage.getItem('sidebar.folded')).toBe('true');
   });`,
  bell: `@@ -9 +9 @@ export function Bell({ requests }: BellProps) {
   const open = requests.filter((r) => r.status === 'open');
-  const count = open.length + requests.filter((r) => r.kind === 'failed').length;
+  // An errored start is already an open request. Counting it again doubled the bell.
+  const count = open.length;
   return (
     <button type="button" className="bell" aria-label={label(count)}>`,
  thread: `@@ -40 +40 @@ export function Thread({ agent, messages }: ThreadProps) {
   const end = useRef<HTMLDivElement>(null);
+  const pinned = usePinnedToEnd(end);

   useEffect(() => {
-    end.current?.scrollIntoView();
-  }, [messages.length]);
+    if (pinned) end.current?.scrollIntoView({ block: 'end' });
+  }, [messages.length, pinned]);`,
  reconnect: `@@ -14 +14 @@ it('reconnects after the socket drops', async () => {
   const client = connect(server.url);
   server.dropAll();
-  await sleep(250);
-  expect(client.status).toBe('live');
+  await waitFor(() => expect(client.status).toBe('live'), { timeout: 2000 });
   client.close();
 });`,
};

// ---- parsing ---------------------------------------------------------------------
function parseDiff(text: string): Hunk[] {
  const hunks: Hunk[] = []; let h: Hunk | null = null; let o = 0; let n = 0;
  for (const raw of text.split('\n')) {
    const m = /^@@ -(\d+) \+(\d+) @@ ?(.*)$/.exec(raw);
    if (m) { o = +m[1]; n = +m[2]; h = { oldStart: o, newStart: n, label: m[3], lines: [] }; hunks.push(h); continue; }
    if (!h) continue;
    const t = raw[0] === '+' ? 'add' : raw[0] === '-' ? 'del' : 'ctx'; const text2 = raw.slice(1);
    if (t === 'add') h.lines.push({ t, n: n++, text: text2 });
    else if (t === 'del') h.lines.push({ t, o: o++, text: text2 });
    else h.lines.push({ t, o: o++, n: n++, text: text2 });
  }
  for (const k of hunks) {
    k.oldCount = k.lines.filter((l) => l.t !== 'add').length; k.newCount = k.lines.filter((l) => l.t !== 'del').length;
  }
  return hunks;
}
const count = (hunks: Hunk[], t: GitLine['t']) => hunks.reduce((a, k) => a + k.lines.filter((l) => l.t === t).length, 0);

// Believable filler for files that have no hand-written diff.
const POOL: Record<string, string[]> = {
  ts: ['const next = queue.shift();', 'if (!next) return;', 'await store.append(event);', 'return { ok: true, value };', 'export function resolve(id: string) {', '}', 'const key = id + ":" + revision;', 'for (const item of items) visit(item);', 'throw new NotFound(id);', 'log.debug("resolved", { id });'],
  css: ['display: flex;', 'gap: var(--space-2);', 'min-width: 0;', 'color: var(--color-muted);', 'border-radius: var(--radius-sm);', 'padding: 0 var(--inset);', '}', '.row:hover { background: var(--color-raised); }'],
  md: ['Each request names the agent that raised it.', 'The lead answers for its teams.', '', 'Run the full suite before a hand-over.', 'A fix sprint merges on its own after a passing run.', '## What changes for the owner', 'Nothing is merged into the base branch without approval.'],
  json: ['"name": "@lgtm/web",', '"private": true,', '"type": "module",', '"test": "vitest run",', '"typecheck": "tsc --noEmit"', '},'],
  yaml: ["  '@types/node@26.1.0':", '    resolution: {integrity: sha512-9fT2k1mQp7Lw3xVbY0aZr8eH}', '    dependencies:', '      undici-types: 7.2.0', "  'vitest@4.0.3':", '    engines: {node: ">=24"}', '    dev: true'],
};
function synth(path: string, add: number, del: number, seed = 1, status = 'M'): string {
  const ext = path.split('.').pop()!; const pool = POOL[({ tsx: 'ts', ts: 'ts', css: 'css', md: 'md', json: 'json', yaml: 'yaml' } as Record<string, string>)[ext]] || POOL.ts;
  const pick = (i: number) => pool[(i * 5 + (i >> 2) + seed * 3 + path.length) % pool.length];
  const out: string[] = []; let left = [add, del]; let at = 8 + (seed * 13) % 40; let i = 0;
  if (status === 'A') return ['@@ -0 +1 @@', ...Array.from({ length: add }, (_, k) => '+' + pick(k))].join('\n');
  if (status === 'D') return ['@@ -1 +0 @@', ...Array.from({ length: Math.max(del, 4) }, (_, k) => '-' + pick(k))].join('\n');
  while (left[0] > 0 || left[1] > 0) {
    const a = Math.min(left[0], 2 + (i + seed) % 5); const d = Math.min(left[1], 1 + (i * 3 + seed) % 4);
    out.push(`@@ -${at} +${at} @@`);
    for (let k = 0; k < 3; k++) out.push(' ' + pick(i++));
    for (let k = 0; k < d; k++) out.push('-' + pick(i++));
    for (let k = 0; k < a; k++) out.push('+' + pick(i++));
    for (let k = 0; k < 2; k++) out.push(' ' + pick(i++));
    left = [left[0] - a, left[1] - d]; at += 30 + d + a;
    if (out.length > 4000) break;
  }
  return out.join('\n');
}

/** How a sample file is written: a hand-written diff by name, or counts for filler lines. */
interface FileOpt { diff?: keyof typeof DIFFS; add?: number; del?: number; staged?: boolean; kind?: string; oldPath?: string; size?: string }
function createSampleGit() {
  let fileNumber = 0;
  let commitNumber = 0;
  function file(path: string, status: string, opt: FileOpt = {}): GitFile {
    const f: GitFile & { diff?: string } = { id: 'f' + (++fileNumber), path, status, staged: false, kind: 'text', ...opt };
    if (f.kind === 'text') {
      f.hunks = parseDiff(opt.diff ? DIFFS[opt.diff] : synth(path, opt.add ?? 6, opt.del ?? (status === 'A' ? 0 : 3), fileNumber, status));
      f.add = count(f.hunks, 'add'); f.del = count(f.hunks, 'del');
    } else if (f.kind === 'large') { f.hunks = null; } else { f.add = 0; f.del = 0; }
    delete f.diff;
    return f;
  }
  function hash(): string {
    let x = (++commitNumber * 2654435761) >>> 0;
    x ^= x >>> 13;
    return ((x * 40503) >>> 0).toString(16).padStart(8, '0').slice(0, 7);
  }
  function commit(subject: string, author: Id, agoMs: number, files: [string, string, FileOpt?][], refs: string[] = []): GitCommit {
    return { hash: hash(), subject, author, ts: Date.now() - agoMs, files: files.map(([p, st, o]) => file(p, st, o || {})), refs };
  }
  return { file, hash, commit };
}

const sampleGit = new WeakMap<State, ReturnType<typeof createSampleGit>>();

// ---- seed -------------------------------------------------------------------------
type WorktreeSeed = Partial<Worktree> & Pick<Worktree, 'id' | 'repo' | 'kind' | 'branch' | 'parent' | 'machine' | 'folder'>;
export function seedGit(state: State): void {
  const git = createSampleGit();
  sampleGit.set(state, git);
  const { file, commit } = git;
  const wts: Worktree[] = []; const P = (id: Id) => byId(state.projects, id);
  const repoOf = (p: Project) => byId(state.repos, p.repo)!;
  const wt = (o: WorktreeSeed) => { const w: Worktree = { files: [], commits: [], ahead: 0, behind: 0, merge: null, owner: null, team: null, project: null, ...o }; wts.push(w); return w; };

  // Base branches, one for each repository.
  for (const r of state.repos) {
    const machine = Object.keys(r.folders)[0];
    wt({
      id: 'base-' + r.id, repo: r.id, kind: 'base', branch: r.main, parent: null, machine, folder: r.folders[machine],
      commits: [
        commit('Merge pull request #34 from area/website', 'owner', 2 * DAY, [['packages/web/src/App.tsx', 'M', { add: 14, del: 6 }], ['docs/issues.md', 'M', { add: 9, del: 0 }]], [r.main, 'origin/' + r.main]),
        commit('Record the open preview issuance failure', 'owner', 2 * DAY + 3 * HOUR, [['docs/issues.md', 'M', { add: 12, del: 1 }]]),
        commit('Budget the serial journey test', 'owner', 3 * DAY, [['packages/web/test/journey.test.ts', 'M', { add: 8, del: 4 }]]),
        commit('Recover committed first projects after reload', 'owner', 4 * DAY, [['packages/engine/src/projects.ts', 'M', { add: 31, del: 9 }], ['packages/engine/test/projects.test.ts', 'M', { add: 44, del: 0 }]], ['v0.4.0']),
      ],
    });
  }

  // Agent console: the rich one.
  const c = P('console');
  if (c) {
    const root = repoOf(c).folders[c.machine] || '~/studio-test/lgtm-studio';
    const nav = [
      commit(tx('git.seed_git.merge_feat_agent_console_shell_navigation'), 'console-lead', 1 * DAY + 2 * HOUR, [['packages/web/src/shell/NavRail.tsx', 'A', { add: 48 }], ['packages/web/src/shell/Sidebar.tsx', 'M', { add: 22, del: 30 }], ['packages/web/src/routes.ts', 'M', { add: 17, del: 5 }]], ['LS-A01-1']),
      commit(tx('git.seed_git.start_the_project_from_master'), 'console-lead', 4 * DAY, [['docs/specs/agent-console.md', 'A', { add: 36 }]]),
    ];
    wt({
      id: 'console', repo: c.repo, project: c.id, kind: 'project', branch: c.branch, parent: repoOf(c).main, machine: c.machine, folder: c.folder, owner: c.lead,
      ahead: 9, behind: 0,
      commits: [commit('Fix the flaky reconnect test start', 'console-lead', 25 * MIN, [['packages/web/test/reconnect.test.ts', 'M', { diff: 'reconnect' }]], [c.branch]), ...nav],
    });
    wt({
      id: 'console-shell', repo: c.repo, project: c.id, kind: 'team', team: 'console-shell', branch: 'feat/agent-console/shell', parent: c.branch, machine: 'studio', folder: root + '/.worktrees/agent-console-shell', owner: 'shell-lead',
      ahead: 5, behind: 1,
      files: [
        file('packages/web/src/shell/sidebar.css', 'M', { diff: 'sidebarCss', staged: true }),
        file('packages/web/src/shell/useAttention.ts', 'A', { diff: 'useAttention', staged: true }),
        file('packages/web/src/shell/Sidebar.tsx', 'M', { diff: 'sidebar' }),
        file('packages/web/src/shell/Rail.tsx', 'R', { diff: 'rail', oldPath: 'packages/web/src/shell/NavRail.tsx' }),
        file('packages/web/src/shell/Sidebar.test.tsx', 'M', { diff: 'sidebarTest' }),
        file('packages/web/src/shell/legacy-nav.ts', 'D', { diff: 'legacy' }),
        file('packages/web/public/rail-icons.png', 'A', { kind: 'binary', size: '18.4 KB' }),
        file('pnpm-lock.yaml', 'M', { kind: 'large', add: 1204, del: 988 }),
      ],
      commits: [
        commit('Count each open request once in the bell', 'shell-b2', 38 * MIN, [['packages/web/src/shell/Bell.tsx', 'M', { diff: 'bell' }], ['packages/web/src/shell/Bell.test.tsx', 'M', { add: 14, del: 2 }]], ['feat/agent-console/shell']),
        commit('Render the folded rail at 48 pixels', 'shell-b1', 1 * HOUR + 20 * MIN, [['packages/web/src/shell/NavRail.tsx', 'M', { add: 26, del: 11 }], ['packages/web/src/shell/sidebar.css', 'M', { add: 19, del: 4 }]]),
        commit('Split LS-A01-3 into four subitems', 'shell-lead', 2 * HOUR + 40 * MIN, [['.lgtm/sprints/LS-A01-3.md', 'M', { add: 28, del: 3 }]]),
        commit('Remember the folded sidebar between visits', 'shell-b1', 3 * HOUR, [['packages/web/src/shell/Sidebar.tsx', 'M', { add: 15, del: 2 }], ['packages/web/src/shell/storage.ts', 'A', { add: 21 }]]),
        commit('Add the attention count fixture', 'shell-test', 3 * HOUR + 30 * MIN, [['packages/web/test/fixtures/attention.ts', 'A', { add: 40 }]]),
        ...nav,
      ],
    });
    wt({
      id: 'console-shell-b2', repo: c.repo, project: c.id, kind: 'agent', team: 'console-shell', branch: 'feat/agent-console/shell-builder-2', parent: 'feat/agent-console/shell', machine: 'studio', folder: root + '/.worktrees/agent-console-shell-b2', owner: 'shell-b2',
      ahead: 1, behind: 0,
      files: [file('packages/web/src/shell/ProjectTree.tsx', 'M', { add: 11, del: 4 }), file('packages/web/src/shell/ProjectTree.test.tsx', 'M', { add: 23, del: 0 })],
      commits: [commit('Pass attention counts into the project tree', 'shell-b2', 12 * MIN, [['packages/web/src/shell/ProjectTree.tsx', 'M', { add: 18, del: 6 }]], ['feat/agent-console/shell-builder-2']), ...nav],
    });
    wt({
      id: 'console-threads', repo: c.repo, project: c.id, kind: 'team', team: 'console-threads', branch: 'feat/agent-console/threads', parent: c.branch, machine: 'studio', folder: root + '/.worktrees/agent-console-threads', owner: 'threads-lead',
      ahead: 4, behind: 1,
      files: [file('packages/web/src/thread/usePinnedToEnd.ts', 'A', { add: 27, staged: true }), file('packages/web/test/thread-scroll.test.ts', 'A', { add: 34, staged: true })],
      merge: {
        from: 'feat/agent-console/threads-builder-1', by: 'threads-lead', startedAt: Date.now() - 9 * MIN,
        files: [
          {
            id: 'cf1', path: 'packages/web/src/thread/Thread.tsx', resolved: false,
            parts: [
              { start: 38, ctx: ['export function Thread({ agent, messages }: ThreadProps) {', '  const end = useRef<HTMLDivElement>(null);'] },
              {
                id: 'k1', choice: null,
                ours: ['  const pinned = usePinnedToEnd(end);', '', '  useEffect(() => {', "    if (pinned) end.current?.scrollIntoView({ block: 'end' });", '  }, [messages.length, pinned]);'],
                base: ['  useEffect(() => {', '    end.current?.scrollIntoView();', '  }, [messages.length]);'],
                theirs: ['  useLayoutEffect(() => {', "    end.current?.scrollIntoView({ behavior: 'instant' });", '  }, [messages.length, agent.id]);'],
              },
              { start: 46, ctx: ['', '  return (', '    <section className="thread" aria-label={agent.name}>'] },
              {
                id: 'k2', choice: null,
                ours: ['      {messages.map((m) => <Message key={m.id} message={m} collapseOver={24} />)}'],
                base: ['      {messages.map((m) => <Message key={m.id} message={m} />)}'],
                theirs: ['      {messages.map((m) => (', '        <Message key={m.id} message={m} draft={drafts[m.id]} />', '      ))}'],
              },
              { start: 49, ctx: ['      <div ref={end} />', '    </section>', '  );', '}'] },
            ],
          },
          {
            id: 'cf2', path: 'packages/web/src/thread/thread.css', resolved: false,
            parts: [
              { start: 20, ctx: ['.msg .body {', '  line-height: var(--leading-body);'] },
              { id: 'k3', choice: null, ours: ['  max-width: var(--measure);', '  overflow-wrap: anywhere;'], base: ['  max-width: 72ch;'], theirs: ['  max-width: 72ch;', '  white-space: pre-wrap;'] },
              { start: 23, ctx: ['}'] },
            ],
          },
        ],
      },
      commits: [
        commit('Keep the thread pinned to the end while reading', 'threads-b1', 50 * MIN, [['packages/web/src/thread/Thread.tsx', 'M', { diff: 'thread' }]], ['feat/agent-console/threads']),
        commit('Collapse long replies over 24 lines', 'threads-b1', 2 * HOUR, [['packages/web/src/thread/Message.tsx', 'M', { add: 33, del: 7 }], ['packages/web/src/thread/thread.css', 'M', { add: 12, del: 1 }]]),
        commit('Write the thread scroll test first', 'threads-tw', 2 * HOUR + 30 * MIN, [['packages/web/test/thread-scroll.test.ts', 'A', { add: 52 }]]),
        ...nav,
      ],
    });
    wt({
      id: 'console-review', repo: c.repo, project: c.id, kind: 'team', team: 'console-review', branch: 'feat/agent-console/review', parent: c.branch, machine: 'studio', folder: root + '/.worktrees/agent-console-review', owner: 'review-lead',
      ahead: 0, behind: 1, commits: nav,
    });
  }

  // Every other project: its own branch and one worktree for each team. A project that has
  // not reached Plan has no worktree yet.
  for (const p of state.projects) {
    if (p.id === 'console' || p.stage === 'Design') continue;
    const teams = state.teams.filter((t) => t.project === p.id); const lead = p.lead;
    const merged = p.phase === 'running';
    wt({
      id: p.id, repo: p.repo, project: p.id, kind: 'project', branch: p.branch, parent: repoOf(p).main, machine: p.machine, folder: p.folder, owner: lead,
      ahead: merged ? 0 : p.id === 'apiref' ? 14 : 3, behind: 0, merged: merged ? Date.now() - 6 * DAY : null,
      commits: [
        commit(p.id === 'apiref' ? 'Redirect the old page addresses' : 'Merge the first sprint', lead, 3 * HOUR, [[p.id === 'apiref' ? 'redirects.json' : 'src/index.ts', p.id === 'apiref' ? 'A' : 'M', { add: 37, del: 0 }], ['README.md', 'M', { add: 6, del: 2 }]], [p.branch]),
        commit('Write the plan and its statements', lead, 1 * DAY, [['.lgtm/plan.md', 'A', { add: 58 }]]),
      ],
    });
    for (const t of teams) {
      const ag = state.agents.find((a) => a.team === t.id && a.role === 'team-lead'); const busy = p.stage === 'Build';
      wt({
        id: t.id, repo: p.repo, project: p.id, kind: 'team', team: t.id, branch: t.branch, parent: p.branch, machine: p.machine, folder: p.folder + '-' + t.id.split('-').pop(), owner: ag?.id || lead,
        ahead: busy ? 2 : 0, behind: 0,
        files: busy ? [file('src/exports/csv.ts', 'M', { add: 24, del: 8 }), file('src/exports/query.ts', 'M', { add: 9, del: 3, staged: true }), file('src/exports/csv.test.ts', 'A', { add: 41 })] : [],
        commits: [commit(busy ? 'Write voided invoices as their own rows' : 'Finish the last review round', ag?.id || lead, 2 * HOUR, [[busy ? 'src/exports/csv.ts' : 'docs/review/round-2.md', busy ? 'M' : 'A', { add: 19, del: busy ? 5 : 0 }]], [t.branch])],
      });
    }
  }
  state.worktrees = wts.map((w) => ({ ...w, stale: false }));
  state.gitUi = {};
}

// ---- helpers ----------------------------------------------------------------------
const STATUS: Record<string, string> = { M: tx('git.status.m'), A: tx('git.status.a'), D: tx('git.status.d'), R: tx('git.status.r') };
const baseName = (p: string) => p.split('/').pop();
const dirName = (p: string) => p.split('/').slice(0, -1).join('/');
function findWt(s: State, id: Id): Worktree { return byId(s.worktrees, id)!; }
function who(s: State, id: Id | null | undefined): string { return id === 'owner' ? tx('git.changes.you') : agentOf(s, id)?.name || (live.on || s.server.repositoryMode ? id || '' : tx('git.changes.agent')); }
function Author({ s, id }: { s: State; id: Id }) {
  const a = id !== 'owner' && agentOf(s, id);
  return <span class="git-author">
    {a ? <Avatar agent={a} s={s} size="sm" status={false} /> : <OwnerAvatar s={s} size="sm" />}
    <span class="truncate">{who(s, id)}</span>
  </span>;
}
function ownerText(s: State, w: Worktree): string {
  if (w.kind === 'base') return tx('git.owner_text.base_branch');
  const a = agentOf(s, w.owner); if (!a) return tx('git.owner_text.no_owner');
  const t = w.team && teamOf(s, w.team);
  return w.kind === 'project' ? a.name : tx('git.owner_text.name_and_team', { name: a.name, team: teamName(t as Team | null) });
}
function AheadBehind({ w }: { w: Worktree }) {
  if (w.kind === 'base') return null;
  return <span class="git-ab" title={(w.behind == null) ? tx('git.ahead_behind.count_commits_ahead_of_parent', { count: w.ahead, parent: String(w.parent) }) : tx('git.ahead_behind.count_commits_ahead_of_parent_behind', { count: w.ahead, parent: String(w.parent), behind: w.behind })}>
    <span class={cx(!w.ahead && 'faint')}><Icon name="arrow-up" size={11} />{w.ahead}</span>
    <span class={cx(w.behind ? 'warn-text' : 'faint')}><Icon name="arrow-down" size={11} />{w.behind ?? '—'}</span>
  </span>;
}
function StatusLetter({ status }: { status: string }) { return <span class={cx('git-st', status)} title={STATUS[status]}>{status}</span>; }
function Counts({ f }: { f: GitFile }) {
  if (f.add == null || f.del == null) return <span class="git-counts faint">—</span>;
  if (f.kind === 'binary') return <span class="git-counts faint">{tx('git.counts.binary')}</span>;
  return <span class="git-counts">
    <span class="success-text">+{f.add.toLocaleString('en-GB')}</span>
    <span class="error-text">−{f.del.toLocaleString('en-GB')}</span>
  </span>;
}

// ---- actions ----------------------------------------------------------------------
function stage(wid: Id, ids: Id[], staged: boolean, all = false) { if (live.on) return liveGit.stage(wid, ids, staged, all); update((s) => { for (const f of findWt(s, wid).files) if (ids.includes(f.id)) f.staged = staged; }); }
function discard(s: State, w: Worktree, files: GitFile[]) { if (live.on) return liveGit.discard(w, files);
  act.confirm({
    title: files.length === 1 ? tx('git.discard.discard_changes_to_base_name', { base_name: String(baseName(files[0].path)) }) : tx('git.discard.discard_files_changed_files', { files: files.length }),
    body: tx('git.discard.the_files_in_branch_go_back', { branch: w.branch }),
    lost: files.slice(0, 6).map((f) => f.path), action: tx('git.changes.discard'),
    onConfirm: () => { update((st) => { const x = findWt(st, w.id); x.files = x.files.filter((f) => !files.some((g) => g.id === f.id)); }); act.toast(files.length === 1 ? tx('git.discard.changes_discarded') : tx('git.discard.files_discarded', { count: files.length })); },
  });
}
function doCommit(wid: Id, message: string) { if (live.on) return liveGit.commit(wid, message);
  let n = 0;
  update((s) => {
    const { hash } = sampleGit.get(s)!;
    const w = findWt(s, wid); const staged = w.files.filter((f) => f.staged); n = staged.length;
    for (const k of w.commits) k.refs = k.refs.filter((r) => r !== w.branch);
    w.commits.unshift({ hash: hash(), subject: message.split('\n')[0], body: message.split('\n').slice(1).join('\n').trim(), author: 'owner', ts: Date.now(), files: staged.map((f) => ({ ...f, staged: false })), refs: [w.branch] });
    w.files = w.files.filter((f) => !f.staged); w.ahead += 1;
  });
  act.toast(tx('git.do_commit.committed_count_files_to_the_worktree', { count: n }));
}
function updateFromBase(wid: Id) { if (live.on) return refuse();
  update((s) => {
    const { file, hash } = sampleGit.get(s)!;
    const w = findWt(s, wid); const n = w.behind!;
    for (const k of w.commits) k.refs = k.refs.filter((r) => r !== w.branch);
    w.commits.unshift({ hash: hash(), subject: tx('git.update_from_base.merge_parent_into_branch', { parent: String(w.parent), branch: w.branch }), author: 'owner', ts: Date.now(), files: [file('packages/web/test/reconnect.test.ts', 'M', { diff: 'reconnect' })], refs: [w.branch], merge: true });
    w.behind = 0; w.ahead += n;
  });
  act.toast(tx('git.update_from_base.updated_from_the_base_no_conflicts'));
}
function integrate(wid: Id) { if (live.on) return liveGit.integrate(wid);
  let msg = '';
  update((s) => {
    const { hash } = sampleGit.get(s)!;
    const w = findWt(s, wid); const parent = s.worktrees.find((x) => x.repo === w.repo && x.branch === w.parent);
    if (parent) {
      const mine = w.commits.slice(0, w.ahead).map((k) => ({ ...k, refs: [] }));
      for (const k of parent.commits) k.refs = k.refs.filter((r) => r !== parent.branch);
      parent.commits.unshift({ hash: hash(), subject: tx('git.integrate.merge_branch', { branch: w.branch }), author: 'owner', ts: Date.now(), files: mine.flatMap((k) => k.files).slice(0, 8), refs: [parent.branch], merge: true }, ...mine);
      parent.ahead += w.ahead + 1;
      for (const x of s.worktrees) if (x.id !== w.id && x.repo === w.repo && x.parent === parent.branch) x.behind! += 1;
    }
    msg = tx('git.integrate.integrated_count_commits_into_parent', { count: w.ahead, parent: String(w.parent) }); w.ahead = 0; w.integratedAt = Date.now();
  });
  act.toast(msg);
}
function openReview(s: State, w: Worktree, project: Project) { if (live.on) return liveGit.openReview(w, project);
  let r = s.requests.find((x) => x.kind === 'merge' && x.project === project.id && x.source === w.branch && x.status === 'open');
  if (!r) {
    const dirty = s.worktrees.filter((x) => x.project === project.id && x.kind !== 'project' && (x.ahead || x.files.length || x.merge)).length;
    r = {
      id: 'q-merge-' + project.id, kind: 'merge', agent: project.lead, project: project.id, title: `Merge ${w.branch} into ${w.parent}`,
      body: dirty ? tx('git.open_review.early', { count: dirty, branch: w.branch }) : 'Every team has integrated its work. Users will notice this change.',
      createdAt: Date.now(), status: 'open', source: w.branch, target: w.parent!,
      brief: dirty ? tx('git.open_review.early', { count: dirty, branch: w.branch }) : 'Every team has integrated its work.', notice: dirty ? null : 'This change reaches users.',
      evidence: { tests: { ok: false, text: `No full run on the latest commit ${w.commits[0]?.hash || ''}`, value: 'No full run', sub: 'On the latest commit' }, review: { ok: false, text: 'The review team has not finished its last round', value: 'Not finished', sub: 'Last round still open' }, commits: w.ahead, files: Math.max(7, w.ahead * 4) },
    };
    update((st) => { st.requests = st.requests.filter((x) => x.id !== r!.id); st.requests.push(r!); });
  }
  act.openDialog({ type: 'merge-review', requestId: r!.id });
}
function choose(wid: Id, fid: Id, kid: string, choice: ConflictChoice | null) { if (live.on) return liveGit.choose(wid, fid, kid, choice);
  update((s) => { const f = findWt(s, wid).merge!.files.find((x) => x.id === fid)!; f.parts.find((p) => p.id === kid)!.choice = choice; if (!choice) f.resolved = false; });
}
function markResolved(wid: Id, fid: Id, value = true) { if (live.on) return liveGit.resolve(wid, fid, value); update((s) => { findWt(s, wid).merge!.files.find((x) => x.id === fid)!.resolved = value; }); }
function continueMerge(wid: Id) { if (live.on) return liveGit.continueMerge(wid);
  update((s) => {
    const { file, hash } = sampleGit.get(s)!;
    const w = findWt(s, wid); const m = w.merge!;
    for (const k of w.commits) k.refs = k.refs.filter((r) => r !== w.branch);
    w.commits.unshift({ hash: hash(), subject: tx('git.continue_merge.merge_from_into_branch', { from: m.from, branch: w.branch }), author: 'owner', ts: Date.now(), refs: [w.branch], merge: true, files: m.files.map((f) => file(f.path, 'M', { add: 5, del: 3 })) });
    w.merge = null; w.ahead += 1;
    const a = agentOf(s, m.by); if (a && a.state !== 'stopped') { a.state = 'working'; a.activity = tx('git.continue_merge.running_the_team_checks_after_the'); }
  });
  act.toast(tx('git.continue_merge.merge_finished'));
}
function abortMerge(s: State, w: Worktree) { if (live.on) return refuse();
  act.confirm({
    title: tx('git.abort_merge.abort_this_merge'), body: tx('git.abort_merge.branch_goes_back_to_how_it', { branch: w.branch, from: w.merge!.from }), action: tx('git.abort_merge.abort_merge'),
    onConfirm: () => { update((st) => { findWt(st, w.id).merge = null; }); act.toast(tx('git.abort_merge.merge_aborted')); },
  });
}

// ---- the server's actions -------------------------------------------------------------
// On a server each action is a call to the checkout's machine. Its answer reads the status again, and a refusal shows
// its sentence.
const failed = (error: unknown) => act.toast(co.failure(error), 'error');
function serverStage(w: Worktree, files: GitFile[], staged: boolean, all = false) {
  const paths = all ? [] : files.flatMap((f) => !staged && f.status === 'R' && f.oldPath ? [f.path, f.oldPath] : [f.path]);
  co.stageFiles(w.serverKey!, paths, all, !staged).catch(failed);
}
function serverDiscard(w: Worktree, files: GitFile[], all: boolean) {
  act.confirm({
    title: files.length === 1 ? tx('git.discard.discard_changes_to_base_name', { base_name: String(baseName(files[0].path)) }) : tx('git.discard.discard_files_changed_files', { files: files.length }),
    body: tx('git.discard.the_files_in_branch_go_back', { branch: w.branch }),
    lost: files.slice(0, 6).map((f) => f.path), action: tx('git.changes.discard'),
    onConfirm: () => co.discardChanges(w.serverKey!, all ? [] : files.map((f) => f.path), all)
      .then(() => act.toast(files.length === 1 ? tx('git.discard.changes_discarded') : tx('git.discard.files_discarded', { count: files.length })), failed),
  });
}
function serverUpdate(w: Worktree) {
  co.updateFromBase(w.serverKey!).then((result) => act.toast(mergeWord(result)), failed);
}
function mergeWord(result: { outcome: co.GitMergeOutcome; conflicted: string[] } | undefined): string {
  if (result?.outcome === co.GitMergeOutcome.CONFLICTS) return tx('checkouts.merge.conflicts', { count: result.conflicted.length });
  if (result?.outcome === co.GitMergeOutcome.UP_TO_DATE) return tx('checkouts.merge.up_to_date');
  return tx('checkouts.merge.merged');
}

// ---- diff -------------------------------------------------------------------------
function splitRows(h: Hunk) {
  const rows: [GitLine | null, GitLine | null][] = []; let i = 0; const L = h.lines;
  while (i < L.length) {
    if (L[i].t === 'ctx') { rows.push([L[i], L[i]]); i++; continue; }
    const dels: GitLine[] = []; const adds: GitLine[] = [];
    while (i < L.length && L[i].t === 'del') dels.push(L[i++]);
    while (i < L.length && L[i].t === 'add') adds.push(L[i++]);
    for (let k = 0; k < Math.max(dels.length, adds.length); k++) rows.push([dels[k] || null, adds[k] || null]);
  }
  return rows;
}
function Diff({ f, mode }: { f: GitFile; mode: DiffMode }) {
  const [showLarge, setShowLarge] = useState(false);
  const large = useMemo(() => (f.kind === 'large' && showLarge ? parseDiff(synth(f.path, 160, 120, 5)) : null), [f.id, showLarge]);
  useEffect(() => setShowLarge(false), [f.id]);
  // On a server a patch is read when its file is shown.
  useEffect(() => { if (f.load && !f.loaded) f.load(); });
  if ((live.on || f.load) && !f.loaded) return <div class="diff-note" role="status">{tx('git.diff.loading_diff')}</div>;
  if ((live.on || f.load) && f.diffError) return <div class="diff-note" role="status">{f.diffError}</div>;
  if (f.load && f.kind === 'large') {
    return <div class="diff-note">
      <Icon name="file-diff" size={18} />
      <strong>{tx('git.diff.large_diff_hidden')}</strong>
      <span>{tx('checkouts.diff.larger_than_2_mib')}</span>
    </div>;
  }
  if (f.kind === 'binary') {
    return <div class="diff-note">
      <Icon name="image" size={18} />
      <strong>{tx('git.diff.binary_file')}</strong>
      <span>{f.status === 'A'
          ? (f.size ? tx('git.diff.new_file_with_size', { size: f.size }) : tx('git.diff.new_file'))
          : (f.size ? tx('git.diff.changed_file_with_size', { size: f.size }) : tx('git.diff.changed_file'))}</span>
    </div>;
  }
  if (f.kind === 'large' && !showLarge) {
    return <div class="diff-note">
      <Icon name="file-diff" size={18} />
      <strong>{tx('git.diff.large_diff_hidden')}</strong>
      <span>
        {tx('git.diff.gb_changed_lines_lock_files_and', { gb: (f.add! + f.del!).toLocaleString('en-GB') })}
      </span>
      <button type="button" class="btn" onClick={() => setShowLarge(true)}>{tx('git.diff.show_anyway')}</button>
    </div>;
  }
  const hunks = (large || f.hunks)!;
  if (!hunks.length) return <div class="diff-note"><strong>{tx('git.diff.no_text_changes')}</strong><span>{tx('git.diff.only_the_file_s_name_or')}</span></div>;
  const head = (h: Hunk) => `@@ −${h.oldStart},${h.oldCount} +${h.newStart},${h.newCount} @@`;
  if (mode === 'split') {
    return <div class="diff-scroll">
      <table class="diff split">
        <colgroup><col class="ln" /><col /><col class="ln" /><col /></colgroup>
        {hunks.map((h) => <tbody>
        <tr class="hunk"><td colspan={4}><span>{head(h)}</span>{h.label && <b>{h.label}</b>}</td></tr>
        {splitRows(h).map(([a, b]) => <tr>
          <td class={cx('ln', a && a.t === 'del' && 'del', !a && 'none')}>{a?.o}</td>
          <td class={cx('code', a && a.t === 'del' && 'del', !a && 'none')}>{a ? a.text || ' ' : ''}</td>
          <td class={cx('ln', b && b.t === 'add' && 'add', !b && 'none')}>{b?.n}</td>
          <td class={cx('code', b && b.t === 'add' && 'add', !b && 'none')}>{b ? b.text || ' ' : ''}</td>
        </tr>)}
      </tbody>)}
        {large && <tbody><tr class="hunk"><td colspan={4}><span>{tx('git.diff.the_first_hunks_of_many_hunks', { hunks: hunks.length })}</span></td></tr></tbody>}
      </table>
    </div>;
  }
  return <div class="diff-scroll">
    <table class="diff unified">
      {hunks.map((h) => <tbody>
      <tr class="hunk"><td colspan={4}><span>{head(h)}</span>{h.label && <b>{h.label}</b>}</td></tr>
      {h.lines.map((l) => <tr class={l.t}>
        <td class="ln">{l.o}</td>
        <td class="ln">{l.n}</td>
        <td class="sign">{l.t === 'add' ? '+' : l.t === 'del' ? '−' : ''}</td>
        <td class="code">{l.text || ' '}</td>
      </tr>)}
    </tbody>)}
      {large && <tbody><tr class="hunk"><td colspan={4}><span>{tx('git.diff.the_first_hunks_of_many_hunks', { hunks: hunks.length })}</span></td></tr></tbody>}
    </table>
  </div>;
}
function FileHead({ f, children, onBack }: { f: GitFile; children?: ComponentChildren; onBack?: (() => void) | null }) {
  return <header class="diff-head">
    {onBack && <button type="button" class="icon-btn" aria-label={tx('git.file_head.back_to_the_file_list')} onClick={onBack}><Icon name="arrow-left" size={16} /></button>}
    <StatusLetter status={f.status} />
    <div class="diff-path">
      <b class="truncate">{baseName(f.path)}</b>
      <span class="mono truncate-start">{f.status === 'R' ? tx('git.file_head.renamed_path', { before: f.oldPath, after: f.path }) : dirName(f.path)}</span>
    </div>
    <Counts f={f} />
    {children}
  </header>;
}

// ---- what one agent changed -------------------------------------------------------------
// The files a worker has changed and not committed, and its commits. A file opens its diff under
// its row. An agent with a worktree of its own shows that worktree's files. An agent that writes in
// its team's worktree shows the files its task names.
/** Puts one commit in the Git view: its worktree, the History page, and the commit. A link to Git calls it. */
export function showCommit(s: State, project: Project, hash: string): void {
  const w = (s.worktrees || []).find((x) => (x.project === project.id || (x.kind === 'base' && x.repo === project.repo)) && x.commits.some((c) => c.hash === hash));
  if (w && !live.on) update((st) => { st.inspecting[project.id] = w.branch; st.gitUi[w.id] = { ...(st.gitUi[w.id] || {}), tab: 'history', commit: hash }; });
}
export function AgentChanges({ s, agent, taskFiles, project }: { s: State; agent: { id: Id; team: Id | null; project: Id }; taskFiles: string[]; project: Project }) {
  return s.server.agentMode
    ? <ServerAgentChanges key={agent.id} s={s} agent={agent} taskFiles={taskFiles} project={project} />
    : <SampleAgentChanges s={s} agent={agent} taskFiles={taskFiles} project={project} />;
}
type AgentChangesProps = Parameters<typeof AgentChanges>[0];

function ServerAgentChanges({ s, agent, taskFiles, project }: AgentChangesProps) {
  const offered = co.filesOffered() && co.gitOffered();
  const place = offered ? co.placeView({ projectId: project.id }) : undefined;
  const own = place?.checkouts.find((c) => c.agentId === agent.id);
  const shared = agent.team ? place?.checkouts.find((c) => c.kind === co.CheckoutKind.TEAM && agentOf(s, c.agentId)?.team === agent.team) : undefined;
  const checkout = own ?? shared;
  const tree = checkout ? serverWorktree(s, checkout, project.repo) : undefined;
  const key = tree?.serverKey;
  const online = checkout ? (machineOf(s, checkout.clientId)?.status ?? (checkout.online ? 'online' : 'offline')) === 'online' : false;
  useServerStatus(key, online);
  useEffect(() => { if (own && key) void co.loadHistory(key); }, [own?.agentId, key, online, tree?.head]);
  const files = tree?.files.filter((f) => own || taskFiles.includes(f.path)) ?? [];
  const status = place?.error || (tree?.offline ? tx('checkouts.not_connected') : tree?.gitError)
    || (place && (!place.loaded || (tree && !tree.ready)) ? tx('checkouts.reading') : undefined);
  const history = tree?.historyError || (own && !tree?.historyLoaded ? tx('checkouts.reading') : undefined);
  return <AgentChangeRows files={files} commits={own ? tree?.commits ?? [] : []} branch={tree?.branch} status={status} history={history}
    commitHref={(hash) => href(co.commitPath(placePath(project), key!, hash))} />;
}

function SampleAgentChanges({ s, agent, taskFiles, project }: AgentChangesProps) {
  const wts = s.worktrees.filter((w) => w.project === agent.project);
  const own = wts.find((w) => w.owner === agent.id && w.kind === 'agent');
  const shared = own ? undefined : wts.find((w) => w.kind === 'team' && w.team === agent.team);
  const files = own ? own.files : shared ? shared.files.filter((f) => taskFiles.includes(f.path)) : [];
  const seen = new Set<string>();
  const commits = wts.flatMap((w) => w.commits).filter((c) => c.author === agent.id && !seen.has(c.hash) && seen.add(c.hash)).sort((a, b) => b.ts - a.ts);
  return <AgentChangeRows files={files} commits={commits} branch={(own || shared)?.branch}
    commitHref={() => href(`${placePath(project)}/git`)} onCommit={(hash) => showCommit(s, project, hash)} />;
}

function AgentChangeRows({ files, commits, branch, status, history, commitHref, onCommit }: {
  files: GitFile[]; commits: GitCommit[]; branch?: string | undefined; status?: string | undefined; history?: string | undefined;
  commitHref: (hash: string) => string; onCommit?: (hash: string) => void;
}) {
  const now = useNow(60000); const [open, setOpen] = useState<Id | null>(null);
  const sum = (fs: GitFile[], k: 'add' | 'del') => fs.reduce((n, f) => n + (f[k] || 0), 0);
  return <>
    <div class="section-head">
      <h2>{tx('git.agent_changes.changed_not_committed')}</h2>
      <span class="count">{files.length}</span>
      {files.length > 0 && <span class="git-counts"><span class="success-text">+{sum(files, 'add')}</span><span class="error-text">−{sum(files, 'del')}</span></span>}
      <span class="grow" />
      {branch && <span class="muted mono agp-branch truncate-start">{branch}</span>}
    </div>
    {status && <p class="muted agp-none" role="status">{status}</p>}
    {files.length === 0 ? !status && <p class="muted agp-none" data-empty>{tx('git.agent_changes.no_changes')}</p>
    : <ul class="agp-changes">
      {files.map((f) => <li key={f.id} class={cx(open === f.id && 'open')}>
        <button type="button" aria-expanded={open === f.id} onClick={() => setOpen(open === f.id ? null : f.id)} title={f.path}>
          <Icon name="chevron-right" size={13} class="twist" />
          <StatusLetter status={f.status} />
          <span class={cx('name', f.status === 'D' && 'gone')}>{baseName(f.path)}</span>
          <span class="dir truncate-start">{f.status === 'R' ? `${f.oldPath} → ${f.path}` : dirName(f.path)}</span>
          <Counts f={f} />
        </button>
        {open === f.id && <div class="agp-diff"><Diff f={f} mode="unified" /></div>}
      </li>)}
    </ul>}
    <div class="section-head"><h2>{tx('git.agent_changes.commits')}</h2><span class="count">{commits.length}</span></div>
    {history && <p class="muted agp-none" role="status">{history}</p>}
    {commits.length === 0 ? !history && <p class="muted agp-none" data-empty>{tx('git.agent_changes.no_commits')}</p>
    : <ul class="agp-commits">
      {commits.map((c) => <li key={c.hash}>
        <a href={commitHref(c.hash)} onClick={onCommit ? () => onCommit(c.hash) : undefined}>
          <span class="subject truncate">{c.subject}</span>
          <span class="tag commit">{c.hash.slice(0, 7)}</span>
          {(!c.load || c.loaded) && <span class="git-counts"><span class="success-text">+{sum(c.files, 'add')}</span><span class="error-text">−{sum(c.files, 'del')}</span></span>}
          <span class="muted num when">{tx('git.agent_changes.ago', { ago: ago(c.ts, now) })}</span>
        </a>
      </li>)}
    </ul>}
  </>;
}

// ---- changes ----------------------------------------------------------------------
// The tip of Generate on a server names the model for Git messages, once the settings name one.
const serverGitModel = (): string | undefined => {
  const model = serviceSettings()?.settings.gitMessages;
  return model ? tx('git.changes.writes_the_message_with_git_model', { git_model: model.modelId }) : undefined;
};
function FileRow({ f, selected, onSelect, actions }: { f: GitFile; selected: boolean; onSelect: () => void; actions: ComponentChildren }) {
  return <li class={cx('git-file', selected && 'sel')}>
    <button type="button" class="git-file-main" aria-current={selected ? 'true' : undefined} onClick={onSelect} title={f.path}>
      <Icon name={f.kind === 'binary' ? 'image' : /\.(tsx?|css|json)$/.test(f.path) ? 'file-code' : 'file-text'} size={14} class="faint" />
      <span class={cx('name', f.status === 'D' && 'gone')}>{baseName(f.path)}</span>
      <span class="dir truncate-start">{dirName(f.path)}</span>
    </button>
    <span class="git-file-acts">{actions}</span>
    <StatusLetter status={f.status} />
  </li>;
}
interface ViewProps { s: State; w: Worktree; mode: DiffMode; phone: boolean }
function Changes({ s, w, mode, phone }: ViewProps) {
  const ui = s.gitUi[w.id] || {}; const setUi = (patch: GitView) => update((st) => { st.gitUi[w.id] = { ...(st.gitUi[w.id] || {}), ...patch }; });
  const staged = w.files.filter((f) => f.staged); const unstaged = w.files.filter((f) => !f.staged);
  const sel = byId(w.files, ui.file) || (phone ? null : unstaged[0] || staged[0]);
  const msg = ui.message || ''; const readOnly = w.kind === 'base';
  const can = staged.length > 0 && msg.trim().length > 0 && (live.on ? !w.files.some((f) => f.conflict) && w.ready
    : w.serverKey ? !w.files.some((f) => f.conflict) && !w.merge && !!w.ready && !w.busy : !w.merge);
  const commitNow = () => { if (!can) return; if (live.on) { doCommit(w.id, msg.trim()); return; }
    if (w.serverKey) {
      const n = staged.length;
      co.commitChanges(w.serverKey, msg.trim()).then(() => { setUi({ message: '', file: null }); act.toast(tx('git.do_commit.committed_count_files_to_the_worktree', { count: n })); }, failed);
      return;
    }
    doCommit(w.id, msg.trim()); setUi({ message: '', file: null }); };
  const stageFiles = (files: GitFile[], staged: boolean, all = false) => w.serverKey ? serverStage(w, files, staged, all) : stage(w.id, files.map((f) => f.id), staged, all);
  const discardFiles = (files: GitFile[], all: boolean) => w.serverKey ? serverDiscard(w, files, all) : discard(s, w, files);
  const [writing, setWriting] = useState(false);
  const generate = () => {
    if (live.on) return refuse();
    if (!staged.length || writing) return;
    // On a server, the model for Git messages writes one line from the staged changes.
    if (w.serverKey) {
      setWriting(true);
      generateCommitMessage(w.serverKey).then((message) => setUi({ message }), (e) => act.toast(reason(e), 'error')).finally(() => setWriting(false));
      return;
    }
    setWriting(true);
    act.sampleLater(() => {
      setWriting(false);
      setUi({ message: act.commitMessage(staged.map((f) => f.path)) });
    }, 900);
  };
  const why = w.merge && !live.on ? tx('git.changes.finish_or_abort_the_merge_first') : w.files.some((f) => f.conflict) ? tx('git.changes.resolve_the_conflicted_files_first') : !staged.length ? tx('git.changes.stage_a_file_first') : '';
  if (w.serverKey && !w.ready) return <div class="git-clean">
    <Empty title={w.gitError || tx('checkouts.reading')} icon={w.gitError ? 'triangle-alert' : 'loader-circle'} />
  </div>;
  if (!w.files.length) {
    return <div class="git-clean">
      <Empty title={tx('git.changes.nothing_to_commit')} icon="circle-check">
        <a class="link" href="#" onClick={(e) => { e.preventDefault(); if (live.on) return liveGit.selectGit(w.id, 'history'); setUi({ tab: 'history' }); }}>
          {tx('git.changes.open_the_history')}
        </a>
      </Empty>
    </div>;
  }
  const group = (title: string, files: GitFile[], isStaged: boolean) => files.length > 0 && <section class="git-group">
    <div class="section-head">
      <h3>{title}</h3>
      <span class="count">{files.length}</span>
      <span class="grow" />
      {!isStaged && <button type="button" class="icon-btn sm" aria-label={tx('git.changes.discard_all_changes')} data-tip={tx('git.changes.discard_all')} onClick={() => discardFiles(files, true)}>
        <Icon name="undo-2" size={14} />
      </button>}
      <button type="button" class="icon-btn sm" aria-label={isStaged ? tx('git.changes.unstage_all') : tx('git.changes.stage_all')} data-tip={isStaged ? tx('git.changes.unstage_all') : tx('git.changes.stage_all')} onClick={() => stageFiles(files, !isStaged, true)}>
        <Icon name={isStaged ? 'minus' : 'plus'} size={14} />
      </button>
    </div>
    <ul>
      {files.map((f) => <FileRow key={f.id} f={f} selected={sel?.id === f.id} onSelect={() => setUi({ file: f.id })} actions={<>
        {!isStaged && !f.untracked && <button type="button" class="icon-btn sm" aria-label={tx('git.changes.discard_changes_to_base_name', { base_name: String(baseName(f.path)) })} data-tip={tx('git.changes.discard')} onClick={() => discardFiles([f], false)}>
        <Icon name="undo-2" size={13} />
      </button>}
        <button type="button" class="icon-btn sm" aria-label={isStaged ? tx('git.changes.unstage_base_name', { base_name: String(baseName(f.path)) }) : tx('git.changes.stage_base_name', { base_name: String(baseName(f.path)) })} data-tip={isStaged ? tx('git.changes.unstage') : tx('git.changes.stage')} onClick={() => stageFiles([f], !isStaged)}>
          <Icon name={isStaged ? 'minus' : 'plus'} size={13} />
        </button>
      </>} />)}
    </ul>
  </section>;
  return <div class={cx('git-split', phone && sel && 'detail')}>
    {!phone && <ListResizer s={s} fallback={280} />}
    <div class="git-list">
      <form class="git-commit" onSubmit={(e) => { e.preventDefault(); commitNow(); }}>
        <textarea class="textarea" rows={2} placeholder={writing ? tx('git.changes.writing_the_message') : tx('git.changes.message_for_the_commit_on_base', { base_name: String(baseName(w.branch)) })} aria-label={tx('git.changes.commit_message')} value={msg} onInput={(e) => setUi({ message: (e.target as HTMLTextAreaElement).value })} onKeyDown={(e) => { if (e.key === 'Enter' && (e.metaKey || e.ctrlKey)) { e.preventDefault(); commitNow(); } }} />
        <div class="row">
          {/* The list under this line counts the staged files, so the line says only what blocks a commit. */}
          <span class="muted grow truncate" title={why}>{why}</span>
          {(!w.serverKey || settingsOffered()) && <button type="button" class="btn sm ghost" disabled={!staged.length || writing || !!w.merge || (!!w.serverKey && (readOnly || !!w.readOnly || !!w.busy))}
            data-tip={w.serverKey ? serverGitModel() : s.settings.gitModel ? tx('git.changes.writes_the_message_with_git_model', { git_model: s.settings.gitModel }) : tx('git.changes.writes_the_message_with_haiku_5')} onClick={generate}>
            <Icon name={writing ? 'loader-circle' : 'sparkles'} size={13} class={writing ? 'spin' : ''} />
            {tx('git.changes.generate')}
          </button>}
          <button type="submit" class="btn primary sm" disabled={!can}><Icon name="check" size={13} />{tx('git.changes.commit')}</button>
        </div>
      </form>
      <div class="git-groups">
        {group(tx('git.changes.staged'), staged, true)}
        {group(tx('git.changes.changes'), unstaged, false)}
      </div>
    </div>
    <div class="git-detail">
      {sel ? <>
        <FileHead f={sel} onBack={phone ? () => setUi({ file: null }) : null}>
          <button type="button" class="btn sm" onClick={() => stageFiles([sel], !sel.staged)}>
            {sel.staged ? tx('git.changes.unstage') : tx('git.changes.stage')}
          </button>
        </FileHead>
        <Diff f={sel} mode={mode} />
      </> : <div class="diff-note"><strong>{tx('git.changes.no_file_selected')}</strong></div>}
    </div>
  </div>;
}

// ---- history ----------------------------------------------------------------------
function Ref({ name, w }: { name: string; w: Worktree }) { return <span class={cx('git-ref', name === w.branch && 'head', /^v\d|^SP-/.test(name) && 'tag')}>
  <Icon name={/^v\d|^SP-/.test(name) ? 'pin' : 'git-branch'} size={10} />
  {name}
</span>; }
function History({ s, w, mode, phone, linked, clearLink }: ViewProps & { linked?: string | null; clearLink: () => void }) {
  const now = useNow(); const ui = s.gitUi[w.id] || {}; const setUi = (patch: GitView) => update((st) => { st.gitUi[w.id] = { ...(st.gitUi[w.id] || {}), ...patch }; });
  const detail = w.serverKey && linked ? co.checkoutView(w.serverKey).details.get(linked) : undefined;
  const commits = w.serverKey && detail?.reply?.commit && !w.commits.some((k) => k.hash === linked)
    ? [serverCommit(w.serverKey, detail.reply.commit), ...w.commits] : w.commits;
  const sel = commits.find((k) => k.hash === (linked || ui.commit)) || (!linked && !phone ? commits[0] : null);
  const [closed, setClosed] = useState<Record<Id, boolean>>({});
  // On a server the history and each commit are read when they are shown.
  useEffect(() => { if (w.serverKey && !w.historyLoaded) void co.loadHistory(w.serverKey); }, [w.serverKey, w.historyLoaded]);
  useEffect(() => {
    if (w.serverKey && linked) co.wantCommit(w.serverKey, linked);
    else sel?.load?.();
  }, [w.serverKey, linked, sel?.hash]);
  if (!linked && w.serverKey && (!w.historyLoaded || w.historyError) && !commits.length) return <div class="git-clean">
    <Empty title={w.historyError || tx('checkouts.reading')} icon={w.historyError ? 'triangle-alert' : 'loader-circle'} />
  </div>;
  if (!linked && !commits.length) return <div class="git-clean">
    <Empty title={tx('git.history.no_commits')} icon="history" />
  </div>;
  return <div class={cx('git-split history', phone && sel && 'detail')}>
    {!phone && <ListResizer s={s} fallback={340} />}
    <div class="git-list">
      <ol class="git-log">
    {commits.map((k, i) => <li key={k.hash}>
      <button type="button" class={cx('git-commit-row', sel?.hash === k.hash && 'sel', i >= w.ahead && w.kind !== 'base' && 'shared')} aria-current={sel?.hash === k.hash ? 'true' : undefined} onClick={() => {
        if (live.on) liveGit.selectGit(w.id, 'history', k.hash);
        else { setUi({ tab: 'history', commit: k.hash }); clearLink(); }
      }}>
        <span class={cx('node', k.merge && 'merge')} />
        <span class="subject"><span class="truncate">{k.subject}</span></span>
        <span class="meta">
          <Author s={s} id={k.author} />
          <span class="mono faint">{k.hash}</span>
          <span class="faint when">{ago(k.ts, now)}</span>
        </span>
        {k.refs.length > 0 && <span class="refs">{k.refs.map((r) => <Ref name={r} w={w} />)}</span>}
      </button>
    </li>)}
      </ol>
      {w.serverKey && w.moreHistory && <div class="row" style="padding:var(--space-2) var(--inset)">
        <button type="button" class="btn sm" disabled={w.historyReading} aria-busy={w.historyReading} onClick={() => void co.loadHistory(w.serverKey!, true)}>{tx('checkouts.history.older')}</button>
      </div>}
      {w.kind !== 'base' && <p class="git-hint">
        {w.ahead ? tx('git.history.the_first_count_commits_are_not', { count: w.ahead, parent: String(w.parent) }) : tx('git.history.every_commit_here_is_on_parent', { parent: String(w.parent) })}
      </p>}
    </div>
    <div class="git-detail">
    {detail?.error ? <div class="diff-note" role="alert">{detail.error}</div> : sel ? <>
        <header class="commit-head">
          {phone && <button type="button" class="icon-btn" aria-label={tx('git.history.back_to_the_history')} onClick={() => { setUi({ tab: 'history', commit: null }); clearLink(); }}>
            <Icon name="arrow-left" size={16} />
          </button>}
          <div class="col grow" style="min-width:0;gap:4px">
            <h2>{sel.subject}</h2>
            <div class="row commit-meta">
              <Author s={s} id={sel.author} />
              <span class="muted">{(ago(sel.ts, now) === 'now') ? tx('git.history.committed_just_now') : tx('git.history.committed_ago', { ago: ago(sel.ts, now) })}</span>
              <button type="button" class="tag copy" title={tx('git.history.copy_the_commit_hash')} onClick={() => { copyText(sel.hash).catch(() => {}); act.toast(tx('git.history.commit_hash_copied')); }}>
                {sel.hash}
                <Icon name="copy" size={10} />
              </button>
              <span class="muted">
                {sel.loaded ? tx('git.history.count_files', { count: sel.files.length }) : live.on || sel.load ? tx('git.history.loading_files') : tx('git.history.count_files', { count: sel.files.length })}
              </span>
            </div>
            {sel.body && <p class="muted" style="white-space:pre-wrap">{sel.body}</p>}
          </div>
        </header>
        <div class="commit-files">
          {sel.files.map((f) => <section class="commit-file" key={sel.hash + f.id}>
          <button type="button" class="commit-file-head" aria-expanded={!closed[f.id]} onClick={() => setClosed((x) => ({ ...x, [f.id]: !x[f.id] }))}>
            <Icon name="chevron-right" size={13} class="twist" />
            <StatusLetter status={f.status} />
            <span class="mono truncate-start">{f.path}</span>
            <span class="grow" />
            <Counts f={f} />
          </button>
          {!closed[f.id] && <Diff f={f} mode={mode} />}
        </section>)}
        </div>
      </> : <div class="diff-note"><strong>{tx(linked ? 'checkouts.reading' : 'git.history.no_commit_selected')}</strong></div>}
    </div>
  </div>;
}

// ---- conflicts --------------------------------------------------------------------
const CHOICES: [ConflictChoice, string][] = [['ours', tx('git.choices.use_ours')], ['theirs', tx('git.choices.use_theirs')], ['both', tx('git.choices.use_both')]];
function Pane({ title, sub, lines, tone, picked }: { title: string; sub: string; lines: string[]; tone: string; picked?: boolean }) {
  return <div class={cx('cf-pane', tone, picked && 'picked')}>
    <header><b>{title}</b><span class="mono truncate-start">{sub}</span></header>
    <pre>{lines.length ? lines.join('\n') : ' '}</pre>
  </div>;
}
const CHOICE_ON_SERVER: Record<ConflictChoice, co.ConflictChoice> = { ours: co.ConflictChoice.OURS, theirs: co.ConflictChoice.THEIRS, both: co.ConflictChoice.BOTH };
/** Reads what a server shows only when it is on the page. The read itself happens once. */
function Want({ load }: { load?: (() => void) | undefined }) { useEffect(() => { load?.(); }); return null; }
function Conflicts({ s, w, phone }: { s: State; w: Worktree; phone: boolean }) {
  const m = w.merge; const ui = s.gitUi[w.id] || {}; const setUi = (patch: GitView) => update((st) => { st.gitUi[w.id] = { ...(st.gitUi[w.id] || {}), ...patch }; });
  if (!m) return <div class="git-clean">
    <Empty title={tx('git.conflicts.no_conflicts')} icon="circle-check" />
  </div>;
  const sel = m.files.find((f) => f.id === ui.cfile) || (phone ? null : m.files.find((f) => !f.resolved) || m.files[0]);
  const blocks = (f: ConflictFile) => f.parts.filter((p) => p.id); const left = (f: ConflictFile) => blocks(f).filter((p) => !p.choice).length;
  const allDone = m.files.every((f) => f.resolved);
  return <div class={cx('git-split conflicts', phone && sel && 'detail')}>
    <div class="git-list">
      <div class="cf-summary">
        <div class="row" style="gap:6px"><Icon name="git-merge" size={14} class="warn-text" /><b>{tx('git.conflicts.merge_in_progress')}</b></div>
        <p>
          {<>{tx('git.conflicts.merging_from_into_branch', { from: <span class="mono">{m.from}</span>, branch: <span class="mono">{w.branch}</span> })}{" "}</>}
          {live.on || w.serverKey ? '' : tx('git.conflicts.who_started_it_ago_and_stopped', { count: m.files.length, who: who(s, m.by), ago: ago(m.startedAt!) })}
        </p>
        <div class="row" style="gap:6px">
          <button type="button" class="btn primary sm" disabled={!allDone} title={allDone ? '' : tx('git.conflicts.resolve_every_file_first')} onClick={() => w.serverKey ? co.finishMerge(w.serverKey, false).then(() => act.toast(tx('git.continue_merge.merge_finished')), failed) : continueMerge(w.id)}>
            {tx('git.conflicts.continue_merge')}
          </button>
          <button type="button" class="btn sm ghost" onClick={() => w.serverKey ? act.confirm({
            title: tx('git.abort_merge.abort_this_merge'), body: tx('git.abort_merge.branch_goes_back_to_how_it', { branch: w.branch, from: m.from }), action: tx('git.abort_merge.abort_merge'),
            onConfirm: () => co.finishMerge(w.serverKey!, true).then(() => act.toast(tx('git.abort_merge.merge_aborted')), failed),
          }) : abortMerge(s, w)}>{tx('git.conflicts.abort')}</button>
        </div>
      </div>
      <section class="git-group">
        <div class="section-head"><h3>{tx('git.conflicts.conflicted_files')}</h3><span class="count">{m.files.filter((f) => !f.resolved).length}</span></div>
        <ul>
          {m.files.map((f) => <li class={cx('git-file', sel?.id === f.id && 'sel')}>
          <button type="button" class="git-file-main" aria-current={sel?.id === f.id ? 'true' : undefined} onClick={() => setUi({ cfile: f.id })} title={f.path}>
            <Icon name={f.resolved ? 'circle-check' : 'triangle-alert'} size={14} class={f.resolved ? 'success-text' : 'warn-text'} />
            <span class="name">{baseName(f.path)}</span>
            <span class="dir truncate-start">{dirName(f.path)}</span>
          </button>
          <span class={cx('cf-left', f.resolved ? 'faint' : 'warn-text')}>
            {f.resolved ? tx('git.conflicts.resolved') : left(f) ? tx('git.conflicts.left', { left: left(f) }) : tx('git.conflicts.ready')}
          </span>
        </li>)}
        </ul>
      </section>
    </div>
    <div class="git-detail">
      {sel ? <>
        {!sel.resolved && <Want load={sel.load} />}
        <header class="diff-head">
          {phone && <button type="button" class="icon-btn" aria-label={tx('git.conflicts.back_to_the_conflicted_files')} onClick={() => setUi({ cfile: null })}>
            <Icon name="arrow-left" size={16} />
          </button>}
          <span class="git-st C" title={tx('git.conflicts.conflicted')}>{tx('git.conflicts.c')}</span>
          <div class="diff-path">
            <b class="truncate">{baseName(sel.path)}</b>
            <span class="mono truncate-start">{dirName(sel.path)}</span>
          </div>
          <span class="muted not-phone">
            {sel.resolved ? tx('git.conflicts.resolved') : left(sel) ? tx('git.conflicts.count_conflicts_left', { count: left(sel) }) : tx('git.conflicts.every_conflict_has_a_choice')}
          </span>
          {sel.resolved ? !w.serverKey && <button type="button" class="btn sm" onClick={() => markResolved(w.id, sel.id, false)}>{tx('git.conflicts.reopen')}</button>
            : <button type="button" class="btn sm primary" disabled={left(sel) > 0 || ((live.on || !!sel.load) && !sel.loaded) || !!w.busy} onClick={() => {
              if (live.on) return markResolved(w.id, sel.id);
              if (w.serverKey) { co.resolveConflict(w.serverKey, sel.path).then(() => act.toast(tx('git.conflicts.marked_resolved', { name: String(baseName(sel.path)) })), failed); return; }
              markResolved(w.id, sel.id); act.toast(tx('git.conflicts.marked_resolved', { name: String(baseName(sel.path)) })); }}>
              {tx('git.conflicts.mark_resolved')}
            </button>}
        </header>
        <div class="cf-body">
          {w.serverKey && !sel.resolved && (sel.conflictError || sel.tooLarge) && <div class="diff-note" role="status">
            <strong>{sel.conflictError || tx('checkouts.conflict.too_large')}</strong>
          </div>}
          {w.serverKey && !sel.resolved && !sel.loaded && <div class="diff-note" role="status">{tx('checkouts.reading')}</div>}
          {(() => { let n = 0; return sel.parts.map((p) => {
          if (!p.id) return <div class="cf-ctx">{p.ctx!.map((line, i) => <div><span class="ln">{p.start! + i}</span>{line || ' '}</div>)}</div>;
          n += 1; const result = p.choice === 'ours' ? p.ours : p.choice === 'theirs' ? p.theirs : p.choice === 'both' ? [...p.ours, ...p.theirs] : null;
          return <section class={cx('cf-block', p.choice && 'chosen')} key={p.id}>
            <header>
              <b>{tx('git.conflicts.conflict_n_of_sel', { n, sel: blocks(sel).length })}</b>
              {p.choice ? <span class="success-text row" style="gap:4px">
                <Icon name="check" size={12} />
                {{ ours: tx('git.conflicts.ours'), theirs: tx('git.conflicts.theirs'), both: tx('git.conflicts.both') }[p.choice]}
              </span> : <span class="warn-text">{tx('git.conflicts.unresolved')}</span>}
              <span class="grow" />
              <div class="seg">
                {CHOICES.map(([id, label]) => <button type="button" aria-pressed={p.choice === id} disabled={sel.resolved} onClick={() => { if (p.choice === id) return; if (w.serverKey) co.chooseBlock(w.serverKey, sel.path, p.hunk!, CHOICE_ON_SERVER[id]); else choose(w.id, sel.id, p.id, id); }}>
                {label}
              </button>)}
              </div>
            </header>
            {result ? <div class="cf-panes one"><Pane title={tx('git.conflicts.result')} sub={sel.path} lines={result} tone="result" /></div>
              : <div class="cf-panes">
                <Pane title={tx('git.conflicts.ours_2')} sub={w.branch} lines={p.ours} tone="ours" />
                <Pane title={tx('git.conflicts.base')} sub={tx('git.conflicts.common_ancestor')} lines={p.base} tone="base" />
                <Pane title={tx('git.conflicts.theirs_2')} sub={m.from} lines={p.theirs} tone="theirs" />
              </div>}
          </section>;
        }); })()}
        </div>
      </> : <div class="diff-note"><strong>{tx('git.conflicts.no_file_selected')}</strong></div>}
    </div>
  </div>;
}

// ---- integrate strip ---------------------------------------------------------------
const MERGE_WORDS: Partial<Record<ProjectMergeState, string>> = {
  [ProjectMergeState.WAITING_FOR_OWNER]: tx('repositories.merge.waiting'), [ProjectMergeState.MERGING]: tx('repositories.merge.merging'),
  [ProjectMergeState.REFUSED]: tx('repositories.merge.refused'), [ProjectMergeState.DECLINED]: tx('repositories.merge.declined'),
};
function ServerMergeDelivery({ merge }: { merge: ProjectMerge }) {
  const delivery = merge.delivery?.method;
  if (delivery?.case === 'github') {
    const pr = delivery.value;
    const a = <a class="link" href={pr.url} target="_blank" rel="noopener noreferrer">#{pr.number}</a>;
    return <>{tx('dialogs.merge_review.github_pull_request_a_state', { a, state: pr.state })}</>;
  }
  if (delivery?.case === 'localReason') return <>{delivery.value}</>;
  if (merge.deliveryPending) return <>{tx('dialogs.merge_review.preparing_github')}</>;
  return null;
}

// On a server: the project's merge as the server records it, the blockers of a team's integration, and an update from
// the parent branch.
function ServerIntegrate({ s, w, project, lead }: { s: State; w: Worktree; project: Project; lead: Worktree | undefined }) {
  const now = useNow();
  const teamId = w.kind === 'team' ? agentOf(s, w.owner)?.team ?? null : null;
  useEffect(() => { if (teamId) void co.checkIntegration(w.serverKey!, teamId); }, [teamId, w.serverKey, w.statusReads]);
  const parent = <span class="mono">{w.parent}</span>;
  const update = w.kind !== 'base' && (w.behind ?? 0) > 0 && <button type="button" class="btn sm" disabled={!!w.merge || !!w.busy} onClick={() => serverUpdate(w)}>{tx('git.integrate.update_from_base')}</button>;
  if (w.kind === 'base') return <div class="git-integrate">
    <Icon name="lock" size={14} class="faint" />
    <span class="muted">{tx('git.integrate.the_base_branch_work_reaches_it')}</span>
  </div>;
  if (w.kind === 'project') {
    const merge = projectRecord(project.id)?.merge;
    if (merge?.state === ProjectMergeState.MERGED) return <div class="git-integrate ok">
      <Icon name="git-merge" size={14} class="success-text" />
      <span class="grow">
        {tx('git.integrate.merged_into_parent', { b: (children) => <b>{children}</b>, parent: <span class="mono">{merge.target}</span> })}
        {merge.mergedAt ? (" " + tx('git.integrate.ago', { ago: ago(timestampMs(merge.mergedAt), now) })) : ''}
        {'. '}
        <ServerMergeDelivery merge={merge} />
        {merge.localSync && <> {merge.localSync}</>}
      </span>
      {merge.mergeCommit && <span class="tag commit">{merge.mergeCommit.slice(0, 7)}</span>}
    </div>;
    const word = merge && MERGE_WORDS[merge.state];
    const waiting = merge?.state === ProjectMergeState.WAITING_FOR_OWNER;
    return <div class={cx('git-integrate', waiting && 'warn')}>
      <Icon name="git-pull-request" size={14} class={waiting ? 'warn-text' : 'muted'} />
      <span class="grow">
        {word && <><b>{word}</b>{'. '}</>}
        {merge && <><ServerMergeDelivery merge={merge} />{' '}</>}
        {w.behind ? tx('git.integrate.count_commits_ahead_of_parent_and', { count: w.ahead, parent, behind: w.behind }) : tx('git.integrate.count_commits_ahead_of_parent_only', { count: w.ahead, parent })}
      </span>
      {update}
      {/* A merge that waits for the owner opens its review with the evidence that the server collects. */}
      {waiting && actions.actionsOffered() && <button type="button" class="btn sm primary"
        onClick={() => act.openDialog({ type: 'server-merge-review', projectId: project.id, branch: w.branch, target: merge.target, commits: w.ahead })}>
        {tx('git.integrate.open_merge_review')}
      </button>}
    </div>;
  }
  const line = !w.ahead && !w.behind ? tx('git.integrate.up_to_date_with_parent', { parent })
    : <>
      {w.ahead ? tx('git.integrate.count_commits_ahead_of', { count: w.ahead }) : tx('git.integrate.up_to_date_with')}
      {' '}
      {parent}
      {w.behind ? <>{" "}{tx('git.integrate.and_behind', { b: (children) => <b class="warn-text">{children}</b>, behind: w.behind })}</> : ''}
    </>;
  if (!teamId) return <div class="git-integrate">
    <Icon name="git-merge" size={14} class="muted" />
    <span class="grow">{line}</span>
    {update}
  </div>;
  const blockers = co.checkoutView(w.serverKey!).blockers ?? [];
  const block = w.merge ? tx('git.integrate.finish_the_merge_first') : !w.ahead ? tx('git.integrate.nothing_to_integrate') : blockers.length ? tx('checkouts.integrate.blocked') : '';
  return <div class={cx('git-integrate', blockers.length > 0 && !!w.ahead && 'warn')}>
    <Icon name="git-merge" size={14} class="muted" />
    <span class="grow col" style="gap:2px">
      <span>{line}</span>
      {!!w.ahead && blockers.length > 0 && <ul class="col" aria-label={tx('checkouts.integrate.blockers')} style="gap:2px">
        {blockers.map((b) => <li key={b} class="warn-text">{b}</li>)}
      </ul>}
    </span>
    {update}
    <button type="button" class="btn sm" disabled={!!block || !!w.busy} title={block} onClick={() => co.integrateTeam(w.serverKey!, teamId, lead?.serverKey).then((r) => act.toast(mergeWord(r)), failed)}>
      {tx('git.integrate.integrate_into_parent', { parent: w.parent })}
    </button>
  </div>;
}
// The review of a project's merge on a server: the newest full run on the branch's head, the newest product review, and
// the size of the change against the merge target. Approve sends the owner's approval.
function ServerMergeReview({ d, s }: { d: DialogState; s: State }) {
  const [ev, setEv] = useState<actions.GetMergeEvidenceResponse | null>(null);
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);
  const merge = projectRecord(d.projectId)?.merge;
  const publishedHead = merge?.publishedHead || '';
  const github = merge?.delivery?.method.case === 'github';
  const settled = merge?.state === ProjectMergeState.MERGED;
  useEffect(() => {
    const scope = captureSession();
    if (!scope) return undefined;
    let current = true;
    actions.getMergeEvidence(scope, d.projectId).then((x) => { if (current) { setEv(x); setError(''); } }, (e: unknown) => { if (current) setError(reason(e)); });
    return () => { current = false; };
  }, [d.projectId, publishedHead]);
  const run = ev?.fullRun; const review = ev?.review;
  const testsOk = !!run && run.state === actions.RunState.PASSED && !!ev?.fullRunOnHead;
  const reviewOk = !!review && review.verdict.toLowerCase() === 'pass';
  const evidence: MergeEvidence = {
    tests: run ? {
      ok: testsOk, text: '', value: actions.stateWord(run.state, run.tests),
      sub: ev!.fullRunOnHead ? tx('action_runs.merge.on_head', { commit: actions.shortCommit(run.commit) }) : tx('action_runs.merge.not_on_head', { commit: actions.shortCommit(run.commit) }),
    } : { ok: false, text: '', value: tx('action_runs.merge.no_full_run') },
    review: review ? { ok: reviewOk, text: '', value: tx('action_runs.merge.review_value', { verdict: review.verdict, grade: review.grade }), sub: tx('action_runs.merge.round', { round: review.round }) }
      : { ok: false, text: '', value: tx('workflow.checks.no_review') },
    commits: d.commits, files: ev?.files ?? 0, ...(ev && { add: Number(ev.added), del: Number(ev.deleted) }), conflicts: null,
  };
  const target = merge?.target || ev?.target || d.target; const branch = ev?.branch || d.branch;
  const approve = async () => {
    const scope = captureSession();
    if (!scope || busy) return;
    setBusy(true); setError('');
    try {
      const saved = await approveMerge(scope, d.projectId, github ? ev?.head : undefined);
      if (!scope.isCurrent()) return;
      if (!github && saved?.merge?.delivery?.method.case !== 'github') {
        act.closeDialog();
        act.toast(tx('repositories.page.merge_approved'));
      }
    } catch (e) {
      if (scope.isCurrent()) setError(reason(e));
    } finally {
      setBusy(false);
    }
  };
  const ok = testsOk && reviewOk;
  const pending = merge?.deliveryPending;
  const evidenceUpdating = github && !!publishedHead && (ev?.head !== publishedHead || ev.target !== target);
  return <Dialog title={tx('action_runs.merge.title', { branch, target })} size="wide" onClose={act.closeDialog} foot={<>
    {!settled && <span class="why">{tx('dialogs.merge_review.only_you_can_merge_into_target', { target })}</span>}
    <button type="button" class="btn" onClick={act.closeDialog}>{tx(settled ? 'dialogs.merge_review.close' : 'dialogs.merge_review.cancel')}</button>
    {!settled && <button type="button" class={cx('btn', ok && 'primary')} disabled={busy || !ev || pending || evidenceUpdating} onClick={() => void approve()}>
      {ok ? tx('dialogs.merge_review.approve_and_merge') : tx('dialogs.merge_review.approve_without_evidence')}
    </button>}
  </>}>
    {merge && (merge.delivery || pending) && <p class="mg-brief"><ServerMergeDelivery merge={merge} /></p>}
    {merge?.localSync && <p class="mg-brief">{merge.localSync}</p>}
    {merge?.deliveryError && <p class="error-text" role="alert">{merge.deliveryError}</p>}
    <div aria-busy={(!ev && !error) || pending || evidenceUpdating}>
      {ev && <MergeFacts s={s} r={{ evidence, source: branch, target }} />}
    </div>
    {run?.tests && run.tests.failures.length > 0 && <ul class="col" aria-label={tx('action_runs.failed_tests')} style="gap:2px">
      {run.tests.failures.map((f, n) => <li key={n} class="error-text truncate" title={f.message}>{f.file ? `${f.file} · ${f.name}` : f.name}</li>)}
    </ul>}
    {run && <a class="link" href={href(`/p/${d.projectId}/actions?run=${encodeURIComponent(run.id)}`)} onClick={act.closeDialog}>{tx('workflow.result.runs')}</a>}
    {error && <p class="error-text" role="alert">{error}</p>}
  </Dialog>;
}
registerDialog('server-merge-review', ServerMergeReview);
function Integrate({ s, w, project, lead }: { s: State; w: Worktree; project: Project; lead?: Worktree | undefined }) {
  if (w.serverKey) return <ServerIntegrate s={s} w={w} project={project} lead={lead} />;
  return <SampleIntegrate s={s} w={w} project={project} />;
}
function SampleIntegrate({ s, w, project }: { s: State; w: Worktree; project: Project }) {
  const now = useNow();
  if (w.kind === 'base') return <div class="git-integrate">
    <Icon name="lock" size={14} class="faint" />
    <span class="muted">{tx('git.integrate.the_base_branch_work_reaches_it')}</span>
  </div>;
  const parent = <span class="mono">{w.parent}</span>;
  const dirty = w.files.length > 0;
  if (w.kind === 'project') {
    const req = live.on ? w.review : s.requests.find((x) => x.kind === 'merge' && x.project === project.id && x.source === w.branch);
    if (project.merged || w.merged) {
      return <div class="git-integrate ok">
        <Icon name="git-merge" size={14} class="success-text" />
        <span>
          {tx('git.integrate.merged_into_parent', { b: (children) => <b>{children}</b>, parent })}
          {w.merged ? (" " + tx('git.integrate.ago', { ago: ago(w.merged, now) })) : req?.answeredAt ? (ago(req.answeredAt, now) === 'now') ? (" " + tx('git.integrate.just_now')) : (" " + tx('git.integrate.ago', { ago: ago(req.answeredAt, now) })) : ''}
          {'. '}
          {req?.delivery?.mode === 'github' && <>
        <a class="link" href={req.delivery.url} target="_blank" rel="noopener noreferrer">#{req.delivery.number}</a>
        {' · '}
        {req.delivery.state}
        {'. '}
      </>}
          {req?.localSync || tx('git.integrate.the_branch_can_be_deleted')}
        </span>
      </div>;
    }
    const open = req && req.status === 'open';
    return <div class={cx('git-integrate', open && 'warn')}>
      <Icon name="git-pull-request" size={14} class={open ? 'warn-text' : 'muted'} />
      <span class="grow">
        {req?.delivery && (req.delivery.mode === 'github' ? <>
        {<>{tx('git.integrate.github_a_state', { a: <a class="link" href={req.delivery.url} target="_blank" rel="noopener noreferrer">#{req.delivery.number}</a>, state: req.delivery.state })}{" "}</>}
      </> : req.delivery.reason + ' ')}
        {' '}
        {open ? <>{<>{tx('git.integrate.awaiting_merge', { b: (children) => <b>{children}</b> })}{" "}</>}{tx('git.integrate.count_commits_ahead_of_parent', { count: w.ahead, parent })}</> : <>{w.behind ? tx('git.integrate.count_commits_ahead_of_parent_and', { count: w.ahead, parent, behind: w.behind }) : tx('git.integrate.count_commits_ahead_of_parent_only', { count: w.ahead, parent })}</>}
      </span>
      {w.behind! > 0 && <button type="button" class="btn sm" onClick={() => updateFromBase(w.id)}>{tx('git.integrate.update_from_base')}</button>}
      <button type="button" class={cx('btn sm', open && 'primary')} disabled={!w.ahead} onClick={() => openReview(s, w, project)}>
        {tx('git.integrate.open_merge_review')}
      </button>
    </div>;
  }
  const block = w.merge ? tx('git.integrate.finish_the_merge_first') : dirty ? tx('git.integrate.commit_or_discard_the_changes_first') : w.behind ? tx('git.integrate.update_from_the_base_first') : !w.ahead ? tx('git.integrate.nothing_to_integrate') : '';
  return <div class="git-integrate">
    <Icon name="git-merge" size={14} class="muted" />
    <span class="grow">
      {!w.ahead && !w.behind ? <>{w.integratedAt ? tx('git.integrate.up_to_date_with_parent_integrated', { parent }) : tx('git.integrate.up_to_date_with_parent', { parent })}</>
      : <>
        {w.ahead ? tx('git.integrate.count_commits_ahead_of', { count: w.ahead }) : tx('git.integrate.up_to_date_with')}
        {' '}
        {parent}
        {w.behind ? <>{<>{" "}{tx('git.integrate.and_behind', { b: (children) => <b class="warn-text">{children}</b>, behind: w.behind })}</>}</> : ''}
      </>}
    </span>
    {w.behind! > 0 && <button type="button" class="btn sm" disabled={!!w.merge} onClick={() => updateFromBase(w.id)}>{tx('git.integrate.update_from_base')}</button>}
    <button type="button" class="btn sm" disabled={!!block} title={block} onClick={() => integrate(w.id)}>{tx('git.integrate.integrate_into_parent', { parent: w.parent })}</button>
  </div>;
}

// ---- the server's checkouts ------------------------------------------------------------
// The Git view draws a checkout of a server with the records it draws for the sample. They are made again from what
// the server answered at each drawing.
const KIND_OF: Record<number, string> = { [co.CheckoutKind.MAIN]: 'base', [co.CheckoutKind.PROJECT]: 'project', [co.CheckoutKind.TEAM]: 'team', [co.CheckoutKind.WORKER]: 'agent' };
const CHOICE_OF: Partial<Record<co.ConflictChoice, ConflictChoice>> = { [co.ConflictChoice.OURS]: 'ours', [co.ConflictChoice.THEIRS]: 'theirs', [co.ConflictChoice.BOTH]: 'both' };
// Git's letters: an untracked file shows as added, and an unmerged one as conflicted.
const letter = (x: string) => x === '?' ? 'A' : x === 'U' ? 'C' : x.trim() || 'M';
function serverDiff(key: string, path: string, side: co.DiffSide, commit?: string): Partial<GitFile> {
  const d = co.checkoutView(key).diffs.get(co.diffKey(path, side, commit));
  return {
    load: () => co.wantDiff(key, path, side, commit), loaded: !!d?.loaded, hunks: d?.hunks ?? null,
    ...(d?.error && { diffError: d.error }), ...(d?.large ? { kind: 'large' } : d?.binary ? { kind: 'binary' } : {}),
  };
}
function serverChange(c: { path: string; oldPath?: string | undefined; binary: boolean; added?: number | undefined; deleted?: number | undefined }) {
  return { path: c.path, ...(c.oldPath !== undefined && { oldPath: c.oldPath }), kind: c.binary ? 'binary' : 'text', add: c.added ?? null, del: c.deleted ?? null };
}
function serverCommit(key: string, commit: co.GitCommitInfo): GitCommit {
  const detail = co.checkoutView(key).details.get(commit.hash);
  const reply = detail?.reply;
  const body = reply?.body.replace(/\r/g, '').split('\n').slice(reply.body.startsWith(commit.subject) ? 1 : 0).join('\n').trim();
  return {
    hash: commit.hash, subject: commit.subject, author: commit.authorName, ts: co.commitTime(commit), refs: commit.refs, merge: commit.parents.length > 1,
    loaded: !!detail?.loaded, load: () => co.wantCommit(key, commit.hash), ...(body && { body }),
    files: (reply?.files ?? []).map((f) => ({ ...serverChange(f), id: 'c:' + f.path, status: letter(f.index.trim() ? f.index : f.worktree), staged: false, ...serverDiff(key, f.path, co.DiffSide.COMMIT, commit.hash) })),
  };
}
function conflictFile(key: string, path: string, resolved: boolean): ConflictFile {
  const view = co.checkoutView(key).conflicts.get(path); const reply = view?.reply;
  const parts: ConflictPart[] = []; let line = 1; let block = 0;
  for (const p of reply?.parts ?? []) {
    if (p.part.case === 'agreed') { parts.push({ start: line, ctx: p.part.value.lines }); line += p.part.value.lines.length; }
    else if (p.part.case === 'block') {
      const i = block++; const b = p.part.value;
      parts.push({ id: 'b' + i, hunk: i, choice: CHOICE_OF[view!.choices[i] ?? co.ConflictChoice.UNSPECIFIED] ?? null, ours: b.ours, base: b.base, theirs: b.theirs });
      line += b.ours.length;
    }
  }
  return { id: path, path, resolved, parts, loaded: resolved || !!view?.loaded, load: () => co.wantConflict(key, path), tooLarge: !!reply?.tooLarge, ...(view?.error && { conflictError: view.error }) };
}
/** One checkout of a server as the Git view draws it. */
export function serverWorktree(s: State, c: co.Checkout, repo: Id): Worktree {
  const key = co.refKey(c.ref); const v = co.checkoutView(key); const st = v.status;
  const conflicted = new Set(st?.merge?.conflicted ?? []);
  const files: GitFile[] = [];
  for (const ch of st?.changes ?? []) {
    const common = serverChange(ch);
    if (conflicted.has(ch.path)) { files.push({ ...common, id: 'u:' + ch.path, status: 'C', staged: false, conflict: true, ...serverDiff(key, ch.path, co.DiffSide.UNSTAGED) }); continue; }
    if (ch.index !== ' ' && ch.index !== '?') files.push({ ...common, id: 's:' + ch.path, status: letter(ch.index), staged: true, ...serverDiff(key, ch.path, co.DiffSide.STAGED) });
    if (ch.worktree !== ' ') files.push({ ...common, id: 'u:' + ch.path, status: letter(ch.worktree), staged: false, untracked: ch.worktree === '?', ...serverDiff(key, ch.path, co.DiffSide.UNSTAGED) });
  }
  const commits = v.commits.map((commit) => serverCommit(key, commit));
  const merge: MergeState | null = v.merge ? { from: v.merge.from, by: null, startedAt: null, files: v.merge.paths.map((path) => conflictFile(key, path, !conflicted.has(path))) } : null;
  const m = machineOf(s, c.clientId);
  const online = (m ? m.status === 'online' : c.online) && !v.offline;
  return {
    id: key, serverKey: key, repo, kind: KIND_OF[c.kind] ?? 'agent', branch: st?.branch ?? c.branch ?? c.label, parent: c.parentRef ?? null,
    machine: c.clientId, machineName: m?.name || c.clientName, folder: '', files, commits, ahead: st?.ahead ?? 0, behind: st?.behind ?? null, merge,
    owner: c.agentId ?? null, team: c.agentId ? agentOf(s, c.agentId)?.team ?? null : null, project: c.projectId || null,
    ready: !!st, truncated: !!st?.truncated, head: st?.head ?? '', gitError: v.statusError || null, offline: !online, busy: v.busy, readOnly: c.readOnly,
    historyLoaded: v.historyLoaded, historyReading: !!v.historyRead, moreHistory: v.more, historyError: v.historyError, statusReads: v.statusReads,
  };
}

// The view polls a server's status while it is shown, because agents change their checkouts all the time.
const STATUS_EVERY = 15_000;
function useServerStatus(key: string | undefined, online: boolean) {
  useEffect(() => {
    if (!key) return undefined;
    void co.loadStatus(key);
    const timer = setInterval(() => { if (document.visibilityState === 'visible') void co.loadStatus(key); }, STATUS_EVERY);
    return () => clearInterval(timer);
  }, [key, online]);
}

// ---- the tab ----------------------------------------------------------------------
const KIND_WORD: Record<string, string> = { base: tx('git.kind_word.base'), project: tx('git.kind_word.project'), team: tx('git.kind_word.team'), agent: tx('git.kind_word.agent') };

const REMOTE_ACTIONS = [
  [co.GitRemoteOperation.FETCH, 'git.remote.fetch'],
  [co.GitRemoteOperation.PULL, 'git.remote.pull'],
  [co.GitRemoteOperation.PUSH, 'git.remote.push'],
] as const;
const REMOTE_OUTCOMES = {
  [co.GitRemoteState.UNSPECIFIED]: 'git.remote.unknown',
  [co.GitRemoteState.SUCCEEDED]: 'git.remote.succeeded',
  [co.GitRemoteState.UP_TO_DATE]: 'git.remote.up_to_date',
  [co.GitRemoteState.NO_UPSTREAM]: 'git.remote.no_upstream',
  [co.GitRemoteState.CHANGED]: 'git.remote.changed',
  [co.GitRemoteState.DIRTY]: 'git.remote.dirty',
  [co.GitRemoteState.BUSY]: 'git.remote.busy',
  [co.GitRemoteState.DIVERGED]: 'git.remote.diverged',
  [co.GitRemoteState.FAILED]: 'git.remote.failed',
  [co.GitRemoteState.UNKNOWN]: 'git.remote.unknown',
  [co.GitRemoteState.PROTECTED]: 'git.remote.protected',
  [co.GitRemoteState.UNSUPPORTED]: 'git.remote.unsupported',
  [co.GitRemoteState.PENDING]: 'git.remote.pending',
} as const satisfies Record<co.GitRemoteState, string>;

function GitRemoteControls({ checkout, offline, writable }: { checkout: string; offline: boolean; writable: boolean }) {
  const view = co.checkoutView(checkout);
  const { status, remote, refreshing } = view;
  const awaiting = !!remote && co.awaitingGitRemote(remote.state);
  const upstream = status?.branch && status.head && status.upstream?.remote && status.upstream.ref ? status.upstream : undefined;
  const shownUpstream = awaiting ? remote.body.upstream : upstream;
  const active = REMOTE_ACTIONS.find(([operation]) => operation === remote?.body.operation);
  const refused = remote && ![co.GitRemoteState.SUCCEEDED, co.GitRemoteState.UP_TO_DATE, co.GitRemoteState.PENDING].includes(remote.state);
  return <div class="git-integrate" style={{ flexWrap: 'wrap' }} aria-busy={refreshing || view.busy}>
    <button type="button" class="btn sm" disabled={refreshing} onClick={() => void co.refreshGit(checkout)}>{tx('git.git_tab.refresh_git')}</button>
    {writable && REMOTE_ACTIONS.map(([operation, label]) =>
      <button key={operation} type="button" class="btn sm" disabled={refreshing || offline || !upstream || !!view.statusError || awaiting}
        onClick={() => { if (status) co.operateGitRemote(checkout, operation, status); }}>{tx(label)}</button>)}
    {writable && status && (shownUpstream
      ? <span class="mono">{shownUpstream.remote} · {shownUpstream.ref}</span>
      : <span role="status">{tx('git.remote.no_upstream')}</span>)}
    {writable && awaiting && <button type="button" class="btn sm" disabled={refreshing || offline} onClick={() => co.checkGitRemote(checkout)}>{tx('git.remote.check_result')}</button>}
    {refreshing && <span role="status">{tx('git.remote.refreshing')}</span>}
    {remote && active && <span role={refused ? 'alert' : 'status'} class={refused ? 'warn-text' : undefined}>
      {tx(active[1])} · {awaiting || !remote.error ? tx(REMOTE_OUTCOMES[remote.state]) : remote.error}
      {awaiting && remote.error ? ' ' + remote.error : ''}
    </span>}
    {view.historyError && <span role="alert" class="warn-text">{view.historyError}</span>}
  </div>;
}

/** A server's Git view names its place: a project's checkouts, or a repository's main checkout. */
export function GitTab({ s, project, place }: { s: State; project: Project; place?: co.Place | undefined }) {
  useEffect(() => liveGit.openScreen('git', project.id), [project.id]);
  const phone = useMedia('(max-width: 860px)');
  const route = useRoute();
  const linkedCheckout = place ? route.query.get('checkout') : null;
  const linkedCommit = place ? route.query.get('commit') : null;
  const [modePref, setModePref] = useState(() => persist<DiffMode>('gitDiffMode', 'unified'));
  const setMode = (m: DiffMode) => { setModePref(m); remember('gitDiffMode', m); };
  const mode = phone ? 'unified' : modePref;
  const server = place && co.placeView(place);
  const all = server ? co.ordered(server.checkouts).map((c) => serverWorktree(s, c, project.repo))
    : (s.worktrees || []).filter((w) => w.project === project.id || (w.kind === 'base' && w.repo === project.repo));
  // A repository's own Git view is its main checkout, which is the base worktree.
  const mine = server || isMain(project) ? all : all.filter((w) => w.kind !== 'base');
  const order: Record<string, number> = { project: 0, team: 1, agent: 2, base: 3 };
  const list = server ? all : [...all].sort((a, b) => order[a.kind] - order[b.kind]);
  // Files and Git share the chosen checkout of a place.
  const chosen = place && (linkedCheckout || s.inspecting[co.placeKey(place)]);
  const w = place ? list.find((x) => x.id === chosen) || (linkedCheckout ? undefined : list[0])
    : list.find((x) => x.branch === s.inspecting[project.id]) || list.find((x) => x.branch === project.branch) || list[0];
  useServerStatus(w?.serverKey, !!w && machineOf(s, w.machine)?.status === 'online');
  if (!mine.length || !w) {
    return <div class="git">
      <div class="git-clean">
        {server && (!server.loaded || server.error) ? <Empty title={server.error || tx('checkouts.reading')} icon={server.error ? 'triangle-alert' : 'loader-circle'} />
          : <Empty title={tx(linkedCheckout ? 'checkouts.not_found' : 'git.git_tab.no_worktrees')} icon="git-branch">
            <a class="link" href={`#/p/${project.id}/status`}>{tx('git.git_tab.project_status')}</a>
          </Empty>}
      </div>
    </div>;
  }
  const ui = s.gitUi[w.id] || {}; const tab = linkedCommit ? 'history' : ui.tab || (w.merge ? 'conflicts' : 'changes');
  const clearLink = () => {
    if (linkedCommit) swap(route.path + (linkedCheckout ? '?' + new URLSearchParams({ checkout: linkedCheckout }) : ''));
  };
  const setTab = (t: GitTabName) => {
    if (live.on) { liveGit.selectGit(w.id, t); return; }
    update((st) => { st.gitUi[w.id] = { ...(st.gitUi[w.id] || {}), tab: t, ...(linkedCommit && t === 'history' ? { commit: linkedCommit } : {}) }; });
    clearLink();
  };
  const pick = (x: Worktree) => {
    if (live.on) { liveGit.selectGit(x.id); return; }
    if (!place) { update((st) => { st.inspecting[project.id] = x.branch; }); return; }
    update((st) => { st.inspecting[co.placeKey(place)] = x.id; });
    if (linkedCheckout || linkedCommit) swap(route.path);
  };
  const conflictCount = w.merge ? w.merge.files.filter((f) => !f.resolved).length : 0;
  const owner = agentOf(s, w.owner);
  return <fieldset class="git" disabled={live.on && (liveGit.busy('git') || liveGit.busy('git-plan')) || !!w.busy} aria-busy={live.on && liveGit.busy('git') || !!w.busy} style="border:0;padding:0;margin:0;min-width:0">
    <div class="git-bar">
      <Back path={`${placePath(project)}/git`} />
      <Menu class="git-pick" width={400} label={tx('git.git_tab.choose_a_worktree')} header={<div class="menu-label">{tx('git.git_tab.worktrees_of_name', { name: project.name })}</div>} trigger={<>
          <Icon name="git-branch" size={14} />
          <b class="mono truncate-start">{w.branch}</b>
          <Icon name="chevrons-up-down" size={12} class="faint" />
        </>} items={list.map((x) => ({
          label: <span class="mono">{x.branch}</span>, checked: x.id === w.id, onSelect: () => pick(x),
          sub: <span class="git-pick-sub">
            {x.merge ? <span class="warn-text">{tx('git.git_tab.conflict')}</span> : x.files.length ? <span>{tx('git.git_tab.files_changed', { files: x.files.length })}</span> : null}
            <span>{KIND_WORD[x.kind]}</span>
            {x.serverKey && <span>{x.machineName}</span>}
          </span>,
        }))} />
      <span class="git-owner not-phone">
        {owner ? <Avatar agent={owner} s={s} size="sm" /> : <Icon name="lock" size={13} class="faint" />}
        <span class="truncate">{ownerText(s, w)}</span>
        <span class="faint truncate">{tx('git.git_tab.on_name', { name: w.machineName ?? machineOf(s, w.machine)?.name })}</span>
      </span>
      <AheadBehind w={w} />
      {live.on && <>
        <button type="button" class="btn sm" onClick={() => liveGit.refreshGit(project.id)}>{tx('git.git_tab.refresh_git')}</button>
        {['fetch', 'pull', 'push'].map((op) => <button type="button" class="btn sm" onClick={() => liveGit.syncGit(w.id, op)}>{op[0].toUpperCase() + op.slice(1)}</button>)}
        {liveGit.busy('git') && <span role="status">{tx('git.git_tab.working')}</span>}
      </>}
      {live.on && w.truncated && <span role="alert">{tx('git.git_tab.the_change_list_is_incomplete')}</span>}
      {w.stale && <span role="alert">{tx('git.git_tab.this_worktree_could_not_be_refreshed')}</span>}
      {w.serverKey && w.offline && <span role="status" class="warn-text">{tx('checkouts.not_connected')}</span>}
      {w.serverKey && !w.offline && w.ready && w.gitError && <span role="alert" class="warn-text">{w.gitError}</span>}
      {w.serverKey && w.truncated && <span role="alert">{tx('git.git_tab.the_change_list_is_incomplete')}</span>}
      <span class="grow" />
      <div class="seg" role="tablist" aria-label={tx('git.git_tab.git_views')}>
        <button type="button" aria-pressed={tab === 'changes'} onClick={() => setTab('changes')}>
          {(w.files.length > 0) ? tx('git.git_tab.changes_files', { files: <span class="count">{w.files.length}</span> }) : tx('git.git_tab.changes')}
        </button>
        <button type="button" aria-pressed={tab === 'history'} onClick={() => setTab('history')}>{tx('git.git_tab.history')}</button>
        {(w.merge || tab === 'conflicts') && <button type="button" aria-pressed={tab === 'conflicts'} onClick={() => setTab('conflicts')}>
          {(conflictCount > 0) ? tx('git.git_tab.conflicts_conflict_count', { conflict_count: <span class="count warn">{conflictCount}</span> }) : tx('git.git_tab.conflicts')}
        </button>}
      </div>
      {tab !== 'conflicts' && <div class="seg not-phone" aria-label={tx('git.git_tab.diff_layout')}>
        <button type="button" aria-pressed={mode === 'unified'} onClick={() => setMode('unified')}>
          <Icon name="rows-2" size={13} />
          {tx('git.git_tab.unified')}
        </button>
        <button type="button" aria-pressed={mode === 'split'} onClick={() => setMode('split')}>
          <Icon name="columns-2" size={13} />
          {tx('git.git_tab.split')}
        </button>
      </div>}
    </div>
    {w.serverKey && <GitRemoteControls checkout={w.serverKey} offline={!!w.offline} writable={w.kind !== 'base' && !w.readOnly} />}
    <Integrate s={s} w={w} project={project} lead={list.find((x) => x.kind === 'project')} />
    {w.merge && tab !== 'conflicts' && <div class="git-integrate warn">
      <Icon name="triangle-alert" size={14} class="warn-text" />
      <span class="grow">
        <b>{tx('git.git_tab.a_merge_stopped_on_count_conflicted', { count: conflictCount || w.merge.files.length })}</b>
        {(" " + tx('git.git_tab.commits_wait_until_it_is_finished'))}
      </span>
      <button type="button" class="btn sm warn" onClick={() => setTab('conflicts')}>{tx('git.git_tab.resolve_conflicts')}</button>
    </div>}
    {tab === 'changes' ? <Changes key={w.id} s={s} w={w} mode={mode} phone={phone} />
      : tab === 'history' ? <History key={w.id} s={s} w={w} mode={mode} phone={phone} linked={linkedCommit} clearLink={clearLink} />
      : <Conflicts key={w.id} s={s} w={w} phone={phone} />}
  </fieldset>;
}
