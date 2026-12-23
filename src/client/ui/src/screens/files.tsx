// The project's Files tab: the inspected worktree as a folder tree, and the open file
// beside it. The files live on whichever machine holds the worktree. LGTM Studio asks that
// machine for one folder or one file at a time and passes the answer on, so the page and
// a phone read files the same way. The owner can edit a text file, save it, and commit that
// one file. Anything bigger is work for the project lead.
import { useState, useEffect, useMemo } from 'preact/hooks';
import { copyText } from '../secure-context';
import { Icon, cx, go, swap, href, useMedia, store, update, uid, isMac } from '../lib';
import { machineOf, agentOf, byId, placePath } from '../data';
import * as act from '../actions';
import { Menu, Dialog, registerDialog, fileSize, ListResizer, Back, type MenuItem } from '../ui';
import { listFiles, fileText, svgUrl, TEXT_LIMIT } from '../files-data';
import { CodeEditor } from '../editor';
import type { Id, State, Project, Route, DialogState } from '../types';
import type { Worktree, GitFile, Hunk, GitLine } from './git';
import { t } from '../texts';
import { timestampMs } from '@bufbuild/protobuf/wkt';
import * as co from '../server/checkouts';
import { captureSession } from '../server/sync';
import { architectureReturn, keepReturn } from '../server/architecture';

/** A file in the worktree's folder tree, as the sample lists it. */
interface ListedFile { path: string; size: number; binary: boolean; image: boolean }
interface TreeNode { name: string; path: string; dirs: Map<string, TreeNode>; files: ListedFile[] }
// The oldest sample wrote a changed file as a [path, status] pair. The reads below still accept one.
type Pair = { 0?: string; 1?: string };

// The worktree the tab reads: the inspected one, else the project's, else the base branch.
function worktreeFor(s: State, project: Project): { w: Worktree | undefined; missing: string | null } {
  const all = (s.worktrees || []).filter((w) => w.repo === project.repo);
  const want = s.inspecting[project.id] || project.branch;
  const w = all.find((x) => x.branch === want && (!x.project || x.project === project.id)) || all.find((x) => x.project === project.id && x.kind === 'project');
  return { w: w || all.find((x) => x.kind === 'base'), missing: !w ? want : null };
}
const extOf = (p: string) => (p.match(/\.([a-z0-9]+)$/i)?.[1] || '').toLowerCase();
const STATUS: Record<string, [string, string]> = { A: ['add', t('files.status.a_added')], M: ['mod', t('files.status.m_changed')], R: ['mod', t('files.status.r_renamed')] };
// A leading left-to-right mark keeps "~/" at the start of a path cut from the left.
const ltr = (t: string | undefined) => '\u200e' + (t || '');
const ICON: Record<string, string> = { md: 'file-text', css: 'palette', svg: 'image', png: 'image', zip: 'archive', fig: 'palette', ts: 'file-code', tsx: 'file-code' };

// Builds the folder tree from flat paths. Folders come first, then files, by name.
function buildTree(files: ListedFile[]): TreeNode {
  const root: TreeNode = { name: '', path: '', dirs: new Map(), files: [] };
  for (const f of files) {
    const parts = f.path.split('/'); let node = root;
    parts.slice(0, -1).forEach((p, i) => { if (!node.dirs.has(p)) node.dirs.set(p, { name: p, path: parts.slice(0, i + 1).join('/'), dirs: new Map(), files: [] }); node = node.dirs.get(p)!; });
    node.files.push(f);
  }
  return root;
}
function changedIn(node: TreeNode, changes: Map<string, string>): boolean {
  for (const f of node.files) if (changes.has(f.path)) return true;
  for (const d of node.dirs.values()) if (changedIn(d, changes)) return true;
  return false;
}

// ---- the owner's edits -------------------------------------------------------------
// A file's committed text is `base`. A save puts the new text in `fileSaves` and records the
// change in the worktree's changed files, where the Git tab shows its diff. Unsaved text
// belongs to the workspace, and survives opening another file in that workspace.
const draftsOf = new WeakMap<State, Map<string, string>>();
function workspaceDrafts(s: State): Map<string, string> {
  let drafts = draftsOf.get(s);
  if (!drafts) { drafts = new Map(); draftsOf.set(s, drafts); }
  return drafts;
}
const draftKey = (wid: Id | undefined, path: string | null) => wid + '\u0000' + path;
const baseText = (s: State, wid: Id, path: string): string => s.fileBase?.[wid]?.[path] ?? fileText(path);
const savedText = (s: State, wid: Id, path: string): string => s.fileSaves?.[wid]?.[path] ?? baseText(s, wid, path);

// A line diff in the Git tab's shape: hunks with three lines of context on each side.
function lineDiff(a: string, b: string): { hunks: Hunk[]; add: number; del: number } {
  const A = a.replace(/\n$/, '').split('\n'), B = b.replace(/\n$/, '').split('\n');
  const ops: [GitLine['t'], string][] = [];
  if (A.length * B.length > 4_000_000) { for (const x of A) ops.push(['del', x]); for (const y of B) ops.push(['add', y]); }
  else {
    const n = A.length, m = B.length; const L = Array.from({ length: n + 1 }, () => new Uint32Array(m + 1));
    for (let i = n - 1; i >= 0; i--) for (let j = m - 1; j >= 0; j--) L[i][j] = A[i] === B[j] ? L[i + 1][j + 1] + 1 : Math.max(L[i + 1][j], L[i][j + 1]);
    let i = 0, j = 0;
    while (i < n || j < m) {
      if (i < n && j < m && A[i] === B[j]) { ops.push(['ctx', A[i]]); i++; j++; }
      else if (j < m && (i === n || L[i][j + 1] >= L[i + 1][j])) ops.push(['add', B[j++]]);
      else ops.push(['del', A[i++]]);
    }
  }
  const hunks: Hunk[] = []; let o = 1, nn = 1, h: Hunk | null = null;
  ops.forEach(([t, text], k) => {
    const near = ops.slice(Math.max(0, k - 3), k + 4).some(([x]) => x !== 'ctx');
    if (t !== 'ctx' || near) {
      if (!h) { h = { oldStart: o, newStart: nn, label: '', lines: [] }; hunks.push(h); }
      h.lines.push(t === 'add' ? { t, n: nn, text } : t === 'del' ? { t, o, text } : { t, o, n: nn, text });
    } else h = null;
    if (t !== 'add') o++; if (t !== 'del') nn++;
  });
  for (const k of hunks) { k.oldCount = k.lines.filter((l) => l.t !== 'add').length; k.newCount = k.lines.filter((l) => l.t !== 'del').length; }
  const add = ops.filter(([t]) => t === 'add').length, del = ops.filter(([t]) => t === 'del').length;
  return { hunks, add, del };
}

function saveFile(drafts: Map<string, string>, wid: Id, path: string) {
  const text = drafts.get(draftKey(wid, path)); if (text == null) return;
  let note = '';
  update((s) => {
    const w = byId(s.worktrees, wid)!; const base = baseText(s, wid, path);
    s.fileSaves = s.fileSaves || {}; s.fileSaves[wid] = s.fileSaves[wid] || {};
    const at = w.files.findIndex((f) => (f.path || (f as GitFile & Pair)[0]) === path);
    if (text === base) {
      delete s.fileSaves[wid][path];
      if (at >= 0 && w.files[at].byOwner) w.files.splice(at, 1);
    } else {
      s.fileSaves[wid][path] = text;
      const d = lineDiff(base, text);
      const entry = { id: at >= 0 ? w.files[at].id : uid('f'), path, status: at >= 0 ? w.files[at].status : 'M', staged: false, kind: 'text', byOwner: true, ...d };
      if (at >= 0) w.files[at] = entry; else w.files.push(entry);
    }
    const a = w.owner && agentOf(s, w.owner);
    if (a && a.state === 'working') note = '. ' + t('files.save_file.agent_notice', { name: a.name });
  });
  drafts.delete(draftKey(wid, path));
  act.toast(t('files.save_file.saved_pop_note', { pop: String(path.split('/').pop()), note }));
}

