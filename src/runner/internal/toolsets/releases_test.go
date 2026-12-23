package toolsets

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestJavaReleaseLookup(t *testing.T) {
	t.Parallel()
	for _, scenario := range []struct {
		name, os, apiOS    string
		status, unfiltered int
		want               error
	}{
		{"macOS release", "darwin", "mac", 200, 0, nil},
		{"Linux release", "linux", "linux", 200, 0, nil},
		{"no platform build", "linux", "linux", 404, 200, errNoRelease},
		{"route lookup failed", "linux", "linux", 404, 404, errSourceNotFound},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			t.Parallel()
			sum := strings.Repeat("a", 64)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				q := r.URL.Query()
				if r.URL.Path != "/v3/assets/feature_releases/21/ga" || q.Get("sort_method") != "DEFAULT" ||
					q.Get("sort_order") != "DESC" {
					t.Errorf("unexpected Java lookup %s", r.URL)
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				if q.Get("page_size") == "1" && scenario.unfiltered != 0 && q.Get("os") == "" && q.Get("architecture") == "" {
					if scenario.unfiltered == 200 {
						fmt.Fprint(w, `[{"release_name":"jdk-21.0.5+11","binaries":[{"architecture":"x64","os":"linux"}]}]`)
					} else {
						http.NotFound(w, r)
					}
					return
				}
				if q.Get("os") != scenario.apiOS || q.Get("architecture") != "aarch64" {
					t.Errorf("unexpected Java lookup %s", r.URL)
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				switch scenario.status {
				case 200:
					fmt.Fprintf(w, `[{"release_name":"jdk-21.0.5+11","version_data":{"major":21,"minor":0,"security":5,"build":11,"openjdk_version":"21.0.5+11"},"binaries":[{"architecture":"aarch64","os":%q,"image_type":"jdk","package":{"name":"temurin.tar.gz","link":"http://127.0.0.1/temurin.tar.gz","checksum":%q}}]}]`, scenario.apiOS, sum)
				default:
					w.WriteHeader(scenario.status)
				}
			}))
			defer server.Close()
			f := fetcher{ctx: t.Context(), client: server.Client(), redirect: func(s string) string {
				return strings.Replace(s, "https://api.adoptium.net", server.URL, 1)
			}}
			got, err := javaIndex(&f, platform{scenario.os, "arm64"}, request{
				exact: "21.0.5", matches: func(v string) bool { return v == "21.0.5" },
			})
			if !errors.Is(err, scenario.want) {
				t.Fatalf("lookup returned %v, want %v", err, scenario.want)
			}
			if err == nil && (got.version != "21.0.5" || got.asset.checksum != "sha256:"+sum || assetName(got.asset.url) != "temurin.tar.gz") {
				t.Fatalf("wrong release: %+v", got)
			}
		})
	}
}

func TestDenoSelectsVerifiablePlatformArchive(t *testing.T) {
	t.Parallel()
	const filename = "deno-aarch64-apple-darwin.zip"
	sum := strings.Repeat("b", 64)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/denoland/deno/releases":
			fmt.Fprintf(w, `[
				{"tag_name":"v2.4.0","assets":[{"name":"deno-aarch64-unknown-linux-gnu.zip","state":"uploaded","digest":"sha256:%[1]s","browser_download_url":"http://127.0.0.1/linux.zip"}]},
				{"tag_name":"v2.3.0","assets":[{"name":"%[2]s","state":"uploaded","digest":"sha256:invalid","browser_download_url":"http://127.0.0.1/%[2]s"}]},
				{"tag_name":"v2.1.0","assets":[{"name":"%[2]s","state":"uploaded","digest":"sha256:%[1]s","browser_download_url":"http://127.0.0.1/%[2]s"}]},
				{"tag_name":"v2.0.0","assets":[{"name":"%[2]s","state":"uploaded","digest":null,"browser_download_url":"http://127.0.0.1/%[2]s"}]}
			]`, sum, filename)
		case "/repos/denoland/deno/releases/tags/v2.0.0":
			fmt.Fprintf(w, `{"tag_name":"v2.0.0","assets":[
				{"name":%q,"state":"uploaded","digest":null,"browser_download_url":"http://127.0.0.1/deno.zip"},
				{"name":"deno-aarch64-apple-darwin.sha256sum","state":"uploaded","browser_download_url":"http://127.0.0.1/executable.sha256sum"}
			]}`, filename)
		case "/repos/denoland/deno/releases/tags/v2.2.0":
			fmt.Fprintf(w, `{"tag_name":"v2.2.0","assets":[
				{"name":%[1]q,"state":"uploaded","digest":null,"browser_download_url":"http://127.0.0.1/%[1]s"},
				{"name":"%[1]s.sha256sum","state":"uploaded","browser_download_url":"http://127.0.0.1/%[1]s.sha256sum"}
			]}`, filename)
		case "/" + filename + ".sha256sum":
			fmt.Fprintf(w, "%s  %s\n", sum, filename)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	f := fetcher{ctx: t.Context(), client: server.Client(), redirect: func(s string) string {
		if strings.HasPrefix(s, "https://api.github.com") {
			return strings.Replace(s, "https://api.github.com", server.URL, 1)
		}
		return strings.Replace(s, "http://127.0.0.1", server.URL, 1)
	}}
	p := platform{"darwin", "arm64"}
	match := func(v string) bool { return strings.HasPrefix(v, "2.") }
	got, err := denoIndex(&f, p, request{matches: match})
	if err != nil || got.version != "2.1.0" || got.asset.checksum != "sha256:"+sum {
		t.Fatalf("ranged lookup returned %+v: %v", got, err)
	}
	if _, err := denoIndex(&f, p, request{exact: "2.0.0", matches: match}); err == nil ||
		!strings.Contains(err.Error(), "2.0.0") || !strings.Contains(err.Error(), "checksum") {
		t.Fatalf("exact lookup for an unverifiable archive returned %v", err)
	}
	got, err = denoIndex(&f, p, request{exact: "2.2.0", matches: match})
	if err != nil || got.version != "2.2.0" || got.asset.checksum != "sha256:"+sum {
		t.Fatalf("archive sidecar lookup returned %+v: %v", got, err)
	}
}
