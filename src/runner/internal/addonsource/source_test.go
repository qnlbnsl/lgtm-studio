package addonsource

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/qnlbnsl/lgtm-studio/src/internal/addonpkg"
	plugintemplates "github.com/qnlbnsl/lgtm-studio/third_party/lgtm-studio-plugins"
)

// Computed independently from the five files in templates/widget. These
// include the hidden workflow and are archived in reverse order below.
const (
	widgetDigest = "a6d33715e4c3ce56420cace40c36ac98251a318f4462401e6a96abbea5063bea"
	revision     = "1234567890123456789012345678901234567890"
	source       = "https://github.com/example/widget"
)

func widget(t *testing.T) []byte {
	t.Helper()
	data, err := plugintemplates.Files.ReadFile("templates/widget/addon.json")
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func index(t *testing.T) []byte {
	t.Helper()
	return fmt.Appendf(nil, `{"schema":1,"generated":"2026-12-14T00:00:00Z","recommended":["my-widget"],"addons":[{"source":%q,"tag":"v0.1.0","commit":%q,"sha256":%q,"published":"2026-12-14","manifest":%s}],"removed":[{"id":"old-widget","level":"critical","reason":"obsolete","since":"2026-12-01"}]}`, source, revision, widgetDigest, widget(t))
}

func TestFetchIndex(t *testing.T) {
	t.Parallel()
	raw := index(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ok":
			w.Write(raw)
		case "/redirect":
			http.Redirect(w, r, "/ok", http.StatusTemporaryRedirect)
		case "/loop":
			http.Redirect(w, r, "/loop", http.StatusTemporaryRedirect)
		case "/unsafe":
			http.Redirect(w, r, "http://example.com", http.StatusTemporaryRedirect)
		default:
			http.Error(w, "not found", http.StatusNotFound)
		}
	}))
	defer server.Close()
	if got, err := FetchIndex(t.Context(), server.URL+"/redirect"); err != nil || !bytes.Equal(got, raw) {
		t.Fatal(got, err)
	}
	for _, bad := range []string{"http://example.org", "https://user:pass@example.org", "file:///addon.json", server.URL + "/loop", server.URL + "/unsafe", server.URL + "/missing"} {
		if _, err := FetchIndex(t.Context(), bad); err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
}

func archive(t *testing.T, extra *tar.Header) []byte {
	t.Helper()
	var data bytes.Buffer
	z := gzip.NewWriter(&data)
	w := tar.NewWriter(z)
	// Git forges start every archive with the commit in a global header.
	if err := w.WriteHeader(&tar.Header{Typeflag: tar.TypeXGlobalHeader, Name: "pax_global_header", PAXRecords: map[string]string{"comment": revision}}); err != nil {
		t.Fatal(err)
	}
	var paths []string
	err := fs.WalkDir(plugintemplates.Files, "templates/widget", func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			paths = append(paths, p)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	for i := len(paths) - 1; i >= 0; i-- {
		p := paths[i]
		b, err := plugintemplates.Files.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		h := tar.Header{Name: "repo-commit/" + strings.TrimPrefix(p, "templates/widget/"), Mode: 0600, Size: int64(len(b))}
		if err = w.WriteHeader(&h); err != nil {
			t.Fatal(err)
		}
		if _, err = w.Write(b); err != nil {
			t.Fatal(err)
		}
	}
	if extra != nil {
		if err = w.WriteHeader(extra); err != nil {
			t.Fatal(err)
		}
	}
	if err = w.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err = z.Write(make([]byte, 4096)); err != nil {
		t.Fatal(err)
	}
	if err = z.Close(); err != nil {
		t.Fatal(err)
	}
	return data.Bytes()
}

func TestArchive(t *testing.T) {
	t.Parallel()
	data := archive(t, nil)
	got, err := readArchive(t.Context(), bytes.NewReader(data))
	if err != nil || !bytes.Equal(got.manifest, widget(t)) || got.digest != widgetDigest || got.commit != revision {
		t.Fatal(got, err)
	}
	for _, h := range []*tar.Header{
		{Name: "repo-commit/../evil"},
		{Typeflag: tar.TypeXGlobalHeader, PAXRecords: map[string]string{"comment": revision}},
		{Name: "repo-commit/Addon.json"},
		{Name: "repo-commit/addon.json"},
		{Name: "other/addon.json"},
		{Name: "repo-commit/link", Typeflag: tar.TypeSymlink, Linkname: "addon.json"},
		{Name: "repo-commit/link", Typeflag: tar.TypeLink, Linkname: "addon.json"},
	} {
		if _, err = readArchive(t.Context(), bytes.NewReader(archive(t, h))); err == nil {
			t.Errorf("accepted %s", h.Name)
		}
	}
	if _, err = readArchive(t.Context(), bytes.NewReader(data[:len(data)-2])); err == nil {
		t.Fatal("accepted truncated archive")
	}
}

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestPublicGit(t *testing.T) {
	// Serial. The test replaces the default HTTP transport.
	for _, link := range []string{"file:///tmp", "ssh://git@github.com/a/b", source + "/../x", source + "?token=foo", "https://github.com.example.org/a/b", "https://user@github.com/a/b", "https://gitlab.com/a/%2e%2e/b"} {
		if _, _, err := addonpkg.Repository(link); err == nil {
			t.Errorf("accepted %s", link)
		}
	}
	data := archive(t, nil)
	original := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = original })
	var calls int
	http.DefaultTransport = transport(func(r *http.Request) (*http.Response, error) {
		calls++
		var body []byte
		switch r.URL.String() {
		case "https://api.github.com/repos/example/widget/tags?per_page=100&page=1":
			body = fmt.Appendf(nil, `[{"name":"v0.0.1","commit":{"sha":%q}},{"name":"foo"},{"name":"v0.1.0","commit":{"sha":%q}}]`, strings.Repeat("a", 40), revision)
		case "https://gitlab.com/api/v4/projects/group%2Fexample%2Fwidget/repository/tags?per_page=100&page=1":
			body = []byte(`[]`)
		case "https://codeload.github.com/example/widget/tar.gz/" + revision, "https://gitlab.com/api/v4/projects/group%2Fexample%2Fwidget/repository/archive.tar.gz?sha=HEAD":
			body = data
		default:
			t.Fatalf("unexpected URL %s", r.URL)
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(body))}, nil
	})
	for _, link := range []string{source + ".git", "https://gitlab.com/group/example/widget"} {
		got, err := Load(t.Context(), link, "", "")
		if err != nil || got.GitLink != link || got.Commit != revision || got.SHA256 != widgetDigest || got.Manifest != string(widget(t)) {
			t.Fatal(got, err)
		}
	}
	calls = 0
	if _, err := Load(t.Context(), source, revision, widgetDigest); err != nil || calls != 1 {
		t.Fatal(calls, err)
	}
	if _, err := Load(t.Context(), source, revision, strings.Repeat("a", 64)); err == nil {
		t.Fatal("accepted mismatched digest")
	}
}
