package contracts_test

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"

	v "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/voice/v1"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
)

func TestVoiceEnvelope(t *testing.T) {
	t.Parallel()
	for name, other := range map[string]string{"HostFrame": "ProviderFrame", "ProviderFrame": "HostFrame"} {
		msg := newMessage(t, "lgtm.voice.v1."+name)
		fields := msg.Descriptor().Fields()
		msg.Set(fields.ByName("call_id"), protoreflect.ValueOfString("example"))
		msg.Set(fields.ByName("generation"), protoreflect.ValueOfUint64(2))
		payload := msg.Descriptor().Oneofs().ByName("payload")
		if payload == nil {
			t.Fatal("no payload union")
		}
		for i := 0; i < payload.Fields().Len(); i++ {
			field := payload.Fields().Get(i)
			msg.Mutable(field)
			wire, err := proto.Marshal(msg.Interface())
			if err != nil {
				t.Fatal(err)
			}
			wrongDirection := newMessage(t, "lgtm.voice.v1."+other)
			if err := proto.Unmarshal(wire, wrongDirection.Interface()); err == nil && wrongDirection.WhichOneof(wrongDirection.Descriptor().Oneofs().ByName("payload")) != nil {
				t.Fatalf("%s.%s can be misread as %s", name, field.Name(), other)
			}
			copy := msg.New()
			if err := proto.Unmarshal(wire, copy.Interface()); err != nil || copy.WhichOneof(payload) != field || !proto.Equal(msg.Interface(), copy.Interface()) {
				t.Fatalf("%s.%s round trip: %v", name, field.Name(), err)
			}
		}
	}
}

func TestVoiceTools(t *testing.T) {
	t.Parallel()
	want := map[protoreflect.Name]string{
		"list_leads": "team_number after_ref", "get_status": "lead_ref", "read_messages": "thread_ref limit",
		"show_message": "message_ref", "consult_lead": "lead_ref question",
		"send_instruction": "lead_ref text", "handoff": "lead_ref", "return_to_lead": "", "end_call": "",
	}
	call := newMessage(t, "lgtm.voice.v1.ToolCall").Descriptor()
	tools := call.Oneofs().ByName("tool").Fields()
	if call.Fields().Len() != len(want)+1 || tools.Len() != len(want) || call.Fields().ByName("request_id") == nil {
		t.Fatal("unexpected tool set")
	}
	for name, args := range want {
		field := tools.ByName(name)
		if field == nil {
			t.Fatalf("missing %s", name)
		}
		fields := field.Message().Fields()
		var got []string
		for i := 0; i < fields.Len(); i++ {
			got = append(got, string(fields.Get(i).Name()))
		}
		if strings.Join(got, " ") != args {
			t.Errorf("%s arguments %v, want %s", name, got, args)
		}
	}
}

// Both examples run offline. The named provider supplies tool arguments. The
// other delegates one utterance and leaves interpretation to the example host.
func TestVoiceTranslations(t *testing.T) {
	t.Parallel()
	named := namedExample(t)
	speech, signal := delegatedExample(t)
	for name, input := range map[string][]*v.ProviderFrame{
		"named":            {named},
		"text first":       {speech, signal},
		"delegation first": {signal, speech},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			h := newExampleHost()
			expectedID := named.GetToolCall().RequestId
			if len(input) > 1 {
				expectedID = signal.GetDelegation().RequestId
			}
			var results []*v.ToolResult
			for _, frame := range append(input, input...) {
				if result := h.receive(frame); result != nil {
					results = append(results, result)
				}
			}
			if len(results) != 1 || results[0].RequestId != expectedID || results[0].GetAnswer().GetText() != "Two tests passed." {
				t.Fatalf("unexpected replies: %v", results)
			}
		})
	}
	for _, id := range []string{"unknown", "expired"} {
		h := newExampleHost()
		if id == "expired" {
			h.receive(signal)
			h.utterance = "" // The host's wait expired before the transcript arrived.
		} else {
			h.utterance = "different"
		}
		if h.receive(speech) != nil || h.receive(signal) != nil {
			t.Fatalf("resolved %s utterance", id)
		}
	}
}

