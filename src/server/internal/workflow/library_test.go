package workflow_test

import (
	"bytes"
	"crypto/sha256"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

// overrideFile returns the shipped workflow under another name, with another first sprint phase.
func overrideFile(t *testing.T, name, firstSprintPhase string) []byte {
	t.Helper()
	w := proto.CloneOf(workflow.Shipped().Workflow)
	w.Name = name
	for _, p := range w.Phases {
		if p.Scope == webv1.PhaseScope_PHASE_SCOPE_SPRINT {
			p.First = p.Id == firstSprintPhase
		}
	}
	data, err := protojson.MarshalOptions{Multiline: true, UseProtoNames: true}.Marshal(w)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func writeFile(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

// The first valid file in the order repository, server, shipped is the effective workflow. A file
// that is not valid falls back to the next one, with its file and reason and one fixed log line.
func TestOrderOfOverrides(t *testing.T) {
	t.Parallel()
	folder := t.TempDir()
	var logged bytes.Buffer
	library := workflow.New(folder, slog.New(slog.NewTextHandler(&logged, nil)))
	const repo, other = "0193a6b2-7c41-7d2e-9f00-0123456789ab", "0193a6b2-7c41-7d2e-9f00-ba9876543210"

	if e := workflow.New("", nil).Effective(repo); e.Source != webv1.WorkflowSource_WORKFLOW_SOURCE_SHIPPED || len(e.Problems) != 0 {
		t.Fatalf("Without a folder the source is %v with %d problems.", e.Source, len(e.Problems))
	}
	if e := workflow.New(filepath.Join(folder, "missing"), nil).Effective(repo); e.Source != webv1.WorkflowSource_WORKFLOW_SOURCE_SHIPPED || len(e.Problems) != 0 {
		t.Fatalf("A missing folder gives the source %v with %d problems.", e.Source, len(e.Problems))
	}
	if e := library.Effective(repo); e.Source != webv1.WorkflowSource_WORKFLOW_SOURCE_SHIPPED || len(e.Problems) != 0 {
		t.Fatalf("An empty folder gives the source %v with %d problems.", e.Source, len(e.Problems))
	}

	serverBody := overrideFile(t, "Server loop", "build")
	writeFile(t, filepath.Join(folder, "build-loop.json"), serverBody)
	e := library.Effective(repo)
	if e.Source != webv1.WorkflowSource_WORKFLOW_SOURCE_SERVER || e.File != "build-loop.json" ||
		e.Workflow.GetName() != "Server loop" || !bytes.Equal(e.Body, serverBody) || e.SHA256 != sha256.Sum256(serverBody) {
		t.Fatalf("The server file was not the effective workflow: %v %q %q.", e.Source, e.File, e.Workflow.GetName())
	}

	repoFile, ok := workflow.RepositoryFile(repo)
	if !ok || repoFile != "repositories/"+repo+".json" {
		t.Fatalf("The repository's file is %q.", repoFile)
	}
	writeFile(t, filepath.Join(folder, repoFile), overrideFile(t, "Repository loop", "verify"))
	e = library.Effective(repo)
	if e.Source != webv1.WorkflowSource_WORKFLOW_SOURCE_REPOSITORY || e.File != repoFile || e.Workflow.GetName() != "Repository loop" {
		t.Fatalf("The repository file was not the effective workflow: %v %q.", e.Source, e.File)
	}
	// A new sprint of that repository gets the file's first phase.
	if workflow.FirstPhase(e.Workflow, webv1.PhaseScope_PHASE_SCOPE_SPRINT).GetId() != "verify" {
		t.Fatal("The repository file's first sprint phase was not used.")
	}
	if e := library.Effective(other); e.Source != webv1.WorkflowSource_WORKFLOW_SOURCE_SERVER {
		t.Fatalf("Another repository's projects use the source %v, want the server file.", e.Source)
	}

	// A changed file reaches the next call, so the sprints planned after it.
	writeFile(t, filepath.Join(folder, repoFile), overrideFile(t, "Repository loop 2", "verify"))
	if e2 := library.Effective(repo); e2.Workflow.GetName() != "Repository loop 2" || e2.SHA256 == e.SHA256 {
		t.Fatal("A changed repository file did not reach the next call.")
	}

	if logged.Len() != 0 {
		t.Fatalf("Valid files logged %q.", logged.String())
	}
	writeFile(t, filepath.Join(folder, repoFile), []byte(`{"version": 1, "name": "Broken", "phases": []}`))
	e = library.Effective(repo)
	if e.Source != webv1.WorkflowSource_WORKFLOW_SOURCE_SERVER || len(e.Problems) != 1 ||
		e.Problems[0].Source != webv1.WorkflowSource_WORKFLOW_SOURCE_REPOSITORY || e.Problems[0].File != repoFile ||
		!strings.Contains(e.Problems[0].Reason, "phases") {
		t.Fatalf("A repository file that is not valid gave %v with the problems %+v.", e.Source, e.Problems)
	}
	if lines := strings.Count(logged.String(), "\n"); lines != 1 || strings.Contains(logged.String(), folder) ||
		!strings.Contains(logged.String(), "A workflow file is not valid") {
		t.Fatalf("A file that is not valid logged %q, want one fixed line without the folder.", logged.String())
	}

	writeFile(t, filepath.Join(folder, "build-loop.json"), []byte("not json"))
	e = library.Effective(repo)
	if e.Source != webv1.WorkflowSource_WORKFLOW_SOURCE_SHIPPED || len(e.Problems) != 2 ||
		e.Problems[1].Source != webv1.WorkflowSource_WORKFLOW_SOURCE_SERVER || e.Problems[1].File != "build-loop.json" {
		t.Fatalf("Two files that are not valid gave %v with the problems %+v.", e.Source, e.Problems)
	}
	response := e.Response()
	if response.GetSource() != webv1.WorkflowSource_WORKFLOW_SOURCE_SHIPPED || response.GetFile() != "" ||
		!bytes.Equal(response.GetSha256(), e.SHA256[:]) || len(response.GetProblems()) != 2 ||
		response.GetProblems()[0].GetReason() == "" || !proto.Equal(response.GetWorkflow(), workflow.Shipped().Workflow) {
		t.Fatalf("The answer of GetWorkflow is wrong: %v", response)
	}

	// A file whose link leaves the folder, or that is not a regular file, is not valid.
	outside := filepath.Join(t.TempDir(), "outside.json")
	writeFile(t, outside, serverBody)
	if err := os.Remove(filepath.Join(folder, "build-loop.json")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(folder, "build-loop.json")); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(folder, repoFile)); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(folder, repoFile), 0o700); err != nil {
		t.Fatal(err)
	}
	e = library.Effective(repo)
	if e.Source != webv1.WorkflowSource_WORKFLOW_SOURCE_SHIPPED || len(e.Problems) != 2 {
		t.Fatalf("A folder and a link out of the folder gave %v with the problems %+v.", e.Source, e.Problems)
	}

	// An identifier that cannot name a file inside the folder is never used as a path.
	for _, id := range []string{"", "../build-loop", "a/b", ".hidden", strings.Repeat("r", 129)} {
		if _, ok := workflow.RepositoryFile(id); ok {
			t.Errorf("The repository identifier %q named a file.", id)
		}
	}
}
