package projects_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

type planFixture struct {
	db      *store.Store
	service *projects.Service
	repo    string
	other   string
}

func newPlanFixture(t *testing.T) *planFixture {
	t.Helper()
	db := newProjectWatchStore(t, nil)
	repo := watchSeedRepository(t, "planned", watchSeedFolder(t, "/workspace/planned"))
	other := watchSeedRepository(t, "other")
	writeWatchSeed(t, db, func(ctx context.Context, tx *store.Tx) error {
		if err := insertWatchRepository(ctx, tx, repo); err != nil {
			return err
		}
		return insertWatchRepository(ctx, tx, other)
	})
	service := projects.NewService(db, nil, machines.NewRegistry(), nil, nil, t.Context())
	return &planFixture{db: db, service: service, repo: repo.Id, other: other.Id}
}

func (f *planFixture) set(t *testing.T, repositoryID string, msg *linkv1.SetPlanGoalRequest) (string, error) {
	t.Helper()
	var id string
	err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		var err error
		id, err = f.service.SetPlanGoal(ctx, tx, repositoryID, msg)
		return err
	})
	return id, err
}

func (f *planFixture) remove(t *testing.T, repositoryID, goalID string) error {
	t.Helper()
	return f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		return f.service.RemovePlanGoal(ctx, tx, repositoryID, goalID)
	})
}

func (f *planFixture) link(t *testing.T, repositoryID, goalID string) error {
	t.Helper()
	return f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		return f.service.LinkPlanGoal(ctx, tx, repositoryID, goalID)
	})
}

func (f *planFixture) list(t *testing.T, repositoryID string) []*linkv1.PlanLine {
	t.Helper()
	var lines []*linkv1.PlanLine
	if _, err := f.db.Snapshot(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		var err error
		lines, err = f.service.ListPlan(ctx, tx, repositoryID)
		return err
	}); err != nil {
		t.Fatalf("The plan could not be listed: %v", err)
	}
	return lines
}

// insertProject stores a work project of the repository that carries the line, as the project's
// write does.
func (f *planFixture) insertProject(t *testing.T, repositoryID string, goalID *string) (string, error) {
	t.Helper()
	id := projectMigrationID(t)
	err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `
INSERT INTO projects (id, repository_id, folder_id, machine_id, lead_agent_id, name, goal,
    kind, branch, merge_target, plan_goal_id)
VALUES ($1, $2, $3, $4, $5, 'planned work', 'planned work', 'work', 'lgtm/planned-work-000001', 'main', $6)`,
			id, repositoryID, projectMigrationID(t), projectMigrationID(t), projectMigrationID(t), goalID)
		return err
	})
	return id, err
}

func (f *planFixture) projectLine(t *testing.T, projectID string) *string {
	t.Helper()
	var line *string
	if _, err := f.db.Snapshot(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		return tx.QueryRow(ctx, "SELECT plan_goal_id FROM projects WHERE id = $1", projectID).Scan(&line)
	}); err != nil {
		t.Fatal("The fixture could not read the project's line.")
	}
	return line
}

