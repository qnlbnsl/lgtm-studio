package connections

import (
	"context"
	"crypto/sha1" // Git's object format, not an authentication decision.
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"path"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"connectrpc.com/connect"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

type change struct {
	SHA      string `json:"sha"`
	Filename string `json:"filename"`
	Status   string `json:"status"`
	Patch    string `json:"patch"`
}
type reviewFile struct {
	change
	Source *string `json:"head_source,omitempty"`
}

// This is a temporary sparse checkout of changed blobs. It stays in memory and
// no branch path ever becomes a local path. Hooks, configuration, links, binary
// files and instructions in the tree cannot run. Only inert text is shared with
// the existing global chat sandbox. Never give that chat a GitHub credential.
const (
	reviewBudget    = 28 << 10
	reviewBlobLimit = 12
)

var secretFile = regexp.MustCompile(`(?i)(^|/)(\.git|\.env([.-].*)?|\.npmrc|\.netrc|\.pypirc|\.aws|\.ssh|\.gnupg|id_(rsa|ed25519|ecdsa)|credentials(\..*)?|.*\.(pem|key|p12|pfx|jks))($|/)`)
var secretLine = regexp.MustCompile(`(?im)(-----BEGIN [A-Z ]*PRIVATE KEY-----|gh[pousr]_[a-z0-9]{24,}|github_pat_[a-z0-9_]{25,}|sk-[a-z0-9_-]{24,}|AKIA[A-Z0-9]{16}|(password|passwd|api[_-]?key|secret|token)["']?\s*[:=]\s*["']?[^\s"']{8,})`)

func (src reviewSource) safeText(text string) bool {
	return utf8.ValidString(text) && !strings.ContainsRune(text, 0) && !secretLine.MatchString(text) &&
		(src.token == "" || !strings.Contains(text, src.token))
}

func (src reviewSource) blob(ctx context.Context, sha string) (string, error) {
	if !pullCommit.MatchString(sha) {
		return "", errGitHubReply
	}
	var b struct{ SHA, Encoding, Content string }
	if err := src.api.get(ctx, src.token, "/repos/"+src.repository+"/git/blobs/"+sha, nil, 64<<10, &b); err != nil {
		return "", err
	}
	raw, err := base64.StdEncoding.DecodeString(b.Content)
	if err != nil || b.Encoding != "base64" || b.SHA != sha {
		return "", errGitHubReply
	}
	obj := append([]byte(fmt.Sprintf("blob %d\x00", len(raw))), raw...)
	sum := fmt.Sprintf("%x", sha256.Sum256(obj))
	if len(sha) == 40 {
		sum = fmt.Sprintf("%x", sha1.Sum(obj))
	}
	if sum != sha || !src.safeText(string(raw)) {
		return "", errGitHubReply
	}
	return string(raw), nil
}

func (src reviewSource) prepare(ctx context.Context, t *webv1.GitHubPullTarget) (*webv1.PrepareGitHubReviewResponse, error) {
	p, err := src.check(ctx, t)
	if err != nil {
		return nil, err
	}
	var changes []change
	if err := src.api.get(ctx, src.token, src.path(t)+"/files", url.Values{"per_page": {"100"}}, maxReposBytes, &changes); err != nil {
		return nil, err
	}
	if len(changes) == 0 || len(changes) != min(100, int(p.ChangedFiles)) {
		return nil, changedReview()
	}
	out := &webv1.PrepareGitHubReviewResponse{TotalFiles: p.ChangedFiles}
	// Prioritize complete patches over context. Never silently cut off a hunk.
	files := make([]reviewFile, 0, len(changes))
	remaining := reviewBudget - 2
	for _, ch := range changes {
		if ch.Patch == "" || !pullCommit.MatchString(ch.SHA) || ch.Filename == "" || path.Clean(ch.Filename) != ch.Filename ||
			ch.Filename == ".." || strings.HasPrefix(ch.Filename, "../") || strings.ContainsAny(ch.Filename, "\\\n\r") || path.IsAbs(ch.Filename) ||
			secretFile.MatchString(ch.Filename) || !src.safeText(ch.Patch) || !src.safeText(ch.Filename) {
			continue
		}
		switch ch.Status {
		case "added", "modified", "removed", "changed", "renamed", "copied":
		default:
			continue
		}
		encoded, _ := json.Marshal(ch)
		if len(encoded)+1 > remaining {
			continue
		}
		remaining -= len(encoded) + 1
		files = append(files, reviewFile{change: ch})
	}
	if len(files) == 0 {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("No complete text changes fit this review. Check large, binary or sensitive files on GitHub."))
	}
	// A missing, over-budget or binary blob still leaves the owner its patch.
	fetch, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	attempts := 0
	for i, f := range files {
		if fetch.Err() != nil || attempts == reviewBlobLimit || remaining < 64 {
			break
		}
		if f.Status == "removed" {
			continue
		}
		attempts++
		source, err := src.blob(fetch, f.SHA)
		if err != nil {
			continue
		}
		encoded, _ := json.Marshal(source)
		size := len(encoded) + len(`,"head_source":`)
		if size > remaining {
			continue
		}
		remaining -= size
		files[i].Source = &source
		out.CheckedOutFiles++
	}
	// GitHub's files API takes a pull number. Check both ends after reading it.
	if _, err := src.check(ctx, t); err != nil {
		return nil, err
	}
	evidence, err := json.Marshal(files)
	if err != nil || len(evidence) > reviewBudget {
		return nil, errGitHubReply
	}
	out.IncludedFiles = uint32(len(files))
	out.Evidence = string(evidence)
	return out, nil
}
