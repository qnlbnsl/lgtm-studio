import { expect, test, type Page, type Locator } from '@playwright/test';
import { exact, signIn, plan, text, readings, wait, release } from './support';
import { agentStart } from './agent-files';

type Selection = { modelId: string; effortId: string };
type Resolution = { id: string; projectId: string; assignmentId: string; selection: Selection;
  winningSource?: { scope?: { projectId?: string; repositoryId?: string; serviceId?: string } };
  scopeFallbacks?: { attentionItemId: string }[]; userModelGrantId?: string };
type State = { repository: string; folder: string; machine: string; openItems: number; resolutions: Resolution[];
  settings: { modelDefaults: { acknowledgedListVersion: string; initialSignInSnapshotId?: string } }[];
  agents: { requested: Resolution; observations?: unknown[]; modelDiscrepancy?: boolean }[];
  fallbacks: { replacement?: { launchConfirmed?: boolean; selection: Selection } }[] };

async function state(page: Page): Promise<State> {
  const response = await page.request.get('/.harness/models-state');
  expect(response.ok(), await response.text()).toBe(true);
  return response.json();
}
async function rpc(page: Page, service: string, method: string, data: unknown) {
  const response = await page.request.post(`/lgtm.v1.${service}/${method}`, {
    headers: { 'Lgtm-Request-Key': crypto.randomUUID(), 'Connect-Protocol-Version': '1' }, data,
  });
  expect(response.ok(), await response.text()).toBe(true);
  return response.json();
}
const matrix = (page: Page) => page.getByRole('table', { name: 'What runs for each kind of work', ...exact });
const cell = (page: Page, name: RegExp) => matrix(page).getByRole('button', { name });
const group = (page: Page, name = 'Leads') => name === 'Leads'
  ? cell(page, /^Repository agent:/)
  : cell(page, /^Builder · Server logic · Low:/);
function selectedPanel(page: Page, title: string) {
  const heading = title === 'Builders' ? /kinds of work/ : title === 'Leads' ? /All leads|kinds of work/ : title;
  // Navigation changes the available space even on a wide screen.
  return page.getByRole('complementary', { name: 'Selected work', ...exact }).or(page.getByRole('dialog', { name: heading }));
}
async function openModels(page: Page, path: string) {
  await page.goto('/#' + path);
  await expect(page.getByRole('heading', { name: 'Models', ...exact })).toBeVisible();
  await expect(matrix(page)).toBeVisible();
  await expect(page.getByText('Reading the models your agents offer…', exact)).toHaveCount(0);
}
async function edit(page: Page, control: string, title: string, model: string | null) {
  if (title === 'Builders') await page.getByRole('button', { name: 'Select all of Builders', ...exact }).click();
  else if (title === 'Leads') await page.getByRole('button', { name: 'Select all of Leads', ...exact }).click();
  else if (control.includes('this work') || title === 'Repository agent') await cell(page, new RegExp(`^${title}:`)).click();
  else await page.getByRole('button', { name: `Select row: ${title}`, ...exact }).click();
  const editor = selectedPanel(page, title);
  const order = editor.getByRole('list', { name: 'Order', ...exact });
  if (model) {
    await editor.getByRole('button', { name: /^Choice 1: .* Change model$/ }).click();
    await page.getByRole('menu', { name: 'Model for choice 1', ...exact }).getByRole('menuitemradio', { name: new RegExp(model) }).click();
  } else {
    while (await order.getByRole('listitem').count()) await order.getByRole('button', { name: 'Remove choice 1', ...exact }).click();
  }
}
async function save(page: Page) {
  const done = page.getByRole('dialog').getByRole('button', { name: 'Done', ...exact });
  if (await done.isVisible()) await done.click();
  await page.getByRole('button', { name: 'Save', ...exact }).click();
  await expect(page.getByRole('status').filter({ hasText: 'Model choices saved.' })).toBeVisible({ timeout: 45_000 });
}
async function inherited(page: Page, title: string) {
  if (title === 'Builders') await page.getByRole('button', { name: 'Select all of Builders', ...exact }).click();
  else if (title === 'Leads') await page.getByRole('button', { name: 'Select all of Leads', ...exact }).click();
  else await cell(page, new RegExp(`^${title}:`)).click();
  await selectedPanel(page, title).getByRole('button', { name: /^Inherit from / }).click();
  await save(page);
}
async function noOverflow(page: Page, region?: Locator) {
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
  if (region) expect(await region.evaluate((el) => el.scrollWidth <= el.clientWidth)).toBe(true);
}

