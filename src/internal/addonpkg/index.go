package addonpkg

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// MaxIndex bounds the public add-on list.
const MaxIndex = 8 << 20

var (
	component = regexp.MustCompile(`^[A-Za-z0-9_-][A-Za-z0-9._-]*$`)
	errSource = errors.New("use a public HTTPS repository link on github.com or gitlab.com")
)

// Repository returns the addresses that list the tags and hold the archive of a public repository.
// Resolve only known forge endpoints. Never pass an untrusted host or a URL
// supplied by an index/tag response to an HTTP runner or a command.
func Repository(link string) (tags, archive string, err error) {
	u, err := url.Parse(link)
	if err != nil || len(link) > 2048 || u.Scheme != "https" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.RawPath != "" {
		return "", "", errSource
	}
	slug := strings.TrimSuffix(strings.TrimSuffix(strings.TrimPrefix(u.Path, "/"), "/"), ".git")
	parts := strings.Split(slug, "/")
	if len(parts) < 2 {
		return "", "", errSource
	}
	for _, part := range parts {
		if !component.MatchString(part) {
			return "", "", errSource
		}
	}
	switch u.Host {
	case "github.com":
		if len(parts) != 2 {
			return "", "", errSource
		}
		return "https://api.github.com/repos/" + slug + "/tags", "https://codeload.github.com/" + slug + "/tar.gz/", nil
	case "gitlab.com":
		base := "https://gitlab.com/api/v4/projects/" + url.PathEscape(slug) + "/repository/"
		return base + "tags", base + "archive.tar.gz?sha=", nil
	}
	return "", "", errSource
}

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
	m, err := Parse(v.ManifestJSON)
	if err != nil {
		return err
	}
	v.Manifest = m
	*e = Entry(v)
	return nil
}

func ParseIndex(raw []byte) (*Index, error) {
	if len(raw) > MaxIndex {
		return nil, errors.New("addons.json exceeds 8 MiB")
	}
	if err := CheckIndex(raw); err != nil {
		return nil, err
	}
	var index Index
	if err := json.Unmarshal(raw, &index); err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	for _, e := range index.Addons {
		if _, _, err := Repository(e.Source); err != nil {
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
		if !PublicID(r.ID) || seen[r.ID] {
			return nil, errors.New("addons.json: invalid or repeated removal")
		}
		seen[r.ID] = true
	}
	return &index, nil
}

// Equivalent reports whether two add-on documents say the same. A protobuf round trip loses
// distinctions such as an absent versus explicitly empty array, so it compares the documents.
func Equivalent(listed, raw []byte) bool {
	var a, b any
	if json.Unmarshal(listed, &a) != nil || json.Unmarshal(raw, &b) != nil {
		return false
	}
	left, err1 := json.Marshal(a)
	right, err2 := json.Marshal(b)
	return err1 == nil && err2 == nil && string(left) == string(right)
}
