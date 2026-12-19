package voice

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"strings"

	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	v "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/voice/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

func toolDescriptions() []*v.ToolDescription {
	var out []*v.ToolDescription
	add := func(name, description string, fields ...string) {
		props := packet{}
		for _, k := range fields {
			props[k] = packet{"type": "string"}
		}
		schema := packet{"type": "object", "properties": props, "additionalProperties": false}
		if len(fields) > 0 {
			schema["required"] = fields
		}
		if name == "read_messages" {
			props["limit"] = packet{"type": "integer", "minimum": 1, "maximum": 8}
		}
		data, _ := json.Marshal(schema)
		out = append(out, &v.ToolDescription{Name: name, Description: description, InputSchemaJson: string(data)})
	}
	add("list_leads", "Find lead references. The current lead is current. Use the same references for threads.")
	add("get_status", "Get a lead's current work and evidence.", "lead_ref")
	add("read_messages", "Read recent messages from an authorized lead.", "thread_ref")
	add("show_message", "Show the owner one cited message without switching speakers.", "message_ref")
	add("consult_lead", "Use another lead's latest reports to answer a question after owner review. This does not send work or change the speaker.", "lead_ref", "question")
	add("send_instruction", "Propose an explicit instruction for owner review. Never treat a proposal as sent.", "lead_ref", "text")
	add("handoff", "Offer the owner a transfer to the selected lead.", "lead_ref")
	add("return_to_lead", "Offer to return to the previous speaker.")
	return out
}

type citation struct{ agent, number string }
type tools struct {
	current  lead
	previous string
	leads    []lead
	refs     map[string]string
	sources  map[string]citation
	last     string
}

