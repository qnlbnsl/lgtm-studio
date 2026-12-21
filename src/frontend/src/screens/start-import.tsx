// The command center of a repository that is not imported yet, and the column of the Repository agent
// that does not exist yet.
//
// A repository that was added runs nothing. Its page shows the Start importing panel in place of the
// widgets, and a fixed greeting written by Studio in the agent's column. The Repository agent starts when
// the owner sends a message, and the import starts when the owner presses Start importing. Both read one state of
// the repository, so a loading or failed scan never reads as not imported.
import type { ComponentChildren } from 'preact';
import { useEffect, useState } from 'preact/hooks';
import { type RepositorySetupResponse } from '@lgtm/api/checkouts';
import { Icon, go, href, update, uid } from '../lib';
import { startDefine } from '../define';
import { t } from '../texts';
import { ThreadView, type ThreadRow } from '../thread';
import { actionOptions, requestKey } from '../server/agent-actions';
import { repositoryAgentOf } from '../server/agent-records';
import { expireSession, reason } from '../server/sync';
import { repositoryEntry, type StartView } from './repository-entry';
import { useInventory } from './repository-import';
import { AGENT_BUSY, holdStart, rescan, useScanEpoch, useStartHeld, useStartState } from './start-state';
import type { Machine, Repo, State } from '../types';

// ---- what the panel shows ------------------------------------------------------------

interface Language { name: string; share: number }

const LANGUAGE_OF: Record<string, string> = {
  ts: 'TypeScript', tsx: 'TypeScript', mts: 'TypeScript', cts: 'TypeScript', js: 'JavaScript', jsx: 'JavaScript', mjs: 'JavaScript', cjs: 'JavaScript',
  go: 'Go', py: 'Python', rs: 'Rust', swift: 'Swift', kt: 'Kotlin', java: 'Java', rb: 'Ruby', php: 'PHP', c: 'C', h: 'C', cc: 'C++', cpp: 'C++',
  cs: 'C#', dart: 'Dart', vue: 'Vue', svelte: 'Svelte', scala: 'Scala', ex: 'Elixir', exs: 'Elixir', lua: 'Lua', sh: 'Shell',
};

/**
 * The languages of a scan, as shares of its source files. The scan names each component with its file count and up to four example
 * paths, so a component's files are shared out by the extensions of its examples. The result is an estimate that the bar draws.
 */
export function languagesOf(data: RepositorySetupResponse | undefined): Language[] {
  const weight = new Map<string, number>();
  for (const component of data?.inventory?.components ?? []) {
    const names = component.examples.map((path) => LANGUAGE_OF[path.slice(path.lastIndexOf('.') + 1).toLowerCase()]).filter((n): n is string => !!n);
    for (const name of names) weight.set(name, (weight.get(name) ?? 0) + component.files / component.examples.length);
  }
  const total = [...weight.values()].reduce((a, b) => a + b, 0);
  if (!total) return [];
  const ranked = [...weight].sort((a, b) => b[1] - a[1]);
  const shown = ranked.slice(0, 3).map(([name, w]) => ({ name, share: Math.max(1, Math.round(100 * w / total)) }));
  const rest = 100 - shown.reduce((a, l) => a + l.share, 0);
  return rest > 0 && ranked.length > 3 ? [...shown, { name: t('start_import.other_languages'), share: rest }] : shown;
}

const SAMPLE = { files: 1380, commit: '4e1c9a2', languages: [
  { name: 'TypeScript', share: 58 }, { name: 'Go', share: 27 }, { name: 'Swift', share: 12 }, { name: t('start_import.other_languages'), share: 3 },
] satisfies Language[] };
const LANGUAGE_COLORS = ['var(--color-primary)', 'var(--color-info)', 'var(--color-success)', 'var(--color-line-strong)'];

interface PanelProps {
  name: string; machine: string; title?: string; branch?: string | undefined; commit?: string | undefined; files?: number | undefined; languages: Language[];
  /** The time and the complexity of the import. Nothing is shown until the scan gives them (the estimates of unit 3 go here). */
  estimate?: ComponentChildren;
  /** The Start importing button. It stays disabled while `disabled` is true, and the facts above it say why. */
  start?: { run: () => void; busy: boolean; disabled?: boolean } | undefined;
  restore?: { run: () => void; busy: boolean; disabled?: boolean } | undefined;
  /** Statements above the button, such as where the import is delivered. */
  facts?: ComponentChildren;
  /** What stands in place of the Start importing button, such as the reason that the repository cannot be scanned. */
  notice?: ComponentChildren;
  error?: string | undefined;
}