// One real server and client serve both walks. Every project has its own durable policy.
for (const width of [1440, 390]) {
  test(`Models saves the first run, resolves scopes and launches one Git writer at ${width} pixels`, async ({ page }, info) => {
    await page.setViewportSize({ width, height: width === 390 ? 844 : 900 });
    const telemetry: string[] = [];
    page.on('request', (request) => { if (/telemetry/i.test(request.url())) telemetry.push(request.url()); });
    await signIn(page, '/setup');
    await expect(page.getByRole('heading', { name: 'Choose your agents', ...exact })).toBeVisible();
    const claude = page.getByRole('list', { name: 'Agents', ...exact }).getByRole('listitem').filter({ hasText: 'Claude Code' });
    await expect(claude.getByText('Ready', exact)).toBeVisible();
    await page.getByRole('button', { name: 'Continue', ...exact }).click();
    await expect(page.getByRole('heading', { name: 'Models for your work', ...exact })).toBeVisible();
    await expect(group(page)).toHaveAccessibleName(/Opus 5\.5/);
    await page.getByRole('button', { name: 'Studio’s guide', ...exact }).click();
    const guideTable = page.getByRole('table', { name: 'Studio’s guide for each kind of work', ...exact });
    await expect(guideTable.getByRole('button')).toHaveCount(0);
    await expect(guideTable.getByRole('cell', { name: /Provisional/ })).not.toHaveCount(0);
    await page.getByRole('button', { name: 'What runs', ...exact }).click();
    await noOverflow(page);
    const alreadySaved = !!(await state(page)).settings[0]!.modelDefaults?.initialSignInSnapshotId;
    await page.getByRole('button', { name: alreadySaved ? 'Continue with saved choices' : 'Keep defaults and continue', ...exact }).click();
    await expect(page.getByRole('heading', { name: 'Add repositories', ...exact })).toBeVisible();
    expect((await state(page)).settings[0]!.modelDefaults.initialSignInSnapshotId).toBeTruthy();
    const github = page.getByRole('tab', { name: 'GitHub', ...exact });
    await github.click();
    await page.reload();
    await expect(github).toHaveAttribute('aria-selected', 'true');
    await page.getByRole('button', { name: 'Back', ...exact }).click();
    await expect(group(page)).toHaveAccessibleName(/Opus 5\.5/);
    await page.getByRole('button', { name: 'Select all of Leads', ...exact }).click();
    const effort = selectedPanel(page, 'Leads').getByRole('group', { name: 'Effort, choice 1', ...exact });
    const high = effort.getByRole('button', { name: 'High', ...exact });
    await high.click();
    const close = page.getByRole('dialog').getByRole('button', { name: 'Done', ...exact });
    if (await close.isVisible()) await close.click();
    await page.getByRole('button', { name: 'Save and continue', ...exact }).click();
    await expect(github).toHaveAttribute('aria-selected', 'true');
    await page.reload();
    await expect(github).toHaveAttribute('aria-selected', 'true');
    await page.getByRole('button', { name: 'Back', ...exact }).click();
    await expect(group(page)).toHaveAccessibleName(/Opus 5\.5/);
    await page.getByRole('button', { name: 'Select all of Leads', ...exact }).click();
    await expect(high).toHaveAttribute('aria-pressed', 'true');
    if (await close.isVisible()) await close.click();
    const writes: string[] = [];
    page.on('request', (request) => { if (request.url().endsWith('/SetModelDefaults')) writes.push(request.url()); });
    await page.getByRole('button', { name: 'Continue with saved choices', ...exact }).click();
    await expect(github).toHaveAttribute('aria-selected', 'true');
    expect(writes).toEqual([]);
    await openModels(page, '/settings?section=models');
    await expect(group(page)).toHaveAccessibleName(/Opus 5\.5/);
    await page.reload();
    await expect(group(page)).toHaveAccessibleName(/Opus 5\.5/);
    await edit(page, 'Edit group: Leads', 'Leads', 'claude-sonnet-5-5');
    await save(page);
    const context = await state(page);
    const repoPath = `/r/${context.repository}/settings/models`;
    await openModels(page, repoPath);
    await edit(page, 'Override this work: Project lead', 'Project lead', 'claude-opus-5-5');
    await save(page);

    // Omitted legacy choices are essential: the server chooses from Models.
    const workerCall = (marker: string) => ({ call: { tool: 'start_worker', result: marker, arguments: { role: 'builder', task: 'Inspect the model scope.', work_area: 'backend', complexity: 'low', complexity_reason: 'A bounded inspection.', read_only_boundary: true, required_capabilities: ['read_only_scouting'], permission_level: 'read_only', in_lead_checkout: true } } });
    await plan(page.request, { turns: [[text('The lead is ready.')], ...[`project-${width}`, `fallback-${width}-one`, `fallback-${width}-two`].map((marker) => [wait(marker), workerCall(marker)])] });
    const created = await rpc(page, 'ProjectService', 'CreateProject', {
      clientId: context.machine, repositoryId: context.repository, goal: `Models scope walk ${width}.`, permissionLevel: 'PERMISSION_LEVEL_EDIT_WITHOUT_ASKING',
    });
    const project = created.projectId as string;
    const lead = created.leadAgentId as string;
    await agentStart(page.request, { project });
    await expect.poll(async () => (await state(page)).agents.find((a) => a.requested.assignmentId === lead)?.observations?.length ?? 0).toBeGreaterThan(0);
    let actual = (await state(page)).agents.find((a) => a.requested.assignmentId === lead)!;
    expect(actual.requested.selection.modelId).toBe('claude-opus-5-5');
    expect(actual.requested.winningSource?.scope?.repositoryId).toBe(context.repository);
    expect(actual.modelDiscrepancy).toBeFalsy();
    const projectPath = `/p/${project}/settings/models`;
    await openModels(page, projectPath);
    await expect(cell(page, /^Project lead:/)).toHaveAccessibleName(/Opus 5\.5.*inherited from repository/);
    await expect(group(page)).toHaveAccessibleName(/Sonnet 5\.5.*service defaults/);
    await edit(page, 'Override group: Leads', 'Leads', 'claude-opus-5-5');
    await save(page);
    await expect(group(page)).toHaveAccessibleName(/Opus 5\.5.*Set for this project/);
    await openModels(page, repoPath);
    await page.getByLabel('Preview in project', exact).selectOption(project);
    await expect(group(page)).toHaveAccessibleName(/Sonnet 5\.5/);

    // The tool must state the read-only capability and permission boundary explicitly.
    const worker = async (marker: string) => {
      await plan(page.request, { turns: [[text('The worker inspected the scope.')]] });
      await release(page.request, marker);
      await rpc(page, 'AgentService', 'SendMessage', { agentId: lead, text: marker });
      let record: { result?: { isError?: boolean; content: { type: string; text: string }[] } } | undefined;
      await expect.poll(async () => {
        const response = await page.request.get(`/.harness/record?name=${marker}`);
        record = response.ok() ? await response.json() : undefined;
        return !!record;
      }).toBe(true);
      expect(record!.result?.isError, JSON.stringify(record)).toBeFalsy();
      const result = JSON.parse(record!.result!.content.find((c) => c.type === 'text')!.text);
      const workerId = result.worker_id as string;
      expect(workerId).toBeTruthy();
      await expect.poll(async () => (await state(page)).agents.find((a) => a.requested.assignmentId === workerId)?.observations?.length ?? 0).toBeGreaterThan(0);
      const resolved = (await state(page)).agents.find((a) => a.requested.assignmentId === workerId)!;
      expect(resolved.modelDiscrepancy).toBeFalsy();
      await rpc(page, 'AgentService', 'StopAgent', { agentId: workerId });
      return resolved.requested;
    };
    await openModels(page, projectPath);
    await inherited(page, 'Leads');
    await expect(cell(page, /^Project lead:/)).toHaveAccessibleName(/Opus 5\.5/);
    await openModels(page, repoPath);
    await cell(page, /^Project lead:/).click();
    await selectedPanel(page, 'Project lead').getByRole('button', { name: 'Use group default: Project lead', ...exact }).click();
    await save(page);
    await openModels(page, projectPath);
    await expect(group(page)).toHaveAccessibleName(/Sonnet 5\.5/);

    // A narrow matrix only applies group edits to the visible complexity.
    const complexity = page.getByRole('group', { name: 'Complexity', ...exact });
    if (await complexity.isVisible()) await complexity.getByRole('button', { name: 'Low', ...exact }).click();
    await expect(group(page, 'Builders')).toBeVisible();
    // Builders also exercise durable fallback and coalescing through the actual tool transport.
    await edit(page, 'Override group: Builders', 'Builders', 'claude-opus-5-5');
    await save(page);
    const projectWorker = await worker(`project-${width}`);
    expect(projectWorker.selection.modelId).toBe('claude-opus-5-5');
    expect(projectWorker.winningSource?.scope?.projectId).toBe(project);
    await edit(page, 'Edit group: Builders', 'Builders', null);
    await save(page);
    const before = (await state(page)).openItems;
    await worker(`fallback-${width}-one`);
    await worker(`fallback-${width}-two`);
    await expect.poll(async () => (await state(page)).openItems).toBe(before + 1);
    await expect.poll(async () => (await state(page)).fallbacks.filter((f) => f.replacement?.launchConfirmed).length).toBeGreaterThanOrEqual(2);
    await page.reload();
    await expect(matrix(page)).toBeVisible();
    if (await complexity.isVisible()) await complexity.getByRole('button', { name: 'Low', ...exact }).click();
    await expect(group(page, 'Builders')).toHaveAccessibleName(/Set for this project|Falling back/);

    await expect((await page.request.post(`/.harness/models-stage?project=${project}`)).status()).toBe(204);
    await plan(page.request, { turns: [[text('The governed stand-in answered.')]] });
    const message = await rpc(page, 'GitService', 'GenerateCommitMessage', { checkout: { agentId: lead } });
    expect(message.message).toBe('The governed stand-in answered');
    expect(message.modelResolution.selection.modelId).toBe('claude-haiku-5-5');
    expect(message.observedSelection.selection.modelId).toBe('claude-haiku-5-5');
    expect(message.modelResolution.requiredCapabilities).toEqual(['MODEL_CAPABILITY_WRITES_MESSAGES']);

    await openModels(page, '/settings?section=models');
    await edit(page, 'Override this work: Repository agent', 'Repository agent', 'claude-opus-5-5');
    await save(page);
    expect((await page.request.post('/.harness/models-prior-release')).status()).toBe(204);
    await page.reload();
    expect((await state(page)).settings[0]!.modelDefaults.acknowledgedListVersion).toBe('browser-previous-release');
    await expect(page.getByText(/2026-12-08\.1/)).toBeVisible();
    await page.getByRole('button', { name: 'Compare with Studio’s suggestions', ...exact }).click();
    const compare = page.getByRole('dialog', { name: 'Compare Studio’s suggestions', ...exact });
    await expect(compare).toBeVisible();
    await expect(compare).toContainText('Sonnet 5.5');
    await expect(compare).toContainText('Opus 5.5');
    await expect(compare).toContainText('Preserved work overrides');
    await noOverflow(page, compare);
    await compare.getByRole('button', { name: 'Accept selected suggestions', ...exact }).click();
    await save(page);
    const overridden = cell(page, /^Repository agent:/);
    await expect(overridden).toHaveAccessibleName(/Opus 5\.5/);
    await expect(overridden).not.toHaveAccessibleName(/inherited from Leads/);
    // Restore the shared first-run seed for the next viewport.
    await page.getByRole('button', { name: 'Use all of Studio’s picks', ...exact }).click();
    await page.getByRole('dialog').getByRole('button', { name: 'Reset', ...exact }).click();
    await save(page);
    expect(telemetry).toEqual([]);
    await page.screenshot({ path: info.outputPath('models-settings.png'), fullPage: true });
    await rpc(page, 'AgentService', 'StopAgent', { agentId: lead });
    await readings(page.request, { five_hour: { utilization: 100, resetsAt: new Date(Date.now() + 60 * 60 * 1000) } });
    await page.getByRole('button', { name: 'Studio’s guide', ...exact }).click();
    const guide = page.getByRole('table', { name: 'Studio’s guide for each kind of work', ...exact });
    try {
      await expect(guide.getByRole('cell', { name: /Unavailable now/ })).not.toHaveCount(0);
      await expect(guide.getByRole('cell', { name: /Opus 5\.5/ })).not.toHaveCount(0);
    } finally { await readings(page.request, {}); }
  });
}

