package voice

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/addons"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/api"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"golang.org/x/net/websocket"
	"google.golang.org/protobuf/proto"
)

type testKeys map[string]string

func (k testKeys) Probe(context.Context) error { return nil }
func (k testKeys) Close()                      {}
func (k testKeys) ReadSecret(_ context.Context, name string) ([]byte, bool, error) {
	v, ok := k[name]
	return []byte(v), ok, nil
}
func (k testKeys) WriteSecret(_ context.Context, name string, value []byte) error {
	k[name] = string(value)
	return nil
}
func (k testKeys) DeleteSecret(_ context.Context, name string) error { delete(k, name); return nil }

func TestVoiceSignedInCall(t *testing.T) {
	t.Parallel()
	const id = "studio-chatgpt-voice"
	ctx := t.Context()
	db := leadStore(t)
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	check(db.Migrate(ctx, auth.Migrations(), addons.Migrations()))
	password, err := auth.NewPassword("example for test")
	check(err)
	sessions := auth.NewSessions(db, password)
	token, err := sessions.Issue(ctx)
	check(err)
	catalog := addons.New(db, sessions, nil, ctx, nil, testKeys{}, "off")
	plan, err := catalog.AddAddon(ctx, connect.NewRequest(&web.AddAddonRequest{Id: id}))
	check(err)
	_, err = catalog.AddAddon(ctx, connect.NewRequest(&web.AddAddonRequest{Id: id, Approve: proto.String(plan.Msg.Staged.Digest)}))
	check(err)
	save := func(key string) {
		_, err := catalog.SaveAddonKey(ctx, connect.NewRequest(&web.SaveAddonKeyRequest{Id: id, Value: key}))
		check(err)
	}
	save("local-test-key")
	h := New(db, sessions, catalog, ctx).(*server)
	dialing := make(chan struct{})
	canceled := make(chan struct{})
	first := true
	h.signIn = func(ctx context.Context, address, key string, _ packet, offer string) (string, error) {
		if key != "local-test-key" || address != "https://api.openai.com/v1/live/sessions" || offer != testOffer {
			t.Error("unexpected provider or credentials")
		}
		if first {
			first = false
			close(dialing)
			<-ctx.Done()
			close(canceled)
			return "", ctx.Err()
		}
		return "v=0 answer", nil
	}
	origins, err := auth.NewOriginPolicy("http://localhost", nil)
	check(err)
	ts := httptest.NewServer(api.NewHandler(api.Options{Sessions: sessions, Voice: h, Origins: origins}))
	defer ts.Close()
	offer := testOffer
	start := func() *websocket.Conn {
		cfg, err := websocket.NewConfig("ws"+strings.TrimPrefix(ts.URL, "http")+"/lgtm.v1.Voice/Call", ts.URL)
		check(err)
		cfg.Header.Set("Cookie", auth.CookieName+"="+token)
		page, err := cfg.DialContext(ctx)
		check(err)
		t.Cleanup(func() { page.Close() })
		check(page.SetDeadline(time.Now().Add(5 * time.Second)))
		b, err := proto.Marshal(&web.VoiceInput{Payload: &web.VoiceInput_Start{Start: &web.VoiceStart{Provider: id, AgentId: "global", Offer: offer}}})
		check(err)
		check(websocket.Message.Send(page, b))
		return page
	}
	page := start()
	select {
	case <-dialing:
	case <-time.After(3 * time.Second):
		t.Fatal("did not reach upstream")
	}
	page.Close()
	select {
	case <-canceled:
	case <-time.After(3 * time.Second):
		t.Fatal("provider setup continued after disconnect")
	}
	read := func() *web.VoiceOutput {
		t.Helper()
		var raw []byte
		check(websocket.Message.Receive(page, &raw))
		var out web.VoiceOutput
		check(proto.Unmarshal(raw, &out))
		return &out
	}
	event := func(raw string) {
		t.Helper()
		b, err := proto.Marshal(&web.VoiceInput{Payload: &web.VoiceInput_ProviderEvent{ProviderEvent: raw}})
		check(err)
		check(websocket.Message.Send(page, b))
	}
	// An offer with video never reaches the provider.
	offer = testOffer + "m=video 9 UDP/TLS/RTP/SAVPF 96\r\n"
	page = start()
	if read().GetError() == "" {
		t.Fatal("an offer with video was accepted")
	}
	offer = testOffer
	page = start()
	if read().GetAnswer() != "v=0 answer" {
		t.Fatal("missing answer")
	}
	event(`{"type":"session.started"}`)
	if read().GetReady().GetVoice() != "marin" {
		t.Fatal("missing selected voice")
	}
	save("rotated-test-key")
	event(`{"type":"session.input_transcript.delta","delta":"hello","start_ms":1,"end_ms":2}`)
	// The page is told to close its own connection to the provider.
	if closing := read(); !strings.Contains(closing.GetProviderCommand(), "session.close") {
		t.Fatal("the call continued after a key change", closing)
	}
	if read().GetError() == "" {
		t.Fatal("the page did not hear that the call ended")
	}
}
