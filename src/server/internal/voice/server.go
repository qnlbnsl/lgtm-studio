package voice

import (
	"context"
	"errors"
	"net/http"
	"time"

	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/addons"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/api"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"golang.org/x/net/websocket"
	"google.golang.org/protobuf/proto"
)

// Only these built-ins can choose a network destination. No remote manifest,
// chat message or browser parameter can redirect a credential.
func provider(id string) (string, codec, error) {
	switch id {
	case "studio-chatgpt-voice":
		return "https://api.openai.com/v1/live/sessions", newLive(), nil
	}
	return "", nil, errors.New("unknown voice provider")
}

type server struct {
	db       *store.Store
	sessions *auth.Sessions
	addons   *addons.Service
	shutdown context.Context
	signIn   func(ctx context.Context, address, key string, session packet, offer string) (string, error)
}

func New(db *store.Store, sessions *auth.Sessions, catalog *addons.Service, shutdown context.Context) http.Handler {
	return &server{db, sessions, catalog, shutdown, signIn}
}

func (s *server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	verifier, ok := api.SessionVerifier(r.Context())
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	if _, ok := w.(http.Hijacker); !ok || r.ProtoMajor != 1 || r.ContentLength > 0 || len(r.TransferEncoding) != 0 {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	websocket.Handler(func(page *websocket.Conn) {
		ctx, cancel := context.WithCancel(r.Context())
		defer cancel()
		stop := context.AfterFunc(s.shutdown, cancel)
		defer stop()
		page.MaxPayloadBytes = 2 * maxDescription
		fail := func(reason string) {
			_ = sendPage(page, &web.VoiceOutput{Payload: &web.VoiceOutput_Error{Error: reason}})
		}
		_ = page.SetReadDeadline(time.Now().Add(10 * time.Second))
		var raw []byte
		var frame web.VoiceInput
		if websocket.Message.Receive(page, &raw) != nil || proto.Unmarshal(raw, &frame) != nil || frame.GetStart() == nil {
			fail("Start the voice call again.")
			return
		}
		_ = page.SetReadDeadline(time.Time{})
		// Observe End and disconnects while connecting to the provider.
		// No conversation data should leave after the page has gone away.
		incoming := browserFrames(ctx, page, cancel)
		start := frame.GetStart()
		address, adapter, err := provider(start.Provider)
		if err != nil {
			fail("Choose an installed voice provider.")
			return
		}
		// The offer is the only part of the session that the page chooses.
		if checkOffer(start.Offer) != nil {
			fail("Start the voice call again.")
			return
		}
		speaker, err := lookupLead(ctx, s.db, start.AgentId)
		if err != nil {
			fail("Open a running lead conversation to start voice.")
			return
		}
		name, key, revision, err := s.addons.VoiceSession(ctx, start.Provider, speaker.level, speaker.identity, start.Voice, start.PreviousVoice)
		if err != nil {
			fail("Check the voice add-on and its key in Add-ons.")
			return
		}
		permit, err := s.sessions.StreamPermit(ctx, verifier)
		if err != nil {
			fail("The voice session is no longer available.")
			return
		}
		guard := s.addons.VoiceGuard(start.Provider, revision)
		active := func(ctx context.Context) bool {
			return permit.Admit() == nil && guard(ctx)
		}
		if !active(ctx) {
			fail("The voice session is no longer available.")
			return
		}
		var refused error
		connect := func(ctx context.Context, session packet) (string, error) {
			ctx, stop := context.WithTimeout(ctx, 8*time.Second)
			defer stop()
			reply, err := s.signIn(ctx, address, key, session, start.Offer)
			refused = err
			return reply, err
		}
		c := &call{db: s.db, handsFree: start.HandsFree, tools: newTools(speaker, start.PreviousAgentId), page: page, connect: connect,
			voice: name, voices: addons.VoiceNames(start.Provider), codec: adapter, active: active}
		c.recheck = func(ctx context.Context) bool {
			return s.sessions.Check(ctx, verifier) == nil && s.addons.VoiceActive(ctx, start.Provider, revision)
		}
		err = c.run(ctx, incoming)
		if refused != nil && ctx.Err() == nil {
			fail(refused.Error())
		} else if err != nil && ctx.Err() == nil {
			fail("The voice call ended. Check the provider and conversation, then try again.")
		}
	}).ServeHTTP(w, r)
}
