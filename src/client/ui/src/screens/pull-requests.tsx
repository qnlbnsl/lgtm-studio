import { ThreadItemKind } from '@lgtm/api/agents';
import { ChatScope, type Chat } from '@lgtm/api/chats';
import type { GitHubPull, GitHubPullTarget, PrepareGitHubReviewResponse } from '@lgtm/api/connections';
import { useEffect, useRef, useState } from 'preact/hooks';
import { Dialog } from '../ui';
import { connectionsOffered, listPulls, prepareReview, submitReview } from '../server/connections';
import { captureSession, expireSession, reason, type SessionScope } from '../server/sync';
import { chatsOffered, useChats } from '../server/chats';
import { ChatConversation, chatStatus } from './scoped-chat';
import { StudioSetup } from './global-chat';
import { t } from '../texts';
import type { Repo, State } from '../types';
import '../css/pull-requests.css';

export function PullRequests({ s, repo }: { s: State; repo: Repo }) {
  const scope = captureSession();
  if (!scope || !connectionsOffered() || !repo.remote && !repo.remoteOmitted) {
    return <p class="cc-none muted">{t('pulls.no_remote')}</p>;
  }
  return <PullList scope={scope} s={s} repo={repo} />;
}

function PullList({ s, repo, scope }: { s: State; repo: Repo; scope: SessionScope }) {
  const [query, setQuery] = useState({ page: 1 });
  const [items, setItems] = useState<GitHubPull[]>([]);
  const [more, setMore] = useState(false);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [selected, setSelected] = useState<GitHubPull>();
  useEffect(() => {
    let current = true;
    setLoading(true);
    setError('');
    void listPulls(scope, repo.id, query.page).then(({ pulls, more }) => {
      if (!current) return;
      setItems(pulls);
      setMore(more);
    }).catch((e) => { if (current) setError(reason(e)); })
      .finally(() => { if (current) setLoading(false); });
    return () => { current = false; };
  }, [query, repo.id, scope]);
  return <>
    {loading ? <p role="status">{t('pulls.loading')}</p> : error ? <p role="status" class="cc-none">{error}</p>
      : !items.length ? <p class="cc-none muted">{t('pulls.empty')}</p>
        : <ul class="cc-rows pull-rows">{items.map((pr) => pr.target && <li key={pr.target.number}>
          <div class="cc-row"><div class="what">
            <a class="link" href={pullUrl(pr.target)} target="_blank" rel="noreferrer">#{pr.target.number} {pr.title}</a>
            <p class="muted">{pr.draft && <>{t('pulls.draft')} · </>}{pr.author} → {pr.baseBranch}</p>
          </div></div>
          <button type="button" class="btn sm" onClick={() => setSelected(pr)}>{t('pulls.review')}</button>
        </li>)}</ul>}
    <div class="pull-actions">
      <button type="button" class="link" disabled={loading} onClick={() => setQuery({ ...query })}>{t('pulls.refresh')}</button>
      {query.page > 1 && <button type="button" class="link" disabled={loading} onClick={() => setQuery({ page: query.page - 1 })}>{t('pulls.previous')}</button>}
      {more && !error && <button type="button" class="link" disabled={loading} onClick={() => setQuery({ page: query.page + 1 })}>{t('pulls.next')}</button>}
    </div>
    {selected?.target && <PullDialog s={s} scope={scope} pull={selected} target={selected.target} close={() => setSelected(undefined)} />}
  </>;
}

function showEvidence(raw: string) {
  try { return JSON.stringify(JSON.parse(raw), null, 2); } catch { return raw; }
}

const pullUrl = (p: GitHubPullTarget) => 'https://github.com/' + p.repository + '/pull/' + p.number;
const label = (p: GitHubPullTarget) => [p.repositoryId, p.number, p.head, p.base].join('/');
type PullProps = { scope: SessionScope; s: State; pull: GitHubPull; target: GitHubPullTarget; close: () => void };

function PullDialog({ scope, s, pull, target, close }: PullProps) {
  const [pending, setPending] = useState(false);
  const [current, setCurrent] = useState<Chat | null>();
  const { chats, loading, error } = useChats({ scope: ChatScope.GLOBAL });
  const history = chats.filter((chat) => chat.pullReview === label(target));
  const selected = current === undefined ? history[0] : history.find((chat) => chat.id === current?.id) ?? current;
  const onClose = () => { if (!pending) close(); };
  return <Dialog title={'#' + target.number + ' ' + pull.title} context={target.repository} size="wide" onClose={onClose} closeOnNavigation>
    <div class="pull-review">
      <a href={pullUrl(target)} target="_blank" rel="noreferrer" class="link">
        {t('pulls.target', { head: target.head.slice(0, 10), branch: pull.baseBranch, base: target.base.slice(0, 10) })}
      </a>
      {error && <p role="alert">{error}</p>}
      {(history.length > 0 || selected) && <label class="field"><span class="label">{t('pulls.history')}</span>
        <select class="select" value={selected?.id ?? ''} disabled={pending}
          onChange={(e) => setCurrent(history.find((chat) => chat.id === e.currentTarget.value) ?? null)}>
          <option value="">{t('pulls.new')}</option>
          {history.map((chat) => <option key={chat.id} value={chat.id}>{[chat.title, chatStatus(s, chat)].filter(Boolean).join(' · ')}</option>)}
        </select>
      </label>}
      {selected ? <ChatConversation key={selected.id} s={s} chat={selected} compact />
        : loading ? <p role="status">{t('app.app.loading')}</p>
          : chatsOffered() && <StartReview scope={scope} target={target} s={s} pending={pending} setPending={setPending} close={onClose} onCreated={setCurrent} />}
      <ReviewPost key={selected?.id ?? 'manual'} scope={scope} target={target} draft={pull.draft} chat={selected ?? null} pending={pending} setPending={setPending} />
    </div>
  </Dialog>;
}

