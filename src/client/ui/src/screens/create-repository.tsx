import { useEffect, useLayoutEffect, useRef, useState } from 'preact/hooks';
import { Code, ConnectError } from '@connectrpc/connect';
import { ChatScope, type Chat } from '@lgtm/api/chats';
import { CreateRepositoryResponseSchema, type CreateRepositoryResponse } from '@lgtm/api/projects';
import { closeDialog } from '../actions';
import { isThisComputer } from '../data';
import { FolderPickerDialog } from '../folder-picker';
import { go, href } from '../lib';
import { createRepository, repositoryIntent, requestKey } from '../server/agent-actions';
import { chatsOffered, useChats } from '../server/chats';
import { connectionsOffered, listGitHubAccounts, type GitHubAccountRow } from '../server/connections';
import { defaultFolderMachine } from '../server/folders';
import { captureSession, expireSession, reason } from '../server/sync';
import { runsAgents } from '../server/tests';
import { t } from '../texts';
import type { State } from '../types';
import { Dialog, registerDialog } from '../ui';
import { StudioSetup } from './global-chat';
import { ChatConversation } from './scoped-chat';
import { chooseCheckout } from './start-state';

type Files = Record<string, string>;
type Draft = {
  runnerId: string; name: string; parentFolder: string; starter: boolean;
  goal: string; template: string; files?: Files; host: string; account: string; owner: string;
  public: boolean; createRemote: boolean; publish: boolean; key?: string; previousKey?: string;
  refusal?: string; unavailable?: string; createdRemotes?: string[]; chatId?: string;
};

function starters({ name, goal, template }: Draft): Files {
  const title = name || goal.trim().split('\n')[0];
  const common = { 'README.md': '# ' + title + '\n\n' + goal.trim() + '\n' };
  const ignore = '.env\n.env.*\n*.log\n.DS_Store\n';
  switch (template) {
    case 'go': return { ...common, 'go.mod': 'module example.com/' + name + '\n\ngo 1.23\n',
      'main.go': 'package main\n\nimport "fmt"\n\nfunc main() {\n\tfmt.Println(' + JSON.stringify(title) + ')\n}\n',
      '.gitignore': ignore + 'bin/\n*.test\n/' + name + '\n' };
    case 'python': return { ...common, 'main.py': 'def main():\n    print(' + JSON.stringify(title) + ')\n\n\nif __name__ == "__main__":\n    main()\n',
      '.gitignore': ignore + '.venv/\n__pycache__/\n*.pyc\n.pytest_cache/\n' };
    case 'node': return { ...common, 'package.json': JSON.stringify({ private: true, type: 'module', scripts: { start: 'node index.js' } }, null, 2) + '\n',
      'index.js': 'console.log(' + JSON.stringify(title) + ');\n', '.gitignore': ignore + 'node_modules/\ndist/\n' };
    default: {
      const heading = title.replaceAll('&', '&amp;').replaceAll('<', '&lt;').replaceAll('>', '&gt;');
      return { ...common, 'index.html': '<!doctype html>\n<meta charset="utf-8">\n<meta name="viewport" content="width=device-width, initial-scale=1">\n<title>' + heading + '</title>\n<h1>' + heading + '</h1>\n',
        '.gitignore': ignore + 'node_modules/\ndist/\n' };
    }
  }
}

function Proposal({ files, proposed, apply }: { files: Files; proposed: Files; apply: () => void }) {
  if (!Object.keys(proposed).length) return null;
  const changes = [...new Set([...Object.keys(files), ...Object.keys(proposed)])]
    .filter(path => files[path] !== proposed[path]);
  if (!changes.length) return null;
  return <section class="col">
    <strong>{t('creation.proposal')}</strong>
    {changes.map(file => <details key={file}>
      <summary>{t(!Object.hasOwn(proposed, file) ? 'creation.removed' : Object.hasOwn(files, file) ? 'creation.changed' : 'creation.added', { file })}</summary>
      <pre class="mono" style="white-space:pre-wrap">{proposed[file] ?? files[file]}</pre>
    </details>)}
    <button class="btn" onClick={apply}>{t('creation.apply')}</button>
  </section>;
}