func TestVoiceRefusals(t *testing.T) {
	t.Parallel()
	valid := namedExample(t)
	wrongVersion, transcriptionOnly, wrongRate := exampleOffer(), exampleOffer(), exampleOffer()
	wrongVersion.Version = 2
	transcriptionOnly.ToolCalls, transcriptionOnly.Delegations = false, false
	wrongRate.SampleRatesHz = []uint32{8000}
	for _, offer := range []*v.Capabilities{wrongVersion, transcriptionOnly, wrongRate} {
		h := newExampleHost()
		h.negotiate(offer)
		if h.microphone() != nil || h.receive(valid) != nil {
			t.Fatal("bad offer permitted input")
		}
		h.negotiate(exampleOffer())
		if h.microphone() == nil || h.receive(valid) == nil {
			t.Fatal("new negotiation failed")
		}
	}
	empty := &v.ProviderFrame{CallId: "example", Generation: 1}
	unknown := proto.CloneOf(empty)
	unknown.ProtoReflect().SetUnknown([]byte{0xfa, 0x01, 0}) // Unrecognized payload 31.
	wrongCall, stale := proto.CloneOf(valid), proto.CloneOf(valid)
	wrongCall.CallId = "other"
	stale.Generation = 2
	h := newExampleHost()
	for _, bad := range []*v.ProviderFrame{empty, unknown, wrongCall, stale} {
		if h.receive(bad) != nil {
			t.Fatalf("accepted %v", bad)
		}
	}
	if h.receive(valid) == nil {
		t.Fatal("invalid frames consumed a valid request")
	}

	for _, mode := range []string{"named", "delegated"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			for _, text := range []string{"status fabricated", "status other-chat", "status revoked", "send current build", "handoff current"} {
				h := newExampleHost()
				if text == "status revoked" {
					h.lead = "revoked"
					h.revoked = true
				}
				if got := h.request(mode, "r1", text); got != nil || h.dispatches != 0 {
					t.Fatalf("untrusted %s returned %v", text, got)
				}
			}
			h := newExampleHost()
			h.decisionKey, h.decision = "decision-1", "send current build"
			if got := h.request(mode, "r1", "send current delete"); got != nil || h.dispatches != 0 {
				t.Fatal("accepted different instruction")
			}
			h.reconnect()
			first := h.request(mode, "r2", "send current build")
			h.reconnect() // Lost acknowledgement, new generation and provider identifier.
			again := h.request(mode, "r3", "send current build")
			if first.GetAccepted() == nil || !proto.Equal(first.GetAccepted(), again.GetAccepted()) || again.RequestId != "r3" || h.dispatches != 1 {
				t.Fatalf("bad replay: %v, %v", first, again)
			}
			for _, fromProvider := range []bool{true, false} {
				h.receive(h.audio("playing"))
				interrupt := &v.Interrupt{ResponseId: "playing"}
				if fromProvider {
					h.receive(&v.ProviderFrame{CallId: "example", Generation: h.generation, Payload: &v.ProviderFrame_Interrupt{Interrupt: interrupt}})
				} else {
					hostFrame := &v.HostFrame{CallId: "example", Generation: h.generation, Payload: &v.HostFrame_Interrupt{Interrupt: interrupt}}
					h.interrupt(hostFrame.GetInterrupt())
				}
				h.receive(h.audio("playing"))
				if len(h.queued) != 0 || h.dispatches != 1 || h.receipts[h.decisionKey] == nil {
					t.Fatal("interruption left stale audio or lost work")
				}
				h.receive(h.audio("next"))
				if len(h.queued) != 1 || h.queued[0] != "next" {
					t.Fatal("interruption affected another response")
				}
				h.reconnect()
			}
			// A new owner decision may intentionally repeat the same words.
			h.decisionKey = "decision-2"
			if h.request(mode, "r4", "send current build").GetAccepted() == nil || h.dispatches != 2 {
				t.Fatal("two distinct decisions collapsed")
			}
			h.reconnect()
			h.decisionKey, h.decision = "decision-3", "handoff current"
			if h.request(mode, "r5", "handoff current").GetAnswer() == nil {
				t.Fatal("confirmed handoff failed")
			}
		})
	}
	h = newExampleHost()
	speech, signal := delegatedExample(t)
	for _, foreign := range []bool{true, false} {
		bad := proto.CloneOf(speech)
		if foreign {
			bad.CallId = "other"
		} else {
			bad.Generation++
		}
		if h.receive(bad) != nil || h.receive(signal) != nil {
			t.Fatal("out-of-scope speech triggered delegation")
		}
	}
	providerSpeech := proto.CloneOf(speech)
	providerSpeech.GetTranscript().ResponseId = "provider"
	if h.receive(providerSpeech) != nil {
		t.Fatal("provider delegated its own speech")
	}
	speech.GetTranscript().Final = false
	if h.receive(signal) != nil || h.receive(speech) != nil {
		t.Fatal("dispatched partial transcript")
	}
	speech.GetTranscript().Final = true
	if h.receive(speech) == nil {
		t.Fatal("missed completed utterance")
	}
}