function StartImportPanel({ name, machine, title, branch, commit, files, languages, estimate, start, restore, facts, notice, error }: PanelProps) {
  return <div class="si" data-start-import><div class="si-in">
    <span class="si-ico"><Icon name="layers" size={22} /></span>
    <div class="si-head">
      <h2 class="si-title">{title ?? t('start_import.title', { name })}</h2>
      <div class="si-facts">
        {files !== undefined && <span><Icon name="file" size={13} />{t('start_import.files', { count: files })}</span>}
        {branch && <span><Icon name="git-branch" size={13} /><span class="mono">{branch}</span></span>}
        {commit && <span><Icon name="git-commit-horizontal" size={13} />{t('start_import.last_commit', { commit: commit.slice(0, 8) })}</span>}
        <span><Icon name="server" size={13} />{machine}</span>
      </div>
    </div>
    {languages.length > 0 && <div class="si-langs" role="img" aria-label={t('start_import.languages_label')}>
      <div class="si-bar">{languages.map((l, i) => <i key={l.name} style={{ width: l.share + '%', background: LANGUAGE_COLORS[i] }} />)}</div>
      <div class="si-key">{languages.map((l, i) => <span key={l.name}><i style={{ background: LANGUAGE_COLORS[i] }} />{l.name} {l.share}%</span>)}</div>
    </div>}
    <div class="si-makes">
      <div class="si-col first"><h3>{t('start_import.first_heading')}</h3><ul>
        <li><Icon name="network" size={14} /><span>{t('start_import.first_map')}</span></li>
        <li><Icon name="book-open" size={14} /><span>{t('start_import.first_guide')}</span></li>
        <li><Icon name="hammer" size={14} /><span>{t('start_import.first_workspace', { machine })}</span></li>
      </ul></div>
      <div class="si-col"><h3>{t('start_import.then_heading')}</h3><ul>
        <li><Icon name="test-tube-diagonal" size={14} /><span>{t('start_import.then_tests')}</span></li>
        <li><Icon name="palette" size={14} /><span>{t('start_import.then_screens')}</span></li>
        <li><Icon name="clock" size={14} /><span>{t('start_import.then_estimates')}</span></li>
      </ul></div>
    </div>
    {error && <p class="error-text" role="alert">{error}</p>}
    {facts}
    {notice}
    {start && <div class="si-go">
      <button type="button" class="btn primary lg" disabled={start.busy || !!start.disabled} aria-busy={start.busy} onClick={start.run}>
        <Icon name="play" size={15} />{start.busy ? t('start_import.starting') : t('start_import.start')}
      </button>
      {estimate && <span class="si-est" data-estimate>{estimate}</span>}
    </div>}
    {restore && <div class="si-go">
      <button type="button" class="btn primary lg" disabled={restore.busy || !!restore.disabled} aria-busy={restore.busy} onClick={restore.run}>
        {restore.busy ? t('start_import.restoring') : t('start_import.restore')}
      </button>
    </div>}
    {start && <p class="si-note"><Icon name="info" size={13} />{t('start_import.note')}</p>}
  </div></div>;
}

// ---- the gate of the command center ----------------------------------------------------

/** A machine of the repository, as its page names it. */
const machineName = (s: State, id: string) => s.machines.find((m) => m.id === id)?.name ?? '';

/**
 * Shows the Start importing panel in place of the command center while the repository is not imported, and the command
 * center otherwise. The greeting of the repository agent reads the same state.
 */
export function StartImportGate({ s, repo, children }: { s: State; repo: Repo; children: ComponentChildren }) {
  const state = useStartState(s, repo);
  const { view } = state;
  const machine = state.client ? machineName(s, state.client) : sampleMachine(s, repo)?.name ?? '';
  const sample = !s.server.repositoryMode;
  switch (view.kind) {
    case 'none': case 'imported': return <>{children}</>;
    case 'loading': return <p class="si-reading" role="status">{t('start_import.reading')}</p>;
    case 'failed': return <FailedScan name={repo.name} machine={machine} error={view.reason} retry={state.scan.refresh} />;
    case 'importing': return <><ImportingNote name={repo.name} project={view.project} />{children}</>;
    case 'finish': return <><p class="si-finish">{t('start_import.finish', { name: repo.name })} <a class="link" href={href(`/r/${repo.id}/settings/import`)}>{t('start_import.review_setup')}</a></p>{children}</>;
    default:
      return sample ? <SamplePanel s={s} repo={repo} machine={machine} />
        : <RealPanel key={state.folder!.id} s={s} repo={repo} folder={state.folder!.id} machine={machine} restoring={view.kind === 'restore'} refreshGate={state.scan.refresh} />;
  }
}

