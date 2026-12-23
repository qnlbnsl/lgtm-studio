// Helpers of the specs against the real Go server (issue 1887). The test deploy/test/realserver starts the stack and
// serves its controls under /.harness/ beside the website; see the comment of its controls for what each one does.
import { expect, type APIRequestContext, type Page } from '@playwright/test';

export const exact = { exact: true };

/** Signs in through the website's own sign-in page with the server's password. */
export async function signIn(page: Page, path = '/home'): Promise<void> {
  await page.goto(`/#${path}`);
  await page.getByLabel('Password', exact).fill(process.env.LGTM_REAL_SERVER_PASSWORD!);
  await page.getByRole('button', { name: 'Sign in', ...exact }).click();
  await expect(page.getByLabel('Password', exact)).toHaveCount(0);
}

/** The machine that the harness approved. */
export async function machine(request: APIRequestContext): Promise<{ id: string; name: string }> {
  const reply = await request.get('/.harness/machine');
  expect(reply.ok()).toBe(true);
  return reply.json();
}

/** Replaces fields of the stand-in's configuration of every later start, such as its turns. */
export async function plan(request: APIRequestContext, fields: Record<string, unknown>): Promise<void> {
  expect((await request.post('/.harness/plan', { data: fields })).status()).toBe(204);
}

/** Writes a marker of every start, on which a wait step of the stand-in goes on. */
export async function release(request: APIRequestContext, name: string): Promise<void> {
  expect((await request.post(`/.harness/release?name=${encodeURIComponent(name)}`)).status()).toBe(204);
}

/** What a permission step of the stand-in did, once it is done. */
export interface StepRecord { asked?: boolean; outcome?: string; option?: string; withdrawn?: boolean; ended?: boolean }

/** Waits until the stand-in wrote the record of a step, and returns it. */
export async function record(request: APIRequestContext, name: string): Promise<StepRecord> {
  let found: StepRecord | undefined;
  await expect.poll(async () => {
    const reply = await request.get(`/.harness/record?name=${encodeURIComponent(name)}`);
    if (reply.status() !== 200) return false;
    found = await reply.json() as StepRecord;
    return true;
  }, { message: `the stand-in's record of ${name}` }).toBe(true);
  return found!;
}

/** Makes the companion of Claude Code answer with these windows, and rescans the machine. */
export async function readings(request: APIRequestContext, windows: Record<string, { utilization: number; resetsAt: Date }>): Promise<void> {
  const limits = Object.fromEntries(Object.entries(windows).map(([key, { utilization, resetsAt }]) =>
    [key, { utilization, resets_at: resetsAt.toISOString().replace(/\.\d{3}Z$/, 'Z') }]));
  const answers = { email: 'owner@example.test', organization: 'organization-fixture', usage: { rate_limits_available: true, rate_limits: limits } };
  expect((await request.post('/.harness/usage', { data: answers })).status()).toBe(204);
}

/** The server of the stand-in's permission steps (src/server/integration/link/testdata/stand-in/permissions.go). */
const permissionServer = 'stand-in-permissions';

type Options = { optionId: string; name: string; kind: string }[];
const options = (...pairs: string[]): Options => {
  const list: Options = [];
  for (let i = 0; i + 1 < pairs.length; i += 2) list.push({ optionId: pairs[i]!, name: pairs[i]!, kind: pairs[i + 1]! });
  return list;
};

/**
 * A step in which the stand-in asks to run a command, in the shape of the Claude Code adapter 0.113.0: the tool call
 * with its kind, then a request with the options allow-once, allow-with-updates and reject. Its record is the marker
 * named result.
 */
export function askCommand(result: string, call: string, command: string, { folder = false } = {}) {
  // With folder, the input also names the session's folder as cwd, as the Codex adapter 2.12.1 sends it. The runner
  // reads the folder of a request only from there.
  const input = { command, description: 'Run the command', ...(folder && { cwd: '@cwd@' }) };
  return { call: { server: permissionServer, tool: 'ask', result, arguments: {
    update: { toolCallId: call, title: command, kind: 'execute', status: 'pending', rawInput: input },
    tool_call: { toolCallId: call, title: command, rawInput: input },
    options: options('allow-once', 'allow_once', 'allow-with-updates', 'allow_always', 'reject', 'reject_once'),
  } } };
}

/** A step in which the stand-in waits for the marker of release. */
export const wait = (name: string) => ({ wait: name });
/** A step in which the stand-in writes a chunk of its answer. */
export const text = (value: string) => ({ text: value });
