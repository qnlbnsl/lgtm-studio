package actions

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// TestParseReadsAnActionFile checks the rule "The client reads each file": its name, its trigger
// lines as the file writes them, its jobs with their needs and steps, and the keys that the machine
// does not run.
func TestParseReadsAnActionFile(t *testing.T) {
	t.Parallel()
	text := `name: Full run
on:
  pull_request:
    branches: [master]
  # A comment is not a trigger line.
  schedule:
    - cron: '0 2 * * *'
concurrency: full
jobs:
  set-up:
    name: Set up
    runs-on: ubuntu-latest
    steps:
      - name: Check out
        uses: actions/checkout@v4
      - run: |
          pnpm install
          pnpm build
      - id: image
        uses: docker://alpine:3
  database:
    runs-on: self-hosted
    needs: [set-up]
    services:
      db:
        image: postgres
    steps:
      - run: echo db
  call:
    uses: ./.github/workflows/other.yml
`
	w := Parse(".github/workflows/full-run.yml", []byte(text))
	file := w.File
	if file.GetPath() != ".github/workflows/full-run.yml" || file.GetName() != "Full run" {
		t.Fatalf("path and name = %q, %q", file.GetPath(), file.GetName())
	}
	wantTriggers := []string{"pull_request:", "  branches: [master]", "schedule:", "  - cron: '0 2 * * *'"}
	if !reflect.DeepEqual(file.GetTriggerLines(), wantTriggers) {
		t.Errorf("trigger lines = %q, want %q", file.GetTriggerLines(), wantTriggers)
	}
	if w.Event != "pull_request" {
		t.Errorf("event = %q, want the first trigger", w.Event)
	}
	if len(file.GetJobs()) != 3 {
		t.Fatalf("jobs = %d, want 3", len(file.GetJobs()))
	}
	setUp := file.GetJobs()[0]
	if setUp.GetId() != "set-up" || setUp.GetName() != "Set up" || len(setUp.GetSteps()) != 3 {
		t.Fatalf("first job = %v", setUp)
	}
	steps := setUp.GetSteps()
	if steps[0].GetName() != "Check out" || steps[0].GetUses() != "actions/checkout@v4" || steps[0].Run != nil || !steps[0].GetSupported() {
		t.Errorf("first step = %v", steps[0])
	}
	if steps[1].GetName() != "Run pnpm install" || steps[1].GetRun() != "pnpm install\npnpm build\n" || !steps[1].GetSupported() {
		t.Errorf("an unnamed command step = %v", steps[1])
	}
	if steps[2].GetSupported() {
		t.Errorf("a docker step is supported: %v", steps[2])
	}
	if !reflect.DeepEqual(w.Jobs[0].StepIDs, []string{"0", "1", "image"}) {
		t.Errorf("step identifiers = %q, want the runner's: the index, or the id", w.Jobs[0].StepIDs)
	}
	database := file.GetJobs()[1]
	if !reflect.DeepEqual(database.GetNeeds(), []string{"set-up"}) || database.GetSteps()[0].GetSupported() {
		t.Errorf("the job with services = %v; want its needs and an unsupported step", database)
	}
	if w.Jobs[1].Refused != "services" || w.Jobs[2].Refused != "uses" {
		t.Errorf("refusals = %q, %q", w.Jobs[1].Refused, w.Jobs[2].Refused)
	}
	wantUnsupported := []string{"concurrency", "jobs.set-up.steps[2].uses", "jobs.database.services", "jobs.call.uses"}
	if !reflect.DeepEqual(file.GetUnsupported(), wantUnsupported) {
		t.Errorf("unsupported = %q, want %q", file.GetUnsupported(), wantUnsupported)
	}
}

// TestParseTriggersOnOneLine checks the trigger of a file that writes it on the line of on.
func TestParseTriggersOnOneLine(t *testing.T) {
	t.Parallel()
	for text, want := range map[string][]string{
		"on: push\njobs: {}\n":                        {"push"},
		"on: [push, pull_request]\njobs: {}\n":        {"[push, pull_request]"},
		"on:\n  workflow_dispatch:\njobs:\n  a: {}\n": {"workflow_dispatch:"},
	} {
		w := Parse(".github/workflows/a.yml", []byte(text))
		if !reflect.DeepEqual(w.File.GetTriggerLines(), want) {
			t.Errorf("%q: trigger lines = %q, want %q", text, w.File.GetTriggerLines(), want)
		}
	}
	if w := Parse(".github/workflows/a.yml", []byte("on: [push\n")); len(w.File.GetUnsupported()) != 1 || w.File.GetUnsupported()[0] != detailUnreadable {
		t.Errorf("a broken file = %v, want one unsupported entry", w.File)
	}
}

