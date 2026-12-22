package connections

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestMergePullUsesReviewedHeadAndMergeCommit(t *testing.T) {
	t.Parallel()
	sha := strings.Repeat("a", 40)
	merged := strings.Repeat("b", 40)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer selected-token" {
			t.Error("The merge did not use the selected credential.")
		}
		if r.Method == http.MethodGet {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"number": 14, "state": "open", "title": "Review",
				"head": map[string]string{"ref": "project", "sha": sha},
				"base": map[string]string{"ref": "main"},
			})
			return
		}
		var body map[string]string
		if r.Method != http.MethodPut || r.URL.Path != "/repos/octo/demo/pulls/14/merge" ||
			json.NewDecoder(r.Body).Decode(&body) != nil || body["sha"] != sha || body["merge_method"] != "merge" {
			t.Error("The merge did not require the reviewed head and a merge commit.")
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"merged": true, "sha": merged})
	}))
	defer server.Close()
	got, err := newGitHubClient(server.URL, server.Client()).mergePull(t.Context(), "selected-token", "octo/demo",
		14, PullRequest{Head: "project", Base: "main"}, sha)
	if err != nil || got.Commit != merged || got.Refusal != "" {
		t.Fatalf("The merge returned %+v, %v.", got, err)
	}
}

func TestMergeImportChecksBaseBeforeWriting(t *testing.T) {
	t.Parallel()
	head := strings.Repeat("a", 40)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Error("Attempted to merge after the base changed")
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"number": 14, "state": "open",
			"head": map[string]string{"ref": "project", "sha": head},
			"base": map[string]string{"ref": "main", "sha": strings.Repeat("b", 40)}})
	}))
	defer server.Close()
	result, err := newGitHubClient(server.URL, server.Client()).mergePull(t.Context(), "token", "octo/demo", 14, PullRequest{Head: "project", Base: "main", ExpectedBase: strings.Repeat("c", 40)}, head)
	if err != nil || !strings.Contains(result.Refusal, "base changed") {
		t.Fatalf("Changed base: %v %v", result, err)
	}
}

func TestMergePullSeparatesRefusalFromOutage(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		status  int
		refused bool
	}{
		{"blocked by GitHub", http.StatusMethodNotAllowed, true},
		{"GitHub unavailable", http.StatusServiceUnavailable, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			sha := strings.Repeat("a", 40)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodPut {
					w.WriteHeader(tc.status)
					return
				}
				_ = json.NewEncoder(w).Encode(map[string]any{
					"number": 14, "state": "open",
					"head": map[string]string{"ref": "project", "sha": sha},
					"base": map[string]string{"ref": "main"},
				})
			}))
			defer server.Close()
			got, err := newGitHubClient(server.URL, server.Client()).mergePull(t.Context(), "selected-token", "octo/demo",
				14, PullRequest{Head: "project", Base: "main"}, sha)
			if tc.refused != (got.Refusal != "") || tc.refused == (err != nil) || got.Commit != "" {
				t.Fatalf("Status %d produced %+v and %v.", tc.status, got, err)
			}
		})
	}
}
