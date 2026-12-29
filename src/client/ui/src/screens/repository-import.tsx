import { StudioTriggers } from './studio-triggers';
import { go, href } from '../lib';
import { repositoryEntry } from './repository-entry';
import { useEffect, useLayoutEffect, useMemo, useRef, useState } from 'preact/hooks';
import { GitRemoteOperation, GitRemoteState, type RepositorySetupResponse } from '@lgtm/api/checkouts';
import { ConnectError } from '@connectrpc/connect';
import { actionOptions, requestKey } from '../server/agent-actions';
import { toast } from '../actions';
import { t } from '../texts';
import { filesOffered } from '../server/checkouts';
import { captureSession, reason } from '../server/sync';
import { holdStart, useImportChoices, type StartState } from './start-state';
import type { Repo, State } from '../types';
import { ImportLeadField, useImportLead } from './import-lead';

const ref = (value: string) => ({ place: { case: 'folderId' as const, value } });

/** Says what an import found in the repository's .lgtm folder: changes that wait for the owner, and files that are not valid. */
export function reportDefinitions(reply: RepositorySetupResponse): void {
  if (reply.proposedDefinitions) toast(t('workflows.list.import_waiting', { count: reply.proposedDefinitions }));
  for (const problem of reply.definitionProblems) toast(problem, 'error');
}

/** `epoch` makes every reader of a checkout scan it again when it changes. */
export function useInventory(folder: string, setupOnly = false, epoch = '') {
  const scope = captureSession();
  const enabled = !!scope && !!folder && filesOffered();
  const request = useMemo(() => ({ checkout: ref(folder), setupOnly }), [scope, folder, setupOnly, enabled, epoch]);
  const [result, setResult] = useState<{ request: typeof request; data?: RepositorySetupResponse; error?: string }>();
  const reading = useRef<AbortController | null>(null);
  // Changing checkout cancels the old read. A new epoch of the same checkout waits for it to finish.
  useEffect(() => () => {
    reading.current?.abort();
    reading.current = null;
  }, [scope, folder, setupOnly, enabled]);
  const response = enabled && result?.request === request ? result : undefined;
  useEffect(() => {
    if (!enabled || !scope || response || reading.current) return;
    const controller = new AbortController();
    reading.current = controller;
    const finish = (answer: { data?: RepositorySetupResponse; error?: string }) => {
      if (controller.signal.aborted || !scope.isCurrent()) return;
      reading.current = null;
      if (answer.data?.definitionProblems?.length || answer.data?.proposedDefinitions) reportDefinitions(answer.data);
      setResult({ request, ...answer });
    };
    scope.clients.files.repositorySetup(request, { signal: controller.signal, timeoutMs: 30000 })
      .then(data => finish({ data }), e => finish({ error: e.message || t('repository_import.use_inventory.scan_failed') }));
  }, [enabled, request, scope, result]);
  return { scope, folder, setupOnly, data: response?.data, error: response?.error, loading: enabled && !response };
}

/** Only the repository pages retain a display copy. The workflow editor only gets a current response. */
export function useDisplayedInventory(scan: ReturnType<typeof useInventory>) {
  const previous = useRef<typeof scan | null>(null);
  const last = previous.current;
  const same = last && last.scope === scan.scope && last.folder === scan.folder;
  // Retain the successful response with its own level of detail across pending and failed reads.
  const kept = scan.data ? scan : same && (scan.loading || scan.error) ? last : null;
  useLayoutEffect(() => { previous.current = kept; }, [kept]);
  return { ...scan, data: kept?.setupOnly && !scan.setupOnly ? undefined : kept?.data };
}

