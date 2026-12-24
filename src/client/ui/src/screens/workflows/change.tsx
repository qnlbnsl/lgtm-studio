// The next version of a profile for a cause: what it starts from, its text, and the difference that the owner approves.
import type { ComponentChildren } from 'preact';
import { useEffect, useRef, useState } from 'preact/hooks';
import { Code, ConnectError } from '@connectrpc/connect';
import { DiffView } from '../../agent-files';
import { captureSession } from '../../server/sync';
import { t } from '../../texts';
import type { State } from '../../types';
import * as wf from '../../server/workflows';
import { FileEdits } from './history';
import { placeName } from './shared';

/** Takes the text out that a change added. The text stays when it was edited since, because the owner then decides. */
export function without(prompt: string, before: string, after: string): string {
  let start = 0, end = 0;
  while (start < before.length && before[start] === after[start]) start++;
  while (end < before.length - start && before[before.length - 1 - end] === after[after.length - 1 - end]) end++;
  const added = start + end === before.length ? after.slice(start, after.length - end) : '';
  const at = added ? prompt.indexOf(added) : -1;
  return at < 0 || prompt.indexOf(added, at + 1) >= 0 ? prompt : prompt.slice(0, at) + prompt.slice(at + added.length);
}

export function ChangeEditor({ s, place, cause, revise, action, saved, children }: {
  s: State; place: wf.Ref; cause: wf.DefinitionCause['cause']; revise: (prompt: string) => string; action: string; saved: (version: number) => void; children: ComponentChildren;
}) {
  const [session] = useState(captureSession);
  const [base, setBase] = useState<wf.Draft | null>(null), [profile, setProfile] = useState<wf.AgentProfile | null>(null);
  const [check, setCheck] = useState<{ of: wf.AgentProfile; problems: string[]; writes: wf.Writes } | null>(null);
  const [error, setError] = useState(''), [pending, setPending] = useState(false), [reads, setReads] = useState(0);
  const mounted = useRef(true);
  useEffect(() => () => { mounted.current = false; }, []);
  const live = () => mounted.current && !!session?.isCurrent();
  useEffect(() => {
    void wf.readDraft(place).then((read) => {
      if (!live()) return;
      const next = wf.copyProfile(read.profile);
      next.prompt = revise(next.prompt);
      setBase(read); setProfile(next);
    }, (e) => { if (live()) setError(wf.failure(e)); });
  }, [reads]);
  useEffect(() => {
    if (!profile) return;
    let active = true;
    const timer = setTimeout(() => wf.checkDefinition(place, { case: 'profile', value: profile }).then(
      (r) => { if (active && live()) setCheck({ of: profile, problems: r.problems, writes: r }); },
      (e) => { if (active && live()) setError(wf.failure(e)); }), 200);
    return () => { active = false; clearTimeout(timer); };
  }, [profile]);
  const same = !!base && !!profile && wf.sameProfile(base.profile, profile);
  const checked = check?.of === profile ? check : null;
  const save = async () => {
    if (!base || !profile || pending) return;
    setPending(true); setError('');
    try {
      const version = await wf.saveDefinition(place, base.base, { case: 'profile', value: profile }, undefined, cause);
      if (live()) saved(version);
    } catch (e) {
      if (!live()) return;
      // Another edit came first. The change is made again from the newer text, and the owner reviews it again.
      if (e instanceof ConnectError && e.code === Code.Aborted) { setError(e.rawMessage); setReads((n) => n + 1); } else setError(wf.failure(e));
    } finally { if (live()) setPending(false); }
  };
  return <form class="rec-change" aria-busy={pending} onSubmit={(e) => { e.preventDefault(); void save(); }}>
    {error && <p role="alert">{error}</p>}
    {base && profile && <>
      <p class="rec-meta"><strong>{placeName(place, s)}</strong><span>{t('workflows.change.base', { place: placeName(base.base.ref, s) })}{base.base.version > 0 && ' · ' + t('workflows.history.version', { version: base.base.version })}</span></p>
      <label>{t('workflows.agents.instructions')}<textarea class="input" rows={8} value={profile.prompt} disabled={pending}
        onInput={(e) => { const next = wf.copyProfile(profile); next.prompt = e.currentTarget.value; setProfile(next); }} /></label>
      {!same && <div class="wfb-proposal-diff">{place.scope === wf.DefinitionScope.REPOSITORY ? <FileEdits files={check?.writes.files ?? []} />
        : <DiffView before={wf.textOf({ case: 'profile', value: base.profile })} after={wf.textOf({ case: 'profile', value: profile })} label={t('workflows.decision.changes')} />}</div>}
      {checked?.writes.filesProblem && <p class="wfb-warn" role="alert">{checked.writes.filesProblem}</p>}
      {checked?.problems.map((p) => <p role="alert" key={p}>{p}</p>)}
    </>}
    <div class="rec-buttons">
      <button type="submit" class="btn primary sm" disabled={pending || !checked || !!checked.problems.length || (same && cause.case !== 'withdraws')}>{place.scope === wf.DefinitionScope.REPOSITORY ? t('workflows.change.propose') : action}</button>
      {children}
    </div>
  </form>;
}
