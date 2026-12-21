package mockups

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
)

func TestScreenRelativeStyles(t *testing.T) {
	t.Parallel()
	for _, test := range []struct{ asset, want string }{
		{"../theme.css", "design/screens/project/theme.css"},
		{"../assets/app.css", "design/screens/project/assets/app.css"},
		{"script.js", "design/screens/project/inbox/script.js"},
		{"../other.html", ""}, {"../other.js", ""}, {"../assets/other.js", ""}, {"../private/theme.css", ""}, {"../../secret.css", ""}, {"../assets/../.git/secret.css", ""},
	} {
		readPath := ""
		h, suffix := mockPage("design/screens/project/inbox/index.html", func(_ context.Context, name string) ([]byte, error) {
			readPath = name
			return []byte("body{}"), nil
		})
		base, _ := url.Parse("http://example.invalid/key/" + suffix)
		asset, err := base.Parse(test.asset)
		if err != nil {
			t.Fatal(err)
		}
		w := httptest.NewRecorder()
		http.StripPrefix("/key", h).ServeHTTP(w, httptest.NewRequest(http.MethodGet, asset.String(), nil))
		if readPath != test.want || (test.want == "") != (w.Code == http.StatusNotFound) {
			t.Errorf("%s: got %d and %q", test.asset, w.Code, readPath)
		}
	}
}
