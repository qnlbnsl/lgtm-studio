// The live Usage page of a server that offers the Usage service: each account's limits as the machines
// read them, the recorded tokens and their estimated price for a period, the breakdown of those tokens,
// and the findings with the owner's actions on them. The sample's page is in usage.tsx.
import { useEffect, useMemo, useRef, useState } from 'preact/hooks';
import type { ComponentChildren } from 'preact';
import {
  UsageDimension, UsageFindingAction, UsageFindingState, UsageGuardrailScope,
  type GetUsageResponse, type UsageAmount, type UsageFilter, type UsageFinding, type UsageGroup,
} from '@lgtm/api/usage';
import { timestampMs } from '@bufbuild/protobuf/wkt';
import { Icon, ago, cx, go, href, useNow } from '../lib';
import { HARNESSES, routeForAgent } from '../data';
import * as act from '../actions';
import { Empty } from '../ui';
import { captureSession, reason, type SessionScope } from '../server/sync';
import {
  accountWarning, actOnFinding, formatTokens, formatUsd, isStale, percentOf, periodBounds, readFindings, readUsage,
  useAccountUsage, usageOffered, windowState, type AccountView, type AccountWarning, type LimitView, type Period,
} from '../server/usage';
import type { Route, State } from '../types';
import { checkSignIn, signInKind, SignInKind, useSignIns } from '../server/signins';
import { t } from '../texts';

// ---- names --------------------------------------------------------------------------------
const harnessName = (harness: string): string => HARNESSES[harness]?.name || harness;
const machineName = (s: State, runnerId: string): string => s.machines.find((m) => m.id === runnerId)?.name || runnerId;
/** The name of an account: its harness and its machine. */
export const accountName = (s: State, a: AccountView): string => t('usage.live.account_on_machine', { harness: harnessName(a.harness), machine: machineName(s, a.runnerId) });

/** The name of a window: its length, or the provider's key when the length is unknown, and its model. */
export function windowName(l: LimitView): string {
  const m = l.windowMinutes;
  const base = m === undefined || m === 0 ? l.key
    : m % 1440 === 0 ? t('usage.live.window_days', { count: m / 1440 })
    : m % 60 === 0 ? t('usage.live.window_hours', { count: m / 60 })
    : t('usage.live.window_minutes', { count: m });
  return l.modelId ? t('live_usage.model_label.with_id', { name: base, id: l.modelId }) : base;
}
const until = (ts: number, now: number): string => ago(2 * now - ts, now);

/** The bell's words for an account that warns. */
export function warningWords(s: State, a: AccountView, w: AccountWarning): { label: string; hint: string } {
  const account = accountName(s, a);
  if (w.kind === 'denied') return { label: t('usage.live.bell_limit_reached', { account }), hint: t('usage.live.provider_stopped_usage') };
  const window = windowName(w.limit);
  if (w.state.kind === 'rejected') return { label: t('usage.live.bell_limit_reached', { account }), hint: t('usage.live.window_limit_reached', { window }) };
  if (w.state.kind === 'measured') return { label: t('usage.live.bell_near_limit', { account }), hint: t('usage.live.window_percent_used', { window, pct: Math.round(w.state.usedBasisPoints / 100) }) };
  return { label: t('usage.live.bell_near_limit', { account }), hint: t('usage.live.window_provider_warning', { window }) };
}

/** The bell's entries for the accounts that warn now, one entry for each account. */
export function useUsageWarnings(s: State, now: number): { id: string; label: string; hint: string; onSelect: () => void }[] {
  const scope = captureSession();
  const { rows } = useAccountUsage(scope, !!s.server.agentMode && usageOffered());
  return rows.flatMap((a) => {
    const w = accountWarning(a, now);
    if (!w) return [];
    return [{ id: 'usage:' + a.id, ...warningWords(s, a, w), onSelect: () => go('/usage?account=' + encodeURIComponent(a.id)) }];
  });
}

