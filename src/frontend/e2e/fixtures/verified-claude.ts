import type { MessageInitShape } from '@bufbuild/protobuf';
import type { HarnessChoiceSchema, HarnessDescriptionSchema } from '@lgtm/api/agents';
import { SignInMachineState, type SignInSchema } from '@lgtm/api/signins';

export function verifiedClaude(clientId: string, name: string, reported: MessageInitShape<typeof HarnessDescriptionSchema>) {
  const id = `${clientId}-claude-account`;
  const description = { ...reported, signedIn: true };
  const signIn = {
    id, harness: 'claude', registryId: 'claude-acp', name, enabled: true,
    machines: [{ clientId, state: SignInMachineState.WORKS, preferred: true, description }],
  } satisfies MessageInitShape<typeof SignInSchema>;
  const choice = {
    id: `${clientId}-claude`, clientId, harness: signIn.harness, signInId: id,
    result: { case: 'description', value: description },
  } satisfies MessageInitShape<typeof HarnessChoiceSchema>;
  return { signIn, choice };
}
