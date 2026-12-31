import type { Agent } from '@lgtm/api/agents';

// A missing optional value inside the mask clears it. Fields outside
// the mask retain their previous values, including large task records.
export function applyAgentPatch(previous: Agent, patch: Agent, fields: readonly string[]): Agent {
  const fresh = { ...previous };
  for (const name of fields) {
    if (name === 'id' || name.startsWith('$') || name in Object.prototype) continue;
    Object.assign(fresh, { [name]: patch[name as keyof Agent] });
  }
  return fresh;
}
