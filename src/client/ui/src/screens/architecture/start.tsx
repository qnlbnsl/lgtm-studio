// The views of an analysis: the start panel, a job at work, a job that ended badly, and the strips above a graph.
//
// The owner decided on 2026-12-15 that an analysis starts only when a person asks for it. Nothing in this file starts
// one by itself. The start panel lists the checkouts once the page knows that there is no graph. It measures a
// checkout only after the person chose it. `onStart` runs only from the Start, Retry and Refresh buttons.
import { useEffect, useRef, useState } from 'preact/hooks';
import { ArchitectureJobStage, type ArchitectureEstimate, type ArchitectureFreshness, type ArchitectureGraphInfo, type ArchitectureJob } from '@lgtm/api/architecture';
import type { Checkout, CheckoutRef } from '@lgtm/api/checkouts';
import { cx, href, Icon, useOutside } from '../../lib';
import { ArchitectureJobState, estimateAnalysis, jobRunning, scanCheckouts, choiceOfJob, type AnalysisChoice } from '../../server/architecture';
import { refKey } from '../../server/checkouts';
import { reason, type SessionScope } from '../../server/sync';
import { t } from '../../texts';
import type { State } from '../../types';
import { fileSize } from '../../ui';
import { AccountFields, useAccount } from './account';
import { agentTimeText, costText, failureText, freshnessView, incompleteView, scanShare, scanTimeText, shortRevision, stageWord } from './logic';

/** Starts an analysis with what the person chose. The page owns the call, its request key and its failure. */
export type StartAnalysis = (choice: AnalysisChoice) => void;

interface EstimateView { estimate?: ArchitectureEstimate; error: string; reading: boolean }

/** Measures one checkout while `checkout` is set. The measurement counts tracked files and reads no content. */
function useEstimate(scope: SessionScope | null, repositoryId: string, checkout: CheckoutRef | undefined, online: boolean): EstimateView {
  const [view, setView] = useState<EstimateView>({ error: '', reading: false });
  const key = refKey(checkout);
  useEffect(() => {
    if (!scope || !checkout || !key || !online) { setView({ error: '', reading: false }); return undefined; }
    const stop = new AbortController();
    setView({ error: '', reading: true });
    estimateAnalysis(scope, repositoryId, checkout, stop.signal).then(
      (estimate) => { if (!stop.signal.aborted) setView({ ...(estimate && { estimate }), error: estimate ? '' : reason(undefined), reading: false }); },
      (error) => { if (!stop.signal.aborted) setView({ error: reason(error), reading: false }); },
    );
    return () => stop.abort();
  }, [scope, repositoryId, key, online]);
  return view;
}

function Facts({ rows }: { rows: [string, string | false | undefined][] }) {
  return <dl class="arch-facts">
    {rows.filter(([, value]) => !!value).map(([label, value]) => <div key={label}><dt>{label}</dt><dd>{value}</dd></div>)}
  </dl>;
}

function EstimateFacts({ view, useAgent, refresh }: { view: EstimateView; useAgent: boolean; refresh: boolean }) {
  if (view.reading) return <p class="arch-note" role="status">{t('architecture.start.measuring')}</p>;
  if (view.error) return <p class="arch-note error" role="alert">{t('architecture.start.estimate_failed', { reason: view.error })}</p>;
  const e = view.estimate;
  if (!e) return null;
  return <div class="arch-estimate" aria-label={t('architecture.start.estimate')}>
    <Facts rows={[
      [t('architecture.start.fact_files'), t('architecture.start.fact_files_value', { count: e.files, size: fileSize(Number(e.bytes)) })],
      [t('architecture.start.fact_revision'), (shortRevision(e.revision) || t('architecture.fresh.no_revision')) + (e.dirty ? ' · ' + t('architecture.start.fact_dirty') : '')],
      [t('architecture.start.fact_scan_time'), scanTimeText(e)],
      [t('architecture.start.fact_cached'), e.filesCached > 0 && t('architecture.start.fact_cached_value', { count: e.filesCached })],
      [t('architecture.start.fact_agent'), useAgent ? t('architecture.start.fact_agent_value', { time: agentTimeText(e) }) : t('architecture.start.fact_agent_none')],
    ]} />
    {refresh && <p class="arch-note">{t('architecture.refresh.estimate_note')}</p>}
  </div>;
}