function sampleMachine(s: State, repo: Repo): Machine | undefined {
  return s.machines.find((m) => repo.folders[m.id]) ?? s.machines.find((m) => m.status === 'online') ?? s.machines[0];
}

function ImportingNote({ name, project }: { name: string; project: string }) {
  return <p class="si-finish" role="status">{t('start_import.importing', { name })} {project && <a class="link" href={href(`/p/${project}/center`)}>{t('start_import.open_import')}</a>}</p>;
}

function SamplePanel({ s, repo, machine }: { s: State; repo: Repo; machine: string }) {
  return <StartImportPanel name={repo.name} machine={machine} branch={repo.main} commit={SAMPLE.commit}
    files={SAMPLE.files} languages={SAMPLE.languages}
    start={{ busy: false, run: () => startSampleImport(s, repo.id) }} />;
}

function FailedScan({ name, machine, error, retry }: { name: string; machine: string; error: string; retry: () => void }) {
  return <StartImportPanel name={name} machine={machine} title={t('start_import.title_unknown', { name })} languages={[]} error={error || t('start_import.scan_failed', { name })}
    notice={<div class="si-go"><button type="button" class="btn lg" onClick={retry}>{t('start_import.retry')}</button></div>} />;
}

/** The lines that say where the import is delivered. The request carries exactly these values. */
function deliveryLines(inv: { localImportDelivery: boolean; importGithubRepository: string; branch: string }, machine: string) {
  const lines: string[] = [];
  if (inv.importGithubRepository) lines.push(t('start_import.deliver_github', { branch: inv.branch, repository: inv.importGithubRepository }));
  if (inv.localImportDelivery) lines.push(t('start_import.deliver_local', { branch: inv.branch, machine }));
  if (!lines.length) lines.push(t('start_import.deliver_none', { branch: IMPORT_BRANCH }));
  return lines;
}
const IMPORT_BRANCH = 'lgtm-studio-import';

function RealPanel({ s, repo, folder, machine, refreshGate, restoring }: {
  s: State; repo: Repo; folder: string; machine: string; refreshGate: () => void; restoring: boolean;
}) {
  // One scan gives what the panel shows and what the request carries.
  const facts = { ...useInventory(folder, false, useScanEpoch(repo.id)), refresh: () => rescan(repo.id) };
  const held = useStartHeld(repo.id);
  const [phase, setPhase] = useState<'idle' | 'sending'>('idle');
  const [error, setError] = useState('');
  const data = facts.data;
  const inv = data?.inventory;
  const entry = data && repositoryEntry(data);
  const agent = repositoryAgentOf(s, repo.id);
  const agentState = [data?.agentState, agent?.state].find((state) => !!state && AGENT_BUSY.includes(state)) ?? '';
  // The scan can change what the repository is while the panel is open. Its gate then reads the checkout again.
  const moved = entry?.kind === 'ready' || entry?.kind === 'finish';
  useEffect(() => { if (moved) refreshGate(); }, [moved]);
  const send = async (action: 'start_import' | 'restore') => {
    const scope = facts.scope;
    if (!scope || !inv || phase !== 'idle') return;
    const release = holdStart(repo.id);
    if (!release) return;
    setPhase('sending'); setError('');
    let moveOn = false;
    try {
      const reply = await scope.clients.files.repositorySetup({
        checkout: { place: { case: 'folderId', value: folder } }, action, head: inv.head, expectedBranch: inv.branch,
        ...(action === 'start_import' && { mergeLocalImport: inv.localImportDelivery, expectedImportRepository: inv.importGithubRepository }),
      }, actionOptions(scope, requestKey(), scope.signal));
      if (!scope.isCurrent()) return;
      if (action === 'start_import' && reply.activeImportProjectId) { moveOn = true; go('/p/' + reply.activeImportProjectId + '/center'); }
      else { facts.refresh(); refreshGate(); }
    } catch (e) {
      if (!expireSession(scope, e)) { setError(reason(e)); facts.refresh(); }
    } finally {
      if (!moveOn) release();
      setPhase('idle');
    }
  };
  if (facts.loading || !facts.scope) {
    return <StartImportPanel name={repo.name} machine={machine} title={restoring ? t('start_import.title_saved', { name: repo.name }) : t('start_import.title_unknown', { name: repo.name })}
      languages={[]} notice={<p class="si-reading" role="status">{t('start_import.reading')}</p>} />;
  }
  if (facts.error || !data || !inv || !entry) return <FailedScan name={repo.name} machine={machine} error={facts.error ?? ''} retry={facts.refresh} />;
  if (entry.kind === 'blocked') return <FailedScan name={repo.name} machine={machine} error={entry.reason} retry={facts.refresh} />;
  if (entry.kind === 'importing') return <ImportingNote name={repo.name} project={entry.project} />;
  if (moved) return <p class="si-reading" role="status">{t('start_import.reading')}</p>;
  const languages = languagesOf(data);
  const disabled = phase !== 'idle' || held || !!agentState;
  const busy = phase !== 'idle';
  const common = { name: repo.name, machine, branch: inv.branch, commit: inv.head, files: inv.files, languages, error };
  if (entry.kind === 'restore') {
    return <StartImportPanel {...common} title={t('start_import.title_saved', { name: repo.name })}
      restore={{ busy, disabled, run: () => void send('restore') }}
      notice={<p class="si-finish">{t('start_import.saved', { name: repo.name })}</p>}
      facts={agentState && <p class="si-finish" role="status">{t('start_import.agent_busy', { state: agentState })}</p>} />;
  }
  return <StartImportPanel {...common}
    start={{ busy, disabled, run: () => void send('start_import') }}
    facts={<>
      <ul class="si-delivery" data-delivery>{deliveryLines(inv, machine).map((line) => <li key={line}>{line}</li>)}</ul>
      {agentState && <p class="si-finish" role="status">{t('start_import.agent_busy', { state: agentState })}</p>}
    </>} />;
}

