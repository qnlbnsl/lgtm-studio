package linktest

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// pairedBrowsers is where Playwright keeps its browsers. It is read when the package starts,
// because a check that gives its runner's shells a disposable home sets HOME for the process,
// and Playwright looks for its browsers under HOME.
var pairedBrowsers = func() string {
	if dir := os.Getenv("PLAYWRIGHT_BROWSERS_PATH"); dir != "" {
		return dir
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".cache", "ms-playwright")
}()

// builtSite is the website that the first browser check of the process builds. TestMain removes it.
var builtSite struct {
	once sync.Once
	dir  string
	err  error
}

// pairedSite returns the folder of the built website. LGTM_TEST_POOL_SITE names a build that the
// caller already made. Without it, the first browser check builds the website once for the process.
func pairedSite(t *testing.T, frontend string) string {
	t.Helper()
	if dist := os.Getenv("LGTM_TEST_POOL_SITE"); dist != "" {
		if !filepath.IsAbs(dist) {
			t.Fatal("LGTM_TEST_POOL_SITE must be an absolute path.")
		}
		return dist
	}
	builtSite.once.Do(func() {
		if builtSite.dir, builtSite.err = os.MkdirTemp("", "site"); builtSite.err != nil {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		cmd := exec.CommandContext(ctx, "node", filepath.Join("node_modules", "vite", "bin", "vite.js"),
			"build", "--outDir", builtSite.dir, "--emptyOutDir")
		cmd.Dir = frontend
		cmd.Env = append(os.Environ(), "VITE_LGTM_SERVER=/")
		if output, err := cmd.CombinedOutput(); err != nil {
			builtSite.err = fmt.Errorf("%w: %s", err, output)
		}
	})
	if builtSite.err != nil {
		t.Fatalf("The website for the paired browser checks did not build. Install its packages with pnpm install first. %v", builtSite.err)
	}
	return builtSite.dir
}

// runPairedBrowser serves the built website and the Go server on one origin through the
// Unix socket bridge. Only the browser and its loopback proxy enter the new network namespace.
func runPairedBrowser(t *testing.T, serverURL, action, script string, env ...string) string {
	t.Helper()
	frontend, err := filepath.Abs(filepath.Join("..", "..", "..", "client", "ui"))
	if err != nil {
		t.Fatal(err)
	}
	dist := pairedSite(t, frontend)
	if _, err := os.Stat(filepath.Join(dist, "index.html")); err != nil {
		t.Fatalf("Build the website before running a paired browser check: %v.", err)
	}
	target, err := url.Parse(serverURL)
	if err != nil {
		t.Fatal(err)
	}
	var protocols http.Protocols
	protocols.SetUnencryptedHTTP2(true)
	transport := &http.Transport{Protocols: &protocols}
	defer transport.CloseIdleConnections()
	proxy := &httputil.ReverseProxy{
		Rewrite: func(r *httputil.ProxyRequest) {
			r.SetURL(target)
			r.Out.Host = r.In.Host
		},
		Transport:     transport,
		FlushInterval: -1,
	}
	files := http.FileServer(http.Dir(dist))
	dir, err := os.MkdirTemp("", "w")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	socket := filepath.Join(dir, "web")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		switch {
		case strings.HasPrefix(path, "/lgtm.v1."), path == "/github/app/created",
			path == "/github/app/installed", path == "/github/app/authorized":
			proxy.ServeHTTP(w, r)
		case path == "/settings" && r.URL.Query().Get("section") == "connections":
			http.Redirect(w, r, "/#"+r.URL.RequestURI(), http.StatusFound)
		default:
			files.ServeHTTP(w, r)
		}
	})
	site := &http.Server{Handler: handler, ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = site.Serve(listener) }()
	defer site.Close()
	ctx, cancel := fixtureContext(t, 55*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "unshare", "-rn", "sh", "-c",
		`ip link set lo up && exec node --experimental-strip-types --disable-warning=ExperimentalWarning --input-type=module -e "$1"`,
		"paired-browser", script)
	cmd.Dir = filepath.Dir(filepath.Dir(frontend))
	cmd.Env = append(os.Environ(), "LGTM_REAL_SERVER_SOCKET="+socket, "LGTM_REAL_SERVER_PORT="+target.Port(),
		"LGTM_POOL_URL="+serverURL, "LGTM_REAL_SERVER_PASSWORD="+fixturePassword)
	if pairedBrowsers != "" {
		cmd.Env = append(cmd.Env, "PLAYWRIGHT_BROWSERS_PATH="+pairedBrowsers)
	}
	cmd.Env = append(cmd.Env, env...)
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("The browser action %q failed: %v. %s", action, err, output)
	}
	return strings.TrimSpace(string(output))
}

