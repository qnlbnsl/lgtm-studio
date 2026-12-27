package linktest

import (
	"net/http/cookiejar"
	"testing"
	"time"

	"connectrpc.com/connect"

	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/servertest"
)

func TestDiagnosticsAcrossApprovedLink(t *testing.T) {
	requirePostgres(t)
	f := newProjectFixture(t, servertest.Options{}, relayControls{})
	ctx := t.Context()
	owner := lgtmv1connect.NewDiagnosticsServiceClient(f.server.HTTPClient, f.server.URL)
	query := func(c web.DiagnosticComponent) *connect.Request[web.QueryDiagnosticsRequest] {
		return connect.NewRequest(&web.QueryDiagnosticsRequest{Component: c, LastSeconds: 60})
	}
	const server = web.DiagnosticComponent_DIAGNOSTIC_COMPONENT_SERVER
	const runner = web.DiagnosticComponent_DIAGNOSTIC_COMPONENT_RUNNER
	read := func(c web.DiagnosticComponent) *web.QueryDiagnosticsResponse {
		r, err := owner.QueryDiagnostics(ctx, query(c))
		if err != nil {
			t.Fatal(err)
		}
		if r.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("diagnostic history could be cached")
		}
		return r.Msg
	}
	toggle := func(enabled bool) {
		if _, err := owner.SetDiagnostics(ctx, connect.NewRequest(&web.SetDiagnosticsRequest{Enabled: enabled})); err != nil {
			t.Fatal(err)
		}
	}
	if read(server).Enabled {
		t.Fatal("capture enabled by default")
	}
	toggle(true)
	if len(read(server).Records) != 1 {
		t.Fatal("missing start record")
	}
	other := copyProjectHTTPClient(f.server.HTTPClient)
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	other.Jar = jar
	candidate := lgtmv1connect.NewDiagnosticsServiceClient(other, f.server.URL)
	if _, err := candidate.QueryDiagnostics(ctx, query(server)); connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Fatalf("anonymous query: %v", err)
	}
	sessions := lgtmv1connect.NewSessionServiceClient(other, f.server.URL)
	if _, err := sessions.SignIn(ctx, connect.NewRequest(&web.SignInRequest{Password: fixturePassword})); err != nil {
		t.Fatal(err)
	}
	if _, err := candidate.QueryDiagnostics(ctx, query(server)); connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("another session read the active installation: %v", err)
	}
	if _, err := candidate.SetDiagnostics(ctx, connect.NewRequest(&web.SetDiagnosticsRequest{})); connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("another session controlled capture: %v", err)
	}
	approve(t, f.page, f.id, "Diagnostics fixture")
	startRunner(t, f.opts)
	waitFor(t, 25*time.Second, "runner sample", func() bool {
		records := read(runner).Records
		return len(records) > 0 && records[0].RunnerId == f.id && records[0].Goroutines > 0 && records[0].Event == web.DiagnosticEvent_DIAGNOSTIC_EVENT_RUNNER_SAMPLE
	})
	if len(read(server).Records) < 2 {
		t.Fatal("missing server activity")
	}
	toggle(false)
	if r := read(runner); r.Enabled || len(r.Records) != 0 || len(read(server).Records) != 0 {
		t.Fatal("capture survived disabling")
	}
	toggle(true)
	if len(read(runner).Records) != 0 {
		t.Fatal("previous capture leaked")
	}
	if _, err := lgtmv1connect.NewSessionServiceClient(f.server.HTTPClient, f.server.URL).SignOut(ctx, connect.NewRequest(&web.SignOutRequest{})); err != nil {
		t.Fatal(err)
	}
	if r, err := candidate.QueryDiagnostics(ctx, query(server)); err != nil || r.Msg.Enabled || len(r.Msg.Records) != 0 {
		t.Fatalf("capture survived sign-out: %v", err)
	}
}

