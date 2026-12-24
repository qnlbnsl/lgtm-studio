import { useEffect, useMemo, useRef, useState } from 'preact/hooks';
import type { CallOptions } from '@connectrpc/connect';
import { timestampDate } from '@bufbuild/protobuf/wkt';
import { UnfiledReason, type ListSessionReportsResponse, type SessionReport } from '@lgtm/api/settings';
import { categoryLabel, categories } from './recommendations';
import { href } from '../lib';
import { runsAgents } from '../server/tests';
import { confirm } from '../actions';
import { actionOptions, requestKey } from '../server/agent-actions';
import { agentActionUnresolved } from '../server/agent-copy';
import { captureSession, expireSession, reason, type SessionScope } from '../server/sync';
import { settingsOffered } from '../server/settings';
import { t } from '../texts';
import type { State } from '../types';
import '../css/session-reports.css';

const blank = { repositoryId: '', category: 'workflow', outcome: '', whatWentWrong: '', prevention: '', improvement: '', projectId: '', agentId: '' };
const fields = [
  ['outcome', 'reports.outcome'], ['whatWentWrong', 'reports.problem'],
  ['prevention', 'reports.prevention'], ['improvement', 'reports.improvement'],
] as const;
const unfiledWhy = {
  [UnfiledReason.UNSPECIFIED]: 'reports.why_not_filed', [UnfiledReason.NOT_FILED]: 'reports.why_not_filed',
  [UnfiledReason.REFUSED]: 'reports.why_refused', [UnfiledReason.TURN_FAILED]: 'reports.why_turn_failed',
  [UnfiledReason.CANCELLED]: 'reports.why_cancelled', [UnfiledReason.USAGE_LIMIT]: 'reports.why_usage_limit',
  [UnfiledReason.NOT_DELIVERED]: 'reports.why_not_delivered', [UnfiledReason.STOPPED]: 'reports.why_stopped',
  [UnfiledReason.FAILED]: 'reports.why_failed',
} as const;
const bytes = (v: string) => new TextEncoder().encode(v).length;
const date = (v: SessionReport['createdAt']) => v ? timestampDate(v).toLocaleString() : '';

export function SessionReports({ s }: { s: State }) {
  const scope = captureSession();
  const key = useMemo(() => requestKey(), [scope]);
  return scope && settingsOffered() ? <ReportList key={key} scope={scope} s={s} /> : <p>{t('reports.offline')}</p>;
}

