package voice

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestToolScope(t *testing.T) {
	h := newTools(lead{agent: "agent", level: "studio", title: "Studio"}, "")
	other := lead{agent: "secret-id", level: "repository", title: "Cart"}
	h.refresh([]lead{other})
	if len(toolDescriptions()) != 8 {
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
	in := h.delegate("a", "Please switch to Cart")
	if in.GetHandoff().GetLeadRef() != ref {
		t.Fatal(in)
	}
	if !strings.Contains(h.directory(), "Cart") || strings.Contains(h.directory(), "secret-id") {
		t.Fatal("wrong directory")
	}
	h.refresh(nil)
	if h.target(ref) != nil {
		t.Fatal("retired reference")
	}
	if h.delegate("b", "show me").GetShowMessage() != nil {
		t.Fatal("no evidence")
	}
	if h.delegate("c", "what's happening?").GetGetStatus() == nil {
		t.Fatal("unneeded instruction")
	}
	if h.delegate("d", "tell the lead to check the tests").GetSendInstruction() == nil {
		t.Fatal("missing proposed instruction")
	}
	if h.delegate("e", "").GetSendInstruction() != nil {
		t.Fatal("blank instruction")
	}
}

func TestToolEvidence(t *testing.T) {
	h := newTools(lead{agent: "a", title: "Example"}, "")
	text := h.describe(h.current, []excerpt{{number: "9", role: "agent", text: "Task complete"}})
	if !strings.Contains(text, "Task complete") || !strings.Contains(text, h.last) {
		t.Fatal(text)
	}
	in := h.delegate("q", "Show me")
	if in.GetShowMessage().GetMessageRef() != h.last {
		t.Fatal(in)
	}
	if p := h.evidence(in.GetShowMessage().MessageRef, h.current, []excerpt{{number: "9", role: "agent", text: "Task complete"}}); p == nil || p.MessageNumber != "9" || p.AgentId != "a" {
		t.Fatal(p)
	}
	if h.evidence(h.last, h.current, nil) != nil {
		t.Fatal("stale evidence")
	}
	if h.evidence("made up", h.current, []excerpt{{number: "9"}}) != nil {
		t.Fatal("invented evidence")
	}
}

func TestConsultationRequiresSharingAndNeverSendsWork(t *testing.T) {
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
	q := h.delegate("q", "How is First doing?")
	if q.GetConsultLead() == nil {
		t.Fatal(q)
	}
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