// ---- the column of the Repository agent that does not exist yet ----------------------------------

interface Greeting { name: string; machine: string; branch?: string | undefined; commit?: string | undefined; view: StartView['kind'] }

/** The row that Studio writes first in the column of a repository without an agent. The state of the repository picks the text. */
export function greetingRow(g: Greeting): ThreadRow {
  const where = { name: g.name, machine: g.machine, branch: g.branch, commit: g.commit?.slice(0, 7) };
  const known = !!g.branch && !!g.commit;
  const key = g.view === 'new' || g.view === 'none' ? (known ? 'greeting_new' : 'greeting_where')
    : g.view === 'imported' ? (known ? 'greeting_imported' : 'greeting_imported_where') : 'greeting_' + g.view;
  return { key: 'studio-greeting', kind: 'agent', speaker: 'studio', agent: null, name: 'Studio', text: { mode: 'inert', text: t('start_import.' + key as 'start_import.greeting_new', where) } };
}

interface ColumnProps {
  repoId: string; greeting: Greeting; real: boolean; busy: boolean; status: string; goal: string; canStart: boolean;
  onGoal: (value: string) => void; send: () => void;
  /** The settings under the head, shown when the gear is on. */
  settings?: ComponentChildren; notes?: ComponentChildren;
}

/** The greeting of Studio, and the composer that starts the Repository agent with its first message. */
export function StartColumn({ repoId, greeting, real, busy, status, goal, canStart, onGoal, send, settings, notes }: ColumnProps) {
  const [open, setOpen] = useState(false);
  const name = t('repositories.page.repository_agent');
  const label = t('ui.composer.message_the_name', { name: name.toLowerCase() });
  return <>
    <div class="panel-head">
      <span class="avatar sm"><Icon name="network" size={12} /></span>
      <span class="who truncate">{name}</span>
      <span class="what truncate grow muted" role="status">{status}</span>
      {settings && <button type="button" class="icon-btn" aria-label={t('app.sidebar.settings')} aria-expanded={open}
        disabled={busy} onClick={() => setOpen(!open)}><Icon name="settings" size={15} /></button>}
    </div>
    {open && settings && <div class="col repo-chat-settings">{settings}</div>}
    <ThreadView layout="column" rows={[greetingRow(greeting)]} resetKey={repoId} real={real}
      label={t('mission.lead_rows.conversation_with_the_name', { name: name.toLowerCase() })} empty={t('mission.lead_rows.no_messages')} />
    <form class="mc-box repo-first-message" aria-busy={busy} onSubmit={(e) => { e.preventDefault(); if (canStart && !busy) send(); }}>
      {notes}
      <div class="mc-unit"><div class="composer">
        <textarea aria-label={t('ui.composer.message')} placeholder={label} rows={2} value={goal} disabled={busy}
          onInput={(e) => onGoal(e.currentTarget.value)}
          onKeyDown={(e) => {
            if (e.key === 'Enter' && !e.shiftKey && !e.isComposing) { e.preventDefault(); if (canStart && !busy) send(); }
          }} />
        <div class="tools-row">
          <button type="submit" class="send" aria-label={t('ui.composer.send')} disabled={!canStart || busy}>
            <Icon name="arrow-up" size={15} />
          </button>
        </div>
      </div></div>
    </form>
  </>;
}

