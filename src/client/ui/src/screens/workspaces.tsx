// Settings → Workspaces: the owner's named groups of repositories, each with one shared instruction text.
import { useState } from 'preact/hooks';
import { Code, ConnectError } from '@connectrpc/connect';
import * as act from '../actions';
import { byId } from '../data';
import { Icon } from '../lib';
import { agentActionFailure } from '../server/agent-copy';
import { TEXT_BYTES, byteLength } from '../server/agent-files';
import * as server from '../server/sync';
import {
  WORKSPACE_NAME_BYTES, WORKSPACE_REPOSITORIES, deleteWorkspace, saveWorkspace, useWorkspaces, type Workspace,
} from '../server/workspaces';
import { t as tx } from '../texts';
import type { DialogState, State } from '../types';
import { Dialog, registerDialog } from '../ui';

const failure = (error: unknown): string => {
  if (!(error instanceof ConnectError)) return agentActionFailure(error);
  if (error.code === Code.Aborted) return tx('workspaces.changed');
  return error.code === Code.NotFound || error.code === Code.InvalidArgument ? error.rawMessage : agentActionFailure(error);
};

export function WorkspacesSection({ s }: { s: State }) {
  const scope = server.captureSession();
  const { workspaces, ready } = useWorkspaces(scope);
  const [refused, setRefused] = useState('');
  const remove = (w: Workspace) => act.confirm({
    title: tx('workspaces.delete_title', { name: w.name }), action: tx('workspaces.delete'),
    onConfirm: async () => {
      if (!scope) return;
      setRefused('');
      try { await deleteWorkspace(scope, w); } catch (error) { if (scope.isCurrent()) setRefused(failure(error)); }
    },
  });
  const names = (w: Workspace) => w.repositoryIds.map((id) => byId(s.repos, id)?.name).filter(Boolean).join(', ');
  return <section class="svc-section" aria-busy={!ready}>
    <div class="section-head">
      <span class="grow" />
      <button type="button" class="btn sm" disabled={!ready || !s.repos.length} onClick={() => act.openDialog({ type: 'workspace' })}>
        <Icon name="plus" size={14} />{tx('workspaces.new')}
      </button>
    </div>
    <div class="svc-rows">
      {workspaces.map((w) => <div class="svc-row ws-row" key={w.id} role="group" aria-label={w.name}>
        <div class="svc-label"><b>{w.name}</b><small>{names(w) || tx('workspaces.no_repository')}</small></div>
        <div class="svc-control row">
          <button type="button" class="btn sm" disabled={!names(w)} onClick={() => act.openDialog({ type: 'new-project', workspace: w.id, repo: w.repositoryIds.find((id) => byId(s.repos, id)) })}>{tx('workspaces.new_project')}</button>
          <button type="button" class="btn sm ghost" onClick={() => act.openDialog({ type: 'workspace', workspace: w })}>{tx('workspaces.change')}</button>
          <button type="button" class="btn sm ghost" onClick={() => remove(w)}>{tx('workspaces.delete')}</button>
        </div>
      </div>)}
      {ready && !workspaces.length && <p class="muted">{tx('workspaces.none')}</p>}
    </div>
    {refused && <p role="alert" class="svc-err">{refused}</p>}
  </section>;
}

function WorkspaceDialog({ s, d }: { s: State; d: DialogState }) {
  const from: Workspace | undefined = d.workspace;
  const [scope] = useState(server.captureSession);
  const [name, setName] = useState(from?.name ?? '');
  const [instructions, setInstructions] = useState(from?.instructions ?? '');
  const [picked, setPicked] = useState<string[]>(from?.repositoryIds ?? []);
  const [busy, setBusy] = useState(false);
  const [refused, setRefused] = useState('');
  // A repository that left the server is no choice any more, so it is not sent.
  const repositoryIds = picked.filter((id) => byId(s.repos, id));
  const longName = byteLength(name.trim()) > WORKSPACE_NAME_BYTES;
  const longText = byteLength(instructions) > TEXT_BYTES;
  const full = repositoryIds.length >= WORKSPACE_REPOSITORIES;
  const ready = !!scope && !!name.trim() && repositoryIds.length > 0 && !longName && !longText;
  const close = () => { if (!busy) act.closeDialog(); };
  const save = async () => {
    if (!ready || busy) return;
    setBusy(true); setRefused('');
    try {
      await saveWorkspace(scope, from, { name: name.trim(), repositoryIds, instructions });
      if (scope.isCurrent()) act.closeDialog();
    } catch (error) {
      if (scope.isCurrent()) { setRefused(failure(error)); setBusy(false); }
    }
  };
  return <Dialog title={from ? tx('workspaces.change_title', { name: from.name }) : tx('workspaces.new')} onClose={close} onSubmit={() => void save()} foot={<>
      <button type="button" class="btn" disabled={busy} onClick={close}>{tx('ui.confirm_dialog.cancel')}</button>
      <button type="submit" class="btn primary" disabled={!ready || busy} aria-busy={busy}>{from ? tx('workspaces.save') : tx('workspaces.create')}</button>
    </>}>
    <div class="field">
      <label for="ws-name">{tx('workspaces.name')}</label>
      <input id="ws-name" class="input" value={name} autocomplete="off" onInput={(e) => setName(e.currentTarget.value)} autofocus />
      {longName && <span class="error">{tx('agent_files.longer_than', { bytes: String(WORKSPACE_NAME_BYTES) })}</span>}
    </div>
    <fieldset class="field ws-repos">
      <legend>{tx('workspaces.repositories', { count: repositoryIds.length, most: WORKSPACE_REPOSITORIES })}</legend>
      {s.repos.map((r) => {
        const on = repositoryIds.includes(r.id);
        return <label key={r.id} class="check"><input type="checkbox" checked={on} disabled={!on && full}
          onChange={() => setPicked(on ? repositoryIds.filter((id) => id !== r.id) : [...repositoryIds, r.id])} /><span class="truncate">{r.name}</span></label>;
      })}
    </fieldset>
    <div class="field">
      <label for="ws-instructions">{tx('workspaces.instructions')}</label>
      <textarea id="ws-instructions" class="textarea mono" rows={8} spellcheck={false} value={instructions} onInput={(e) => setInstructions(e.currentTarget.value)} />
      {longText && <span class="error">{tx('agent_files.longer_than', { bytes: TEXT_BYTES.toLocaleString('en-GB') })}</span>}
    </div>
    {refused && <p role="alert" class="error-text">{refused}</p>}
  </Dialog>;
}
registerDialog('workspace', WorkspaceDialog);