// TestPlanLines checks the lines of a repository's plan: their order, their changes, their removal,
// their limits, and that one repository's line is unknown to another.
func TestPlanLines(t *testing.T) {
	t.Parallel()
	f := newPlanFixture(t)
	first, err := f.set(t, f.repo, &linkv1.SetPlanGoalRequest{Title: "Build the importer"})
	if err != nil {
		t.Fatalf("A new line was refused: %v", err)
	}
	second, err := f.set(t, f.repo, &linkv1.SetPlanGoalRequest{
		Title: "Write the guide", State: linkv1.PlanGoalState_PLAN_GOAL_STATE_OPEN, Note: proto.String("after the importer"),
	})
	if err != nil {
		t.Fatalf("A second line was refused: %v", err)
	}
	third, err := f.set(t, f.repo, &linkv1.SetPlanGoalRequest{Title: "Ship it"})
	if err != nil || first == second || second == third {
		t.Fatalf("A third line was refused or lines shared an identifier: %v", err)
	}
	lines := f.list(t, f.repo)
	if len(lines) != 3 || lines[0].GetGoalId() != first || lines[1].GetGoalId() != second || lines[2].GetGoalId() != third ||
		lines[0].GetState() != linkv1.PlanGoalState_PLAN_GOAL_STATE_OPEN || lines[0].Note != nil ||
		lines[1].GetNote() != "after the importer" || lines[1].GetTitle() != "Write the guide" {
		t.Fatalf("The plan must list its three open lines in the order they were added. It listed %v.", lines)
	}

	t.Run("ChangeLine", func(t *testing.T) {
		// Serial. The cases share the project fixture and its database.
		id, err := f.set(t, f.repo, &linkv1.SetPlanGoalRequest{
			GoalId: proto.String(first), Title: "Build the importer", State: linkv1.PlanGoalState_PLAN_GOAL_STATE_DONE,
			Note: proto.String("merged"),
		})
		if err != nil || id != first {
			t.Fatalf("A change of a line must keep its identifier: %v", err)
		}
		lines := f.list(t, f.repo)
		if len(lines) != 3 || lines[0].GetGoalId() != first || lines[0].GetState() != linkv1.PlanGoalState_PLAN_GOAL_STATE_DONE ||
			lines[0].GetNote() != "merged" {
			t.Fatalf("The changed line must be done with its note, in its place. It listed %v.", lines)
		}
	})

	t.Run("RemoveLine", func(t *testing.T) {
		// Serial. The cases share the project fixture and its database.
		if err := f.remove(t, f.repo, third); err != nil {
			t.Fatalf("The removal of a line was refused: %v", err)
		}
		if lines := f.list(t, f.repo); len(lines) != 2 || lines[1].GetGoalId() != second {
			t.Fatalf("The removed line must leave the plan. It listed %v.", lines)
		}
		if err := f.remove(t, f.repo, third); !errors.Is(err, projects.ErrUnknownPlanGoal) {
			t.Fatalf("A second removal must be refused as an unknown line, got %v.", err)
		}
	})

	t.Run("OtherRepositoryLineUnknown", func(t *testing.T) {
		// Serial. The cases share the project fixture and its database.
		if _, err := f.set(t, f.other, &linkv1.SetPlanGoalRequest{GoalId: proto.String(second), Title: "Stolen"}); !errors.Is(err, projects.ErrUnknownPlanGoal) {
			t.Fatalf("A change of another repository's line must be refused, got %v.", err)
		}
		if err := f.remove(t, f.other, second); !errors.Is(err, projects.ErrUnknownPlanGoal) {
			t.Fatalf("A removal of another repository's line must be refused, got %v.", err)
		}
		if _, err := f.set(t, f.repo, &linkv1.SetPlanGoalRequest{GoalId: proto.String(projectMigrationID(t)), Title: "Missing"}); !errors.Is(err, projects.ErrUnknownPlanGoal) {
			t.Fatalf("A change of a missing line must be refused, got %v.", err)
		}
		if lines := f.list(t, f.repo); len(lines) != 2 || lines[1].GetTitle() != "Write the guide" {
			t.Fatalf("A refused change must leave the plan as it was. It listed %v.", lines)
		}
	})

	t.Run("Limits", func(t *testing.T) {
		// Serial. The cases share the project fixture and its database.
		for name, msg := range map[string]*linkv1.SetPlanGoalRequest{
			"empty title":    {Title: ""},
			"long title":     {Title: strings.Repeat("t", 257)},
			"long note":      {Title: "Fine", Note: proto.String(strings.Repeat("n", 513))},
			"unknown state":  {Title: "Fine", State: linkv1.PlanGoalState(9)},
			"invalid title":  {Title: "bad\x00title"},
			"invalid change": {GoalId: proto.String(second), Title: strings.Repeat("t", 257)},
		} {
			if _, err := f.set(t, f.repo, msg); !errors.Is(err, projects.ErrPlanGoalInvalid) {
				t.Errorf("A line with %s must be refused as invalid, got %v.", name, err)
			}
		}
		if _, err := f.set(t, f.repo, &linkv1.SetPlanGoalRequest{Title: strings.Repeat("t", 256), Note: proto.String(strings.Repeat("n", 512))}); err != nil {
			t.Fatalf("A title of 256 bytes and a note of 512 bytes must be accepted: %v", err)
		}
		// The plan holds three lines now. It takes 97 more, and refuses the 101st.
		if err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
			for range 97 {
				if _, err := f.service.SetPlanGoal(ctx, tx, f.repo, &linkv1.SetPlanGoalRequest{Title: "More"}); err != nil {
					return err
				}
			}
			return nil
		}); err != nil {
			t.Fatalf("The plan must take lines up to 100: %v", err)
		}
		if _, err := f.set(t, f.repo, &linkv1.SetPlanGoalRequest{Title: "One too many"}); !errors.Is(err, projects.ErrPlanFull) {
			t.Fatalf("The 101st line must be refused as a full plan, got %v.", err)
		}
		if _, err := f.set(t, f.repo, &linkv1.SetPlanGoalRequest{GoalId: proto.String(second), Title: "Still changeable"}); err != nil {
			t.Fatalf("A line of a full plan must stay changeable: %v", err)
		}
		if lines := f.list(t, f.repo); len(lines) != 100 {
			t.Fatalf("The full plan must hold 100 lines, it holds %d.", len(lines))
		}
	})
}

