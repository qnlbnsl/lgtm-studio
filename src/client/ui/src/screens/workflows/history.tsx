// The versions of a definition, and the owner's decisions about them.
import { useState } from 'preact/hooks';
import { Code, ConnectError } from '@connectrpc/connect';
import { timestampMs } from '@bufbuild/protobuf/wkt';
import { DiffView } from '../../agent-files';
import { go, href, Icon } from '../../lib';
import { confirm, toast } from '../../actions';
import { Empty } from '../../ui';
import { t } from '../../texts';
import * as wf from '../../server/workflows';
import type { State } from '../../types';
import { placeName, placePath, savedAgo, stateName } from './shared';

/** Sends the owner's decision of a version. A revocation first says how many agents it stops. */
export function decide(ref: wf.Ref, name: string, version: wf.Decided, decision: wf.DefinitionDecision, done: () => void): void {
  const send = async () => {
    try { await wf.decideDefinition(ref, version, decision); toast(t('workflows.decision.saved')); done(); } catch (e) {
      toast(wf.failure(e), 'error');
      // The version, or the one that it replaces, changed. The page shows the new comparison, and the owner decides again.
      if (e instanceof ConnectError && e.code === Code.Aborted) done();
    }
  };
  if (decision === wf.DefinitionDecision.REVOKE) confirm({ title: t('workflows.decision.revoke_title', { name, version: version.version }), body: t('workflows.decision.revoke_body', { count: version.runningAgents }),
    action: t('workflows.decision.revoke_action', { count: version.runningAgents }), danger: true, waitForReply: true, onConfirm: send });
  else if (decision === wf.DefinitionDecision.RETIRE) confirm({ title: version.version ? t('workflows.decision.retire_title', { name, version: version.version }) : t('workflows.list.delete_title', { name }), body: t('workflows.decision.retire_body'),
    action: version.version ? t('workflows.decision.retire') : t('workflows.list.delete'), danger: true, waitForReply: true, onConfirm: send });
  else void send();
}

/** The edit of each file of a repository, as its commit will show it. */
export const FileEdits = ({ files, named = true }: { files: wf.DefinitionFile[]; named?: boolean }) => <>{files.map((f) => <div key={f.path}>{named && <code>{f.path}</code>}<DiffView before={f.before ?? ''} after={f.content} label={f.path} /></div>)}</>;

/** The files that a save writes into the repository, by name, with the edit of each. The names stay visible, because nothing else is written. */
export const FilesToWrite = ({ writes, open }: { writes: wf.Writes | null; open?: boolean }) => writes && (writes.files.length > 0 || writes.filesProblem) ? <section class="wfb-writes" aria-label={t('workflows.change.writes')}>
  <FilesProblem writes={writes} />
  {writes.files.length > 0 && <details open={open}><summary>{t('workflows.change.writes')}{writes.files.map((f) => <code key={f.path}>{f.path}</code>)}</summary><div class="wfb-proposal-diff"><FileEdits files={writes.files} named={writes.files.length > 1} /></div></details>}</section> : null;
const FilesProblem = ({ writes }: { writes: wf.Writes }) => writes.filesProblem ? <p class="wfb-warn" role="alert"><Icon name="triangle-alert" size={14} /> {writes.filesProblem}</p> : null;

/** Why a version was saved. Empty for the owner's own edit. */
const causeName = ({ cause }: wf.DefinitionVersion): string => cause?.cause.case === 'suggestion' ? t('workflows.history.suggestion', { text: cause.cause.value.text })
  : cause?.cause.case === 'withdraws' ? t('workflows.history.withdraws', { version: cause.cause.value.version }) : cause?.cause.case === 'revertsTo' ? t('workflows.history.reverts', { version: cause.cause.value }) : '';

/** The other versions of the same commit that an approval puts in force too. */
export function Together({ version }: { version: wf.DefinitionVersion }) {
  const others = version.replaces.slice(1);
  return others.length ? <span class="wfb-together muted">{t('workflows.decision.together')}{others.map((r) => { const ref = wf.refOf(r.version!), url = `${placePath(ref)}?version=${r.version!.version}`; return <a class="link" key={url} href={href(url)}>{ref.id} {t('workflows.list.short_version', { version: r.version!.version })}</a>; })}</span> : null;
}

