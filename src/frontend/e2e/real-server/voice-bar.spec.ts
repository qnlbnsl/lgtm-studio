import { create, fromBinary, toBinary } from '@bufbuild/protobuf';
import { expect, test, type Page } from '@playwright/test';
import { VoiceInputSchema, VoiceOutputSchema, type VoiceOutput } from '@lgtm/api/voice_call';
import { exact, plan, signIn, text } from './support';

// The call needs a microphone. Chromium's fake device stands in for one, and the page stands in for the provider.
test.use({
  permissions: ['microphone'],
  launchOptions: { args: ['--use-fake-ui-for-media-stream', '--use-fake-device-for-media-stream'] },
});

async function createProject(page: Page): Promise<string> {
  const repository = page.getByRole('navigation', { name: 'Repositories', ...exact });
  await repository.getByRole('link', { name: 'browser-repository', ...exact }).hover();
  await repository.getByRole('button', { name: 'New project in browser-repository', ...exact }).click();
  const dialog = page.getByRole('dialog', { name: 'New project', ...exact });
  await dialog.getByRole('textbox', { name: 'Goal', ...exact }).fill('Talk about the checkout tests.');
  await dialog.getByRole('button', { name: 'Create project', ...exact }).click();
  await expect(page).toHaveURL(/#\/p\/[^/]+\//);
  return /#\/p\/([^/?]+)/.exec(page.url())![1]!;
}

const shot = async (page: Page, name: string) => {
  if (process.env.LGTM_REAL_SERVER_OUTPUT) await page.screenshot({ path: test.info().outputPath(name + '.png') });
};

// Half a second of a tone, as the provider's 24 kHz PCM16 audio.
function tone() {
  const samples = 12000;
  const bytes = new Uint8Array(samples * 2);
  const view = new DataView(bytes.buffer);
  for (let i = 0; i < samples; i++) view.setInt16(i * 2, Math.round(Math.sin(i / 8) * 12000), true);
  return bytes;
}

test('The voice button greys out without an add-on, and the call bar starts, speaks and asks in the waiting answers', async ({ page, request }) => {
  await signIn(page);
  await plan(request, { turns: [[text('Ready to talk.')]] });
  const project = await createProject(page);
  const chat = `/#/p/${project}/conversation`;
  await page.goto(chat);
  await expect(page.getByText('Ready to talk.', exact)).toBeVisible();
  const composer = page.locator('.composer');
  await expect(composer.getByRole('button', { name: 'No voice add-on is on', ...exact })).toHaveAttribute('aria-disabled', 'true');
  await shot(page, 'voice-none');

  await page.goto('/#/settings?section=addons');
  await page.getByRole('searchbox', { name: 'Search add-ons' }).fill('GPT Live');
  await page.getByRole('table', { name: 'Add-ons' }).getByRole('button', { name: 'Add GPT Live', ...exact }).click();
  const detail = page.getByRole('complementary', { name: 'GPT Live', ...exact });
  await detail.getByRole('button', { name: 'Add', ...exact }).click();
  await detail.getByLabel('OpenAI API key').fill('sk-voice-bar-test');
  await detail.getByRole('button', { name: 'Save key', ...exact }).click();
  await expect(detail.getByText('Key saved', exact)).toBeVisible();

  // The stand-in provider answers the start, speaks once and asks to share messages.
  const received: string[] = [];
  let leadId = '';
  let send: (payload: VoiceOutput['payload']) => void = () => {};
  await page.routeWebSocket(/\/lgtm\.v1\.Voice\/Call$/, (socket) => {
    send = (payload) => socket.send(Buffer.from(toBinary(VoiceOutputSchema, create(VoiceOutputSchema, { payload }))));
    socket.onMessage((data) => {
      if (typeof data === 'string') return;
      const input = fromBinary(VoiceInputSchema, new Uint8Array(data)).payload;
      received.push(input.case ?? '');
      if (input.case === 'start') {
        leadId = input.value.agentId;
        send({ case: 'ready', value: { voice: 'marin', voices: ['marin'] } });
      } else if (input.case === 'receipt') {
        received.push('receipt:' + input.value.proposalId + ':' + input.value.accepted);
      }
    });
  });

  await page.goto(chat);
  const button = composer.locator('.voice-pick');
  await expect(button).toHaveAccessibleName('Voice call');
  await expect(button).not.toHaveAttribute('aria-disabled', 'true');
  await button.click();
  const bar = page.getByRole('region', { name: 'Voice call', ...exact });
  await expect(bar.getByRole('button', { name: 'Start', ...exact })).toBeVisible();
  await expect(bar.getByRole('combobox')).toHaveCount(0);
  await shot(page, 'voice-ready');
  const settings = bar.getByRole('button', { name: 'Voice settings', ...exact });
  await settings.click();
  await expect(settings).toHaveAttribute('aria-expanded', 'true');
  await expect(bar.getByRole('combobox', { name: 'Voice provider', ...exact })).toHaveValue('studio-chatgpt-voice');
  await expect(bar.getByRole('combobox', { name: 'Voice', ...exact })).toBeVisible();
  await shot(page, 'voice-settings');
  await settings.click();
  await expect(bar.getByRole('combobox')).toHaveCount(0);

  await bar.getByRole('button', { name: 'Start', ...exact }).click();
  const end = bar.getByRole('button', { name: 'End call', ...exact });
  await expect(end).toBeVisible();
  expect(received).toContain('start');
  await expect(bar.getByRole('status')).toHaveText('Listening');
  await expect(button).toHaveAccessibleName('Voice call on');
  await expect(button).toHaveAttribute('aria-pressed', 'true');
  await expect(button).toHaveAttribute('aria-disabled', 'true');

  send({ case: 'audio', value: tone() });
  await expect.poll(() => bar.evaluate((el) => Number(getComputedStyle(el).getPropertyValue('--lead') || 0))).toBeGreaterThan(0.05);
  await shot(page, 'voice-speaking');

  await bar.getByRole('button', { name: 'Mute', ...exact }).click();
  await expect(bar.getByRole('button', { name: 'Unmute', ...exact })).toHaveAttribute('aria-pressed', 'true');
  await expect(bar.getByRole('status')).toHaveText('Muted');
  await bar.getByRole('button', { name: 'Unmute', ...exact }).click();

  send({ case: 'proposal', value: { kind: 'share_messages', agentId: leadId, title: 'Planning lead', proposalId: 'share-1', text: '', messageNumber: '' } });
  const card = page.getByRole('region', { name: /Share messages with OpenAI/ });
  await expect(page.getByText('Waiting on 1 answer', exact)).toBeVisible();
  await expect(card.getByText('Up to eight recent messages from Planning lead, and its work status', exact)).toBeVisible();
  await shot(page, 'voice-approval');
  await card.getByRole('button', { name: 'Allow', ...exact }).click();
  await expect(card).toHaveCount(0);
  await expect.poll(() => received).toContain('receipt:share-1:true');

  await end.click();
  await expect(bar).toHaveCount(0);
  await expect(button).not.toHaveAttribute('aria-pressed', 'true');
});
