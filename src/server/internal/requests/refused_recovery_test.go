package requests

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// answered ends the turn of a worker that holds the task without a result of it, at the start of the test.
func (f *stallFixture) answered(t *testing.T, note int) testAgent {
	t.Helper()
	w := f.builder(t, "idle")
	f.exec(t, "INSERT INTO task_events(task_id,number,kind,agent_id,by_owner,at) VALUES($1,1,3,$2,false,$3)", f.task, w.id, f.now.Add(-time.Minute))
	f.exec(t, "UPDATE agents SET last_output_at=$2,last_item_number=2 WHERE id=$1", w.id, f.now)
	if note == 0 {
		f.exec(t, "UPDATE agents SET last_answer_turn=last_turn WHERE id=$1", w.id)
	} else {
		f.exec(t, "INSERT INTO thread_items(agent_id,number,turn,began_at,revision,kind,note_kind) VALUES($1,2,1,$2,2,'note',$3)", w.id, f.now, note)
	}
	return w
}

// A step of the recovery that is refused leads to the next one, and at the end to the notice.
func TestRefusedRecoverySteps(t *testing.T) {
	const signedOut = "Claude Code is signed out."
	slots := make(chan struct{}, 8)
	for name, tc := range map[string]struct {
		prepare func(*testing.T, *stallFixture)
		// told are the leads that heard of the work, text is in the notice, and keys are its lines.
		told func(*stallFixture) []string
		text string
		key  func(*stallFixture) string
		none bool
	}{
		"signInAfterTurn": {prepare: func(t *testing.T, f *stallFixture) { f.answered(t, 0); f.signedOut = signedOut }, text: signedOut,
			told: func(f *stallFixture) []string { return []string{f.team.id, f.lead.id} }},
		"signInInTurn": {prepare: func(t *testing.T, f *stallFixture) { f.answered(t, 4); f.signedOut = signedOut }, text: signedOut,
			told: func(f *stallFixture) []string { return []string{f.team.id, f.lead.id} }},
		"limitInTurn": {prepare: func(t *testing.T, f *stallFixture) { f.answered(t, 3) },
			told: func(f *stallFixture) []string { return []string{f.team.id, f.lead.id} }},
		"limitOver": {prepare: func(t *testing.T, f *stallFixture) {
			w := f.answered(t, 3)
			f.exec(t, "UPDATE agents SET usage_hold_account_id='a',usage_hold_until=$2 WHERE id=$1", w.id, f.now.Add(time.Hour))
		}, told: func(f *stallFixture) []string { return []string{f.team.id, f.lead.id} }},
		"refusedTurn": {prepare: func(t *testing.T, f *stallFixture) { f.answered(t, 2) },
			told: func(f *stallFixture) []string { return []string{f.team.id, f.lead.id} }},
		"blockedModel": {prepare: func(t *testing.T, f *stallFixture) {
			w := f.answered(t, 0)
			f.exec(t, "UPDATE agents SET state='failed',failure_reason='model_unavailable' WHERE id=$1", w.id)
		}, told: func(f *stallFixture) []string { return []string{f.team.id, f.lead.id} }},
		"messageRefused": {prepare: func(t *testing.T, f *stallFixture) {
			f.answered(t, 0)
			f.signedOut, f.wakeRefused = signedOut, store.NewDomainError("the model of the lead is blocked")
		}, text: signedOut},
		"heldFolder": {prepare: func(t *testing.T, f *stallFixture) {
			w := f.answered(t, 0)
			f.exec(t, "UPDATE agents SET state='failed',failure_reason='process_ended',holds_folder=true WHERE id=$1", w.id)
			f.folderOf = w.id
		}, key: func(f *stallFixture) string { return "folder/" + f.folderOf }},
		"awayHolder": {prepare: func(t *testing.T, f *stallFixture) {
			f.answered(t, 0)
			f.commands.setHeld(f.machine, false)
		}, key: func(f *stallFixture) string { return "machine/" + f.project + "/" + f.machine }},
		"awayLead": {prepare: func(t *testing.T, f *stallFixture) {
			w := f.answered(t, 0)
			away := f.addMachine(t)
			f.exec(t, "UPDATE agents SET machine_id=$2 WHERE id=$1", f.lead.id, away)
			f.exec(t, "UPDATE agents SET state='failed',failure_reason='process_ended' WHERE id=$1", w.id)
			f.commands.setHeld(away, false)
		}, told: func(f *stallFixture) []string { return []string{f.team.id} }},
		"refusedStart": {prepare: func(t *testing.T, f *stallFixture) {
			f.queueStart(t, f.team.id, "task:"+f.task+":"+f.team.id)
			f.exec(t, "UPDATE workflow_queued_starts SET reason=$1", signedOut)
			other := f.agent(t, f.lead.id, levelAsk)
			f.exec(t, "UPDATE agents SET project_id='other',role='lead',started_by_agent_id=NULL,task=NULL WHERE id=$1", other.id)
			f.writing = []string{other.id}
		}, key: func(f *stallFixture) string { return "lead/" + f.sprint }, told: func(f *stallFixture) []string { return []string{f.team.id, f.lead.id} }},
		"paused": {prepare: func(t *testing.T, f *stallFixture) {
			f.answered(t, 0)
			f.signedOut = signedOut
			f.exec(t, "INSERT INTO project_pauses(project_id,team_id,paused_at) VALUES($1,'',$2)", f.project, f.now)
		}, none: true},
	} {
		for _, backend := range filingDatabases {
			t.Run(backend+"/"+name, func(t *testing.T) {
				t.Parallel()
				slots <- struct{}{}
				t.Cleanup(func() { <-slots })
				f := newStallFixture(t, backend)
				tc.prepare(t, f)
				f.quiet(t, 0, 4*time.Hour)
				if tc.none {
					f.want(t, 0, 0, "A person paused the project")
					return
				}
				f.want(t, 1, 1, "Nothing moves")
				key := "task/" + f.task
				if tc.key != nil {
					key = tc.key(f)
				}
				f.wantStalled(t, "Nothing moves", key)
				if text := f.text(t); !strings.Contains(text, tc.text) {
					t.Errorf("The notice says %q, want %q", text, tc.text)
				}
				var told []string
				for _, id := range []string{f.team.id, f.lead.id} {
					if len(f.wakes(id)) > 0 {
						told = append(told, id)
					}
				}
				var want []string
				if tc.told != nil {
					want = tc.told(f)
				}
				if !slices.Equal(told, want) {
					t.Errorf("The leads %v heard of the work, want %v", told, want)
				}
			})
		}
	}
}
