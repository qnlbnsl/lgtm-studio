package voice

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"golang.org/x/net/websocket"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	voicev1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/voice/v1"
)

func pair(t *testing.T) (*websocket.Conn, *websocket.Conn) {
	t.Helper()
	server := make(chan *websocket.Conn, 1)
	done := make(chan struct{})
	s := httptest.NewServer(websocket.Handler(func(c *websocket.Conn) { server <- c; <-done }))
	t.Cleanup(s.Close)
	t.Cleanup(func() { close(done) })
	client, err := websocket.Dial("ws"+strings.TrimPrefix(s.URL, "http"), "", s.URL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { client.Close() })
	client.SetDeadline(time.Now().Add(5 * time.Second))
	return client, <-server
}

func TestBridgeLocalCall(t *testing.T) {
	t.Parallel()
	db := leadStore(t)
	speaker, err := lookupLead(t.Context(), db, "global")
	if err != nil {
		t.Fatal(err)
	}
	browser, page := pair(t)
	changeLeads(t, db,
		"INSERT INTO agents(id,role,project_id) VALUES ('t4','team_lead','task')",
		"INSERT INTO teams(id,project_id,number,name) VALUES ('t4','task',4,'Team 4')")
	c := &call{db: db, handsFree: true, tools: newTools(speaker, ""), page: page, voice: "marin", voices: []string{"marin"}, codec: newLive(), active: func(context.Context) bool { return true }}
	settings := make(chan packet, 1)
	c.connect = func(_ context.Context, session packet) (string, error) { settings <- session; return "v=0 answer", nil }
	done := make(chan error, 1)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	c.recheck = c.active
	go func() { done <- c.run(ctx, browserFrames(ctx, page, cancel)) }()
	readPage := func() *web.VoiceOutput {
		t.Helper()
		var buf []byte
		if err := websocket.Message.Receive(browser, &buf); err != nil {
			t.Fatal(err)
		}
		var out web.VoiceOutput
		if err := proto.Unmarshal(buf, &out); err != nil {
			t.Fatal(err)
		}
		return &out
	}
	readProvider := func(want string) packet {
		t.Helper()
		var got packet
		if err := json.Unmarshal([]byte(readPage().GetProviderCommand()), &got); err != nil || got["type"] != want {
			t.Fatalf("%s: %v, %v", want, got, err)
		}
		return got
	}
	sendBrowser := func(in *web.VoiceInput) {
		b, err := proto.Marshal(in)
		if err != nil {
			t.Fatal(err)
		}
		if err := websocket.Message.Send(browser, b); err != nil {
			t.Fatal(err)
		}
	}
	event := func(raw string) {
		t.Helper()
		sendBrowser(&web.VoiceInput{Payload: &web.VoiceInput_ProviderEvent{ProviderEvent: raw}})
	}
	if readPage().GetAnswer() != "v=0 answer" {
		t.Fatal("the page did not get the provider's answer first")
	}
	session := <-settings
	told, _ := session["instructions"].(string)
	_, tail, found := strings.Cut(told, `team "Team 4 · Task · First" ref `)
	if !found || len(strings.Fields(tail)) == 0 {
		t.Fatal("Team 4 missing from the provider directory")
	}
	teamRef := strings.Fields(tail)[0]
	event(`{"type":"session.started"}`)
	if readPage().GetReady().GetVoice() != "marin" {
		t.Fatal("no voice")
	}
	event(`{"type":"session.input_transcript.delta","delta":"Please ask the lead whether the build passed","start_ms":4400,"end_ms":4600}`)
	if caption := readPage().GetCaption(); caption == nil || caption.Final {
		t.Fatal("partial transcript")
	}
	event(`{"type":"response.event","event":{"type":"response.output_item.done","item":{"type":"function_call","call_id":"check","name":"consult_lead","arguments":"{\"lead_ref\":\"current\",\"question\":\"Did the build pass?\"}"}}}`)
	proposal := readPage().GetProposal()
	if proposal.GetKind() != "ask_lead" || proposal.GetText() != voiceQuestion("Did the build pass?") || proposal.GetAgentId() != "global" {
		t.Fatal(proposal)
	}
	changeLeads(t, db,
		"INSERT INTO thread_items(agent_id,number,turn,kind,text) VALUES ('global',1,1,'agent','Voice answer: old')",
		"INSERT INTO thread_items(agent_id,number,turn,kind,text) VALUES ('global',2,2,'user','"+strings.ReplaceAll(proposal.Text, "'", "''")+"')",
		"INSERT INTO thread_items(agent_id,number,turn,kind,text) VALUES ('global',3,2,'agent','Unrelated update'),('global',4,3,'agent','Voice answer: wrong turn'),('global',5,2,'agent','Voice answer: Tests passed.')")
	sendBrowser(&web.VoiceInput{Payload: &web.VoiceInput_Receipt{Receipt: &web.VoiceReceipt{ProposalId: proposal.ProposalId, Accepted: true, QuestionItem: 2}}})
	item, _ := readProvider("response.item.create")["item"].(map[string]any)
	if output, _ := item["output"].(string); !strings.Contains(output, "Tests passed.") || strings.Contains(output, "wrong turn") || strings.Contains(output, `"old"`) {
		t.Fatal(item)
	}
	readProvider("response.create")
	// A follow-up function without another spoken request cannot dispatch work.
	sendWork := func(id string) {
		event(`{"type":"response.event","event":{"type":"response.output_item.done","item":{"type":"function_call","call_id":"` + id + `","name":"send_instruction","arguments":"{\"lead_ref\":\"current\",\"text\":\"Fix the build\"}"}}}`)
	}
	sendWork("reject")
	readProvider("response.item.create")
	readProvider("response.create")
	event(`{"type":"session.input_transcript.delta","delta":"Fix the build","start_ms":9000,"end_ms":9600}`)
	if readPage().GetCaption() == nil {
		t.Fatal("no spoken request")
	}
	sendWork("work")
	work := readPage().GetProposal()
	// The provider repeats the event. The next message to the page is the answer to the first one.
	sendWork("work")
	if work.GetKind() != "dispatch_work" || work.GetAgentId() != "global" || work.GetText() != "Fix the build" {
		t.Fatal(work)
	}
	sendBrowser(&web.VoiceInput{Payload: &web.VoiceInput_Receipt{Receipt: &web.VoiceReceipt{ProposalId: work.ProposalId, Accepted: true}}})
	readProvider("response.item.create")
	readProvider("response.create")
	// The provider requests a team by the scoped reference in its configuration.
	event(`{"type":"session.input_transcript.delta","delta":"Switch to Team 4","start_ms":12000,"end_ms":13000}`)
	if readPage().GetCaption() == nil {
		t.Fatal("no spoken transfer")
	}
	args, _ := json.Marshal(packet{"lead_ref": teamRef})
	call, _ := json.Marshal(packet{"type": "response.event", "event": packet{"type": "response.output_item.done", "item": packet{
		"type": "function_call", "name": "handoff", "call_id": "transfer", "arguments": string(args),
	}}})
	event(string(call))
	transfer := readPage().GetProposal()
	if transfer.GetKind() != "switch_handoff" || transfer.GetAgentId() != "t4" || transfer.GetTitle() != "Team 4 · Task · First" {
		t.Fatal(transfer)
	}
	readProvider("response.item.create")
	readProvider("response.create")
	sendBrowser(&web.VoiceInput{Payload: &web.VoiceInput_End{End: true}})
	select {
	case e := <-done:
		if e != nil {
			t.Fatal(e)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("stuck call")
	}
}

func TestBuiltInNegotiation(t *testing.T) {
	t.Parallel()
	for _, adapter := range []codec{newLive()} {
		c := &call{id: "a", codec: adapter, voices: []string{"example"}, voice: "missing"}
		if c.negotiate() == nil {
			t.Error("negotiated a missing voice")
		}
		c.voice = "example"
		if err := c.negotiate(); err != nil || c.capabilities.ToolCalls == c.capabilities.Delegations {
			t.Fatal("expected one translation path per built-in", err)
		}
	}
}

// No audio passes through the server. An event with audio ends the call.
func TestCallRefusesAudio(t *testing.T) {
	t.Parallel()
	for _, raw := range []string{`{"type":"session.output_audio.delta","delta":"AAE="}`, `{"type":"session.input_audio.append","audio":"AAE="}`} {
		c := newLive()
		if _, err := c.session(&voicev1.Configure{VoiceId: "marin", Tools: toolDescriptions()}); err != nil {
			t.Fatal(err)
		}
		if frames, err := c.decode([]byte(raw)); err == nil || len(frames) != 0 {
			t.Errorf("%s returned %v, %v", raw, frames, err)
		}
	}
	fields := (&web.VoiceOutput{}).ProtoReflect().Descriptor().Oneofs().ByName("payload").Fields()
	inputs := (&web.VoiceInput{}).ProtoReflect().Descriptor().Oneofs().ByName("payload").Fields()
	for i := range fields.Len() + inputs.Len() {
		field := fields.Get(min(i, fields.Len()-1))
		if i >= fields.Len() {
			field = inputs.Get(i - fields.Len())
		}
		if field.Kind() == protoreflect.BytesKind {
			t.Errorf("The call can carry bytes in %s.", field.FullName())
		}
	}
}