function commitFile(wid: Id, path: string, message: string) {
  update((s) => {
    const w = byId(s.worktrees, wid)!; const at = w.files.findIndex((f) => (f.path || (f as GitFile & Pair)[0]) === path); if (at < 0) return;
    const [entry] = w.files.splice(at, 1);
    for (const k of w.commits) k.refs = k.refs.filter((r) => r !== w.branch);
    const [subject, ...rest] = message.split('\n');
    w.commits.unshift({ hash: Math.random().toString(16).slice(2, 9), subject, body: rest.join('\n').trim(), author: 'owner', ts: Date.now(), files: [{ ...entry, staged: false }], refs: [w.branch] });
    w.ahead += 1;
    if (s.fileSaves?.[wid]?.[path] != null) { s.fileBase = s.fileBase || {}; s.fileBase[wid] = s.fileBase[wid] || {}; s.fileBase[wid][path] = s.fileSaves[wid][path]; delete s.fileSaves[wid][path]; }
  });
  act.toast(t('files.commit_file.committed_pop', { pop: String(path.split('/').pop()) }));
}

// The commit dialog for one file. Its message can be written by the cheap model, as in Git.
function CommitFile({ s, d }: { s: State; d: DialogState }) {
  const w = byId(s.worktrees, d.wid); const name = d.path.split('/').pop();
  const [msg, setMsg] = useState(''); const [writing, setWriting] = useState(false);
  const ok = msg.trim().length > 0 && !writing;
  const generate = () => { if (act.refused()) return; setWriting(true); setTimeout(() => { setWriting(false); setMsg(act.commitMessage([d.path])); }, 900); };
  const submit = () => { if (!ok) return; act.closeDialog(); commitFile(d.wid, d.path, msg.trim()); };
  return <Dialog title={t('files.commit_file.commit_name', { name: String(name) })} size="narrow" onClose={act.closeDialog} onSubmit={submit} foot={<>
      <button type="button" class="btn" onClick={act.closeDialog}>{t('files.commit_file.cancel')}</button>
      <button type="submit" class="btn primary" disabled={!ok}><Icon name="check" size={14} />{t('files.commit_file.commit')}</button>
    </>}>
    <div class="field">
      <div class="row">
        <label for="fx-commit-msg" class="grow">{t('files.commit_file.commit_message')}</label>
        <button type="button" class="btn sm ghost" disabled={writing} data-tip={s.settings.gitModel ? t('files.commit_file.writes_the_message_with_git_model', { git_model: s.settings.gitModel }) : t('files.commit_file.writes_the_message_with_haiku_5')} onClick={generate}>
          <Icon name={writing ? 'loader-circle' : 'sparkles'} size={13} class={writing ? 'spin' : ''} />
          {t('files.commit_file.generate')}
        </button>
      </div>
      <textarea id="fx-commit-msg" class="textarea" rows={3} autofocus value={msg} disabled={writing} placeholder={writing ? t('files.commit_file.writing_the_message') : ''} onInput={(e) => setMsg((e.target as HTMLTextAreaElement).value)} onKeyDown={(e) => { if (e.key === 'Enter' && (e.metaKey || e.ctrlKey)) { e.preventDefault(); submit(); } }} />
    </div>
    <p class="muted fx-commit-note">
      {t('files.commit_file.only_path_is_committed_to_branch', { path: <span class="mono">{d.path}</span>, branch: <span class="mono">{w?.branch}</span> })}
    </p>
  </Dialog>;
}
registerDialog('commit-file', CommitFile);

interface TreeProps {
  node: TreeNode; depth: number; open: Set<string>; toggle: (path: string) => void; sel: string | null; pick: (path: string) => void;
  changes: Map<string, string>; dirty: Set<string>;
}
function Tree({ node, depth, open, toggle, sel, pick, changes, dirty }: TreeProps) {
  const dirs = [...node.dirs.values()].sort((a, b) => a.name.localeCompare(b.name));
  const files = [...node.files].sort((a, b) => a.path.localeCompare(b.path));
  return <>
    {dirs.map((d) => { const isOpen = open.has(d.path); return <li key={d.path} role="treeitem" aria-expanded={isOpen}>
    <button type="button" class="fx-row dir" style={`--d:${depth}`} onClick={() => toggle(d.path)}>
      <Icon name="chevron-right" size={13} class="fx-chev" />
      <Icon name="folder" size={14} class="faint" />
      <span class="truncate">{d.name}</span>
      {changedIn(d, changes) && <i class="fx-dot" title={t('files.tree.has_changes')} />}
    </button>
    {isOpen && <ul role="group">
        <Tree node={d} depth={depth + 1} open={open} toggle={toggle} sel={sel} pick={pick} changes={changes} dirty={dirty} />
      </ul>}
  </li>; })}
    {files.map((f) => { const name = f.path.split('/').pop()!; const c = changes.get(f.path); return <li key={f.path} role="treeitem" aria-selected={sel === f.path}>
      <button type="button" class={cx('fx-row', sel === f.path && 'on')} style={`--d:${depth}`} onClick={() => pick(f.path)}>
        <span class="fx-chev" />
        <Icon name={ICON[extOf(name)] || 'file'} size={14} class="faint" />
        <span class="truncate">{name}</span>
        {dirty.has(f.path) && <i class="fx-unsaved" title={t('files.tree.not_saved')} />}
        {c && STATUS[c] && <span class={cx('fx-st', STATUS[c][0])} title={STATUS[c][1]}>{c}</span>}
      </button>
    </li>; })}
  </>;
}