func readVoiceFixture(t *testing.T, name string, into any) {
	t.Helper()
	b, err := os.ReadFile("testdata/voice/" + name + ".json")
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(b, into); err != nil {
		t.Fatal(err)
	}
}

func namedExample(t *testing.T) *v.ProviderFrame {
	var event struct {
		ID, Name  string
		Arguments json.RawMessage
	}
	readVoiceFixture(t, "named", &event)
	raw, err := json.Marshal(map[string]any{"request_id": event.ID, event.Name: event.Arguments})
	if err != nil {
		t.Fatal(err)
	}
	call := &v.ToolCall{}
	if err = protojson.Unmarshal(raw, call); err != nil {
		t.Fatal(err)
	}
	return &v.ProviderFrame{CallId: "example", Generation: 1, Payload: &v.ProviderFrame_ToolCall{ToolCall: call}}
}

func delegatedExample(t *testing.T) (*v.ProviderFrame, *v.ProviderFrame) {
	var event struct {
		Speech, Snapshot, Delegate string
		Complete                   bool
	}
	readVoiceFixture(t, "delegated", &event)
	text := &v.Transcript{UtteranceId: event.Speech, Text: event.Snapshot, Final: event.Complete}
	signal := &v.Delegation{UtteranceId: event.Speech, RequestId: event.Delegate}
	return &v.ProviderFrame{CallId: "example", Generation: 1, Payload: &v.ProviderFrame_Transcript{Transcript: text}},
		&v.ProviderFrame{CallId: "example", Generation: 1, Payload: &v.ProviderFrame_Delegation{Delegation: signal}}
}

// exampleHost models a single lead, utterance and trusted owner decision.
// Its receipt stands for a lookup by the host's durable decision key. No
// provider field can create, change or approve the decision.
type exampleHost struct {
	lead, decision                  string
	decisionKey                     string
	receipts                        map[string]*v.Receipt
	dispatches                      int
	revoked, ready                  bool
	generation                      uint64
	utterance, finalText, pendingID string
	seen, stopped                   map[string]bool
	queued                          []string
}

func newExampleHost() *exampleHost {
	h := &exampleHost{lead: "current", receipts: map[string]*v.Receipt{}}
	h.reconnect()
	return h
}

func exampleOffer() *v.Capabilities {
	return &v.Capabilities{Version: 1, Voices: []*v.Voice{{Id: "alto", Name: "Alto"}}, SampleRatesHz: []uint32{24000}, Interruptions: true, ToolCalls: true, Delegations: true}
}

func (h *exampleHost) reconnect() {
	h.generation++
	h.utterance, h.finalText, h.pendingID = "u1", "", ""
	h.seen, h.stopped = map[string]bool{}, map[string]bool{}
	h.queued = nil
	h.negotiate(exampleOffer())
}

func (h *exampleHost) negotiate(c *v.Capabilities) {
	h.ready = c.Version == 1 && len(c.Voices) > 0 && slices.Contains(c.SampleRatesHz, 24000) && (c.ToolCalls || c.Delegations)
}

func (h *exampleHost) microphone() *v.HostFrame {
	if !h.ready {
		return nil
	}
	return &v.HostFrame{CallId: "example", Generation: h.generation, Payload: &v.HostFrame_Audio{Audio: &v.InputAudio{Pcm: []byte{0, 0}}}}
}

func (h *exampleHost) audio(id string) *v.ProviderFrame {
	return &v.ProviderFrame{CallId: "example", Generation: h.generation, Payload: &v.ProviderFrame_Audio{Audio: &v.OutputAudio{ResponseId: id, Pcm: []byte{0, 0}}}}
}

