import { useEffect, useId, useRef, useState } from 'preact/hooks';
import type { ListFoldersResponse } from '@lgtm/api/projects';
import { FolderScanRefusal } from '@lgtm/api/projects';
import { Icon } from './lib';
import { Dialog } from './ui';
import type { Machine } from './types';
import { captureSession, expireSession, type SessionScope } from './server/sync';
import { folderFailure, folderScanRefusal, listFolders } from './server/folders';
import { t } from './texts';

/** Browses only the opened folder on the chosen client. ListFolders already marks Git repositories. */
export function FolderPickerDialog({ title, machine, initialPath, onPick, onClose, scope: supplied }: {
  title: string; machine: Machine | undefined; initialPath?: string;
  onPick(path: string): Promise<string> | string; onClose(): void; scope?: SessionScope | null;
}) {
  const [captured] = useState(captureSession);
  const scope = supplied === undefined ? captured : supplied;
  const id = useId();
  const [target, setTarget] = useState(initialPath || machine?.workspace || '~');
  const [typed, setTyped] = useState(target);
  const [listing, setListing] = useState<ListFoldersResponse>();
  const [error, setError] = useState('');
  const [loading, setLoading] = useState(true);
  const [busy, setBusy] = useState(false);
  const [hidden, setHidden] = useState(false);
  const [attempt, setAttempt] = useState(0);
  const pathInput = useRef<HTMLInputElement>(null);
  const alive = useRef(true);
  const request = useRef<AbortController | undefined>(undefined);
  useEffect(() => () => { alive.current = false; request.current?.abort(); }, []);
  const online = machine?.status === 'online';
  useEffect(() => {
    const controller = new AbortController();
    request.current = controller;
    setListing(undefined); setError(''); setLoading(true);
    if (!scope || !machine || !online) { setLoading(false); return () => controller.abort(); }
    const signal = AbortSignal.any([controller.signal, scope.signal]);
    void listFolders(machine.id, target, { client: scope.clients.projects, signal }).then((reply) => {
      if (signal.aborted || !scope.isCurrent()) return;
      if (reply.refusal !== FolderScanRefusal.UNSPECIFIED) setError(folderScanRefusal(reply.refusal, target, machine.name));
      else setListing(reply);
      setLoading(false);
    }, (failure) => {
      if (signal.aborted || !scope.isCurrent()) return;
      expireSession(scope, failure); setError(folderFailure(failure).text); setLoading(false);
    });
    return () => controller.abort();
  }, [scope, machine?.id, online, target, attempt]);
  const navigate = (path: string) => {
    pathInput.current?.focus();
    request.current?.abort();
    setListing(undefined); setError(''); setLoading(true); setTarget(path); setTyped(path); setAttempt((n) => n + 1);
  };
  const resolved = listing?.resolvedPath ?? '';
  const parts = resolved.split('/').filter(Boolean);
  const parent = resolved.slice(0, resolved.lastIndexOf('/')) || '/';
  const dirty = typed !== target;
  const pick = async () => {
    if (!listing || dirty || busy || !online || loading) return;
    setBusy(true); setError('');
    try {
      const why = await onPick(target);
      if (!alive.current) return;
      if (why) setError(why); else onClose();
    } catch (failure) {
      if (alive.current) setError(folderFailure(failure).text);
    } finally { if (alive.current) setBusy(false); }
  };
  const children = (listing?.folders ?? []).filter((child) => hidden || !child.name.startsWith('.'));
  return <Dialog title={title} size="folder-picker" onClose={onClose} foot={<>
    <button type="button" class="btn" onClick={onClose}>{t('setup.cancel')}</button>
    <button type="button" class="btn primary" disabled={!listing || dirty || loading || busy || !online} aria-busy={busy} onClick={() => void pick()}>{t('folder_picker.add')}</button>
  </>}>
    <p class="hint">{machine?.name}</p>
    <div class="field">
      <label for={id}>{t('setup.folders.folder_on', { machine: machine?.name ?? '' })}</label>
      <div class="folder-picker-path">
        <input ref={pathInput} id={id} class="input mono" value={typed} spellcheck={false} autocapitalize="off" autocomplete="off" autofocus
          onInput={(event) => setTyped(event.currentTarget.value)} onKeyDown={(event) => { if (event.key === 'Enter') { event.preventDefault(); navigate(typed.trim()); } }} />
        <button type="button" class="btn" disabled={!typed.trim() || !online || busy} onClick={() => navigate(typed.trim())}>{t('folder_picker.go')}</button>
      </div>
    </div>
    <nav class="folder-picker-crumbs" aria-label={t('folder_picker.breadcrumbs')}>
      <button type="button" class="btn sm" disabled={!resolved || resolved === '/' || busy || !online} onClick={() => navigate(parent)}><Icon name="arrow-up" size={14} />{t('folder_picker.up')}</button>
      <button type="button" class="link mono" disabled={busy || !online} onClick={() => navigate('/')}>/</button>
      {parts.map((part, index) => <span key={index}><button type="button" class="link mono" disabled={busy || !online}
        aria-current={index === parts.length - 1 ? 'location' : undefined} onClick={() => navigate('/' + parts.slice(0, index + 1).join('/'))}>{part}</button><span aria-hidden="true"> / </span></span>)}
    </nav>
    <label class="row"><input type="checkbox" checked={hidden} onChange={(event) => setHidden(event.currentTarget.checked)} />{t('folder_picker.hidden')}</label>
    {!online ? <p role="alert" class="error-text">{t('folder_picker.disconnected', { machine: machine?.name ?? t('repositories.tracking.the_machine') })}</p>
      : loading ? <p role="status">{t('folder_picker.loading')}</p>
      : <>
        {error && <p role="alert" class="error-text">{error}</p>}
        {listing && <ul class="folder-picker-list" aria-label={t('folder_picker.children')}>
          {children.map((child) => <li key={child.name}><button type="button" class="btn ghost" disabled={busy}
            aria-label={t('folder_picker.open', { name: child.name })} onClick={() => navigate((resolved === '/' ? '' : resolved) + '/' + child.name)}>
            <Icon name={child.isRepository ? 'folder-git-2' : 'folder'} size={16} /><span class="mono">{child.name}</span>
            {child.isRepository && <small>{t('folder_picker.repository')}</small>}<Icon name="chevron-right" size={14} />
          </button></li>)}
          {!children.length && <li class="hint">{t('folder_picker.empty')}</li>}
        </ul>}
        {listing?.cut && <p role="status">{t('folder_picker.cut')}</p>}
      </>}
  </Dialog>;
}
