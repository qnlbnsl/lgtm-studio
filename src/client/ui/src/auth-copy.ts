import { t } from './texts';

/** The harness step has an empty state when there is also no machine approval to offer. */
export function emptyHarnessesText(detected: number, awaitingApproval = false): string | undefined {
  if (detected === 0 && !awaitingApproval) return t('auth.first_run.no_harness_detected');
}
