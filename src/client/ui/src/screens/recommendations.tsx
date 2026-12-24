import { useEffect, useRef, useState } from 'preact/hooks';
import { ChatScope } from '@lgtm/api/chats';
import { create } from '@bufbuild/protobuf';
import { timestampDate } from '@bufbuild/protobuf/wkt';
import { AppliedSuggestionSchema } from '@lgtm/api/workflows';
import type { ListSessionReportsResponse, SessionReport, SessionSuggestion } from '@lgtm/api/settings';
import { go, href } from '../lib';
import { actionOptions, requestKey } from '../server/agent-actions';
import { agentActionUnresolved } from '../server/agent-copy';
import { chatsOffered } from '../server/chats';
import { settingsOffered } from '../server/settings';
import * as wf from '../server/workflows';
import { captureSession, expireSession, reason, type SessionScope } from '../server/sync';
import { t } from '../texts';
import type { State } from '../types';
import { StudioSetup } from './global-chat';
import { NewChat } from './scoped-chat';
import { ChangeEditor, without } from './workflows/change';
import { placeName, placePath } from './workflows/shared';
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

const agentPlace = (id: string, repositoryId: string): wf.Ref => ({ kind: wf.DefinitionKind.AGENT, id, repositoryId,
  scope: repositoryId ? wf.DefinitionScope.REPOSITORY : wf.DefinitionScope.GLOBAL });
const samePlace = (a: wf.Ref, b: wf.Ref) => placePath(a) === placePath(b);
// As many receivers as the server puts in one reply.
const receiversPerPage = 20;
// No start carries the prompt of these profiles, so a change of them reaches nobody.
const promptUnused = ['global-chat', 'starter-chat', 'architecture'];

/** The approval of a suggestion as the next version of one profile, for every project or for one repository. */
function ApplyForm({ s, item, entries, busy, approveOnly, applied, close }: {
  s: State; item: SessionSuggestion; entries: wf.DefinitionEntry[]; busy: boolean; approveOnly: (() => void) | undefined; applied: (place: wf.Ref, version: number) => void; close: () => void;
}) {
  const [repositoryId, scopeTo] = useState(s.repos.some(r => r.id === item.repositoryId) ? item.repositoryId : '');
  const [agent, choose] = useState('');
  const agents = [...new Map(entries.filter(e => e.ref!.kind === wf.DefinitionKind.AGENT && !promptUnused.includes(e.ref!.id) &&
    (e.current || e.ref!.scope === wf.DefinitionScope.SHIPPED) && (!e.ref!.repositoryId || e.ref!.repositoryId === repositoryId))
    .sort((a, b) => a.ref!.scope - b.ref!.scope).map(e => [e.ref!.id, e.name || e.ref!.id])).entries()];
  const known = agents.some(([id]) => id === agent);
  const place = agentPlace(agent, repositoryId);
  const buttons = <>
    {approveOnly && <button type="button" class="btn sm" disabled={busy} onClick={approveOnly}>{t('recommend.approve_only')}</button>}
    <button type="button" class="btn sm" disabled={busy} onClick={close}>{t('reports.cancel')}</button>
  </>;
  return <div class="rec-applied">
    <div class="rec-buttons">
      <label>{t('recommend.scope')}
        <select class="input" aria-label={t('recommend.scope')} value={repositoryId} onChange={e => scopeTo(e.currentTarget.value)}>
          <option value="">{t('workflows.place.global')}</option>
          {s.repos.map(r => <option key={r.id} value={r.id}>{r.name}</option>)}
        </select>
      </label>
      <label>{t('recommend.agents')}
        <select class="input" aria-label={t('recommend.agents')} value={known ? agent : ''} onChange={e => choose(e.currentTarget.value)}>
          <option value="" disabled>{t('recommend.choose_agent')}</option>
          {agents.map(([id, name]) => <option key={id} value={id}>{name}</option>)}
        </select>
      </label>
    </div>
    {known ? <ChangeEditor key={placePath(place)} s={s} place={place} action={t('recommend.apply')}
      cause={{ case: 'suggestion', value: create(AppliedSuggestionSchema, { id: item.id, text: item.suggestion }) }}
      revise={prompt => prompt + '\n\n' + item.suggestion} saved={version => applied(place, version)}>{buttons}</ChangeEditor>
      : <div class="rec-buttons">{buttons}</div>}
  </div>;
}

