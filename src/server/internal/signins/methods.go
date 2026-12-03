package signins

import (
	"context"
	"errors"
	"slices"
	"strings"
	"unicode/utf8"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/api"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/transport"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/watch"
)

const (
	subscriptionKind = "subscription"
	keyKind          = "key"
	platformKind     = "platform"
	maxVariables     = 16
	maxVariableName  = 64
	maxVariableValue = 4096
	maxCredentials   = 32768
)

var (
	errInvalidPlatform = store.NewDomainError("This harness does not offer that cloud platform.")
	errPlatformFields  = store.NewDomainError("The cloud platform variables or credentials file are invalid.")
)

// secretInput holds the arm selected on the public request, before validation.
type secretInput struct {
	kind           string
	token          string
	geminiDocument *string
	platform       *lgtmv1.PlatformSecret
}

func (s *Service) validateSecret(harness string, input secretInput) ([]byte, error) {
	switch input.kind {
	case subscriptionKind:
		if input.geminiDocument != nil {
			if harness != HarnessGemini {
				return nil, errSecretKind
			}
			document := []byte(*input.geminiDocument)
			if !validSession(harness, document) {
				clear(document)
				return nil, errInvalidDocument
			}
			return document, nil
		}
		if harness != HarnessClaude {
			return nil, errSecretKind
		}
	case keyKind:
		if !validHarness(harness) {
			return nil, errSecretKind
		}
	case platformKind:
		return s.platformDocument(harness, input.platform)
	default:
		return nil, errSecretKind
	}
	if !validToken(input.token) {
		return nil, connect.NewError(connect.CodeInvalidArgument, errInvalidToken)
	}
	return []byte(input.token), nil
}

func (s *Service) platformDocument(harness string, input *lgtmv1.PlatformSecret) ([]byte, error) {
	var fields *lgtmv1.PlatformFields
	if harness == HarnessGemini && input.GetPlatform() == "vertex" {
		fields = geminiVertexFields()
	}
	if harness == HarnessClaude && knownPlatform(input.GetPlatform()) {
		for _, candidate := range s.platformFields {
			if candidate.GetPlatform() == input.GetPlatform() {
				fields = candidate
				break
			}
		}
	}
	if fields == nil {
		return nil, errInvalidPlatform
	}
	if len(input.Variables) > maxVariables || len(input.CredentialsFile) > maxCredentials ||
		(input.CredentialsFile != nil && !fields.GetCredentialsFile()) {
		return nil, errPlatformFields
	}
	document := &linkv1.PlatformSecret{Platform: fields.GetPlatform(), CredentialsFile: input.CredentialsFile}
	seen := make(map[string]bool, len(input.Variables))
	for _, variable := range input.Variables {
		name, value := variable.GetName(), variable.GetValue()
		if name == "" || len(name) > maxVariableName || !slices.Contains(fields.GetVariables(), name) || seen[name] ||
			len(value) > maxVariableValue || !utf8.ValidString(value) || strings.ContainsRune(value, 0) {
			return nil, errPlatformFields
		}
		seen[name] = true
		document.Variables = append(document.Variables, &linkv1.SecretVariable{Name: name, Value: value})
	}
	return proto.Marshal(document)
}

// geminiVertexFields lists the settings that Gemini reads for Vertex AI. The client supplies
// the path to a credential file when the owner provides its contents.
func geminiVertexFields() *lgtmv1.PlatformFields {
	return &lgtmv1.PlatformFields{
		Platform: "vertex", Variables: []string{"GOOGLE_CLOUD_PROJECT", "GOOGLE_CLOUD_LOCATION", "GOOGLE_API_KEY"},
		SecretVariables: []string{"GOOGLE_API_KEY"}, CredentialsFile: true,
	}
}

func knownPlatform(platform string) bool {
	return platform == "bedrock" || platform == "vertex" || platform == "foundry"
}

func methodKind(kind string) lgtmv1.SignInKind {
	switch kind {
	case keyKind:
		return lgtmv1.SignInKind_SIGN_IN_KIND_KEY
	case platformKind:
		return lgtmv1.SignInKind_SIGN_IN_KIND_PLATFORM
	default:
		return lgtmv1.SignInKind_SIGN_IN_KIND_SUBSCRIPTION
	}
}

