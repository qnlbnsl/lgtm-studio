package voice

import (
	"encoding/json"
	"strings"
	"testing"

	v "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/voice/v1"
)

func TestToolScope(t *testing.T) {
	t.Parallel()
	h := newTools(lead{agent: "agent", level: "studio", title: "Studio"}, "")
	other := lead{agent: "secret-id", level: "repository", title: "Cart"}
	h.refresh([]lead{other})
	if len(toolDescriptions()) != 9 {
		t.Fatal("missing tools")
	}
	for _, d := range toolDescriptions() {
		if !json.Valid([]byte(d.InputSchemaJson)) {
			t.Fatal(d)
		}
	}
	if h.target("secret-id") != nil {
		t.Fatal("accepted raw identifier")
	}
	ref := h.reference(other)
	if got := h.target(ref); got == nil || got.title != "Cart" {
		t.Fatal("cannot resolve scoped reference")
	}
	if !strings.Contains(h.directory(), "Cart") || strings.Contains(h.directory(), "secret-id") {
		t.Fatal("wrong directory")
	}
	h.refresh(nil)
	if h.target(ref) != nil {
		t.Fatal("retired reference")
	}

}

func TestToolEvidence(t *testing.T) {
	t.Parallel()
	h := newTools(lead{agent: "a", title: "Example"}, "")
	text := h.describe(h.current, []excerpt{{number: "9", role: "agent", text: "Task complete"}})
	var ref string
	for k := range h.sources {
		ref = k
	}
	if ref == "" || !strings.Contains(text, ref) || !strings.Contains(text, "Task complete") {
		t.Fatal(text)
	}
	if p := h.evidence(ref, h.current, []excerpt{{number: "9", role: "agent", text: "Task complete"}}); p == nil || p.MessageNumber != "9" || p.AgentId != "a" {
		t.Fatal(p)
	}
	if h.evidence(ref, h.current, nil) != nil {
		t.Fatal("stale evidence")
	}
	if h.evidence("made up", h.current, []excerpt{{number: "9"}}) != nil {
		t.Fatal("invented evidence")
	}
}

func TestReadingAnotherLeadRequiresSharing(t *testing.T) {
	t.Parallel()
	db := leadStore(t)
	ctx := t.Context()
	source, err := lookupLead(ctx, db, "global")
	if err != nil {
		t.Fatal(err)
	}
	related, err := relatedLeads(ctx, db, source)
	if err != nil {
		t.Fatal(err)
	}
	h := newTools(source, "")
	h.refresh(related)
	changeLeads(t, db, "INSERT INTO thread_items(agent_id,number,kind,text) VALUES ('repo',1,'agent','Finished the release')")
	q := &v.ToolCall{RequestId: "q", Tool: &v.ToolCall_ReadMessages{ReadMessages: &v.ReadMessages{ThreadRef: h.refs["repo"]}}}
	for _, grant := range []string{"", "project"} {
		result, proposal := h.execute(ctx, db, q, grant)
		if result != "" || proposal.GetKind() != "share_messages" || proposal.GetAgentId() != "repo" {
			t.Fatal("missing consent", result, proposal)
		}
	}
	result, proposal := h.execute(ctx, db, q, "repo")
	if proposal != nil || !strings.Contains(result, "Finished the release") {
		t.Fatal(result, proposal)
	}
	h.refresh(nil)
	if result, _ := h.execute(ctx, db, q, "repo"); strings.Contains(result, "Finished the release") {
		t.Fatal("stale consent shared a message")
	}
}

