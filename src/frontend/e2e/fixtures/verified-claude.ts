import type { MessageInitShape } from '@bufbuild/protobuf';
import type { HarnessChoiceSchema, HarnessDescriptionSchema } from '@lgtm/api/agents';
import { SignInMachineState, type SignInSchema } from '@lgtm/api/signins';

export function verifiedClaude(runnerId: string, name: string, reported: MessageInitShape<typeof HarnessDescriptionSchema>) {
  const id = `${runnerId}-claude-account`;
  const description = { ...reported, signedIn: true };
  const signIn = {
    id, harness: 'claude', registryId: 'claude-acp', name, enabled: true,
    machines: [{ runnerId, state: SignInMachineState.WORKS, preferred: true, description }],
  } satisfies MessageInitShape<typeof SignInSchema>;
  const choice = {
    id: `${runnerId}-claude`, runnerId, harness: signIn.harness, signInId: id,
    result: { case: 'description', value: description },
  } satisfies MessageInitShape<typeof HarnessChoiceSchema>;
  return { signIn, choice };
}
