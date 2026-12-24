// The versions of a definition, and the owner's decisions about them.
import { useState } from 'preact/hooks';
import { timestampMs } from '@bufbuild/protobuf/wkt';
import { DiffView } from '../../agent-files';
import { go, Icon } from '../../lib';
import { confirm, toast } from '../../actions';
import { Empty } from '../../ui';
import { t } from '../../texts';
import * as wf from '../../server/workflows';
import { placePath, savedAgo, stateName } from './shared';

/** Sends the owner's decision of a version. A revocation first says how many agents it stops. */
export function decide(ref: wf.Ref, name: string, version: Pick<wf.DefinitionVersion, 'version' | 'runningAgents'>, decision: wf.DefinitionDecision, done: () => void): void {
  const send = async () => {
    try { await wf.decideDefinition(ref, version.version, decision); toast(t('workflows.decision.saved')); done(); } catch (e) { toast(wf.failure(e), 'error'); }
  };
  if (decision === wf.DefinitionDecision.REVOKE) confirm({ title: t('workflows.decision.revoke_title', { name, version: version.version }), body: t('workflows.decision.revoke_body', { count: version.runningAgents }),
    action: t('workflows.decision.revoke_action', { count: version.runningAgents }), danger: true, waitForReply: true, onConfirm: send });
  else if (decision === wf.DefinitionDecision.RETIRE) confirm({ title: version.version ? t('workflows.decision.retire_title', { name, version: version.version }) : t('workflows.list.delete_title', { name }), body: t('workflows.decision.retire_body'),
    action: version.version ? t('workflows.decision.retire') : t('workflows.list.delete'), danger: true, waitForReply: true, onConfirm: send });
  else void send();
}

/** The edit of each file of a repository, as its commit will show it. */
export const FileEdits = ({ files }: { files: wf.DefinitionFile[] }) => <>{files.map((f) => <div key={f.path}><code>{f.path}</code><DiffView before={f.before ?? ''} after={f.content} label={f.path} /></div>)}</>;

/** Why a version was saved. Empty for the owner's own edit. */
const causeName = ({ cause }: wf.DefinitionVersion): string => cause?.cause.case === 'suggestion' ? t('workflows.history.suggestion', { text: cause.cause.value.text })
  : cause?.cause.case === 'withdraws' ? t('workflows.history.withdraws', { version: cause.cause.value.version }) : cause?.cause.case === 'revertsTo' ? t('workflows.history.reverts', { version: cause.cause.value }) : '';

/** Accepts or refuses a proposed version. Only a version that a commit has can be accepted. */
export function ProposalButtons({ place, name, version, done }: { place: wf.Ref; name: string; version: wf.DefinitionVersion; done: () => void }) {
  return <span class="row"><button type="button" class="btn" onClick={() => decide(place, name, version, wf.DefinitionDecision.REJECT, done)}>{t('workflows.decision.reject')}</button>
    <button type="button" class="btn primary" disabled={!version.sourceCommit} onClick={() => decide(place, name, version, wf.DefinitionDecision.APPROVE, done)}>{t('workflows.decision.approve', { version: version.version })}</button></span>;
}

