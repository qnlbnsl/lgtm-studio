// The account of the Architecture agent: its harness, sign-in, model and effort.
//
// The agent runs on the runner that holds the checkout, so the runner is given and the person does not choose it.
// The four choices follow the rules of a new global chat: only a harness with a working sign-in on that runner is
// offered, and the model and the effort come from what that sign-in reports. The page remembers the last choice in
// the browser, so the next analysis and the first question start from it.
import type { ComponentChildren } from 'preact';
import { useEffect, useState } from 'preact/hooks';
import { HARNESSES } from '../../data';
import { href, persist, remember } from '../../lib';
import { modelOptions } from '../../model-options';
import { realLeadChoiceOptions, resolveRealLeadChoice } from '../../project-lead';
import { ofHarness, signInsOffered, usableOn, useSignIns } from '../../server/signins';
import { useStanding } from '../../server/sign-in-standing';
import { StandingNotice, standingWord, useHarnessesInNeed } from '../../sign-in-notice';
import type { SessionScope } from '../../server/sync';
import { t } from '../../texts';
import type { State } from '../../types';

/** The account that a job or a question names. An empty model or effort means the default of the harness. */
export interface AccountChoice { harness: string; signInId: string; modelId: string; effortId: string }

interface Option { id: string; label?: string }
export interface AccountView {
  choice: AccountChoice;
  /** True when the agent can start with the choice on the runner. */
  valid: boolean;
  /** Why the agent cannot start, as one sentence. Empty when it can. */
  problem: string;
  /** True when the problem is that no sign-in works on the runner. */
  needsAccount: boolean;
  /** What is known about the sign-in on the runner, with the way to sign in. Nothing for one that works. */
  notice: ComponentChildren;
  harnesses: Option[];
  accounts: Option[];
  models: Option[];
  efforts: Option[];
  pick(change: Partial<AccountChoice>): void;
}

const STORE = 'architecture-account';
const NONE: AccountChoice = { harness: '', signInId: '', modelId: '', effortId: '' };