// TestPlanProjectLink checks the link of a work project to a line: only an open line of the
// project's own repository can be carried, the line shows its newest project, and a removed line
// leaves its projects without a line.
func TestPlanProjectLink(t *testing.T) {
	t.Parallel()
	f := newPlanFixture(t)
	open, err := f.set(t, f.repo, &linkv1.SetPlanGoalRequest{Title: "Open work"})
	if err != nil {
		t.Fatal(err)
	}
	done, err := f.set(t, f.repo, &linkv1.SetPlanGoalRequest{Title: "Done work", State: linkv1.PlanGoalState_PLAN_GOAL_STATE_DONE})
	if err != nil {
		t.Fatal(err)
	}

	if err := f.link(t, f.repo, open); err != nil {
		t.Fatalf("An open line must be linkable: %v", err)
	}
	for name, call := range map[string]func() error{
		"done line":        func() error { return f.link(t, f.repo, done) },
		"other repository": func() error { return f.link(t, f.other, open) },
		"missing line":     func() error { return f.link(t, f.repo, projectMigrationID(t)) },
		"malformed line":   func() error { return f.link(t, f.repo, "not-a-line") },
	} {
		if err := call(); !errors.Is(err, projects.ErrUnknownPlanGoal) {
			t.Errorf("A link to a %s must be refused as an unknown line, got %v.", name, err)
		}
	}
	if _, err := f.insertProject(t, f.other, &open); err == nil {
		t.Fatal("The database must refuse a project that carries a line of another repository.")
	}

	older, err := f.insertProject(t, f.repo, &open)
	if err != nil {
		t.Fatalf("A project with an open line of its repository was refused: %v", err)
	}
	newer, err := f.insertProject(t, f.repo, &open)
	if err != nil {
		t.Fatalf("A second project with the line was refused: %v", err)
	}
	lines := f.list(t, f.repo)
	if len(lines) != 2 || lines[0].GetProjectId() != newer || lines[1].ProjectId != nil {
		t.Fatalf("The line must show its newest project, and a line without a project none. It listed %v.", lines)
	}

	if err := f.remove(t, f.repo, open); err != nil {
		t.Fatalf("A line that projects carry must be removable: %v", err)
	}
	if f.projectLine(t, older) != nil || f.projectLine(t, newer) != nil {
		t.Fatal("A removed line must leave its projects without a line.")
	}
}

// TestPlanOnRepositoriesWatch checks that the repositories watch carries the plan in its snapshot
// and publishes the repository when its plan changes.
func TestPlanOnRepositoriesWatch(t *testing.T) {
	t.Parallel()
	f := newPlanFixture(t)
	first, err := f.set(t, f.repo, &linkv1.SetPlanGoalRequest{Title: "First line", Note: proto.String("a note")})
	if err != nil {
		t.Fatal(err)
	}
	project, err := f.insertProject(t, f.repo, &first)
	if err != nil {
		t.Fatal(err)
	}
	sessions := auth.NewSessions(f.db, auth.Password{})
	base, _ := watchSessionContext(t, sessions)
	client, _ := serveProjectWatch(t, f.db, sessions, base)
	stream := openProjectWatch(t, client)

	var planned *webv1.Repository
	for _, repository := range nextProjectWatch(t, stream, "the snapshot").GetAll().GetRepositories() {
		if repository.GetId() == f.repo {
			planned = repository
		} else if len(repository.GetPlan()) != 0 {
			t.Error("A repository without a plan must carry no lines.")
		}
	}
	if planned == nil || len(planned.GetPlan()) != 1 {
		t.Fatalf("The snapshot must carry the repository's one line, got %v.", planned.GetPlan())
	}
	line := planned.GetPlan()[0]
	if line.GetId() != first || line.GetTitle() != "First line" || line.GetNote() != "a note" ||
		line.GetState() != webv1.PlanGoalState_PLAN_GOAL_STATE_OPEN || line.GetProjectId() != project || line.GetUpdatedAt() == nil {
		t.Fatalf("The snapshot's line must carry every stored field and its project, got %v.", line)
	}

	second, err := f.set(t, f.repo, &linkv1.SetPlanGoalRequest{Title: "Second line", State: linkv1.PlanGoalState_PLAN_GOAL_STATE_DONE})
	if err != nil {
		t.Fatal(err)
	}
	saved := nextProjectWatch(t, stream, "the saved plan").GetSaved()
	if saved.GetId() != f.repo || len(saved.GetPlan()) != 2 || saved.GetPlan()[1].GetId() != second ||
		saved.GetPlan()[1].GetState() != webv1.PlanGoalState_PLAN_GOAL_STATE_DONE || len(saved.GetFolders()) != 1 {
		t.Fatalf("A new line must publish the whole repository with its plan, got %v.", saved)
	}

	if err := f.remove(t, f.repo, first); err != nil {
		t.Fatal(err)
	}
	saved = nextProjectWatch(t, stream, "the removed line").GetSaved()
	if saved.GetId() != f.repo || len(saved.GetPlan()) != 1 || saved.GetPlan()[0].GetId() != second {
		t.Fatalf("A removed line must publish the repository without it, got %v.", saved)
	}
}
