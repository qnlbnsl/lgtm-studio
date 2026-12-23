import { copyText } from '../secure-context';
// The project's Git tab: worktrees, changes, diffs, commits, history, conflicts and integration.
// Standalone mode uses sample data. Live actions run through the authenticated engine.
import { useState, useEffect } from 'preact/hooks';
import { Icon, cx, update, ago, useNow, persist, remember, useMedia, href, swap, useRoute } from '../lib';
import { byId, agentOf, teamOf, teamName, machineOf, placePath } from '../data';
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
  serverKey: string; machineName?: string; offline?: boolean; busy?: boolean; readOnly?: boolean;
  historyLoaded?: boolean; historyReading?: boolean; moreHistory?: boolean; historyError?: string; statusReads?: number;
}
export type GitTabName = 'changes' | 'history' | 'conflicts';
/** What the Git tab shows for one worktree: the view, the open file or commit, and the draft message. */
export interface GitView { tab?: GitTabName; file?: Id | null; commit?: string | null; cfile?: Id | null; message?: string }
export type GitUi = Record<Id, GitView>;
type DiffMode = 'unified' | 'split';

// ---- sample diffs ---------------------------------------------------------------

// ---- parsing ---------------------------------------------------------------------

// ---- helpers ----------------------------------------------------------------------
const STATUS: Record<string, string> = { M: tx('git.status.m'), A: tx('git.status.a'), D: tx('git.status.d'), R: tx('git.status.r') };
const baseName = (p: string) => p.split('/').pop();
const dirName = (p: string) => p.split('/').slice(0, -1).join('/');
function who(s: State, id: Id | null | undefined): string { return id === 'owner' ? tx('git.changes.you') : agentOf(s, id)?.name || (id || ''); }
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

