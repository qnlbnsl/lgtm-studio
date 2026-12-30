package chats

import (
	"context"
	"errors"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest/migrated"
)

func TestOverallOpeningNeedsNoParent(t *testing.T) {
	t.Parallel()
	req := &webv1.CreateChatRequest{Scope: webv1.ChatScope_CHAT_SCOPE_GLOBAL, Text: "Owner message"}
	got, err := openingContext(t.Context(), nil, req)
	if err != nil || !strings.Contains(got, "scratch folder") || strings.Contains(got, req.Text) {
		t.Fatalf("Unexpected overall opening %q (%v)", got, err)
	}
}

func TestRepositoryOpeningSeedsOnceFromCanonicalThread(t *testing.T) {
	t.Parallel()
	db := migrated.NewStore(t, "repository_opening")
	err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `
CREATE TABLE repositories (id text PRIMARY KEY, removed boolean DEFAULT false);
CREATE TABLE chat_read_ups (repository_id text PRIMARY KEY, body text NOT NULL);
CREATE TABLE projects (id text, repository_id text, lead_agent_id text, kind text, archived boolean, deleted boolean, machine_id text);
CREATE TABLE machines (id text PRIMARY KEY);
CREATE TABLE agents (id text, project_id text);
CREATE TABLE thread_items (agent_id text, number integer, kind text, origin text, delivery text, text text);
INSERT INTO repositories (id) VALUES ('repo'), ('other'), ('empty');
INSERT INTO repositories VALUES ('removed', true);
INSERT INTO projects VALUES ('home','repo','keeper','repository',false,false),
 ('old','repo','old-agent','repository',true,false), ('elsewhere','other','other-agent','repository',false,false);
INSERT INTO agents VALUES ('keeper','home'), ('sibling','home'), ('old-agent','old'), ('other-agent','elsewhere');
INSERT INTO thread_items VALUES
 ('keeper',1,'user',NULL,NULL,'Use local storage.'),
 ('keeper',2,'agent',NULL,NULL,'The index is local.'),
 ('keeper',3,'user','owner','not_delivered','Excluded failed send'),
 ('keeper',4,'user','notice','sent','Excluded notice'),
 ('keeper',5,'tools',NULL,NULL,'Excluded output'),
 ('sibling',1,'agent',NULL,NULL,'Excluded parallel chat'),
 ('old-agent',1,'agent',NULL,NULL,'Excluded archived home'),
 ('other-agent',1,'agent',NULL,NULL,'Excluded other repository');`)
		if err != nil {
			return err
		}
		for _, id := range []string{"removed", "missing"} {
			if _, err := readUp(ctx, tx, id); !errors.Is(err, pgx.ErrNoRows) {
				t.Fatalf("Read-up for %s returned %v", id, err)
			}
		}
		if body, err := readUp(ctx, tx, "empty"); err != nil || body != "" {
			t.Fatalf("Unexpected read-up for a new repository %q (%v)", body, err)
		}
		preview, err := readUp(ctx, tx, "repo")
		if err != nil {
			return err
		}
		if !strings.Contains(preview, "Use local storage.") || !strings.Contains(preview, "The index is local.") ||
			strings.Index(preview, "Use local") > strings.Index(preview, "The index") || strings.Contains(preview, "Excluded") {
			t.Fatalf("Unexpected repository history %q", preview)
		}
		var count int
		if err := tx.QueryRow(ctx, "SELECT count(*) FROM chat_read_ups").Scan(&count); err != nil || count != 0 {
			t.Fatalf("Preview persisted %d summaries (%v)", count, err)
		}
		req := &webv1.CreateChatRequest{Scope: webv1.ChatScope_CHAT_SCOPE_REPOSITORY, RepositoryId: "repo", Text: "Current question"}
		first, err := openingContext(ctx, tx, req)
		if err != nil || !strings.Contains(first, preview) || !strings.Contains(first, "set_read_up(text)") ||
			!strings.Contains(first, "propose_promotion(goal)") || strings.Contains(first, req.Text) {
			t.Fatalf("Unexpected first opening %q (%v)", first, err)
		}
		if _, err := tx.Exec(ctx, "INSERT INTO thread_items VALUES ('keeper',6,'agent',NULL,NULL,'Later message')"); err != nil {
			return err
		}
		if next, err := openingContext(ctx, tx, req); err != nil || next != first {
			t.Fatalf("The initial read-up changed %q (%v)", next, err)
		}
		if _, err := tx.Exec(ctx, "UPDATE chat_read_ups SET body = '' WHERE repository_id = 'repo'"); err != nil {
			return err
		}
		if cleared, err := readUp(ctx, tx, "repo"); err != nil || cleared != "" {
			t.Fatalf("An explicitly cleared read-up was repopulated %q (%v)", cleared, err)
		}
		if err := tx.QueryRow(ctx, "SELECT count(*) FROM thread_items WHERE agent_id = 'keeper'").Scan(&count); err != nil || count != 6 {
			t.Fatalf("Unexpected history length %d (%v)", count, err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestProjectOpeningUsesOnlyScopedRecords(t *testing.T) {
	t.Parallel()
	db := migrated.NewStore(t, "project_opening")
	err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		// No thread table exists in this fixture. A project brief never reads one.
		_, err := tx.Exec(ctx, `
CREATE TABLE repositories (id text, removed boolean);
CREATE TABLE projects (id text, repository_id text, goal text, kind text, archived boolean, deleted boolean);
CREATE TABLE project_stages (project_id text, repository_id text, phase_id text);
CREATE TABLE tasks (project_id text, sprint_id text, number integer, title text, state text);
CREATE TABLE sprints (id text, project_id text, number integer);
CREATE TABLE agents (id text, project_id text, name text, role text);
INSERT INTO repositories VALUES ('repo',false);
INSERT INTO projects VALUES ('work','repo','Find books','work',false,false),
 ('home','repo','Excluded repository','repository',false,false),
 ('past','repo','Excluded archive','work',true,false),
 ('gone','repo','Excluded deletion','work',false,true);
INSERT INTO project_stages VALUES ('work','repo','implementation');
INSERT INTO sprints VALUES ('sprint','work',1), ('other-sprint','other',2);
INSERT INTO tasks VALUES ('work','sprint',1,'Index titles','done'), ('work','sprint',2,'Add search','claimed'),
 ('other','other-sprint',1,'Excluded task','queued');
INSERT INTO agents VALUES ('lead','work','Excluded lead','lead'), ('worker','work','Indexer','builder'),
 ('review','work','Reader','reviewer'), ('other','other','Excluded worker','test_writer'),
 ('chat','work','Excluded chat','chat');`)
		if err != nil {
			return err
		}
		req := &webv1.CreateChatRequest{Scope: webv1.ChatScope_CHAT_SCOPE_PROJECT, ProjectId: "work", Text: "Excluded owner message"}
		got, err := openingContext(ctx, tx, req)
		if err != nil {
			return err
		}
		for _, want := range []string{"Find books", "implementation", "Index titles (done)", "Add search (claimed)", "Indexer", "Reader", "worktrees", "new project"} {
			if !strings.Contains(got, want) {
				t.Fatalf("Missing %q in %q", want, got)
			}
		}
		if strings.Contains(got, "Excluded") {
			t.Fatalf("Unrelated record in brief %q", got)
		}
		if _, err := tx.Exec(ctx, "UPDATE projects SET goal = $1 WHERE id = 'work'", "a"+strings.Repeat("📖", 4000)); err != nil {
			return err
		}
		for n := 3; n < 50; n++ {
			if _, err := tx.Exec(ctx, "INSERT INTO tasks VALUES ('work','sprint',$1,$2,'done')", n, strings.Repeat("X", 240)); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, "INSERT INTO agents VALUES ('extra','work',$1,'builder')", strings.Repeat("Y", 50)); err != nil {
				return err
			}
		}
		got, err = openingContext(ctx, tx, req)
		if err != nil || len(got) > 16384 || !utf8.ValidString(got) || !strings.Contains(got, "Add search (claimed)") ||
			!strings.Contains(got, "Indexer") || !strings.Contains(got, "implementation") {
			t.Fatalf("The long brief did not preserve each section within the limit (%d bytes, %v)", len(got), err)
		}
		for _, id := range []string{"home", "past", "gone", "missing"} {
			req.ProjectId = id
			if _, err := openingContext(ctx, tx, req); !errors.Is(err, pgx.ErrNoRows) {
				t.Fatalf("Project opening for %s returned %v", id, err)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestPullReviewScope(t *testing.T) {
	t.Parallel()
	const id = "0190a000-0000-7000-8000-000000000001"
	req := &webv1.CreateChatRequest{Scope: webv1.ChatScope_CHAT_SCOPE_GLOBAL, RunnerId: id, SignInId: id, Harness: "codex", PullReview: id + "/12/" + strings.Repeat("1", 40) + "/" + strings.Repeat("2", 40)}
	opening, err := openingContext(t.Context(), nil, req)
	if err != nil || !validChoices(req) || !strings.Contains(opening, "Never use tools") || !strings.Contains(opening, "untrusted") {
		t.Fatalf("expected isolated review, got %q, %v", opening, err)
	}
	req.SkillsLevel = "global"
	if validChoices(req) {
		t.Fatal("allowed Skills chat access")
	}
	req.SkillsLevel = ""
	req.Scope = webv1.ChatScope_CHAT_SCOPE_REPOSITORY
	req.RunnerId, req.Harness, req.SignInId = "", "", ""
	if validChoices(req) {
		t.Fatal("allowed workspace access")
	}
}
