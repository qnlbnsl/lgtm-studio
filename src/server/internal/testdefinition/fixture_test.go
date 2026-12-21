package testdefinition

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// Only these synthetic projects run here. Production selection has no shell,
// filesystem or network access.
func fixture(t *testing.T, files map[string]string) (string, map[string][]byte) {
	t.Helper()
	dir := t.TempDir()
	source := make(map[string][]byte)
	for name, contents := range files {
		filename := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(filename), 0700); err != nil {
			t.Fatal(err)
		}
		source[name] = []byte(contents)
		if err := os.WriteFile(filename, source[name], 0600); err != nil {
			t.Fatal(err)
		}
	}
	return dir, source
}

func runFixture(t *testing.T, dir, program string, args ...string) string {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), program, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOENV=off", "GOWORK=off", "GOFLAGS=", "GOPROXY=off", "GOTOOLCHAIN=local", "NODE_OPTIONS=")
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("Running %s %v failed: %v\n%s", program, args, err, output)
	}
	return string(output)
}

func TestGoFixture(t *testing.T) {
	t.Parallel()
	dir, source := fixture(t, map[string]string{
		"go.mod":        "module example.test/project\n\ngo 1.22\n",
		"base/value.go": "package base\nconst Value = 42",
		"base/value_test.go": `package base
import "testing"
func TestValue(t *testing.T) { if Value != 42 { t.Fail() } }`,
		"base/extra.go": "package base\nconst Extra = 1",
		"base/extra_test.go": `package base
import "testing"
func TestExtra(t *testing.T) { if Extra != 1 { t.Fail() } }`,
		"middle/name.go": `package middle
import "example.test/project/base"
const Answer = base.Value`,
		"app/main.go": `package app
import "example.test/project/middle"
const Result = middle.Answer`,
		"app/main_test.go": `package app
import "testing"
func TestApp(t *testing.T) { if Result != 42 { t.Fail() } }`,
	})
	d := mustParse(t, `{"suites":[{"key":"unit","kind":"go","index":[
		{"paths":["base/value.go"],"items":["example.test/project/base TestValue"]},
		{"paths":["base/extra.go"],"items":["example.test/project/base TestExtra"]},
		{"paths":["app/main.go"],"items":["example.test/project/app TestApp"]}]}]}`)
	selector := d.Prepare(source)
	if !slices.Equal(selector.Tests(), []string{"app/main_test.go", "base/extra_test.go", "base/value_test.go"}) {
		t.Fatalf("Wrong test files: %v", selector.Tests())
	}
	got, err := selector.Select([]string{"base/value.go"})
	if err != nil || len(got.Uncovered) != 0 ||
		!slices.Equal(got.Suites["unit"], []string{"example.test/project/app TestApp", "example.test/project/base TestValue"}) ||
		!slices.Equal(got.Tests, []string{"app/main_test.go", "base/value_test.go"}) {
		t.Fatalf("Selected %+v, %v", got, err)
	}
	for _, item := range got.Suites["unit"] {
		pkg, name, _ := strings.Cut(item, " ")
		output := runFixture(t, dir, "go", "test", "-v", "-count=1", "-run", "^"+name+"$", pkg)
		if !strings.Contains(output, "--- PASS: "+name+" ") || strings.Contains(output, "TestExtra") {
			t.Fatalf("Unexpected scoped output: %s", output)
		}
	}
	if all := runFixture(t, dir, "go", "test", "-v", "-count=1", "./..."); !strings.Contains(all, "--- PASS: TestExtra ") {
		t.Fatalf("Missing full run test: %s", all)
	}
}

func TestTypeScriptFixture(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("Node.js is unavailable")
	}
	dir, source := fixture(t, map[string]string{
		"package.json": `{"type":"module"}`,
		"answer.ts":    `export const answer: number = 42`,
		"index.ts":     `export {answer} from "./answer.ts"`,
		"api.test.ts": `import { test } from "node:test";
import assert from "node:assert/strict";
import { writeFileSync } from "node:fs";
import { answer } from "./index.ts";
test("answer check", () => { assert.equal(answer,42); writeFileSync("checked", "yes") })`,
		"other.test.ts": `import { test } from "node:test";
import { writeFileSync } from "node:fs";
test("unrelated check", () => writeFileSync("unrelated", "yes"))`,
	})
	if feature := runFixture(t, dir, "node", "-p", "process.features.typescript"); !strings.Contains(feature, "strip") && !strings.Contains(feature, "transform") {
		t.Skip("Node.js does not support running TypeScript files directly")
	}
	const suite = `"key":"web","kind":"command","plugin":"typescript","command":{"list":"ls *.test.ts","run":"node --test {item}"}`
	d := mustParse(t, `{"suites":[{`+suite+`}]}`)
	draft, err := d.Draft(source)
	if err != nil || len(draft["web"]) != 2 {
		t.Fatalf("Draft = %v, %v", draft, err)
	}
	index, err := json.Marshal(draft["web"])
	if err != nil {
		t.Fatal(err)
	}
	approved := mustParse(t, `{"suites":[{`+suite+`,"index":`+string(index)+`}]}`)
	got, err := approved.Select([]string{"answer.ts"}, source)
	if err != nil || len(got.Uncovered) != 0 || !slices.Equal(got.Suites["web"], []string{"api.test.ts"}) {
		t.Fatalf("Selected %+v, %v", got, err)
	}
	runFixture(t, dir, "node", "--test", got.Suites["web"][0])
	if _, err := os.Stat(filepath.Join(dir, "checked")); err != nil {
		t.Fatal("Scoped test did not execute", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "unrelated")); !os.IsNotExist(err) {
		t.Fatal("Unrelated test ran with scoped tests")
	}
	runFixture(t, dir, "node", "--test", "api.test.ts", "other.test.ts")
	if _, err := os.Stat(filepath.Join(dir, "unrelated")); err != nil {
		t.Fatal("Missing full run test", err)
	}
}
