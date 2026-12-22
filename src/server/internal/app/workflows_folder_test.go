package app

import (
	"os"
	"path/filepath"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

// TestWorkflowsFolderReachesProjects checks that the assembled server reads the folder of workflow
// files that its settings name (finding M1 of the review of stage 1, part 3). A project of a
// repository with its own file uses that file, a project of another repository uses the server's
// file, and GetWorkflow names the source and the file of each.
func TestWorkflowsFolderReachesProjects(t *testing.T) {
	t.Parallel()
	cfg, obs := appConfig(t)
	cfg.WorkflowsFolder = t.TempDir()
	own, other := projectTestID(t), projectTestID(t)
	writeWorkflowFile(t, cfg.WorkflowsFolder, workflow.ServerFile, "Server loop")
	file, ok := workflow.RepositoryFile(own)
	if !ok {
		t.Fatal("A repository identifier of the server cannot name a workflow file.")
	}
	writeWorkflowFile(t, cfg.WorkflowsFolder, file, "Repository loop")

	server, err := StartWithLinkSeams(t.Context(), cfg, nil, LinkSeams{})
	if err != nil {
		t.Fatal("The assembled application did not start.")
	}
	t.Cleanup(func() { _ = server.Close() })
	client := appClient(t)
	signIn(t, client, cfg)

	for i, repository := range []string{own, other} {
		storetest.Exec(t, obs, "INSERT INTO repositories (id, name, main_branch, remote_omitted) VALUES ($1, 'repo', 'main', false)", repository)
		storetest.Exec(t, obs, `
INSERT INTO projects (id, repository_id, folder_id, machine_id, lead_agent_id, name, goal) VALUES ($1, $2, $3, $4, $5, 'Project', 'goal')`,
			[]string{"project-own", "project-other"}[i], repository, projectTestID(t), projectTestID(t), projectTestID(t))
	}
	work := lgtmv1connect.NewWorkServiceClient(client, cfg.PublicURL)
	for _, want := range []struct {
		project, name, file string
		source              webv1.WorkflowSource
	}{
		{"project-own", "Repository loop", file, webv1.WorkflowSource_WORKFLOW_SOURCE_REPOSITORY},
		{"project-other", "Server loop", workflow.ServerFile, webv1.WorkflowSource_WORKFLOW_SOURCE_SERVER},
	} {
		got, err := work.GetWorkflow(t.Context(), connect.NewRequest(&webv1.GetWorkflowRequest{ProjectId: want.project}))
		if err != nil {
			t.Fatalf("GetWorkflow of %s failed: %v", want.project, err)
		}
		if got.Msg.GetSource() != want.source || got.Msg.GetFile() != want.file || got.Msg.GetWorkflow().GetName() != want.name {
			t.Errorf("GetWorkflow of %s named %v, %q and the workflow %q; want %v, %q and %q.", want.project,
				got.Msg.GetSource(), got.Msg.GetFile(), got.Msg.GetWorkflow().GetName(), want.source, want.file, want.name)
		}
	}
}

// writeWorkflowFile writes a copy of the shipped workflow with another name into the folder.
func writeWorkflowFile(t *testing.T, folder, name, workflowName string) {
	t.Helper()
	changed := proto.CloneOf(workflow.Shipped().Workflow)
	changed.Name = workflowName
	body, err := protojson.Marshal(changed)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(folder, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, body, 0o644); err != nil {
		t.Fatal(err)
	}
}