/** The choice between an agent that names the parts and a drawing from the scan alone. */
function AgentChoice({ useAgent, onChange, name, disabled }: { useAgent: boolean; onChange: (useAgent: boolean) => void; name: string; disabled: boolean }) {
  return <fieldset class="arch-options" disabled={disabled}>
    <legend class="label">{t('architecture.start.who_names_the_parts')}</legend>
    <label class="arch-option">
      <input type="radio" name={name} checked={useAgent} onChange={() => onChange(true)} />
      <span><strong>{t('architecture.start.with_agent')}</strong><span class="muted">{t('architecture.start.with_agent_hint')}</span></span>
    </label>
    <label class="arch-option">
      <input type="radio" name={name} checked={!useAgent} onChange={() => onChange(false)} />
      <span><strong>{t('architecture.start.scan_only')}</strong><span class="muted">{t('architecture.start.scan_only_hint')}</span></span>
    </label>
  </fieldset>;
}

interface StartProps {
  s: State;
  scope: SessionScope | null;
  repositoryId: string;
  /** True while the Start call is on its way, or while a job runs. Start is disabled meanwhile. */
  busy: boolean;
  /** Why the last Start call failed. */
  error: string;
  onStart: StartAnalysis;
}

/** The honest start: what Architecture shows, what the first analysis reads and costs, and one deliberate Start. */
export function StartPanel({ s, scope, repositoryId, busy, error, onStart }: StartProps) {
  const [checkouts, setCheckouts] = useState<Checkout[]>();
  const [listError, setListError] = useState('');
  const [turn, setTurn] = useState(0);
  const [chosen, choose] = useState('');
  const [useAgent, setUseAgent] = useState(true);
  useEffect(() => {
    if (!scope) return undefined;
    const stop = new AbortController();
    setListError('');
    scanCheckouts(scope, repositoryId, stop.signal).then(
      (list) => { if (!stop.signal.aborted) setCheckouts(list); },
      (e) => { if (!stop.signal.aborted) setListError(reason(e)); },
    );
    return () => stop.abort();
  }, [scope, repositoryId, turn]);
  const checkout = checkouts?.find((c) => refKey(c.ref) === chosen);
  const estimate = useEstimate(scope, repositoryId, checkout?.ref, !!checkout?.online);
  const account = useAccount(s, scope, checkout?.runnerId ?? '', checkout?.runnerName ?? '', !!checkout && useAgent);
  const ready = !!checkout && checkout.online && (!useAgent || account.valid) && !busy;
  const why = !checkout ? t('architecture.start.choose_first')
    : !checkout.online ? t('architecture.start.runner_offline', { runner: checkout.runnerName })
    : useAgent && !account.valid ? t('architecture.start.account_first') : '';
  const start = () => {
    if (!ready || !checkout) return;
    onStart({ checkout: checkout.ref, useAgent, refresh: false, ...(useAgent ? account.choice : { harness: '', signInId: '', modelId: '', effortId: '' }) });
  };
  return <form class="arch-start" aria-label={t('architecture.start.title')} onSubmit={(e) => { e.preventDefault(); start(); }}>
    <header>
      <Icon name="network" size={20} class="faint" />
      <h2>{t('architecture.start.title')}</h2>
    </header>
    <p>{t('architecture.start.what_it_shows')}</p>
    <p class="muted">{t('architecture.start.what_it_reads')}</p>
    <p class="muted">{t('architecture.start.what_it_costs')}</p>

    <fieldset class="arch-options" disabled={busy}>
      <legend class="label">{t('architecture.start.checkout')}</legend>
      {listError && <p class="arch-note error" role="alert">{listError}{' '}
        <button type="button" class="link" onClick={() => setTurn(turn + 1)}>{t('action_runs.retry')}</button></p>}
      {!listError && !checkouts && <p class="arch-note" role="status">{t('app.app.loading')}</p>}
      {checkouts && !checkouts.length && <p class="arch-note warn" role="status">{t('architecture.start.no_checkout')}{' '}
        <a class="link" href={href('/machines')}>{t('ui.page_names.machines')}</a></p>}
      {checkouts?.map((c) => {
        const key = refKey(c.ref);
        return <label key={key} class="arch-option">
          <input type="radio" name="arch-checkout" checked={chosen === key} onChange={() => choose(key)} />
          <span>
            <strong>{c.label}{c.branch ? ' · ' + c.branch : ''}</strong>
            <span class={cx(c.online ? 'muted' : 'warn-text')}>
              {c.online ? t('architecture.start.on_runner', { runner: c.runnerName }) : t('architecture.start.on_runner_offline', { runner: c.runnerName })}
            </span>
          </span>
        </label>;
      })}
    </fieldset>

    {checkout && !checkout.online && <p class="arch-note warn" role="status">{t('architecture.start.runner_offline', { runner: checkout.runnerName })}</p>}
    {checkout && <EstimateFacts view={estimate} useAgent={useAgent} refresh={false} />}

    {checkout && <AgentChoice name="arch-agent" useAgent={useAgent} onChange={setUseAgent} disabled={busy} />}
    {checkout && useAgent && <AccountFields view={account} disabled={busy} />}

    {error && <p class="arch-note error" role="alert">{error}</p>}
    <div class="arch-actions">
      <button type="submit" class="btn primary" disabled={!ready}>
        <Icon name="play" size={13} />{useAgent ? t('architecture.start.start_with_agent') : t('architecture.start.start_scan_only')}
      </button>
      {why && <span class="muted" role="status">{why}</span>}
    </div>
  </form>;
}

