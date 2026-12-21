package connections_test

import (
	"context"
	"crypto/sha1"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"connectrpc.com/connect"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/connections"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/settings"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

func TestRepositoryPullReview(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db, err := store.OpenSQLite(ctx, filepath.Join(t.TempDir(), "review.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	if err := db.Migrate(ctx, projects.Migrations(), settings.Migrations(), connections.Migrations()); err != nil {
		t.Fatal(err)
	}
	if err := db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO github_accounts (login_key,login,connected_at,refused,user_id) VALUES ('octo','Octo',CURRENT_TIMESTAMP,false,1);
 INSERT INTO repositories (id,name,main_branch,remote,remote_omitted) VALUES ('repo','repo','main','https://github.com/Octo/repo.git',false);`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	secrets := &memorySecrets{values: map[string][]byte{"github/octo": []byte(octoToken)}}
	head, base := strings.Repeat("a", 40), strings.Repeat("b", 40)
	source := "func Example() {}"
	blob := fmt.Sprintf("%x", sha1.Sum([]byte(fmt.Sprintf("blob %d\x00%s", len(source), source))))
	var posts atomic.Int32
	var state atomic.Value
	state.Store("")
	gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+octoToken {
			t.Error("incorrect account")
		}
		encode := json.NewEncoder(w).Encode
		pull := func() map[string]any {
			sha, from, status := head, base, "open"
			switch state.Load() {
			case "head":
				sha = base
			case "base":
				from = head
			case "closed":
				status = "closed"
			}
			return map[string]any{"number": 7, "state": status, "title": "Title", "user": map[string]string{"login": "author"}, "changed_files": 4,
				"head": map[string]string{"sha": sha}, "base": map[string]any{"ref": "main", "sha": from, "repo": map[string]string{"full_name": "Octo/repo"}}}
		}
		switch r.Method + " " + r.URL.Path {
		case "GET /repos/Octo/repo/pulls":
			if r.URL.Query().Get("state") != "open" {
				t.Error("did not filter open pulls")
			}
			_ = encode([]any{pull()})
		case "GET /repos/Octo/repo/pulls/7":
			_ = encode(pull())
		case "GET /repos/Octo/repo/pulls/7/files":
			if state.Load() == "racing" {
				state.Store("head")
			}
			_ = encode([]map[string]string{
				{"sha": blob, "filename": "src/demo.go", "status": "modified", "patch": "@@ -1 +1 @@\n-old\n+new"},
				{"sha": blob, "filename": "config/.env.development", "status": "added", "patch": "hidden"},
				{"sha": blob, "filename": "../outside", "status": "added", "patch": "hidden"},
				{"sha": blob, "filename": "test.js", "status": "modified", "patch": octoToken},
			})
		case "GET /repos/Octo/repo/git/blobs/" + blob:
			text := source
			if state.Load() == "bad hash" {
				text = "incorrect"
			}
			_ = encode(map[string]string{"sha": blob, "encoding": "base64", "content": base64.StdEncoding.EncodeToString([]byte(text))})
		case "POST /repos/Octo/repo/pulls/7/reviews":
			n := posts.Add(1)
			var body map[string]string
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body["commit_id"] != head || n == 1 && (body["event"] != "COMMENT" || body["body"] != "owner edits") || n == 2 && body["event"] != "APPROVE" {
				t.Error("wrong review")
			}
			_ = encode(map[string]any{"id": 123, "commit_id": head})
		default:
			t.Errorf("unexpected GitHub request %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(gh.Close)
	service, err := connections.NewService(db, secrets, connections.Options{APIBase: gh.URL})
	if err != nil {
		t.Fatal(err)
	}
	list, err := service.ListGitHubPulls(ctx, connect.NewRequest(&webv1.ListGitHubPullsRequest{RepositoryId: "repo"}))
	if err != nil || len(list.Msg.Pulls) != 1 {
		t.Fatalf("list: %v", err)
	}
	target := list.Msg.Pulls[0].Target
	prepare := func() (*webv1.PrepareGitHubReviewResponse, error) {
		res, err := service.PrepareGitHubReview(ctx, connect.NewRequest(&webv1.PrepareGitHubReviewRequest{Target: target}))
		if err != nil {
			return nil, err
		}
		return res.Msg, nil
	}
	out, err := prepare()
	if err != nil || out.CheckedOutFiles != 1 || out.IncludedFiles != 1 || out.TotalFiles != 4 || !strings.Contains(out.Evidence, source) || strings.Contains(out.Evidence, octoToken) || strings.Contains(out.Evidence, "hidden") {
		t.Fatalf("checkout: %v, %v", out, err)
	}
	state.Store("bad hash")
	if out, err := prepare(); err != nil || out.CheckedOutFiles != 0 || strings.Contains(out.Evidence, "incorrect") {
		t.Fatal("accepted a blob with the wrong hash")
	}
	state.Store("racing")
	if _, err := prepare(); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatal("accepted a racing pull")
	}
	post := func(key, event, body string, confirmed bool) error {
		_, err := service.SubmitGitHubReview(ctx, keyed(&webv1.SubmitGitHubReviewRequest{Target: target, Event: event, Body: body, Confirmed: confirmed}, key))
		return err
	}
	for _, kind := range []string{"closed", "head", "base"} {
		state.Store(kind)
		if err := post(kind, "APPROVE", "", true); connect.CodeOf(err) != connect.CodeFailedPrecondition {
			t.Fatalf("accepted %s: %v", kind, err)
		}
	}
	state.Store("")
	if post("", "APPROVE", "", true) == nil || post("unconfirmed", "APPROVE", "", false) == nil || post("empty", "COMMENT", " ", true) == nil || post("invalid", "MERGE", "", true) == nil || posts.Load() != 0 {
		t.Fatal("posted without explicit confirmation")
	}
	if err := post("comment", "COMMENT", "owner edits", true); err != nil {
		t.Fatal(err)
	}
	if err := post("comment", "COMMENT", "owner edits", true); connect.CodeOf(err) != connect.CodeAlreadyExists {
		t.Fatal("repeated request", err)
	}
	if err := post("approve", "APPROVE", "", true); err != nil || posts.Load() != 2 {
		t.Fatal("approval", err, posts.Load())
	}
}
