package teams_test

import (
	"context"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// askingFiles stands in for the Labels part: it stores the owner's request and then refuses the
// call, because the agent has to wait for the owner's answer.
type askingFiles struct{}

func (askingFiles) RequestPersonalFile(ctx context.Context, tx *store.Tx, _, agentID string, req *linkv1.RequestPersonalFileRequest) (*linkv1.RequestPersonalFileResult, error) {
	if _, err := tx.Exec(ctx, "INSERT INTO asked (agent_id, path) VALUES ($1, $2)", agentID, req.GetPath()); err != nil {
		return nil, err
	}
	return nil, &agents.WorkerRefusal{Kind: linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_OTHER, Sentence: "The owner was asked."}
}

// The refusal that tells an agent to wait for the owner keeps the request that the same call
// stored. A tool call that refuses undoes its writes otherwise, and the owner would see nothing.
func TestPersonalFileRefusalKeepsTheRequest(t *testing.T) {
	t.Parallel()
	f := newToolsFixture(t, "teams_personal_file", &fakeWorkers{})
	if err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, `
CREATE TABLE asked (agent_id text NOT NULL, path text NOT NULL);
CREATE TABLE agents (id text PRIMARY KEY, machine_id text NOT NULL, role text NOT NULL, state text NOT NULL);`); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, "INSERT INTO agents VALUES ($1, $2, 'builder', 'working')", testWorker, testMachine)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	f.part.SetPersonalFiles(askingFiles{})
	reply, err := f.call(t, &linkv1.CallToolRequest{
		AgentId: testWorker, StartId: testStart, RunId: testRun, CallId: "personal-file",
		Tool: &linkv1.CallToolRequest_RequestPersonalFile{RequestPersonalFile: &linkv1.RequestPersonalFileRequest{Path: "notes/private.md"}},
	})
	if err != nil || reply.GetRefusal().GetSentence() != "The owner was asked." {
		t.Fatalf("The call returned %v and %v, want the refusal that names the owner.", reply, err)
	}
	var asked int
	if err := f.db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		return tx.QueryRow(ctx, "SELECT count(*) FROM asked WHERE agent_id = $1 AND path = 'notes/private.md'", testWorker).Scan(&asked)
	}); err != nil {
		t.Fatal(err)
	}
	if asked != 1 {
		t.Fatalf("The refused call left %d requests for the owner, want one.", asked)
	}
}
