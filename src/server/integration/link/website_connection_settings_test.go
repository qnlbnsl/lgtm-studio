package linktest

import (
	"crypto/ed25519"
	"encoding/base64"
	"strconv"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/integration/link/testdata/carriers"
	"github.com/qnlbnsl/lgtm-studio/src/server/servertest"
)

// TestWebsiteConnectionSettingsBrowser exercises the real settings watch and authenticated
// reconnects through Chromium. It starts a browser but no harness.
func TestWebsiteConnectionSettingsBrowser(t *testing.T) {
	t.Parallel()
	requirePostgres(t)
	server := startPairedServer(t, servertest.Options{Password: fixturePassword})
	read := openSettingsBrowser(t, server)
	runPairedBrowser(t, server.URL, "save website settings and restore the connection", websiteConnectionSettingsBrowser)
	view := read()
	if view.GetSettings().GetSitePort() == view.GetEffectiveSitePort() || view.GetSettings().GetSiteEnabled() ||
		!view.GetEffectiveSiteEnabled() || view.GetSettings().GetSiteCheckIntervalSeconds() != 5 ||
		view.GetSiteApplyState() != webv1.SiteApplyState_SITE_APPLY_STATE_PENDING {
		t.Fatalf("The real server stored unexpected website settings: %v.", view)
	}
}

func openSettingsBrowser(t *testing.T, server *servertest.Server) func() *webv1.ServiceSettingsView {
	t.Helper()
	server.Clients(t)
	settings := lgtmv1connect.NewSettingsServiceClient(server.HTTPClient, server.URL)
	read := func() *webv1.ServiceSettingsView {
		t.Helper()
		watch, err := settings.WatchServiceSettings(t.Context(), connect.NewRequest(&webv1.WatchServiceSettingsRequest{}))
		if err != nil {
			t.Fatal(err)
		}
		defer watch.Close()
		if !watch.Receive() {
			t.Fatalf("The settings watch gave no snapshot: %v.", watch.Err())
		}
		return watch.Msg().GetAll().GetViews()[0]
	}
	initial := read().GetSettings()
	initial.FirstRunDone = true
	if _, err := settings.SetServiceSettings(t.Context(), keyed(&webv1.SetServiceSettingsRequest{
		BaseRevision: initial.GetRevision(), Settings: initial,
	})); err != nil {
		t.Fatal(err)
	}
	return read
}

const openSettingsBrowserScript = `
import assert from 'node:assert/strict';
import { chromium, expect } from '@playwright/test';
import bridge from './src/client/ui/e2e/real-server/bridge.ts';
import { exact, signIn } from './src/client/ui/e2e/real-server/support.ts';

const closeBridge = await bridge();
let browser;
try {
  browser = await chromium.launch();
  const page = await browser.newPage({ baseURL: process.env.LGTM_POOL_URL });
  const check = expect.configure({ timeout: 9000 });
`

const closeSettingsBrowserScript = `
} finally {
  await browser?.close();
  await closeBridge();
}
`

const websiteConnectionSettingsBrowser = openSettingsBrowserScript + `
  const badge = status => page.getByRole('button', { name: 'Connection: ' + status, ...exact });
  const reconnect = async status => {
    await badge(status).click();
    await page.getByRole('menuitem', { name: 'Reconnect now', ...exact }).click();
  };
  const discovery = '**/lgtm.v1.SessionService/GetServer';
  await page.clock.install();
  await page.clock.pauseAt(new Date(Date.now() + 1000));
  await signIn(page, '/settings?section=remote');
  await check(badge('Live')).toBeVisible();
  const requested = page.getByLabel('Requested website port', exact);
  const original = new URL(process.env.LGTM_POOL_URL).port;
  await check(requested).toHaveValue(original);
  const chosen = original === '16321' ? '16322' : '16321';
  await requested.fill(chosen);
  await page.getByLabel('Check-in', exact).fill('5');
  await page.getByRole('switch', { name: 'Requested website availability', ...exact }).click();
  await page.getByRole('button', { name: 'Save', ...exact }).click();
  await check(page.getByText('Website changes take effect at the next server start.', exact)).toBeVisible();
  await check(page.getByText(original, exact)).toBeVisible();
  let automatic = 0;
  const observe = request => { if (request.url().endsWith('/lgtm.v1.SessionService/GetServer')) automatic++; };
  page.on('request', observe);
  await page.clock.runFor(4999);
  assert.equal(automatic, 0);
  await page.clock.runFor(1);
  await check.poll(() => automatic).toBe(1);
  page.off('request', observe);

  const failed = page.waitForEvent('requestfailed', request => request.url().endsWith('/lgtm.v1.SessionService/GetServer'));
  await page.route(discovery, route => route.abort('internetdisconnected'), { times: 1 });
  await reconnect('Live');
  await failed;
  await check(badge('Reconnecting')).toBeVisible();
  await reconnect('Reconnecting');
  await check(badge('Live')).toBeVisible();
  await check(requested).toHaveValue(chosen);
` + closeSettingsBrowserScript

