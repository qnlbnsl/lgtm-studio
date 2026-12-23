package app

import (
	"context"
	"encoding/base64"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/link"
)

// signInPutterDouble stands for the link's caller of PutSignIn.
type signInPutterDouble struct {
	puts []*linkv1.PutSignInRequest
}

func (p *signInPutterDouble) PutSignIn(_ context.Context, request *linkv1.PutSignInRequest) (*linkv1.PutSignInResponse, error) {
	p.puts = append(p.puts, request)
	return &linkv1.PutSignInResponse{Revision: 1, Stored: true}, nil
}

// TestSignInAttemptStoreMasksAndStores checks the agent supervisor's store of the sign-in attempts of stage 2,
// part 6 (rules 64, 66 and 74): MaskSignIn makes the link's filter mask a value in every form that
// secretForms makes, PutSignIn reaches the link, and the agent supervisor of a runner with calls beside the
// stream gets the store.
func TestSignInAttemptStoreMasksAndStores(t *testing.T) {
	t.Parallel()
	token := strings.Join([]string{"terminal", "printed", "token"}, "-")
	filter := link.NewCheckedOutgoingFilter(func() ([]string, error) { return nil, nil })
	putter := &signInPutterDouble{}
	store := filteredSignIns{calls: &signInCallerDouble{}, filter: filter, puts: putter}
	store.MaskSignIn(token)
	for _, form := range []string{token, base64.StdEncoding.EncodeToString([]byte(token))} {
		if masked := filter.MaskText("terminal said " + form); strings.Contains(masked, form) {
			t.Errorf("the filter let the form %q of the token through", form)
		}
	}
	request := &linkv1.PutSignInRequest{SignInId: signInAppTestID, Document: &linkv1.PutSignInRequest_ClaudeToken{ClaudeToken: token}}
	if response, err := store.PutSignIn(t.Context(), request); err != nil || !response.GetStored() || len(putter.puts) != 1 || putter.puts[0] != request {
		t.Fatalf("PutSignIn returned %v, %v after %d calls", response, err, len(putter.puts))
	}
	if _, err := (filteredSignIns{filter: filter}).PutSignIn(t.Context(), request); err == nil {
		t.Error("a store without the link's caller stored a sign-in")
	}

	getenv := func(string) string { return "" }
	settings := runnerOptions(&link.RunOptions{Filter: filter, Calls: link.NewCalls()}, Options{Getenv: getenv}, t.TempDir())
	if wired, ok := settings.SignInStore.(filteredSignIns); !ok || wired.filter != filter || wired.puts == nil {
		t.Fatalf("the runner's sign-in store is %T, want the filtered store of the link", settings.SignInStore)
	}
	if settings := runnerOptions(&link.RunOptions{Filter: filter}, Options{Getenv: getenv}, t.TempDir()); settings.SignInStore != nil {
		t.Error("a runner without calls beside the stream gave its runner a sign-in store")
	}
}