const codexDeviceBrowserScript = `
import { chromium, expect } from '@playwright/test';
import bridge from './src/client/ui/e2e/real-server/bridge.ts';
import { exact, signIn } from './src/client/ui/e2e/real-server/support.ts';

const closeBridge = await bridge();
let browser;
try {
  browser = await chromium.launch();
  const page = await browser.newPage({ baseURL: process.env.LGTM_POOL_URL });
  page.setDefaultTimeout(15_000);
  const check = expect.configure({ timeout: 15_000 });
  await signIn(page);
  // This server is fixed for the page, so setup opens at the agent step without the welcome.
  await check(page.getByRole('heading', { name: 'Choose your agents', ...exact })).toBeVisible();
  await page.getByRole('button', { name: 'Skip setup', ...exact }).click();
  await check(page).toHaveURL(/#\/home$/);
  await check(page.getByRole('heading', { name: 'Recent repositories', ...exact })).toBeVisible();
  await page.evaluate(() => { location.hash = '/harnesses'; });
  const work = page.getByRole('region', { name: 'Codex', ...exact }).getByRole('group', { name: 'Work', ...exact });
  await work.getByRole('button', { name: 'Sign in', ...exact }).click();
  const dialog = page.getByRole('dialog', { name: 'Sign in · Work', ...exact });
  const address = process.env.LGTM_DEVICE_ADDRESS;
  await check(dialog.getByRole('link', { name: address, ...exact })).toHaveAttribute('href', address);
  await check(dialog.getByText(process.env.LGTM_DEVICE_CODE, exact)).toBeVisible();
} catch (error) {
  const pages = browser?.contexts().flatMap((context) => context.pages()) ?? [];
  for (const open of pages) {
    console.error('page at failure:', open.url(), JSON.stringify(await open.locator('h1, h2, [role=region]').allTextContents().catch(() => [])).slice(0, 2000));
  }
  throw error;
} finally {
  await browser?.close();
  await closeBridge();
}
`

const repositoryLevelBrowserScript = `
import { chromium, expect } from '@playwright/test';
import bridge from './src/client/ui/e2e/real-server/bridge.ts';
import { exact, signIn } from './src/client/ui/e2e/real-server/support.ts';
import { checkShippedAgentFiles } from './src/client/ui/e2e/support/shipped-agent-files.ts';

const closeBridge = await bridge();
let browser;
try {
  browser = await chromium.launch();
  const page = await browser.newPage({ baseURL: process.env.LGTM_POOL_URL });
  page.setDefaultTimeout(15_000);
  const check = expect.configure({ timeout: 15_000 });
  await signIn(page);
  await page.goto('/#/agent-files');
  await check(page.getByRole('textbox', { name: 'Guardrail text', ...exact })).toHaveValue('H13 global rule.');
  await checkShippedAgentFiles(page);

  const codex = page.getByRole('textbox', { name: 'Codex configuration', ...exact });
  const codexMode = page.getByRole('combobox', { name: 'Mode of Codex configuration', ...exact });
  await page.goto('/#/r/' + process.env.LGTM_AGENT_FILES_REPOSITORY + '/settings/agent-files');
  await check(page.getByRole('textbox', { name: 'Guardrail text', ...exact })).toHaveValue('H13 repository rule.');
  await check(codex).toHaveValue(/file_opener = "none"/);
  await check(codexMode.locator('option:checked')).toHaveText('Replace global');

  await page.goto('/#/p/' + process.env.LGTM_AGENT_FILES_PROJECT + '/settings/agent-files');
  await check(page.getByRole('textbox', { name: 'Guardrail text', ...exact })).toHaveValue('H13 project rule.');
  await check(page.getByRole('combobox', { name: 'Mode of Guardrail text', ...exact }).locator('option:checked')).toHaveText('Add to repository');

  await page.goto('/#/p/' + process.env.LGTM_AGENT_FILES_CODEX_PROJECT + '/settings/agent-files');
  await check(codex).toHaveValue(/show_raw_agent_reasoning = false/);
  await check(codexMode.locator('option:checked')).toHaveText('Add to repository');
} finally {
  await browser?.close();
  await closeBridge();
}
`