func (h *exampleHost) interrupt(stop *v.Interrupt) {
	h.stopped[stop.ResponseId] = true
	h.queued = slices.DeleteFunc(h.queued, func(id string) bool { return id == stop.ResponseId })
}

// The example interpreter uses a tiny vocabulary in place of a model.
func exampleCall(id, text string) *v.ToolCall {
	verb, args, _ := strings.Cut(text, " ")
	lead, body, _ := strings.Cut(args, " ")
	call := &v.ToolCall{RequestId: id}
	switch verb {
	case "status":
		call.Tool = &v.ToolCall_GetStatus{GetStatus: &v.GetStatus{LeadRef: lead}}
	case "send":
		call.Tool = &v.ToolCall_SendInstruction{SendInstruction: &v.SendInstruction{LeadRef: lead, Text: body}}
	case "handoff":
		call.Tool = &v.ToolCall_Handoff{Handoff: &v.Handoff{LeadRef: lead}}
	}
	return call
}

func (h *exampleHost) request(mode, id, text string) *v.ToolResult {
	f := &v.ProviderFrame{CallId: "example", Generation: h.generation}
	if mode == "named" {
		f.Payload = &v.ProviderFrame_ToolCall{ToolCall: exampleCall(id, text)}
	} else {
		f.Payload = &v.ProviderFrame_Transcript{Transcript: &v.Transcript{UtteranceId: "u1", Final: true, Text: text}}
		if result := h.receive(f); result != nil {
			return result
		}
		f.Payload = &v.ProviderFrame_Delegation{Delegation: &v.Delegation{RequestId: id, UtteranceId: "u1"}}
	}
	return h.receive(f)
}

func (h *exampleHost) receive(f *v.ProviderFrame) *v.ToolResult {
	if !h.ready || h.revoked || f.CallId != "example" || f.Generation != h.generation {
		return nil
	}
	switch p := f.Payload.(type) {
	case *v.ProviderFrame_Transcript:
		t := p.Transcript
		if h.utterance == "" || t.UtteranceId != h.utterance || t.ResponseId != "" || !t.Final || h.finalText != "" {
			return nil
		}
		h.finalText = t.Text
	case *v.ProviderFrame_Delegation:
		d := p.Delegation
		if h.utterance == "" || d.UtteranceId != h.utterance || h.pendingID != "" {
			return nil
		}
		h.pendingID = d.RequestId
	case *v.ProviderFrame_ToolCall:
		return h.dispatch(p.ToolCall)
	case *v.ProviderFrame_Interrupt:
		h.interrupt(p.Interrupt)
		return nil
	case *v.ProviderFrame_Audio:
		if !h.stopped[p.Audio.ResponseId] {
			h.queued = append(h.queued, p.Audio.ResponseId)
		}
		return nil
	default:
		return nil
	}
	if h.finalText == "" || h.pendingID == "" {
		return nil
	}
	h.utterance = ""
	return h.dispatch(exampleCall(h.pendingID, h.finalText))
}

func (h *exampleHost) dispatch(call *v.ToolCall) *v.ToolResult {
	if call.RequestId == "" || h.seen[call.RequestId] {
		return nil
	}
	h.seen[call.RequestId] = true
	result := &v.ToolResult{RequestId: call.RequestId}
	switch p := call.Tool.(type) {
	case *v.ToolCall_GetStatus:
		if p.GetStatus.LeadRef != h.lead {
			return nil
		}
		result.Outcome = &v.ToolResult_Answer{Answer: &v.Answer{Text: "Two tests passed."}}
	case *v.ToolCall_SendInstruction:
		if h.decisionKey == "" || p.SendInstruction.LeadRef != h.lead || !proto.Equal(call, exampleCall(call.RequestId, h.decision)) {
			return nil
		}
		if h.receipts[h.decisionKey] == nil {
			h.dispatches++
			h.receipts[h.decisionKey] = &v.Receipt{MessageRef: "receipt-" + h.decisionKey}
		}
		result.Outcome = &v.ToolResult_Accepted{Accepted: h.receipts[h.decisionKey]}
	case *v.ToolCall_Handoff:
		if h.decisionKey == "" || p.Handoff.LeadRef != h.lead || !proto.Equal(call, exampleCall(call.RequestId, h.decision)) {
			return nil
		}
		result.Outcome = &v.ToolResult_Answer{Answer: &v.Answer{Text: "Connected."}}
	default:
		return nil
	}
	return result
}
