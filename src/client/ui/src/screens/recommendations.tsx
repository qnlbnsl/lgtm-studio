import { useEffect, useRef, useState } from 'preact/hooks';
import { ChatScope } from '@lgtm/api/chats';
import { timestampDate } from '@bufbuild/protobuf/wkt';
import type { InstructionChange, ListSessionReportsResponse, SessionReport, SessionSuggestion } from '@lgtm/api/settings';
import { go, href } from '../lib';
import { actionOptions, requestKey } from '../server/agent-actions';
import { agentActionUnresolved } from '../server/agent-copy';
import { chatsOffered } from '../server/chats';
import { settingsOffered } from '../server/settings';
import { captureSession, expireSession, reason, type SessionScope } from '../server/sync';
import { t } from '../texts';
import type { State } from '../types';
import { StudioSetup } from './global-chat';
import { NewChat } from './scoped-chat';
import '../css/recommendations.css';

export const categories = ['rule', 'skill', 'workflow', 'product', 'reliability', 'other'] as const;
export const categoryLabel = (key: string) => t(`recommend.${categories.find(c => c === key) ?? 'other'}` as const);

export function useRecommendations(repositoryId: string, approved = false, offset = 0, enabled = true) {
  const scope = enabled && settingsOffered() ? captureSession() : undefined;
  const [version, refresh] = useState(0);
  const [page, set] = useState<{ scope: SessionScope; key: string; data?: ListSessionReportsResponse; error?: string }>();
  const key = JSON.stringify([repositoryId, approved, offset]);
  useEffect(() => {
    if (!scope) return;
    let active = true;
    let timer: ReturnType<typeof setTimeout>;
    async function load() {
      if (!scope?.isCurrent() || !active) return;
      try {
        const data = await scope.clients.settings.listSessionReports({
          repositoryId, approved, suggestionOffset: offset, suggestionsOnly: true,
        }, { signal: scope.signal });
        // An older server ignores the repository and approval filters.
        // Never offer its unscoped dismissal in a repository widget.
        if (data.suggestions.some(item => !item.evidenceCount || (repositoryId && item.repositoryId !== repositoryId))) {
          if (active && scope.isCurrent()) set({ scope, key, error: t('recommend.upgrade') });
        } else if (active && scope.isCurrent()) set({ scope, key, data });
      } catch (e) {
        if (active && scope.isCurrent() && !expireSession(scope, e)) set({ scope, key, error: t('reports.failed') });
      }
      if (active && scope.isCurrent()) timer = setTimeout(load, 60000);
    }
    void load();
    return () => { active = false; clearTimeout(timer); };
  }, [scope, key, version]);
  const current = page && page.scope === scope && page.key === key ? page : undefined;
  return { scope, data: current?.data, error: current?.error, reload: () => refresh(n => n + 1) };
}

function Evidence({ scope, item }: { scope: SessionScope; item: SessionSuggestion }) {
  const [index, select] = useState(0);
  const id = item.reportIds[index] ?? item.reportIds[0];
  const [report, set] = useState<SessionReport>();
  const [error, fail] = useState(false);
  useEffect(() => {
    let active = true;
    fail(false);
    if (id) void scope.clients.settings.listSessionReports({ reportId: id, repositoryId: item.repositoryId },
      { signal: scope.signal }).then(result => {
        if (!active || !scope.isCurrent()) return;
        const row = result.reports.find(r => r.id === id && r.repositoryId === item.repositoryId);
        if (row) set(row);
        else fail(true);
      }, e => { if (active && scope.isCurrent() && !expireSession(scope, e)) fail(true); });
    return () => { active = false; };
  }, [id, scope, item.repositoryId]);
  return <div class="rec-evidence">
    <div class="rec-buttons">
      {item.reportIds.map((key, i) => <button type="button" class="btn sm" key={key} aria-pressed={id === key}
        onClick={() => select(i)}>{t('reports.evidence', { number: i + 1 })}</button>)}
    </div>
    {error ? <p role="alert">{t('reports.failed')}</p> : report && report.id === id ? <>
      <strong>{report.outcome}</strong>
      {report.whatWentWrong && <p>{report.whatWentWrong}</p>}
      {report.prevention && <p>{t('reports.prevention')} · {report.prevention}</p>}
      {report.improvement && <p>{t('reports.improvement')} · {report.improvement}</p>}
    </> : <p role="status">{t('app.app.loading')}</p>}
  </div>;
}