test('a repository lead can choose an exact model only with the owner’s recorded grant', async ({ page }) => {
  await signIn(page);
  const context = await state(page);
  const goal = 'A project authorized by the owner’s model grant.';
  const summary = 'The repository has a test suite and a sample screen.';
  await plan(page.request, { turns: [[
    { call: { tool: 'set_read_up', result: 'import-summary', arguments: { text: summary } } },
    text('The repository lead is ready.'),
  ],
    [{ call: { tool: 'start_project', result: 'ungranted-project', arguments: { goal, harness: 'claude', model_id: 'claude-sonnet-5-5', effort_id: 'medium', work_area: 'backend' } } }],
    [{ call: { tool: 'start_project', result: 'granted-project', arguments_file: 'granted-project-arguments' } }],
  ] });
  const repositoryProject = await rpc(page, 'ProjectService', 'CreateProject', {
    clientId: context.machine, repositoryId: context.repository, goal: 'Coordinate the repository.', importRepository: true,
    kind: 'PROJECT_KIND_REPOSITORY', permissionLevel: 'PERMISSION_LEVEL_EDIT_WITHOUT_ASKING',
  });
  const lead = repositoryProject.leadAgentId as string;
  await agentStart(page.request, { agent: lead });
  await expect.poll(async () => (await rpc(page, 'ChatService', 'GetReadUp', { repositoryId: context.repository })).text).toBe(summary);
  const checkout = { folderId: context.folder };
  const scan = () => rpc(page, 'FileService', 'RepositorySetup', { checkout });
  const original = await scan();
  expect(original.inventory.head).toMatch(/^[0-9a-f]{40}$/);
  const request = { clientId: context.machine, repositoryId: context.repository, goal: 'Import this repository.',
    permissionLevel: 'PERMISSION_LEVEL_EDIT_WITHOUT_ASKING' };
  await expect.poll(async () => (await scan()).agentState).toBe('idle');
  expect(await scan()).toMatchObject({ state: 'importing', summary });
  const blocked = await page.request.post('/lgtm.v1.ProjectService/CreateProject', {
    headers: { 'Lgtm-Request-Key': crypto.randomUUID(), 'Connect-Protocol-Version': '1' }, data: request,
  });
  expect(await blocked.text()).toContain('Finish the repository import');
  await page.goto('/#/r/' + context.repository + '/center');
  await expect(page.getByLabel('Repository summary', exact)).toHaveCount(0);
  await page.goto('/#/r/' + context.repository + '/settings/import');
  await expect(page.getByLabel('Repository summary', exact)).toHaveValue(summary);
  await page.getByRole('button', { name: 'Commit setup', ...exact }).click();
  await expect.poll(async () => (await scan()).state).toBe('committed');
  expect((await scan()).inventory.summary).toBe(summary);
  await page.getByRole('button', { name: 'Finish locally without pushing' }).click();
  await expect.poll(async () => (await scan()).state).toBe('ready');
  await page.goto('/#/r/' + context.repository + '/design/architecture');
  await expect(page.getByRole('searchbox', { name: 'Find a component' })).toBeVisible();
  await expect(page.locator('.arch iframe')).toHaveCount(0);
  const note = await rpc(page, 'AgentService', 'SendMessage', { agentId: lead, text: 'Use Sonnet at medium effort for the next backend project.' });
  let refused: { result?: { isError?: boolean } } | undefined;
  await expect.poll(async () => {
    const response = await page.request.get('/.harness/record?name=ungranted-project');
    refused = response.ok() ? await response.json() : undefined;
    return !!refused;
  }).toBe(true);
  expect(refused!.result?.isError, JSON.stringify(refused)).toBe(true);
  const before = (await state(page)).resolutions.length;
  const intent = await rpc(page, 'AgentService', 'CreateModelProjectIntent', { repositoryId: context.repository, goal, workArea: 'MODEL_WORK_AREA_BACKEND' });
  const granted = await rpc(page, 'AgentService', 'GrantModelOverride', {
    scope: { policyScope: { repositoryId: context.repository }, repositoryId: context.repository, projectStartId: intent.intentId, creationIntentId: intent.intentId },
    selection: { harness: 'claude', modelId: 'claude-sonnet-5-5', canonicalModel: 'claude-sonnet-5-5', effort: 'MODEL_EFFORT_MEDIUM', effortId: 'medium', launchTier: 'MODEL_LAUNCH_TIER_STANDARD' },
    authoritySurface: 'MODEL_GRANT_SURFACE_USER_MESSAGE', threadAgentId: lead, userMessageItem: note.item,
  });
  expect(granted.grant.userId).toBeTruthy();
  expect((await page.request.post('/.harness/arguments?name=granted-project-arguments', { data: {
    goal, harness: 'claude', model_id: 'claude-sonnet-5-5', effort_id: 'medium', work_area: 'backend', user_model_grant_id: granted.grant.id,
  } })).status()).toBe(204);
  await plan(page.request, { turns: [[text('The granted project is running.')]] });
  await rpc(page, 'AgentService', 'SendMessage', { agentId: lead, text: 'The structured grant is ready.' });
  await expect.poll(async () => (await state(page)).resolutions.length).toBe(before + 1);
  const resolution = (await state(page)).resolutions.find((r) => r.userModelGrantId === granted.grant.id)!;
  expect(resolution.selection.modelId).toBe('claude-sonnet-5-5');
  await agentStart(page.request, { project: resolution.projectId });
  await expect.poll(async () => (await state(page)).agents.find((a) => a.requested.id === resolution.id)?.observations?.length ?? 0).toBeGreaterThan(0);
  await page.goto(`/#/p/${resolution.projectId}/conversation`);
  await expect(page.getByText('The granted project is running.', exact)).toBeVisible();
  await rpc(page, 'AgentService', 'StopAgent', { agentId: resolution.assignmentId });
  await rpc(page, 'AgentService', 'StopAgent', { agentId: lead });
});

