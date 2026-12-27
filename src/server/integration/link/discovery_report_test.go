package linktest

import (
	"fmt"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	pb "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// An explorer hands in its report, and its turn is cancelled afterwards. The report stays, and the lead
// reads it. The answer to the call of a second explorer is lost on its way: the runner sends the call
// again, and the server saves one report and tells the lead once.
func TestDiscoveryReportOutlivesItsTurn(t *testing.T) {
	t.Parallel()
	requirePostgres(t)
	const tool = "submit_discovery_report"
	f := newScriptedImport(t)
	f.scripts.plan9 = func(id string, start *pb.StartAgent, _ bool) sprintNineConfig {
		config := f.scripts.base(id, start)
		steps := []sprintNineAction{nineWhere("place")}
		for i := range 16 {
			steps = append(steps, nineCall(sprintSevenCall{ArgumentsFile: fmt.Sprintf("args%d", i), Result: fmt.Sprintf("result%d", i)}))
		}
		config.Turns = [][]sprintNineAction{steps}
		return config
	}
	lead := f.startImport()
	f.sql("UPDATE import_discovery SET state='pending' WHERE project_id=$1 AND part IN ('products','tests')", f.project)
	explorer := func(part string) (*uiActor, string) {
		t.Helper()
		id := lead.call("start_worker", uiArgs{"role": "explorer", "discovery_part": part, "task": "Subject: " + part + "\nReport the " + part + ".",
			"permission_level": "read_only", "read_only_boundary": true, "in_lead_checkout": true, "required_capabilities": []string{"read_only_scouting"},
			"complexity": "medium", "complexity_reason": "One part.", "work_area": "backend"}).GetStartWorker().GetWorkerId()
		return f.actor(id), id
	}
	settled := func(part, id, report string) {
		t.Helper()
		if state := scalar[string](t, f.db, "SELECT state FROM import_discovery WHERE project_id=$1 AND part=$2", f.project, part); state != "reported" {
			t.Fatalf("The part %s is %s, want reported.", part, state)
		}
		if told := scalar[int](t, f.db, "SELECT count(*) FROM posts WHERE author_agent_id=$1", id); told != 1 {
			t.Fatalf("The lead got %d messages about the part %s, want 1.", told, part)
		}
		if read := lead.call("read_worker", uiArgs{"worker_id": id}).GetReadWorker(); read.GetLastAnswer() != report {
			t.Fatalf("The lead read %q, want %q.", read.GetLastAnswer(), report)
		}
	}

	tests, id := explorer("tests")
	if offered := f.scripts.command(tests.start).GetTools(); !slices.Equal(offered, []string{tool}) {
		t.Fatalf("The explorer got the tools %v, want its report alone.", offered)
	}
	if slices.Contains(f.scripts.command(lead.start).GetTools(), tool) {
		t.Fatal("The import lead got the tool of an explorer.")
	}
	const report = "One suite: node --test shop/receipt.test.js. No gaps."
	tests.call(tool, uiArgs{"report": report})
	settled("tests", id, report)
	if turn := scalar[int](t, f.db, "SELECT turn FROM import_discovery_reports WHERE worker_id=$1", id); turn != 1 {
		t.Fatalf("The report counts for turn %d, want 1.", turn)
	}
	f.cancelReply(t, id, 1)
	waitFor(t, 45*time.Second, "the end of the cancelled turn", func() bool {
		return scalar[bool](t, f.db, "SELECT state='idle' AND last_answer_turn IS NULL FROM agents WHERE id=$1", id)
	})
	settled("tests", id, report)

	var lost atomic.Bool
	log := f.relay.sideLog()
	log.mu.Lock()
	log.lose = func(call *pb.CallToolRequest) bool {
		return call.GetSubmitDiscoveryReport() != nil && lost.CompareAndSwap(false, true)
	}
	log.mu.Unlock()
	products, id := explorer("products")
	products.call(tool, uiArgs{"report": "One product: Orders."})
	var calls []string
	for _, call := range f.relay.sideCalls() {
		if request, ok := call.request.(*pb.CallToolRequest); ok && request.GetAgentId() == id && request.GetSubmitDiscoveryReport() != nil {
			calls = append(calls, request.GetCallId())
		}
	}
	if len(calls) != 2 || calls[0] != calls[1] {
		t.Fatalf("The report reached the server with the calls %v, want one call twice.", calls)
	}
	settled("products", id, "One product: Orders.")
}