func (s *Service) methodCatalogue() []*lgtmv1.HarnessSignInMethods {
	claude := &lgtmv1.HarnessSignInMethods{Harness: HarnessClaude, Kinds: []lgtmv1.SignInKind{methodKind(subscriptionKind), methodKind(keyKind)}}
	codex := &lgtmv1.HarnessSignInMethods{Harness: HarnessCodex, Kinds: []lgtmv1.SignInKind{methodKind(subscriptionKind), methodKind(keyKind)}}
	for _, fields := range s.platformFields {
		if knownPlatform(fields.GetPlatform()) {
			claude.Platforms = append(claude.Platforms, fields)
		}
	}
	if len(claude.Platforms) != 0 {
		claude.Kinds = append(claude.Kinds, methodKind(platformKind))
	}
	gemini := &lgtmv1.HarnessSignInMethods{
		Harness: HarnessGemini, Kinds: []lgtmv1.SignInKind{methodKind(subscriptionKind), methodKind(keyKind), methodKind(platformKind)},
		Platforms: []*lgtmv1.PlatformFields{geminiVertexFields()},
	}
	cursor := &lgtmv1.HarnessSignInMethods{Harness: HarnessCursor, Kinds: []lgtmv1.SignInKind{methodKind(subscriptionKind), methodKind(keyKind)}}
	return []*lgtmv1.HarnessSignInMethods{claude, codex, gemini, cursor}
}

// WatchSignInMethods sends the methods this build offers. The catalogue is fixed for the lifetime
// of the service, and the watch uses the shared feed to keep its session authorization current.
func (s *Service) WatchSignInMethods(ctx context.Context, _ *connect.Request[lgtmv1.WatchSignInMethodsRequest], stream *connect.ServerStream[lgtmv1.WatchSignInMethodsResponse]) error {
	defer transport.BoundLinkEnd(ctx, transport.SendTimeout)
	verifier, ok := api.SessionVerifier(ctx)
	if !ok {
		return watchError(watch.ErrWatchUnauthorized, false)
	}
	if s.watchShutdown != nil {
		if s.watchShutdown.Err() != nil {
			return watchError(errWatchStopping, false)
		}
		var cancel context.CancelCauseFunc
		ctx, cancel = context.WithCancelCause(ctx)
		defer cancel(nil)
		stop := context.AfterFunc(s.watchShutdown, func() { cancel(errWatchStopping) })
		defer stop()
	}
	if s.follower == nil || s.sessions == nil || s.store == nil {
		return watchError(store.ErrFeedUnavailable, false)
	}
	source := watch.Source[*lgtmv1.HarnessSignInMethods]{
		Topic: "sign_in_methods",
		Authorize: func(ctx context.Context, tx *store.ReadTx) error {
			err := s.sessions.CheckInRead(ctx, tx, verifier)
			if errors.Is(err, auth.ErrNoSession) {
				return watch.ErrWatchUnauthorized
			}
			return err
		},
		Snapshot: func(context.Context, *store.ReadTx) ([]*lgtmv1.HarnessSignInMethods, error) {
			return s.methodCatalogue(), nil
		},
		Load: func(context.Context, *store.ReadTx, string) (*lgtmv1.HarnessSignInMethods, bool, error) {
			return nil, false, nil
		},
	}
	sentSnapshot := false
	err := watch.Serve(ctx, s.store, s.follower, source, func(ctx context.Context, message watch.Message[*lgtmv1.HarnessSignInMethods]) error {
		if message.Snapshot == nil {
			return nil
		}
		response := &lgtmv1.WatchSignInMethodsResponse{
			Change:   &lgtmv1.WatchSignInMethodsResponse_All{All: &lgtmv1.HarnessSignInMethodsList{Harnesses: message.Snapshot.Records}},
			Position: &lgtmv1.FeedPosition{Value: uint64(message.Position)},
		}
		err := transport.Send(ctx, func() error { return stream.Send(response) })
		sentSnapshot = err == nil
		return err
	})
	return watchError(err, sentSnapshot)
}