// ---- small parts --------------------------------------------------------------------------
function Share({ part, whole }: { part: bigint; whole: bigint }) {
  const pct = percentOf(part, whole);
  if (pct === null) return <span class="faint">—</span>;
  return <span class="usg-share">
    <span class="progress" role="img" aria-label={t('usage.share.pct_percent', { pct })}><i style={{ width: Math.min(100, pct) + '%' }} /></span>
    <span class="num">{pct}%</span>
  </span>;
}
function Price({ amount }: { amount: UsageAmount | undefined }) {
  if (!amount) return <span class="faint">—</span>;
  const partial = amount.pricedTokens < amount.tokens;
  return <>
    {formatUsd(amount.estimatedUsdMicros)}
    {partial && <small class="faint">{amount.pricedTokens > 0n ? t('usage.live.partly_priced') : t('usage.live.not_priced')}</small>}
  </>;
}

function Limit({ l, now }: { l: LimitView; now: number }) {
  const state = windowState(l, now);
  const used = state.kind === 'measured' ? state.usedBasisPoints / 100 : state.kind === 'rejected' ? 100 : 0;
  const tone = state.kind === 'rejected' ? 'full' : (state.kind === 'measured' && state.warns) || state.kind === 'warning' ? 'warn' : undefined;
  const words = state.kind === 'measured' ? t('usage.live.percent_left', { pct: Math.round((10_000 - state.usedBasisPoints) / 100) })
    : state.kind === 'rejected' ? t('usage.live.limit_reached')
    : state.kind === 'warning' ? t('usage.live.near_its_limit')
    : t('usage.live.not_known');
  const reset = !l.resetsAt ? '' : l.resetsAt > now ? t('usage.limits.resets_in_until', { until: until(l.resetsAt, now) }) : t('usage.live.reset_ago', { ago: ago(l.resetsAt, now) });
  return <div class="usg-limit">
    <span>{windowName(l)}</span>
    <span class="progress" role="img" aria-label={state.kind === 'measured' ? t('usage.limits.pct_percent_used', { pct: Math.round(used) }) : words}>
      <i class={tone} style={{ width: Math.min(100, used) + '%' }} />
    </span>
    <span class={cx('num', tone === 'full' ? 'error-text' : tone === 'warn' ? 'warn-text' : state.kind === 'unknown' && 'faint')}>{words}</span>
    <span class="faint">{reset}</span>
  </div>;
}

// The check is asynchronous. An accepted command is not a provider reading.
function RefreshLimits({ account }: { account: AccountView }) {
  const [waiting, setWaiting] = useState<number | null>(null);
  const [error, setError] = useState('');
  useEffect(() => {
    if (waiting === null) return;
    if (account.observedAt > waiting) { setWaiting(null); return; }
    const timer = setTimeout(() => {
      setWaiting(null);
      setError(t('usage.live.no_update'));
    }, 45_000);
    return () => clearTimeout(timer);
  }, [waiting, account.observedAt]);
  const refresh = async () => {
    const scope = captureSession();
    if (!scope || !account.signInId || waiting !== null) return;
    setWaiting(account.observedAt);
    setError('');
    try { await checkSignIn(scope, account.signInId); }
    catch (e) { if (!scope.signal.aborted) { setWaiting(null); setError(reason(e)); } }
  };
  return <>
    <button type="button" class="link" disabled={waiting !== null} onClick={() => void refresh()}>
      {waiting !== null ? t('usage.live.refreshing') : t('usage.live.refresh')}
    </button>
    {error && <small class="error-text" role="status">{error}</small>}
  </>;
}

function Limits({ a, now }: { a: AccountView; now: number }) {
  if (!a.signedIn) return <span class="faint">{t('usage.limits.signed_out')}</span>;
  if (!a.observedAt) return <span class="faint">{t('usage.live.no_reading_yet')}</span>;
  const read = ago(a.observedAt, now);
  return <div class="usg-limits">
    {a.ordinaryUsageAllowed === false && <span class="error-text">{t('usage.live.provider_stopped_usage')}</span>}
    {a.limits.length ? a.limits.map((l) => <Limit key={l.key + (l.modelId ?? '')} l={l} now={now} />) : <span class="faint">{t('usage.limits.not_reported')}</span>}
    <small class={cx('usg-read', isStale(a, now) ? 'warn-text' : 'faint')}>
      {[read === 'now' ? t('usage.live.read_just_now') : t('usage.live.read_ago', { ago: read }), isStale(a, now) && t('usage.live.stale')].filter(Boolean).join(' · ')}
    </small>
  </div>;
}