function CreateRepository({ s }: { s: State }) {
  const [scope] = useState(captureSession);
  const storage = 'repository-creation:' + scope?.url;
  const runners = s.machines.filter(runsAgents);
  const preferred = runners.find(m => m.status === 'online' && isThisComputer(s, m)) ?? runners.find(m => m.role === 'master');
  const fresh = (): Draft => ({
    runnerId: defaultFolderMachine(runners, preferred?.id) || runners[0]?.id || '',
    name: '', parentFolder: '', starter: false, goal: '', template: 'web',
    host: '', account: '', owner: '', public: false, createRemote: false, publish: false,
  });
  const [draft, setDraft] = useState<Draft>(() => {
    try { return JSON.parse(sessionStorage.getItem(storage) || 'null') ?? fresh(); } catch { return fresh(); }
  });
  const [checked, check] = useState('');
  const [pending, busy] = useState('');
  const [error, fail] = useState('');
  const [canceled, cancel] = useState(false);
  const [result, show] = useState<CreateRepositoryResponse>();
  const [accounts, list] = useState<GitHubAccountRow[]>([]);
  const [browsing, browse] = useState(false);
  const [discuss, talk] = useState(false);
  const [created, selectChat] = useState<Chat>();
  const { chats, refresh } = useChats({ scope: ChatScope.GLOBAL });
  const chat = chats.find(c => c.id === draft.chatId) ?? created;
  const proposed = chat?.starterFiles;
  const actionButton = useRef<HTMLButtonElement>(null);
  const [sending, send] = useState(false);
  const [filename, file] = useState('');
  const current = useRef<AbortController | undefined>(undefined);
  const machine = runners.find(m => m.id === draft.runnerId);
  const offline = machine?.status !== 'online';
  const files = draft.starter ? draft.files ?? starters(draft) : {};
  const hosted = !!draft.host;
  const valid = !!scope && !!machine && !offline && !!draft.name.trim() && (!draft.starter || !!draft.goal.trim())
    && (!hosted || !!draft.owner.trim() && !!draft.account && draft.createRemote);
  const save = (d: Draft) => {
    setDraft(d);
    try { sessionStorage.setItem(storage, JSON.stringify(d)); } catch { /* Keep the in-memory draft. */ }
  };
  const edit = (patch: Partial<Draft>) => {
    check(''); fail(''); show(undefined); cancel(false);
    const next = { ...draft, previousKey: draft.key ?? draft.previousKey, key: undefined, refusal: undefined, unavailable: undefined, ...patch };
    if (patch.files || patch.goal !== undefined) next.publish = false;
    if (draft.files && (patch.name !== undefined || patch.goal !== undefined)) {
      const original = starters(draft);
      const defaults = starters(next);
      next.files = Object.fromEntries(Object.entries(draft.files).map(([path, text]) =>
        [path, original[path] === text ? defaults[path] : text]));
    }
    save(next);
  };
  useEffect(() => {
    if (draft.key && !draft.refusal) void run('status');
    return () => current.current?.abort();
  }, []);
  useLayoutEffect(() => {
    if (!pending && checked) actionButton.current?.focus();
  }, [pending, checked]);
  useEffect(() => {
    if (!scope || !hosted) return;
    const controller = new AbortController();
    listGitHubAccounts(scope, controller.signal).then(rows => {
      if (!controller.signal.aborted) list(rows.filter(row => !row.refused));
    }, e => { if (!controller.signal.aborted && !expireSession(scope, e)) fail(t('creation.accounts_failed')); });
    return () => controller.abort();
  }, [scope, hosted]);

  async function run(action: 'check' | 'create' | 'status') {
    if (!scope?.isCurrent()) return;
    current.current?.abort();
    const controller = new AbortController();
    current.current = controller;
    const statusOnly = action === 'status';
    const checkOnly = action === 'check';
    const key = checkOnly ? requestKey() : draft.key ?? requestKey();
    const intent = repositoryIntent({ runnerId: draft.runnerId, name: draft.name, statusOnly, checkOnly,
      setup: { previousKey: draft.previousKey, parentFolder: draft.parentFolder, files, host: draft.host, owner: draft.owner, account: draft.account,
        public: draft.public, createRemote: draft.createRemote, publish: draft.starter && draft.publish } });
    if (action === 'create') save({ ...draft, key, refusal: undefined, unavailable: undefined });
    busy(action); fail(''); if (!statusOnly) cancel(false);
    const isCurrent = () => current.current === controller && scope.isCurrent() && !controller.signal.aborted;
    try {
      const reply = await createRepository({ ...intent, key }, { scope, signal: controller.signal, isCurrent });
      if (!reply || !isCurrent()) return;
      if (checkOnly) {
        // Keep the exact parent even if the machine default changes before creation.
        const prefix = reply.destination.slice(0, -draft.name.length);
        const root = prefix === '/' || /^[A-Za-z]:[\\/]$/.test(prefix);
        save({ ...draft, parentFolder: root ? prefix : prefix.slice(0, -1) });
        check(reply.destination);
        return;
      }
      if (statusOnly && !reply.pending && !reply.folderCreated && !reply.remoteCreated && !reply.repository) {
        cancel(false); check(''); show(undefined);
        save({ ...draft, key, refusal: draft.unavailable || t('creation.none') });
        return;
      }
      show(reply);
      if (reply.repository && !reply.publicationFailed && reply.folder?.runnerId === draft.runnerId) {
        try { sessionStorage.removeItem(storage); } catch { /* The result stays visible. */ }
      }
    } catch (e) {
      if (!isCurrent() || expireSession(scope, e)) return;
      const refused = e instanceof ConnectError && [Code.InvalidArgument, Code.AlreadyExists, Code.FailedPrecondition,
        Code.PermissionDenied, Code.NotFound, Code.ResourceExhausted].includes(e.code);
      if (refused) {
        const message = e.code === Code.ResourceExhausted ? t('creation.too_large') : reason(e);
        cancel(false); check('');
        if (checkOnly) fail(message);
        else {
          const remote = e.findDetails(CreateRepositoryResponseSchema)[0]?.remoteCreated;
          const createdRemotes = remote ? [...new Set([...(draft.createdRemotes ?? []), remote])] : draft.createdRemotes;
          save({ ...draft, key, refusal: message, createdRemotes });
        }
      } else if (e instanceof ConnectError && e.code === Code.Unavailable) {
        const message = /^(The machine |GitHub|The server )/.test(e.rawMessage) ? reason(e) : t('server.sync.reason.the_server_did_not_answer');
        if (action === 'create') save({ ...draft, key, unavailable: message, refusal: undefined });
        else fail(message);
      } else if (checkOnly) fail(t('server.sync.reason.the_server_did_not_answer'));
    } finally { if (isCurrent()) busy(''); }
  }
  const stop = () => {
    if (!pending && (draft.refusal || !draft.key && JSON.stringify(draft) === JSON.stringify(fresh()))) return closeDialog();
    current.current?.abort(); busy(''); cancel(true); fail(''); check('');
    if (draft.key && !draft.refusal) void run('status');
  };
  const title = t('creation.title');
  const close = () => pending && pending !== 'status' ? stop() : closeDialog();
  const back = () => { talk(false); refresh(); };
  if (discuss) return <Dialog title={t('creation.chat')} onClose={back}
    foot={<button class="btn" disabled={sending} onClick={back}>{t('creation.back')}</button>}>
    {chat ? <div style="height:55vh;display:flex;flex-direction:column"><ChatConversation s={s} chat={chat} compact /></div>
      : <StudioSetup s={s} active pending={sending} onPending={send} onCreated={c => { selectChat(c); save({ ...draft, chatId: c.id }); }} close={back}
          opening={{ starter: true, title, initial: draft.goal, skillsLevel: '', context: t('creation.chat_context') + '\n'
            + JSON.stringify({ name: draft.name, goal: draft.goal, starter: draft.template, files: Object.keys(files) }) }} />}
  </Dialog>;
  const saved = result?.repository;
  const leave = () => {
    if (saved) {
      try { sessionStorage.removeItem(storage); } catch { /* No draft storage. */ }
    }
    closeDialog();
  };
  if (canceled || draft.key && !draft.refusal && pending !== 'create') return <Dialog title={canceled ? t('creation.canceled') : title} onClose={closeDialog}
    foot={<>
      {!saved && <button class="btn" disabled={!!pending} onClick={() => { save(fresh()); show(undefined); cancel(false); selectChat(undefined); file(''); fail(''); check(''); }}>{t('creation.reset')}</button>}
      <button class="btn" onClick={leave}>{t(result?.publicationFailed ? 'creation.keep' : 'ui.dialog.close')}</button>
      {result?.publicationFailed && <button class="btn" disabled={!!pending || offline} onClick={() => void run('create')}>{t('creation.retry')}</button>}
      {saved ? <button class="btn primary" onClick={() => {
        chooseCheckout(saved.id, draft.runnerId); leave(); go('/r/' + saved.id + '/center');
      }}>{t('creation.open')}</button> : <button class="btn primary" disabled={!!pending || (offline && !!draft.key)} onClick={() => {
        cancel(false); if (draft.key) void run('create');
      }}>{draft.key ? t('creation.retry') : t('creation.edit')}</button>}
    </>}>
    <div class="col" style="overflow-wrap:anywhere;gap:var(--space-3)">
      <strong>{draft.name} · {machine?.name ?? draft.runnerId}</strong>
      {result?.folderCreated && <p>{t('creation.folder_created')} · {result.destination}</p>}
      {result?.remoteCreated && <p>{t('creation.remote_created')} · {result.remoteCreated}</p>}
      {result?.published && <p>{t('creation.published')}</p>}
      {result?.publicationFailed && <p role="alert">{t('creation.publication_failed')}</p>}
      {saved && <p role="status">{t('creation.registered')}</p>}
      {(error || !saved && draft.unavailable) && <p role="alert">{error || draft.unavailable}</p>}
      {pending ? <p role="status">{t('creation.checking')}</p> : !saved && <>
        {(!result && draft.key || result?.pending) ? <p>{t('creation.pending')}</p> :
          !result?.folderCreated && !result?.remoteCreated && <p>{t('creation.none')}</p>}
        {draft.key && <button class="btn" onClick={() => void run('status')}>{t('creation.status')}</button>}
      </>}
    </div>
  </Dialog>;

  const problem = draft.refusal || error;
  const field = /token|account.*(connect|invalid)/i.test(problem) || problem === t('creation.accounts_failed') ? 'account'
    : /GitHub|organization|owner/i.test(problem) && !/already exists/i.test(problem) ? 'owner'
    : /starter|bytes|gitignore/i.test(problem) ? 'files' : /name|already exists/i.test(problem) ? 'name'
    : /machine.*(connected|removed|found|agents)/i.test(problem) ? 'machine' : 'parent';
  const refusal = (name: string) => problem && field === name && <p role="alert">{problem}</p>;
  const retry = !!draft.refusal && !!draft.key;
  return <Dialog title={title} initialFocus="#creation-name" onClose={close} foot={<>
    <button class="btn" onClick={stop}>{t('service.watched_add_repository.cancel')}</button>
    <button ref={actionButton} class="btn primary" disabled={!valid || !!pending} onClick={() => void run(checked || retry ? 'create' : 'check')}>
      {pending === 'check' ? t('creation.checking') : pending ? t('creation.creating') : retry ? t('creation.retry') : checked ? t('creation.create') : t('creation.check')}
    </button>
  </>}>
    <fieldset disabled={!!pending} class="col" style="border:0;padding:0;margin:0;min-width:0;gap:var(--space-3);overflow-wrap:anywhere">
      {draft.createdRemotes?.map(remote => <p key={remote} role="status">{t('creation.remote_created')} · {remote}</p>)}
      <div class="row wrap">
        {[false, true].map(starter => <label class="row" key={String(starter)}><input type="radio" name="choice" checked={draft.starter === starter}
          onChange={() => edit({ starter, publish: false })} />{starter ? t('creation.starter') : t('creation.clean')}</label>)}
      </div>
      {!draft.starter && <span>{t('creation.empty')}</span>}
      <label class="field">{t('creation.name')}<input id="creation-name" class="input" value={draft.name} maxLength={128}
        onInput={e => edit({ name: e.currentTarget.value, createRemote: false, publish: false })} /></label>
      {refusal('name')}
      <label class="field">{t('service.watched_add_repository.machine')}
        <select class="select" value={draft.runnerId} onChange={e => edit({ runnerId: e.currentTarget.value, parentFolder: '' })}>
          {!machine && <option value={draft.runnerId}>{t('creation.missing')}</option>}
          {runners.map(m => <option key={m.id} value={m.id}>{m.name}</option>)}
        </select></label>
      {refusal('machine')}
      {offline && <p role="status">{t('creation.offline', { machine: machine?.name || draft.runnerId })}</p>}
      <div class="row wrap"><label class="field grow">{t('creation.parent')}
        <input class="input mono" value={draft.parentFolder} placeholder={machine?.workspace || t('creation.default')}
          onInput={e => edit({ parentFolder: e.currentTarget.value })} /></label>
        <button class="btn" disabled={offline} onClick={() => browse(true)}>{t('folder_picker.browse')}</button></div>
      {refusal('parent')}
      {draft.starter && <>
        <label class="field">{t('creation.goal')}<textarea class="textarea" rows={2} value={draft.goal}
          onInput={e => edit({ goal: e.currentTarget.value })} /></label>
        {chatsOffered() && <button class="btn" onClick={() => talk(true)}>{t('creation.chat')}</button>}
        <label class="field">{t('creation.template')}
          <select class="select" value={draft.template} onChange={e => {
            if (draft.files && !confirm(t('creation.replace'))) { e.currentTarget.value = draft.template; return; }
            edit({ template: e.currentTarget.value, files: undefined, publish: false });
          }}>
            {(['web', 'python', 'go', 'node'] as const).map(item => <option value={item}>{t(`creation.${item}`)}</option>)}
          </select></label>
        {proposed && <Proposal files={files} proposed={proposed} apply={() => edit({ files: proposed, publish: false })} />}
        <strong>{t('creation.files')}</strong>
        {refusal('files')}
        {Object.entries(files).map(([name, data]) => <details key={name}>
          <summary class="mono">{name}</summary>
          <textarea aria-label={name} class="textarea mono" rows={5} value={data} onInput={e => edit({ files: { ...files, [name]: e.currentTarget.value } })} />
          {name !== '.gitignore' && <button class="btn sm" onClick={() => {
            const next = { ...files }; delete next[name]; edit({ files: next });
          }}>{t('creation.remove', { file: name })}</button>}
        </details>)}
        <div class="row"><input class="input mono" aria-label={t('creation.filename')} placeholder={t('creation.filename')}
          value={filename} onInput={e => file(e.currentTarget.value)} />
          <button class="btn" disabled={filename.length > 512 || filename.split('/').length > 16 || !filename.split('/').every(part => /^[a-zA-Z0-9_][a-zA-Z0-9._-]{0,127}$/.test(part) && !part.endsWith('.'))
            || Object.keys(files).some(path => path.toLowerCase() === filename.toLowerCase()) || Object.keys(files).length >= 24}
            onClick={() => { edit({ files: { ...files, [filename]: '' } }); file(''); }}>{t('creation.more')}</button></div>
      </>}
      {connectionsOffered() && <label class="field">{t('creation.host')}
        <select class="select" value={draft.host} onChange={e => edit({ host: e.currentTarget.value, account: '', owner: '', public: false, createRemote: false, publish: false })}>
          <option value="">{t('creation.local')}</option><option value="github.com">{t('creation.github')}</option>
        </select></label>}
      {hosted && <>
        <label class="field">{t('service.track_repository.github_account')}
          <select class="select" value={draft.account} onChange={e => edit({ account: e.currentTarget.value, owner: e.currentTarget.value, createRemote: false, publish: false })}>
            <option value="" />{accounts.map(a => <option value={a.login}>{a.login}</option>)}
          </select></label>
        {refusal('account')}
        {!accounts.length && <a href={href('/settings?section=connections')} onClick={closeDialog}>{t('service.track_repository.connect_github')}</a>}
        <label class="field">{t('creation.owner')}<input class="input" value={draft.owner}
          onInput={e => edit({ owner: e.currentTarget.value, createRemote: false, publish: false })} /></label>
        {refusal('owner')}
        <label class="field">{t('creation.visibility')}<select class="select" value={draft.public ? 'public' : 'private'}
          onChange={e => edit({ public: e.currentTarget.value === 'public', createRemote: false, publish: false })}>
          <option value="private">{t('creation.private')}</option><option value="public">{t('creation.public')}</option>
        </select></label>
        <label><input type="checkbox" checked={draft.createRemote} onChange={e => edit({ createRemote: e.currentTarget.checked, publish: false })} /> {t('creation.remote')}</label>
        {draft.starter && <label><input type="checkbox" disabled={!draft.createRemote} checked={draft.publish}
          onChange={e => edit({ publish: e.currentTarget.checked })} /> {t('creation.publish')}</label>}
      </>}
      {checked && <div role="status">{t('creation.available', { machine: machine?.name })}<div class="mono">{checked}</div></div>}
    </fieldset>
    {browsing && <FolderPickerDialog scope={scope} machine={machine} title={t('folder_picker.browse')} initialPath={draft.parentFolder || machine?.workspace}
      onPick={parentFolder => { edit({ parentFolder }); return ''; }} onClose={() => browse(false)} />}
  </Dialog>;
}

registerDialog('create-repository', CreateRepository);