// ---- the server's actions -------------------------------------------------------------
// On a server each action is a call to the checkout's machine. Its answer reads the status again, and a refusal shows
// its sentence.
const failed = (error: unknown) => act.toast(co.failure(error), 'error');
function serverStage(w: Worktree, files: GitFile[], staged: boolean, all = false) {
  const paths = all ? [] : files.flatMap((f) => !staged && f.status === 'R' && f.oldPath ? [f.path, f.oldPath] : [f.path]);
  co.stageFiles(w.serverKey, paths, all, !staged).catch(failed);
}
function serverDiscard(w: Worktree, files: GitFile[], all: boolean) {
  act.confirm({
    title: files.length === 1 ? tx('git.discard.discard_changes_to_base_name', { base_name: String(baseName(files[0].path)) }) : tx('git.discard.discard_files_changed_files', { files: files.length }),
    body: tx('git.discard.the_files_in_branch_go_back', { branch: w.branch }),
    lost: files.slice(0, 6).map((f) => f.path), action: tx('git.changes.discard'),
    onConfirm: () => co.discardChanges(w.serverKey, all ? [] : files.map((f) => f.path), all)
      .then(() => act.toast(files.length === 1 ? tx('git.discard.changes_discarded') : tx('git.discard.files_discarded', { count: files.length })), failed),
  });
}
function serverUpdate(w: Worktree) {
  co.updateFromBase(w.serverKey).then((result) => act.toast(mergeWord(result)), failed);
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
  // On a server a patch is read when its file is shown.
  useEffect(() => { if (f.load && !f.loaded) f.load(); });
  if ((f.load) && !f.loaded) return <div class="diff-note" role="status">{tx('git.diff.loading_diff')}</div>;
  if ((f.load) && f.diffError) return <div class="diff-note" role="status">{f.diffError}</div>;
  if (f.kind === 'large') {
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
  const hunks = f.hunks!;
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
export function AgentChanges({ s, agent, taskFiles, project }: { s: State; agent: { id: Id; team: Id | null; project: Id }; taskFiles: string[]; project: Project }) {
  return <ServerAgentChanges key={agent.id} s={s} agent={agent} taskFiles={taskFiles} project={project} />;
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
  const online = checkout ? (machineOf(s, checkout.runnerId)?.status ?? (checkout.online ? 'online' : 'offline')) === 'online' : false;
  useServerStatus(key, online);
  useEffect(() => { if (own && key) void co.loadHistory(key); }, [own?.agentId, key, online, tree?.head]);
  const files = tree?.files.filter((f) => own || taskFiles.includes(f.path)) ?? [];
  const status = place?.error || (tree?.offline ? tx('checkouts.not_connected') : tree?.gitError)
    || (place && (!place.loaded || (tree && !tree.ready)) ? tx('checkouts.reading') : undefined);
  const history = tree?.historyError || (own && !tree?.historyLoaded ? tx('checkouts.reading') : undefined);
  return <AgentChangeRows files={files} commits={own ? tree?.commits ?? [] : []} branch={tree?.branch} status={status} history={history}
    commitHref={(hash) => href(co.commitPath(placePath(project), key!, hash))} />;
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
  const can = staged.length > 0 && msg.trim().length > 0 && (!w.files.some((f) => f.conflict) && !w.merge && !!w.ready && !w.busy);
  const commitNow = () => { if (!can) return; 
    const n = staged.length;
    co.commitChanges(w.serverKey, msg.trim()).then(() => { setUi({ message: '', file: null }); act.toast(tx('git.do_commit.committed_count_files_to_the_worktree', { count: n })); }, failed);
    return;
    };
  const stageFiles = (files: GitFile[], staged: boolean, all = false) => serverStage(w, files, staged, all);
  const discardFiles = (files: GitFile[], all: boolean) => serverDiscard(w, files, all);
  const [writing, setWriting] = useState(false);
  const generate = () => {
    if (!staged.length || writing) return;
    // On a server, the model for Git messages writes one line from the staged changes.
    setWriting(true);
    generateCommitMessage(w.serverKey).then((message) => setUi({ message }), (e) => act.toast(reason(e), 'error')).finally(() => setWriting(false));
    return;
  };
  const why = w.merge ? tx('git.changes.finish_or_abort_the_merge_first') : w.files.some((f) => f.conflict) ? tx('git.changes.resolve_the_conflicted_files_first') : !staged.length ? tx('git.changes.stage_a_file_first') : '';
  if (!w.ready) return <div class="git-clean">
    <Empty title={w.gitError || tx('checkouts.reading')} icon={w.gitError ? 'triangle-alert' : 'loader-circle'} />
  </div>;
  if (!w.files.length) {
    return <div class="git-clean">
      <Empty title={tx('git.changes.nothing_to_commit')} icon="circle-check">
        <a class="link" href="#" onClick={(e) => { e.preventDefault(); setUi({ tab: 'history' }); }}>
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
          {(settingsOffered()) && <button type="button" class="btn sm ghost" disabled={!staged.length || writing || !!w.merge || ((readOnly || !!w.readOnly || !!w.busy))}
            data-tip={serverGitModel()} onClick={generate}>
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
  const detail = linked ? co.checkoutView(w.serverKey).details.get(linked) : undefined;
  const commits = detail?.reply?.commit && !w.commits.some((k) => k.hash === linked)
    ? [serverCommit(w.serverKey, detail.reply.commit), ...w.commits] : w.commits;
  const sel = commits.find((k) => k.hash === (linked || ui.commit)) || (!linked && !phone ? commits[0] : null);
  const [closed, setClosed] = useState<Record<Id, boolean>>({});
  // On a server the history and each commit are read when they are shown.
  useEffect(() => { if (!w.historyLoaded) void co.loadHistory(w.serverKey); }, [w.serverKey, w.historyLoaded]);
  useEffect(() => {
    if (linked) co.wantCommit(w.serverKey, linked);
    else sel?.load?.();
  }, [w.serverKey, linked, sel?.hash]);
  if (!linked && (!w.historyLoaded || w.historyError) && !commits.length) return <div class="git-clean">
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
        setUi({ tab: 'history', commit: k.hash }); clearLink();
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
      {w.moreHistory && <div class="row" style="padding:var(--space-2) var(--inset)">
        <button type="button" class="btn sm" disabled={w.historyReading} aria-busy={w.historyReading} onClick={() => void co.loadHistory(w.serverKey, true)}>{tx('checkouts.history.older')}</button>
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
                {sel.loaded ? tx('git.history.count_files', { count: sel.files.length }) : sel.load ? tx('git.history.loading_files') : tx('git.history.count_files', { count: sel.files.length })}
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
          {''}
        </p>
        <div class="row" style="gap:6px">
          <button type="button" class="btn primary sm" disabled={!allDone} title={allDone ? '' : tx('git.conflicts.resolve_every_file_first')} onClick={() => co.finishMerge(w.serverKey, false).then(() => act.toast(tx('git.continue_merge.merge_finished')), failed)}>
            {tx('git.conflicts.continue_merge')}
          </button>
          <button type="button" class="btn sm ghost" onClick={() => act.confirm({
            title: tx('git.abort_merge.abort_this_merge'), body: tx('git.abort_merge.branch_goes_back_to_how_it', { branch: w.branch, from: m.from }), action: tx('git.abort_merge.abort_merge'),
            onConfirm: () => co.finishMerge(w.serverKey, true).then(() => act.toast(tx('git.abort_merge.merge_aborted')), failed),
          })}>{tx('git.conflicts.abort')}</button>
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
          {sel.resolved ? false
            : <button type="button" class="btn sm primary" disabled={left(sel) > 0 || ((!!sel.load) && !sel.loaded) || !!w.busy} onClick={() => {
              co.resolveConflict(w.serverKey, sel.path).then(() => act.toast(tx('git.conflicts.marked_resolved', { name: String(baseName(sel.path)) })), failed); return;
              }}>
              {tx('git.conflicts.mark_resolved')}
            </button>}
        </header>
        <div class="cf-body">
          {!sel.resolved && (sel.conflictError || sel.tooLarge) && <div class="diff-note" role="status">
            <strong>{sel.conflictError || tx('checkouts.conflict.too_large')}</strong>
          </div>}
          {!sel.resolved && !sel.loaded && <div class="diff-note" role="status">{tx('checkouts.reading')}</div>}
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
                {CHOICES.map(([id, label]) => <button type="button" aria-pressed={p.choice === id} disabled={sel.resolved} onClick={() => { if (p.choice === id) return; co.chooseBlock(w.serverKey, sel.path, p.hunk!, CHOICE_ON_SERVER[id]); }}>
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
  useEffect(() => { if (teamId) void co.checkIntegration(w.serverKey, teamId); }, [teamId, w.serverKey, w.statusReads]);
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
  const blockers = co.checkoutView(w.serverKey).blockers ?? [];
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
    <button type="button" class="btn sm" disabled={!!block || !!w.busy} title={block} onClick={() => co.integrateTeam(w.serverKey, teamId, lead?.serverKey).then((r) => act.toast(mergeWord(r)), failed)}>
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
  return <ServerIntegrate s={s} w={w} project={project} lead={lead} />;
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
  const m = machineOf(s, c.runnerId);
  const online = (m ? m.status === 'online' : c.online) && !v.offline;
  return {
    id: key, serverKey: key, repo, kind: KIND_OF[c.kind] ?? 'agent', branch: st?.branch ?? c.branch ?? c.label, parent: c.parentRef ?? null,
    machine: c.runnerId, machineName: m?.name || c.runnerName, folder: '', files, commits, ahead: st?.ahead ?? 0, behind: st?.behind ?? null, merge,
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
export function GitTab({ s, project, place }: { s: State; project: Project; place: co.Place }) {
  const phone = useMedia('(max-width: 860px)');
  const route = useRoute();
  const linkedCheckout = route.query.get('checkout');
  const linkedCommit = route.query.get('commit');
  const [modePref, setModePref] = useState(() => persist<DiffMode>('gitDiffMode', 'unified'));
  const setMode = (m: DiffMode) => { setModePref(m); remember('gitDiffMode', m); };
  const mode = phone ? 'unified' : modePref;
  const server = co.placeView(place);
  const all = co.ordered(server.checkouts).map((c) => serverWorktree(s, c, project.repo));
  // A repository's own Git view is its main checkout, which is the base worktree.
  const mine = all;
  const list = all;
  // Files and Git share the chosen checkout of a place.
  const chosen = (linkedCheckout || s.inspecting[co.placeKey(place)]);
  const w = list.find((x) => x.id === chosen) || (linkedCheckout ? undefined : list[0]);
  useServerStatus(w?.serverKey, !!w && machineOf(s, w.machine)?.status === 'online');
  if (!mine.length || !w) {
    return <div class="git">
      <div class="git-clean">
        {(!server.loaded || server.error) ? <Empty title={server.error || tx('checkouts.reading')} icon={server.error ? 'triangle-alert' : 'loader-circle'} />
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
    update((st) => { st.gitUi[w.id] = { ...(st.gitUi[w.id] || {}), tab: t, ...(linkedCommit && t === 'history' ? { commit: linkedCommit } : {}) }; });
    clearLink();
  };
  const pick = (x: Worktree) => {
    update((st) => { st.inspecting[co.placeKey(place)] = x.id; });
    if (linkedCheckout || linkedCommit) swap(route.path);
  };
  const conflictCount = w.merge ? w.merge.files.filter((f) => !f.resolved).length : 0;
  const owner = agentOf(s, w.owner);
  return <fieldset class="git" disabled={!!w.busy} aria-busy={!!w.busy} style="border:0;padding:0;margin:0;min-width:0">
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
            <span>{x.machineName}</span>
          </span>,
        }))} />
      <span class="git-owner not-phone">
        {owner ? <Avatar agent={owner} s={s} size="sm" /> : <Icon name="lock" size={13} class="faint" />}
        <span class="truncate">{ownerText(s, w)}</span>
        <span class="faint truncate">{tx('git.git_tab.on_name', { name: w.machineName ?? machineOf(s, w.machine)?.name })}</span>
      </span>
      <AheadBehind w={w} />
      {w.stale && <span role="alert">{tx('git.git_tab.this_worktree_could_not_be_refreshed')}</span>}
      {w.offline && <span role="status" class="warn-text">{tx('checkouts.not_connected')}</span>}
      {!w.offline && w.ready && w.gitError && <span role="alert" class="warn-text">{w.gitError}</span>}
      {w.truncated && <span role="alert">{tx('git.git_tab.the_change_list_is_incomplete')}</span>}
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
    <GitRemoteControls checkout={w.serverKey} offline={!!w.offline} writable={w.kind !== 'base' && !w.readOnly} />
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