// ---- accounts ------------------------------------------------------------------------------
// An account of a sign-in that the server holds is one row under the sign-in's name, whichever machine read it (stage 2,
// part 6, rule 48). The row names the sign-in when the account view carries its identifier.
function Accounts({ s, rows, totals, target, now }: { s: State; rows: AccountView[]; totals: GetUsageResponse | null; target: string | null; now: number }) {
  const signIns = useSignIns(captureSession()).rows;
  const rowName = (a: AccountView): string => signIns.find((x) => x.id === a.signInId)?.name ?? machineName(s, a.runnerId);
  const byAccount = new Map((totals?.groups ?? []).map((g) => [g.key, g.amount]));
  const whole = totals?.periodTotal?.tokens ?? 0n;
  const harnesses = [...new Set([...Object.keys(HARNESSES), ...rows.map((r) => r.harness)])].filter((h) => rows.some((r) => r.harness === h));
  const here = useRef<HTMLTableRowElement>(null);
  const found = rows.some((r) => r.id === target);
  useEffect(() => { if (found) here.current?.scrollIntoView({ block: 'center' }); }, [target, found]);
  if (!rows.length) return <Empty title={t('usage.live.no_accounts')} />;
  return <div class="table-wrap">
    <table class="table usg-acc">
      <thead><tr><th>{t('usage.accounts.account')}</th><th>{t('usage.live.plan_limits')}</th><th class="num">{t('usage.accounts.tokens')}</th><th>{t('usage.live.token_share')}</th><th class="num">{t('usage.accounts.api_price')}</th></tr></thead>
      <tbody>
        {harnesses.map((harness) => {
          const own = rows.filter((r) => r.harness === harness).sort((a, b) => machineName(s, a.runnerId).localeCompare(machineName(s, b.runnerId)));
          // The turns of an account whose identity is unknown are keyed by its row.
          const sum = own.reduce((n, r) => n + (byAccount.get(r.accountId || r.id)?.tokens ?? 0n), 0n);
          return [<tr key={harness} class="usg-group">
            <td colspan={2}><b>{harnessName(harness)}</b></td>
            <td class="num">{formatTokens(sum)}</td>
            <td><Share part={sum} whole={whole} /></td>
            <td />
          </tr>,
          ...own.map((a) => {
            const amount = byAccount.get(a.accountId || a.id);
            const warns = !!accountWarning(a, now);
            const signIn = signIns.find((x) => x.id === a.signInId && x.harness === a.harness);
            const canRefresh = a.signedIn && signIn?.enabled && signInKind(signIn) === SignInKind.SUBSCRIPTION &&
              (a.harness === 'claude' || a.harness === 'codex');
            return <tr key={a.id} id={'usg-acc-' + a.id} ref={a.id === target ? here : undefined} class={cx(a.id === target && 'usg-here', warns && 'usg-warns')}>
              <td class="wrap">
                <b class="usg-name">{rowName(a)}</b>
                {a.signedIn && !a.accountId && <small class="muted">{t('usage.live.account_not_known')}</small>}
              </td>
              <td class="wrap"><Limits a={a} now={now} />{canRefresh && <RefreshLimits account={a} />}</td>
              <td class="num">{amount ? formatTokens(amount.tokens) : '—'}</td>
              <td>{amount && <Share part={amount.tokens} whole={whole} />}</td>
              <td class="num"><Price amount={amount} /></td>
            </tr>;
          })];
        })}
      </tbody>
    </table>
  </div>;
}

// ---- breakdown -----------------------------------------------------------------------------
type Start = 'project' | 'stage' | 'account' | 'agent';
const DIM: Record<Start, UsageDimension> = { project: UsageDimension.PROJECT, stage: UsageDimension.STAGE, account: UsageDimension.ACCOUNT, agent: UsageDimension.AGENT };
// Each start opens into the dimensions after it. An agent is the last level.
const LEVELS: Record<Start, UsageDimension[]> = {
  project: [UsageDimension.PROJECT, UsageDimension.STAGE, UsageDimension.AGENT],
  stage: [UsageDimension.STAGE, UsageDimension.PROJECT, UsageDimension.AGENT],
  account: [UsageDimension.ACCOUNT, UsageDimension.PROJECT, UsageDimension.AGENT],
  agent: [UsageDimension.AGENT],
};
interface Scope { from: number; until: number; findingId?: string | undefined }
type Filter = Pick<UsageFilter, 'dimension' | 'key'>;

