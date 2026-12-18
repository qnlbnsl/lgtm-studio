package voice

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestCallRequiresAuthenticatedUpgrade(t *testing.T) {
	h := New(nil, nil, nil, t.Context())
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/lgtm.v1.Voice/Call", nil))
	if rr.Code != http.StatusUnauthorized {
		t.Fatal(rr.Code)
	}
	for _, id := range []string{"", "studio-mcp", "thirdparty", "https://untrusted.example"} {
		if _, _, err := provider(id); err == nil {
			t.Errorf("allowed %q", id)
		}
	}
}
