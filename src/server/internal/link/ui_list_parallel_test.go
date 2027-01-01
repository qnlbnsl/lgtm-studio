package link_test

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machinecalls"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/mockups"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow/workflowtest"
)

// turnMachines fails the test when two lists of one import use the browser together.
type turnMachines struct {
	*uiPeer
	mu   sync.Mutex
	runs map[string]int
}

func (m *turnMachines) Call(ctx context.Context, machine string, r machinecalls.Request) (machinecalls.Result, error) {
	if id := r.Call.GetHttpExchange().GetPreviewId(); id != "" {
		count := func(n int) int {
			m.mu.Lock()
			defer m.mu.Unlock()
			m.runs[id] += n
			return m.runs[id]
		}
		if count(1) > 1 {
			m.t.Errorf("Two lists of the import with the preview %s ran together.", id)
		}
		defer count(-1)
		time.Sleep(20 * time.Millisecond)
	}
	return m.uiPeer.Call(ctx, machine, r)
}

// turnEditor holds the first drawing of each import until both are in the engine.
type turnEditor struct {
	*uiPeer
	first chan struct{}
	both  sync.WaitGroup
}

func (e *turnEditor) RoundTrip(r *http.Request) (*http.Response, error) {
	select {
	case e.first <- struct{}{}:
		e.both.Done()
		met := make(chan struct{})
		go func() { e.both.Wait(); close(met) }()
		select {
		case <-met:
		case <-time.After(20 * time.Second):
			e.t.Error("The turn of one import waited for the turn of the other.")
		}
	default:
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.uiPeer.RoundTrip(r)
}

// Two imports draw at the same time, and the lists of each import still run one after another.
func TestUIListsOfTwoImportsRunTogether(t *testing.T) {
	for _, backend := range []string{"SQLite", "PostgreSQL"} {
		t.Run(backend, func(t *testing.T) {
			db, peer, call, exec := uiFixture(t, backend == "PostgreSQL")
			const lead = "019abcde-0009-7000-8000-000000000001"
			peer.twin = &uiPeer{t: t, picture: peer.picture}
			for _, insert := range []string{
				"INSERT INTO repositories(id,name,main_branch,remote_omitted) VALUES('r2','Second','main',true)",
				"INSERT INTO project_stages VALUES ('p2','import',true)",
				`INSERT INTO projects(id,repository_id,folder_id,machine_id,lead_agent_id,name,goal,branch,kind,merge_target,import_request_id,import_extras,import_start_commit)
 SELECT 'p2','r2','f2',machine_id,'` + lead + `','Second',goal,branch,kind,merge_target,'request-2',import_extras,import_start_commit FROM projects WHERE id='p'`,
				"INSERT INTO repository_folders(id,repository_id,machine_id,resolved_path) SELECT 'f2','r2',machine_id,'/main2' FROM repository_folders WHERE id='f'",
				"INSERT INTO import_options(project_id,setup_policy) VALUES ('p2','prepare')",
				`INSERT INTO agents(id,project_id,machine_id,state,role,start_id,run_id,worktree_path,branch,permission_level,name)
 SELECT '` + lead + `','p2',machine_id,state,role,start_id,run_id,'/work2',branch,permission_level,'Second lead' FROM agents WHERE role='lead'`,
				"INSERT INTO previews SELECT 'preview2',state,'p2',machine_id,5001 FROM previews WHERE id='preview'",
				`INSERT INTO import_preview_launches(preview_id,agent_id,checkout,launch_id,superseded,failure_reason,source_commit)
 SELECT 'preview2','` + lead + `','/work2','launch-2',false,0,source_commit FROM import_preview_launches WHERE preview_id='preview'`,
				`INSERT INTO design_file_revisions(repository_id,revision,agent_id,machine_id,checkout_path,record)
 SELECT 'r2',revision,'` + lead + `',machine_id,'/work2',record FROM design_file_revisions`,
			} {
				exec(insert)
			}
			workflowtest.Caller(t, db, lead)
			submitButtons(t, call, uiLead, "preview")
			submitButtons(t, call, lead, "preview2")

			var mu sync.Mutex
			finished := map[string]int{}
			done := make(chan struct{})
			editor := &turnEditor{uiPeer: peer, first: make(chan struct{}, 2)}
			editor.both.Add(2)
			svc := mockups.New(mockups.Options{Store: db, Machines: &turnMachines{uiPeer: peer, runs: map[string]int{}}, EditorToolsURL: "http://editor", EditorTransport: editor,
				UINotice: func(_ context.Context, _ *store.Tx, _, agent, text string) error {
					mu.Lock()
					defer mu.Unlock()
					if !strings.Contains(text, `"passed_count":1`) {
						t.Errorf("A list of the agent %s ended with %s.", agent, text)
					}
					if finished[agent]++; finished[uiLead] == 2 && finished[lead] == 2 {
						close(done)
					}
					return nil
				}})
			ctx, stop := context.WithCancel(t.Context())
			var run sync.WaitGroup
			run.Go(func() { svc.RunUILists(ctx) })
			select {
			case <-done:
			case <-time.After(time.Minute):
				t.Error("The lists did not finish.")
			}
			stop()
			run.Wait()
			if peer.writes == 0 || peer.twin.writes == 0 {
				t.Fatalf("The imports saved %d and %d drawings.", peer.writes, peer.twin.writes)
			}
		})
	}
}