const versionLink = (r: { ref?: wf.DefinitionEntry['ref']; version: number }) => { const ref = wf.refOf(r), url = placePath(ref) + (r.version ? `?version=${r.version}` : ''); return <a class="link" href={href(url)}>{ref.id}{r.version > 0 && ' ' + t('workflows.list.short_version', { version: r.version })}</a>; };
/** What the commit of a proposed version has beside it: the definitions that keep it from its approval, the versions that its workflow goes on to use, and the workflows that it can start. */
export function Beside({ version }: { version: wf.DefinitionVersion }) {
  const uses = version.replaces.flatMap((r) => r.uses);
  return <>{version.blockers.map((b) => <span class="wfb-together wfb-warn" key={b.version!.ref!.id}><Icon name="triangle-alert" size={14} />{t('workflows.decision.blocked')} {b.problem ? b.problem : <>{versionLink(b.version!)} {stateName(b.state)}</>}</span>)}
    {uses.length > 0 && <span class="wfb-together muted">{t('workflows.decision.uses')} {uses.map((r) => <span key={r.ref!.id}>{versionLink(r)}{r.version === 0 && ' · ' + t('workflows.place.shipped')}</span>)}</span>}
    {version.starts.length > 0 && <span class="wfb-together muted">{t('workflows.decision.starts')} {version.starts.map((r) => <span key={r.ref!.id}>{versionLink(r)}</span>)}</span>}</>;
}

/** Accepts or refuses a proposed version. Only a version that a commit has can be accepted, together with the rest of its commit. */
export function ProposalButtons({ place, name, version, held, done }: { place: wf.Ref; name: string; version: wf.DefinitionVersion; held?: boolean; done: () => void }) {
  return <span class="row"><button type="button" class="btn" disabled={held} onClick={() => decide(place, name, version, wf.DefinitionDecision.REJECT, done)}>{t('workflows.decision.reject')}</button>
    {version.sourceCommit && <button type="button" class="btn primary" disabled={held || version.blockers.length > 0} onClick={() => decide(place, name, version, wf.DefinitionDecision.APPROVE, done)}>{version.replaces.length > 1 ? t('workflows.decision.approve_together', { count: version.replaces.length }) : t('workflows.decision.approve', { version: version.version })}</button>}</span>;
}

/** The versions of a definition. `held` while the page has unsaved changes, which no decision may discard. `leave` asks before it opens another version over them. */
export function History({ place, name, opened, restore, readOnly, pending, held, leave, changed }: { place: wf.Ref; name: string; opened: Pick<wf.Opened<unknown>, 'version' | 'versions'>; restore: (version: number) => void; readOnly: boolean; pending: boolean; held: boolean; leave: (open: () => void) => void; changed: () => void }) {
  if (place.scope === wf.DefinitionScope.SHIPPED) return <div class="wfb-history"><Empty title={t('workflows.history.shipped')} /></div>;
  const button = (v: wf.DefinitionVersion, label: string, decision: wf.DefinitionDecision) => <button type="button" class="btn" disabled={pending || held} onClick={() => decide(place, name, v, decision, changed)}>{label}</button>;
  const active = Math.max(0, ...opened.versions.filter((v) => v.state === wf.DefinitionState.APPROVED).map((v) => v.version));
  return <div class="wfb-history"><table class="table" data-main aria-label={t('workflows.editor.history')}><thead><tr><th>{t('workflows.list.version')}</th><th>{t('workflows.list.state')}</th><th>{t('workflows.list.saved')}</th><th>{t('workflows.history.agents')}</th><th aria-label={t('workflows.common.actions')} /></tr></thead>
    <tbody>{[...opened.versions].sort((a, b) => b.version - a.version).map((v) => <tr key={v.version}><td>{t('workflows.history.version', { version: v.version })}{v.version === active && <span class="wfb-first">{t('workflows.history.current')}</span>}</td>
      <td>{stateName(v.state)}{v.sourceCommit && <> · <code title={v.sourceCommit}>{v.sourceCommit.slice(0, 9)}</code></>}{causeName(v) && <small class="muted wfb-cause">{causeName(v)}</small>}</td>
      <td title={v.savedAt ? new Date(timestampMs(v.savedAt)).toLocaleString() : undefined}>{v.savedAt ? savedAgo(timestampMs(v.savedAt)) : '—'}</td><td class="num">{v.runningAgents}</td>
      <td><div class="wfb-row-actions">{v.version !== opened.version && !readOnly && <button type="button" class="btn" disabled={pending} onClick={() => v.state === wf.DefinitionState.PROPOSED ? leave(() => go(`${placePath(place)}?version=${v.version}`)) : restore(v.version)}>{t('workflows.history.open')}</button>}
        {v.state === wf.DefinitionState.PROPOSED && <ProposalButtons place={place} name={name} version={v} held={pending || held} done={changed} />}
        {v.state === wf.DefinitionState.APPROVED && button(v, t('workflows.decision.retire'), wf.DefinitionDecision.RETIRE)}
        {(v.state === wf.DefinitionState.APPROVED || v.state === wf.DefinitionState.RETIRED) && button(v, t('workflows.decision.revoke'), wf.DefinitionDecision.REVOKE)}</div></td></tr>)}</tbody></table></div>;
}