/** Works out the account for an agent on one runner. `on` is false while the choice is not shown. */
export function useAccount(s: State, scope: SessionScope | null, runnerId: string, runnerName: string, on: boolean): AccountView {
  const { rows, ready } = useSignIns(on ? scope : null);
  const [saved, setSaved] = useState<Partial<AccountChoice>>(() => persist<Partial<AccountChoice>>(STORE, {}));
  const offered = scope && runnerId && on ? realLeadChoiceOptions(scope, runnerId)
    .filter(({ harness }) => harness === 'claude' || harness === 'codex') : [];
  // A harness whose sign-in does not work on the runner stays in the list with its state.
  const needy = useHarnessesInNeed(on ? scope : null, s, runnerId, offered.map((c) => c.harness)).filter(({ harness }) => harness === 'claude' || harness === 'codex');
  const harness = [...offered, ...needy].some((c) => c.harness === saved.harness) ? saved.harness! : offered[0]?.harness ?? needy[0]?.harness ?? '';
  const accounts = ofHarness(rows, harness).filter((a) => a.enabled && usableOn(a, runnerId));
  const signInId = accounts.some((a) => a.id === saved.signInId) && saved.harness === harness
    ? saved.signInId! : offered.find((c) => c.harness === harness)?.signInId ?? '';
  const standing = useStanding(on ? scope : null, s, 'architecture', harness || undefined, runnerId, signInId);
  const report = scope && signInId ? realLeadChoiceOptions(scope, runnerId, signInId).find((c) => c.harness === harness) : undefined;
  const description = report?.result.case === 'description' ? report.result.value : undefined;
  const models = modelOptions(description?.models ?? []);
  const modelId = models.some((m) => m.id === saved.modelId) ? saved.modelId! : '';
  const efforts = modelId ? models.find((m) => m.id === modelId)?.efforts ?? [] : description?.defaultModelEfforts ?? [];
  const effortId = efforts.some((e) => e.id === saved.effortId) ? saved.effortId! : '';
  const machine = s.machines.find((m) => m.id === runnerId);
  const online = machine?.status === 'online';
  const valid = !!scope && on && online && !standing?.held && !!harness && !!signInId && (!signInsOffered() || (ready && accounts.some((a) => a.id === signInId)))
    && !!resolveRealLeadChoice(scope, runnerId, { harness, signInId, ...(modelId && { modelId }), ...(effortId && { effortId }) });
  const needsAccount = on && online && (!signInsOffered() || ready) && !offered.length && !needy.length;
  const problem = !on || valid ? ''
    : !online ? t('architecture.account.runner_offline', { runner: machine?.name || runnerName || t('architecture.words.the_runner') })
    : signInsOffered() && !ready ? t('app.app.loading')
    : standing?.signIn && standing.kind !== 'works' ? ''
    : needsAccount ? t('architecture.account.no_account', { runner: machine?.name || runnerName || t('architecture.words.the_runner') })
    : t('architecture.account.unavailable');
  const choice = { harness, signInId, modelId, effortId };
  // The shown defaults become the remembered choice once they are usable, so a later visit starts from them.
  useEffect(() => { if (valid) remember(STORE, choice); }, [valid, harness, signInId, modelId, effortId]);
  return {
    choice, valid, problem, needsAccount,
    notice: online && standing?.signIn && <StandingNotice s={s} scope={scope} standing={standing} />,
    harnesses: [...offered.map((c) => ({ id: c.harness, label: HARNESSES[c.harness]?.name ?? c.harness })),
      ...needy.map((c) => ({ id: c.harness, label: (HARNESSES[c.harness]?.name ?? c.harness) + ' · ' + standingWord(c.kind) }))],
    accounts: accounts.map((a) => ({ id: a.id, label: a.name })),
    models, efforts,
    pick(change) {
      // A new harness or sign-in offers other models, so the later choices start again.
      const next = 'harness' in change ? { ...NONE, ...change }
        : 'signInId' in change ? { ...NONE, harness, ...change }
        : 'modelId' in change ? { harness, signInId, effortId: '', ...change }
        : { ...choice, ...change };
      setSaved(next);
    },
  };
}

function Choice({ label, value, options, fallback, onPick }: { label: string; value: string; options: Option[]; fallback?: string; onPick: (id: string) => void }) {
  const missing = !!value && !options.some((option) => option.id === value);
  return <label class="field">
    <span class="label">{label}</span>
    <select class="select" value={value} disabled={!options.length && !fallback} onChange={(e) => onPick(e.currentTarget.value)}>
      {missing && <option disabled value={value}>{t('chats.global.missing')}</option>}
      {fallback && <option value="">{fallback}</option>}
      {options.map((o) => <option key={o.id} value={o.id}>{o.label || o.id}</option>)}
    </select>
  </label>;
}

/** The four choices of the account, and the sentence that says why the agent cannot start. */
export function AccountFields({ view, disabled }: { view: AccountView; disabled?: boolean }) {
  const fallback = t('repositories.page.harness_default');
  const { choice } = view;
  return <div class="arch-account">
    <fieldset class="arch-account-fields" disabled={disabled}>
      <Choice label={t('repositories.page.harness')} value={choice.harness} options={view.harnesses} onPick={(id) => view.pick({ harness: id })} />
      <Choice label={t('signins.lead_account')} value={choice.signInId} options={view.accounts} onPick={(id) => view.pick({ signInId: id })} />
      <Choice label={t('repositories.page.model')} value={choice.modelId} options={view.models} fallback={fallback} onPick={(id) => view.pick({ modelId: id })} />
      <Choice label={t('repositories.page.effort')} value={choice.effortId} options={view.efforts} fallback={fallback} onPick={(id) => view.pick({ effortId: id })} />
    </fieldset>
    {view.notice}
    {view.problem && <p class="arch-note warn" role="status">{view.problem}{' '}
      {view.needsAccount && <a class="link" href={href('/harnesses')}>{t('ui.page_names.harnesses')}</a>}
    </p>}
  </div>;
}
