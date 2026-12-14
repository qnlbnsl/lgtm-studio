import { expect, type Page } from '@playwright/test';

/** Gives the real server an account that the scripted client can verify offline. */
export async function seedSignInAccount(page: Page, harness: 'claude' | 'codex', name: string): Promise<void> {
  const data = harness === 'claude'
    ? { harness, name, claudeToken: 'browser-fixture-token' }
    : { harness, name, syncSession: true };
  await writeFixtureSignIn(page, 'AddSignIn', data);
}

export async function setFixtureSignInEnabled(page: Page, signInId: string, enabled: boolean): Promise<void> {
  await writeFixtureSignIn(page, 'UpdateSignIn', { signInId, enabled });
}

async function writeFixtureSignIn(page: Page, method: 'AddSignIn' | 'UpdateSignIn', data: object): Promise<void> {
  const response = await page.request.post(`/lgtm.v1.SignInService/${method}`, {
    headers: { 'Lgtm-Request-Key': crypto.randomUUID(), 'Connect-Protocol-Version': '1' }, data,
  });
  expect(response.ok(), `${method} on the fixture server (${response.status()})`).toBe(true);
}