// ---- the sample ------------------------------------------------------------------------

/** Gives a sample repository its Repository agent. The import is a separate state of the repository, so the panel stays. */
export function startSampleRepositoryAgent(repoId: string, message?: string): void {
  update((st) => {
    const repo = st.repos.find((r) => r.id === repoId);
    if (!repo || repo.agent) return;
    const aid = repo.id + '-repo';
    repo.agent = aid; st.expanded['repo:' + repo.id] = true;
    st.agents.push({ id: aid, project: 'repository:' + repo.id, team: null, role: 'repository-agent', name: 'Repository agent', harness: 'claude', subscription: 'sub-max', model: 'Opus 5.5', effort: 'Medium', permission: 'Edit files without asking',
      state: 'working', activity: 'Reading the repository', task: null, context: 3, turns: 1, tokens: 0.1, workState: 'working', stalled: false, startedAt: Date.now() });
    const now = Date.now();
    st.threads[aid] = [
      ...(message ? [{ id: uid('m'), type: 'user', ts: now, text: message }] : []),
      { id: uid('m'), type: 'agent', ts: now, text: t('start_import.sample_reply', { name: repo.name }) },
    ];
  });
}

/** Starts the import of a sample repository: an Import project with its Import lead, opened on its Command center. */
export function startSampleImport(s: State, repoId: string): void {
  let opened = '';
  update((st) => {
    const repo = st.repos.find((r) => r.id === repoId);
    if (!repo || repo.sampleImport?.state === 'importing') return;
    const id = uid('p'); const lead = id + '-lead'; const machine = sampleMachine(st, repo);
    st.projects.push({ id, repo: repo.id, name: 'Import', prefix: 'IM', goal: 'Import ' + repo.name, stage: 'Define', phase: 'define', branch: IMPORT_BRANCH,
      folder: `${machine ? repo.folders[machine.id] ?? '' : ''}/.worktrees/${IMPORT_BRANCH}`, machine: machine?.id ?? '', lead, shell: 'zsh', createdAt: Date.now(),
      hasMocks: false, tests: 'on', agentReview: 'on', importRequestId: uid('i') });
    st.agents.push({ id: lead, project: id, team: null, role: 'project-lead', name: 'Import lead', harness: 'claude', subscription: 'sub-max', model: 'Opus 5.5', effort: 'Medium', permission: 'Automatic review',
      state: 'working', activity: 'Reading the repository', task: null, context: 2, turns: 1, tokens: 0, workState: 'working', startedAt: Date.now() });
    st.threads[lead] = [{ id: uid('m'), type: 'agent', ts: Date.now(), text: t('start_import.sample_reply', { name: repo.name }) }];
    st.expanded['repo:' + repo.id] = true; st.expanded['project:' + id] = true;
    startDefine(st, id, 'Import ' + repo.name);
    repo.sampleImport = { state: 'importing', project: id };
    opened = id;
  });
  if (opened) go('/p/' + opened + '/center');
}

/** The column of a sample repository that has no agent yet. */
export function SampleStartColumn({ s, repo }: { s: State; repo: Repo }) {
  const [goal, setGoal] = useState('');
  const state = useStartState(s, repo);
  const machine = sampleMachine(s, repo);
  return <StartColumn repoId={repo.id} real={false} busy={false} status={t('mission.state_word.stopped')} goal={goal} canStart={!!goal.trim()}
    greeting={{ name: repo.name, machine: machine?.name ?? '', branch: repo.main, commit: SAMPLE.commit, view: state.view.kind }}
    onGoal={setGoal} send={() => startSampleRepositoryAgent(repo.id, goal.trim())} />;
}