func newTools(l lead, previous string) *tools {
	return &tools{current: l, previous: previous, refs: map[string]string{l.agent: "current"}, sources: map[string]citation{}}
}
func (h *tools) refresh(leads []lead) {
	refs := map[string]string{h.current.agent: "current"}
	for _, l := range leads {
		ref := h.refs[l.agent]
		if ref == "" {
			ref = rand.Text()
		}
		refs[l.agent] = ref
	}
	h.leads = leads
	h.refs = refs
	for ref, c := range h.sources {
		if refs[c.agent] == "" {
			delete(h.sources, ref)
		}
	}
}
func (h *tools) reference(l lead) string { return h.refs[l.agent] }
func (h *tools) target(ref string) *lead {
	if ref == "" {
		return nil
	}
	if ref == "current" {
		return &h.current
	}
	for i, l := range h.leads {
		if h.reference(l) == ref {
			return &h.leads[i]
		}
	}
	return nil
}
func (h *tools) directory() string {
	var b strings.Builder
	fmt.Fprintf(&b, "Current speaker: %q (%s, ref current).", h.current.title, h.current.level)
	for _, l := range h.leads {
		if b.Len() > 4000 {
			break
		}
		fmt.Fprintf(&b, "\n%s %q ref %s", l.level, l.title, h.reference(l))
	}
	return b.String()
}
func (h *tools) describe(l lead, items []excerpt) string {
	if len(h.sources) > 240 {
		clear(h.sources)
		h.last = ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%q is %s. Messages, oldest first:", l.title, l.state)
	for _, item := range items {
		src := citation{l.agent, item.number}
		ref := ""
		for k, s := range h.sources {
			if s == src {
				ref = k
				break
			}
		}
		if ref == "" {
			ref = rand.Text()
			h.sources[ref] = src
		}
		if item.role == "agent" {
			h.last = ref
		}
		fmt.Fprintf(&b, "\n%s %s %q", item.role, ref, item.text)
	}
	return b.String()
}
func (h *tools) evidence(ref string, l lead, items []excerpt) *web.VoiceProposal {
	src, ok := h.sources[ref]
	if !ok || src.agent != l.agent {
		return nil
	}
	for _, item := range items {
		if item.number == src.number {
			return &web.VoiceProposal{Kind: "show_message", AgentId: l.agent, Title: l.title, MessageNumber: item.number, Text: item.text}
		}
	}
	return nil
}

func (h *tools) namedLead(q string) (string, bool) {
	var match string
	for _, l := range h.leads {
		if l.title != "" && strings.Contains(q, strings.ToLower(l.title)) {
			if match != "" {
				return "", true
			}
			match = h.reference(l)
		}
	}
	return match, false
}

// A transcript-only delegation is ambiguous. Restrict automatic reads to the
// current conversation. Any new instruction or transfer needs a visible choice.
func (h *tools) delegate(id, text string) *v.ToolCall {
	req := &v.ToolCall{RequestId: id}
	q := strings.ToLower(strings.TrimSpace(text))
	match, ambiguous := h.namedLead(q)
	switch {
	case strings.Contains(q, "take me back") || strings.Contains(q, "go back") || strings.Contains(q, "previous lead"):
		req.Tool = &v.ToolCall_ReturnToLead{ReturnToLead: &v.ReturnToLead{}}
	case strings.Contains(q, "switch to") || strings.Contains(q, "hand me") || strings.Contains(q, "talk to") || strings.Contains(q, "speak to") || strings.Contains(q, "transfer me"):
		if match != "" {
			req.Tool = &v.ToolCall_Handoff{Handoff: &v.Handoff{LeadRef: match}}
		} else {
			req.Tool = &v.ToolCall_ListLeads{ListLeads: &v.ListLeads{}}
		}
	case h.last != "" && (strings.Contains(q, "show me") || strings.Contains(q, "open the message")):
		req.Tool = &v.ToolCall_ShowMessage{ShowMessage: &v.ShowMessage{MessageRef: h.last}}
	case ambiguous || strings.Contains(q, "list leads") || strings.Contains(q, "which leads"):
		req.Tool = &v.ToolCall_ListLeads{ListLeads: &v.ListLeads{}}
	case match != "" && (!isInstruction(q) || strings.HasPrefix(q, "ask ")):
		req.Tool = &v.ToolCall_ConsultLead{ConsultLead: &v.ConsultLead{LeadRef: match, Question: text}}
	case isInstruction(q):
		if match == "" {
			match = "current"
		}
		req.Tool = &v.ToolCall_SendInstruction{SendInstruction: &v.SendInstruction{LeadRef: match, Text: text}}
	default:
		req.Tool = &v.ToolCall_GetStatus{GetStatus: &v.GetStatus{LeadRef: "current"}}
	}
	return req
}
func isInstruction(q string) bool {
	q = strings.TrimPrefix(q, "please ")
	for _, prefix := range []string{"tell ", "ask ", "send ", "have ", "start ", "build ", "fix ", "run ", "change ", "update ", "implement ", "create ", "do it", "go ahead", "let's "} {
		if strings.HasPrefix(q, prefix) {
			return true
		}
	}
	return false
}

func (h *tools) execute(ctx context.Context, db *store.Store, call *v.ToolCall, shared string) (string, *web.VoiceProposal) {
	const denied = "That request is unavailable. Ask the owner to clarify."
	var target *lead
	var text, kind string
	limit := 8
	switch op := call.Tool.(type) {
	case *v.ToolCall_ListLeads:
		return h.directory(), nil
	case *v.ToolCall_GetStatus:
		target = h.target(op.GetStatus.LeadRef)
	case *v.ToolCall_ReadMessages:
		target = h.target(op.ReadMessages.ThreadRef)
		if n := op.ReadMessages.Limit; n > 0 && n <= 8 {
			limit = int(n)
		}
	case *v.ToolCall_ShowMessage:
		src := h.sources[op.ShowMessage.MessageRef]
		target = h.target(h.refs[src.agent])
		if target == nil {
			return denied, nil
		}
		items, err := messages(ctx, db, *target, 8)
		if err != nil {
			return denied, nil
		}
		p := h.evidence(op.ShowMessage.MessageRef, *target, items)
		if p == nil {
			return denied, nil
		}
		return "The cited message is available on screen.", p
	case *v.ToolCall_SendInstruction:
		target = h.target(op.SendInstruction.LeadRef)
		text, kind = op.SendInstruction.Text, "send_instruction"
	case *v.ToolCall_ConsultLead:
		target = h.target(op.ConsultLead.LeadRef)
		text = op.ConsultLead.Question
	case *v.ToolCall_Handoff:
		target = h.target(op.Handoff.LeadRef)
		kind = "handoff"
	case *v.ToolCall_ReturnToLead:
		if h.previous == "" {
			return denied, nil
		}
		previous, err := lookupLead(ctx, db, h.previous)
		if err != nil {
			return denied, nil
		}
		target, kind = &previous, "return_to_lead"
	}
	if target == nil {
		return denied, nil
	}
	if kind == "" {
		if target.agent != h.current.agent && shared != target.agent {
			return "", &web.VoiceProposal{Kind: "share_messages", AgentId: target.agent, Title: target.title, Text: text, ProposalId: rand.Text()}
		}
		items, err := messages(ctx, db, *target, limit)
		if err != nil {
			return denied, nil
		}
		return h.describe(*target, items), nil
	}
	if kind == "send_instruction" && (strings.TrimSpace(text) == "" || len(text) > 32768 || strings.ContainsRune(text, 0)) {
		return denied, nil
	}
	if kind != "send_instruction" && target.agent == h.current.agent {
		return denied, nil
	}
	p := &web.VoiceProposal{Kind: kind, AgentId: target.agent, Title: target.title, Text: text, ProposalId: rand.Text()}
	return "Waiting for the owner's confirmation on screen. Nothing has been sent or transferred.", p
}

func answer(id, text string) *v.HostFrame {
	return &v.HostFrame{Payload: &v.HostFrame_Result{Result: &v.ToolResult{RequestId: id, Outcome: &v.ToolResult_Answer{Answer: &v.Answer{Text: text}}}}}
}
