import { ModelCapability as C } from '@lgtm/api/model_defaults';

export const capabilities = [
  [C.WRITES_CODE, 'code', 'Write code'],
  [C.WRITES_TESTS, 'tests', 'Write tests'],
  [C.WRITES_MESSAGES, 'messages', 'Write commit messages'],
  [C.READ_ONLY_SCOUTING, 'scout', 'Explore code read-only'],
  [C.COORDINATES, 'lead', 'Lead a team'],
  [C.REVIEWS, 'review', 'Review changes'],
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
