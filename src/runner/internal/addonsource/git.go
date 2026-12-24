// Package addonsource downloads public add-on lists and packages for the desktop, and checks them.
// Downloads never use machine credentials or invoke a Git executable. The server never imports it.
package addonsource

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
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/Masterminds/semver/v3"
	"github.com/qnlbnsl/lgtm-studio/src/internal/addonpkg"
)

var (
	commitID   = regexp.MustCompile(`^[a-f0-9]{40}$`)
	digestID   = regexp.MustCompile(`^[a-f0-9]{64}$`)
	errArchive = errors.New("invalid or unsafe add-on archive")
)

type repo struct{ tags, archive string }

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

// Package is one checked revision of a public repository.
type Package struct {
	GitLink string `json:"gitLink"`
	// Commit is the exact revision, also for a repository without a release tag.
	Commit string `json:"commit"`
	SHA256 string `json:"sha256"`
	// Manifest is the exact addon.json.
	Manifest string `json:"manifest"`
}

// Load downloads the latest release of a public repository, or its default branch when it has none.
// With a commit and a digest it downloads exactly that revision.
func Load(ctx context.Context, link, commit, digest string) (*Package, error) {
	tags, address, err := addonpkg.Repository(link)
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
	ref := commit
	if ref == "" {
		if ref, version, err = (repo{tags, address}).latest(ctx, client); err != nil {
			return nil, err
		}
	}
	body, err := openDownload(ctx, client, address+ref)
	if err != nil {
		return nil, err
	}
	defer body.Close()
	got, err := readArchive(ctx, body)
	if err != nil {
		return nil, err
	}
	if digest != "" && got.digest != digest {
		return nil, errors.New("the package digest does not match the add-on list")
	}
	if ref == "HEAD" {
		ref = got.commit
	}
	if !commitID.MatchString(ref) || got.commit != "" && got.commit != ref {
		return nil, errors.New("the archive does not name the requested commit")
	}
	m, err := addonpkg.Parse(got.manifest)
	if err != nil {
		return nil, err
	}
	if version != "" && version != m.Version {
		return nil, fmt.Errorf("The tag v%s does not match version %s.", version, m.Version)
	}
	return &Package{GitLink: link, Commit: ref, SHA256: got.digest, Manifest: string(got.manifest)}, nil
}

// Bound both the compressed download and the entire expanded stream,
// including tar headers and padding. No archive is ever extracted to disk.
const archiveLimit = addonpkg.MaxBytes + 5<<20

type contents struct {
	manifest       []byte
	digest, commit string
}

func readArchive(ctx context.Context, data io.Reader) (*contents, error) {
	compressed := &io.LimitedReader{R: data, N: archiveLimit + 1}
	z, err := gzip.NewReader(compressed)
	if err != nil {
		return nil, errArchive
	}
	defer z.Close()
	expanded := &io.LimitedReader{R: z, N: archiveLimit + 1}
	reader := tar.NewReader(expanded)
	var manifest []byte
	var total int64
	var root, commit string
	seen := map[string]bool{}
	parts := map[string]string{}
	for n := 0; ; n++ {
		if err = ctx.Err(); err != nil {
			return nil, err
		}
		h, err := reader.Next()
		if err == io.EOF {
			break
		}
		if err != nil || n >= 2*addonpkg.MaxFiles {
			return nil, errArchive
		}
		// Git starts its archives with the commit in a header that holds no file.
		if h.Typeflag == tar.TypeXGlobalHeader && n == 0 {
			commit = h.PAXRecords["comment"]
			continue
		}
		name := strings.TrimSuffix(h.Name, "/")
		if addonpkg.CheckPath(name) != nil || h.Linkname != "" || (h.Typeflag != tar.TypeDir && h.Typeflag != tar.TypeReg) {
			return nil, errArchive
		}
		prefix, path, nested := strings.Cut(name, "/")
		if root == "" {
			root = prefix
		}
		if prefix != root || (!nested && h.Typeflag != tar.TypeDir) {
			return nil, errArchive
		}
		key := strings.ToLower(name)
		if seen[key] {
			return nil, errArchive
		}
		seen[key] = true
		if h.Typeflag == tar.TypeDir {
			continue
		}
		if strings.HasSuffix(h.Name, "/") || h.Size < 0 || h.Size > addonpkg.MaxBytes-total || len(parts) >= addonpkg.MaxFiles {
			return nil, errArchive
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
				return nil, errArchive
			}
			dst = io.MultiWriter(sum, &b)
		}
		if count, err := io.Copy(dst, reader); err != nil || count != h.Size {
			return nil, errArchive
		}
		if path == "addon.json" {
			manifest = b.Bytes()
		}
		parts[path] = fmt.Sprintf("%s\x00%d\x00%x", path, h.Size, sum.Sum(nil))
	}
	// Git and GNU tar can pad the final record with zero-filled blocks.
	padding, err := io.ReadAll(io.LimitReader(expanded, 65537))
	if err != nil || len(padding) > 65536 || len(bytes.Trim(padding, "\x00")) > 0 || expanded.N <= 0 || compressed.N <= 0 {
		return nil, errArchive
	}
	if manifest == nil {
		return nil, errors.New("the repository must contain addon.json")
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
	return &contents{manifest, fmt.Sprintf("%x", sum.Sum(nil)), commit}, nil
}

// DefaultIndex is the public add-on list.
const DefaultIndex = "https://raw.githubusercontent.com/qnlbnsl/lgtm-studio-plugins/main/addons.json"

// FetchIndex returns the exact public add-on list after checking it.
func FetchIndex(ctx context.Context, address string) ([]byte, error) {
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
	raw, err := download(ctx, client, address, addonpkg.MaxIndex)
	if err != nil {
		return nil, err
	}
	_, err = addonpkg.ParseIndex(raw)
	return raw, err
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