export function History({ place, name, opened, restore, readOnly, pending, changed }: { place: wf.Ref; name: string; opened: Pick<wf.Opened<unknown>, 'version' | 'versions'>; restore: (version: number) => void; readOnly: boolean; pending: boolean; changed: () => void }) {
  if (place.scope === wf.DefinitionScope.SHIPPED) return <div class="wfb-history"><Empty title={t('workflows.history.shipped')} /></div>;
  const button = (v: wf.DefinitionVersion, label: string, decision: wf.DefinitionDecision) => <button type="button" class="btn" disabled={pending} onClick={() => decide(place, name, v, decision, changed)}>{label}</button>;
  return <div class="wfb-history"><table class="table" data-main aria-label={t('workflows.editor.history')}><thead><tr><th>{t('workflows.list.version')}</th><th>{t('workflows.list.state')}</th><th>{t('workflows.list.saved')}</th><th>{t('workflows.history.agents')}</th><th aria-label={t('workflows.common.actions')} /></tr></thead>
    <tbody>{[...opened.versions].sort((a, b) => b.version - a.version).map((v) => <tr key={v.version}><td>{t('workflows.history.version', { version: v.version })}{v.version === opened.version && <span class="wfb-first">{t('workflows.history.current')}</span>}</td>
      <td>{stateName(v.state)}{v.sourceCommit && <> · <code title={v.sourceCommit}>{v.sourceCommit.slice(0, 9)}</code></>}{causeName(v) && <small class="muted wfb-cause">{causeName(v)}</small>}</td>
      <td title={v.savedAt ? new Date(timestampMs(v.savedAt)).toLocaleString() : undefined}>{v.savedAt ? savedAgo(timestampMs(v.savedAt)) : '—'}</td><td class="num">{v.runningAgents}</td>
      <td><div class="wfb-row-actions">{v.version !== opened.version && !readOnly && <button type="button" class="btn" disabled={pending} onClick={() => v.state === wf.DefinitionState.PROPOSED ? go(`${placePath(place)}?version=${v.version}`) : restore(v.version)}>{t('workflows.history.open')}</button>}
        {v.state === wf.DefinitionState.PROPOSED && <ProposalButtons place={place} name={name} version={v} done={changed} />}
        {v.state === wf.DefinitionState.APPROVED && button(v, t('workflows.decision.retire'), wf.DefinitionDecision.RETIRE)}
        {(v.state === wf.DefinitionState.APPROVED || v.state === wf.DefinitionState.RETIRED) && button(v, t('workflows.decision.revoke'), wf.DefinitionDecision.REVOKE)}</div></td></tr>)}</tbody></table></div>;
}

/** What a proposed version changes against the version that new runs use. */
export function Proposal({ place, name, version, before, after, files = [], reread, done }: { place: wf.Ref; name: string; version: wf.DefinitionVersion; before: wf.Definition | null; after: wf.Definition; files?: wf.DefinitionFile[]; reread?: () => void; done: () => void }) {
  const [open, setOpen] = useState(true), [busy, setBusy] = useState(false);
  const act = async (call: () => Promise<string>) => {
    if (busy) return; setBusy(true);
    try { toast(await call()); reread?.(); } catch (e) { toast(wf.failure(e), 'error'); } finally { setBusy(false); }
  };
  const write = () => act(async () => { await wf.writeDefinitionFiles(place, version.version); return t('workflows.decision.written'); });
  const read = () => act(async () => { const r = await wf.readRepositoryDefinitions(place.repositoryId); return r.problems[0] ?? (r.proposed.length ? t('workflows.list.read_changes', { count: r.proposed.length }) : t('workflows.list.read_same')); });
  return <section class="wfb-proposal" aria-label={t('workflows.decision.changes')}><header><Icon name="git-commit-horizontal" size={14} /><strong>{t('workflows.decision.waits', { version: version.version })}</strong>{version.sourceCommit ? <code title={version.sourceCommit}>{version.sourceCommit.slice(0, 9)}</code> : <span class="muted">{t('workflows.decision.not_committed')}</span>}{causeName(version) && <span class="muted wfb-cause">{causeName(version)}</span>}<span class="grow" />
    {!version.sourceCommit && <><button type="button" class="btn" disabled={busy} onClick={() => void write()}>{t('workflows.decision.write')}</button><button type="button" class="btn" disabled={busy} onClick={() => void read()}>{t('workflows.list.read')}</button></>}
    <button type="button" class="btn" aria-expanded={open} onClick={() => setOpen(!open)}>{t('workflows.decision.changes')}</button><ProposalButtons place={place} name={name} version={version} done={done} /></header>
    {open && <div class="wfb-proposal-diff">{files.length > 0 && !version.sourceCommit ? <FileEdits files={files} /> : <DiffView before={before ? wf.textOf(before) : ''} after={wf.textOf(after)} label={t('workflows.decision.changes')} />}</div>}</section>;
}