function Discussion({ s, item, implement, close }: {
  s: State; item: SessionSuggestion; implement: boolean; close: () => void;
}) {
  const [pending, setPending] = useState(false);
  const opening = {
    initial: t(implement ? 'recommend.work_prompt' : 'recommend.discuss_prompt'),
    title: t('recommend.title'), skillsLevel: '',
    context: t('recommend.quoted') + '\n' + JSON.stringify(item.suggestion),
  };
  return <div class="rec-discussion">
    <p class="muted">{t('recommend.send_hint')}</p>
    {item.repositoryId
      ? <NewChat parent={{ scope: ChatScope.REPOSITORY, repositoryId: item.repositoryId }} opening={opening}
          onPending={setPending} onCreated={chat => go('/r/' + item.repositoryId + '/chats/' + encodeURIComponent(chat.id))} />
      : <StudioSetup s={s} active pending={pending} onPending={setPending} close={close} opening={opening}
          onCreated={chat => go('/home?studioChat=' + encodeURIComponent(chat.id))} />}
    <button type="button" class="btn sm" disabled={pending} onClick={close}>{t('reports.cancel')}</button>
  </div>;
}

// The agent profiles that an applied change can name. An empty identifier means every agent.
const profiles = [
  ['', 'recommend.profile_all'], ['lead', 'recommend.profile_lead'], ['team-lead', 'recommend.profile_team_lead'],
  ['builder', 'recommend.profile_builder'], ['test-writer', 'recommend.profile_test_writer'], ['reviewer', 'recommend.profile_reviewer'],
  ['repository', 'recommend.profile_repository'], ['import-lead', 'recommend.profile_import_lead'],
] as const;
const profileLabel = (id: string) => {
  const known = profiles.find(([key]) => key === id);
  return known ? t(known[1]) : id;
};
type Content = { text: string; repositoryId: string; profile: string };

function ChangeForm({ s, initial, busy, action, submit, approveOnly, close }: {
  s: State; initial: Content; busy: boolean; action: string; submit: (content: Content) => void;
  approveOnly?: () => void; close: () => void;
}) {
  const [content, edit] = useState(initial);
  const size = new TextEncoder().encode(content.text.trim()).length;
  return <form class="rec-change" onSubmit={e => { e.preventDefault(); submit({ ...content, text: content.text.trim() }); }}>
    <label>{t('recommend.text')}
      <textarea class="input" rows={3} value={content.text} onInput={e => edit({ ...content, text: e.currentTarget.value })} />
    </label>
    <div class="rec-buttons">
      <label>{t('recommend.scope')}
        <select class="input" aria-label={t('recommend.scope')} value={content.repositoryId} onChange={e => edit({ ...content, repositoryId: e.currentTarget.value })}>
          <option value="">{t('recommend.all')}</option>
          {s.repos.map(r => <option key={r.id} value={r.id}>{r.name}</option>)}
        </select>
      </label>
      <label>{t('recommend.agents')}
        <select class="input" aria-label={t('recommend.agents')} value={content.profile} onChange={e => edit({ ...content, profile: e.currentTarget.value })}>
          {profiles.map(([id, label]) => <option key={id} value={id}>{t(label)}</option>)}
        </select>
      </label>
    </div>
    {size > 2000 && <p role="alert">{t('reports.large')}</p>}
    <div class="rec-buttons">
      <button type="submit" class="btn primary sm" disabled={busy || !size || size > 2000}>{action}</button>
      {approveOnly && <button type="button" class="btn sm" disabled={busy} onClick={approveOnly}>{t('recommend.approve_only')}</button>}
      <button type="button" class="btn sm" disabled={busy} onClick={close}>{t('reports.cancel')}</button>
    </div>
  </form>;
}

type Act = (intent: string, call: (opts: ReturnType<typeof actionOptions>) => Promise<unknown>, done: string) => Promise<boolean>;

