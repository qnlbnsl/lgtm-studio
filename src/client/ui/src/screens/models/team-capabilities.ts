import { ModelCapability as C } from '@lgtm/api/model_defaults';
import { t } from '../../texts';

export const capabilities = [
  [C.WRITES_CODE, 'code', t('models.team_capabilities.capabilities.write_code')],
  [C.WRITES_TESTS, 'tests', t('models.team_capabilities.capabilities.write_tests')],
  [C.WRITES_MESSAGES, 'messages', t('models.team_capabilities.capabilities.write_commit_messages')],
  [C.READ_ONLY_SCOUTING, 'scout', t('models.team_capabilities.capabilities.explore_code_read_only')],
  [C.COORDINATES, 'lead', t('models.team_capabilities.capabilities.lead_a_team')],
  [C.REVIEWS, 'review', t('models.team_capabilities.capabilities.review_changes')],
] as const;

// Treat replies as a proposed checklist. No model, account, vendor or approval
// can be supplied by a chat response.
export function suggestedCapabilities(text: string): C[] | undefined {
  const line = text.trim().split('\n').at(-1)?.trim();
  const names = /^suggestion: ([a-z, ]+)$/i.exec(line ?? '')?.[1]?.toLowerCase().split(',').map((s) => s.trim());
  if (!names?.length) return;
  const tags: C[] = [];
  for (const name of names) {
    const match = capabilities.find(([, token]) => name === token);
    if (!match || tags.includes(match[0])) return;
    tags.push(match[0]);
  }
  return tags;
}