interface JobProps {
  job: ArchitectureJob;
  /** True while the Cancel call is on its way. */
  cancelling: boolean;
  onCancel: () => void;
  /** A note of the page, such as a Start that found a job already running. */
  notice?: string;
}

function Progress({ job }: { job: ArchitectureJob }) {
  const share = scanShare(job);
  return <div class="arch-progress">
    <div class="progress" role="progressbar" aria-label={t('architecture.job.progress')} aria-valuemin={0} aria-valuemax={job.filesTotal || undefined}
      aria-valuenow={job.filesTotal ? job.filesDone : undefined} aria-valuetext={job.filesTotal ? t('architecture.job.files_of', { done: job.filesDone, total: job.filesTotal }) : stageWord(job.stage)}>
      <i class={cx(share === null && 'active')} style={{ width: share === null ? '100%' : Math.round(share * 100) + '%' }} />
    </div>
  </div>;
}

function jobFacts(job: ArchitectureJob): [string, string | false | undefined][] {
  return [
    [t('architecture.job.fact_files'), job.filesTotal > 0 && t('architecture.job.files_of', { done: job.filesDone, total: job.filesTotal })],
    [t('architecture.job.fact_reused'), job.filesReused > 0 && t('architecture.job.reused', { count: job.filesReused })],
    [t('architecture.job.fact_cost'), costText(job)],
    [t('architecture.job.fact_runner'), job.runnerName],
    [t('architecture.job.fact_revision'), shortRevision(job.revision)],
  ];
}

/** A first analysis at work. A reload returns to this view, because the server owns the job. */
export function RunningPanel({ job, cancelling, onCancel, notice }: JobProps) {
  const title = job.review ? t('architecture.review.running') : job.blueprint ? t('architecture.blueprint.running') : job.refresh ? t('architecture.job.title_refresh') : t('architecture.job.title');
  return <section class="arch-start" aria-label={job.blueprint ? title : t('architecture.job.title')}>
    <header>
      <Icon name="loader-circle" size={20} class="spin faint" />
      <h2>{title}</h2>
    </header>
    {notice && <p class="arch-note info" role="status">{notice}</p>}
    <p role="status" aria-live="polite"><strong>{stageWord(job.stage)}</strong>{job.activity ? ' · ' + job.activity : ''}</p>
    <Progress job={job} />
    <Facts rows={jobFacts(job)} />
    <p class="muted">{t('architecture.job.you_can_leave')}</p>
    <div class="arch-actions">
      <button type="button" class="btn" disabled={cancelling} onClick={onCancel}><Icon name="circle-stop" size={13} />{t('architecture.job.cancel')}</button>
    </div>
  </section>;
}

interface EndedProps extends StartProps { job: ArchitectureJob }

