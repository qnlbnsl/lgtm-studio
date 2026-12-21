package display

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
)

// A page over plain HTTP on the local network gets a plain frame at its own host, on the plain port
// that the stack's web server keeps for the display port, so that a second computer reaches it
// (owner's decision of 2026-12-06). An HTTPS page and a request without a page origin keep the
// address of the public setting.
func TestAPlainPageGetsAPlainFrameAtItsOwnHost(t *testing.T) {
	t.Parallel()
	page := func(origin string) func(context.Context) (string, bool) {
		return func(context.Context) (string, bool) { return origin, origin != "" }
	}
	public := func(context.Context) (string, error) { return "https://studio.example.net", nil }
	for _, tc := range []struct {
		name    string
		options Options
		// want is the frame's address without its key; PORT stands for the display port that opened.
		want   string
		secure bool
	}{
		{name: "stack, page on the network",
			options: Options{HTTPS: true, PlainPorts: []int{8810, 8811}, PageOrigin: page("http://studio.example.test:8787")},
			want:    "http://studio.example.test:8811/"},
		{name: "stack, page on loopback",
			options: Options{HTTPS: true, PlainPorts: []int{8810, 8811}, PageOrigin: page("http://127.0.0.1:8787")},
			want:    "http://127.0.0.1:8811/"},
		{name: "stack, page over HTTPS",
			options: Options{HTTPS: true, PlainPorts: []int{8810, 8811}, PageOrigin: page("")},
			want:    "https://studio.example.net:PORT/", secure: true},
		{name: "stack without plain ports",
			options: Options{HTTPS: true, PageOrigin: page("http://studio.example.test:8787")},
			want:    "https://studio.example.net:PORT/", secure: true},
		{name: "standalone server, page on the network",
			options: Options{PageOrigin: page("http://192.0.2.10:8787")},
			want:    "http://192.0.2.10:PORT/"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			options := tc.options
			options.Ports, options.BindHost, options.Address = []int{0, 0}, "127.0.0.1", public
			l := New(options)
			t.Cleanup(l.Close)
			// The first display port is busy, so the frame takes the second and its plain port.
			first, err := l.Open(t.Context(), Spec{Kind: KindPage, Owner: "first", Handler: new(seen).handler(nil)})
			if err != nil {
				t.Fatal(err)
			}
			frame, err := l.Open(t.Context(), Spec{Kind: KindPage, Owner: "second", Handler: new(seen).handler(nil)})
			if err != nil {
				t.Fatal(err)
			}
			address, err := url.Parse(frame.URL)
			if err != nil || first.Port == frame.Port {
				t.Fatalf("The frames were %v and %v, with error %v.", first, frame, err)
			}
			want := strings.Replace(tc.want, "PORT", strconv.Itoa(frame.Port), 1)
			key := address.Query().Get(keyParameter)
			address.RawQuery = ""
			if address.String() != want || key == "" {
				t.Fatalf("The frame's address was %s, want %s with a key.", frame.URL, want)
			}

			// The frame's cookie is secure exactly when its address is https.
			res, _ := get(t, "http://127.0.0.1:"+strconv.Itoa(frame.Port)+"/?"+keyParameter+"="+key, nil)
			cookies := res.Cookies()
			if res.StatusCode != http.StatusOK || len(cookies) != 1 || cookies[0].Secure != tc.secure {
				t.Fatalf("The frame answered %d with the cookies %v, want one with Secure %v.", res.StatusCode, cookies, tc.secure)
			}
		})
	}
}

// With a plain public address saved, a frame opened from the stack's HTTPS page on loopback stays
// at that page's host and on the HTTPS display port, which is published only on loopback.
func TestAnHTTPSLoopbackPageKeepsItsHostWithAPlainPublicAddress(t *testing.T) {
	t.Parallel()
	page := func(origin string) func(context.Context) (string, bool) {
		return func(context.Context) (string, bool) { return origin, origin != "" }
	}
	for _, tc := range []struct{ name, loopback, want string }{
		{"HTTPS page on 127.0.0.1", "https://127.0.0.1:8791", "https://127.0.0.1:PORT/"},
		{"HTTPS page on localhost", "https://localhost:8791", "https://localhost:PORT/"},
		{"HTTPS page elsewhere", "https://studio.example.test:8791", "https://studio.example.test:PORT/"},
		{"no page", "", "https://studio.example.test:PORT/"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			l := New(Options{
				Ports: []int{0}, BindHost: "127.0.0.1", HTTPS: true, PlainPorts: []int{8830},
				Address:    func(context.Context) (string, error) { return "http://studio.example.test:8790", nil },
				PageOrigin: page(""), LoopbackPageOrigin: page(tc.loopback),
			})
			t.Cleanup(l.Close)
			frame, err := l.Open(t.Context(), Spec{Kind: KindPage, Owner: "page", Handler: new(seen).handler(nil)})
			if err != nil {
				t.Fatal(err)
			}
			address, err := url.Parse(frame.URL)
			if err != nil {
				t.Fatal(err)
			}
			key := address.Query().Get(keyParameter)
			address.RawQuery = ""
			if want := strings.Replace(tc.want, "PORT", strconv.Itoa(frame.Port), 1); address.String() != want || key == "" {
				t.Fatalf("The frame's address was %s, want %s with a key.", frame.URL, want)
			}
		})
	}
}
