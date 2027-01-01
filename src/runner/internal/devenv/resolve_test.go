package devenv

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/devenv/devtest"
)

func put(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0755); err != nil {
		t.Fatal(err)
	}
}

func TestCheckoutSelectionIsLocal(t *testing.T) {
	// Serial. This case changes the process environment.
	// Even when the temporary directory is in a checkout, installed
	// tools must be discovered from a separate, trusted location.
	tmp := t.TempDir()
	if err := os.Mkdir(filepath.Join(tmp, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", tmp)
	home := devtest.ToolDir(t)
	t.Setenv("HOME", home)
	nodes := filepath.Join(home, ".nvm", "versions", "node")
	old, current := filepath.Join(nodes, "v24.14.0", "bin"), filepath.Join(nodes, "v26.13.0", "bin")
	for dir, version := range map[string]string{old: "24.14.0", current: "26.13.0"} {
		put(t, filepath.Join(dir, "node"), "#!/bin/sh\n[ -z \"$NODE_OPTIONS\" ] && echo v"+version+"\n")
	}
	put(t, filepath.Join(old, "pnpm"), "#!/bin/sh\necho 'missing corepack/package.json' >&2; exit 1\n")
	bin := filepath.Join(home, ".local", "bin")
	put(t, filepath.Join(bin, "pnpm"), "#!/bin/sh\n[ \"$(node --version)\" = v26.13.0 ] && echo 12.16.1\n")
	put(t, filepath.Join(bin, "go"), "#!/bin/sh\n[ \"$GOTOOLCHAIN\" = local ] && echo 'go version go1.26.11 linux/amd64'\n")
	env := []string{"HOME=" + home, "PATH=" + old + ":" + bin, "NODE_OPTIONS=bad", "GOTOOLCHAIN=auto", "KEEP=1"}
	original := slices.Clone(env)
	a, b := t.TempDir(), t.TempDir()
	put(t, filepath.Join(a, ".node-version"), "24.14.0")
	put(t, filepath.Join(b, ".nvmrc"), "26")
	put(t, filepath.Join(b, "package.json"), `{"engines":{"node":">=26.13 <27"},"packageManager":"pnpm@12.16.1"}`)
	put(t, filepath.Join(b, "go.mod"), "module example\ngo 1.26.0\ntoolchain go1.26.11\n")
	for _, root := range []string{a, b, a, b} {
		got, err := Resolve(t.Context(), root, env)
		if err != nil {
			t.Fatal(err)
		}
		if root == a {
			if got.Versions["node"] != "24.14.0" || len(got.Versions) != 1 {
				t.Fatal(got)
			}
		} else if got.Versions["node"] != "26.13.0" || got.Versions["pnpm"] != "12.16.1" || got.Versions["go"] != "1.26.11" || !slices.Contains(got.Apply(env), "GOTOOLCHAIN=local") || slices.Contains(got.Apply(env), "GOTOOLCHAIN=auto") {
			t.Fatal(got)
		}
		if !slices.Equal(env, original) || !slices.Contains(got.Apply(env), "KEEP=1") {
			t.Fatal("changed original environment or dropped unrelated variables")
		}
	}
	if got := Available(t.Context(), env); got["node"] != "26.13.0" || got["go"] != "1.26.11" || got["pnpm"] != "12.16.1" {
		t.Fatal(got)
	}
}

func TestCheckoutCannotSupplyTools(t *testing.T) {
	// Serial. This case changes the process environment.
	// Use otherwise trusted paths so only the checkout boundary rejects
	// the local installation and the link to it from the user's bin.
	home := devtest.ToolDir(t)
	t.Setenv("HOME", home)
	root := filepath.Join(home, "checkout")
	put(t, filepath.Join(root, ".nvmrc"), "26")
	node := filepath.Join(root, "node_modules", "node", "bin", "node")
	put(t, node, "#!/bin/sh\necho ran > \"$0.ran\"; echo v26.13.0\n")
	link := filepath.Join(home, "bin", "node")
	if err := os.Mkdir(filepath.Dir(link), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(node, link); err != nil {
		t.Fatal(err)
	}
	_, err := Resolve(t.Context(), root, []string{"HOME=" + home, "PATH=" + filepath.Dir(node) + ":" + filepath.Dir(link) + ":."})
	if err == nil || !strings.Contains(err.Error(), "node") || strings.Contains(err.Error(), root) {
		t.Fatal(err)
	}
	for _, path := range []string{node, link} {
		if _, err := os.Stat(path + ".ran"); !os.IsNotExist(err) {
			t.Fatal("executed a checkout tool")
		}
	}
}

func TestSuiteMinimumSelectsNewerInstalledNode(t *testing.T) {
	t.Parallel()
	home := devtest.ToolDir(t)
	bin := filepath.Join(home, "bin")
	put(t, filepath.Join(bin, "node"), "#!/bin/sh\necho v24.14.0\n")
	put(t, filepath.Join(home, ".nvm", "versions", "node", "v26.13.0", "bin", "node"), "#!/bin/sh\necho v26.13.0\n")
	env := []string{"PATH=" + bin, "HOME=" + home}
	root := manifestFixture(t, map[string]string{"package.json": `{"engines":{"node":">=24"}}`})
	got, err := ResolveForTest(t.Context(), root, env, map[string]string{"node": "26.13"})
	if err != nil || got.Versions["node"] != "26.13.0" {
		t.Fatalf("selected %v: %v", got, err)
	}
}

func TestManagerPinChoosesCompatibleNodeInstallation(t *testing.T) {
	t.Parallel()
	home := devtest.ToolDir(t)
	versions := filepath.Join(home, ".nvm", "versions", "node")
	for node, npm := range map[string]string{"24.14.0": "11.0.0", "26.13.0": "12.0.0"} {
		dir := filepath.Join(versions, "v"+node, "bin")
		put(t, filepath.Join(dir, "node"), "#!/bin/sh\necho v"+node+"\n")
		put(t, filepath.Join(dir, "npm"), "#!/bin/sh\necho "+npm+"\n")
	}
	env := []string{"HOME=" + home, "PATH=" + filepath.Join(versions, "v24.14.0", "bin")}
	root := manifestFixture(t, map[string]string{"package.json": `{"engines":{"node":">=24"},"packageManager":"npm@12.0.0"}`})
	got, err := Resolve(t.Context(), root, env)
	if err != nil || got.Versions["node"] != "26.13.0" || got.Versions["npm"] != "12.0.0" {
		t.Fatalf("selected %v: %v", got, err)
	}
}

func TestInstalledNode(t *testing.T) {
	t.Parallel()
	home := devtest.ToolDir(t)
	old := filepath.Join(home, "bin")
	put(t, filepath.Join(old, "node"), "#!/bin/sh\necho v18.0.0\n")
	node := filepath.Join(home, ".nvm", "versions", "node", "v26.13.0", "bin", "node")
	put(t, node, "#!/bin/sh\necho v26.13.0\n")
	env := []string{"HOME=" + home, "PATH=" + old + string(os.PathListSeparator) + filepath.Dir(node)}
	got, ok, err := InstalledNode(t.Context(), env, t.TempDir(), "22.14.0", "", nil)
	if err != nil || !ok || got != node {
		t.Fatal(got, err)
	}
	if _, _, err := InstalledNode(t.Context(), env, t.TempDir(), "999.0.0", "", nil); err == nil {
		t.Fatal("accepted an incompatible Node.js")
	}
}