/** A first analysis that failed or was cancelled: the reason, Retry with the same choices, and the start panel to change them. */
export function EndedPanel(props: EndedProps) {
  const { job, busy, onStart } = props;
  const [changing, change] = useState(false);
  const cancelled = job.state === ArchitectureJobState.CANCELLED;
  return <div class="arch-ended">
    <section class="arch-start" aria-label={cancelled ? t('architecture.job.title_cancelled') : t('architecture.job.title_failed')}>
      <header>
        <Icon name={cancelled ? 'circle-stop' : 'triangle-alert'} size={20} class={cancelled ? 'faint' : 'error-text'} />
        <h2>{cancelled ? t('architecture.job.title_cancelled') : t('architecture.job.title_failed')}</h2>
      </header>
      <p role={cancelled ? 'status' : 'alert'}>{failureText(job)}</p>
      <Facts rows={jobFacts(job).slice(2)} />
      {props.error && !changing && <p class="arch-note error" role="alert">{props.error}</p>}
      {/* A blueprint keeps no specification on its job, so it starts again from its own form. */}
      {!job.blueprint && <div class="arch-actions">
        <button type="button" class="btn primary" disabled={busy} onClick={() => onStart(choiceOfJob(job))}>
          <Icon name="rotate-ccw" size={13} />{t('architecture.job.retry')}
        </button>
        <button type="button" class="btn" aria-expanded={changing} onClick={() => change(!changing)}>{t('architecture.job.change_choices')}</button>
        <span class="muted">{job.useAgent ? t('architecture.job.retry_hint_agent') : t('architecture.job.retry_hint_scan')}</span>
      </div>}
    </section>
    {changing && <StartPanel {...props} />}
  </div>;
}

interface JobStripProps {
  job: ArchitectureJob | undefined;
  busy: boolean;
  cancelling: boolean;
  error: string;
  notice: string;
  onCancel: () => void;
  onStart: StartAnalysis;
}

/** The job beside a saved graph, in one line. The graph stays fully usable while the job runs. */
export function JobStrip({ job, busy, cancelling, error, notice, onCancel, onStart }: JobStripProps) {
  const [hidden, hide] = useState('');
  if (!job || hidden === job.id + job.state) return error ? <p class="arch-strip error" role="alert">{error}</p> : null;
  if (jobRunning(job)) {
    return <div class="arch-strip run" role="status" aria-label={t('architecture.job.title_refresh')}>
      <Icon name="loader-circle" size={14} class="spin" />
      <span class="arch-strip-text">
        <strong>{job.review ? t('architecture.review.strip_running') : job.blueprint ? t('architecture.blueprint.strip_running') : job.refresh ? t('architecture.job.strip_refreshing') : t('architecture.job.strip_running')}</strong>
        {' '}{stageWord(job.stage)}
        {job.stage === ArchitectureJobStage.DESCRIBING && job.descriptionsRequired > 0
          ? ' · ' + t('architecture.job.described_of', { done: job.descriptionsDone, total: job.descriptionsRequired })
          : job.filesTotal > 0 && ' · ' + t('architecture.job.files_of', { done: job.filesDone, total: job.filesTotal })}
        {job.filesReused > 0 && ' · ' + t('architecture.job.reused', { count: job.filesReused })}
        {' · '}{costText(job)}{notice && ' · ' + notice}
      </span>
      <Progress job={job} />
      <button type="button" class="btn sm" disabled={cancelling} onClick={onCancel}>{t('architecture.job.cancel')}</button>
    </div>;
  }
  const close = <button type="button" class="btn sm ghost icon" aria-label={t('architecture.words.dismiss')} onClick={() => hide(job.id + job.state)}><Icon name="x" size={13} /></button>;
  if (job.state === ArchitectureJobState.FAILED || job.state === ArchitectureJobState.CANCELLED) {
    const cancelled = job.state === ArchitectureJobState.CANCELLED;
    return <div class={cx('arch-strip', cancelled ? 'quiet' : 'error')} role={cancelled ? 'status' : 'alert'}>
      <Icon name={cancelled ? 'circle-stop' : 'triangle-alert'} size={14} />
      <span class="arch-strip-text">{failureText(job)} {job.review ? t('architecture.review.kept') : job.blueprint ? t('architecture.blueprint.kept') : cancelled && job.graphId ? '' : t('architecture.job.graph_kept')}{error && ' ' + error}</span>
      {!job.blueprint && <button type="button" class="btn sm" disabled={busy} onClick={() => onStart(choiceOfJob(job))}>{t('architecture.job.retry')}</button>}
      {close}
    </div>;
  }
  // A job that left its graph incomplete says why in the strip of the graph.
  if (job.state === ArchitectureJobState.SUCCEEDED && job.warnings.length && !job.incompleteSentence) {
    return <div class="arch-strip warn" role="status">
      <Icon name="info" size={14} />
      <span class="arch-strip-text">{job.warnings.join(' ')}</span>
      {close}
    </div>;
  }
  return error ? <p class="arch-strip error" role="alert">{error}</p> : null;
}