func TestTeamHandoffDirectory(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db := leadStore(t)
	changeLeads(t, db,
		"INSERT INTO agents(id,role,project_id) VALUES ('a4','team_lead','task'),('b4','team_lead','other')",
		"INSERT INTO teams(id,project_id,number,name) VALUES ('a4','task',4,'Team 4'),('b4','other',4,'Team 4')")
	global, err := lookupLead(ctx, db, "global")
	if err != nil {
		t.Fatal(err)
	}
	h := newTools(global, "")
	refresh := func() {
		t.Helper()
		ls, err := relatedLeads(ctx, db, global)
		if err != nil {
			t.Fatal(err)
		}
		h.refresh(ls)
	}
	refresh()
	directory := h.directory()
	if strings.Count(directory, "ask which project") != 2 || !strings.Contains(directory, "Team 4 · Task · First") || !strings.Contains(directory, "Team 4 · Other · Second") {
		t.Fatal(directory)
	}
	handoff := func(ref string) *v.ToolCall {
		return &v.ToolCall{Tool: &v.ToolCall_Handoff{Handoff: &v.Handoff{LeadRef: ref}}}
	}
	if _, p := h.execute(ctx, db, handoff("Team 4"), ""); p != nil {
		t.Fatal("accepted an ambiguous name")
	}
	selected := handoff(h.refs["a4"])
	if _, p := h.execute(ctx, db, selected, ""); p.GetAgentId() != "a4" {
		t.Fatal(p)
	}
	team, err := lookupLead(ctx, db, "a4")
	if err != nil {
		t.Fatal(err)
	}
	back := newTools(team, global.agent)
	if _, p := back.execute(ctx, db, &v.ToolCall{Tool: &v.ToolCall_ReturnToLead{ReturnToLead: &v.ReturnToLead{}}}, ""); p.GetAgentId() != global.agent {
		t.Fatal(p)
	}
	changeLeads(t, db, "UPDATE teams SET deleted=true WHERE id='a4'")
	refresh()
	if _, p := h.execute(ctx, db, selected, ""); p != nil {
		t.Fatal("retired reference switched to another Team 4")
	}
	if strings.Contains(h.directory(), "ask which project") {
		t.Fatal("inactive team still causes ambiguity")
	}
}

func TestTeamLookupBeyondFirstPage(t *testing.T) {
	t.Parallel()
	db := leadStore(t)
	ctx := t.Context()
	changeLeads(t, db,
		"WITH RECURSIVE seq(n) AS (SELECT 1 UNION ALL SELECT n+1 FROM seq WHERE n<70) INSERT INTO agents(id,role,project_id) SELECT 'extra-'||n,'team_lead','task' FROM seq",
		"INSERT INTO teams(id,project_id,number,name) SELECT id,project_id,CAST(substr(id,7) AS integer),'Long team name to fill the short directory' FROM agents WHERE role='team_lead'",
		"INSERT INTO agents(id,role,project_id) VALUES ('second','team_lead','other')",
		"INSERT INTO teams(id,project_id,number,name) VALUES ('second','other',70,'Team 70')")
	g, err := lookupLead(ctx, db, "global")
	if err != nil {
		t.Fatal(err)
	}
	ls, err := relatedLeads(ctx, db, g)
	if err != nil {
		t.Fatal(err)
	}
	h := newTools(g, "")
	h.refresh(ls)
	first := h.directory()
	if strings.Contains(first, "Team 70") || !strings.Contains(first, "after_ref") {
		t.Fatal("expected another page")
	}
	if !strings.Contains(first, "shared name, ask for team number") {
		t.Fatal("teams with repeated names need a spoken choice")
	}
	page := first
	for i := 0; i < 5; i++ {
		_, tail, more := strings.Cut(page, "after_ref ")
		if !more {
			break
		}
		page = h.leadList(&v.ListLeads{AfterRef: strings.Fields(tail)[0]})
	}
	if !strings.Contains(page, "Team 70") {
		t.Fatal("missing last page")
	}
	filtered, _ := h.execute(ctx, db, &v.ToolCall{Tool: &v.ToolCall_ListLeads{ListLeads: &v.ListLeads{TeamNumber: 70}}}, "")
	if strings.Count(filtered, "ask which project") != 2 || strings.Contains(filtered, "Team 69") {
		t.Fatal(filtered)
	}
	if got := h.leadList(&v.ListLeads{AfterRef: "bad"}); !strings.Contains(got, "expired") {
		t.Fatal(got)
	}
}