export function FilesTab({ s, project, route }: { s: State; project: Project; route: Route }) {
  const phone = useMedia('(max-width: 860px)');
  const { w, missing } = worktreeFor(s, project);
  const m = w && machineOf(s, w.machine);
  // The store changes in place, so the memos key on what the files and commits hold.
  const sig = (w?.files || []).map((f) => (f.path || (f as GitFile & Pair)[0]) + ':' + (f.status || (f as GitFile & Pair)[1] || 'M')).join('|') + '#' + (w?.commits || []).length;
  const changes = useMemo(() => new Map<string, string>((w?.files || []).map((f) => [f.path || (f as GitFile & Pair)[0]!, f.status || (f as GitFile & Pair)[1] || 'M'])), [w, sig]);
  const gone = useMemo(() => new Set([...changes].filter(([, st]) => st === 'D').map(([p]) => p)), [changes]);
  const files = useMemo(() => (w ? listFiles(w.repo, [...changes.keys(), ...(w.commits || []).flatMap((k) => (k.files || []).map((f) => f.path || (f as GitFile & Pair)[0]!))]).filter((f) => !gone.has(f.path)) : []), [w, changes, gone]);
  const tree = useMemo(() => buildTree(files), [files]);
  const sel = route.query.get('f') || (phone ? null : 'README.md');
  const file = files.find((f) => f.path === sel);
  const [open, setOpen] = useState(() => new Set(['packages', 'packages/web', 'packages/web/src', 'packages/web/src/shell']));
  const [q, setQ] = useState(''); const [wrapPref, setWrap] = useState<boolean | null>(null); const wrap = wrapPref ?? phone;
  const [loading, setLoading] = useState(false);
  const offline = !m || m.status !== 'online' || s.conn.status !== 'live';
  const remote = m && !m.here;
  // Opening a file folds open its folders. A file on another machine takes a moment.
  useEffect(() => { if (!sel) return; setOpen((o) => { const n = new Set(o); sel.split('/').slice(0, -1).forEach((_, i, a) => n.add(a.slice(0, i + 1).join('/'))); return n; });
    if (remote && !offline) { setLoading(true); const t = setTimeout(() => setLoading(false), 450); return () => clearTimeout(t); } }, [sel, w?.id]);
  const pick = (p: string) => go(`${placePath(project)}/files?f=${encodeURIComponent(p)}`);
  const toggle = (p: string) => setOpen((o) => { const n = new Set(o); n.has(p) ? n.delete(p) : n.add(p); return n; });
  const found = q ? files.filter((f) => f.path.toLowerCase().includes(q.toLowerCase())).slice(0, 40) : null;
  const [, bump] = useState(0);
  const drafts = workspaceDrafts(s);
  const wid = w?.id; const kd = (p: string | null) => draftKey(wid, p);
  const dirty = new Set([...drafts.keys()].filter((k) => k.startsWith(wid + '\u0000')).map((k) => k.slice(String(wid).length + 1)));
  const textFile = file && !file.binary && file.size <= TEXT_LIMIT && !(file.image && extOf(file.path) === 'svg');
  const saved = textFile ? savedText(s, wid!, file.path) : '';
  const shown = textFile ? drafts.get(kd(file.path)) ?? saved : '';
  const lines = textFile ? shown.replace(/\n$/, '').split('\n').length : 0;
  const readOnly = !w || w.kind === 'base' || offline;
  const isDirty = textFile && dirty.has(file.path);
  const edit = (text: string) => { const was = drafts.has(kd(sel)); if (text === saved) drafts.delete(kd(sel)); else drafts.set(kd(sel), text); if (was !== drafts.has(kd(sel))) bump((n) => n + 1); };
  const save = () => { if (!readOnly && drafts.has(kd(sel))) { saveFile(drafts, wid!, sel!); bump((n) => n + 1); } };
  const worker = w?.owner && agentOf(s, w.owner);
  const busy = worker && worker.state === 'working' && isDirty;

  const side = <aside class="fx-side" aria-label={t('files.files_tab.files')}>
    <div class="fx-where">
      {/* The worktree is chosen here and in the Git view. The two share the choice. */}
      <Menu class="fx-pick" width={340} header={<div class="menu-label">{t('files.files_tab.worktrees_of_name', { name: project.name })}</div>} trigger={<>
          <Icon name="git-branch" size={13} class="faint" />
          <span class="mono truncate-start" title={w?.branch}>{ltr(w?.branch || t('files.files_tab.no_worktree'))}</span>
          <Icon name="chevrons-up-down" size={12} class="faint" />
        </>} items={(s.worktrees || []).filter((x) => x.repo === project.repo && (!x.project || x.project === project.id)).map((x) => ({
          label: <span class="mono">{x.branch}</span>, sub: [machineOf(s, x.machine)?.name, x.branch === project.branch && 'assigned'].filter(Boolean).join(' · '), checked: x.id === w?.id,
          onSelect: () => update((st) => { st.inspecting[project.id] = x.branch; }),
        }))} />
      <div class="fx-mach">
        <i class={cx('dot', offline ? 'failed' : 'working')} />
        <span>{m ? m.name : t('files.files_tab.no_machine')}</span>
        <span class="mono truncate-start faint" title={w?.folder}>{ltr(w?.folder)}</span>
      </div>
    </div>
    <div class="fx-find search">
      <Icon name="search" size={13} />
      <input class="input" placeholder={t('files.files_tab.go_to_file')} aria-label={t('files.files_tab.go_to_file')} value={q} onInput={(e) => setQ((e.target as HTMLInputElement).value)} />
    </div>
    {missing && <p class="fx-note">{t('files.files_tab.missing_has_no_worktree_yet_this', { missing: <span class="mono">{missing}</span>, branch: <span class="mono">{w?.branch}</span> })}</p>}
    <div class="fx-tree" data-main>
      {found ? <ul class="fx-found">
        {found.map((f) => <li key={f.path}>
        <button type="button" class={cx('fx-row', sel === f.path && 'on')} onClick={() => { pick(f.path); setQ(''); }}>
          <Icon name={ICON[extOf(f.path)] || 'file'} size={14} class="faint" />
          <span class="truncate-start mono" title={f.path}>{ltr(f.path)}</span>
        </button>
      </li>)}
        {found.length === 0 && <li class="fx-none" data-empty>{t('files.files_tab.no_file_matches')}</li>}
      </ul>
        : <ul role="tree" aria-label={t('files.files_tab.files_in_branch', { branch: w?.branch || '' })}>
          <Tree node={tree} depth={0} open={open} toggle={toggle} sel={sel} pick={pick} changes={changes} dirty={dirty} />
        </ul>}
    </div>
  </aside>;

  const crumbs = sel ? sel.split('/') : [];
  const c = sel && changes.get(sel);
  const head = <div class="fx-head">
    {phone && <a class="icon-btn" href={href(`${placePath(project)}/files`)} aria-label={t('files.files_tab.back_to_the_files')}><Icon name="arrow-left" size={16} /></a>}
    {!phone && <Back path={route.path} />}
    <div class="fx-crumbs mono" title={sel!}>
      {crumbs.length > 1 && <><span class="fx-dir muted">{ltr(crumbs.slice(0, -1).join(' / '))}</span><span class="faint">/</span></>}
      <b>{crumbs[crumbs.length - 1]}</b>
    </div>
    {c && STATUS[c] && <span class={cx('fx-st', STATUS[c][0])}>{STATUS[c][1]}</span>}
    <span class="fx-gap" />
    {file && <span class="fx-size muted">{lines ? (t('files.files_tab.count_lines', { count: lines }) + " ") : ''}{fileSize(file.size)}</span>}
    {textFile && readOnly && !offline && <span class="fx-ro muted" title={t('files.files_tab.agents_never_edit_the_base_branch')}><Icon name="lock" size={12} />{t('files.files_tab.read_only')}</span>}
    {c && <a class="btn sm" href={href(`${placePath(project)}/git`)} aria-label={t('files.files_tab.open_in_git')} title={t('files.files_tab.open_in_git')}>
      <Icon name="git-branch" size={13} />
      <span class="fx-lbl">{t('files.files_tab.open_in_git')}</span>
    </a>}
    {textFile && !readOnly && <button type="button" class={cx('btn sm', isDirty && 'primary')} disabled={!isDirty} onClick={save} data-tip={isMac ? t('files.files_tab.s') : t('files.files_tab.ctrl_s')}>
      {t('files.files_tab.save')}
    </button>}
    {textFile && !readOnly && c && !isDirty && <button type="button" class="btn sm primary" aria-label={t('files.files_tab.commit')} onClick={() => act.openDialog({ type: 'commit-file', wid, path: sel })}>
      <Icon name="git-commit-horizontal" size={13} />
      <span class="fx-lbl">{t('files.files_tab.commit')}</span>
    </button>}
    <Menu class="icon-btn" align="end" label={t('files.files_tab.more')} trigger={<Icon name="ellipsis" size={16} />} width={220} items={[...(lines > 0 ? [{ label: t('files.files_tab.wrap_long_lines'), checked: wrap, onSelect: () => setWrap(!wrap) }, { sep: true }] : []), { label: t('files.files_tab.copy_path'), icon: 'copy', onSelect: () => { copyText(sel!).catch(() => {}); act.toast('Path copied'); } },
        { label: t('files.files_tab.download'), disabled: offline, onSelect: () => { if (act.refused()) return; act.toast(t('files.files_tab.downloading_crumbs_from_name', { crumbs: crumbs[crumbs.length - 1], name: m!.name })); } }]} />
  </div>;

  let body;
  if (offline) body = <div class="fx-state" data-empty>
    <Icon name="monitor" size={20} class="faint" />
    <strong>{m ? t('files.files_tab.name_is_offline', { name: m.name }) : t('files.files_tab.the_machine_is_offline')}</strong>
  </div>;
  else if (!sel) body = <div class="fx-state" data-empty><Icon name="file" size={20} class="faint" /><strong>{t('files.files_tab.no_file_open')}</strong></div>;
  else if (!file) body = <div class="fx-state" data-empty>
    <Icon name="file" size={20} class="faint" />
    <strong>{t('files.files_tab.this_file_is_not_in_branch', { branch: w.branch })}</strong>
    <span class="mono">{sel}</span>
  </div>;
  else if (loading) body = <div class="fx-state"><Icon name="loader-circle" size={18} class="spin faint" /><span>{t('files.files_tab.reading_from_name', { name: m.name })}</span></div>;
  else if (file.image && extOf(file.path) === 'svg') body = <div class="fx-pic"><img src={svgUrl(file.path)} alt={file.path} /></div>;
  else if (file.binary || file.size > TEXT_LIMIT) body = <div class="fx-state">
    <Icon name={file.binary ? 'archive' : 'file-text'} size={20} class="faint" />
    <strong>{file.binary ? t('files.files_tab.binary_file_size', { file_size: fileSize(file.size) }) : t('files.files_tab.too_large_to_show_file_size', { file_size: fileSize(file.size) })}</strong>
    <button type="button" class="btn" onClick={() => { if (act.refused()) return; act.toast(t('files.files_tab.downloading_crumbs_from_name', { crumbs: crumbs[crumbs.length - 1], name: m.name })); }}>
      {t('files.files_tab.download')}
    </button>
  </div>;
  else body = <>
    {busy && <p class="fx-busy">
    <Icon name="info" size={13} />
    {t('files.files_tab.name_is_working_in_this_worktree', { name: worker.name })}
  </p>}
    <CodeEditor key={wid + ':' + file.path} doc={shown} path={file.path} wrap={wrap} readOnly={readOnly} onChange={edit} onSave={save} />
  </>;

  const main = <section class="fx-main" aria-label={t('files.files_tab.open_file')}>{sel && head}{body}</section>;
  if (phone) return <div class="fx phone">{sel ? main : side}</div>;
  return <div class="fx">{side}{main}<ListResizer s={s} fallback={300} /></div>;
}

