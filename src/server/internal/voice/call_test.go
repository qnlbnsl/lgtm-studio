package voice

import (
	"context"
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
	db := leadStore(t)
	speaker, err := lookupLead(t.Context(), db, "global")
	if err != nil {
		t.Fatal(err)
	}
	browser, page := pair(t)
	provider, upstream := providerPair(t)
	c := &call{db: db, tools: newTools(speaker, ""), page: page, upstream: upstream, voice: "marin", voices: []string{"marin"}, codec: newLive(), active: func(context.Context) bool { return true }}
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
		if err := websocket.JSON.Receive(provider, &got); err != nil || got["type"] != want {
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
	readProvider("session.start")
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
	websocket.Message.Send(provider, `{"type":"session.delegation.created","offset_ms":4400,"delegation":{"target":"client","id":"q"}}`)
	if !readPage().GetCaption().Final {
		t.Fatal("missing final")
	}
	proposal := readPage().GetProposal()
	if proposal.GetText() != "Please ask the lead whether the build passed" || proposal.GetAgentId() != "global" || proposal.ProposalId == "" {
		t.Fatal(proposal)
	}
	readProvider("session.commentary.append")
	sendBrowser(&web.VoiceInput{Payload: &web.VoiceInput_Receipt{Receipt: &web.VoiceReceipt{ProposalId: proposal.ProposalId, Accepted: false}}})
	readProvider("session.commentary.append")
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