func TestSettingsAccountClearBrowser(t *testing.T) {
	t.Parallel()
	requirePostgres(t)
	server := startPairedServer(t, servertest.Options{Password: fixturePassword})
	openSettingsBrowser(t, server)
	clients := server.Clients(t)
	wire, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(issueToken(t, clients, server.URL), "lgtm1_"))
	if err != nil {
		t.Fatal(err)
	}
	var token linkv1.JoinToken
	if err := proto.Unmarshal(wire, &token); err != nil {
		t.Fatal(err)
	}
	publicKey, _, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	joined, err := server.Link().Join(t.Context(), connect.NewRequest(&linkv1.JoinRequest{
		TokenId: token.GetTokenId(), TokenSecret: token.GetSecret(), MachinePublicKey: publicKey, HostName: "restriction-fixture",
	}))
	if err != nil {
		t.Fatal(err)
	}
	machineID := joined.Msg.GetMachineId()
	approve(t, clients, machineID, "Restriction fixture")
	db := openObserver(t, server)
	execute(t, db, "UPDATE machines SET ready_at = clock_timestamp() WHERE id = $1", machineID)
	row := machineID + "/claude"
	execute(t, db, `INSERT INTO usage_accounts (id, machine_id, harness, account_id, signed_in, observed_at, ordinary_usage_allowed)
VALUES ($1, $2, 'claude', repeat('a', 64), true, clock_timestamp(), false)`, row, machineID)
	runPairedBrowser(t, server.URL, "clear a watched account restriction", openSettingsBrowserScript+`
  await signIn(page, '/harnesses');
  const harness = page.getByRole('region', { name: 'Claude Code', ...exact });
  const account = harness.getByRole('group', { name: 'Accounts', ...exact })
    .getByRole('group', { name: 'Restriction fixture', ...exact });
  const localOnly = account.getByText('Signed in on this machine. Studio needs its own sign-in to run agents.', exact);
  await check(localOnly).toBeVisible();
  await check(account.getByText('Limit reached', exact)).toBeVisible();
  await account.getByRole('button', { name: 'Actions for Restriction fixture', ...exact }).click();
  await page.getByRole('menuitem', { name: 'Account works again', ...exact }).click();
  await check(page.getByText('LGTM Studio cleared the recorded usage restriction.', exact)).toBeVisible();
  await check(account.getByText('Limit reached', exact)).toHaveCount(0);
  await check(localOnly).toBeVisible();
  await check(account.getByText('Signed in', exact)).toHaveCount(0);
`+closeSettingsBrowserScript)
	if !scalar[bool](t, db, "SELECT ordinary_restriction_cleared FROM usage_accounts WHERE id = $1", row) {
		t.Fatal("The website did not clear the recorded restriction.")
	}
}

func TestSettingsEmailBrowser(t *testing.T) {
	t.Parallel()
	requirePostgres(t)
	const username, password = "fixture-mail-user", "fixture-mail-password"
	relay := carriers.NewSMTP(t, true, username, password)
	server := startPairedServer(t, servertest.Options{Password: fixturePassword, NotifySMTPRoots: relay.Roots})
	openSettingsBrowser(t, server)
	runPairedBrowser(t, server.URL, "save and clear mail credentials and send a test", openSettingsBrowserScript+`
  await signIn(page, '/notifications');
  const form = page.getByRole('form', { name: 'Email delivery', ...exact });
  const user = form.getByLabel('Mail user name', exact);
  const password = form.getByLabel('Password or app key', exact);
  const send = form.getByRole('button', { name: 'Send a test', ...exact });
  await form.getByLabel('SMTP host', exact).fill(process.env.LGTM_SMTP_HOST);
  await form.getByLabel('SMTP port', exact).fill(process.env.LGTM_SMTP_PORT);
  await user.fill(process.env.LGTM_SMTP_USER);
  await password.fill(process.env.LGTM_SMTP_PASSWORD);
  await form.getByLabel('Sender address', exact).fill('studio@example.invalid');
  await form.getByLabel('Recipient address', exact).fill('owner@example.invalid');
  await form.getByRole('button', { name: 'Save email', ...exact }).click();
  await check(send).toBeEnabled();
  await page.reload();
  await check(form.getByText('Credentials stored', exact)).toBeVisible();
  await check(user).toHaveValue('');
  await check(password).toHaveValue('');
  const enabled = form.getByRole('switch', { name: 'Email enabled', ...exact });
  await enabled.click();
  await check(enabled).toHaveAttribute('aria-checked', 'false');
  await enabled.click();
  await check(enabled).toHaveAttribute('aria-checked', 'true');
  await send.click();
  await check(page.getByText('Your mail server accepted the test email.', exact)).toBeVisible();
  await form.getByRole('button', { name: 'Clear password', ...exact }).click();
  await check(send).toBeDisabled();
  await check(enabled).toHaveAttribute('aria-checked', 'false');
`+closeSettingsBrowserScript, "LGTM_SMTP_HOST="+relay.Host, "LGTM_SMTP_PORT="+strconv.Itoa(int(relay.Port)),
		"LGTM_SMTP_USER="+username, "LGTM_SMTP_PASSWORD="+password)
	if mail := relay.Mail(); len(mail) != 1 || mail[0].Recipient != "TO:<owner@example.invalid>" {
		t.Fatal("The configured relay did not receive exactly one email for the test recipient.")
	}
}
