// The project's Files tab: the inspected worktree as a folder tree, and the open file
// beside it. The files live on whichever machine holds the worktree. LGTM Studio asks that
// machine for one folder or one file at a time and passes the answer on, so the page and
// a phone read files the same way. The owner can edit a text file, save it, and commit that
// one file. Anything bigger is work for the project lead.
import { useState, useEffect, useMemo } from 'preact/hooks';
import { copyText } from '../secure-context';
import { Icon, cx, go, swap, href, useMedia, store, update, uid, isMac } from '../lib';
import { machineOf, agentOf, byId } from '../data';
import * as act from '../actions';
import { Menu, Dialog, registerDialog, fileSize, ListResizer, Back, type MenuItem } from '../ui';
import { CodeEditor } from '../editor';
import type { Id, State, Route, DialogState } from '../types';
import { t } from '../texts';
import { timestampMs } from '@bufbuild/protobuf/wkt';
import * as co from '../server/checkouts';
import { captureSession } from '../server/sync';
import { architectureReturn, keepReturn } from '../server/architecture';

/** A file in the worktree's folder tree, as the sample lists it. */
interface ListedFile { path: string; size: number; binary: boolean; image: boolean }
interface TreeNode { name: string; path: string; dirs: Map<string, TreeNode>; files: ListedFile[] }

const extOf = (p: string) => (p.match(/\.([a-z0-9]+)$/i)?.[1] || '').toLowerCase();
const STATUS: Record<string, [string, string]> = { A: ['add', t('files.status.a_added')], M: ['mod', t('files.status.m_changed')], R: ['mod', t('files.status.r_renamed')] };
// A leading left-to-right mark keeps "~/" at the start of a path cut from the left.
const ltr = (t: string | undefined) => '\u200e' + (t || '');
const ICON: Record<string, string> = { md: 'file-text', css: 'palette', svg: 'image', png: 'image', zip: 'archive', fig: 'palette', ts: 'file-code', tsx: 'file-code' };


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
      { label: t('files.files_tab.copy_path'), icon: 'copy', onSelect: () => { copyText(sel!).catch(() => {}); act.toast(t('files.server_files.path_copied')); } },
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