type Scan = StartState['scan'];
export function RepositorySetupSettings({ s, repo, start }: { s: State; repo: Repo; start: StartState }) {
  const folders = repo.folderRecords ?? [];
  const [picked, choose] = useState('');
  const folder = folders.find(f => f.id === picked) ?? start.folder;
  // Settings can inspect another checkout without moving the agent. Setup changes affect the whole repository.
  const separate = folder?.id !== start.folder?.id;
  const other = useDisplayedInventory(useInventory(separate ? folder?.id ?? '' : '', false, start.revision));
  const scan = separate ? { ...other, refresh: start.scan.refresh } : start.scan;
  const { data } = scan;
  const machine = (id: string) => s.machines.find(m => m.id === id)?.name ?? t('repository_import.repository_setup_settings.unavailable_runner');
  return <section class="page af-page" aria-label={t('repository_import.repository_setup_settings.repository_setup')}>
    <h2>{t('repository_import.repository_setup_settings.repository_setup')}</h2>
    {folders.length > 1 && <label>{t('repository_import.repository_setup_settings.checkout')}
      <select class="select" value={folder?.id} onChange={e => choose(e.currentTarget.value)}>
        {folders.map(f => <option key={f.id} value={f.id}>{machine(f.runnerId)}</option>)}
      </select>
    </label>}
    {scan.loading && <p role="status">{t('repository_import.repository_setup_settings.reading_saved_setup')}</p>}
    {(scan.error || data?.setupProblem) && <p role="alert">{scan.error || data?.setupProblem} <button class="btn" type="button" onClick={scan.refresh}>{t('repository_import.repository_setup_settings.retry_scan')}</button></p>}
    {folder && data && <ImportPanel s={s} client={folder.runnerId} repoId={repo.id} key={JSON.stringify([folder.id, data.state, data.inventory?.head, data.summary])}
      scan={scan} start={start} busyAgent={start.busyAgent(data.agentState)} machine={machine(folder.runnerId)} />}
  </section>;
}

