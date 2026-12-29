package toolsets

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"testing/synctest"
	"time"
)

type hangingSource struct{}

func (hangingSource) RoundTrip(request *http.Request) (*http.Response, error) {
	<-request.Context().Done()
	return nil, request.Context().Err()
}

// An installation that hangs ends with a sentence that says so, and a stopped start keeps the reason of
// its own context.
func TestInstallationThatHangsNamesItsLimit(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	synctest.Test(t, func(t *testing.T) {
		engine := Engine{Root: root, client: &http.Client{Transport: hangingSource{}}}
		install := func(ctx context.Context) error {
			return engine.Install(ctx, "node", "26.13.0", func(string) bool { return true }, nil)
		}
		began := time.Now()
		if err := install(t.Context()); !errors.Is(err, errTooSlow) || err.Error() != "the installation did not finish within 10 minutes" {
			t.Errorf("the installation ended with %v", err)
		}
		if took := time.Since(began); took != installTimeout {
			t.Errorf("the installation took %v", took)
		}
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		if err := install(ctx); errors.Is(err, errTooSlow) {
			t.Error("a stopped installation was called too slow")
		}
	})
}
