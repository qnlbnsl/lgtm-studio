import { go, href } from '../lib';
import { repositoryEntry } from './repository-entry';
import { useEffect, useLayoutEffect, useMemo, useRef, useState } from 'preact/hooks';
import { GitRemoteOperation, GitRemoteState, type RepositorySetupResponse } from '@lgtm/api/checkouts';
import { actionOptions, requestKey } from '../server/agent-actions';
import { toast } from '../actions';
import { t } from '../texts';
import { filesOffered } from '../server/checkouts';
import { captureSession } from '../server/sync';
import { holdStart, type StartState } from './start-state';
import type { Repo, State } from '../types';

const ref = (value: string) => ({ place: { case: 'folderId' as const, value } });

/** Says what an import found in the repository's .lgtm folder: changes that wait for the owner, and files that are not valid. */
export function reportDefinitions(reply: RepositorySetupResponse): void {
  if (reply.proposedDefinitions) toast(t('workflows.list.import_waiting', { count: reply.proposedDefinitions }));
  for (const problem of reply.definitionProblems) toast(problem, 'error');
}

/** `epoch` makes every reader of a checkout scan it again when it changes. */
export function useInventory(folder: string, setupOnly = false, epoch = '') {
  const scope = captureSession();
  const request = useMemo(() => ({ checkout: ref(folder), setupOnly }), [scope, folder, setupOnly, epoch]);
  const [result, setResult] = useState<{ request: typeof request; data?: RepositorySetupResponse; error?: string }>();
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
  return { scope, folder, data: response?.data, error: response?.error, loading: enabled && !response };
}

type Scan = StartState['scan'];
export function RepositorySetupSettings({ s, repo, start }: { s: State; repo: Repo; start: StartState }) {
  const folders = repo.folderRecords ?? [];
  const [picked, choose] = useState('');
  const folder = folders.find(f => f.id === picked) ?? start.folder;
  // Settings can inspect another checkout without moving the agent. Setup changes affect the whole repository.
  const separate = folder?.id !== start.folder?.id;
  const other = useInventory(separate ? folder?.id ?? '' : '', false, start.revision);
  const scan = separate ? { ...other, refresh: start.scan.refresh } : start.scan;
  // Keep this checkout's form mounted across background reads. Only a fresh result can authorize a write.
  const previous = useRef<Pick<Scan, 'scope' | 'folder' | 'data'> | null>(null);
  const last = previous.current;
  const data = scan.data ?? (last && last.scope === scan.scope && last.folder === scan.folder ? last.data : undefined);
  useLayoutEffect(() => { previous.current = { scope: scan.scope, folder: scan.folder, data }; }, [scan.scope, scan.folder, data]);
  const machine = (id: string) => s.machines.find(m => m.id === id)?.name ?? 'Unavailable runner';
  return <section class="page af-page" aria-label="Repository setup">
    <h2>Repository setup</h2>
    {folders.length > 1 && <label>Checkout
      <select class="select" value={folder?.id} onChange={e => choose(e.currentTarget.value)}>
        {folders.map(f => <option key={f.id} value={f.id}>{machine(f.runnerId)}</option>)}
      </select>
    </label>}
    {scan.loading && <p role="status">Reading saved setup…</p>}
    {scan.error && <p role="alert">{scan.error} <button class="btn" type="button" onClick={scan.refresh}>Retry scan</button></p>}
    {folder && data && <ImportPanel repoId={repo.id} key={JSON.stringify([folder.id, data.state, data.inventory?.head, data.summary])}
      scan={{ ...scan, data }} start={start} busyAgent={start.busyAgent(data.agentState)} machine={machine(folder.runnerId)} />}
  </section>;
}

