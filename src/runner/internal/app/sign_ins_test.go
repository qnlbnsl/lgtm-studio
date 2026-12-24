package app

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/registryhome"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/link"
)

// signInCallerDouble stands for the link's caller of GetSignIn.
type signInCallerDouble struct {
	reply *linkv1.GetSignInResponse
	asked []string
}

func (c *signInCallerDouble) GetSignIn(_ context.Context, id string) (*linkv1.GetSignInResponse, error) {
	c.asked = append(c.asked, id)
	if c.reply == nil {
		return nil, errors.New("permission denied")
	}
	return c.reply, nil
}

const signInAppTestID = "4b1e0c55-2d6f-4a8e-9c1d-1f2e3a4b5c6d"

// TestFetchedSignInIsMaskedFirst checks rules 32 and 74 of stage 2, part 6: the output filter masks
// a token that the runner fetched, in every form that secretForms makes, before the agent supervisor holds it.
func TestFetchedSignInIsMaskedFirst(t *testing.T) {
	t.Parallel()
	token := strings.Join([]string{"planted", "server", "token"}, "-")
	filter := link.NewCheckedOutgoingFilter(func() ([]string, error) { return nil, nil })
	if !strings.Contains(filter.MaskText("before "+token), token) {
		t.Fatal("the filter masked the token before it was fetched, so this test's premise changed")
	}
	caller := &signInCallerDouble{reply: &linkv1.GetSignInResponse{Revision: 3, Material: &linkv1.GetSignInResponse_ClaudeToken{ClaudeToken: token}}}
	fetcher := filteredSignIns{calls: caller, filter: filter}
	response, err := fetcher.GetSignIn(t.Context(), signInAppTestID)
	if err != nil || response.GetClaudeToken() != token {
		t.Fatalf("the fetch returned %v, %v", response, err)
	}
	if len(caller.asked) != 1 || caller.asked[0] != signInAppTestID {
		t.Fatalf("the link was asked for %v", caller.asked)
	}
	for _, form := range []string{token, base64.StdEncoding.EncodeToString([]byte(token)), base64.RawURLEncoding.EncodeToString([]byte(token))} {
		if masked := filter.MaskText("agent said " + form); strings.Contains(masked, form) {
			t.Errorf("the filter let the form %q of the fetched token through", form)
		}
	}
	if !filter.ContainsSecret(token) {
		t.Error("the filter's list, which the keepers receive, lacks the fetched token")
	}

	refused := filteredSignIns{calls: &signInCallerDouble{}, filter: filter}
	if _, err := refused.GetSignIn(t.Context(), signInAppTestID); err == nil {
		t.Error("a refused fetch returned no error")
	}
	session := filteredSignIns{calls: &signInCallerDouble{reply: &linkv1.GetSignInResponse{
		Material: &linkv1.GetSignInResponse_SessionDocument{SessionDocument: []byte(`{"tokens":{}}`)},
	}}, filter: filter}
	if response, err := session.GetSignIn(t.Context(), signInAppTestID); err == nil || response != nil {
		t.Error("a session document, which no filter rule of sprint A masks, reached the runner")
	}
}

// TestRunnerGetsTheSignInCaller checks that the agent supervisor of a runner with calls beside the stream
// fetches its sign-ins through the filter.
func TestRunnerGetsTheSignInCaller(t *testing.T) {
	t.Parallel()
	filter := link.NewCheckedOutgoingFilter(func() ([]string, error) { return nil, nil })
	getenv := func(string) string { return "" }
	settings := runnerOptions(&link.RunOptions{Filter: filter, Calls: link.NewCalls()}, Options{Getenv: getenv}, t.TempDir())
	fetcher, ok := settings.SignIns.(filteredSignIns)
	if !ok || fetcher.filter != filter || fetcher.calls == nil {
		t.Fatalf("the runner's sign-in caller is %T, want the filtered caller of the link", settings.SignIns)
	}
	if settings := runnerOptions(&link.RunOptions{Filter: filter}, Options{Getenv: getenv}, t.TempDir()); settings.SignIns != nil {
		t.Error("a runner without calls beside the stream gave its runner a sign-in caller")
	}
}

func TestClaudeModelHistoryIsNotRegisteredAsACredential(t *testing.T) {
	t.Parallel()
	doc := registryhome.Document{Agent: "claude-acp", Files: map[string][]byte{
		registryhome.ClaudeProfile: []byte(`{"claudeAiOauth":{"accessToken":"secret-access","refreshToken":"secret-refresh","expiresAt":1,"REFRESHTOKEN":"secret-refresh","scopes":["user:inference"]}}`),
		".claude.json":             []byte(`{"model":"claude-opus-5-5"}`),
		".claude/cache/marker":     []byte("5"),
	}}
	for _, renew := range []bool{false, true} {
		body, ok := doc.ClaudeDelivery(renew)
		if !ok {
			t.Fatal("delivery refused")
		}
		filter := link.NewCheckedOutgoingFilter(func() ([]string, error) { return nil, nil })
		caller := &signInCallerDouble{reply: &linkv1.GetSignInResponse{Revision: 1, Material: &linkv1.GetSignInResponse_SessionDocument{SessionDocument: body}}}
		fetcher := filteredSignIns{calls: caller, filter: filter}
		if _, err := fetcher.GetSignIn(t.Context(), signInAppTestID); err != nil {
			t.Fatal(err)
		}
		saved, _ := registryhome.Decode(body)
		var profile struct {
			OAuth map[string]any `json:"claudeAiOauth"`
		}
		if json.Unmarshal(saved.Files[registryhome.ClaudeProfile], &profile) != nil || profile.OAuth["scopes"] == nil || (profile.OAuth["refreshToken"] != nil) != renew || profile.OAuth["REFRESHTOKEN"] != nil {
			t.Fatal("incorrect grant boundary")
		}
		if !filter.ContainsSecret("secret-access") || filter.ContainsSecret("secret-refresh") != renew || filter.ContainsSecret("claude-opus-5-5") || filter.ContainsSecret("medium") || filter.ContainsSecret("auto") {
			t.Fatal("access material or model was classified incorrectly")
		}
	}
}
