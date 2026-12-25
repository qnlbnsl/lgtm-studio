// The harness that leads an import, chosen before the import starts.
//
// The server names the harnesses of the planning order for the machine, best first. One that only lacks a working sign-in
// stays in the list with its state, so the owner signs in or takes another one before anything of the import exists.
import { useId, useState } from 'preact/hooks';
import type { RepositorySetupResponse } from '@lgtm/api/checkouts';
import { HARNESSES } from '../data';
import { hasHarness } from '../signins';
import { StandingNotice, standingWord } from '../sign-in-notice';
import { SIGN_IN_HARNESSES, useSignIns } from '../server/signins';
import { readStanding, useStanding } from '../server/sign-in-standing';
import type { SessionScope } from '../server/sync';
import { t } from '../texts';
import type { State } from '../types';

export function useImportLead(s: State, scope: SessionScope | null, data: RepositorySetupResponse | undefined, runnerId: string) {
  const { rows, ready } = useSignIns(scope);
  const [picked, pick] = useState<{ runnerId: string; harness: string }>();
  const machine = s.machines.find((m) => m.id === runnerId);
  const options = !scope || !ready || !machine ? [] : (data?.importLeadHarnesses ?? []).filter((id) => hasHarness(machine, id))
    .map((harness) => ({ harness, kind: SIGN_IN_HARNESSES.includes(harness) ? readStanding(scope, s, rows, harness, runnerId).kind : 'works' as const }));
  // The best harness leads. One that was never signed in here, or that the owner signed out, is passed over for one that was.
  const first = options.find(({ kind }) => !['never', 'machine_only', 'signed_out'].includes(kind)) ?? options[0];
  const harness = picked?.runnerId === runnerId && options.some((x) => x.harness === picked.harness) ? picked.harness : first?.harness;
  const standing = useStanding(scope, s, harness, runnerId);
  return {
    scope, options, harness, standing,
    /** True while the start cannot work, or while its sign-in is checked on the machine. */
    held: !!standing?.held,
    pick: (id: string) => pick({ runnerId, harness: id }),
    /** The choice that the start sends. Without a list, the server chooses. */
    request: harness ? { importLead: { harness } } : {},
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
        {lead.options.map(({ harness, kind }) => <option key={harness} value={harness}>
          {[HARNESSES[harness]?.name ?? harness, kind !== 'works' && standingWord(kind)].filter(Boolean).join(' · ')}
        </option>)}
      </select>
    </div>
    <StandingNotice s={s} scope={lead.scope} standing={lead.standing} />
  </div>;
}