// ---- Files on a server ----------------------------------------------------------------
// A project's checkouts, or a repository's main checkout, read from the server one folder and one file at a time. The
// owner edits and saves a text file, commits it, and creates, renames and deletes files and folders in a worktree.
// The main checkout opens read-only. A machine that is not connected leaves the last listing on the page.
const MARK_LETTER: Partial<Record<co.FileMark, string>> = {
  [co.FileMark.MODIFIED]: 'M', [co.FileMark.ADDED]: 'A', [co.FileMark.UNTRACKED]: 'A', [co.FileMark.DELETED]: 'D',
  [co.FileMark.RENAMED]: 'R', [co.FileMark.CONFLICTED]: 'C',
};
const SERVER_STATUS: Record<string, [string, string]> = {
  ...STATUS, D: ['mod', t('checkouts.files.status_deleted')], C: ['mod', t('checkouts.files.status_conflicted')],
};
const changedMark = (mark: co.FileMark) => mark !== co.FileMark.CLEAN && mark !== co.FileMark.UNSPECIFIED && mark !== co.FileMark.IGNORED;
const KIND_WORDS: Partial<Record<co.CheckoutKind, string>> = {
  [co.CheckoutKind.MAIN]: t('git.kind_word.base'), [co.CheckoutKind.PROJECT]: t('git.kind_word.project'),
  [co.CheckoutKind.TEAM]: t('git.kind_word.team'), [co.CheckoutKind.WORKER]: t('git.kind_word.agent'),
};
const parentOf = (path: string) => path.split('/').slice(0, -1).join('/');
const joinPath = (folder: string, name: string) => (folder ? folder + '/' : '') + name;

// ---- labels on files (sprint J) --------------------------------------------------------
// A label belongs to a path of the repository, so every checkout shows it. The tree marks the labelled path itself,
// and a tracked path under a label carries the mark "In Git", because a label does not reach Git's history.
const LABEL_WORDS: Partial<Record<co.FileLabel, string>> = {
  [co.FileLabel.PERSONAL]: t('checkouts.labels.personal'), [co.FileLabel.SCRATCH]: t('checkouts.labels.scratch'),
};
/** The label that covers a path. Before the server sent the labels, the listing's label stands for the path's own. */
function entryLabel(labels: co.LabelsView | undefined, path: string, entry: co.FileEntry | undefined): co.PathLabel | undefined {
  if (labels?.ready) return co.labelOf(labels, path);
  return entry?.label ? { label: entry.label, from: path } : undefined;
}
function LabelTags({ labels, path, entry }: { labels: co.LabelsView | undefined; path: string; entry: co.FileEntry }) {
  const lab = entryLabel(labels, path, entry);
  if (!lab) return null;
  return <>
    {lab.from === path && <span class={cx('tag fx-label', lab.label === co.FileLabel.PERSONAL ? 'personal' : 'scratch')}>{LABEL_WORDS[lab.label]}</span>}
    {entry.tracked && <span class="tag fx-tracked" title={t('checkouts.labels.tracked_title')}>{t('checkouts.labels.in_git')}</span>}
  </>;
}

interface ServerTreeProps {
  ckey: string; path: string; depth: number; open: Set<string>; toggle: (path: string) => void; sel: string | null; folder: string | null;
  pick: (path: string) => void; dirty: Set<string>; labels: co.LabelsView | undefined;
}
function ServerTree({ ckey, path, depth, open, toggle, sel, folder, pick, dirty, labels }: ServerTreeProps) {
  const view = co.folderView(ckey, path);
  if (!view.loaded) return <li class="fx-none" role="none">{t('checkouts.reading')}</li>;
  if (view.error && !view.entries.length) return <li class="fx-none" role="none">{view.error}</li>;
  return <>
    {view.entries.map((e) => {
      const p = joinPath(path, e.name);
      if (e.kind === co.FileEntryKind.FOLDER) {
        const isOpen = open.has(p);
        return <li key={p} role="treeitem" aria-expanded={isOpen} aria-selected={folder === p}>
          <button type="button" class={cx('fx-row dir', folder === p && 'on')} style={`--d:${depth}`} onClick={() => toggle(p)}>
            <Icon name="chevron-right" size={13} class="fx-chev" />
            <Icon name="folder" size={14} class="faint" />
            <span class="truncate">{e.name}</span>
            <LabelTags labels={labels} path={p} entry={e} />
            {changedMark(e.mark) && <i class="fx-dot" title={t('files.tree.has_changes')} />}
          </button>
          {isOpen && <ul role="group">
            <ServerTree ckey={ckey} path={p} depth={depth + 1} open={open} toggle={toggle} sel={sel} folder={folder} pick={pick} dirty={dirty} labels={labels} />
          </ul>}
        </li>;
      }
      const letter = MARK_LETTER[e.mark];
      return <li key={p} role="treeitem" aria-selected={sel === p}>
        <button type="button" class={cx('fx-row', sel === p && 'on')} style={`--d:${depth}`} onClick={() => pick(p)}>
          <span class="fx-chev" />
          <Icon name={e.kind === co.FileEntryKind.LINK ? 'link' : ICON[extOf(e.name)] || 'file'} size={14} class="faint" />
          <span class="truncate">{e.name}</span>
          <LabelTags labels={labels} path={p} entry={e} />
          {dirty.has(p) && <i class="fx-unsaved" title={t('files.tree.not_saved')} />}
          {letter && <span class={cx('fx-st', SERVER_STATUS[letter][0])} title={SERVER_STATUS[letter][1]}>{letter}</span>}
        </button>
      </li>;
    })}
    {view.truncated && <li class="fx-none" role="none">{t('checkouts.files.listing_cut')}</li>}
  </>;
}