interface LevelData { reply: GetUsageResponse | null; groups: UsageGroup[]; next: string; error: string; loading: boolean }
function useLevel(scope: SessionScope | null, range: Scope, groupBy: UsageDimension, filters: Filter[], refresh = 0) {
  const [data, setData] = useState<LevelData>({ reply: null, groups: [], next: '', error: '', loading: true });
  const query = JSON.stringify([range, groupBy, filters]);
  const load = (pageToken: string, append: boolean) => {
    if (!scope) return () => {};
    let live = true;
    setData((d) => ({ ...d, loading: true, error: '' }));
    readUsage(scope, { from: range.from, until: range.until, findingId: range.findingId, groupBy, filters, pageSize: 50, pageToken })
      .then((reply) => { if (live) setData((d) => ({ reply, groups: append ? [...d.groups, ...reply.groups] : reply.groups, next: reply.nextPageToken, error: '', loading: false })); },
        (e) => { if (live) setData((d) => ({ ...d, error: reason(e), loading: false })); });
    return () => { live = false; };
  };
  useEffect(() => load('', false), [scope, query, refresh]);
  return { ...data, more: () => { load(data.next, true); } };
}

function GroupName({ s, dimension, group }: { s: State; dimension: UsageDimension; group: UsageGroup }) {
  const label = group.label || group.key || t('usage.live.unassigned');
  const agent = dimension === UsageDimension.AGENT ? s.agents.find((a) => a.id === group.key) : undefined;
  return agent ? <a class="link" href={href(routeForAgent(s, agent))} onClick={(e) => e.stopPropagation()}>{label}</a> : <b>{label}</b>;
}

function Level({ s, scope, range, dims, filters, depth }: { s: State; scope: SessionScope | null; range: Scope; dims: UsageDimension[]; filters: Filter[]; depth: number }) {
  const [dimension, ...rest] = dims as [UsageDimension, ...UsageDimension[]];
  const level = useLevel(scope, range, dimension, filters);
  const [open, setOpen] = useState<Record<string, boolean>>({});
  const whole = level.reply?.parentTotal?.tokens ?? 0n;
  const pad = { paddingLeft: depth * 22 + 'px' };
  const out: ComponentChildren[] = level.groups.map((g) => {
    const label = g.label || g.key || t('usage.live.unassigned');
    const can = rest.length > 0 && g.key !== '';
    const isOpen = can && !!open[g.key];
    const toggle = () => setOpen((o) => ({ ...o, [g.key]: !o[g.key] }));
    return [<tr key={g.key} class={cx(depth === 0 && 'usg-top', can && 'click')} onClick={can ? toggle : undefined}>
      <td>
        <span class="usg-node" style={pad}>
          {can
            ? <button type="button" class={cx('svc-twist', isOpen && 'open')} aria-expanded={isOpen} aria-label={(isOpen ? t('usage.live.close_group', { name: label }) : t('usage.live.open_group', { name: label }))} onClick={(e) => { e.stopPropagation(); toggle(); }}>
              <Icon name="chevron-right" size={13} />
            </button>
            : <span class="usg-leaf" />}
          <GroupName s={s} dimension={dimension} group={g} />
        </span>
      </td>
      <td class="num">{formatTokens(g.amount?.tokens ?? 0n)}{(g.amount?.turnsWithoutTokenCounts ?? 0n) > 0n && <small class="faint">{t('usage.live.turns_without_counts', { count: Number(g.amount!.turnsWithoutTokenCounts) })}</small>}</td>
      <td><Share part={g.amount?.tokens ?? 0n} whole={whole} /></td>
      <td class="num"><Price amount={g.amount} /></td>
    </tr>,
    isOpen && <Level key={g.key + '-in'} s={s} scope={scope} range={range} dims={rest} filters={[...filters, { dimension, key: g.key }]} depth={depth + 1} />];
  });
  if (level.error) out.push(<tr key="error"><td colspan={4}><span class="usg-node error-text" style={pad}>{level.error}</span></td></tr>);
  else if (level.loading && !level.groups.length) out.push(<tr key="loading" aria-busy="true"><td colspan={4}><span class="usg-node faint" style={pad}>{t('usage.live.reading')}</span></td></tr>);
  else if (!level.groups.length && depth === 0) out.push(<tr key="none"><td colspan={4} class="faint">{t('usage.live.no_recorded_usage')}</td></tr>);
  if (level.next) out.push(<tr key="more"><td colspan={4}><span class="usg-node" style={pad}><button type="button" class="btn sm ghost" disabled={level.loading} onClick={level.more}>{t('usage.live.show_more')}</button></span></td></tr>);
  return <>{out}</>;
}