interface IncompleteProps {
  graph: ArchitectureGraphInfo;
  job: ArchitectureJob | undefined;
  /** True when the person reads an earlier graph. */
  earlier: boolean;
  busy: boolean;
  onStart: StartAnalysis;
}

/** A graph whose analysis is incomplete says so, says why, and offers Retry when the last job kept what it needs. */
export function IncompleteStrip({ graph, job, earlier, busy, onStart }: IncompleteProps) {
  const view = incompleteView(graph);
  if (!view || earlier) return null;
  // Retry belongs to the job that made this graph, or to the failed job after it that kept its scan.
  // A failed or cancelled job offers Retry in its own strip.
  const retry = job?.state === ArchitectureJobState.SUCCEEDED && job.retryAvailable ? job : null;
  return <div class="arch-strip warn" role="status" aria-label={view.title}>
    <Icon name="triangle-alert" size={14} />
    <span class="arch-strip-text"><strong>{view.title}</strong>{view.sentence && ' · ' + view.sentence}</span>
    {retry && <button type="button" class="btn sm" disabled={busy} onClick={() => onStart(choiceOfJob(retry))}>
      <Icon name="rotate-ccw" size={12} />{t('architecture.job.retry')}
    </button>}
  </div>;
}

interface FreshProps {
  s: State;
  scope: SessionScope | null;
  repositoryId: string;
  graph: ArchitectureGraphInfo;
  freshness: ArchitectureFreshness | undefined;
  /** True when the person reads an earlier graph. A refresh always starts from the newest graph. */
  earlier: boolean;
  busy: boolean;
  running: boolean;
  onStart: StartAnalysis;
  onNewest: () => void;
}

/** What the graph was drawn from, whether the checkout moved on, and the deliberate Refresh. */
export function FreshnessStrip({ s, scope, repositoryId, graph, freshness, earlier, busy, running, onStart, onNewest }: FreshProps) {
  const [open, setOpen] = useState(false);
  const [more, setMore] = useState(false);
  const view = freshnessView(graph, earlier ? undefined : freshness);
  const online = !!freshness?.runnerOnline;
  useEffect(() => { if (running) setOpen(false); }, [running]);
  return <div class={cx('arch-fresh', view.tone)}>
    <div class="arch-strip-row">
      <Icon name={view.tone === 'offline' ? 'wifi-off' : view.tone === 'stale' ? 'history' : 'git-commit-horizontal'} size={14} />
      <p class="arch-strip-text">
        {earlier && <strong>{t('architecture.fresh.earlier_graph')} </strong>}
        {(earlier ? view.lines.slice(0, -1) : view.lines).join(' ')}
        {view.paths.length > 0 && <>{' '}<button type="button" class="link" aria-expanded={more} onClick={() => setMore(!more)}>{t('architecture.fresh.which_files')}</button></>}
      </p>
      {earlier
        ? <button type="button" class="btn sm" onClick={onNewest}>{t('architecture.fresh.show_newest')}</button>
        : <button type="button" class={cx('btn sm', view.tone === 'stale' && 'primary')} aria-expanded={open} disabled={running} onClick={() => setOpen(!open)}>
          <Icon name="refresh-cw" size={12} />{t('architecture.refresh.refresh')}
        </button>}
    </div>
    {more && <ul class="arch-paths">
      {view.paths.map((path) => <li key={path} class="mono">{path}</li>)}
      {(freshness?.changedFiles ?? 0) > view.paths.length && <li class="muted">{t('architecture.fresh.and_more', { count: freshness!.changedFiles - view.paths.length })}</li>}
    </ul>}
    {open && !earlier && <RefreshPanel s={s} scope={scope} repositoryId={repositoryId} graph={graph} online={online} busy={busy || running}
      onStart={(choice) => { onStart(choice); }} onClose={() => setOpen(false)} />}
  </div>;
}

