package linktest

import (
	"testing"

	"github.com/jackc/pgx/v5"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/servertest"
	"google.golang.org/protobuf/proto"
)

func seedRecordedBrowserProject(t *testing.T, db *pgx.Conn, project, repository, machine, branch string) {
	t.Helper()
	execute(t, db, `
INSERT INTO repositories (id, name, main_branch, remote_omitted) VALUES ($1, 'Reports repository', 'main', true)`, repository)
	execute(t, db, `
INSERT INTO projects (id, repository_id, folder_id, machine_id, lead_agent_id, name, goal, branch, kind, merge_target)
VALUES ($1, $2, 'reports-folder', $3, 'reports-lead', 'Reports project', 'Ship the reports.', $4, 'work', 'main')`,
		project, repository, machine, branch)
	execute(t, db, `
INSERT INTO agents (id, project_id, machine_id, name, harness, role, permission_level, state, last_turn,
    holds_folder, last_item_number, thread_revision, state_thread_revision)
VALUES ('reports-lead', $1, $2, 'Reports lead', 'codex', 'lead', 1, 'stopped', 1, false, 1, 1, 1)`, project, machine)
}

// G4 runs the built website against the real server with a recorded handover.
func TestFinalGapsG4FinishedBrowser(t *testing.T) {
	t.Parallel()
	requirePostgres(t)
	server := startPairedServer(t, servertest.Options{Password: fixturePassword})
	db := openObserver(t, server)
	project := newPairedID()
	const (
		repository = "reports-repository"
		machine    = "reports-machine"
		path       = "/fixture/reports"
		branch     = "reports"
		earlier    = "4e5f6b9bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
		head       = "3d2b1acaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
		pullURL    = "https://github.com/example/reports/pull/27"
	)
	sprint, review, run := newPairedID(), newPairedID(), newPairedID()
	pull, err := proto.Marshal(&webv1.ProjectMerge_GitHub{Number: 27, Url: pullURL, State: "open", Title: "Deliver the reports"})
	if err != nil {
		t.Fatal(err)
	}
	seedRecordedBrowserProject(t, db, project, repository, machine, branch)
	execute(t, db, `
INSERT INTO project_stages (project_id, repository_id, phase_id, workflow_sha256, end_result_revision)
VALUES ($1, $2, 'handover', decode(repeat('0', 64), 'hex'), 1)`, project, repository)
	execute(t, db, `
INSERT INTO end_result_statements (project_id, number, text, exclusion, revision)
VALUES ($1, 1, 'Reports are ready.', false, 1), ($1, 2, 'Verify exports on a phone.', false, 1)`, project)
	execute(t, db, `
INSERT INTO sprints (id, project_id, repository_id, number, name, goal, priority, phase_id,
    lane, rank, depends_on, plan, workflow_sha256, statements)
SELECT $1, project_id, repository_id, 1, 'Reports', 'Ship the reports.', 2, 'done',
    4, 1, '{}', '', workflow_sha256, '{1}'
FROM project_stages WHERE project_id = $2`, sprint, project)
	execute(t, db, `
INSERT INTO review_series (id, project_id, sprint_id, kind, state) VALUES ($1, $2, $3, 2, 2)`, review, project, sprint)
	execute(t, db, `
INSERT INTO review_rounds (series_id, number, mode, closed_at) VALUES ($1, 1, 1, now())`, review)
	execute(t, db, `
INSERT INTO action_runs (id, project_id, repository_id, path, name, commit, branch, machine_id,
    checkout_path, role, starter, state, created_at, ended_at)
VALUES ($1, $2, $3, '.github/workflows/full.yml', 'Full run', $4, $5, $6, $7, 2, 'owner', 3, now() - interval '1 second', now()),
       ($8, $2, $3, '.github/workflows/full.yml', 'Full run', $9, $5, $6, $7, 2, 'owner', 3, now(), now())`,
		run, project, repository, head, branch, machine, path, newPairedID(), earlier)
	execute(t, db, `
INSERT INTO project_merges (project_id, state, target, requested_at, published_head, github_pull)
VALUES ($1, 'waiting', 'main', now(), $2, $3)`, project, head, pull)

	runPairedBrowser(t, server.URL, "G4 Finished handover", finishedBrowserScript,
		"LGTM_G4_PROJECT="+project, "LGTM_G4_HEAD="+head, "LGTM_G4_RUN="+run, "LGTM_G4_PR="+pullURL)
}

const finishedBrowserScript = `
import { randomUUID } from 'node:crypto';
import { chromium, expect } from '@playwright/test';
import bridge from './src/client/ui/e2e/real-server/bridge.ts';
import { signIn } from './src/client/ui/e2e/real-server/support.ts';

const closeBridge = await bridge();
let browser;
try {
  browser = await chromium.launch();
  const page = await browser.newPage({ baseURL: process.env.LGTM_POOL_URL });
  const project = process.env.LGTM_G4_PROJECT;
  const root = '/p/' + project;
  await signIn(page, root + '/status/result');
  await page.goto('/#' + root + '/status/result');

  await expect(page.getByRole('heading', { name: 'Finished', exact: true })).toBeVisible();
  await expect(page.getByRole('region', { name: 'Deliverables' }).getByRole('link', { name: '1 Reports' })).toBeVisible();
  const evidence = page.getByRole('region', { name: 'Evidence' });
  await expect(evidence).toContainText('Delivered head ' + process.env.LGTM_G4_HEAD.slice(0, 7));
  await expect(evidence).toContainText('Product review · Round 1 · Clean');
  await expect(evidence.getByRole('link', { name: 'Runs' })).toHaveAttribute('href', '#' + root + '/actions?run=' + process.env.LGTM_G4_RUN);
  await expect(page.getByRole('region', { name: 'Open items' })).toContainText('Verify exports on a phone.');
  const integration = page.getByRole('region', { name: 'Integration' });
  await expect(integration.getByRole('link', { name: 'Deliver the reports #27' })).toHaveAttribute('href', process.env.LGTM_G4_PR);
  await expect(integration).toContainText('Merge waiting');

  const reply = await page.request.post('/lgtm.v1.ProjectService/DeclineMerge', {
    headers: { 'Lgtm-Request-Key': randomUUID(), 'Connect-Protocol-Version': '1' }, data: { projectId: project },
  });
  expect(reply.ok(), await reply.text()).toBe(true);
  await expect(integration).toContainText('Merge declined');
} finally {
  await browser?.close();
  await closeBridge();
}
`