// ---- findings ------------------------------------------------------------------------------
function guardrailWords(f: UsageFinding): string {
  const g = f.guardrail;
  return g ? t('usage.live.guardrail_rounds', { count: g.maxAutomatedReviewRounds, step: g.workflowStepKey }) : '';
}

function Finding({ s, f, onShow, onChanged }: { s: State; f: UsageFinding; onShow: (f: UsageFinding) => void; onChanged: () => void }) {
  const [open, setOpen] = useState(true);
  const [where, setWhere] = useState<UsageGuardrailScope>(UsageGuardrailScope.UNSPECIFIED);
  const [busy, setBusy] = useState(false);
  const handled = f.state !== UsageFindingState.OPEN;
  const project = s.projects.find((p) => p.id === f.projectId)?.name || f.projectId;
  const repository = s.repos.find((r) => r.id === f.repositoryId)?.name || t('usage.finding.this_repository');
  const run = (action: UsageFindingAction, scope = UsageGuardrailScope.UNSPECIFIED) => {
    const session = captureSession();
    if (!session || busy) return;
    setBusy(true);
    actOnFinding(session, f.id, action, scope).then(() => { setBusy(false); onChanged(); }, (e) => { setBusy(false); act.toast(reason(e), 'error'); });
  };
  const applyLabel = where === UsageGuardrailScope.REPOSITORY ? t('usage.live.apply_to', { name: repository })
    : where === UsageGuardrailScope.ALL_REPOSITORIES ? t('usage.live.apply_to_every_repository') : t('usage.live.apply_guardrail');
  return [<tr key={f.id} class={cx('click usg-find', open && 'open')} onClick={() => setOpen(!open)}>
    <td class="wrap">
      <span class="usg-node">
        <button type="button" class={cx('svc-twist', open && 'open')} aria-expanded={open} aria-label={open ? t('usage.finding.close') : t('usage.finding.open')} onClick={(e) => { e.stopPropagation(); setOpen(!open); }}>
          <Icon name="chevron-right" size={13} />
        </button>
        <span class="usg-find-what">
          <b>{f.title}</b>
          <small class="muted">{[project, f.stageKey, t('usage.live.review_rounds', { count: f.completedReviewRounds })].filter(Boolean).join(' · ')}</small>
        </span>
        {handled && <span class={cx('badge', f.state === UsageFindingState.APPLIED ? 'success' : 'outline')}>
          {f.state === UsageFindingState.APPLIED ? t('usage.live.guardrail_applied') : t('usage.finding.dismissed')}
        </span>}
      </span>
    </td>
    <td class="num">{formatTokens(f.amount?.tokens ?? 0n)}</td>
    <td class="num"><Price amount={f.amount} /></td>
  </tr>,
  open && <tr key={f.id + '-body'} class="usg-find-open">
    <td colspan={3} class="wrap">
      <div class="usg-find-body">
        <div class="usg-cause">
          <h3>{t('usage.finding.cause')}</h3>
          <p>{f.cause}</p>
          <button type="button" class="btn sm" onClick={() => onShow(f)}><Icon name="arrow-up" size={12} />{t('usage.finding.show_breakdown')}</button>
        </div>
        <div class={cx('usg-rail', f.state === UsageFindingState.APPLIED && 'added', f.state === UsageFindingState.DISMISSED && 'dismissed')}>
          <h3>{t('usage.finding.guardrail')}</h3>
          <p>{guardrailWords(f)}</p>
          {!handled && <div class="usg-rail-for">
            <div class="seg">
              {([[UsageGuardrailScope.REPOSITORY, repository], [UsageGuardrailScope.ALL_REPOSITORIES, t('usage.finding.every_repository')]] as const).map(([id, label]) =>
                <button type="button" key={id} aria-pressed={where === id} onClick={() => setWhere(id)}>{label}</button>)}
            </div>
          </div>}
          <div class="row">
            {handled
              ? <button type="button" class="btn sm" disabled={busy} onClick={() => run(UsageFindingAction.REOPEN)}>{t('usage.finding.reopen')}</button>
              : <>
                <button type="button" class="btn sm primary" disabled={busy || where === UsageGuardrailScope.UNSPECIFIED} onClick={() => run(UsageFindingAction.APPLY, where)}>
                  <Icon name="shield-check" size={13} />
                  {applyLabel}
                </button>
                <button type="button" class="btn sm ghost" disabled={busy} onClick={() => run(UsageFindingAction.DISMISS)}>{t('usage.finding.dismiss')}</button>
              </>}
          </div>
        </div>
      </div>
    </td>
  </tr>];
}

