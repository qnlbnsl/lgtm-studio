package previews

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/importlimits"
)

func TestFindPreviews(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		script string
		port   uint32
	}{
		{"vite", 5173}, {"vite --port=4101", 4101}, {"next dev -p 4102", 4102}, {"astro dev", 4321},
		{"nuxt dev", 3000}, {"remix vite:dev", 5173}, {"ng serve", 4200}, {"PORT=4103 react-scripts start", 4103},
		{"expo start --web", 8081}, {"expo start", 0}, {"vite build", 0}, {"storybook dev", 0}, {"vitest", 0},
		{"next build", 0}, {"node build.js", 0}, {"echo vite", 0}, {"vite --port 65536", 0},
	} {
		t.Run(tc.script, func(t *testing.T) {
			dir := packageFixture(t, map[string]string{"package.json": `{"name":"store","scripts":{"dev":"` + tc.script + `"},"devDependencies":{"vite":"1"}}`})
			got := Find(t.Context(), dir)
			if tc.port == 0 {
				if len(got) > 0 {
					t.Fatal(got)
				}
				return
			}
			if len(got) != 1 || got[0].Name != "store" || got[0].Command != "npm run dev" || got[0].Port != tc.port || len(got[0].ScriptDigest) != 64 {
				t.Fatal(got)
			}
		})
	}
}