function ReportList({ scope, s }: { scope: SessionScope; s: State }) {
  const [result, setResult] = useState<ListSessionReportsResponse>();
  const [term, setTerm] = useState('');
  const [filter, setFilter] = useState({ query: '', offset: 0, reportId: '', suggestionOffset: 0 });
  const [editor, edit] = useState<typeof blank>();
  const [error, setError] = useState('');
  const [notice, setNotice] = useState('');
  const [busy, setBusy] = useState(true);
  const [reading, setReading] = useState(true);
  const retry = useRef({ intent: '', key: '' });
  const api = scope.clients.settings;
  useEffect(() => {
    let active = true;
    setReading(true);
    setError('');
    api.listSessionReports(filter, { signal: scope.signal }).then(response => {
      if (active && scope.isCurrent()) setResult(response);
    }, e => {
      if (active && scope.isCurrent() && !expireSession(scope, e)) setError(t('reports.failed'));
    }).finally(() => { if (active) { setReading(false); setBusy(false); } });
    return () => { active = false; };
  }, [filter, scope]);

  useEffect(() => {
    if (result?.modelReviewState !== 'queued' || busy || reading || error || editor) return;
    const timer = setTimeout(() => setFilter(f => ({ ...f })), 5000);
    return () => clearTimeout(timer);
  }, [result, busy, reading, error, editor]);

  async function change(intent: string, write: (options: CallOptions) => Promise<unknown>, message = '') {
    if (busy || reading || !scope.isCurrent()) return;
    if (retry.current.intent !== intent) retry.current = { intent, key: requestKey() };
    setBusy(true);
    setError('');
    setNotice('');
    try {
      await write(actionOptions(scope, retry.current.key, scope.signal));
      if (!scope.isCurrent()) return;
      retry.current = { intent: '', key: '' };
      setNotice(message);
      if (intent.startsWith('add:')) { edit(undefined); setTerm(''); setFilter({ query: '', offset: 0, reportId: '', suggestionOffset: 0 }); }
      else setFilter({ ...filter, reportId: '', suggestionOffset: intent === 'review' ? 0 : filter.suggestionOffset });
    } catch (e) {
      if (!agentActionUnresolved(e)) retry.current = { intent: '', key: '' };
      if (scope.isCurrent() && !expireSession(scope, e)) { setError(reason(e)); setBusy(false); }
    }
  }
  const configure = (enabled: boolean, automaticReview: boolean, reviewRunnerId = result?.reviewRunnerId ?? '') => {
    void change('configure:' + enabled + automaticReview, o => api.configureSessionReports({ enabled, automaticReview, reviewRunnerId: enabled ? reviewRunnerId : '' }, o));
  };
  const search = (query: string) => {
    if (bytes(query) > 256) { setError(t('reports.querylong')); return; }
    setNotice('');
    setFilter({ ...filter, query, reportId: '', offset: 0 });
  };
  const save = () => {
    if (!editor?.outcome.trim()) return;
    if (fields.some(([key]) => bytes(editor[key]) > 2000)) { setError(t('reports.large')); return; }
    void change('add:' + JSON.stringify(editor), o => api.addSessionReport(editor, o), t('reports.saved'));
  };
  const remove = (id: string) => confirm({
    title: t('reports.confirm'), body: t('reports.warning'), action: t('reports.delete'), danger: true,
    onConfirm: () => { void change('delete:' + id, o => api.deleteSessionReport({ id }, o)); },
  });
  return <fieldset class="session-reports" disabled={busy || reading} aria-busy={busy || reading}>
    {error && <div role="alert" class="error-text">{error} <button type="button" class="btn sm" onClick={() => setFilter({ ...filter })}>{t('reports.retry')}</button></div>}
    {notice && <div role="status">{notice}</div>}
    {result && <>
      <section>
        <label><input type="checkbox" checked={result.enabled} onChange={e => { edit(undefined); configure(e.currentTarget.checked, false); }} /> {t('reports.record')}</label>
        <p>{t('reports.about')}</p>
        {!result.enabled && <p class="muted">{t('reports.disabled')}</p>}
        <a class="link" href={href('/home?view=recommendations')}>{t('recommend.actionlink')}</a>
        {result.enabled && <label class="review-machine">{t('recommend.model_label')}
          <select class="input" value={result.reviewRunnerId} onChange={e => configure(true, result.automaticReview, e.currentTarget.value)}>
            <option value="">{t('recommend.off_model')}</option>
            {result.reviewRunnerId && !s.machines.some(m => m.id === result.reviewRunnerId && runsAgents(m)) &&
              <option value={result.reviewRunnerId} disabled>{t('recommend.unlisted')}</option>}
            {s.machines.filter(runsAgents).map(m => <option key={m.id} value={m.id}>{m.name}</option>)}
          </select>
          <span class="muted">{t('recommend.model_hint')}</span>
        </label>}
        {result.modelReviewState && <p role="status">{t(result.modelReviewState === 'queued' ? 'recommend.queued'
          : result.modelReviewState === 'offline' ? 'recommend.offline' : result.modelReviewState === 'completed' ? 'recommend.completed' : 'recommend.unavailable')}</p>}
        {result.enabled && <div class="report-actions">
          <label><input type="checkbox" checked={result.automaticReview} onChange={e => configure(true, e.currentTarget.checked)} /> {t('reports.daily')}</label>
          <button class="btn sm" type="button" onClick={() => void change('review', o => api.reviewSessionReports({}, o), t('reports.done'))}>{t('reports.review')}</button>
          {result.lastReviewAt && <span class="muted">{t('reports.last', { date: date(result.lastReviewAt) })}</span>}
        </div>}
      </section>
      {!filter.reportId && (result.enabled || result.suggestions.length > 0 || filter.suggestionOffset > 0) && <section>
        <h2>{t('reports.suggestions')}</h2>
        <p>{t('reports.rules')}</p>
        {result.suggestions.map(item => <article key={item.id}>
          <span class="muted">{categoryLabel(item.category)} · {item.repositoryId
            ? s.repos.find(r => r.id === item.repositoryId)?.name ?? t('recommend.unknown') : t('recommend.general')}</span>
          <strong>{item.suggestion}</strong>
          <div class="report-actions">
            {item.reportIds.map((id, index) => <button type="button" class="btn sm" key={id}
              onClick={() => setFilter({ ...filter, reportId: id })}>{t('reports.evidence', { number: index + 1 })}</button>)}
            <button type="button" class="btn sm" onClick={() => void change('dismiss:' + item.id, o => api.dismissSessionSuggestion({ id: item.id, suggestion: item.suggestion }, o))}>{t('reports.dismiss')}</button>
          </div>
        </article>)}
        {(filter.suggestionOffset > 0 || result.hasMoreSuggestions) && <div class="report-actions">
          {filter.suggestionOffset > 0 && <button type="button" class="btn" onClick={() => setFilter({ ...filter, suggestionOffset: filter.suggestionOffset - 100 })}>{t('reports.newer')}</button>}
          {result.hasMoreSuggestions && <button type="button" class="btn" onClick={() => setFilter({ ...filter, suggestionOffset: filter.suggestionOffset + 100 })}>{t('reports.older')}</button>}
        </div>}
      </section>}
      {!filter.reportId && result.unfiled.length > 0 && <section>
        <h2>{t('reports.unfiled')}</h2>
        <ul class="unfiled">
          {result.unfiled.map(item => <li key={item.agentId + (item.recordedAt?.seconds ?? '')}>
            <strong>{s.agents.find(a => a.id === item.agentId)?.name || item.agentId}</strong>
            {item.projectId && <span class="muted">{s.projects.find(p => p.id === item.projectId)?.name || item.projectId}</span>}
            <span>{t(unfiledWhy[item.reason] ?? 'reports.why_not_filed')}</span>
            {item.pending && <span class="muted">{t('reports.waiting')}</span>}
            <time class="muted">{date(item.recordedAt)}</time>
          </li>)}
        </ul>
      </section>}
      <section>
        <div class="report-actions">
          <h2>{t('reports.results')}</h2>
          <button class="btn sm" type="button" onClick={() => setFilter({ ...filter })}>{t('reports.refresh')}</button>
          {result.enabled && !editor && <button class="btn primary sm" type="button" onClick={() => edit(blank)}>{t('reports.add')}</button>}
        </div>
        {result.enabled && editor && <form class="report-editor" onSubmit={e => { e.preventDefault(); save(); }}>
          <p>{t('reports.privacy')}</p>
          <label>{t('recommend.repolabel')}
            <select class="input" disabled={!!editor.projectId} value={editor.repositoryId} onChange={e => edit({ ...editor, repositoryId: e.currentTarget.value })}>
              <option value="">{t('recommend.general')}</option>
              {s.repos.map(r => <option key={r.id} value={r.id}>{r.name}</option>)}
            </select>
          </label>
          <label>{t('recommend.category')}
            <select class="input" value={editor.category} onChange={e => edit({ ...editor, category: e.currentTarget.value })}>
              {categories.map(c => <option key={c} value={c}>{categoryLabel(c)}</option>)}
            </select>
          </label>
          {fields.map(([key, label]) => <label key={key}>{t(label)}
            <textarea class="textarea" rows={2} required={key === 'outcome'} value={editor[key]} onInput={e => edit({ ...editor, [key]: e.currentTarget.value })} />
          </label>)}
          <div class="report-actions">
            <button type="submit" class="btn primary" disabled={!editor.outcome.trim()}>{t('reports.save')}</button>
            <button type="button" class="btn" onClick={() => edit(undefined)}>{t('reports.cancel')}</button>
          </div>
        </form>}
        {filter.reportId ? <button type="button" class="btn" onClick={() => setFilter({ ...filter, reportId: '' })}>{t('reports.close')}</button>
          : <form class="report-actions" onSubmit={e => { e.preventDefault(); search(term.trim()); }}>
            <input class="input" aria-label={t('reports.query')} placeholder={t('reports.query')} value={term} onInput={e => setTerm(e.currentTarget.value)} />
            <button class="btn" type="submit">{t('reports.search')}</button>
            {filter.query && <button type="button" class="btn" onClick={() => { setTerm(''); search(''); }}>{t('reports.clear')}</button>}
          </form>}
        {!result.reports.length && <p class="muted">{t('reports.empty')}</p>}
        {result.reports.map(report => <article key={report.id}>
          <div class="report-actions muted">
            <time>{date(report.createdAt)}</time>
            <span>{t(report.agentSubmitted ? 'recommend.agent' : report.automatic ? 'reports.automatic' : 'reports.manual')}</span>
            {report.projectId && <span>{t('reports.project')} · {s.projects.find(p => p.id === report.projectId)?.name || report.projectId}</span>}
            {report.agentId && <span>{t('reports.agent')} · {s.agents.find(a => a.id === report.agentId)?.name || report.agentId}</span>}
          </div>
          <strong>{report.outcome}</strong>
          {fields.slice(1).map(([key, label]) => report[key] && <div key={key}><b>{t(label)}</b><p>{report[key]}</p></div>)}
          <div class="report-actions">
            {report.automatic && result.enabled && !editor && <button class="btn sm" type="button"
              onClick={() => { edit({ ...blank, repositoryId: report.repositoryId, category: report.category || blank.category, projectId: report.projectId, agentId: report.agentId, outcome: report.outcome, whatWentWrong: report.whatWentWrong, prevention: report.prevention });
                requestAnimationFrame(() => document.querySelector<HTMLTextAreaElement>('.report-editor textarea')?.focus()); }}>{t('reports.source')}</button>}
            <button type="button" class="btn sm" onClick={() => remove(report.id)}>{t('reports.delete')}</button>
          </div>
        </article>)}
        {!filter.reportId && <div class="report-actions">
          {filter.offset > 0 && <button class="btn" onClick={() => setFilter({ ...filter, offset: filter.offset - 100 })}>{t('reports.previous')}</button>}
          {result.hasMore && <button class="btn" onClick={() => setFilter({ ...filter, offset: filter.offset + 100 })}>{t('reports.next')}</button>}
        </div>}
      </section>
    </>}
  </fieldset>;
}