interface FindingList { findings: UsageFinding[]; next: string; error: string; loading: boolean }
function useFindings(scope: SessionScope | null, handled: boolean, on: boolean, revision: number) {
  const [list, setList] = useState<FindingList>({ findings: [], next: '', error: '', loading: true });
  const load = (pageToken: string) => {
    if (!scope || !on) return () => {};
    let live = true;
    setList((l) => ({ ...l, loading: true }));
    readFindings(scope, handled, pageToken).then(
      (page) => { if (live) setList((l) => ({ findings: pageToken ? [...l.findings, ...page.findings] : page.findings, next: page.next, error: '', loading: false })); },
      (e) => { if (live) setList((l) => ({ ...l, error: reason(e), loading: false })); });
    return () => { live = false; };
  };
  useEffect(() => load(''), [scope, on, revision]);
  return { ...list, more: () => { load(list.next); } };
}

function Findings({ s, scope, onShow }: { s: State; scope: SessionScope | null; onShow: (f: UsageFinding) => void }) {
  const [showHandled, setShowHandled] = useState(false);
  const [revision, setRevision] = useState(0);
  const open = useFindings(scope, false, true, revision);
  const handled = useFindings(scope, true, showHandled, revision);
  const changed = () => setRevision((n) => n + 1);
  const rows = (list: FindingList & { more: () => void }) => [
    ...list.findings.map((f) => <Finding key={f.id} s={s} f={f} onShow={onShow} onChanged={changed} />),
    list.error && <tr key="error"><td colspan={3} class="error-text">{list.error}</td></tr>,
    list.next && <tr key="more"><td colspan={3}><button type="button" class="btn sm ghost" disabled={list.loading} onClick={list.more}>{t('usage.live.show_more')}</button></td></tr>,
  ];
  return <>
    <div class="table-wrap">
      <table class="table usg-finds">
        <thead><tr><th>{t('usage.findings.finding')}</th><th class="num">{t('usage.findings.tokens')}</th><th class="num">{t('usage.findings.api_price')}</th></tr></thead>
        <tbody>
          {rows(open)}
          {!open.loading && !open.error && !open.findings.length && <tr key="none"><td colspan={3} class="faint">{t('usage.live.no_open_findings')}</td></tr>}
          {showHandled && <tr key="handled" class="usg-handled"><td colspan={3}>{t('usage.findings.handled')}</td></tr>}
          {showHandled && rows(handled)}
          {showHandled && !handled.loading && !handled.error && !handled.findings.length && <tr key="none-handled"><td colspan={3} class="faint">{t('usage.live.no_handled_findings')}</td></tr>}
        </tbody>
      </table>
    </div>
    <button type="button" class="btn sm ghost usg-more" aria-expanded={showHandled} onClick={() => setShowHandled(!showHandled)}>
      {showHandled ? t('usage.live.hide_handled') : t('usage.live.show_handled')}
    </button>
  </>;
}

// ---- the page ------------------------------------------------------------------------------
const PERIODS: [Period, string][] = [['day', t('usage.live.today')], ['week', t('usage.periods.this_week')], ['month', t('usage.live.thirty_days')]];
const STARTS: [Start, string][] = [['project', t('usage.live.by_project')], ['stage', t('usage.live.by_stage')], ['account', t('usage.accounts.account')], ['agent', t('usage.live.by_agent')]];

function Seg<T extends string>({ list, value, onPick }: { list: [T, string][]; value: T | null; onPick: (v: T) => void }) {
  return <div class="seg">
    {list.map(([id, label]) => <button type="button" key={id} aria-pressed={value === id} onClick={() => onPick(id)}>{label}</button>)}
  </div>;
}