// TestStaticMatrixFollowsGitHub checks the expansion of a matrix by GitHub's rules: the product,
// exclude, and include that adds to a combination or makes a new one.
func TestStaticMatrixFollowsGitHub(t *testing.T) {
	t.Parallel()
	text := `
os: [linux, mac]
n: [1, 2]
exclude:
  - os: mac
    n: 2
include:
  - os: linux
    extra: yes
  - os: windows
    n: 1
`
	var node yaml.Node
	if err := yaml.Unmarshal([]byte(text), &node); err != nil {
		t.Fatal(err)
	}
	combos := staticMatrix(node.Content[0])
	var labels []string
	for _, combo := range combos {
		labels = append(labels, canonical(normalize(combo)))
	}
	want := []string{
		`{"extra":"yes","n":1,"os":"linux"}`,
		`{"extra":"yes","n":2,"os":"linux"}`,
		`{"n":1,"os":"mac"}`,
		`{"n":1,"os":"windows"}`,
	}
	if !reflect.DeepEqual(labels, want) {
		t.Errorf("combinations = %q, want %q", labels, want)
	}
	var dynamic yaml.Node
	_ = yaml.Unmarshal([]byte("n: ${{ fromJSON(needs.a.outputs.list) }}\n"), &dynamic)
	if got := staticMatrix(dynamic.Content[0]); got != nil {
		t.Errorf("a matrix of an expression = %v, want nil for the runner to expand", got)
	}
}

// TestPrepareRunsEveryJobOnTheHost checks the copy that the runner runs: every job runs on the
// label self-hosted, and a job with services has one failing step in place of its own.
func TestPrepareRunsEveryJobOnTheHost(t *testing.T) {
	t.Parallel()
	text := "on: push\njobs:\n  a:\n    runs-on: ${{ matrix.os }}\n    steps:\n      - run: echo a\n" +
		"  b:\n    runs-on: ubuntu-latest\n    container: node:20\n    steps:\n      - run: echo b\n"
	w := Parse(".github/workflows/a.yml", []byte(text))
	prepared, err := w.Prepare()
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := yaml.Unmarshal(prepared, &doc); err != nil {
		t.Fatal(err)
	}
	jobs := doc["jobs"].(map[string]any)
	a, b := jobs["a"].(map[string]any), jobs["b"].(map[string]any)
	if a["runs-on"] != "self-hosted" || b["runs-on"] != "self-hosted" {
		t.Errorf("runs-on = %v, %v", a["runs-on"], b["runs-on"])
	}
	if _, ok := b["container"]; ok {
		t.Errorf("the refused job keeps its container")
	}
	steps := b["steps"].([]any)
	if len(steps) != 1 || steps[0].(map[string]any)["id"] != refusedStep {
		t.Errorf("the refused job's steps = %v", steps)
	}
}

// TestListReadsTheWorkflowsFolder checks that List reads the files of .github/workflows that end in
// .yml or .yaml, and leaves out other files and links.
func TestListReadsTheWorkflowsFolder(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	folder := filepath.Join(root, ".github", "workflows")
	if err := os.MkdirAll(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(name, text string) {
		if err := os.WriteFile(filepath.Join(folder, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("check.yml", "name: Check\non: push\njobs:\n  a:\n    steps:\n      - run: echo\n")
	write("build.yaml", "on: push\njobs:\n  b:\n    steps:\n      - run: echo\n")
	write("notes.txt", "not an action")
	outside := filepath.Join(t.TempDir(), "secret.yml")
	if err := os.WriteFile(outside, []byte("name: Outside\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(folder, "link.yml")); err != nil {
		t.Fatal(err)
	}
	reply, err := List(root)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, file := range reply.GetActions() {
		names = append(names, file.GetPath()+"="+file.GetName())
	}
	want := []string{".github/workflows/build.yaml=build", ".github/workflows/check.yml=Check"}
	if strings.Join(names, ",") != strings.Join(want, ",") {
		t.Errorf("actions = %q, want %q", names, want)
	}
	empty, err := List(t.TempDir())
	if err != nil || len(empty.GetActions()) != 0 {
		t.Errorf("a checkout without the folder = %v, %v", empty, err)
	}
}
