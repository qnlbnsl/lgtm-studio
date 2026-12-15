import { useEffect, useState } from 'preact/hooks';
import { timestampDate } from '@bufbuild/protobuf/wkt';
import type { McpCaller } from '@lgtm/api/addons';
import { copyText } from '../secure-context';
import { addonFailure, createMcpCaller, listMcpCallers, revokeMcpCaller, type Addon } from '../server/addons';
import { captureSession } from '../server/sync';
import { SAMPLE } from '../server/address';
import { t } from '../texts';
import type { State } from '../types';
import { permissionLines } from './addons-shared';
import '../css/mcp-callers.css';

type Props = Pick<State, 'projects' | 'repos'> & {
  addon: Addon; busy: boolean; change: (run: () => Promise<void>) => Promise<boolean>;
};

function toggle(items: string[], id: string) {
  return items.includes(id) ? items.filter((value) => value !== id) : [...items, id];
}

function CallerForm({ grants, choices, busy, cancel, create }: {
  grants: string[]; choices: Map<string, string>; busy: boolean; cancel: () => void;
  create: (name: string, permissions: string[], projects: string[]) => void;
}) {
  const [name, setName] = useState('');
  const [permissions, setPermissions] = useState<string[]>([]);
  const [scope, setScope] = useState<'all' | 'selected'>();
  const [ids, setIds] = useState<string[]>([]);
  const available = ['projects.read', 'agents.read'].filter((grant) => grants.includes(grant));
  // Empty projectIds means every project, including future ones. Only the explicit
  // "all" choice may send an empty list, even if a checked project disappears.
  const selected = ids.filter((id) => choices.has(id));
  const valid = name.trim() && permissions.length && permissions.every((key) => available.includes(key)) &&
    (scope === 'all' || (scope === 'selected' && selected.length > 0));
  return <form class="mcp-caller-form" autocomplete="off" onSubmit={(event) => {
    event.preventDefault();
    if (valid && !busy) create(name.trim(), permissions, scope === 'all' ? [] : selected);
  }}>
    <label class="field">{t('addons.callers.name')}
      <input autoFocus class="input" required maxLength={120} value={name} disabled={busy} onInput={(e) => setName(e.currentTarget.value)} />
    </label>
    <fieldset disabled={busy}>
      <legend>{t('addons.callers.permissions')}</legend>
      {available.map((grant) => <label key={grant}><input type="checkbox" value={grant} checked={permissions.includes(grant)}
        onChange={() => setPermissions(toggle(permissions, grant))} />{permissionLines([grant])}</label>)}
    </fieldset>
    <fieldset disabled={busy}>
      <legend>{t('addons.callers.scope')}</legend>
      <label><input type="radio" name="mcp-scope" value="all" checked={scope === 'all'}
        onChange={() => setScope('all')} />{t('addons.callers.all_future')}</label>
      <label><input type="radio" name="mcp-scope" value="selected" checked={scope === 'selected'}
        onChange={() => setScope('selected')} />{t('addons.callers.selected')}</label>
      {scope === 'selected' && <div class="mcp-projects">
        {!choices.size && <span class="muted">{t('addons.callers.no_projects')}</span>}
        {Array.from(choices, ([id, title]) => <label key={id}><input type="checkbox" checked={selected.includes(id)}
          disabled={selected.length >= 128 && !selected.includes(id)} value={id} onChange={() => setIds(toggle(ids, id))} />{title}</label>)}
      </div>}
    </fieldset>
    <div class="mcp-actions">
      <button type="submit" class="btn primary" disabled={busy || !valid}>{t('addons.callers.create')}</button>
      <button type="button" class="btn ghost" disabled={busy} onClick={cancel}>{t('addons.page.cancel')}</button>
    </div>
  </form>;
}

// Only this panel holds the one-time response. The list, session store and
// catalog must never carry the bearer token.
function Token({ value, dismiss }: { value: string; dismiss: () => void }) {
  const [copied, setCopied] = useState<boolean>();
  return <div class="mcp-token">
    <label class="field">{t('addons.callers.once')}
      <textarea autoFocus class="input mono" readOnly autocomplete="off" spellcheck={false} value={value}
        onFocus={(e) => e.currentTarget.select()} />
    </label>
    <div class="mcp-actions">
      <button type="button" class="btn primary" onClick={() => {
        void copyText(value).then(() => setCopied(true), () => setCopied(false));
      }}>{t(copied ? 'addons.callers.copied' : 'addons.callers.copy')}</button>
      <button type="button" class="btn" onClick={dismiss}>{t('addons.callers.done')}</button>
    </div>
    {copied === false && <p role="alert">{t('addons.callers.copy_failed')}</p>}
  </div>;
}