export function LiveUsage({ s, route }: { s: State; route: Route }) {
  const scope = captureSession();
  const now = useNow(30_000);
  const accounts = useAccountUsage(scope, true);
  const [period, setPeriod] = useState<Period>('week');
  const [start, setStart] = useState<Start>('project');
  const [focus, setFocus] = useState<UsageFinding | null>(null);
  // Refresh the headline and per-account totals without resetting expanded breakdowns.
  const bounds = useMemo(() => periodBounds(period, now), [period, now]);
  const totals = useLevel(scope, bounds, UsageDimension.ACCOUNT, [], now);
  const range: Scope = focus
    ? { from: focus.from ? timestampMs(focus.from) : bounds.from, until: focus.until ? timestampMs(focus.until) : bounds.until, findingId: focus.id }
    : bounds;
  const filters: Filter[] = focus ? [{ dimension: UsageDimension.PROJECT, key: focus.projectId }, { dimension: UsageDimension.STAGE, key: focus.stageKey }] : [];
  const dims = focus ? [UsageDimension.AGENT] : LEVELS[start];
  const total = totals.reply?.periodTotal;
  const priced = total ? percentOf(total.pricedTokens, total.tokens) : null;
  const show = (f: UsageFinding) => {
    setFocus(f);
    requestAnimationFrame(() => document.getElementById('usg-where')?.scrollIntoView({ block: 'start', behavior: 'smooth' }));
  };
  return <div class="view-body">
    <div class="page usg">
      <div class="page-head">
        <h1 class="page-title">{t('usage.usage.usage')}</h1>
        <span class="grow" />
        <Seg list={PERIODS} value={period} onPick={(p) => { setPeriod(p); setFocus(null); }} />
      </div>
      <p class="usg-total" aria-busy={totals.loading}>
        {total
          ? <>
            {t('usage.usage.fmt_tok_tokens_span_fmt_usd', { fmt_tok: <b>{formatTokens(total.tokens)}</b>, span: <span class="faint">·</span>, fmt_usd: <b>{formatUsd(total.estimatedUsdMicros)}</b> })}
            {priced !== null && priced < 100 && <><span class="faint">·</span>{t('usage.live.percent_priced', { pct: priced })}</>}
            {total.turnsWithoutTokenCounts > 0n && <><span class="faint">·</span>{t('usage.live.turns_without_counts', { count: Number(total.turnsWithoutTokenCounts) })}</>}
          </>
          : totals.error ? <span class="error-text">{totals.error}</span> : <span class="faint">{t('usage.live.reading')}</span>}
      </p>
      <section aria-label={t('usage.usage.accounts')}>
        <h2 class="usg-h">{t('usage.usage.accounts')}</h2>
        <Accounts s={s} rows={accounts.rows} totals={totals.reply} target={route.query.get('account')} now={now} />
      </section>
      <section id="usg-where" aria-label={t('usage.live.breakdown')}>
        <h2 class="usg-h">
          {t('usage.live.breakdown')}
          <span class="grow" />
          <Seg list={STARTS} value={focus ? null : start} onPick={(v) => { setStart(v); setFocus(null); }} />
        </h2>
        {focus && <p class="usg-chip">
          <Icon name="shield-alert" size={12} />
          <span class="truncate">{focus.title}</span>
          <button type="button" class="icon-btn sm" aria-label={t('usage.live.leave_finding_breakdown')} onClick={() => setFocus(null)}><Icon name="x" size={12} /></button>
        </p>}
        <div class="table-wrap">
          <table class="table usg-tree">
            <thead>
              <tr>
                <th>{focus ? t('usage.live.by_agent') : STARTS.find(([id]) => id === start)![1]}</th>
                <th class="num">{t('usage.tree.tokens')}</th>
                <th>{t('usage.tree.share_of_parent')}</th>
                <th class="num">{t('usage.tree.api_price')}</th>
              </tr>
            </thead>
            <tbody>
              <Level key={JSON.stringify([range, dims, filters])} s={s} scope={scope} range={range} dims={dims} filters={filters} depth={0} />
            </tbody>
          </table>
        </div>
      </section>
      <section aria-label={t('usage.live.findings')}>
        <h2 class="usg-h">{t('usage.live.findings')}</h2>
        <Findings s={s} scope={scope} onShow={show} />
      </section>
    </div>
  </div>;
}
