package packages

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/Masterminds/semver/v3"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/internal/addonpkg"
)

var (
	commitID   = regexp.MustCompile(`^[a-f0-9]{40}$`)
	digestID   = regexp.MustCompile(`^[a-f0-9]{64}$`)
	component  = regexp.MustCompile(`^[A-Za-z0-9_-][A-Za-z0-9._-]*$`)
	errSource  = errors.New("use a public HTTPS repository link on github.com or gitlab.com")
	errArchive = errors.New("invalid or unsafe add-on archive")
)

type repo struct{ tags, archive string }

// Resolve only known forge endpoints. Never pass an untrusted host or a URL
// supplied by an index/tag response to an HTTP runner or a command.
func repository(link string) (repo, error) {
	u, err := url.Parse(link)
	if err != nil || len(link) > 2048 || u.Scheme != "https" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.RawPath != "" {
		return repo{}, errSource
	}
	slug := strings.TrimSuffix(strings.TrimSuffix(strings.TrimPrefix(u.Path, "/"), "/"), ".git")
	parts := strings.Split(slug, "/")
	if len(parts) < 2 {
		return repo{}, errSource
	}
	for _, part := range parts {
		if !component.MatchString(part) {
			return repo{}, errSource
		}
	}
	switch u.Host {
	case "github.com":
		if len(parts) != 2 {
			return repo{}, errSource
		}
		return repo{"https://api.github.com/repos/" + slug + "/tags", "https://codeload.github.com/" + slug + "/tar.gz/"}, nil
	case "gitlab.com":
		base := "https://gitlab.com/api/v4/projects/" + url.PathEscape(slug) + "/repository/"
		return repo{base + "tags", base + "archive.tar.gz?sha="}, nil
	}
	return repo{}, errSource
}

type tag struct {
	Name   string
	Commit struct{ SHA, ID string }
}

func (r repo) latest(ctx context.Context, client *http.Client) (string, string, error) {
	var newest *semver.Version
	ref := "HEAD"
	for page := 1; page <= 10; page++ {
		data, err := download(ctx, client, fmt.Sprintf("%s?per_page=100&page=%d", r.tags, page), 2<<20)
		if err != nil {
			return "", "", err
		}
		var tags []tag
		if err = json.Unmarshal(data, &tags); err != nil {
			return "", "", errors.New("could not read Git tags")
		}
		for _, t := range tags {
			if !strings.HasPrefix(t.Name, "v") {
				continue
			}
			v, err := semver.StrictNewVersion(t.Name[1:])
			if err != nil || (newest != nil && !v.GreaterThan(newest)) {
				continue
			}
			id := t.Commit.SHA
			if id == "" {
				id = t.Commit.ID
			}
			if !commitID.MatchString(id) {
				return "", "", errors.New("Git tag has no valid commit")
			}
			newest, ref = v, id
		}
		if len(tags) < 100 {
			if newest == nil {
				return ref, "", nil
			}
			return ref, newest.Original(), nil
		}
	}
	return "", "", errors.New("too many tags to find the latest add-on release")
}

// LoadGit resolves a direct Git link or verifies an explicit commit and digest.
func LoadGit(ctx context.Context, link, commit, digest string) (*webv1.Manifest, error) {
	return load(ctx, link, commit, digest, nil)
}