function ImportPanel({ scan: { scope, folder, data, error, loading, refresh }, start, busyAgent, machine, repoId }: { scan: Scan; start: StartState; busyAgent: string; machine?: string; repoId: string }) {
  const inv = data?.inventory;
  const [busy, pending] = useState('');
  const [message, report] = useState('');
  const [parts, changeParts] = useState<string[]>([]);
  const [summary, edit] = useState(data?.summary || '');
  const [design, choose] = useState(inv?.design || '');
  const [screens, select] = useState(inv?.screens || []);
  if (!inv || !data) return null;
  const disabled = !!busy || start.held || loading || !!error;
  const entry = repositoryEntry(data);
  if (entry.kind === 'importing') return entry.project ? <a class="link" href={href(`/p/${entry.project}/center`)}>View active import</a> : <p role="status">An import of this repository is running.</p>;
  if (entry.kind === 'blocked') return <div>
    <p role="alert">{entry.reason}</p>
    <button type="button" class="btn" disabled={disabled} onClick={refresh}>Retry scan</button>
  </div>;
  const ready = data.state === 'ready' && !!data.commit;
  const committed = data.state === 'committed';
  const running = !!busyAgent;
  const apply = async (action: string) => {
    if (!scope || disabled) return;
    const starting = action === 'start_import' || action === 'restore';
    const release = starting ? holdStart(repoId) : undefined;
    if (starting && !release) return;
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
          ...(action === 'start_import' && inv.targetedImport && inv.summary && { importParts: parts }),
          expectedImportRepository: action === 'start_import' ? inv.importGithubRepository : undefined,
          ...(action === 'commit' && { summary, design, screens }) }, options);
        if (scope.isCurrent()) reportDefinitions(result);
        if (result.activeImportProjectId && scope.isCurrent()) {
          refresh();
          go('/p/' + result.activeImportProjectId + '/center');
          return;
        }
      }
      refresh();
    } catch (e) { report(e instanceof Error ? e.message : 'Could not update the setup.'); }
    finally { release?.(); pending(''); }
  };
  const button = (label: string, action: string, unavailable = false) => <button type="button" class="btn" disabled={disabled || unavailable}
    onClick={() => void apply(action)}>{busy === action ? 'Working…' : label}</button>;
  // The first import of a repository starts from the Start importing panel of its Command center.
  if (entry.kind === 'resume') return <a class="link" href={href(`/r/${repoId}/center`)}>Continue the import in the Command center</a>;
  if (entry.kind === 'import') return <p>{machine} · {inv.branch} at {inv.head.slice(0, 8)} is not imported. <a class="link" href={href(`/r/${repoId}/center`)}>Open the Command center</a></p>;
  return <div class="col" style="gap:var(--space-3);overflow-wrap:anywhere">
    <h3>{ready ? 'Repository setup saved' : committed ? 'Setup committed · Choose where to keep it' : inv.summary ? 'Review saved setup' : 'Checkout scan'}</h3>
    <p>{inv.files} source files · {inv.components.length} components · {inv.designs.length} {inv.designs.length === 1 ? 'design' : 'designs'} · {inv.mockups.length} possible screens</p>
    {!!inv.settings.length && <p>{inv.settings.join(' · ')}</p>}
    {machine && running && <p>{machine} stays online until the import finishes.</p>}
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
      </> : !data.state ? <p>This checkout has no repository agent yet.</p>
        : running ? <p role="status">The Repository agent is {busyAgent}, and its questions are in the repository conversation.</p> : <>
          <label>Repository summary<textarea class="textarea" rows={6} value={summary} onInput={e => edit(e.currentTarget.value)} /></label>
          {!!inv.designs.length && <label>Design file<select class="select" value={design} onChange={e => choose(e.currentTarget.value)}>
            <option value="">Skip design</option>{inv.designs.map(name => <option value={name}>{name}</option>)}
          </select></label>}
          {!!inv.mockups.length && <details><summary>Sample screens ({screens.length})</summary>{inv.mockups.map(name =>
            <label><input type="checkbox" checked={screens.includes(name)} onChange={e => select(e.currentTarget.checked ? [...screens, name] : screens.filter(x => x !== name))} /> {name}</label>)}</details>}
          <p>Only this summary, the selected paths and the source revision go into .lgtm/studio.json.</p>
          {button('Commit setup', 'commit', !summary.trim() || !inv.head)}
        </>}
    {inv.repositoryGuide && <details><summary>Repository guide</summary>
      <pre style="white-space:pre-wrap;overflow-wrap:anywhere;max-height:24rem;overflow:auto">{inv.repositoryGuide}</pre></details>}
    {inv.outstandingParts?.length > 0 && <p role="status">Needs a fresh check · {inv.outstandingParts.join(', ')}</p>}
    {!start.hasLiveImport && start.hasCompletedImport && data.directImport && data.state === 'ready' && !data.commit && !inv.summary && inv.branch &&
      <div class="col">
        <p>Start another import from {inv.branch}. The previous import stays available for discussion.</p>
        {inv.importGithubRepository && <span>After review, Studio will push to {inv.importGithubRepository} and request a merge into {inv.branch}.</span>}
        {inv.localImportDelivery && <span>After review, Studio will update the clean local {inv.branch} branch.</span>}
        {button('Start importing', 'start_import', running || inv.changed)}
      </div>}
    {!start.hasLiveImport && data.directImport && inv.targetedImport && inv.summary && !committed &&
      <details><summary>Update part of this import</summary>
        <fieldset class="col" disabled={disabled}>
          <legend>Keep the other parts unchanged</legend>
          {Object.entries({ guide: 'Repository guide', architecture: 'Architecture', dependencies: 'Development environment', tests: 'Test settings', interface: 'Design and interactive previews' }).map(([id, label]) =>
            <label class="row" key={id}><input type="checkbox" checked={parts.includes(id)}
              onChange={e => changeParts(e.currentTarget.checked ? [...parts, id] : parts.filter(p => p !== id))} />{label}</label>)}
          {inv.importGithubRepository && <span>After review, Studio will push to {inv.importGithubRepository} and request a merge into {inv.branch}.</span>}
          {inv.localImportDelivery && <span>After review, Studio will update the clean local {inv.branch} branch.</span>}
          {inv.changed && <p>Local changes are not saved, so an update cannot start.</p>}
          {button('Start selected import', 'start_import', running || !parts.length || inv.changed)}
        </fieldset>
      </details>}
    <div><button type="button" class="btn" disabled={disabled} onClick={refresh}>Refresh scan</button></div>
    {message && <p role="alert">{message}</p>}
  </div>;
}
