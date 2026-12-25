// The revision of the web contract that this desktop speaks. contract.test.mjs holds it to the
// website's own constant, because the packaged desktop carries no TypeScript.
export const WEB_CONTRACT = 4;
export const PRODUCT = 'lgtm-studio';

/** Refuses another product or revision before a password or an enrollment token reaches it. */
export function checkContract(server) {
  if (server?.product !== PRODUCT) throw new Error('The address does not answer as an LGTM Studio server.');
  const revision = Number.isInteger(server?.contract) ? server.contract : 'unknown';
  if (revision !== WEB_CONTRACT) {
    throw new Error(`This desktop speaks contract revision ${WEB_CONTRACT}, and the server speaks revision ${revision}.`);
  }
}