// The name of a new entry, or the new path of one that moves. The dialog closes when the server took the change.
function EntryPath({ s, d }: { s: State; d: DialogState }) {
  const [value, setValue] = useState<string>(d.value);
  const [pending, setPending] = useState(false);
  const [error, setError] = useState('');
  const path = value.trim().replace(/^\/+|\/+$/g, '');
  const close = () => { if (!pending) act.closeDialog(); };
  const submit = async () => {
    if (!path || pending || path === d.from) return;
    setPending(true); setError('');
    try {
      await d.onSubmit(path);
      if (store.state === s && s.dialog === d) act.closeDialog();
    } catch (e) {
      if (store.state === s && s.dialog === d) setError(co.failure(e));
    } finally { setPending(false); }
  };
  return <Dialog title={d.title} size="narrow" onClose={close} onSubmit={submit} foot={<>
      <button type="button" class="btn" disabled={pending} onClick={close}>{t('files.commit_file.cancel')}</button>
      <button type="submit" class="btn primary" disabled={!path || pending || path === d.from} aria-busy={pending}>{d.action}</button>
    </>}>
    <div class="field">
      <label for="fx-entry-path">{t('checkouts.files.path')}</label>
      <input id="fx-entry-path" class="input mono" autofocus disabled={pending} value={value} onInput={(e) => setValue((e.target as HTMLInputElement).value)} />
      {error && <span class="error" role="alert">{error}</span>}
    </div>
  </Dialog>;
}
registerDialog('checkout-entry', EntryPath);

// The commit of one file in Files. Its message is the owner's.
function CommitServerFile({ s, d }: { s: State; d: DialogState }) {
  const [msg, setMsg] = useState(''); const [pending, setPending] = useState(false); const [error, setError] = useState('');
  const ok = msg.trim().length > 0 && !pending;
  const close = () => { if (!pending) act.closeDialog(); };
  const submit = async () => {
    if (!ok) return;
    setPending(true); setError('');
    try {
      await co.commitChanges(d.key, msg.trim(), [d.path]);
      if (store.state !== s || s.dialog !== d) return;
      act.closeDialog(); act.toast(t('files.commit_file.committed_pop', { pop: String(d.path.split('/').pop()) }));
    } catch (e) { setError(co.failure(e)); } finally { setPending(false); }
  };
  return <Dialog title={t('files.commit_file.commit_name', { name: String(d.path.split('/').pop()) })} size="narrow" onClose={close} onSubmit={submit} foot={<>
      <button type="button" class="btn" disabled={pending} onClick={close}>{t('files.commit_file.cancel')}</button>
      <button type="submit" class="btn primary" disabled={!ok} aria-busy={pending}><Icon name="check" size={14} />{t('files.commit_file.commit')}</button>
    </>}>
    <div class="field">
      <label for="fx-commit-msg">{t('files.commit_file.commit_message')}</label>
      <textarea id="fx-commit-msg" class="textarea" rows={3} autofocus value={msg} disabled={pending} onInput={(e) => setMsg((e.target as HTMLTextAreaElement).value)} onKeyDown={(e) => { if (e.key === 'Enter' && (e.metaKey || e.ctrlKey)) { e.preventDefault(); void submit(); } }} />
      {error && <span class="error" role="alert">{error}</span>}
    </div>
    <p class="muted fx-commit-note">
      {t('files.commit_file.only_path_is_committed_to_branch', { path: <span class="mono">{d.path}</span>, branch: <span class="mono">{d.branch}</span> })}
    </p>
  </Dialog>;
}
registerDialog('checkout-commit-file', CommitServerFile);

// The archive of a repository's scratch files on the machine of its main checkout. "Restore" moves one back to its
// path when that path is free.
function ScratchArchive({ s, d }: { s: State; d: DialogState }) {
  const [files, setFiles] = useState<co.ArchivedFile[] | null>(null);
  const [error, setError] = useState('');
  const [pending, setPending] = useState<string | null>(null);
  useEffect(() => {
    let current = true;
    co.listArchive(d.key).then((list) => { if (current) setFiles(list); }, (e) => { if (current) { setError(co.failure(e)); setFiles([]); } });
    return () => { current = false; };
  }, [d.key]);
  const restore = async (path: string) => {
    setPending(path); setError('');
    try {
      await co.restoreArchived(d.key, path);
      if (store.state !== s || s.dialog !== d) return;
      setFiles((list) => (list ?? []).filter((f) => f.path !== path));
      act.toast(t('checkouts.archive.restored', { path }));
    } catch (e) { setError(co.failure(e)); } finally { setPending(null); }
  };
  return <Dialog title={t('checkouts.archive.title')} onClose={act.closeDialog}>
    {error && <p class="error" role="alert">{error}</p>}
    {files === null ? <p class="muted">{t('checkouts.reading')}</p>
      : files.length === 0 ? !error && <p class="muted" data-empty>{t('checkouts.archive.empty')}</p>
      : <ul class="fx-archive" aria-label={t('checkouts.archive.title')} style="list-style:none;margin:0;padding:0">
        {files.map((f) => <li key={f.path} class="row" style="gap:8px;padding:4px 0">
          <Icon name="file" size={14} class="faint" />
          <span class="mono truncate-start grow" title={f.path}>{ltr(f.path)}</span>
          <span class="muted">{fileSize(Number(f.size))}</span>
          {f.changedAt && <span class="muted">{new Date(timestampMs(f.changedAt)).toLocaleDateString('en-GB')}</span>}
          <button type="button" class="btn sm" disabled={pending !== null} aria-busy={pending === f.path} aria-label={t('checkouts.archive.restore_path', { path: f.path })} onClick={() => void restore(f.path)}>
            <Icon name="archive-restore" size={13} />{t('checkouts.archive.restore')}
          </button>
        </li>)}
      </ul>}
  </Dialog>;
}
registerDialog('checkout-archive', ScratchArchive);

/** A file as the page opened it from a server. */
interface ServerOpen {
  key: string; path: string; reading: boolean; error: string;
  details?: co.FileDetails; text?: string; url?: string;
  /** The text on disk after a save was refused, shown beside the owner's version. */
  theirs?: string; refused?: string;
}

async function download(key: string, path: string, machine: string) {
  const s = store.state;
  const scope = captureSession();
  const current = () => store.state === s && !!scope?.isCurrent();
  act.toast(t('files.files_tab.downloading_crumbs_from_name', { crumbs: String(path.split('/').pop()), name: machine }));
  try {
    const file = await co.readFile(key, path, true);
    if (!current()) return;
    const url = URL.createObjectURL(new Blob([file.bytes as BlobPart], { type: file.details.mediaType || 'application/octet-stream' }));
    const a = document.createElement('a'); a.href = url; a.download = String(path.split('/').pop()); document.body.append(a); a.click(); a.remove();
    setTimeout(() => URL.revokeObjectURL(url), 60_000);
  } catch (e) { if (current()) act.toast(co.failure(e), 'error'); }
}

/** Files of a server. `base` is the address of the place, such as /p/<id> or /r/<id>. */
type ServerFilesProps = { s: State; place: co.Place; base: string; name: string; route: Route };
export function ServerFilesTab(props: ServerFilesProps) {
  const scope = captureSession();
  const key = useMemo(() => uid('files'), [props.s, props.base, scope]);
  return <ServerFiles key={key} {...props} scope={scope} />;
}