export function McpCallers({ addon, projects, repos, busy, change }: Props) {
  const session = captureSession();
  const [callers, setCallers] = useState<McpCaller[]>();
  const [retry, setRetry] = useState(0);
  const [adding, setAdding] = useState(false);
  const [issued, setIssued] = useState<{ owner: typeof session; value: string }>();
  const token = issued?.owner === session ? issued.value : '';
  const [revokeId, setRevokeId] = useState('');
  const [error, setError] = useState('');
  const active = addon.installed?.effective === 'on';
  const endpoint = session?.url && session.url !== SAMPLE ? session.url + '/mcp' : '/mcp';
  const names = new Map((repos ?? []).map((repo) => [repo.id, repo.name]));
  const choices = new Map((projects ?? []).map((project) => {
    const repo = names.get(project.repo);
    return [project.id, repo ? repo + ' / ' + project.name : project.name];
  }));

  useEffect(() => {
    let current = true;
    setCallers(undefined);
    setIssued(undefined);
    setAdding(false);
    setRevokeId('');
    setError('');
    void listMcpCallers().then((reply) => {
      if (current) setCallers(reply.callers);
    }, (reason) => { if (current) setError(addonFailure(reason)); });
    return () => { current = false; };
  }, [session, retry]);

  return <div class="mcp-callers">
    <div><span class="muted">{t('addons.callers.endpoint')}</span> <code>{endpoint}</code></div>
    {!active && <p role="status">{t('addons.callers.suspended')}</p>}
    {error && <p role="alert" class="addons-error">{error}</p>}
    {!callers ? error ? <button type="button" class="btn" onClick={() => setRetry(retry + 1)}>{t('addons.page.refresh')}</button>
      : <p role="status">{t('addons.callers.loading')}</p> : <>
      {token ? <Token value={token} dismiss={() => setIssued(undefined)} /> : active && (adding
        ? <CallerForm grants={addon.manifest?.may ?? []} choices={choices} busy={busy}
          cancel={() => { setAdding(false); setError(''); }}
          create={(name, permissions, projectIds) => void change(async () => {
            const result = await createMcpCaller({ name, permissions, projectIds });
            if (!session?.isCurrent()) return;
            if (!result.caller || !result.token) { setError(t('addons.callers.no_token')); return; }
            setCallers([result.caller, ...callers]);
            setIssued({ owner: session, value: result.token });
            setAdding(false);
          })} />
        : <button type="button" class="btn" disabled={busy} onClick={() => {
          setAdding(true); setRevokeId(''); setError('');
        }}>{t('addons.callers.add')}</button>)}
      {!callers.length && <p class="muted">{t('addons.callers.empty')}</p>}
      {callers.map((caller) => <div class="mcp-caller" key={caller.id}>
        <strong>{caller.name}</strong>
        <span>{permissionLines(caller.permissions).join(', ')}</span>
        <span>{caller.projectIds.length ? caller.projectIds.map((id) => choices.get(id) || id).join(', ') : t('addons.callers.all')}</span>
        <small class="muted">{caller.lastUsed
          ? t('addons.callers.last', { when: timestampDate(caller.lastUsed).toLocaleString() }) : t('addons.callers.unused')}</small>
        {revokeId === caller.id ? <>
          <span>{t('addons.callers.confirm', { name: caller.name })}</span>
          <div class="mcp-actions">
            <button type="button" class="btn danger" disabled={busy} onClick={() => void change(async () => {
              await revokeMcpCaller({ id: caller.id });
              if (!session?.isCurrent()) return;
              setCallers(callers.filter((item) => item.id !== caller.id));
              setRevokeId('');
            })}>{t('addons.callers.revoke')}</button>
            <button type="button" class="btn ghost" disabled={busy} onClick={() => { setRevokeId(''); setError(''); }}>
              {t('addons.page.cancel')}
            </button>
          </div>
        </> : <button type="button" class="btn sm" disabled={busy || (adding && active) || !!token}
          aria-label={t('addons.callers.revoke_named', { name: caller.name })}
          onClick={() => { setRevokeId(caller.id); setError(''); }}>{t('addons.callers.revoke')}</button>}
      </div>)}
    </>}
  </div>;
}
