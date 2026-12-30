// Acceptance is independent of the task outcome. One agreed check can cover several assignments.
import { useState } from 'preact/hooks';
import type { AcceptanceCheck } from '@lgtm/api/work';
import { agentOf, answerableRequests, HARNESSES, machineOf, projectOf, resultRoute, routeForRequest } from '../data';
import { href } from '../lib';
import { projectBoardLoaded, projectStage, sprintsOfProject, tasksOfProject, type WireSprint, type WireTask } from '../server/work-records';
import { t } from '../texts';
import type { Request, State } from '../types';
import { WorkLabel } from '../work-label';

type Assignment = WireSprint | WireTask;
const states = ['blocked', 'repairing', 'pending', 'verifying', 'legacy', 'verified'] as const;
type Status = typeof states[number];
const labels = {
  blocked: t('acceptance.blocked'), repairing: t('acceptance.repairing'),
  pending: t('acceptance.pending'), verifying: t('acceptance.verifying'),
  legacy: t('acceptance.legacy'), verified: t('acceptance.verified'),
};
const tones = { blocked: 'error', repairing: 'warn', pending: '', verifying: 'info', legacy: '', verified: 'success' };
const methods: Record<string, string> = {
  test: t('acceptance.test'), picture: t('acceptance.picture'), preview: t('acceptance.preview'), reading: t('acceptance.reading'),
};
const statusOf = (check: AcceptanceCheck): Status => states.find(x => check.state === x) ?? 'pending';
const path = (item: Assignment) => 'sprintId' in item
  ? `/p/${item.projectId}/sprint/${item.sprintId}/tasks/${item.id}`
  : `/p/${item.projectId}/sprint/${item.id}/acceptance`;

interface Result { item: Assignment; check: AcceptanceCheck; requests: Request[] }
interface Criterion { id: string; status: Status; results: Result[] }

// Keep the least resolved state of a shared check, irrespective of watch order.
function criteria(items: Assignment[], requests: Request[] = []): Criterion[] {
  const all = new Map<string, Criterion>();
  for (const item of items) {
    const scoped = requests.filter(r => 'sprintId' in item ? r.task === item.id : !r.task && r.sprint === item.id);
    for (const check of item.acceptance) {
      const status = statusOf(check);
      let row = all.get(check.id);
      if (!row) {
        row = { id: check.id, status, results: [] };
        all.set(check.id, row);
      } else if (states.indexOf(status) < states.indexOf(row.status)) row.status = status;
      row.results.push({ item, check, requests: scoped });
    }
  }
  return [...all.values()];
}

function count(rows: Criterion[]) {
  const active = rows.filter(row => row.status !== 'legacy');
  return active.length ? t('acceptance.progress', { verified: active.filter(row => row.status === 'verified').length, total: active.length })
    : labels.legacy;
}

export function AcceptanceLink({ item }: { item?: Assignment }) {
  if (!item?.acceptance.length) return null;
  return <a class="link acceptance-link num" href={href(path(item))} draggable={false} onClick={e => e.stopPropagation()}>
    {count(criteria([item]))}
  </a>;
}

function StatusWord({ status }: { status: Status }) {
  return <span class={`badge ${tones[status]}`}>{labels[status]}</span>;
}

/** What Studio recorded about the verdict, next to what the reviewer says. */
function Observation({ s, check, projectId }: { s: State; check: AcceptanceCheck; projectId: string }) {
  const o = check.observation;
  if (!o) return null;
  const repo = projectOf(s, projectId)?.repo;
  const environment = [machineOf(s, o.machineId)?.name || o.machineId, HARNESSES[o.harness]?.name || o.harness, o.modelId].filter(Boolean);
  return <>
    {o.method && <><dt>{t('acceptance.method')}</dt><dd>{methods[o.method] ?? o.method}</dd></>}
    <dt>{t('acceptance.environment')}</dt><dd>{environment.join(' · ')}</dd>
    {o.commit && o.commit !== check.candidate && <><dt>{t('acceptance.commit')}</dt><dd class="mono">{o.commit}</dd></>}
    {o.runId && <><dt>{t('acceptance.run')}</dt><dd>
      <span class={`badge ${o.runResult === 'passed' ? 'success' : 'error'}`}>{o.runResult === 'passed' ? t('acceptance.passed') : t('acceptance.failed')}</span>
      {' '}{repo ? <a class="link mono" href={href(`/r/${repo}/tests?run=${o.runId}`)}>{o.runId}</a> : <span class="mono">{o.runId}</span>}
    </dd></>}
    {o.previewConfirmed && <><dt>{t('acceptance.preview')}</dt><dd>{t('acceptance.recorded')}</dd></>}
  </>;
}