func TestFindWorkspacePreviews(t *testing.T) {
	t.Parallel()
	dir := packageFixture(t, map[string]string{
		"package.json":   `{"name":"tools","packageManager":"pnpm@10.1.0","scripts":{"dev":"turbo dev"}}`,
		"pnpm-lock.yaml": "", "pnpm-workspace.yaml": "packages:\n  - 'apps/*'\n  - '!apps/skip'\n",
		"apps/docs/package.json":      `{"name":"docs","scripts":{"dev":"astro dev","start":"next start"}}`,
		"apps/web/package.json":       `{"name":"@shop/web","scripts":{"dev":"vitest","start":"vite","serve":"next dev"},"dependencies":{"@sveltejs/kit":"2"}}`,
		"apps/web/vite.config.ts":     `export default { preview: {port: 4800}, server: { port: 4310 } }`,
		"apps/skip/package.json":      `{"scripts":{"dev":"next dev"}}`,
		"apps/storybook/package.json": `{"scripts":{"dev":"vite"}}`,
		"other/package.json":          `{"scripts":{"dev":"vite"}}`,
	})
	got := Find(t.Context(), dir)
	if len(got) != 2 || got[0].Command != "pnpm --filter @shop/web start" || got[0].Port != 4310 || got[1].Port != 4321 {
		t.Fatal(got)
	}
	run := &link.RunPreview{Command: got[0].Command, FoundScript: &got[0].ScriptDigest}
	manifests, locks, err := foundPackages(t.Context(), dir, run)
	if err != nil || strings.Join(manifests, ",") != "apps/web/package.json,package.json" || strings.Join(locks, ",") != "pnpm-lock.yaml" {
		t.Fatal(manifests, locks, err)
	}
	steps, err := packageSteps(dir, manifests, locks)
	if err != nil || !strings.Contains(strings.Join(steps, " "), "pnpm install --frozen-lockfile --ignore-scripts --ignore-pnpmfile --filter '{./apps/web}...'") {
		t.Fatal(steps, err)
	}
	if err := os.WriteFile(filepath.Join(dir, "apps/web/package.json"), []byte(`{"name":"@shop/web","scripts":{"start":"vite --host"}}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := foundPackages(t.Context(), dir, run); err == nil {
		t.Fatal("a changed script received the earlier approval")
	}
}

func TestFindIgnoresUnsafeInputs(t *testing.T) {
	t.Parallel()
	outside := packageFixture(t, map[string]string{"package.json": `{"name":"outside","scripts":{"dev":"vite"}}`, "vite.config.js": "server:{port:4999}"})
	dir := packageFixture(t, map[string]string{
		"package.json": `{"workspaces":{"packages":["apps/*"]}}`, "yarn.lock": "",
		"apps/large/package.json":  strings.Repeat(" ", 2<<20) + `{"scripts":{"dev":"vite"}}`,
		"apps/script/package.json": `{"name":"x;echo injected","scripts":{"dev":"vite"}}`,
		"apps/linked/keep":         "", "apps/web/package.json": `{"name":"web","scripts":{"serve":"vite"}}`,
	})
	for to, from := range map[string]string{"apps/other": ".", "apps/linked/package.json": "package.json", "apps/web/vite.config.js": "vite.config.js"} {
		if err := os.Symlink(filepath.Join(outside, from), filepath.Join(dir, to)); err != nil {
			t.Fatal(err)
		}
	}
	if found := Find(t.Context(), filepath.Join(dir, "apps/other")); len(found) > 0 {
		t.Fatal(found)
	}
	got := Find(t.Context(), dir)
	if len(got) != 1 || got[0].Command != "yarn workspace web run serve" || got[0].Port != 5173 {
		t.Fatal(got)
	}
}

func TestFoundPreviewInstallsLocalPackageOnce(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("automatic preparation requires an isolated Unix runner")
	}
	dir := packageFixture(t, map[string]string{
		"package.json":        `{"name":"shop","version":"1.0.0","scripts":{"dev":"node server.js","postinstall":"exit 1"},"dependencies":{"local":"file:vendor"}}`,
		"vendor/package.json": `{"name":"local","version":"1.0.0","main":"index.js"}`,
		"vendor/index.js":     `module.exports = 'prepared'`,
		"server.js":           `require('node:http').createServer().listen(4567)`,
		"package-lock.json":   `{"name":"shop","version":"1.0.0","lockfileVersion":3,"packages":{"":{"name":"shop","version":"1.0.0","dependencies":{"local":"file:vendor"}},"node_modules/local":{"resolved":"vendor","link":true},"vendor":{"name":"local","version":"1.0.0"}}}`,
	})
	found := Find(t.Context(), dir)
	if len(found) != 1 {
		t.Fatal(found)
	}
	run := &link.RunPreview{Command: found[0].Command, FoundScript: &found[0].ScriptDigest}
	manifests, locks, err := foundPackages(t.Context(), dir, run)
	if err != nil || len(manifests) != 1 || len(locks) > 0 {
		t.Fatal(manifests, locks, err)
	}
	cmd, err := previewCommand(`node -p "require('local')"`)
	if err != nil {
		t.Fatal(err)
	}
	cmd.Dir = dir
	home := t.TempDir()
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + home, "npm_config_offline=true"}
	install := &installation{done: filepath.Join(home, "packages-ready")}
	defer install.finish()
	if _, err := preparePreview(t.Context(), cmd, t.TempDir(), manifests, locks, install); err != nil {
		t.Fatal(err)
	}
	if out, err := cmd.CombinedOutput(); err != nil || !strings.HasSuffix(string(out), "prepared\n") {
		t.Fatalf("%v: %s", err, out)
	}
	if manifests, _, err := foundPackages(t.Context(), dir, run); err != nil || len(manifests) > 0 {
		t.Fatal(manifests, err)
	}
}

func TestFoundPreviewReusesHoistedPackages(t *testing.T) {
	t.Parallel()
	dir := packageFixture(t, map[string]string{
		"package.json":             `{"workspaces":["apps/*"]}`,
		"apps/site/package.json":   `{"name":"site","scripts":{"dev":"vite --port 4500"},"devDependencies":{"vite":"1"}}`,
		"apps/site/vite.config.ts": "export default {server:{port:4000}}",
		"package-lock.json":        "{}", "node_modules/vite/package.json": "{}",
	})
	found := Find(t.Context(), dir)
	if len(found) != 1 || found[0].Command != "npm --workspace site run dev" || found[0].Port != 4500 {
		t.Fatal(found)
	}
	run := &link.RunPreview{Command: found[0].Command, FoundScript: &found[0].ScriptDigest}
	if manifests, _, err := foundPackages(t.Context(), dir, run); err != nil || len(manifests) > 0 {
		t.Fatal(manifests, err)
	}
	if err := os.Rename(filepath.Join(dir, "node_modules/vite"), filepath.Join(dir, "node_modules/other")); err != nil {
		t.Fatal(err)
	}
	if manifests, _, err := foundPackages(t.Context(), dir, run); err != nil || len(manifests) != 0 {
		t.Fatal(manifests, err)
	}
}

const siteSetup = `{"version":1,"summary":"Imported","source":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
 "assets":{"version":1,"mockups":{"preview_site":{"command":"node serve.mjs","port":4311}}}}`

func TestFindLargePreviewSite(t *testing.T) {
	t.Parallel()
	data := strings.Repeat(" ", importlimits.SetupBytes-len(siteSetup)) + siteSetup
	dir := packageFixture(t, map[string]string{".lgtm/studio.json": data})
	got := Find(t.Context(), dir)
	if len(got) != 1 || got[0].Name != "Preview site" {
		t.Fatal(got)
	}
	run := &link.RunPreview{Command: got[0].Command, Port: got[0].Port, FoundScript: &got[0].ScriptDigest}
	if _, _, err := foundPackages(t.Context(), dir, run); err != nil {
		t.Fatal(err)
	}
}

func TestFindPreviewSiteFirst(t *testing.T) {
	t.Parallel()
	dir := packageFixture(t, map[string]string{
		".lgtm/studio.json": siteSetup,
		"package.json":      `{"name":"web","scripts":{"dev":"vite"},"dependencies":{"vite":"1"}}`,
		"package-lock.json": "{}",
	})
	got := Find(t.Context(), dir)
	if len(got) != 2 || got[0].Name != "Preview site" || got[0].Command != "node serve.mjs" || got[0].Port != 4311 || len(got[0].ScriptDigest) != 64 || got[1].Name != "web" {
		t.Fatal(got)
	}
	run := &link.RunPreview{Command: got[0].Command, Port: got[0].Port, FoundScript: &got[0].ScriptDigest}
	if manifests, locks, err := foundPackages(t.Context(), dir, run); err != nil || len(manifests)+len(locks) != 0 {
		t.Fatal(manifests, locks, err)
	}
	for old, next := range map[string]string{"node serve.mjs": "npm run dev", "4311": "4312"} {
		data := strings.Replace(siteSetup, old, next, 1)
		if err := os.WriteFile(filepath.Join(dir, ".lgtm/studio.json"), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		if changed := Find(t.Context(), dir); len(changed) != 2 || changed[0].ScriptDigest == got[0].ScriptDigest {
			t.Fatal(changed)
		}
		if _, _, err := foundPackages(t.Context(), dir, run); err != errOfferChanged {
			t.Fatalf("changed %s: %v", old, err)
		}
	}
}

func TestFindSkipsDamagedSite(t *testing.T) {
	t.Parallel()
	const pkg = `{"scripts":{"dev":"vite"}}`
	check := func(dir string) {
		t.Helper()
		if got := Find(t.Context(), dir); len(got) != 1 || got[0].Command != "npm run dev" {
			t.Fatal(got)
		}
	}
	for _, data := range []string{siteSetup[:len(siteSetup)-1], strings.Repeat(" ", importlimits.SetupBytes+1-len(siteSetup)) + siteSetup,
		strings.Replace(siteSetup, "node", `node\tother`, 1),
		strings.Replace(siteSetup, "4311", "65536", 1), strings.Replace(siteSetup, "node", `node\nsecond`, 1),
		strings.Replace(siteSetup, "node", strings.Repeat("a", 1024), 1)} {
		check(packageFixture(t, map[string]string{".lgtm/studio.json": data, "package.json": pkg}))
	}
	for _, name := range []string{".lgtm", ".lgtm/studio.json"} {
		dir := packageFixture(t, map[string]string{"other/studio.json": siteSetup, "package.json": pkg})
		target := filepath.Join(dir, "other")
		if name != ".lgtm" {
			if err := os.Mkdir(filepath.Join(dir, ".lgtm"), 0700); err != nil {
				t.Fatal(err)
			}
			target = filepath.Join(target, "studio.json")
		}
		if err := os.Symlink(target, filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
		check(dir)
	}
}

// Real npm runs offline. A local vite executable stands in for the development
// server so a missing root binary fails the workspace command immediately.
func TestFoundNpmWorkspace(t *testing.T) {
	t.Parallel()
	if runtime.GOOS != "linux" {
		t.Skip("Linux workspace with a Darwin-only dependency")
	}
	for _, kind := range []string{"installed", "optional", "fresh", "installed after discovery", "sibling only"} {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			app := `{"name":"web","version":"1.0.0","scripts":{"dev":"vite"}}`
			if kind == "optional" {
				app = `{"name":"web","version":"1.0.0","scripts":{"dev":"vite"},"optionalDependencies":{"mac-only":"file:../../mac-only-1.0.0.tgz"}}`
			}
			dir := packageFixture(t, map[string]string{
				"package.json":             `{"name":"root","private":true,"workspaces":["apps/*"],"devDependencies":{"vite":"file:./vendor/vite"}}`,
				"apps/web/package.json":    app,
				"apps/admin/package.json":  `{"name":"admin","version":"1.0.0"}`,
				"vendor/vite/package.json": `{"name":"vite","version":"1.0.0","bin":{"vite":"vite.js"}}`,
				"vendor/vite/vite.js":      "#!/usr/bin/env node\nconsole.log('web-ready')\n",
				"vendor/mac/package.json":  `{"name":"mac-only","version":"1.0.0","os":["darwin"]}`,
			})
			if err := os.Chmod(filepath.Join(dir, "vendor/vite/vite.js"), 0700); err != nil {
				t.Fatal(err)
			}
			home := t.TempDir()
			env := []string{"HOME=" + home, "PATH=" + os.Getenv("PATH"), "npm_config_offline=true", "npm_config_audit=false", "npm_config_fund=false", "npm_config_ignore_scripts=true"}
			npm := func(args ...string) {
				t.Helper()
				cmd := exec.CommandContext(t.Context(), "npm", args...)
				cmd.Dir, cmd.Env = dir, env
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("npm %v: %v %s", args, err, out)
				}
			}
			if kind == "optional" {
				npm("pack", "./vendor/mac")
			}
			npm("install", "--package-lock-only")
			marker := filepath.Join(dir, "node_modules", "existing")
			install := func() {
				npm("ci")
				if _, err := os.Stat(filepath.Join(dir, "node_modules/admin/package.json")); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(marker, []byte("keep"), 0600); err != nil {
					t.Fatal(err)
				}
				for _, folder := range []string{"", "apps/web"} {
					if _, err := os.Stat(filepath.Join(dir, folder, "node_modules/mac-only")); !os.IsNotExist(err) {
						t.Fatalf("unexpected optional package: %v", err)
					}
				}
			}
			installed := kind == "installed" || kind == "optional"
			if installed {
				install()
			}
			got := Find(t.Context(), dir)
			if len(got) != 1 || got[0].Command != "npm --workspace web run dev" {
				t.Fatal(got)
			}
			run := &link.RunPreview{Command: got[0].Command, Port: got[0].Port, FoundScript: &got[0].ScriptDigest}
			manifests, locks, err := foundPackages(t.Context(), dir, run)
			if err != nil || installed != (len(manifests) == 0) {
				t.Fatal(manifests, locks, err)
			}
			cmd, err := previewCommand(run.Command)
			if err != nil {
				t.Fatal(err)
			}
			cmd.Dir, cmd.Env = dir, env
			if kind == "sibling only" {
				sibling := filepath.Join(dir, "apps/admin/node_modules")
				if err := os.Mkdir(sibling, 0700); err != nil {
					t.Fatal(err)
				}
				marker = filepath.Join(sibling, "existing")
				if err := os.WriteFile(marker, nil, 0600); err != nil {
					t.Fatal(err)
				}
			}
			if len(manifests) > 0 {
				installing := &installation{done: filepath.Join(home, "packages-ready")}
				defer installing.finish()
				if _, err := preparePreview(t.Context(), cmd, t.TempDir(), manifests, locks, installing); err != nil {
					t.Fatal(err)
				}
			}
			if kind == "installed after discovery" {
				install()
			}
			if kind == "sibling only" {
				// The missing binary is the product's own error. No install may run.
				out, _ := cmd.CombinedOutput()
				if _, err := os.Stat(marker); err != nil || strings.Contains(string(out), "web-ready") {
					t.Fatal(err, string(out))
				}
				return
			}
			if out, err := cmd.CombinedOutput(); err != nil || !strings.Contains(string(out), "web-ready") {
				t.Fatalf("%v: %s", err, out)
			}
			if kind != "fresh" {
				for _, name := range []string{marker, filepath.Join(dir, "node_modules/admin/package.json")} {
					if _, err := os.Stat(name); err != nil {
						t.Fatal(err)
					}
				}
			}
		})
	}
}
