// The Architecture page in the desktop installation (Personal), against the real Go server and its real runner. This is
// the acceptance of the row "Modes: the map is made and read on the computer that holds the code" of
// docs/architecture-floorplan-parity.md.
//
// The stack is the one of deploy/test/realserver with the desktop profile (architecture_test.go there): the server in
// the local profile with SQLite, the runner that it enrolled with the local join token, and a checkout that copies the
// fixture application of the runner's scanner. The person starts a scan on the page, the runner reads the checkout,
// and the server saves the graph. The person then asks one question. The dedicated agent is the stand-in of
// src/server/integration/link/, which calls architecture_answer as the spec scripts it. No model and no real harness take part.
import { expect, test, type Page } from '@playwright/test';
import { exact, machine, plan, signIn, text } from './support';

const startPanel = (page: Page) => page.getByRole('form', { name: 'Draw the Architecture of this repository', ...exact });
const card = (page: Page, id: string) => page.locator(`.archb-card[data-id="${id}"]`);

const question = 'Where does an order go after the checkout screen sends it?';
const title = 'An order from the checkout to the store';
const followUps = ['Which worker sends the receipt?', 'Where are payments saved?'];
// The answer names items of the scan: the website, its request helper, the handler of the server, and the store.
const items = [
  { item_id: 'a:web', note: 'The checkout screen collects the order.' },
  { item_id: 'f:web/src/lib/api.ts', note: 'The website sends the order to the server.' },
  { item_id: 'f:internal/api/orders.go', note: 'The server answers the request.' },
  { item_id: 'f:internal/store/store.go', note: 'The store saves the order.' },
];

test('the desktop installation scans the sample repository on its own client and answers one question', async ({ page, request }) => {
  const repository = (await (await request.get('/.harness/repository')).json() as { id: string }).id;
  const client = await machine(request);
  expect(repository).not.toBe('');
  // The tour of a first visit would hold the board. This browser has seen it.
  await page.addInitScript((id) => localStorage.setItem('lgtm-mock:architecture.toured', JSON.stringify([id])), repository);
  await signIn(page, `/r/${repository}/design/architecture`);
  const arch = page.locator('section.arch');

  // Nothing has started. The person chooses the checkout on the desktop's own client and starts a scan without the agent.
  await expect(startPanel(page)).toBeVisible();
  await expect(arch).toHaveAttribute('data-phase', 'start');
  await startPanel(page).getByRole('radio', { name: new RegExp(client.name) }).check();
  await expect(startPanel(page).getByLabel('Estimate', exact)).toContainText(/\d+ files/);
  await startPanel(page).getByRole('radio', { name: /^Draw from the scan alone/ }).check();
  await startPanel(page).getByRole('button', { name: 'Start the scan', ...exact }).click();

  // The runner reads the checkout, and the server saves the graph, which opens on its system view.
  await expect(arch).toHaveAttribute('data-phase', 'graph', { timeout: 120_000 });
  await expect(card(page, 'a:web')).toBeVisible();
  await expect(card(page, 'a:internal')).toBeVisible();

  // One question. The first question asks for the account once, beside the board.
  await plan(request, { turns: [[
    { call: { tool: 'architecture_answer', arguments: { text: 'The checkout screen sends the order to the server, which saves it.', title, items, follow_ups: followUps } } },
    text('The answer is on the map.'),
  ]] });
  await page.getByRole('textbox', { name: 'Question', ...exact }).fill(question);
  await page.getByRole('form', { name: 'Ask the Architecture agent', ...exact }).getByRole('button', { name: 'Ask', ...exact }).click();
  const chat = page.getByRole('complementary', { name: 'Architecture conversation', ...exact });
  await expect(chat).toBeVisible();
  // The account is the desktop's one Claude Code sign-in, chosen already. The panel keeps the question.
  await expect(chat.getByRole('combobox', { name: 'Account', ...exact }).locator('option:checked')).toHaveText('Personal');
  await expect(chat.getByRole('textbox', { name: 'Question', ...exact })).toHaveValue(question);
  await chat.getByRole('button', { name: 'Ask', ...exact }).click();
  await expect(chat).toContainText(question, { timeout: 60_000 });

  // The agent's call reached the server, which kept the answer, and the page shows it on its own board. The agent runs
  // in the sandbox of a global chat, so the page is the only witness of its call.
  const answer = page.getByRole('region', { name: 'Answer of the agent', ...exact });
  await expect(answer).toContainText(title, { timeout: 60_000 });
  await expect(answer.getByRole('list', { name: 'Questions to ask next', ...exact }).getByRole('button')).toHaveText(followUps);
  for (const item of items) await expect(card(page, item.item_id)).toBeVisible();
  await expect(chat).toContainText('The answer is on the map.');
});