function Changes({ s, scope, repositoryId, version, busy, act }: {
  s: State; scope: SessionScope; repositoryId: string; version: number; busy: boolean; act: Act;
}) {
  const [list, set] = useState<InstructionChange[]>();
  const [error, fail] = useState(false);
  const [open, expand] = useState({ id: '', edit: false });
  useEffect(() => {
    let active = true;
    let timer: ReturnType<typeof setTimeout>;
    async function load() {
      try {
        const reply = await scope.clients.settings.listInstructionChanges({ repositoryId }, { signal: scope.signal });
        if (active && scope.isCurrent()) { set(reply.changes); fail(false); }
      } catch (e) { if (active && scope.isCurrent() && !expireSession(scope, e)) fail(true); }
      if (active && scope.isCurrent()) timer = setTimeout(load, 60000);
    }
    void load();
    return () => { active = false; clearTimeout(timer); };
  }, [scope, repositoryId, version]);
  if (error) return <p role="alert">{t('reports.failed')}</p>;
  if (!list?.length) return null;
  const scopeName = (id: string) => id ? s.repos.find(r => r.id === id)?.name ?? t('recommend.unknown') : t('recommend.all');
  const save = async (change: InstructionChange, content: Content | undefined) => {
    const revision = change.revisions[0]?.number ?? 0;
    if (await act(JSON.stringify([change.id, revision, content]), opts => scope.clients.settings.saveInstructionChange(
      { id: change.id, revision, content }, opts), t(content ? 'recommend.applied' : 'recommend.withdrawn'))) expand({ id: '', edit: false });
  };
  return <section class="rec-applied">
    <h3>{t('recommend.changes')}</h3>
    {list.map(change => {
      const current = change.revisions[0];
      if (!current) return null;
      const editable = current.content ?? change.revisions.find(r => r.content)?.content;
      const shown = open.id === change.id;
      return <article key={change.id}>
        <div class="rec-meta">
          {current.content ? <>
            <strong>{profileLabel(current.content.profile)}</strong><span>{scopeName(current.content.repositoryId)}</span>
          </> : <strong>{t('recommend.withdrawn_state')}</strong>}
          <span>{t('recommend.revision', { number: current.number })}</span>
        </div>
        <p>{editable?.text}</p>
        {current.content && <p class="muted">{current.received
          ? t('recommend.received', { count: current.received,
            agent: s.agents.find(a => a.id === current.lastAgentId)?.name || current.lastAgentId,
            date: current.lastReceivedAt ? timestampDate(current.lastReceivedAt).toLocaleString() : '' })
          : t('recommend.not_received')}{current.leftOut > 0 && ' · ' + t('recommend.left_out', { count: current.leftOut })}</p>}
        <div class="rec-buttons">
          {editable && <button type="button" class="btn sm" disabled={busy} onClick={() => expand({ id: change.id, edit: true })}>{t('recommend.edit')}</button>}
          {current.content && <button type="button" class="btn sm" disabled={busy} onClick={() => void save(change, undefined)}>{t('recommend.withdraw')}</button>}
          {change.revisions.length > 1 && <button type="button" class="link" aria-expanded={shown && !open.edit}
            onClick={() => expand(shown && !open.edit ? { id: '', edit: false } : { id: change.id, edit: false })}>{t('recommend.history')}</button>}
        </div>
        {shown && open.edit && editable && <ChangeForm key={current.number} s={s} busy={busy} action={t('recommend.save')}
          initial={{ text: editable.text, repositoryId: editable.repositoryId, profile: editable.profile }}
          submit={content => void save(change, content)} close={() => expand({ id: '', edit: false })} />}
        {shown && !open.edit && <ol class="rec-history">
          {change.revisions.slice(1).map(({ number, content }) => <li key={number}>
            <span class="muted">{t('recommend.revision', { number })}</span>
            {content ? <>
              <span>{content.text}</span>
              <span class="muted">{profileLabel(content.profile)} · {scopeName(content.repositoryId)}</span>
              <button type="button" class="btn sm" disabled={busy} onClick={() => void save(change,
                { text: content.text, repositoryId: content.repositoryId, profile: content.profile })}>{t('recommend.restore')}</button>
            </> : <span>{t('recommend.withdrawn_state')}</span>}
          </li>)}
        </ol>}
      </article>;
    })}
  </section>;
}