function ServerFiles({ s, place, base, name, route, scope }: ServerFilesProps & { scope: ReturnType<typeof captureSession> }) {
  const current = () => store.state === s && !!scope?.isCurrent();
  const drafts = workspaceDrafts(s);
  const phone = useMedia('(max-width: 860px)');
  const pv = co.placeView(place);
  const list = co.ordered(pv.checkouts);
  const linked = route.query.get('checkout');
  const c = linked ? list.find((x) => co.refKey(x.ref) === linked)
    : list.find((x) => co.refKey(x.ref) === s.inspecting[co.placeKey(place)]) || list[0];
  const key = c ? co.refKey(c.ref) : '';
  const view = key ? co.checkoutView(key) : undefined;
  const m = c && machineOf(s, c.runnerId);
  const machineName = m?.name || c?.runnerName || '';
  const watchOnline = m ? m.status === 'online' : !!c?.online;
  const offline = !!c && (!watchOnline || !!view?.offline);
  const readOnly = !c || c.readOnly || offline;
  const sel = route.query.get('f');
  // A link to a source location names its line. A file that the person picks in the tree opens without one.
  const line = co.fileLine(route.query);
  const repositoryId = 'repositoryId' in place ? place.repositoryId : byId(s.projects, place.projectId)?.repo ?? '';
  const labels = co.labelsView(repositoryId);
  const mainCheckout = list.find((x) => x.kind === co.CheckoutKind.MAIN);
  const [open, setOpen] = useState(() => new Set<string>());
  const [folder, setFolder] = useState<string | null>(null);
  const [q, setQ] = useState('');
  const [found, setFound] = useState<{ q: string; paths: string[]; error: string } | null>(null);
  const [wrapPref, setWrap] = useState<boolean | null>(null); const wrap = wrapPref ?? phone;
  const [file, setFile] = useState<ServerOpen | null>(null);
  const [, bump] = useState(0);
  // A machine that is connected again reads its folders again.
  useEffect(() => { if (key && watchOnline) co.refreshFolders(key); }, [key, watchOnline]);
  useEffect(() => { setOpen(new Set()); setFolder(null); setFound(null); setQ(''); }, [key]);
  // Opening a file folds open its folders.
  useEffect(() => { if (!sel) return; setOpen((o) => { const n = new Set(o); sel.split('/').slice(0, -1).forEach((_, i, a) => n.add(a.slice(0, i + 1).join('/'))); return n; }); }, [sel, key]);
  // A search waits for the owner to stop typing.
  useEffect(() => {
    if (!key || !q.trim()) { setFound(null); return undefined; }
    const query = q.trim(); let searching = true;
    const timer = setTimeout(() => {
      co.searchFiles(key, query).then((r) => { if (searching && current()) setFound({ q: query, paths: r.paths, error: '' }); },
        (e) => { if (searching && current()) setFound({ q: query, paths: [], error: co.failure(e) }); });
    }, 250);
    return () => { searching = false; clearTimeout(timer); };
  }, [key, q]);
  const openFile = async (path: string, keep?: Partial<ServerOpen>) => {
    setFile((f) => ({ ...(f?.key === key && f.path === path ? f : {}), key, path, reading: true, error: '', ...keep }));
    try {
      const first = await co.readFile(key, path, false);
      if (!current()) return undefined;
      const { details } = first;
      const opened: ServerOpen = { key, path, reading: false, error: '', details, ...keep };
      if (details.kind === co.FileKind.TEXT && Number(details.size) <= co.TEXT_LIMIT) opened.text = new TextDecoder().decode(first.bytes);
      else if (details.kind === co.FileKind.IMAGE) {
        const whole = first.whole ? first : await co.readFile(key, path, true);
        if (!current()) return undefined;
        opened.url = URL.createObjectURL(new Blob([whole.bytes as BlobPart], { type: details.mediaType }));
      }
      setFile((f) => (f?.key === key && f.path === path ? opened : f));
      return opened;
    } catch (e) {
      if (current()) setFile((f) => (f?.key === key && f.path === path ? { ...f, reading: false, error: co.failure(e) } : f));
      return undefined;
    }
  };
  useEffect(() => { if (key && sel) void openFile(sel); else setFile(null); }, [key, sel]);
  useEffect(() => () => { if (file?.url) URL.revokeObjectURL(file.url); }, [file?.url]);
  // A link from the Architecture page names the place to return to. The address of another file keeps that way back.
  const architecture = architectureReturn(route.query);
  const address = (path: string) => keepReturn(linked ? co.filePath(base, linked, path) : `${base}/files?f=${encodeURIComponent(path)}`, route.query);
  const pick = (p: string) => { setFolder(null); go(address(p)); };
  const toggle = (p: string) => { setFolder(p); setOpen((o) => { const n = new Set(o); n.has(p) ? n.delete(p) : n.add(p); return n; }); };
  const kd = (p: string | null) => draftKey(key, p);
  const dirty = new Set([...drafts.keys()].filter((k) => k.startsWith(key + '\u0000')).map((k) => k.slice(key.length + 1)));
  const shownFile = file && file.key === key && file.path === sel ? file : null;
  const textFile = shownFile?.text !== undefined;
  const saved = shownFile?.text ?? '';
  const shown = textFile ? drafts.get(kd(sel)) ?? saved : '';
  const lines = textFile ? shown.replace(/\n$/, '').split('\n').length : 0;
  const isDirty = textFile && !!sel && dirty.has(sel);
  const entryOf = (path: string) => co.checkoutView(key).folders.get(parentOf(path))?.entries.find((e) => e.name === path.split('/').pop());
  const entry = sel ? entryOf(sel) : undefined;
  const letter = entry && MARK_LETTER[entry.mark];
  const selLabel = sel ? entryLabel(labels, sel, entry) : undefined;
  // The owner labels a file or a folder of any checkout, also of the main checkout and of a machine that is offline,
  // because the server keeps the labels.
  const labelItems = (path: string): MenuItem[] => {
    if (!repositoryId || !key) return [];
    const listed = entryOf(path);
    const own = labels?.ready ? labels.paths.get(path) ?? co.FileLabel.UNSPECIFIED : listed?.label ?? co.FileLabel.UNSPECIFIED;
    const choose = (label: co.FileLabel) => {
      if (label === own) return;
      co.setFileLabel(key, repositoryId, path, label).then(
        () => current() && act.toast(label ? t('checkouts.labels.labelled', { path, label: LABEL_WORDS[label]! }) : t('checkouts.labels.removed', { path })),
        (e) => { if (current()) act.toast(co.failure(e), 'error'); });
    };
    return [{ heading: t('checkouts.labels.label') },
      { label: t('checkouts.labels.none'), checked: own === co.FileLabel.UNSPECIFIED, onSelect: () => choose(co.FileLabel.UNSPECIFIED) },
      { label: LABEL_WORDS[co.FileLabel.PERSONAL], icon: 'eye-off', checked: own === co.FileLabel.PERSONAL, onSelect: () => choose(co.FileLabel.PERSONAL) },
      { label: LABEL_WORDS[co.FileLabel.SCRATCH], icon: 'archive', checked: own === co.FileLabel.SCRATCH, onSelect: () => choose(co.FileLabel.SCRATCH) }];
  };
  const edit = (text: string) => { const was = drafts.has(kd(sel)); if (text === saved) drafts.delete(kd(sel)); else drafts.set(kd(sel), text); if (was !== drafts.has(kd(sel))) bump((n) => n + 1); };
  const [saving, setSaving] = useState(false);
  const save = async () => {
    if (readOnly || saving || !sel || !shownFile?.details || !drafts.has(kd(sel))) return;
    const text = drafts.get(kd(sel))!; const path = sel;
    setSaving(true);
    try {
      const sha256 = await co.writeFile(key, path, shownFile.details.sha256, text);
      if (!current()) return;
      if (drafts.get(kd(path)) === text) drafts.delete(kd(path));
      setFile((f) => (f?.key === key && f.path === path ? { ...f, text, theirs: undefined, refused: undefined, details: { ...f.details!, sha256 } as co.FileDetails } : f));
      void co.listFolder(key, parentOf(path));
      act.toast(t('files.save_file.saved_pop_note', { pop: String(path.split('/').pop()), note: '' }));
    } catch (e) {
      // A file that changed since it was opened is read again. The owner's text stays in the editor, beside the file on disk.
      if (!current()) return;
      if (co.changedSince(e)) {
        const again = await openFile(path, { refused: co.failure(e) });
        if (again?.text !== undefined) setFile((f) => (f?.key === key && f.path === path ? { ...f, theirs: again.text } : f));
      } else act.toast(co.failure(e), 'error');
    } finally { setSaving(false); }
  };
  const agent = c?.agentId ? agentOf(s, c.agentId) : undefined;
  const busy = agent && agent.state === 'working' && isDirty;
  const here = folder ?? (sel ? parentOf(sel) : '');
  // Creating, renaming and deleting refresh the folders the page shows.
  const changed = (...paths: string[]) => { for (const p of new Set(paths.map(parentOf))) void co.listFolder(key, p); };
  const create = (kind: co.FileEntryKind) => act.openDialog({
    type: 'checkout-entry', value: here ? here + '/' : '', from: null,
    title: kind === co.FileEntryKind.FOLDER ? t('checkouts.files.new_folder') : t('checkouts.files.new_file'), action: t('checkouts.files.create'),
    onSubmit: async (path: string) => {
      await co.createEntry(key, path, kind);
      if (!current()) return;
      changed(path);
      if (kind === co.FileEntryKind.FOLDER) { setOpen((o) => new Set(o).add(path)); setFolder(path); } else pick(path);
      act.toast(t('checkouts.files.created', { path }));
    },
  });
  const rename = (from: string) => act.openDialog({
    type: 'checkout-entry', value: from, from, title: t('checkouts.files.rename_name', { name: String(from.split('/').pop()) }), action: t('checkouts.files.rename'),
    onSubmit: async (to: string) => {
      await co.renameEntry(key, from, to);
      if (!current()) return;
      changed(from, to);
      const draft = drafts.get(kd(from));
      if (draft !== undefined) { drafts.set(kd(to), draft); drafts.delete(kd(from)); }
      if (sel === from) swap(address(to));
      if (folder === from) setFolder(to);
      act.toast(t('checkouts.files.renamed', { from, to }));
    },
  });
  const remove = async (path: string, isFolder: boolean) => {
    // A folder's deletion names the number of entries the page showed, so a folder that changed since is kept.
    const listing = isFolder ? co.checkoutView(key).folders.get(path) ?? await co.listFolder(key, path) : undefined;
    if (!current() || (isFolder && !listing?.loaded)) return;
    const count = listing?.entries.length ?? 0;
    const dialog: DialogState = {
      type: 'confirm', danger: true,
      title: t('checkouts.files.delete_name', { name: String(path.split('/').pop()) }),
      body: isFolder ? t('checkouts.files.folder_is_deleted', { path, count }) : t('checkouts.files.file_is_deleted', { path }),
      action: t('checkouts.files.delete'), waitForReply: true,
      onConfirm: async () => {
        try {
          await co.deleteEntry(key, path, count);
          if (!current() || s.dialog !== dialog) return false;
          changed(path);
          drafts.delete(kd(path));
          if (sel === path || (isFolder && sel?.startsWith(path + '/'))) swap(`${base}/files`);
          if (folder === path) setFolder(null);
          act.toast(t('checkouts.files.deleted', { path }));
          return true;
        } catch (e) {
          if (!current() || s.dialog !== dialog) return false;
          act.toast(co.failure(e), 'error');
          if (isFolder) void co.listFolder(key, path);
          return true;
        }
      },
    };
    act.openDialog(dialog);
  };

  const side = <aside class="fx-side" aria-label={t('files.files_tab.files')}>
    <div class="fx-where">
      {/* The checkout is chosen here and in the Git view. The two share the choice. */}
      <div class="row" style="gap:4px">
        <Menu class="fx-pick" width={340} header={<div class="menu-label">{t('files.files_tab.worktrees_of_name', { name })}</div>} trigger={<>
            <Icon name="git-branch" size={13} class="faint" />
            <span class="mono truncate-start" title={c?.branch ?? c?.label}>{ltr(c?.branch ?? c?.label ?? t('files.files_tab.no_worktree'))}</span>
            <Icon name="chevrons-up-down" size={12} class="faint" />
          </>} items={[...list.map((x): MenuItem => ({
            label: <span class="mono">{x.branch ?? x.label}</span>, checked: co.refKey(x.ref) === key,
            sub: [machineOf(s, x.runnerId)?.name || x.runnerName, KIND_WORDS[x.kind]].filter(Boolean).join(' · '),
            onSelect: () => {
              const next = co.refKey(x.ref);
              update((st) => { st.inspecting[co.placeKey(place)] = next; });
              if (linked) swap(sel ? co.filePath(base, next, sel) : `${base}/files`);
            },
          })), ...(mainCheckout ? [{ sep: true }, { label: t('checkouts.archive.title'), icon: 'archive', onSelect: () => act.openDialog({ type: 'checkout-archive', key: co.refKey(mainCheckout.ref) }) }] : [])]} />
        {c && !c.readOnly && <Menu class="icon-btn sm" align="end" label={t('checkouts.files.new')} disabled={readOnly && !folder} trigger={<Icon name="plus" size={14} />} width={240} items={[
          ...(readOnly ? [] : [{ label: t('checkouts.files.new_file'), icon: 'file', onSelect: () => create(co.FileEntryKind.FILE) },
            { label: t('checkouts.files.new_folder'), icon: 'folder', onSelect: () => create(co.FileEntryKind.FOLDER) }]),
          ...(folder && !readOnly ? [{ sep: true }, { label: t('checkouts.files.rename_name', { name: String(folder.split('/').pop()) }), icon: 'pencil', onSelect: () => rename(folder) },
            { label: t('checkouts.files.delete_name', { name: String(folder.split('/').pop()) }), icon: 'trash-2', onSelect: () => void remove(folder, true) }] : []),
          ...(folder ? [...(readOnly ? [] : [{ sep: true }]), ...labelItems(folder)] : []),
        ]} />}
        {c?.readOnly && folder && repositoryId && <Menu class="icon-btn sm" align="end" label={t('checkouts.labels.folder_menu', { name: String(folder.split('/').pop()) })} trigger={<Icon name="ellipsis" size={14} />} width={240} items={labelItems(folder)} />}
      </div>
      <div class="fx-mach">
        <i class={cx('dot', offline ? 'failed' : 'working')} />
        <span>{machineName || t('files.files_tab.no_machine')}</span>
        {c?.readOnly && <span class="fx-ro muted" title={t('files.files_tab.agents_never_edit_the_base_branch')}><Icon name="lock" size={12} />{t('files.files_tab.read_only')}</span>}
      </div>
    </div>
    <div class="fx-find search">
      <Icon name="search" size={13} />
      <input class="input" placeholder={t('files.files_tab.go_to_file')} aria-label={t('files.files_tab.go_to_file')} value={q} disabled={!c} onInput={(e) => setQ((e.target as HTMLInputElement).value)} />
    </div>
    {offline && <p class="fx-note" role="status">{t('checkouts.not_connected')}</p>}
    {!c && <p class="fx-note" role="status">{pv.error || (!pv.loaded ? t('checkouts.reading') : linked ? t('checkouts.not_found') : t('git.git_tab.no_worktrees'))}</p>}
    <div class="fx-tree" data-main>
      {q.trim() && found ? <ul class="fx-found">
        {found.paths.map((p) => <li key={p}>
          <button type="button" class={cx('fx-row', sel === p && 'on')} onClick={() => { pick(p); setQ(''); }}>
            <Icon name={ICON[extOf(p)] || 'file'} size={14} class="faint" />
            <span class="truncate-start mono" title={p}>{ltr(p)}</span>
          </button>
        </li>)}
        {found.paths.length === 0 && <li class="fx-none" data-empty>{found.error || t('files.files_tab.no_file_matches')}</li>}
      </ul>
        : c && <ul role="tree" aria-label={t('files.files_tab.files_in_branch', { branch: c.branch ?? c.label })}>
          <ServerTree ckey={key} path="" depth={0} open={open} toggle={toggle} sel={sel} folder={folder} pick={pick} dirty={dirty} labels={labels} />
        </ul>}
    </div>
  </aside>;

  const crumbs = sel ? sel.split('/') : [];
  const details = shownFile?.details;
  const modified = details?.modifiedAt ? new Date(timestampMs(details.modifiedAt)).toLocaleString('en-GB') : undefined;
  const head = <div class="fx-head">
    {phone && <a class="icon-btn" href={href(keepReturn(`${base}/files`, route.query))} aria-label={t('files.files_tab.back_to_the_files')}><Icon name="arrow-left" size={16} /></a>}
    {!phone && !architecture && <Back path={route.path} />}
    {architecture && <a class="btn sm" href={href(architecture)}><Icon name="undo-2" size={13} />{t('architecture.files.back')}</a>}
    <div class="fx-crumbs mono" title={sel!}>
      {crumbs.length > 1 && <><span class="fx-dir muted">{ltr(crumbs.slice(0, -1).join(' / '))}</span><span class="faint">/</span></>}
      <b>{crumbs[crumbs.length - 1]}</b>
    </div>
    {letter && <span class={cx('fx-st', SERVER_STATUS[letter][0])}>{SERVER_STATUS[letter][1]}</span>}
    {selLabel && <span class={cx('badge fx-label', selLabel.label === co.FileLabel.PERSONAL ? 'info' : 'outline')}
      title={selLabel.from !== sel ? t('checkouts.labels.label_of', { path: selLabel.from }) : undefined}>{LABEL_WORDS[selLabel.label]}</span>}
    {selLabel && entry?.tracked && <span class="badge warn fx-tracked" title={t('checkouts.labels.tracked_title')}>{t('checkouts.labels.in_git')}</span>}
    <span class="fx-gap" />
    {details && <span class="fx-size muted" title={modified}>{lines ? (t('files.files_tab.count_lines', { count: lines }) + " ") : ''}{fileSize(Number(details.size))}</span>}
    {textFile && c?.readOnly && <span class="fx-ro muted" title={t('files.files_tab.agents_never_edit_the_base_branch')}><Icon name="lock" size={12} />{t('files.files_tab.read_only')}</span>}
    {letter && <a class="btn sm" href={href(`${base}/git`)} aria-label={t('files.files_tab.open_in_git')} title={t('files.files_tab.open_in_git')}>
      <Icon name="git-branch" size={13} />
      <span class="fx-lbl">{t('files.files_tab.open_in_git')}</span>
    </a>}
    {textFile && !readOnly && <button type="button" class={cx('btn sm', isDirty && 'primary')} disabled={!isDirty || saving} aria-busy={saving} onClick={() => void save()} data-tip={isMac ? t('files.files_tab.s') : t('files.files_tab.ctrl_s')}>
      {t('files.files_tab.save')}
    </button>}
    {textFile && !readOnly && letter && !isDirty && <button type="button" class="btn sm primary" aria-label={t('files.files_tab.commit')} onClick={() => act.openDialog({ type: 'checkout-commit-file', key, path: sel, branch: c?.branch ?? c?.label })}>
      <Icon name="git-commit-horizontal" size={13} />
      <span class="fx-lbl">{t('files.files_tab.commit')}</span>
    </button>}
    <Menu class="icon-btn" align="end" label={t('files.files_tab.more')} trigger={<Icon name="ellipsis" size={16} />} width={220} items={[
      ...(lines > 0 ? [{ label: t('files.files_tab.wrap_long_lines'), checked: wrap, onSelect: () => setWrap(!wrap) }, { sep: true }] : []),
      { label: t('files.files_tab.copy_path'), icon: 'copy', onSelect: () => { copyText(sel!).catch(() => {}); act.toast('Path copied'); } },
      { label: t('files.files_tab.download'), icon: 'download', disabled: offline || !details, onSelect: () => void download(key, sel!, machineName) },
      ...(readOnly || !details ? [] : [{ sep: true },
        { label: t('checkouts.files.rename'), icon: 'pencil', onSelect: () => rename(sel!) },
        { label: t('checkouts.files.delete'), icon: 'trash-2', onSelect: () => void remove(sel!, false) }]),
      ...(details && repositoryId ? [{ sep: true }, ...labelItems(sel!)] : []),
    ]} />
  </div>;

  let body;
  if (offline && !textFile) body = <div class="fx-state" data-empty>
    <Icon name="monitor" size={20} class="faint" />
    <strong>{machineName ? t('files.files_tab.name_is_offline', { name: machineName }) : t('files.files_tab.the_machine_is_offline')}</strong>
  </div>;
  else if (!sel) body = <div class="fx-state" data-empty><Icon name="file" size={20} class="faint" /><strong>{t('files.files_tab.no_file_open')}</strong></div>;
  else if (!shownFile || shownFile.reading && !details) body = <div class="fx-state"><Icon name="loader-circle" size={18} class="spin faint" /><span>{t('files.files_tab.reading_from_name', { name: machineName })}</span></div>;
  else if (shownFile.error && !details) body = <div class="fx-state" data-empty>
    <Icon name="file" size={20} class="faint" />
    <strong>{shownFile.error}</strong>
    <span class="mono">{sel}</span>
  </div>;
  else if (shownFile.url) body = <div class="fx-pic"><img src={shownFile.url} alt={sel} /></div>;
  else if (!textFile) body = <div class="fx-state">
    <Icon name={details!.kind === co.FileKind.BINARY ? 'archive' : 'file-text'} size={20} class="faint" />
    <strong>{details!.kind === co.FileKind.BINARY ? t('files.files_tab.binary_file_size', { file_size: fileSize(Number(details!.size)) }) : t('files.files_tab.too_large_to_show_file_size', { file_size: fileSize(Number(details!.size)) })}</strong>
    {details!.mediaType && <span class="mono muted">{details!.mediaType}</span>}
    <button type="button" class="btn" disabled={offline} onClick={() => void download(key, sel, machineName)}>{t('files.files_tab.download')}</button>
  </div>;
  else body = <>
    {busy && <p class="fx-busy">
      <Icon name="info" size={13} />
      {t('files.files_tab.name_is_working_in_this_worktree', { name: agent.name })}
    </p>}
    {offline && <p class="fx-busy" role="status"><Icon name="monitor" size={13} />{t('checkouts.not_connected')}</p>}
    {shownFile.refused && <p class="fx-busy" role="alert"><Icon name="triangle-alert" size={13} />{shownFile.refused}</p>}
    {shownFile.theirs !== undefined && isDirty ? <div class="row" style="flex:1;min-height:0;align-items:stretch">
      <section class="col" style="flex:1;min-width:0" aria-label={t('checkouts.files.your_version')}>
        <p class="muted" style="padding:4px var(--inset)">{t('checkouts.files.your_version')}</p>
        <CodeEditor key={key + ':' + sel + ':mine'} doc={shown} path={sel} line={line} wrap={wrap} readOnly={readOnly} onChange={edit} onSave={() => void save()} />
      </section>
      <section class="col" style="flex:1;min-width:0;border-left:1px solid var(--color-line)" aria-label={t('checkouts.files.on_disk')}>
        <p class="muted" style="padding:4px var(--inset)">{t('checkouts.files.on_disk')}</p>
        <CodeEditor key={key + ':' + sel + ':theirs:' + co.hex(details!.sha256)} doc={shownFile.theirs} path={sel} wrap={wrap} readOnly />
      </section>
    </div>
      : <CodeEditor key={key + ':' + sel} doc={shown} path={sel} line={line} wrap={wrap} readOnly={readOnly} onChange={edit} onSave={() => void save()} />}
  </>;

  const main = <section class="fx-main" aria-label={t('files.files_tab.open_file')}>{sel && head}{body}</section>;
  if (phone) return <div class="fx phone">{sel ? main : side}</div>;
  return <div class="fx">{side}{main}<ListResizer s={s} fallback={300} /></div>;
}