/** Takes one change back. The text that the change added is already out of the new version. */
function Withdrawal({ s, change, saved, close }: { s: State; change: wf.SuggestedChange; saved: (version: number) => void; close: () => void }) {
  const [brought, set] = useState<{ before: string; after: string }>();
  const [error, fail] = useState('');
  useEffect(() => {
    let active = true;
    void wf.readDefinition(wf.refOf(change.change!), change.change!.version).then(r => {
      if (active && r.value.case === 'profile') set({ before: r.origin?.before?.prompt ?? '', after: r.value.value.prompt });
    }, e => { if (active) fail(wf.failure(e)); });
    return () => { active = false; };
  }, []);
  const cancel = <button type="button" class="btn sm" onClick={close}>{t('reports.cancel')}</button>;
  if (!brought) return error ? <p role="alert">{error}</p> : <p role="status">{t('app.app.loading')}</p>;
  return <ChangeEditor s={s} place={wf.refOf(change)} action={t('recommend.withdraw')} cause={{ case: 'withdraws', value: change.change! }}
    revise={prompt => without(prompt, brought.before, brought.after)} saved={saved}>{cancel}</ChangeEditor>;
}

const changeState = (state: wf.SuggestedChangeState) => state === wf.SuggestedChangeState.ACTIVE ? t('recommend.active')
  : state === wf.SuggestedChangeState.PROPOSED ? t('workflows.state.proposed') : t('recommend.ended');

/** The runs and conversations that received a change, a page at a time. The list brings the first page. */
function Receivers({ change }: { change: wf.SuggestedChange }) {
  const [offset, move] = useState(0);
  const [page, set] = useState<{ offset: number; change?: wf.SuggestedChange }>();
  const [error, fail] = useState('');
  useEffect(() => {
    if (!offset) return;
    let active = true;
    fail('');
    void wf.readSuggestedChange(change, offset).then(next => { if (active) set({ offset, change: next }); }, e => { if (active) fail(wf.failure(e)); });
    return () => { active = false; };
  }, [offset, change]);
  const shown = offset ? page?.offset === offset ? page.change : undefined : change;
  const receivers = shown?.receivers ?? [], end = offset + receivers.length;
  return <>
    {error ? <p role="alert">{error}</p> : offset > 0 && page?.offset !== offset ? <p role="status">{t('app.app.loading')}</p>
      : <ul class="rec-history">{receivers.map(r => <li key={r.projectId + r.runNumber + r.agentId}>
        {r.projectId ? <a class="link" href={href('/p/' + encodeURIComponent(r.projectId) + '/status')}>{r.name || r.projectId}</a> : <span>{r.name || r.agentId}</span>}
        {r.runNumber > 0 && <span class="muted">{t('recommend.run', { number: r.runNumber })}</span>}
        <span class="muted">{t('workflows.history.version', { version: r.profileVersion })}</span>
        <span class="muted">{r.receivedAt ? timestampDate(r.receivedAt).toLocaleString() : ''}</span>
      </li>)}</ul>}
    {(offset > 0 || end < change.received) && <div class="rec-buttons">
      {offset > 0 && <button type="button" class="btn sm" onClick={() => move(Math.max(0, offset - receiversPerPage))}>{t('reports.previous')}</button>}
      {receivers.length > 0 && end < change.received && <button type="button" class="btn sm" onClick={() => move(end)}>{t('reports.next')}</button>}
    </div>}
  </>;
}