function RefreshPanel({ s, scope, repositoryId, graph, online, busy, onStart, onClose }: {
  s: State; scope: SessionScope | null; repositoryId: string; graph: ArchitectureGraphInfo; online: boolean; busy: boolean; onStart: StartAnalysis; onClose: () => void;
}) {
  const [useAgent, setUseAgent] = useState(false);
  const estimate = useEstimate(scope, repositoryId, graph.checkout, online);
  const account = useAccount(s, scope, graph.runnerId, graph.runnerName, useAgent);
  const ready = online && !busy && (!useAgent || account.valid);
  const client = graph.runnerName || t('architecture.words.the_runner');
  return <form class="arch-refresh" aria-label={t('architecture.refresh.title')} onSubmit={(e) => {
    e.preventDefault();
    if (ready) onStart({ checkout: graph.checkout, useAgent, refresh: true, ...(useAgent ? account.choice : { harness: '', signInId: '', modelId: '', effortId: '' }) });
  }}>
    <p>{t('architecture.refresh.what_it_does', { runner: client })}</p>
    {!online && <p class="arch-note warn" role="status">{t('architecture.refresh.runner_offline', { runner: client })}</p>}
    <EstimateFacts view={estimate} useAgent={useAgent} refresh />
    <label class="arch-option">
      <input type="checkbox" checked={useAgent} disabled={busy} onChange={(e) => setUseAgent(e.currentTarget.checked)} />
      <span><strong>{t('architecture.refresh.with_agent')}</strong><span class="muted">{t('architecture.refresh.with_agent_hint')}</span></span>
    </label>
    {useAgent && <AccountFields view={account} disabled={busy} />}
    <div class="arch-actions">
      <button type="submit" class="btn primary" disabled={!ready}><Icon name="refresh-cw" size={13} />{t('architecture.refresh.start')}</button>
      <button type="button" class="btn" onClick={onClose}>{t('architecture.words.close')}</button>
    </div>
  </form>;
}

interface HeadProps extends FreshProps {
  title: string;
  summary: string;
  /** True for a blueprint, which has no checkout to compare. */
  planned: boolean;
  job: ArchitectureJob | undefined;
}

/**
 * The state of the graph, folded into the path at the top left of the map. A button opens the summary, what the graph
 * was drawn from, and the analysis. A graph that needs a refresh, an earlier graph and an incomplete analysis keep a badge
 * in the path, and Retry stays in reach.
 */
export function GraphHead({ title, summary, planned, job, ...fresh }: HeadProps) {
  const [open, setOpen] = useState(false);
  const root = useRef<HTMLDivElement>(null);
  useOutside(root, () => setOpen(false), open);
  const { graph, earlier, busy, running, onStart } = fresh;
  const view = freshnessView(graph, earlier ? undefined : fresh.freshness);
  const incomplete = planned || earlier ? null : incompleteView(graph);
  const retry = incomplete && job?.state === ArchitectureJobState.SUCCEEDED && job.retryAvailable ? job : null;
  const label = open ? t('architecture.head.hide') : t('architecture.head.show');
  return <>
    <h2 class="archb-sr">{title}</h2>
    {planned && <span class="badge outline archb-planned-badge">{t('architecture.board.card.planned')}</span>}
    <div class="arch-head-more" ref={root} onKeyDown={(e) => { if (e.key === 'Escape' && open) { e.stopPropagation(); setOpen(false); } }}>
      <button type="button" class="btn sm ghost icon" aria-expanded={open} aria-label={label} data-tip={open ? undefined : label} onClick={() => setOpen(!open)}>
        <Icon name={open ? 'chevron-up' : 'chevron-down'} size={14} />
      </button>
      {open && <div class="arch-head-pop" role="group" aria-label={title}>
        {summary && <p class="arch-head-summary">{summary}</p>}
        {!planned && <FreshnessStrip {...fresh} />}
        {!planned && <IncompleteStrip graph={graph} job={job} earlier={earlier} busy={busy || running} onStart={onStart} />}
      </div>}
    </div>
    {!planned && (earlier
      ? <span class="badge outline archb-head-badge">{t('architecture.head.earlier')}</span>
      : view.tone === 'stale' ? <span class="badge warn archb-head-badge"><Icon name="history" size={12} />{t('architecture.head.stale')}</span>
      : view.tone === 'offline' && <span class="badge outline archb-head-badge"><Icon name="wifi-off" size={12} />{t('architecture.head.offline')}</span>)}
    {incomplete && <span class="badge warn archb-head-badge" title={incomplete.sentence || undefined}><Icon name="triangle-alert" size={12} />{incomplete.title}</span>}
    {retry && <button type="button" class="btn sm" disabled={busy || running} onClick={() => onStart(choiceOfJob(retry))}>
      <Icon name="rotate-ccw" size={12} />{t('architecture.job.retry')}
    </button>}
  </>;
}
