package linktest

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/servertest"
	"google.golang.org/protobuf/proto"
)

// G5 reads the latest persisted mockup through the real watch after the owner refreshes.
func TestFinalGapsG5DesignRefreshBrowser(t *testing.T) {
	t.Parallel()
	requirePostgres(t)
	server := servertest.Start(t, servertest.Options{Password: fixturePassword})
	db := openObserver(t, server)
	project := newPairedID()
	seedRecordedBrowserProject(t, db, project, "reports-repository", "reports-machine", "reports")
	scope := "project:" + project
	if err := seedRecordedDesign(t.Context(), db, scope, 1, "Reports draft"); err != nil {
		t.Fatal(err)
	}

	// The browser signals after the first snapshot. The second record deliberately does
	// not emit a change event, so the old watch cannot deliver it before a fresh read.
	ready := filepath.Join(t.TempDir(), "first-snapshot")
	ctx, cancel := context.WithTimeout(t.Context(), 55*time.Second)
	result := make(chan error, 1)
	defer func() {
		cancel()
		if err := <-result; err != nil && !errors.Is(err, context.Canceled) {
			t.Error(err)
		}
	}()
	go func() {
		ticker := time.NewTicker(25 * time.Millisecond)
		defer ticker.Stop()
		for {
			if _, err := os.Stat(ready); err == nil {
				err := seedRecordedDesign(ctx, db, scope, 2, "Reports ready")
				if err == nil {
					err = os.WriteFile(ready+"-updated", nil, 0o600)
				}
				result <- err
				return
			}
			select {
			case <-ctx.Done():
				result <- ctx.Err()
				return
			case <-ticker.C:
			}
		}
	}()
	runPairedBrowser(t, server.URL, "G5 recorded design refresh", designRefreshBrowserScript,
		"LGTM_G5_PROJECT="+project, "LGTM_G5_SIGNAL="+ready)
}

func seedRecordedDesign(ctx context.Context, db *pgx.Conn, scope string, revision int, name string) error {
	record, err := proto.Marshal(&linkv1.RecordMocksRequest{Screens: []*linkv1.MockScreenRecord{
		{Id: "reports", Name: name, Kind: linkv1.ScreenKind_SCREEN_KIND_DESKTOP, Path: "screens/reports.html"},
	}})
	if err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `
INSERT INTO mockup_revisions (scope, revision, agent_id, machine_id, checkout_path, record)
VALUES ($1, $2, 'reports-lead', 'reports-machine', '/fixture/reports', $3)`, scope, revision, record); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `
INSERT INTO mockup_screens (scope, revision, screen_id, screen_revision, status, fingerprint, agent_id, updated_at)
VALUES ($1, $2, 'reports', $2, 1, decode(repeat('0', 64), 'hex'), 'reports-lead', now())`, scope, revision)
		return err
	})
}

const designRefreshBrowserScript = `
import { stat, writeFile } from 'node:fs/promises';
import { chromium, expect } from '@playwright/test';
import bridge from './src/frontend/e2e/real-server/bridge.ts';
import { signIn } from './src/frontend/e2e/real-server/support.ts';

const closeBridge = await bridge();
let browser;
try {
  browser = await chromium.launch();
  const page = await browser.newPage({ baseURL: process.env.LGTM_POOL_URL });
  const route = '/p/' + process.env.LGTM_G5_PROJECT + '/design/screen/reports';
  await signIn(page, route);
  await page.goto('/#' + route);
  await expect(page.getByText('Revision 1', { exact: true })).toBeVisible();

  const signal = process.env.LGTM_G5_SIGNAL;
  await writeFile(signal, '');
  await expect.poll(() => stat(signal + '-updated').then(() => true, () => false)).toBe(true);
  await expect(page.getByText('Revision 1', { exact: true })).toBeVisible();
  await page.getByRole('button', { name: 'Refresh the design' }).click();
  await expect(page.getByText('Revision 2', { exact: true })).toBeVisible();
} finally {
  await browser?.close();
  await closeBridge();
}
`
