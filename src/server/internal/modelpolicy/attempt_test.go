package modelpolicy

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	md "github.com/qnlbnsl/lgtm-studio/src/server/modeldefaults"
)

func TestDefinitiveRefusalRetriesButUncertainAttemptMustReconcile(t *testing.T) {
	t.Parallel()
	s, db := fixture(t)
	load := s.options.Inventory
	s.options.Inventory = func(ctx context.Context, q Querier) (Inventory, error) {
		i, e := load(ctx, q)
		i.Placements = append(i.Placements, md.Placement{MachineID: "machine", SignInID: "studio-claude", CredentialRevision: 1, Harness: "claude", RunMode: "acp", EligibleMachine: true, SignedIn: true, Authorized: true, Models: []md.AdvertisedModel{{ModelID: "claude-sonnet-5-5", Canonical: "claude-sonnet-5-5", Efforts: []string{"medium", "high"}, Tiers: []string{"standard"}}}})
		return i, e
	}
	err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		r, e := s.ResolveInTx(ctx, tx, ResolveRequest{Request: md.Request{ProjectID: "project", Key: md.Key{Kind: md.Builder, Area: "backend", Complexity: md.Medium}, RunMode: "acp"}, LaunchID: "launch", AssignmentID: "first"})
		if e != nil {
			return e
		}
		if e = s.DispatchAttempt(ctx, tx, r.Id); e != nil {
			return e
		}
		if _, e = s.RetryAttempt(ctx, tx, r.Id); e == nil {
			t.Fatal("uncertain attempt advanced")
		}
		if e = s.RefuseAttempt(ctx, tx, r.Id, "quota_exhausted"); e != nil {
			return e
		}
		next, e := s.RetryAttempt(ctx, tx, r.Id)
		if e != nil {
			return e
		}
		if next.Selection == nil || next.Selection.CanonicalModel == r.Selection.CanonicalModel || next.Id == r.Id || next.AttemptId == r.AttemptId {
			t.Fatalf("retry changed or duplicated the old attempt: %v", next)
		}
		replay, e := s.RetryAttempt(ctx, tx, r.Id)
		if e != nil {
			return e
		}
		if replay.Id != next.Id {
			t.Fatal("refusal replay created another attempt")
		}
		if e = s.DispatchAttempt(ctx, tx, next.Id); e != nil {
			return e
		}
		if e = s.RefuseAttempt(ctx, tx, next.Id, "account_blocked"); e != nil {
			return e
		}
		exhausted, e := s.RetryAttempt(ctx, tx, next.Id)
		if e != nil {
			return e
		}
		if exhausted.Selection != nil {
			t.Fatal("reused exhausted binding")
		}
		var n int
		if e = tx.QueryRow(ctx, `SELECT count(*) FROM model_policy_resolutions WHERE launch_id='launch'`).Scan(&n); e != nil {
			return e
		}
		if n != 3 {
			t.Fatalf("%d attempts, want three", n)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestUncertainAttemptSurvivesServiceRestartAndNumberedCleanupReconciles(t *testing.T) {
	t.Parallel()
	s, db := fixture(t)
	var resolution string
	if err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		r, err := s.ResolveInTx(ctx, tx, ResolveRequest{Request: md.Request{ProjectID: "project", Key: md.Key{Kind: md.ProjectLead, Area: md.None, Complexity: md.ComplexityNone}, RunMode: "acp"}, LaunchID: "uncertain", AssignmentID: "assignment"})
		if err != nil {
			return err
		}
		resolution = r.Id
		return s.DispatchAttempt(ctx, tx, r.Id)
	}); err != nil {
		t.Fatal(err)
	}
	restarted := New(s.options)
	if err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		if _, err := restarted.RetryAttempt(ctx, tx, resolution); err == nil {
			t.Fatal("restart forgot the unresolved attempt")
		}
		_, err := restarted.ResolveInTx(ctx, tx, ResolveRequest{Request: md.Request{ProjectID: "project", Key: md.Key{Kind: md.ProjectLead, Area: md.None, Complexity: md.ComplexityNone}, RunMode: "acp"}, LaunchID: "uncertain", AttemptID: "bypass", AssignmentID: "another"})
		if err == nil {
			t.Fatal("another resolution bypassed uncertainty")
		}
		_, err = restarted.EndAttempt(ctx, tx, resolution)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		var state string
		err := tx.QueryRow(ctx, `SELECT state FROM model_policy_attempts WHERE resolution_id=$1`, resolution).Scan(&state)
		if state != "ended" {
			t.Fatalf("cleanup left state %s", state)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

func TestUndispatchedRestartPreservesReviewAuthor(t *testing.T) {
	t.Parallel()
	s, db := fixture(t)
	err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, `CREATE TABLE tasks(id text PRIMARY KEY,project_id text,kind integer,complexity integer,work_area integer,required_capabilities integer[] DEFAULT '{}',complexity_reason text,classification_revision bigint DEFAULT 1,tests_task_id text,paired_build_task_id text,subject_task_id text,files text[] DEFAULT '{}',state text,holder_agent_id text,read_only_boundary boolean DEFAULT false);
INSERT INTO tasks(id,project_id,kind,complexity,work_area,complexity_reason,state,holder_agent_id) VALUES('task','project',1,2,4,'Build the feature.','claimed','author')`); err != nil {
			return err
		}
		if _, err := s.ResumeTaskRequest(ctx, tx, "different", "task"); err != ErrAssignment {
			t.Fatalf("another worker could resume the claim: %v", err)
		}
		req, err := s.ResumeTaskRequest(ctx, tx, "author", "task")
		if err != nil {
			return err
		}
		for _, start := range []string{"original", "restart", "in-flight"} {
			req.LaunchID, req.AssignmentID = start, start
			r, err := s.ResolveInTx(ctx, tx, req)
			if err != nil {
				return err
			}
			if err = s.BindAssignment(ctx, tx, "author", start, r); err != nil {
				return err
			}
			if start == "original" {
				if err = s.DispatchAttempt(ctx, tx, r.Id); err != nil {
					return err
				}
				if _, err = tx.Exec(ctx, "UPDATE tasks SET state='review'"); err != nil {
					return err
				}
				if _, err = s.ResumeTaskRequest(ctx, tx, "author", "task"); err != ErrAssignment {
					t.Fatalf("submitted task still eligible for restart: %v", err)
				}
				continue
			}
			// Simulate a reservation prepared before the task changed.
			if start == "in-flight" {
				if err = s.DispatchAttempt(ctx, tx, r.Id); err != nil {
					return err
				}
			}
			if err = s.CancelUndispatchedStart(ctx, tx, "author", start); err != nil {
				return err
			}
		}
		for id, want := range map[string]string{"original": "completed", "restart": "cancelled", "in-flight": "active"} {
			var state string
			if err := tx.QueryRow(ctx, "SELECT state FROM model_policy_assignments WHERE id=$1", id).Scan(&state); err != nil {
				return err
			}
			if state != want {
				t.Fatalf("%s assignment was %s, want %s", id, state, want)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestPersonalCancelUndispatchedStart(t *testing.T) {
	t.Parallel()
	db, err := store.OpenSQLite(t.Context(), filepath.Join(t.TempDir(), "cancel.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	if err := db.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	s := New(Options{Store: db})
	err = db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `CREATE TABLE service_settings(id integer PRIMARY KEY, revision integer);
        INSERT INTO service_settings VALUES(1,1);
        CREATE TABLE model_policy_assignments(agent_id text, start_id text, task_id text, resolution_id text, state text);
        CREATE TABLE model_policy_attempts(resolution_id text PRIMARY KEY,state text,updated_at text);
        INSERT INTO model_policy_assignments VALUES('author','retry','task','first','active'),('busy','running','task','second','active');
        INSERT INTO model_policy_attempts VALUES('first','prepared',NULL),('second','uncertain',NULL)`)
		if err != nil {
			return err
		}
		for _, pair := range [][2]string{{"author", "other"}, {"author", "retry"}, {"author", "retry"}, {"busy", "running"}} {
			if err := s.CancelUndispatchedStart(ctx, tx, pair[0], pair[1]); err != nil {
				return err
			}
		}
		for id, want := range map[string]string{"first": "cancelled/ended", "second": "active/uncertain"} {
			var got string
			if err := tx.QueryRow(ctx, `SELECT a.state || '/' || m.state FROM model_policy_assignments a JOIN model_policy_attempts m ON m.resolution_id=a.resolution_id WHERE a.resolution_id=$1`, id).Scan(&got); err != nil {
				return err
			}
			if got != want {
				t.Errorf("resolution %s got %s, want %s", id, got, want)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
