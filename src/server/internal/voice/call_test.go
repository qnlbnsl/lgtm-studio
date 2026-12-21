package voice

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	ws "github.com/gorilla/websocket"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"golang.org/x/net/websocket"
	"google.golang.org/protobuf/proto"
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

func providerPair(t *testing.T) (*websocket.Conn, *ws.Conn) {
	t.Helper()
	server := make(chan *websocket.Conn, 1)
	done := make(chan struct{})
	s := httptest.NewServer(websocket.Server{Handler: func(c *websocket.Conn) { server <- c; <-done }})
	t.Cleanup(s.Close)
	t.Cleanup(func() { close(done) })
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	client, err := dialProvider(ctx, "ws"+strings.TrimPrefix(s.URL, "http"), "test-key")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { client.Close() })
	remote := <-server
	remote.SetDeadline(time.Now().Add(5 * time.Second))
	return remote, client
}

func TestBridgeLocalCall(t *testing.T) {
	t.Parallel()
	db := leadStore(t)
	speaker, err := lookupLead(t.Context(), db, "global")
	if err != nil {
		t.Fatal(err)
	}
	browser, page := pair(t)
	provider, upstream := providerPair(t)
	changeLeads(t, db,
		"INSERT INTO agents(id,role,project_id) VALUES ('t4','team_lead','task')",
		"INSERT INTO teams(id,project_id,number,name) VALUES ('t4','task',4,'Team 4')")
	c := &call{db: db, handsFree: true, tools: newTools(speaker, ""), page: page, upstream: upstream, voice: "marin", voices: []string{"marin"}, codec: newLive(), active: func(context.Context) bool { return true }}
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
	readProvider := func(want string) {
		t.Helper()
		var got packet
		if err := json.NewDecoder(provider).Decode(&got); err != nil || got["type"] != want {
			t.Fatalf("%s: %v, %v", want, got, err)
		}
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
	var config struct{ Session struct{ Instructions string } }
	if err := json.NewDecoder(provider).Decode(&config); err != nil {
		t.Fatal(err)
	}
	_, tail, found := strings.Cut(config.Session.Instructions, `team "Team 4 · Task · First" ref `)
	if !found || len(strings.Fields(tail)) == 0 {
		t.Fatal("Team 4 missing from the provider directory")
	}
	teamRef := strings.Fields(tail)[0]
	websocket.Message.Send(provider, `{"type":"session.started"}`)
	if readPage().GetReady().GetVoice() != "marin" {
		t.Fatal("no voice")
	}
	sendBrowser(&web.VoiceInput{Payload: &web.VoiceInput_Audio{Audio: []byte{1, 0}}})
	readProvider("session.input_audio.append")
	websocket.Message.Send(provider, `{"type":"session.output_audio.delta","delta":"AAE="}`)
	if len(readPage().GetAudio()) != 2 {
		t.Fatal("no playback")
	}
	websocket.Message.Send(provider, `{"type":"session.input_transcript.delta","delta":"Please ask the lead whether the build passed","start_ms":4400,"end_ms":4600}`)
	if !readPage().GetInterrupt() || readPage().GetCaption().Final {
		t.Fatal("partial transcript")
	}
	websocket.Message.Send(provider, `{"type":"response.event","event":{"type":"response.output_item.done","item":{"type":"function_call","call_id":"check","name":"consult_lead","arguments":"{\"lead_ref\":\"current\",\"question\":\"Did the build pass?\"}"}}}`)
	proposal := readPage().GetProposal()
	if proposal.GetKind() != "ask_lead" || proposal.GetText() != voiceQuestion("Did the build pass?") || proposal.GetAgentId() != "global" {
		t.Fatal(proposal)
	}
	changeLeads(t, db,
		"INSERT INTO thread_items(agent_id,number,turn,kind,text) VALUES ('global',1,1,'agent','Voice answer: old')",
		"INSERT INTO thread_items(agent_id,number,turn,kind,text) VALUES ('global',2,2,'user','"+strings.ReplaceAll(proposal.Text, "'", "''")+"')",
		"INSERT INTO thread_items(agent_id,number,turn,kind,text) VALUES ('global',3,2,'agent','Unrelated update'),('global',4,3,'agent','Voice answer: wrong turn'),('global',5,2,'agent','Voice answer: Tests passed.')")
	sendBrowser(&web.VoiceInput{Payload: &web.VoiceInput_Receipt{Receipt: &web.VoiceReceipt{ProposalId: proposal.ProposalId, Accepted: true, QuestionItem: 2}}})
	var result struct{ Item struct{ Output string } }
	if err := websocket.JSON.Receive(provider, &result); err != nil || !strings.Contains(result.Item.Output, "Tests passed.") || strings.Contains(result.Item.Output, "wrong turn") || strings.Contains(result.Item.Output, `"old"`) {
		t.Fatal(result, err)
	}
	readProvider("response.create")
	// A follow-up function without another spoken request cannot dispatch work.
	sendWork := func(id string) {
		websocket.Message.Send(provider, `{"type":"response.event","event":{"type":"response.output_item.done","item":{"type":"function_call","call_id":"`+id+`","name":"send_instruction","arguments":"{\"lead_ref\":\"current\",\"text\":\"Fix the build\"}"}}}`)
	}
	sendWork("reject")
	readProvider("response.item.create")
	readProvider("response.create")
	websocket.Message.Send(provider, `{"type":"session.input_transcript.delta","delta":"Fix the build","start_ms":9000,"end_ms":9600}`)
	if readPage().GetCaption() == nil {
		t.Fatal("no spoken request")
	}
	sendWork("work")
	work := readPage().GetProposal()
	if work.GetKind() != "dispatch_work" || work.GetAgentId() != "global" || work.GetText() != "Fix the build" {
		t.Fatal(work)
	}
	sendBrowser(&web.VoiceInput{Payload: &web.VoiceInput_Receipt{Receipt: &web.VoiceReceipt{ProposalId: work.ProposalId, Accepted: true}}})
	readProvider("response.item.create")
	readProvider("response.create")
	// The provider requests a team by the scoped reference in its configuration.
	websocket.Message.Send(provider, `{"type":"session.input_transcript.delta","delta":"Switch to Team 4","start_ms":12000,"end_ms":13000}`)
	if readPage().GetCaption() == nil {
		t.Fatal("no spoken transfer")
	}
	args, _ := json.Marshal(packet{"lead_ref": teamRef})
	if err := websocket.JSON.Send(provider, packet{"type": "response.event", "event": packet{"type": "response.output_item.done", "item": packet{
		"type": "function_call", "name": "handoff", "call_id": "transfer", "arguments": string(args),
	}}}); err != nil {
		t.Fatal(err)
	}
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
	for _, adapter := range []codec{newLive(), newGrok()} {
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
