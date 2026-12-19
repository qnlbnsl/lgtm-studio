package voice

import (
	"encoding/json"
	v "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/voice/v1"
	"strings"
	"testing"
)

func TestToolScope(t *testing.T) {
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