func TestDiagnosticsSettingsBrowser(t *testing.T) {
	requirePostgres(t)
	f := newProjectFixture(t, servertest.Options{}, relayControls{})
	openSettingsBrowser(t, f.server)
	approve(t, f.page, f.id, "Diagnostics browser fixture")
	startRunner(t, f.opts)
	runPairedBrowser(t, f.server.URL, "control diagnostics and read a runner sample", openSettingsBrowserScript+`
  await page.setViewportSize({ width: 1280, height: 800 });
  await signIn(page, '/settings');
  await page.getByRole('link', { name: 'Diagnostics', ...exact }).click();
  const pane = page.locator('.diagnostics');
  const toggle = pane.getByRole('checkbox');
  await check(toggle).toBeEnabled();
  await check(toggle).not.toBeChecked();
  await toggle.check();
  await check(pane.getByText('Capture started', exact)).toBeVisible();
  await pane.getByLabel('Time range').selectOption({ label: 'Last minute' });
  await pane.getByLabel('Component').selectOption({ label: 'Runner' });
  await expect(pane.getByText('Runner sample', exact).first()).toBeVisible({ timeout: 30000 });
  await check(pane.getByText('Capture started', exact)).toHaveCount(0);
  assert.ok(await pane.evaluate(el => el.scrollWidth <= el.clientWidth + 1));
  const runner = (await pane.locator('li code').first().textContent()).split(' ').at(-1);
  await pane.getByLabel('Runner ID').fill(runner);
  await check(pane.getByText('Runner sample', exact).first()).toBeVisible();
  await pane.getByLabel('Agent ID').fill(runner);
  await check(pane.getByText('No records in this time range.', exact)).toBeVisible();
  await pane.getByLabel('Agent ID').fill('');
  await check(pane.getByText('Runner sample', exact).first()).toBeVisible();
  await toggle.uncheck();
  await check(toggle).toBeEnabled();
  await check(pane.locator('li')).toHaveCount(0);
  await page.reload();
  await check(toggle).toBeEnabled();
  await check(toggle).not.toBeChecked();
 `+closeSettingsBrowserScript)
}

// Wait for the runner's subscription before causing the failure. Both reads
// use the same authenticated procedure and filters as Settings.
func watchDiagnosticFailure(t *testing.T, f *accountUsageFixture) func(string, string, string, uint64) {
	t.Helper()
	client := lgtmv1connect.NewDiagnosticsServiceClient(f.server.HTTPClient, f.server.URL)
	if _, err := client.SetDiagnostics(t.Context(), connect.NewRequest(&web.SetDiagnosticsRequest{Enabled: true})); err != nil {
		t.Fatal(err)
	}
	const runner = web.DiagnosticComponent_DIAGNOSTIC_COMPONENT_RUNNER
	read := func(component web.DiagnosticComponent, agent string) []*web.DiagnosticRecord {
		r, err := client.QueryDiagnostics(t.Context(), connect.NewRequest(&web.QueryDiagnosticsRequest{Component: component, LastSeconds: 300, RunnerId: f.id, AgentId: agent}))
		if err != nil {
			t.Fatal(err)
		}
		for _, row := range r.Msg.Records {
			if row.RunnerId != f.id || agent != "" && row.Log.GetAgentId() != agent {
				t.Fatal("diagnostic filter leaked a different identity")
			}
		}
		return r.Msg.Records
	}
	waitFor(t, 30*time.Second, "runner capture", func() bool { return len(read(runner, "")) > 0 })
	return func(agent, name, code string, item uint64) {
		t.Helper()
		start, _ := f.startAgentOf(t, agent)
		for _, component := range []web.DiagnosticComponent{web.DiagnosticComponent_DIAGNOSTIC_COMPONENT_SERVER, runner} {
			waitFor(t, 25*time.Second, component.String()+" "+name+" "+code, func() bool {
				for _, row := range read(component, agent) {
					log := row.Log
					if log.GetName() == name && log.Code == code && log.StartId == start && log.Item == item && log.CommandId != "" && (item != 0 || log.CommandId == start) {
						return true
					}
				}
				return false
			})
		}
	}
}