type Pending = { pending: boolean; setPending: (flag: boolean) => void };
function StartReview({ scope, target, s, close, pending, setPending, onCreated }: Omit<PullProps, 'pull'> & Pending & { onCreated: (chat: Chat) => void }) {
  const [snapshot, setSnapshot] = useState<PrepareGitHubReviewResponse>();
  const [error, setError] = useState('');
  useEffect(() => {
    let current = true;
    void prepareReview(scope, target).then((reply) => { if (current) setSnapshot(reply); })
      .catch((e) => { if (current) setError(reason(e)); });
    return () => { current = false; };
  }, [scope, target]);
  if (error) return <p role="alert">{error}</p>;
  if (!snapshot) return <p role="status">{t('pulls.preparing')}</p>;
  const coverage = t('pulls.coverage', { included: snapshot.includedFiles, total: snapshot.totalFiles, files: snapshot.checkedOutFiles });
  const partial = snapshot.includedFiles < snapshot.totalFiles;
  const context = [coverage, partial && t('pulls.partial'), t('pulls.untrusted'), snapshot.evidence].filter(Boolean).join('\n');
  return <>
    <p>{coverage}</p>
    {partial && <p role="status">{t('pulls.partial')}</p>}
    <details><summary>{t('pulls.inspect')}</summary><pre>{showEvidence(snapshot.evidence)}</pre></details>
    <p class="muted">{t('pulls.private')}</p>
    <StudioSetup s={s} active pending={pending} onPending={setPending} close={close}
      opening={{ skillsLevel: '', pullReview: label(target), title: t('pulls.name', { number: target.number, head: target.head.slice(0, 10) }),
        initial: t('pulls.prompt'), context }} onCreated={onCreated} />
  </>;
}

type ReviewEvent = 'APPROVE' | 'COMMENT';
function ReviewPost({ scope, target, draft, chat, pending, setPending }: Pick<PullProps, 'scope' | 'target'> & Pending & { draft: boolean; chat: Chat | null }) {
  const [body, setBody] = useState('');
  const [confirm, setConfirm] = useState<ReviewEvent>();
  const [error, setError] = useState('');
  const [posted, setPosted] = useState('');
  const busy = useRef(false);
  const tooLong = new TextEncoder().encode(body).length > 16384;
  async function act(post?: ReviewEvent) {
    if (busy.current || pending || captureSession() !== scope) return;
    busy.current = true;
    setPending(true);
    setError('');
    try {
      if (post && post === confirm) {
        const reply = await submitReview(scope, target, post, body);
        setPosted(reply.reviewUrl.startsWith(pullUrl(target) + '#pullrequestreview-') ? reply.reviewUrl : pullUrl(target));
      } else if (!post && chat) {
        const page = await scope.clients.agents.listThreadItems({ agentId: chat.agentId, before: 9223372036854775807n }, { signal: scope.signal });
        const item = page.items.findLast((item) => item.kind === ThreadItemKind.AGENT && item.content.case === 'text');
        if (item?.content.case === 'text') setBody(item.content.value);
        else setError(t('pulls.no_reply'));
      }
    } catch (e) {
      expireSession(scope, e);
      setError(reason(e) + (post ? ' ' + t('pulls.check_github') : ''));
      setConfirm(undefined);
    } finally {
      busy.current = false;
      setPending(false);
    }
  }
  if (posted) return <p role="status"><a class="link" href={posted} rel="noreferrer" target="_blank">{t('pulls.posted')}</a></p>;
  return <section class="pull-post">
    {confirm ? <>
      <h3>{t(confirm === 'COMMENT' ? 'pulls.confirm_comment' : 'pulls.confirm_approval', { repository: target.repository, number: target.number, head: target.head.slice(0, 10) })}</h3>
      {body && <pre>{body}</pre>}
      <div class="pull-actions">
        <button type="button" class="btn" disabled={pending} onClick={() => setConfirm(undefined)}>{t('pulls.edit')}</button>
        <button type="button" class="btn primary" disabled={pending} onClick={() => void act(confirm)}>
          {t(confirm === 'COMMENT' ? 'pulls.post' : 'pulls.approve')}</button>
      </div>
    </> : <>
      <label class="field">
        <span class="label">{t('pulls.body')}</span>
        <textarea class="input" rows={4} disabled={pending} value={body} onInput={(e) => setBody(e.currentTarget.value)} />
      </label>
      {tooLong && <p role="alert">{t('pulls.too_long')}</p>}
      <div class="pull-actions">
        {chat && <button type="button" class="btn sm" disabled={pending || !!body} onClick={() => void act()}>{t('pulls.use_reply')}</button>}
        <button type="button" class="btn sm" disabled={pending || !body.trim() || tooLong} onClick={() => setConfirm('COMMENT')}>{t('pulls.preview')}</button>
        {!draft && <button type="button" class="btn sm" disabled={pending || tooLong} onClick={() => setConfirm('APPROVE')}>{t('pulls.preview_approve')}</button>}
      </div>
    </>}
    {error && <p role="alert">{error}</p>}
  </section>;
}