/** Every suggestion that a profile got, with the runs that received it. */
function Changes({ s, scope, repositoryId, entries, version, saved }: {
  s: State; scope: SessionScope; repositoryId: string; entries: wf.DefinitionEntry[]; version: number; saved: (place: wf.Ref, version: number) => void;
}) {
  const [list, set] = useState<wf.SuggestedChange[]>();
  const [error, fail] = useState('');
  const [open, expand] = useState({ id: '', withdraw: false });
  useEffect(() => {
    let active = true;
    let timer: ReturnType<typeof setTimeout>;
    async function load() {
      try {
        const changes = await wf.listSuggestedChanges(repositoryId);
        if (active && scope.isCurrent()) { set(changes); fail(''); }
      } catch (e) { if (active && scope.isCurrent()) fail(wf.failure(e)); }
      if (active && scope.isCurrent()) timer = setTimeout(load, 60000);
    }
    void load();
    return () => { active = false; clearTimeout(timer); };
  }, [scope, repositoryId, version]);
  if (error) return <p role="alert">{error}</p>;
  if (!list?.length) return null;
  return <section class="rec-applied">
    <h3>{t('recommend.changes')}</h3>
    {list.map(change => {
      const place = wf.refOf(change), id = placePath(place) + placePath(wf.refOf(change.change!)) + change.change!.version;
      const proposed = change.state === wf.SuggestedChangeState.PROPOSED && entries.find(e => samePlace(wf.refOf(e), place))?.proposed;
      const shown = open.id === id;
      return <article key={id}>
        <div class="rec-meta">
          <a class="link" href={href(placePath(place) + (proposed ? '?version=' + proposed.version : ''))}>{change.profileName}</a>
          <span>{placeName(place, s)}</span><span>{changeState(change.state)}</span>
        </div>
        <p>{change.suggestion!.text}</p>
        <div class="rec-buttons">
          {change.received ? <button type="button" class="link" aria-expanded={shown && !open.withdraw}
            onClick={() => expand({ id: shown && !open.withdraw ? '' : id, withdraw: false })}>{t('recommend.received', { count: change.received })}</button>
            : <span class="muted">{t('recommend.not_received')}</span>}
          {change.state !== wf.SuggestedChangeState.ENDED && <button type="button" class="btn sm" aria-expanded={shown && open.withdraw}
            onClick={() => expand({ id: shown && open.withdraw ? '' : id, withdraw: true })}>{t('recommend.withdraw')}</button>}
        </div>
        {shown && !open.withdraw && <Receivers change={change} />}
        {shown && open.withdraw && <Withdrawal s={s} change={change} close={() => expand({ id: '', withdraw: false })}
          saved={next => { expand({ id: '', withdraw: false }); saved(place, next); }} />}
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
  const [entries, setEntries] = useState<wf.DefinitionEntry[]>([]);
  const profiles = !!scope && wf.workflowsOffered();
  useEffect(() => {
    if (!profiles) return;
    let active = true;
    void wf.listDefinitions().then(r => { if (active) setEntries(r.entries); }, e => { if (active) show(wf.failure(e)); });
    return () => { active = false; };
  }, [profiles, version]);
  // A global version is in force at once. A repository's version opens with the files that the owner commits.
  function applied(place: wf.Ref, saved: number) {
    if (place.scope === wf.DefinitionScope.REPOSITORY) return go(placePath(place) + '?version=' + saved);
    view({ approved: true });
    show(t('workflows.editor.saved', { version: saved }));
    bump(n => n + 1);
    reload();
  }
  async function decide(item: SessionSuggestion, approve: boolean) {
    if (!scope || !scope.isCurrent() || busy) return;
    const intent = JSON.stringify([item.id, item.suggestion, approve]);
    if (retry.current.intent !== intent) retry.current = { intent, key: requestKey() };
    setBusy(true); show('');
    try {
      const settings = scope.clients.settings, options = actionOptions(scope, retry.current.key, scope.signal);
      const body = { id: item.id, suggestion: item.suggestion };
      await (approve ? settings.approveSessionSuggestion(body, options) : settings.dismissSessionSuggestion(body, options));
      if (!scope.isCurrent()) return;
      retry.current.intent = '';
      view({ offset: data?.suggestions.length === 1 ? Math.max(0, offset - 100) : offset });
      show(t(approve ? 'recommend.saved' : 'recommend.dismissed'));
      reload();
    } catch (e) {
      if (!agentActionUnresolved(e)) retry.current.intent = '';
      if (scope.isCurrent() && !expireSession(scope, e)) show(reason(e));
    } finally { setBusy(false); }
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
    {approved && profiles && <Changes s={s} scope={scope} repositoryId={repo} entries={entries} version={version} saved={applied} />}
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
            {profiles ? <button type="button" class="btn sm" disabled={busy} aria-expanded={applying === identity}
              onClick={() => apply(applying === identity ? '' : identity)}>{t(approved ? 'recommend.apply' : 'recommend.approve')}</button>
              : !approved && <button type="button" class="btn sm" disabled={busy} onClick={() => void decide(item, true)}>{t('recommend.approve')}</button>}
            {chatsOffered() && (!item.repositoryId || name) && <>
              <button type="button" class="btn sm" onClick={() => discuss({ id: identity, implement: false })}>{t('recommend.discuss')}</button>
              {approved && item.repositoryId && <button type="button" class="btn primary sm" onClick={() => discuss({ id: identity, implement: true })}>{t('recommend.start')}</button>}
            </>}
            {!approved && <button type="button" class="btn sm" disabled={busy} onClick={() => void decide(item, false)}>{t('reports.dismiss')}</button>}
          </div>
          {applying === identity && <ApplyForm s={s} item={item} entries={entries} busy={busy} applied={applied}
            approveOnly={approved ? undefined : () => void decide(item, true)} close={() => apply('')} />}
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