test('the owner can review an unlisted model and revoke team access', async ({ page }) => {
  await signIn(page);
  const open = page.getByRole('button', { name: 'Team models', ...exact });
  const modal = page.getByRole('dialog', { name: 'Team capabilities' });
  await page.getByRole('button', { name: 'Review 1 new model', ...exact }).click();
  await expect(modal).toBeVisible();
  await expect(modal.getByRole('combobox', { name: 'Model', ...exact })).toHaveValue('0');
  await expect(modal).toContainText('provider/preview-v9');
  await modal.getByLabel('Model provider').fill('example');
  await modal.getByRole('button', { name: 'Discuss in chat' }).click();
  const chat = page.getByRole('dialog', { name: 'Discuss capabilities' });
  await chat.locator('textarea').fill('Can this one just write tests?');
  await chat.locator('button.send').click({ timeout: 15000 });
  // The stand-in intentionally refuses global chats without verified isolation.
  // Even when the advisor cannot start, the checklist stays usable.
  await expect(chat).toContainText('Can this one just write tests?');
  await expect(chat).toContainText('provider/preview-v9');
  await expect(chat).toContainText('Isolation unavailable');
  await chat.getByRole('button', { name: 'Use suggestion' }).click();
  await expect(chat.getByRole('status').filter({ hasText: 'Ask for a final line' })).toBeVisible();
  await chat.getByRole('button', { name: 'Back to checklist' }).click();
  await expect(modal.getByLabel('Write tests')).not.toBeChecked();
  await modal.getByLabel('Write tests').check();
  await expect(modal.getByLabel('Write tests')).toBeChecked();
  await expect(modal.getByLabel('Write code')).not.toBeChecked();
  await modal.getByRole('button', { name: 'Save capabilities' }).click();
  await expect(modal).toBeHidden();
  await expect(page.getByRole('button', { name: 'Review 1 new model' })).toHaveCount(0);
  await openModels(page, '/settings?section=models');
  await page.reload();
  await open.click();
  await expect(modal.getByLabel('Write tests')).toBeChecked();
  await expect(modal.getByLabel('Write code')).not.toBeChecked();
  await modal.getByRole('button', { name: 'Remove team access' }).click();
  await expect(modal).toBeHidden();
  await page.reload();
  await open.click();
  await expect(modal.getByLabel('Write tests')).not.toBeChecked();
});
