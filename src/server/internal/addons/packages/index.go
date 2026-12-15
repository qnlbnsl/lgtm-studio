// Package packages fetches public add-on metadata and verifies declarative
// packages. Downloads never use machine credentials or invoke a Git executable.
package packages

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"
	"unicode"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/internal/addonpkg"
	"google.golang.org/protobuf/proto"
)

const (
	DefaultIndex = "https://raw.githubusercontent.com/qnlbnsl/lgtm-studio-plugins/main/addons.json"
	maxIndex     = 8 << 20
)

type Index struct {
	Schema      int       `json:"schema"`
	Generated   time.Time `json:"generated"`
	Recommended []string  `json:"recommended"`
	Addons      []Entry   `json:"addons"`
	Removed     []Removal `json:"removed,omitempty"`
}
type Removal struct {
	ID     string `json:"id"`
	Level  string `json:"level"`
	Reason string `json:"reason"`
	Since  string `json:"since"`
}
type Entry struct {
	Source    string `json:"source"`
	Tag       string `json:"tag"`
	Commit    string `json:"commit"`
	SHA256    string `json:"sha256"`
	Published string `json:"published"`
	// Keep the exact document for comparison. A protobuf round trip loses
	// distinctions such as an absent versus explicitly empty array.
	ManifestJSON json.RawMessage `json:"manifest"`
	Manifest     *webv1.Manifest `json:"-"`
}

func (e *Entry) UnmarshalJSON(data []byte) error {
	type plain Entry
	var v plain
	if err := json.Unmarshal(data, &v); err != nil {
		return err
	}
	m, err := addonpkg.Parse(v.ManifestJSON)
	if err != nil {
		return err
	}
	v.Manifest = m
	*e = Entry(v)
	return nil
}

func FetchIndex(ctx context.Context, address string) (*Index, error) {
	if address == "off" {
		return nil, nil
	}
	if address == "" {
		address = DefaultIndex
	}
	u, err := url.Parse(address)
	if err != nil || !indexURL(u) {
		return nil, errors.New("use HTTPS or loopback HTTP for the add-on list")
	}
	client := &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) > 3 || !indexURL(req.URL) || (u.Scheme == "https" && req.URL.Scheme != "https") {
			return errors.New("unsafe add-on list redirect")
		}
		return nil
	}}
	raw, err := download(ctx, client, address, maxIndex)
	if err != nil {
		return nil, err
	}
	return ParseIndex(raw)
}

func indexURL(u *url.URL) bool {
	if u.User != nil || u.Hostname() == "" || strings.ContainsFunc(u.Host, unicode.IsSpace) {
		return false
	}
	if u.Scheme == "https" {
		return true
	}
	ip, _ := netip.ParseAddr(u.Hostname())
	return u.Scheme == "http" && (strings.EqualFold(u.Hostname(), "localhost") || ip.Unmap().IsLoopback())
}

func ParseIndex(raw []byte) (*Index, error) {
	if len(raw) > maxIndex {
		return nil, errors.New("addons.json exceeds 8 MiB")
	}
	if err := addonpkg.CheckIndex(raw); err != nil {
		return nil, err
	}
	var index Index
	if err := json.Unmarshal(raw, &index); err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	for _, e := range index.Addons {
		if _, err := repository(e.Source); err != nil {
			return nil, err
		}
		if e.Tag != "v"+e.Manifest.Version {
			return nil, fmt.Errorf("addons.json: The tag %s does not match version %s.", e.Tag, e.Manifest.Version)
		}
		if seen[e.Manifest.Id] {
			return nil, errors.New("addons.json: duplicate add-on id")
		}
		seen[e.Manifest.Id] = true
	}
	for _, id := range index.Recommended {
		if !seen[id] {
			return nil, errors.New("addons.json: recommended add-on is missing")
		}
	}
	for _, r := range index.Removed {
		if !addonpkg.PublicID(r.ID) || seen[r.ID] {
			return nil, errors.New("addons.json: invalid or repeated removal")
		}
		seen[r.ID] = true
	}
	return &index, nil
}

func openDownload(ctx context.Context, client *http.Client, address string) (io.ReadCloser, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, errors.New("invalid add-on download address")
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, errors.New("could not reach the add-on source")
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, fmt.Errorf("add-on source returned HTTP %d", resp.StatusCode)
	}
	return resp.Body, nil
}

func download(ctx context.Context, client *http.Client, address string, limit int64) ([]byte, error) {
	body, err := openDownload(ctx, client, address)
	if err != nil {
		return nil, err
	}
	defer body.Close()
	data, err := io.ReadAll(io.LimitReader(body, limit+1))
	if err != nil {
		return nil, errors.New("could not read the add-on source")
	}
	if int64(len(data)) > limit {
		return nil, errors.New("the add-on source is too large")
	}
	return data, nil
}

func LoadEntry(ctx context.Context, e Entry) (*webv1.Manifest, error) {
	if !commitID.MatchString(e.Commit) || !digestID.MatchString(e.SHA256) || e.Manifest == nil || e.Tag != "v"+e.Manifest.Version {
		return nil, errors.New("invalid add-on list pin")
	}
	return load(ctx, e.Source, e.Commit, e.SHA256, &e)
}

func LoadFolder(ctx context.Context, path string) (*webv1.Manifest, error) {
	return addonpkg.LoadFolder(ctx, path)
}

func CreateTemplate(ctx context.Context, folder, kind, name string) (*webv1.Manifest, error) {
	return addonpkg.CreateTemplate(ctx, folder, kind, name)
}

func Validate(m *webv1.Manifest) error          { return addonpkg.Validate(m) }
func Parse(raw []byte) (*webv1.Manifest, error) { return addonpkg.Parse(raw) }

func equivalent(e *Entry, m *webv1.Manifest, raw []byte) bool {
	if !proto.Equal(m, e.Manifest) {
		return false
	}
	var a, b any
	if json.Unmarshal(e.ManifestJSON, &a) != nil || json.Unmarshal(raw, &b) != nil {
		return false
	}
	left, err1 := json.Marshal(a)
	right, err2 := json.Marshal(b)
	return err1 == nil && err2 == nil && string(left) == string(right)
}
