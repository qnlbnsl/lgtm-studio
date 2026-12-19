import { go, href } from '../lib';
import { repositoryEntry } from './repository-entry';
import { useEffect, useMemo, useState } from 'preact/hooks';
import { GitRemoteOperation, GitRemoteState, type RepositorySetupResponse } from '@lgtm/api/checkouts';
import { actionOptions, requestKey } from '../server/agent-actions';
import { filesOffered } from '../server/checkouts';
import { captureSession } from '../server/sync';
import { placeOf, repositoryAgentOf } from '../server/agent-records';
import type { Repo, State } from '../types';

const ref = (value: string) => ({ place: { case: 'folderId' as const, value } });

export function useInventory(folder: string, setupOnly = false) {
  const [scope] = useState(captureSession);
  const [version, bump] = useState(0);
  const request = useMemo(() => ({ checkout: ref(folder), setupOnly }), [folder, setupOnly, version]);
  const [result, setResult] = useState<{ request: typeof request; polls?: number; data?: RepositorySetupResponse; error?: string }>();
  const enabled = !!scope && !!folder && filesOffered();
  useEffect(() => {
    if (!enabled || !scope) return;
    const controller = new AbortController();
    const current = () => !controller.signal.aborted && scope.isCurrent();
    scope.clients.files.repositorySetup(request, { signal: controller.signal, timeoutMs: 30000 })
      .then(data => { if (current()) setResult({ request, data }); })
      .catch(e => { if (current()) setResult({ request, error: e.message || 'Scan failed.' }); });
    return () => controller.abort();
  }, [enabled, request, scope]);
  const response = enabled && result?.request === request ? result : undefined;
  useEffect(() => {
    if (response?.data?.basicPublication !== 'pushing' || !scope) return;
    const polls = response.polls ?? 0;
    if (polls >= 32) {
      setResult({ request, error: 'The push is still pending. Refresh to check its status.' });
      return;
    }
    const controller = new AbortController();
    const timer = setTimeout(async () => {
      try {
        // A push result needs only the committed setup and its receipt.
        const data = await scope.clients.files.repositorySetup({ ...request, setupOnly: true },
          { signal: controller.signal, timeoutMs: 30000 });
        if (scope.isCurrent() && !controller.signal.aborted) setResult({ request, data, polls: polls + 1 });
      } catch {
        if (scope.isCurrent() && !controller.signal.aborted) setResult({ request, error: 'Refresh to check the basic setup push.' });
      }
    }, 4000);
    return () => { clearTimeout(timer); controller.abort(); };
  }, [response, scope, request]);
  return { scope, folder, data: response?.data, error: response?.error, loading: enabled && !response, refresh: () => bump(n => n + 1) };
}

export type BasicAction = 'merge_basic_github' | 'own_basic_merge' | 'retry_basic_push';

export function basicFields(action: string, data?: RepositorySetupResponse) {
  if (action === 'skip_import') return { basicDestination: data?.inventory?.importGithubRepository };
  if (['merge_basic_github', 'own_basic_merge', 'retry_basic_push'].includes(action)) {
    return { basicDestination: data?.basicDestination, expectedBasicRemote: data?.basicRemote, expectedBasicCommit: data?.commit };
  }
  return {};
}

export function BasicPublication({ data, busy, act }: {
  data: RepositorySetupResponse; busy: boolean; act: (action: BasicAction) => void;
}) {
  const inv = data.inventory;
  if (!inv?.importGithubRepository || inv.basicSetup) return null;
  const state = data.basicPublication;
  if (!state) return !data.commit ? <span>Skipping pushes only .lgtm/studio.json to lgtm-studio-import on {inv.importGithubRepository}. You decide who merges it.</span> : null;
  if (data.basicDestination !== inv.importGithubRepository || data.basicBranch !== inv.branch || data.basicBase !== inv.head) {
    return <span role="alert">The destination changed. The basic setup stays on its original branch.</span>;
  }
  if (state === 'pushing') return <span role="status">Pushing basic setup to {data.basicDestination}…</span>;
  if (state === 'merged') return <span>GitHub merged basic setup into {inv.branch}. Update this checkout before starting a full import.</span>;
  const blocked = state === 'blocked';
  const compare = 'https://github.com/' + data.basicDestination + '/compare/' + data.basicBase + '...' + data.basicRemote;
  return <div class="col" style="gap:var(--space-2)">
    {data.basicProblem && <span role="alert">{data.basicProblem}</span>}
    {!blocked && <strong>{state === 'manual' ? 'You’re handling the merge.' : 'Who should merge basic setup into ' + inv.branch + '?'}</strong>}
    <div class="row wrap">
      {blocked ? <button type="button" class="btn sm" disabled={busy} onClick={() => act('retry_basic_push')}>Retry basic push</button> : <>
        <button type="button" class="btn sm primary" disabled={busy} onClick={() => act('merge_basic_github')}>{state === 'merging' ? 'Check merge' : 'Merge for me'}</button>
        {state === 'published' && <button type="button" class="btn sm" disabled={busy} onClick={() => act('own_basic_merge')}>I’ll merge it</button>}
        <a class="link" href={compare} target="_blank" rel="noopener noreferrer">View changes</a>
      </>}
    </div>
  </div>;
}