export function Recommendations({ s, repositoryId = '' }: { s: State; repositoryId?: string }) {
  const [filter, change] = useState({ repo: repositoryId, approved: false, offset: 0 });
  const { repo, approved, offset } = filter;
  const { scope, data, error, reload } = useRecommendations(repo, approved, offset);
  const [open, expand] = useState('');
  const [applying, apply] = useState('');
  const [version, bump] = useState(0);
  const [chat, discuss] = useState<{ id: string; implement: boolean }>();
  const [notice, show] = useState('');
  const [busy, setBusy] = useState(false);
  const retry = useRef({ intent: '', key: '' });
  function view(update: Partial<typeof filter>) {
    change({ ...filter, offset: 0, ...update });
    expand(''); apply(''); discuss(undefined); show('');
  }
  const act: Act = async (intent, call, done) => {
    if (!scope || !scope.isCurrent() || busy) return false;
    if (retry.current.intent !== intent) retry.current = { intent, key: requestKey() };
    setBusy(true); show('');
    try {
      await call(actionOptions(scope, retry.current.key, scope.signal));
      if (!scope.isCurrent()) return false;
      retry.current.intent = '';
      show(done);
      bump(n => n + 1);
      return true;
    } catch (e) {
      if (!agentActionUnresolved(e)) retry.current.intent = '';
      if (scope.isCurrent() && !expireSession(scope, e)) show(reason(e));
      return false;
    } finally { setBusy(false); }
  };
  async function decide(item: SessionSuggestion, approve: boolean, change?: Content) {
    const settings = scope?.clients.settings;
    if (!settings) return;
    const body = { id: item.id, suggestion: item.suggestion };
    const done = t(change ? 'recommend.applied' : approve ? 'recommend.saved' : 'recommend.dismissed');
    if (!await act(JSON.stringify([item.id, item.suggestion, approve, change]), opts => approve
      ? settings.approveSessionSuggestion({ ...body, apply: change }, opts) : settings.dismissSessionSuggestion(body, opts), done)) return;
    view({ offset: data?.suggestions.length === 1 ? Math.max(0, offset - 100) : offset });
    show(done);
    reload();
  }
  if (!scope) return <p class="muted">{t('reports.offline')}</p>;
  return <div class="rec-list">
    <div class="rec-buttons">
      <div class="seg">
        <button type="button" disabled={busy} aria-pressed={!approved} onClick={() => view({ approved: false })}>{t('recommend.pending')}</button>
        <button type="button" disabled={busy} aria-pressed={approved} onClick={() => view({ approved: true })}>{t('recommend.approved')}</button>
      </div>
      {!repositoryId && <select class="input" aria-label={t('home.home.repository')} value={repo} disabled={busy}
        onChange={e => view({ repo: e.currentTarget.value })}>
        <option value="">{t('recommend.all')}</option>
        {s.repos.map(r => <option key={r.id} value={r.id}>{r.name}</option>)}
      </select>}
      <a class="link" href={href('/settings?section=reports')}>{t('reports.title')}</a>
      <button class="btn sm" type="button" onClick={reload}>{t('reports.refresh')}</button>
    </div>
    {notice && <p role="status">{notice}</p>}
    {approved && <Changes s={s} scope={scope} repositoryId={repo} version={version} busy={busy} act={act} />}
    {error ? <p role="alert">{error}</p> : !data ? <p role="status">{t('app.app.loading')}</p> : <>
      {!data.enabled && <p class="muted">{t('recommend.off')}</p>}
      {data.enabled && !data.suggestions.length && <p class="muted">{t(approved ? 'recommend.no_approved' : 'recommend.empty')}</p>}
      {data.suggestions.map(item => {
        const name = s.repos.find(r => r.id === item.repositoryId)?.name;
        const identity = JSON.stringify([item.id, item.suggestion]);
        return <article key={identity}>
          <div class="rec-meta">
            <strong>{categoryLabel(item.category)}</strong>
            {!repositoryId && <span>{item.repositoryId ? name ?? t('recommend.unknown') : t('recommend.general')}</span>}
            {item.synthesized && <span>{t('recommend.ai')}</span>}
          </div>
          <p>{item.suggestion}</p>
          <div class="rec-buttons">
            <button type="button" class="link" aria-expanded={open === identity}
              onClick={() => expand(open === identity ? '' : identity)}>{t('recommend.sources', { count: item.evidenceCount || item.reportIds.length })}</button>
            {!approved && <button type="button" class="btn sm" disabled={busy} aria-expanded={applying === identity}
              onClick={() => apply(applying === identity ? '' : identity)}>{t('recommend.approve')}</button>}
            {chatsOffered() && (!item.repositoryId || name) && <>
              <button type="button" class="btn sm" onClick={() => discuss({ id: identity, implement: false })}>{t('recommend.discuss')}</button>
              {approved && item.repositoryId && <button type="button" class="btn primary sm" onClick={() => discuss({ id: identity, implement: true })}>{t('recommend.start')}</button>}
            </>}
            {!approved && <button type="button" class="btn sm" disabled={busy} onClick={() => void decide(item, false)}>{t('reports.dismiss')}</button>}
          </div>
          {applying === identity && <ChangeForm s={s} busy={busy} action={t('recommend.apply')}
            initial={{ text: item.suggestion, repositoryId: item.repositoryId, profile: '' }}
            submit={content => void decide(item, true, content)} approveOnly={() => void decide(item, true)} close={() => apply('')} />}
          {open === identity && <Evidence scope={scope} item={item} />}
          {chat?.id === identity && <Discussion key={String(chat.implement)} s={s} item={item} implement={chat.implement} close={() => discuss(undefined)} />}
        </article>;
      })}
      <div class="rec-buttons">
        {offset > 0 && <button type="button" class="btn sm" onClick={() => view({ offset: offset - 100 })}>{t('reports.newer')}</button>}
        {data.hasMoreSuggestions && <button type="button" class="btn sm" onClick={() => view({ offset: offset + 100 })}>{t('reports.older')}</button>}
      </div>
    </>}
  </div>;
}
