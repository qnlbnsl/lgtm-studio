import { useEffect, useRef, useState } from 'preact/hooks';
import type { Chat } from '@lgtm/api/chats';
import type { CreateRepositoryResponse } from '@lgtm/api/projects';
import { closeDialog } from '../actions';
import { FolderPickerDialog } from '../folder-picker';
import { go, href } from '../lib';
import { createRepository, repositoryIntent, requestKey } from '../server/agent-actions';
import { chatsOffered } from '../server/chats';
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
  public: boolean; createRemote: boolean; publish: boolean; key?: string;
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

function CreateRepository({ s }: { s: State }) {
  const [scope] = useState(captureSession);
  const storage = 'repository-creation:' + scope?.url;
  const runners = s.machines.filter(runsAgents);
  const fresh = (): Draft => ({
    runnerId: defaultFolderMachine(runners, runners.find(m => m.here)?.id) || runners[0]?.id || '',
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
  const [chat, selectChat] = useState<Chat>();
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
    save({ ...draft, key: undefined, ...patch });
  };
  useEffect(() => {
    if (draft.key) void run('status');
    return () => current.current?.abort();
  }, []);
  useEffect(() => {
    if (!scope || !hosted) return;
    const controller = new AbortController();
    listGitHubAccounts(scope, controller.signal).then(rows => {
      if (!controller.signal.aborted) list(rows.filter(row => !row.refused));
    }, e => { if (!controller.signal.aborted) fail(reason(e)); });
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
      setup: { parentFolder: draft.parentFolder, files, host: draft.host, owner: draft.owner, account: draft.account,
        public: draft.public, createRemote: draft.createRemote, publish: draft.starter && draft.publish } });
    if (action === 'create') save({ ...draft, files, key });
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
      show(reply);
      if (reply.repository && reply.folder?.runnerId === draft.runnerId) {
        try { sessionStorage.removeItem(storage); } catch { /* The result stays visible. */ }
      }
    } catch (e) {
      if (isCurrent() && !expireSession(scope, e)) fail(reason(e));
    } finally { if (isCurrent()) busy(''); }
  }
  const stop = () => {
    current.current?.abort(); busy(''); cancel(true); fail(''); check('');
    if (draft.key) void run('status');
  };
  const title = t('creation.title');
  const close = () => pending && pending !== 'status' ? stop() : closeDialog();
  if (discuss) return <Dialog title={t('creation.chat')} onClose={() => talk(false)}
    foot={<button class="btn" disabled={sending} onClick={() => talk(false)}>{t('creation.back')}</button>}>
    {chat ? <div style="height:55vh;display:flex;flex-direction:column"><ChatConversation s={s} chat={chat} compact /></div>
      : <StudioSetup s={s} active pending={sending} onPending={send} onCreated={selectChat} close={() => talk(false)}
          opening={{ title, initial: draft.goal, context: t('creation.chat_context'), skillsLevel: '' }} />}
  </Dialog>;
  const saved = result?.repository;
  if (canceled || draft.key && pending !== 'create') return <Dialog title={canceled ? t('creation.canceled') : title} onClose={closeDialog}
    foot={<>
      {!saved && <button class="btn" disabled={!!pending} onClick={() => edit({ ...fresh(), files: undefined })}>{t('creation.reset')}</button>}
      <button class="btn" onClick={closeDialog}>{t('ui.dialog.close')}</button>
      {saved ? <button class="btn primary" onClick={() => {
        chooseCheckout(saved.id, draft.runnerId); closeDialog(); go('/r/' + saved.id + '/center');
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
      {error && <p role="alert">{error}</p>}
      {pending ? <p role="status">{t('creation.checking')}</p> : !saved && <>
        {(!result && draft.key || result?.pending) ? <p>{t('creation.pending')}</p> :
          !result?.folderCreated && !result?.remoteCreated && <p>{t('creation.none')}</p>}
        {draft.key && <button class="btn" onClick={() => void run('status')}>{t('creation.status')}</button>}
      </>}
    </div>
  </Dialog>;

  return <Dialog title={title} onClose={close} foot={<>
    <button class="btn" onClick={stop}>{t('service.watched_add_repository.cancel')}</button>
    <button class="btn primary" disabled={!valid || !!pending} onClick={() => void run(checked ? 'create' : 'check')}>
      {pending === 'check' ? t('creation.checking') : pending ? t('creation.creating') : checked ? t('creation.create') : t('creation.check')}
    </button>
  </>}>
    <fieldset disabled={!!pending} class="col" style="border:0;padding:0;margin:0;min-width:0;gap:var(--space-3);overflow-wrap:anywhere">
      <div class="row wrap">
        {[false, true].map(starter => <label class="row" key={String(starter)}><input type="radio" name="choice" checked={draft.starter === starter}
          onChange={() => edit({ starter, publish: false })} />{starter ? t('creation.starter') : t('creation.clean')}</label>)}
      </div>
      {!draft.starter && <span>{t('creation.empty')}</span>}
      <label class="field">{t('creation.name')}<input class="input" autofocus value={draft.name} maxLength={128}
        onInput={e => edit({ name: e.currentTarget.value, createRemote: false, publish: false })} /></label>
      <label class="field">{t('service.watched_add_repository.machine')}
        <select class="select" value={draft.runnerId} onChange={e => edit({ runnerId: e.currentTarget.value, parentFolder: '' })}>
          {!machine && <option value={draft.runnerId}>{t('creation.missing')}</option>}
          {runners.map(m => <option key={m.id} value={m.id}>{m.name}</option>)}
        </select></label>
      {offline && <p role="status">{t('creation.offline', { machine: machine?.name || draft.runnerId })}</p>}
      <div class="row wrap"><label class="field grow">{t('creation.parent')}
        <input class="input mono" value={draft.parentFolder} placeholder={machine?.workspace || t('creation.default')}
          onInput={e => edit({ parentFolder: e.currentTarget.value })} /></label>
        <button class="btn" disabled={offline} onClick={() => browse(true)}>{t('folder_picker.browse')}</button></div>
      {draft.starter && <>
        <label class="field">{t('creation.goal')}<textarea class="textarea" rows={2} value={draft.goal}
          onInput={e => edit({ goal: e.currentTarget.value })} /></label>
        {chatsOffered() && <button class="btn" onClick={() => talk(true)}>{t('creation.chat')}</button>}
        <label class="field">{t('creation.template')}
          <select class="select" value={draft.template} onChange={e => edit({ template: e.currentTarget.value, files: undefined })}>
            {(['web', 'python', 'go', 'node'] as const).map(item => <option value={item}>{t(`creation.${item}`)}</option>)}
          </select></label>
        <strong>{t('creation.files')}</strong>
        {Object.entries(files).map(([name, data]) => <details key={name}>
          <summary class="mono">{name}</summary>
          <textarea aria-label={name} class="textarea mono" rows={5} value={data} onInput={e => edit({ files: { ...files, [name]: e.currentTarget.value } })} />
          {name !== '.gitignore' && <button class="btn sm" onClick={() => {
            const next = { ...files }; delete next[name]; edit({ files: next });
          }}>{t('creation.remove', { file: name })}</button>}
        </details>)}
        <div class="row"><input class="input mono" aria-label={t('creation.filename')} placeholder={t('creation.filename')}
          value={filename} onInput={e => file(e.currentTarget.value)} />
          <button class="btn" disabled={!/^[a-zA-Z0-9_][a-zA-Z0-9._-]*$/.test(filename) || filename in files || Object.keys(files).length >= 24}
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
        {!accounts.length && <a href={href('/settings?section=connections')} onClick={closeDialog}>{t('service.track_repository.connect_github')}</a>}
        <label class="field">{t('creation.owner')}<input class="input" value={draft.owner}
          onInput={e => edit({ owner: e.currentTarget.value, createRemote: false, publish: false })} /></label>
        <label class="field">{t('creation.visibility')}<select class="select" value={draft.public ? 'public' : 'private'}
          onChange={e => edit({ public: e.currentTarget.value === 'public', createRemote: false, publish: false })}>
          <option value="private">{t('creation.private')}</option><option value="public">{t('creation.public')}</option>
        </select></label>
        <label><input type="checkbox" checked={draft.createRemote} onChange={e => edit({ createRemote: e.currentTarget.checked, publish: false })} /> {t('creation.remote')}</label>
        {draft.starter && <label><input type="checkbox" disabled={!draft.createRemote} checked={draft.publish}
          onChange={e => edit({ publish: e.currentTarget.checked })} /> {t('creation.publish')}</label>}
      </>}
      {checked && <div role="status">{t('creation.available', { machine: machine?.name })}<div class="mono">{checked}</div></div>}
      {error && <p role="alert">{error}</p>}
    </fieldset>
    {browsing && <FolderPickerDialog scope={scope} machine={machine} title={t('folder_picker.browse')} initialPath={draft.parentFolder || machine?.workspace}
      onPick={parentFolder => { edit({ parentFolder }); return ''; }} onClose={() => browse(false)} />}
  </Dialog>;
}

registerDialog('create-repository', CreateRepository);