/** A proposed version: what is missing until it is in force, and what it changes against the version that is in force. `held` while the page has unsaved changes. */
export function Proposal({ s, place, name, version, before, after, writes, held, reread, done }: { s: State; place: wf.Ref; name: string; version: wf.DefinitionVersion; before: wf.Definition | undefined; after: wf.Definition; writes: wf.Writes; held: boolean; reread: () => void; done: () => void }) {
  const [open, setOpen] = useState(true), [busy, setBusy] = useState(false);
  const act = async (call: () => Promise<string>) => {
    if (busy) return; setBusy(true);
    try { toast(await call()); reread(); } catch (e) {
      toast(wf.failure(e), 'error');
      // The checkout changed. The page shows what a write changes now.
      if (e instanceof ConnectError && e.code === Code.Aborted) reread();
    } finally { setBusy(false); }
  };
  const write = () => act(async () => { await wf.writeDefinitionFiles(place, version.version, writes); return t('workflows.decision.written'); });
  const read = () => act(async () => { const r = await wf.readRepositoryDefinitions(place.repositoryId); return r.problems[0] ?? (r.proposed.length ? t('workflows.list.read_changes', { count: r.proposed.length }) : t('workflows.list.read_same')); });
  const active = version.replaces[0]?.active, inherited = !!active && active.ref!.scope !== wf.DefinitionScope.REPOSITORY;
  const edits = writes.files.length > 0 && !version.sourceCommit;
  return <section class="wfb-proposal" aria-label={t('workflows.decision.changes')}><header><Icon name="git-commit-horizontal" size={14} /><strong>{t('workflows.decision.waits', { version: version.version })}</strong>{version.sourceCommit ? <code title={version.sourceCommit}>{version.sourceCommit.slice(0, 9)}</code> : <span class="badge warn">{t('workflows.decision.not_committed')}</span>}
    <span class="muted">{!active ? t('workflows.decision.none_active') : t('workflows.decision.active', { version: active.version ? t('workflows.history.version', { version: active.version }) : t('workflows.place.shipped') })}{inherited && active.version > 0 && ' · ' + placeName(wf.refOf(active), s)}</span>
    <Together version={version} /><Beside version={version} />{causeName(version) && <span class="muted wfb-cause">{causeName(version)}</span>}<span class="grow" />
    <span class="row">{!version.sourceCommit && <>{edits && !writes.filesProblem && <button type="button" class="btn" disabled={busy || held} onClick={() => void write()}>{t('workflows.decision.write')}</button>}<button type="button" class="btn" disabled={busy || held} onClick={() => void read()}>{t('workflows.list.read')}</button></>}
    <button type="button" class="btn" aria-expanded={open} onClick={() => setOpen(!open)}>{t('workflows.decision.changes')}</button></span><ProposalButtons place={place} name={name} version={version} held={busy || held} done={done} /></header>
    <FilesProblem writes={writes} />
    {open && <div class="wfb-proposal-diff">{edits && <FileEdits files={writes.files} />}{(!edits || inherited) && <DiffView before={before ? wf.textOf(before) : ''} after={wf.textOf(after)} label={t('workflows.decision.changes')} />}</div>}</section>;
}
