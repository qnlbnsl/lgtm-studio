//go:build !windows

package previews

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/internal/testgit"
)

// Use the real package managers, the runner's sandbox and the HTTP readiness
// probe. Only the vite binary is a stand-in, installed from a local package.
func TestSavedPreviewWorkspace(t *testing.T) {
	for _, manager := range []string{"npm", "pnpm"} {
		t.Run(manager, func(t *testing.T) {
			t.Parallel()
			// Limit sandbox mounts to the two tools this fixture needs.
			bin, err := exec.LookPath(manager)
			if err != nil {
				t.Skip(err)
			}
			node, err := exec.LookPath("node")
			if err != nil {
				t.Skip(err)
			}
			search := "PATH=" + filepath.Dir(bin) + ":" + filepath.Dir(node) + ":/usr/bin:/bin"
			port := freePort(t)
			const serve = "require('node:http').createServer((req,res)=>res.end('ok')).listen(process.env.PORT || 4369, '127.0.0.1')"
			files := map[string]string{
				".lgtm/studio.json":               strings.Replace(siteSetup, "4311", strconv.Itoa(int(port)), 1),
				"serve.mjs":                       "import {createRequire} from 'node:module'; const require=createRequire(import.meta.url);" + serve,
				"server.js":                       serve,
				"package.json":                    `{"name":"root","private":true,"workspaces":["apps/*"],"scripts":{"dev":"node server.js","web":"MANAGER"},"devDependencies":{"vite":"file:./vendor/vite"}}`,
				"apps/web/package.json":           `{"name":"web","version":"1.0.0","scripts":{"dev":"vite"}}`,
				"apps/admin/package.json":         `{"name":"admin","version":"1.0.0"}`,
				"apps/docs/package.json":          `{"name":"docs","version":"1.0.0","scripts":{"dev":"astro dev"},"devDependencies":{"astro":"file:../../vendor/astro"}}`,
				"vendor/astro/package.json":       `{"name":"astro","version":"1.0.0","bin":{"astro":"astro.js"}}`,
				"vendor/astro/astro.js":           "#!/usr/bin/env node\n" + serve + "\n",
				"vendor/vite/package.json":        `{"name":"vite","version":"1.0.0","bin":{"vite":"vite.js"}}`,
				"vendor/vite/vite.js":             "#!/usr/bin/env node\n" + serve + "\n",
				"fixtures/node_modules/test/data": "keep",
			}
			nested := "npm run dev --workspace=web"
			if manager == "pnpm" {
				nested = "pnpm --filter web dev"
			}
			files["package.json"] = strings.Replace(files["package.json"], "MANAGER", nested, 1)
			lock, flag := "package-lock.json", "--package-lock-only"
			if manager == "pnpm" {
				files["pnpm-workspace.yaml"] = "packages: ['apps/*']\noffline: true\n"
				lock, flag = "pnpm-lock.yaml", "--lockfile-only"
			}
			main := packageFixture(t, files)
			for _, name := range []string{"vendor/vite/vite.js", "vendor/astro/astro.js"} {
				if err := os.Chmod(filepath.Join(main, name), 0755); err != nil {
					t.Fatal(err)
				}
			}
			command := func(program string, args ...string) {
				t.Helper()
				cmd := exec.CommandContext(t.Context(), program, args...)
				cmd.Dir, cmd.Env = main, testgit.Env()
				if program != "git" {
					cmd.Env = []string{search, "HOME=" + t.TempDir()}
				}
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("%s %v: %v %s", program, args, err, out)
				}
			}
			command(manager, "install", flag, "--ignore-scripts", "--offline")
			command("git", "init", "-q")
			command("git", "add", "-f", ".")
			command("git", "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "commit", "-qm", "Fixture")
			fresh := func() string {
				dir := t.TempDir()
				command("git", "worktree", "add", "-q", "--detach", dir)
				return dir
			}
			dir := fresh()
			r := sandboxedPreviewRunner(t)
			r.opts.Env = []string{search, "HOME=" + os.Getenv("HOME"), "npm_config_offline=true", "PNPM_CONFIG_OFFLINE=true", "COREPACK_ENABLE_NETWORK=0"}
			r.opts.StopGrace = 200 * time.Millisecond
			got := Find(t.Context(), dir)
			if len(got) != 4 || got[0].Name != "Preview site" || got[1].Name != "web" || got[2].Name != "root" || got[3].Name != "docs" {
				t.Fatal(got)
			}
			const site, web, root, docs = 0, 1, 2, 3
			// Studio does not know this saved command as a product, so pnpm still installs by itself.
			got = append(got, &webv1.PreviewCandidate{Command: manager + " run web"})
			run := func(index int, failure bool) {
				t.Helper()
				req := &link.RunPreview{PreviewId: previewOne, FolderTarget: inWorktree(), CheckoutPath: dir, Command: got[index].Command, Port: freePort(t)}
				if index == site {
					req.FoundScript, req.Port = &got[0].ScriptDigest, got[0].Port
				}
				reports := newReports()
				r.Run(req, reports.emit)
				if failure {
					events := reports.wait(t, previewOne, link.PreviewRunState_PREVIEW_RUN_STATE_FAILED)
					if events[len(events)-1].FailureReason != webv1.PreviewFailureReason_PREVIEW_FAILURE_REASON_PACKAGES {
						t.Fatal(events)
					}
					return
				}
				reports.wait(t, previewOne, link.PreviewRunState_PREVIEW_RUN_STATE_RUNNING)
				r.Stop(&link.StopPreviewCommand{PreviewId: previewOne}, reports.emit)
				reports.wait(t, previewOne, link.PreviewRunState_PREVIEW_RUN_STATE_STOPPED)
			}
			absent := func() {
				t.Helper()
				for _, path := range []string{"node_modules", "apps/web/node_modules", "apps/admin/node_modules"} {
					if _, err := os.Lstat(filepath.Join(dir, path)); !os.IsNotExist(err) {
						t.Fatalf("%s left behind: %v", path, err)
					}
				}
			}
			run(site, false)
			absent()
			run(web, false)
			run(docs, false)
			if _, err := os.Stat(filepath.Join(dir, "node_modules/.bin/vite")); err != nil {
				t.Fatal(err)
			}
			if data, err := os.ReadFile(filepath.Join(dir, "fixtures/node_modules/test/data")); err != nil || string(data) != "keep" {
				t.Fatal(string(data), err)
			}
			dir = fresh()
			path := filepath.Join(dir, lock)
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte("{broken"), 0600); err != nil {
				t.Fatal(err)
			}
			run(web, true)
			absent()
			if err := os.WriteFile(path, data, 0600); err != nil {
				t.Fatal(err)
			}
			run(web, false)

			if manager == "pnpm" {
				dir = fresh()
				run(4, false)
			}

			dir = fresh()
			sibling := filepath.Join(dir, "apps/admin/node_modules")
			if err := os.Mkdir(sibling, 0700); err != nil {
				t.Fatal(err)
			}
			marker := filepath.Join(sibling, "existing")
			if err := os.WriteFile(marker, []byte("keep"), 0600); err != nil {
				t.Fatal(err)
			}
			run(root, false)
			if _, err := os.Lstat(filepath.Join(dir, "node_modules")); !os.IsNotExist(err) {
				t.Fatal("installed over a sibling")
			}
			if data, err := os.ReadFile(marker); err != nil || string(data) != "keep" {
				t.Fatal(string(data), err)
			}
			if err := os.Symlink("apps/admin/node_modules", filepath.Join(dir, "node_modules")); err != nil {
				t.Fatal(err)
			}
			run(root, false)
			if _, err := os.Readlink(filepath.Join(dir, "node_modules")); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// Pause the installer after it writes to two destinations so stop and
// timeout exercise the same process-group cleanup as a package manager.
func TestSavedPreviewInterruptedInstall(t *testing.T) {
	for _, mode := range []string{"stop", "timeout"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			dir := packageFixture(t, map[string]string{
				"package.json":          `{"name":"root","workspaces":["apps/*"],"scripts":{"dev":"vite"}}`,
				"package-lock.json":     "{}",
				"apps/web/package.json": `{"name":"web"}`,
				"npm":                   "#!/bin/sh\nset -e\ntouch node_modules/partial apps/web/node_modules/partial\nexec sleep 60\n",
			})
			if err := os.Chmod(filepath.Join(dir, "npm"), 0700); err != nil {
				t.Fatal(err)
			}
			r := sandboxedPreviewRunner(t)
			r.opts.Env = []string{"PATH=" + dir + ":/usr/bin:/bin"}
			r.opts.ReadyLimit = 10 * time.Millisecond
			r.opts.InstallLimit = 2 * time.Second
			r.opts.StopGrace = 100 * time.Millisecond
			got := newReports()
			req := &link.RunPreview{PreviewId: previewOne, FolderTarget: inWorktree(), CheckoutPath: dir, Command: "npm run dev", Port: freePort(t)}
			r.Run(req, got.emit)
			got.wait(t, previewOne, link.PreviewRunState_PREVIEW_RUN_STATE_STARTING)
			deadline := time.Now().Add(time.Second)
			for {
				if _, err := os.Stat(filepath.Join(dir, "apps/web/node_modules/partial")); err == nil {
					break
				}
				if time.Now().After(deadline) {
					got.mu.Lock()
					defer got.mu.Unlock()
					t.Fatal("installer never wrote partial packages", got.events)
				}
				time.Sleep(10 * time.Millisecond)
			}
			if mode == "stop" {
				// A replacement at the same path is not the installer's.
				modules := filepath.Join(dir, "apps/web/node_modules")
				if err := os.Rename(modules, modules+".old"); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(modules, 0700); err != nil {
					t.Fatal(err)
				}
				r.Stop(&link.StopPreviewCommand{PreviewId: previewOne}, got.emit)
				got.wait(t, previewOne, link.PreviewRunState_PREVIEW_RUN_STATE_STOPPED)
				if _, err := os.Stat(modules); err != nil {
					t.Fatal("removed replacement directory", err)
				}
			} else {
				events := got.wait(t, previewOne, link.PreviewRunState_PREVIEW_RUN_STATE_FAILED)
				if events[len(events)-1].FailureReason != webv1.PreviewFailureReason_PREVIEW_FAILURE_REASON_PACKAGES || time.Now().Before(deadline) {
					t.Fatal(events)
				}
			}
			paths := []string{"node_modules"}
			if mode == "timeout" {
				paths = append(paths, "apps/web/node_modules")
			}
			for _, path := range paths {
				if _, err := os.Lstat(filepath.Join(dir, path)); !os.IsNotExist(err) {
					t.Fatal(path, err)
				}
			}
		})
	}
}

func TestSavedPreviewWithoutLockfile(t *testing.T) {
	t.Parallel()
	dir := packageFixture(t, map[string]string{"package.json": `{"scripts":{"dev":"vite"},"dependencies":{"vite":"1"}}`})
	for _, command := range []string{"npm run dev", "make preview"} {
		if manifests, locks, err := foundPackages(t.Context(), dir, &link.RunPreview{Command: command}); err != nil || len(manifests)+len(locks) > 0 {
			t.Fatal(command, manifests, locks, err)
		}
	}
}

func TestInstalledModules(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		files []string
		want  bool
	}{
		{"nothing", nil, false},
		{"a tracked fixture", []string{"fixtures/node_modules/a/data"}, false},
		{"an installation beside a tracked file", []string{"node_modules/.gitkeep", "node_modules/.modules.yaml"}, true},
		{"packages of a member", []string{"apps/web/node_modules/a/untracked"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			files := map[string]string{"package.json": "{}"}
			for _, name := range tc.files {
				files[name] = "x"
			}
			dir := packageFixture(t, files)
			for _, args := range [][]string{{"init", "-q"}, {"add", "-f", "package.json"}} {
				cmd := exec.CommandContext(t.Context(), "git", args...)
				cmd.Dir, cmd.Env = dir, testgit.Env()
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("git %v: %v %s", args, err, out)
				}
			}
			for _, name := range tc.files {
				if base := filepath.Base(name); base == "data" || base == ".gitkeep" {
					cmd := exec.CommandContext(t.Context(), "git", "add", "-f", name)
					cmd.Dir, cmd.Env = dir, testgit.Env()
					if out, err := cmd.CombinedOutput(); err != nil {
						t.Fatalf("git add %s: %v %s", name, err, out)
					}
				}
			}
			if got := installedModules(t.Context(), dir); got != tc.want {
				t.Fatalf("installed = %t, want %t", got, tc.want)
			}
		})
	}
}
