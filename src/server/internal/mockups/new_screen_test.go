package mockups

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/importscope"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machinecalls"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest/migrated"
	"google.golang.org/protobuf/proto"
)

var errClaimed = store.NewDomainError("The task is claimed.")

// checkoutMachines holds the tracked files of each checkout. A checkout without an entry is not connected,
// and a nil entry lacks the commit.
type checkoutMachines map[string][]string

func (m checkoutMachines) Call(_ context.Context, machineID string, req machinecalls.Request) (machinecalls.Result, error) {
	asked := req.Call.GetResolveObjects()
	files, connected := m[machineID+":"+req.Call.CheckoutPath]
	if !connected {
		return machinecalls.Result{}, machinecalls.NotConnected()
	}
	if files == nil || asked.GetCommit() != "start" {
		return machinecalls.Result{Reply: &linkv1.CallReply{Result: &linkv1.CallReply_Error{Error: &linkv1.CallError{
			Kind: linkv1.CallErrorKind_CALL_ERROR_KIND_NOT_FOUND, Detail: "The commit does not exist."}}}}, nil
	}
	found := &linkv1.ResolvedObjects{}
	for _, file := range asked.Paths {
		object := ""
		if slices.Contains(files, file) {
			object = "object"
		}
		found.Objects = append(found.Objects, object)
	}
	return machinecalls.Result{Reply: &linkv1.CallReply{Result: &linkv1.CallReply_ResolveObjects{ResolveObjects: found}}}, nil
}

func TestClaimOfANewScreen(t *testing.T) {
	t.Parallel()
	checkClaimOfANewScreen(t, migrated.NewStore(t, "new_screen", projects.Migrations(), agents.Migrations(), board.Migrations(), Migrations()))
}