function Proof({ s, result, linked }: { s: State; result: Result; linked?: boolean }) {
  const { item, check, requests } = result;
  const { expectedResult, verifierAgentId, candidate, evidence, observation } = check;
  const agentOnly = observation?.method && !observation.runId && !observation.previewConfirmed;
  return <div class="acceptance-proof">
    {linked && <div class="acceptance-line">
      <WorkLabel number={item.label} title={'sprintId' in item ? item.title : item.name} to={path(item)} />
      <StatusWord status={statusOf(check)} />
    </div>}
    <dl class="dl">
      {expectedResult && <><dt>{t('acceptance.expected')}</dt><dd>{expectedResult}</dd></>}
      {verifierAgentId && <><dt>{t('acceptance.verifier')}</dt><dd>{agentOf(s, verifierAgentId)?.name || verifierAgentId}</dd></>}
      {candidate && <><dt>{t('acceptance.candidate')}</dt><dd class="mono">{candidate}</dd></>}
      {evidence && <><dt>{observation?.method ? t('acceptance.observed') : t('acceptance.evidence')}</dt><dd>
        {evidence}{agentOnly && <> <span class="badge warn">{t('acceptance.agent_only')}</span></>}
      </dd></>}
      <Observation s={s} check={check} projectId={item.projectId} />
    </dl>
    {requests.map(r => <a key={r.id} class="link" href={href(routeForRequest(s, r))}>{r.title}</a>)}
  </div>;
}

export function AcceptanceList({ s, item }: { s: State; item: Assignment }) {
  const rows = criteria([item]);
  if (!rows.length) return null;
  return <section class="acceptance">
    <div class="section-head"><h2>{t('acceptance.title')}</h2><span class="muted num">{count(rows)}</span></div>
    {rows.map(row => <div class="acceptance-row" key={row.id} data-check-id={row.id}>
      <div class="acceptance-line"><strong>{row.results[0]!.check.label}</strong><StatusWord status={row.status} /></div>
      {row.results.map(result => <Proof s={s} result={result} />)}
    </div>)}
  </section>;
}

export function ProjectAcceptance({ s, projectId }: { s: State; projectId: string }) {
  const [ownerOnly, setOwnerOnly] = useState(false);
  if (!projectBoardLoaded(projectId)) return <p class="cc-none muted" aria-busy="true">{t('app.app.loading')}</p>;
  const sprints = sprintsOfProject(projectId);
  const requests = answerableRequests(s, { project: projectId });
  const rows = criteria([...sprints, ...tasksOfProject(projectId)], requests);
  // An agreed statement without an assignment has no checklist yet. Keep that gap visible
  // separately, since one statement may later yield several checks.
  const scope = projectStage(projectId)?.endResult;
  const covered = new Set(sprints.flatMap(sp => sp.statements));
  const missing = scope?.agreed ? scope.statements.filter(st => !st.pending && !st.exclusion && !st.removed && !st.droppedByOwner && !covered.has(st.number)) : [];
  if (!rows.length && !missing.length) return <p class="cc-none muted" data-empty>{t('acceptance.empty')}</p>;
  const shown = ownerOnly ? rows.filter(row => row.results.some(result => result.requests.length)) : rows;
  const gaps = ownerOnly ? missing.filter(st => requests.some(r => r.statement === st.number)) : missing;
  return <div class="acceptance">
    <div class="acceptance-line">
      <strong class="num">{rows.length ? count(rows) : t('acceptance.empty')}</strong>
      <label class="check"><input type="checkbox" checked={ownerOnly} onChange={e => setOwnerOnly(e.currentTarget.checked)} />{t('acceptance.needs_you')}</label>
    </div>
    {gaps.length > 0 && <details class="acceptance-row">
      <summary class="warn-text">{t('acceptance.unassigned')} <span class="count">{gaps.length}</span></summary>
      {gaps.map(st => <p key={st.number}><a class="link" href={href(resultRoute(projectId))}>{st.number}. {st.text}</a></p>)}
    </details>}
    {!shown.length && !gaps.length && <p class="cc-none muted" data-empty>{t('acceptance.no_decisions')}</p>}
    {states.map(status => {
      const group = shown.filter(row => row.status === status);
      return group.length > 0 && <details class="acceptance-row" key={status}>
        <summary>{labels[status]} <span class="count">{group.length}</span></summary>
        {group.map(row => <details class="acceptance-result" key={row.id}>
          <summary>{row.results[0]!.check.label}</summary>
          {row.results.map(result => <Proof s={s} result={result} linked />)}
        </details>)}
      </details>;
    })}
  </div>;
}