function ImportPanel({ s, client, scan: { scope, folder, data, error, loading, refresh }, start, busyAgent, machine, repoId }: { scan: Scan; start: StartState; busyAgent: string; machine?: string; repoId: string; s: State; client: string }) {
  const inv = data?.inventory;
  const [busy, pending] = useState('');
  const [message, report] = useState('');
  // This panel is mounted again for every new state of the checkout. What the owner chose or wrote stays.
  const { choices, keep, done } = useImportChoices(folder);
  const parts = choices.parts ?? [];
  const summary = choices.summary ?? data?.summary ?? '';
  const design = choices.design ?? inv?.design ?? '';
  const screens = choices.screens ?? inv?.screens ?? [];
  const actionTriggers = choices.triggers ?? [];
  const lead = useImportLead(s, scope, data, client, folder, message, () => report(''));
  if (!inv || !data) return null;
  const disabled = !!busy || start.held || loading || !!error;
  const entry = repositoryEntry(data);
  if (entry.kind === 'importing') return entry.project ? <a class="link" href={href(`/p/${entry.project}/center`)}>{t('repository_import.import_panel.view_active_import')}</a> : <p role="status">{t('repository_import.import_panel.an_import_of_this_repository_is')}</p>;
  if (entry.kind === 'blocked') return <div>
    <p role="alert">{entry.reason}</p>
    <button type="button" class="btn" disabled={disabled} onClick={refresh}>{t('repository_import.import_panel.retry_scan')}</button>
  </div>;
  const ready = data.state === 'ready' && !!data.commit && !data.savedSetupDiffers;
  const committed = data.state === 'committed';
  const running = !!busyAgent;
  const apply = async (action: string) => {
    if (!scope || disabled || action === 'start_import' && lead.held) return;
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
          if (reply.state !== GitRemoteState.PENDING) throw Error(reply.failure || t('repository_import.import_panel.push_did_not_complete_check_the'));
        }
        report(t('repository_import.import_panel.push_is_still_pending_refresh_to'));
      } else {
        const result = await scope.clients.files.repositorySetup({ checkout, action, head: inv.head, expectedBranch: inv.branch,
          mergeLocalImport: action === 'start_import' && inv.localImportDelivery,
          ...(action === 'start_import' && inv.targetedImport && inv.summary && { importParts: parts }),
          ...(action === 'start_import' && lead.request),
          expectedImportRepository: action === 'start_import' ? inv.importGithubRepository : undefined,
          ...(action === 'commit' && { summary, design, screens, actionTriggers }),
          ...(action === 'start_import' && !inv.summary && { actionTriggers }) }, options);
        if (scope.isCurrent()) reportDefinitions(result);
        if (result.activeImportProjectId || action === 'commit') done();
        if (result.activeImportProjectId && scope.isCurrent()) {
          refresh();
          go('/p/' + result.activeImportProjectId + '/center');
          return;
        }
      }
      refresh();
    } catch (e) { report(e instanceof ConnectError ? reason(e) : e instanceof Error ? e.message : t('repository_import.import_panel.could_not_update_the_setup')); }
    finally { release?.(); pending(''); }
  };
  const button = (label: string, action: string, unavailable = false) => <button type="button" class="btn" disabled={disabled || unavailable || action === 'start_import' && lead.held}
    onClick={() => void apply(action)}>{busy === action ? t('repository_import.import_panel.working') : label}</button>;
  // The first import of a repository starts from the Start importing panel of its Command center.
  if (entry.kind === 'resume') return <a class="link" href={href(`/r/${repoId}/center`)}>{t('repository_import.import_panel.continue_the_import_in_the_command')}</a>;
  if (entry.kind === 'import') return <p>{t('repository_import.import_panel.machine_branch_at_slice_is_not', { machine, branch: inv.branch, slice: inv.head.slice(0, 8) }) + ' '}<a class="link" href={href(`/r/${repoId}/center`)}>{t('repository_import.import_panel.open_the_command_center')}</a></p>;
  return <div class="col" style="gap:var(--space-3);overflow-wrap:anywhere">
    <h3>{ready ? t('repository_import.import_panel.repository_setup_saved') : committed ? t('repository_import.import_panel.setup_committed_choose_where_to_keep') : inv.summary ? t('repository_import.import_panel.review_saved_setup') : t('repository_import.import_panel.checkout_scan')}</h3>
    <p>{t('repository_import.import_panel.files_source_files_components_designs_mockups', { count: inv.designs.length, files: inv.files, components: inv.components.length, designs: inv.designs.length, mockups: inv.mockups.length })}</p>
    {!!inv.settings.length && <p>{inv.settings.join(' · ')}</p>}
    {machine && running && <p>{t('repository_import.import_panel.machine_stays_online_until_the_import', { machine })}</p>}
    {inv.summary ? <StudioTriggers data={data} disabled={disabled || committed} folder={loading || error ? undefined : folder} refresh={refresh} />
      : <StudioTriggers data={data} disabled={disabled} stage={(items) => keep({ triggers: items })} staged={choices.triggers} />}
    {ready ? <p style="white-space:pre-wrap">{data.summary}</p>
      : committed ? <>
        <p>{t('repository_import.import_panel.commit_slice_contains_the_reviewed_lgtm', { slice: data.commit.slice(0, 8) })}</p>
        <div class="row wrap">
          {inv.upstream && button(t('repository_import.import_panel.push_setup_to_remote_branch', { remote: inv.upstream.remote, branch: inv.branch }), 'push', inv.head !== data.commit)}
          {button(t('repository_import.import_panel.finish_locally_without_pushing'), 'finish')}
        </div>
      </> : inv.summary ? <>
        <p style="white-space:pre-wrap">{inv.summary}</p>
        <p>{[inv.design, ...inv.screens].filter(Boolean).join(' · ')}</p>
        {button(t('repository_import.import_panel.use_saved_setup'), 'restore', running)}
      </> : !data.state ? <p>{t('repository_import.import_panel.this_checkout_has_no_repository_agent')}</p>
        : running ? <p role="status">{t('repository_import.import_panel.the_repository_agent_is_busy_agent', { busy_agent: busyAgent })}</p> : <>
          <label>{t('repository_import.import_panel.repository_summary')}<textarea class="textarea" rows={6} value={summary} onInput={e => keep({ summary: e.currentTarget.value })} /></label>
          {!!inv.designs.length && <label>{t('repository_import.import_panel.design_file')}<select class="select" value={design} onChange={e => keep({ design: e.currentTarget.value })}>
            <option value="">{t('repository_import.import_panel.skip_design')}</option>{inv.designs.map(name => <option value={name}>{name}</option>)}
          </select></label>}
          {!!inv.mockups.length && <details><summary>{t('repository_import.import_panel.sample_screens', { screens: screens.length })}</summary>{inv.mockups.map(name =>
            <label><input type="checkbox" checked={screens.includes(name)} onChange={e => keep({ screens: e.currentTarget.checked ? [...screens, name] : screens.filter(x => x !== name) })} /> {name}</label>)}</details>}
          {button(t('repository_import.import_panel.commit_setup'), 'commit', !summary.trim() || !inv.head)}
        </>}
    {inv.repositoryGuide && <details><summary>{t('repository_import.import_panel.repository_guide')}</summary>
      <pre style="white-space:pre-wrap;overflow-wrap:anywhere;max-height:24rem;overflow:auto">{inv.repositoryGuide}</pre></details>}
    {inv.outstandingParts?.length > 0 && <p role="status">{t('repository_import.import_panel.needs_a_fresh_check_join', { join: inv.outstandingParts.join(', ') })}</p>}
    {!start.hasLiveImport && start.hasCompletedImport && data.directImport && data.state === 'ready' && !data.commit && !inv.summary && inv.branch &&
      <div class="col">
        <p>{t('repository_import.import_panel.start_another_import_from_branch_the', { branch: inv.branch })}</p>
        {inv.importGithubRepository && <span>{t('repository_import.import_panel.after_review_studio_will_push_to', { import_github_repository: inv.importGithubRepository, branch: inv.branch })}</span>}
        {inv.localImportDelivery && <span>{t('repository_import.import_panel.after_review_studio_will_update_the', { branch: inv.branch })}</span>}
        <ImportLeadField s={s} lead={lead} disabled={disabled} />
        {button(t('repository_import.import_panel.start_importing'), 'start_import', running || inv.changed)}
      </div>}
    {!start.hasLiveImport && data.directImport && inv.targetedImport && inv.summary && !committed &&
      <details><summary>{t('repository_import.import_panel.update_part_of_this_import')}</summary>
        <fieldset class="col" disabled={disabled}>
          <legend>{t('repository_import.import_panel.keep_the_other_parts_unchanged')}</legend>
          {Object.entries({ guide: t('repository_import.import_panel.repository_guide'), architecture: t('repository_import.import_panel.architecture'), dependencies: t('repository_import.import_panel.dependencies'), tests: t('repository_import.import_panel.tests'), interface: t('repository_import.import_panel.interface') }).map(([id, label]) =>
            <label class="row" key={id}><input type="checkbox" checked={parts.includes(id)}
              onChange={e => keep({ parts: e.currentTarget.checked ? [...parts, id] : parts.filter(p => p !== id) })} />{label}</label>)}
          {inv.importGithubRepository && <span>{t('repository_import.import_panel.after_review_studio_will_push_to', { import_github_repository: inv.importGithubRepository, branch: inv.branch })}</span>}
          {inv.localImportDelivery && <span>{t('repository_import.import_panel.after_review_studio_will_update_the', { branch: inv.branch })}</span>}
          {inv.changed && <p>{t('repository_import.import_panel.local_changes_are_not_saved_so')}</p>}
          <ImportLeadField s={s} lead={lead} disabled={disabled} />
          {button(t('repository_import.import_panel.start_selected_import'), 'start_import', running || !parts.length || inv.changed)}
        </fieldset>
      </details>}
    <div><button type="button" class="btn" disabled={disabled} onClick={refresh}>{t('repository_import.import_panel.refresh_scan')}</button></div>
    {lead.failure && <p role="alert">{lead.failure}</p>}
  </div>;
}
