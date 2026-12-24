package board

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// Which leads are done, on both databases. A finished project counts once for the leads of the
// project, also when its lead has ended. A repository agent needs its quiet time.
func TestDoneLeads(t *testing.T) {
	t.Parallel()
	for name, open := range map[string]func(*testing.T) *fixture{"Personal": personalWorkflow, "Connect": newFixture} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := open(t)
			exec := func(sql string) {
				t.Helper()
				for q := range strings.SplitSeq(sql, ";") {
					f.write(q, func(ctx context.Context, tx *store.Tx) error {
						_, err := tx.Exec(ctx, q)
						return err
					})
				}
			}
			exec(`ALTER TABLE projects ADD COLUMN kind text;
ALTER TABLE projects ADD COLUMN archived boolean NOT NULL DEFAULT false;
ALTER TABLE agents ADD COLUMN last_turn bigint NOT NULL DEFAULT 1;
ALTER TABLE agents ADD COLUMN last_answer_turn bigint DEFAULT 1;
ALTER TABLE agents ADD COLUMN resume_mark text;
ALTER TABLE agents ADD COLUMN created_at timestamptz;
ALTER TABLE agents ADD COLUMN last_output_at timestamptz;
ALTER TABLE thread_items ADD COLUMN began_at timestamptz;
ALTER TABLE thread_items ADD COLUMN turn_opened_at timestamptz;
CREATE TABLE agent_waiting_messages(agent_id text);
CREATE TABLE agent_waiting_notices(lead_id text);
CREATE TABLE agent_stop_intents(agent_id text);
UPDATE session_report_settings SET enabled=true,enabled_at=CURRENT_TIMESTAMP;
UPDATE agents SET created_at=CURRENT_TIMESTAMP;
INSERT INTO thread_items(agent_id,number,turn,kind,began_at) SELECT id,1,1,'user',CURRENT_TIMESTAMP FROM agents`)
			want := func(what, list string) {
				t.Helper()
				var got []string
				f.write(what, func(ctx context.Context, tx *store.Tx) error {
					leads, err := doneLeads(ctx, tx, time.Now().Add(time.Minute), "")
					for _, l := range leads {
						got = append(got, fmt.Sprintf("%s %s %t", l.ID, l.State, l.Finished))
					}
					return err
				})
				if strings.Join(got, ", ") != list {
					t.Fatalf("%s: the finished leads are %q, want %q.", what, got, list)
				}
			}
			want("unfinished projects", "")
			exec("UPDATE project_stages SET phase_id='done', phase_entered_at=CURRENT_TIMESTAMP WHERE project_id='p1'")
			want("a finished project", "lead-1 idle true")
			exec("UPDATE agents SET state='failed' WHERE id='lead-1'")
			want("an ended lead", "lead-1 failed true")
			exec("UPDATE agents SET resume_mark='without_turn' WHERE id='lead-1'")
			want("a lead that Studio resumes", "")
			exec("UPDATE agents SET resume_mark=NULL WHERE id='lead-1'; INSERT INTO session_closings(id,agent_id,project_id,repository_id,state) VALUES('c','lead-1','p1','r1','interrupted')")
			want("a recorded interruption", "")
			exec("UPDATE agents SET state='idle' WHERE id='lead-1'")
			want("a resumed lead", "lead-1 idle false")
			exec("UPDATE projects SET kind='repository' WHERE id='p2'")
			want("a repository agent", "lead-1 idle false, lead-2 idle false")
			exec("INSERT INTO agent_waiting_messages VALUES('lead-2'); UPDATE projects SET deleted=true WHERE id='p1'")
			want("a waiting message and a deleted project", "")
		})
	}
}