type Scan = ReturnType<typeof useInventory>;
// The repository agent has no authority to start an import as a work
// project. Let the owner review the current checkout and destination in
// the same setup view used for a first import, without parsing chat text.
export function SkippedImportLink({ repo, client }: { repo: Repo; client: string }) {
  const folder = repo.folderRecords?.find(f => f.clientId === client);
  const { data } = useInventory(folder?.id ?? '', true);
  const entry = data && repositoryEntry(data);
  if (entry?.kind !== 'basic' || entry.pending) return null;
  return <a class="link" href={href(`/r/${repo.id}/settings/import`)}>Start import</a>;
}

export function RepositorySetupSettings({ s, repo }: { s: State; repo: Repo }) {
  const agent = repositoryAgentOf(s, repo.id);
  const client = agent && placeOf(agent).clientId;
  const folders = repo.folderRecords ?? [];
  const [picked, choose] = useState('');
  const folder = folders.find(f => f.id === picked) ?? folders.find(f => f.clientId === client) ?? folders[0];
  const scan = useInventory(folder?.id ?? '');
  const machine = (id: string) => s.machines.find(m => m.id === id)?.name ?? 'Unavailable client';
  return <section class="page af-page" aria-label="Repository setup">
    <h2>Repository setup</h2>
    {folders.length > 1 && <label>Checkout
      <select class="select" value={folder?.id} onChange={e => choose(e.currentTarget.value)}>
        {folders.map(f => <option key={f.id} value={f.id}>{machine(f.clientId)}</option>)}
      </select>
    </label>}
    {scan.loading ? <p role="status">Reading saved setup…</p> : folder &&
      <ImportPanel key={JSON.stringify([folder.id, scan.data?.state, scan.data?.inventory?.head, scan.data?.summary])}
        scan={scan} machine={machine(folder.clientId)} />}
  </section>;
}

