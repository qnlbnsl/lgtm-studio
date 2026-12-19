package previews

import (
	"context"
	"testing"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

func TestManagedImportPreview(t *testing.T) {
	f := newFixture(t)
	f.service.options.ImportSetup = true
	f.apply(func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `ALTER TABLE projects ADD COLUMN import_request_id text DEFAULT 'request';
        ALTER TABLE projects ADD COLUMN machine_id text DEFAULT '`+desk+`';
        ALTER TABLE projects ADD COLUMN import_start_commit text DEFAULT 'head';
        ALTER TABLE projects ADD COLUMN archived boolean DEFAULT false;
        ALTER TABLE projects ADD COLUMN deleted boolean DEFAULT false;
        ALTER TABLE agents ADD COLUMN project_id text DEFAULT 'p1';
        ALTER TABLE agents ADD COLUMN role text DEFAULT 'lead';
        ALTER TABLE agents ADD COLUMN state text DEFAULT 'working';
        ALTER TABLE agents ADD COLUMN permission_level int DEFAULT 3;
        CREATE TABLE project_stages(project_id text PRIMARY KEY,phase_id text);
        INSERT INTO project_stages VALUES ('p1','define');
        CREATE TABLE import_options(project_id text PRIMARY KEY,setup_policy text,promoted boolean);
        INSERT INTO import_options VALUES ('p1','',false)`)
		return err
	})
	msg := &link.StartImportPreviewRequest{Name: "Catalog", Command: "npm run dev", Port: 3100}
	call := func(policy, machine, agent string) *link.CallToolResponse {
		t.Helper()
		var reply *link.CallToolResponse
		f.apply(func(ctx context.Context, tx *store.Tx) error {
			if _, err := tx.Exec(ctx, "UPDATE import_options SET setup_policy=$1", policy); err != nil {
				return err
			}
			var err error
			reply, err = f.service.StartImportPreview(ctx, tx, machine, &link.CallToolRequest{AgentId: agent, Tool: &link.CallToolRequest_StartImportPreview{StartImportPreview: msg}})
			return err
		})
		return reply
	}
	for _, policy := range []string{"", "skip", "manual"} {
		if call(policy, desk, lead).GetRefusal() == nil {
			t.Fatal("Started without permission", policy)
		}
	}
	if call("prepare", laptop, lead).GetRefusal() == nil || call("prepare", desk, "worker").GetRefusal() == nil || len(f.link.sent()) != 0 {
		t.Fatal("Started outside the lead checkout")
	}
	first := call("prepare", desk, lead).GetStartImportPreview()
	second := call("prepare", desk, lead).GetStartImportPreview()
	sent := f.link.sent()
	if first.GetState() != "starting" || second.GetPreviewId() != first.GetPreviewId() || len(sent) != 1 {
		t.Fatalf("Unexpected replies %v %v (%d commands)", first, second, len(sent))
	}
	preview := sent[0].command.GetRunPreview()
	if !preview.GetPreparePackages() || preview.CheckoutPath != "/work/trees/lead" || sent[0].machineID != desk || preview.Command != msg.Command || preview.GetFolderTarget().GetKind() != link.FolderTargetKind_FOLDER_TARGET_KIND_WORKTREE {
		t.Fatalf("Wrong execution scope: %v", preview)
	}
	msg.Command = "npm run other"
	if call("prepare", desk, lead).GetRefusal() == nil || len(f.link.sent()) != 1 {
		t.Fatal("Overwrote an existing preview")
	}
}
