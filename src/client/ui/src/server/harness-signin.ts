import type { HarnessChoice } from '@lgtm/api/agents';
import { t } from '../texts';

/** Claude Code's machine login cannot be copied into an agent's private home (issue 2099). */
export const machineLoginUsable = (harness: string): boolean => harness !== 'claude';

/** A machine login is visible evidence, but is not necessarily a sign-in Studio can run with. */
export function machineOnlySignIn(choice: HarnessChoice | undefined): boolean {
  return !!choice && !machineLoginUsable(choice.harness) && !choice.signInId &&
    choice.result.case === 'description' && choice.result.value.signedIn;
}

/** A description must name a Studio sign-in when the machine's login cannot be used. */
export function choiceSignedIn(choice: HarnessChoice | undefined): boolean {
  return choice?.result.case === 'description' && choice.result.value.signedIn && !machineOnlySignIn(choice);
}

/** Suggest a name unique within the harness, including accounts that are turned off. */
export function suggestSignInName(harness: string, rows: readonly { harness: string; name: string }[]): string {
  const base = t('signins.default_name');
  const taken = new Set(rows.filter((row) => row.harness === harness).map((row) => row.name.toLowerCase()));
  let name = base;
  for (let n = 2; taken.has(name.toLowerCase()); n++) name = `${base} ${n}`;
  return name;
}