function ImportPanel({ scan: { scope, folder, data, error, refresh }, machine }: { scan: Scan; machine?: string }) {
  const inv = data?.inventory;
  const [busy, pending] = useState('');
  const [message, report] = useState('');
  const [parts, changeParts] = useState<string[]>([]);
  const [summary, edit] = useState(data?.summary || '');
  const [design, choose] = useState(inv?.design || '');
  const [screens, select] = useState(inv?.screens || []);
  if (!inv || !data) return error ? <p role="alert">{error} <button class="btn" type="button" onClick={refresh}>Retry scan</button></p> : null;
  const entry = repositoryEntry(data);
  if (entry.kind === 'active') return <a class="link" href={href(`/p/${entry.project}/status`)}>View active import</a>;
  if (entry.kind === 'blocked') return <div>
    <p role="alert">{entry.reason}</p>
    <button type="button" class="btn" onClick={refresh}>Retry scan</button>
  </div>;
  const ready = data.state === 'ready' && !!data.commit;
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
        const result = await scope.clients.files.repositorySetup({ checkout, action, head: inv.head, expectedBranch: inv.branch,
          mergeLocalImport: action === 'start_import' && inv.localImportDelivery,
          ...basicFields(action, data),
          ...(action === "start_import" && inv.targetedImport && !inv.basicSetup && inv.summary && { importParts: parts }),
          expectedImportRepository: action === 'start_import' ? inv.importGithubRepository : undefined,
          ...((action === 'start_import' || action === 'merge_basic') && { expectedBasicCommit: data.commit }),
          ...(action === 'commit' && { summary, design, screens }) }, options);
        if (result.activeImportProjectId && scope.isCurrent()) {
          go('/p/' + result.activeImportProjectId + '/end-result');
          return;
        }
      }
      refresh();
    } catch (e) { report(e instanceof Error ? e.message : 'Could not update the setup.'); }
    finally { pending(''); }
  };
  const button = (label: string, action: string, disabled = false) => <button type="button" class="btn" disabled={disabled || !!busy}
    onClick={() => void apply(action)}>{busy === action ? 'Working…' : label}</button>;
  if (entry.kind === 'basic' || (entry.kind === 'import' && data.directImport)) {
    const pendingSetup = entry.kind === 'basic' && entry.pending;
    return <div class="col" style="gap:var(--space-3);overflow-wrap:anywhere">
      <h3>{entry.kind === 'import' ? 'Set up this repository' : pendingSetup ? 'Finish basic setup' : 'Basic setup saved'}</h3>
      <p>{machine} · {inv.branch} at {inv.head.slice(0, 8)} → lgtm-studio-import</p>
      <p>Import starts a separate project using the high-complexity planning models. Skipping saves only the basic setup.</p>
      <BasicPublication data={data} busy={!!busy || running} act={apply} />
      <div class="row wrap">
        {inv.importGithubRepository && <span>After review, Studio will push the full import to {inv.importGithubRepository} on GitHub and merge a pull request into {inv.branch} when repository rules allow. Your local checkout stays unchanged.</span>}
        {inv.localImportDelivery && <span>After review, Studio will merge a full import into {inv.branch} if the local branch is clean and unchanged.</span>}
        {entry.kind === 'basic' && !pendingSetup && inv.localImportDelivery && !inv.basicSetup && button('Merge basic setup into ' + inv.branch, 'merge_basic', running || inv.changed)}
        {!pendingSetup && button('Start import', 'start_import', running || ['pushing', 'merging', 'merged'].includes(data.basicPublication) && !inv.basicSetup)}
        {entry.kind === 'import' && button('Skip for now', 'skip_import', running)}
        {pendingSetup && button('Retry basic setup', 'skip_import', running)}
      </div>
      {running && <p>Wait for the repository agent to finish before changing setup.</p>}
      {message && <p role="alert">{message} <button type="button" class="btn sm" onClick={refresh}>Refresh setup</button></p>}
    </div>;
  }
  return <div class="col" style="gap:var(--space-3);overflow-wrap:anywhere">
    <h3>{ready ? 'Repository setup saved' : committed ? 'Setup committed · Choose where to keep it' : inv.summary ? 'Review saved setup' : 'Checkout scan'}</h3>
    <p>{inv.files} source files · {inv.components.length} components · {inv.designs.length} {inv.designs.length === 1 ? 'design' : 'designs'} · {inv.mockups.length} possible screens</p>
    {!!inv.settings.length && <p>{inv.settings.join(' · ')}</p>}
    {machine && running && <p>Keep {machine} online until the import finishes.</p>}
    {ready ? <p style="white-space:pre-wrap">{data.summary}</p>
      : committed ? <>
        <p>Commit {data.commit.slice(0, 8)} contains the reviewed .lgtm/studio.json. Other machines can restore it once they pull the commit.</p>
        <div class="row wrap">
          {inv.upstream && button('Push setup to ' + inv.upstream.remote + '/' + inv.branch, 'push', inv.head !== data.commit)}
          {button('Finish locally without pushing', 'finish')}
        </div>
      </> : inv.summary ? <>
        <p style="white-space:pre-wrap">{inv.summary}</p>
        <p>{[inv.design, ...inv.screens].filter(Boolean).join(' · ')}</p>
        {button('Use saved setup', 'restore', running)}
      </> : !data.state ? <p>Start the repository agent to review this checkout.</p>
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
    {inv.repositoryGuide && <details><summary>Repository guide</summary>
      <pre style="white-space:pre-wrap;overflow-wrap:anywhere;max-height:24rem;overflow:auto">{inv.repositoryGuide}</pre></details>}
    {inv.outstandingParts?.length > 0 && <p role="status">Needs a fresh check · {inv.outstandingParts.join(', ')}</p>}
    {data.directImport && inv.targetedImport && inv.summary && !inv.basicSetup && !committed &&
      <details><summary>Update part of this import</summary>
        <fieldset class="col" disabled={!!busy}>
          <legend>Keep the other parts unchanged</legend>
          {Object.entries({ guide: 'Repository guide', architecture: 'Architecture', dependencies: 'Development environment', tests: 'Test settings', interface: 'Design and interactive previews' }).map(([id, label]) =>
            <label class="row" key={id}><input type="checkbox" checked={parts.includes(id)}
              onChange={e => changeParts(e.currentTarget.checked ? [...parts, id] : parts.filter(p => p !== id))} />{label}</label>)}
          {inv.importGithubRepository && <span>After review, Studio will push to {inv.importGithubRepository} and request a merge into {inv.branch}.</span>}
          {inv.localImportDelivery && <span>After review, Studio will update the clean local {inv.branch} branch.</span>}
          {inv.changed && <p>Save local changes before starting an update.</p>}
          {button('Start selected import', 'start_import', running || !parts.length || inv.changed)}
        </fieldset>
      </details>}
    <div><button type="button" class="btn" disabled={!!busy} onClick={refresh}>Refresh scan</button></div>
    {message && <p role="alert">{message}</p>}
  </div>;
}
