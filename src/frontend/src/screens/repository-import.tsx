import { useEffect, useState } from 'preact/hooks';
import { GitRemoteOperation, GitRemoteState, type RepositorySetupResponse } from '@lgtm/api/checkouts';
import { actionOptions, requestKey } from '../server/agent-actions';
import { filesOffered } from '../server/checkouts';
import { captureSession } from '../server/sync';
import { placeOf, repositoryAgentOf } from '../server/agent-records';
import type { Repo, State } from '../types';

const ref = (value: string) => ({ place: { case: 'folderId' as const, value } });

export function useInventory(folder: string, state = '') {
  const [scope] = useState(captureSession);
  const [version, bump] = useState(0);
  const [result, setResult] = useState<{ folder: string; data?: RepositorySetupResponse; error?: string }>();
  const enabled = !!scope && !!folder && filesOffered();
  useEffect(() => {
    if (!enabled || !scope) return;
    const controller = new AbortController();
    const current = () => !controller.signal.aborted && scope.isCurrent();
    scope.clients.files.repositorySetup({ checkout: ref(folder) }, { signal: controller.signal, timeoutMs: 30000 })
      .then(data => { if (current()) setResult({ folder, data }); })
      .catch(e => { if (current()) setResult({ folder, error: e.message || 'Scan failed.' }); });
    return () => controller.abort();
  }, [enabled, folder, scope, version, state]);
  const response = result?.folder === folder ? result : undefined;
  return { scope, folder, data: response?.data, error: response?.error, loading: enabled && !response, refresh: () => bump(n => n + 1) };
}

type Scan = ReturnType<typeof useInventory>;
export function ImportProgress({ s, repo }: { s: State; repo: Repo }) {
  const agent = repositoryAgentOf(s, repo.id);
  const client = agent && placeOf(agent).clientId;
  const folder = repo.folderRecords?.find(f => f.clientId === client);
  const scan = useInventory(folder?.id ?? '', agent?.state);
  if (!agent || !folder || (!scan.data?.state && !scan.error)) return null;
  return <ImportPanel key={folder.id + scan.data?.state + scan.data?.inventory?.head + scan.data?.summary}
    scan={scan} machine={s.machines.find(m => m.id === client)?.name} />;
}

export function ImportPanel({ scan: { scope, folder, data, error, refresh }, machine }: { scan: Scan; machine?: string }) {
  const inv = data?.inventory;
  const [busy, pending] = useState('');
  const [message, report] = useState('');
  const [summary, edit] = useState(data?.summary || '');
  const [design, choose] = useState(inv?.design || '');
  const [screens, select] = useState(inv?.screens || []);
  if (!inv || !data) return error ? <p role="alert">{error} <button class="btn" type="button" onClick={refresh}>Retry scan</button></p> : null;
  const ready = data.state === 'ready';
  const committed = data.state === 'committed';
  const running = ['starting', 'working', 'waiting'].includes(data.agentState);
  const apply = async (action: string) => {
    if (!scope || busy) return;
    pending(action); report('');
    const options = actionOptions(scope, requestKey(), scope.signal);
    const checkout = ref(folder);
    try {
      if (action === 'push') {
        for (let attempt = 0; attempt < 60 && scope.isCurrent(); attempt++) {
          if (attempt) await new Promise(resolve => setTimeout(resolve, 1000));
          const reply = await scope.clients.git.operateGitRemote({ checkout, studioSetup: true,
            operation: GitRemoteOperation.PUSH, expectedHead: inv.head, expectedBranch: inv.branch, upstream: inv.upstream }, options);
          if ([GitRemoteState.SUCCEEDED, GitRemoteState.UP_TO_DATE].includes(reply.state)) { refresh(); return; }
          if (reply.state !== GitRemoteState.PENDING) throw Error(reply.failure || 'Push did not complete. Check the upstream branch and local changes.');
        }
        report('Push is still pending. Refresh to check the result.');
      } else {
        await scope.clients.files.repositorySetup({ checkout, action, head: inv.head,
          ...(action === 'commit' && { summary, design, screens }) }, options);
      }
      refresh();
    } catch (e) { report(e instanceof Error ? e.message : 'Could not update the setup.'); }
    finally { pending(''); }
  };
  const button = (label: string, action: string, disabled = false) => <button type="button" class="btn" disabled={disabled || !!busy}
    onClick={() => void apply(action)}>{busy === action ? 'Working…' : label}</button>;
  return <details class="studio-import" open={!ready}>
    <summary>{ready ? 'Repository setup saved' : committed ? 'Setup committed · Choose where to keep it' : inv.summary ? 'Review saved setup' : 'Repository import'}</summary>
    <p>{inv.files} source files · {inv.components.length} components · {inv.designs.length} designs · {inv.mockups.length} possible screens</p>
    {!!inv.settings.length && <p>{inv.settings.join(' · ')}</p>}
    {machine && !ready && <p>Keep {machine} online until the import finishes.</p>}
    {inv.invalid ? <p role="alert">The committed .lgtm/studio.json is invalid. Repair it and refresh.</p>
      : ready ? <p style="white-space:pre-wrap">{data.summary}</p>
      : committed ? <>
        <p>Commit {data.commit.slice(0, 8)} contains the reviewed .lgtm/studio.json. Other machines can restore it once they pull the commit.</p>
        <div class="import-actions">
          {inv.upstream && button('Push setup to ' + inv.upstream.remote + '/' + inv.branch, 'push', inv.head !== data.commit)}
          {button('Finish locally without pushing', 'finish')}
        </div>
      </> : inv.summary ? <>
        <p style="white-space:pre-wrap">{inv.summary}</p>
        <p>{[inv.design, ...inv.screens].filter(Boolean).join(' · ')}</p>
        {button('Use saved setup', 'restore', running)}
      </> : !data.state ? <p>The import agent will inspect the repository and ask about missing designs and mockups.</p>
        : running ? <p role="status">The import agent is {data.agentState}. Check the conversation for questions.</p> : <>
          <label>Repository summary<textarea class="textarea" rows={6} value={summary} onInput={e => edit(e.currentTarget.value)} /></label>
          {!!inv.designs.length && <label>Design file<select class="select" value={design} onChange={e => choose(e.currentTarget.value)}>
            <option value="">Skip design</option>{inv.designs.map(name => <option value={name}>{name}</option>)}
          </select></label>}
          {!!inv.mockups.length && <details><summary>Sample screens ({screens.length})</summary>{inv.mockups.map(name =>
            <label><input type="checkbox" checked={screens.includes(name)} onChange={e => select(e.currentTarget.checked ? [...screens, name] : screens.filter(x => x !== name))} /> {name}</label>)}</details>}
          <p>Remove any secrets. Only this summary, selected paths and source revision go into .lgtm/studio.json.</p>
          {button('Commit setup', 'commit', !summary.trim() || !inv.head)}
        </>}
    <button type="button" class="btn" disabled={!!busy} onClick={refresh}>Refresh scan</button>
    {message && <p role="alert">{message}</p>}
  </details>;
}
