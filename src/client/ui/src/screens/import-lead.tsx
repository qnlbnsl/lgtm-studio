// The harness that leads an import, chosen before the import starts.
//
// The server names the harnesses of the planning order for the machine, best first. One that only lacks a working sign-in
// stays in the list with its state, so the owner signs in or takes another one before anything of the import exists.
import { useEffect, useId, useRef } from 'preact/hooks';
import type { RepositorySetupResponse } from '@lgtm/api/checkouts';
import { HARNESSES } from '../data';
import { hasHarness } from '../signins';
import { StandingNotice, standingText, standingWord } from '../sign-in-notice';
import { SIGN_IN_HARNESSES, useSignIns } from '../server/signins';
import { isRefusal, readStanding, useStanding } from '../server/sign-in-standing';
import type { SessionScope } from '../server/sync';
import { t } from '../texts';
import type { State } from '../types';
import { useImportChoices } from './start-state';

/** `failure` is the reason of the last refused start. `forget` drops it when the sign-in changes, because it says nothing about the new state. */
export function useImportLead(s: State, scope: SessionScope | null, data: RepositorySetupResponse | undefined, runnerId: string, folder: string, failure: string, forget: () => void) {
  const { rows, seen } = useSignIns(scope);
  const { choices: { harness: picked }, keep } = useImportChoices(folder);
  const machine = s.machines.find((m) => m.id === runnerId);
  const offered = machine ? (data?.importLeadHarnesses ?? []).filter((id) => hasHarness(machine, id)) : [];
  const options = (picked && offered.length && !offered.includes(picked) ? [...offered, picked] : offered)
    .map((harness) => ({ harness, standing: seen && SIGN_IN_HARNESSES.includes(harness) ? readStanding(scope, s, rows, harness, runnerId) : undefined }));
  // Without a choice of the owner, the server takes the first harness of the order that can start, and waits only when none can.
  const first = options.find(({ standing }) => !standing || standing.usable) ?? options.find(({ standing }) => !isRefusal(standing?.kind)) ?? options[0];
  const harness = picked ?? first?.harness;
  const standing = useStanding(scope, s, 'import:' + folder, harness, runnerId);
  const kind = standing?.kind;
  // The server's refusal starts with its signed-out sentence and names the account even for a single sign-in.
  const refused = standing?.kind === 'refused' && standing.signIn && machine &&
    failure.startsWith(t('signins.standing.signed_out', { harness: HARNESSES[standing.harness]?.name ?? standing.harness, machine: machine.name }))
    && failure.endsWith(' ' + standing.signIn.name + '.');
  const last = useRef(kind);
  useEffect(() => {
    if (failure && kind && last.current && last.current !== kind) forget();
    last.current = kind;
  }, [kind]);
  return {
    scope, options, harness, standing,
    /** The reason of the last refused start, unless the state of the sign-in below the choice says the same. */
    failure: standing && offered.length && (refused || failure === standingText(s, standing)) ? '' : failure,
    /** True while the start cannot work, and for a short time while its sign-in is checked on the machine. */
    held: !!standing?.held,
    pick: (id: string) => keep({ harness: id }),
    /** Only a choice of the owner is sent. It limits the lead to that harness, and without it another one can take over. */
    request: picked ? { importLead: { harness: picked } } : {},
  };
}

/** The choice of the import lead's harness, with the state of its sign-in and the way to sign in. */
export function ImportLeadField({ s, lead, disabled }: { s: State; lead: ReturnType<typeof useImportLead>; disabled: boolean }) {
  const id = useId();
  if (!lead.options.length) return null;
  return <div class="si-lead" data-import-lead>
    <div class="field">
      <label for={id}>{t('import_center.lead')}</label>
      <select id={id} class="select" value={lead.harness} disabled={disabled} onChange={(e) => lead.pick(e.currentTarget.value)}>
        {lead.options.map(({ harness, standing }) => <option key={harness} value={harness}>
          {[HARNESSES[harness]?.name ?? harness, standing && standing.kind !== 'works' && standingWord(standing.kind)].filter(Boolean).join(' · ')}
        </option>)}
      </select>
    </div>
    <StandingNotice s={s} scope={lead.scope} standing={lead.standing} />
  </div>;
}