func load(ctx context.Context, link, commit, digest string, entry *Entry) (*webv1.Manifest, error) {
	r, err := repository(link)
	if err != nil {
		return nil, err
	}
	if (commit != "" && !commitID.MatchString(commit)) || (digest != "" && !digestID.MatchString(digest)) {
		return nil, errors.New("invalid add-on commit or digest")
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	var version string
	if commit == "" {
		if commit, version, err = r.latest(ctx, client); err != nil {
			return nil, err
		}
	}
	archive, err := openDownload(ctx, client, r.archive+commit)
	if err != nil {
		return nil, err
	}
	defer archive.Close()
	raw, got, err := readArchive(ctx, archive)
	if err != nil {
		return nil, err
	}
	if digest != "" && got != digest {
		return nil, errors.New("the package digest does not match the add-on list")
	}
	m, err := addonpkg.Parse(raw)
	if err != nil {
		return nil, err
	}
	if version != "" && version != m.Version {
		return nil, fmt.Errorf("The tag v%s does not match version %s.", version, m.Version)
	}
	if entry != nil && !equivalent(entry, m, raw) {
		return nil, errors.New("addon.json does not match the add-on list")
	}
	return m, nil
}

// Bound both the compressed download and the entire expanded stream,
// including tar headers and padding. No archive is ever extracted to disk.
const archiveLimit = addonpkg.MaxBytes + 5<<20

func readArchive(ctx context.Context, data io.Reader) ([]byte, string, error) {
	compressed := &io.LimitedReader{R: data, N: archiveLimit + 1}
	z, err := gzip.NewReader(compressed)
	if err != nil {
		return nil, "", errArchive
	}
	defer z.Close()
	expanded := &io.LimitedReader{R: z, N: archiveLimit + 1}
	reader := tar.NewReader(expanded)
	var manifest []byte
	var total int64
	var root string
	seen := map[string]bool{}
	parts := map[string]string{}
	for n := 0; ; n++ {
		if err = ctx.Err(); err != nil {
			return nil, "", err
		}
		h, err := reader.Next()
		if err == io.EOF {
			break
		}
		if err != nil || n >= 2*addonpkg.MaxFiles {
			return nil, "", errArchive
		}
		name := strings.TrimSuffix(h.Name, "/")
		if addonpkg.CheckPath(name) != nil || h.Linkname != "" || (h.Typeflag != tar.TypeDir && h.Typeflag != tar.TypeReg) {
			return nil, "", errArchive
		}
		prefix, path, nested := strings.Cut(name, "/")
		if root == "" {
			root = prefix
		}
		if prefix != root || (!nested && h.Typeflag != tar.TypeDir) {
			return nil, "", errArchive
		}
		key := strings.ToLower(name)
		if seen[key] {
			return nil, "", errArchive
		}
		seen[key] = true
		if h.Typeflag == tar.TypeDir {
			continue
		}
		if strings.HasSuffix(h.Name, "/") || h.Size < 0 || h.Size > addonpkg.MaxBytes-total || len(parts) >= addonpkg.MaxFiles {
			return nil, "", errArchive
		}
		total += h.Size
		if strings.HasPrefix(path, ".git/") {
			continue
		}
		sum := sha256.New()
		var dst io.Writer = sum
		var b bytes.Buffer
		if path == "addon.json" {
			if h.Size > addonpkg.MaxManifest {
				return nil, "", errArchive
			}
			dst = io.MultiWriter(sum, &b)
		}
		if count, err := io.Copy(dst, reader); err != nil || count != h.Size {
			return nil, "", errArchive
		}
		if path == "addon.json" {
			manifest = b.Bytes()
		}
		parts[path] = fmt.Sprintf("%s\x00%d\x00%x", path, h.Size, sum.Sum(nil))
	}
	// Git and GNU tar can pad the final record with zero-filled blocks.
	padding, err := io.ReadAll(io.LimitReader(expanded, 65537))
	if err != nil || len(padding) > 65536 || len(bytes.Trim(padding, "\x00")) > 0 || expanded.N <= 0 || compressed.N <= 0 {
		return nil, "", errArchive
	}
	if manifest == nil {
		return nil, "", errors.New("the repository must contain addon.json")
	}
	paths := make([]string, 0, len(parts))
	for path := range parts {
		paths = append(paths, path)
	}
	slices.Sort(paths)
	sum := sha256.New()
	for _, path := range paths {
		io.WriteString(sum, parts[path])
	}
	return manifest, fmt.Sprintf("%x", sum.Sum(nil)), nil
}