func TestSQLiteClaimOfANewScreen(t *testing.T) {
	t.Parallel()
	db, err := store.OpenSQLite(t.Context(), filepath.Join(t.TempDir(), "new-screen.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	if err := db.Migrate(t.Context(), projects.Migrations(), agents.Migrations(), board.Migrations(), Migrations()); err != nil {
		t.Fatal(err)
	}
	checkClaimOfANewScreen(t, db)
}

// An import without a map has no list of its screens. A claim then asks a machine whether the file existed
// when the import started. A new screen has no original, and an unanswered question refuses the claim.
func checkClaimOfANewScreen(t *testing.T, db *store.Store) {
	const fresh, page, component = "apps/web/BrandNew.tsx", "apps/web/app/orders/page.js", "apps/web/Settings.tsx"
	tracked := []string{page, component}
	write := func(sql string, args ...any) {
		t.Helper()
		if err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
			_, err := tx.Exec(ctx, sql, args...)
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	write(`
INSERT INTO repositories(id,name,main_branch,remote_omitted) VALUES ('repo','Example','main',true);
INSERT INTO repository_folders(id,repository_id,machine_id,resolved_path) VALUES ('imported','repo','first','/import'),('worked','repo','second','/work');
INSERT INTO projects(id,repository_id,folder_id,machine_id,lead_agent_id,name,goal,kind,branch,merge_target)
VALUES ('work','repo','worked','second','lead','Work','Goal','work','topic','main'),
 ('import','repo','imported','first','importer','Import','Goal','import','import','main');
UPDATE projects SET import_start_commit='start',
 import_extras='{"cells":[{"component":"apps/web","part":"IMPORT_PART_INTERFACE","timing":"TIMING_AS_YOU_GO"}]}' WHERE id='import'`)
	write(`INSERT INTO sprints(id,project_id,repository_id,number,name,goal,priority,phase_id,lane,rank,depends_on,plan,workflow_sha256)
 VALUES ('s','work','repo',1,'Screens','Edit the screens.',1,'build',1,1,$1,'',$2)`, []string{}, make([]byte, 32))
	for i, file := range []string{fresh, page, component} {
		write(`INSERT INTO tasks(id,project_id,sprint_id,number,title,brief,kind,files,depends_on,done_when,complexity,state,added_by_owner)
 VALUES ($1,'work','s',$2,'Screen','Edit it.',1,$3,$4,'',1,'queued',false)`, file, i+1, []string{file}, []string{})
	}
	// These tasks were stored before a task had one spelling for each file.
	const dotted, slashed = "apps/web/./Settings.tsx", `apps\web\Settings.tsx`
	for i, file := range []string{dotted, slashed} {
		write(`INSERT INTO tasks(id,project_id,sprint_id,number,title,brief,kind,files,depends_on,done_when,complexity,state,added_by_owner)
 VALUES ($1,'work','s',$2,'Screen','Edit it.',1,$3,$4,'',1,'queued',false)`, file, i+4, []string{file}, []string{})
	}
	write(`INSERT INTO agents(id,project_id,machine_id,name,harness,permission_level,state,holds_folder,start_id,run_id,active_turn,last_turn,last_item_number,thread_revision,state_thread_revision,role,started_by_agent_id,task)
 VALUES ('lead','work','second','Lead','codex',1,'working',true,'start2','run2',1,1,1,1,1,'lead',NULL,NULL),
  ('builder','work','second','Builder','codex',3,'idle',false,'start3','run3',NULL,1,1,1,1,'builder','lead','Edit screens');
INSERT INTO thread_items(agent_id,number,turn,began_at,revision,kind,text)
 VALUES ('lead',1,1,transaction_timestamp(),1,'user','Work.'), ('builder',1,1,transaction_timestamp(),1,'user','Build.')`)

	// claim runs as a tool call does: the write ends before the machine is asked, and runs again after.
	claim := func(machines checkoutMachines, task string) (refusal string) {
		t.Helper()
		b := board.New(db, nil, nil)
		b.SetTaskExtras(nil, importscope.OriginalGuard{Machines: machines}.BeforeEdit)
		ctx, questions := link.WithQuestions(t.Context())
		for range 2 {
			err := db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
				_, err := b.ClaimTask(ctx, tx, "builder", &linkv1.ClaimTaskRequest{TaskId: proto.String(task)})
				if err == nil {
					// The next case claims the task again.
					return errClaimed
				}
				refusal = err.Error()
				return err
			})
			if errors.Is(err, errClaimed) {
				return ""
			}
			if !questions.Open() {
				return refusal
			}
			questions.Answer(t.Context())
		}
		t.Fatal("The claim asks again after its answer.")
		return ""
	}
	for _, tc := range []struct {
		name     string
		machines checkoutMachines
		fresh    string
		tracked  string
	}{
		{"both machines are gone", checkoutMachines{}, "The machine is not connected. Try again.", "The machine is not connected. Try again."},
		{"no checkout holds the commit", checkoutMachines{"first:/import": nil, "second:/work": nil}, "The commit does not exist. Try again.", "The commit does not exist. Try again."},
		{"the import's checkout answers", checkoutMachines{"first:/import": tracked}, "", "record_mocks"},
		{"only the work's checkout answers", checkoutMachines{"second:/work": tracked}, "", "record_mocks"},
		{"the import's checkout cannot read the commit", checkoutMachines{"first:/import": nil, "second:/work": tracked}, "", "record_mocks"},
	} {
		for file, want := range map[string]string{fresh: tc.fresh, page: tc.tracked, component: tc.tracked} {
			if got := claim(tc.machines, file); (got == "") != (want == "") || !strings.Contains(got, want) {
				t.Errorf("When %s, the claim of %s gets %q, want %q.", tc.name, file, got, want)
			}
		}
	}
	answers := checkoutMachines{"first:/import": tracked}
	if got := claim(answers, dotted); !strings.Contains(got, "record_mocks") {
		t.Errorf("The claim of %s gets %q.", dotted, got)
	}
	if got := claim(answers, slashed); !strings.Contains(got, "from the root of the repository") {
		t.Errorf("The claim of %s gets %q.", slashed, got)
	}
}
