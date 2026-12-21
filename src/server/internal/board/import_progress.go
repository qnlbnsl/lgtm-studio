package board

import (
	"bytes"
	"context"
	"errors"
	"slices"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/acceptance"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/api"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/testdefinition"
)

// The option of the coverage question that leaves the interface out of the import. See requests/import_choice.go.
const skipInterfaceOption = 3

// GetImportProgress counts what an import project has recorded and verified, from the records that the
// server already keeps. A screen counts as verified only when the browser check of its review finds
// nothing missing, never from the raw observation rows.
func (s *Service) GetImportProgress(ctx context.Context, req *connect.Request[webv1.GetImportProgressRequest]) (*connect.Response[webv1.GetImportProgressResponse], error) {
	if _, ok := api.SessionVerifier(ctx); !ok {
		return nil, errSignIn
	}
	project := req.Msg.GetProjectId()
	if !validID(project) {
		return nil, errInvalidID
	}
	response := &webv1.GetImportProgressResponse{}
	err := s.board.db.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		return importProgress(ctx, tx, project, response)
	})
	if err != nil {
		return nil, writeError(err)
	}
	return connect.NewResponse(response), nil
}

func importProgress(ctx context.Context, q querier, project string, out *webv1.GetImportProgressResponse) error {
	if err := screenMeasures(ctx, q, project, out); err != nil {
		return err
	}
	mapped, run, err := importTests(ctx, q, project)
	if err != nil {
		return err
	}
	out.TestsMapped = &webv1.ImportMeasure{Count: uint32(mapped)}
	out.TestsRun = &webv1.ImportMeasure{Count: uint32(run), Total: uint32(mapped), TotalKnown: mapped > 0}
	out.LeftOut, err = importLeftOut(ctx, q, project)
	return err
}

func screenMeasures(ctx context.Context, q querier, project string, out *webv1.GetImportProgressResponse) error {
	rows, err := q.Query(ctx, "SELECT id,goal FROM sprints WHERE project_id=$1", project)
	if err != nil {
		return err
	}
	type sprintGoal struct{ id, goal string }
	sprints, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (sprintGoal, error) {
		var g sprintGoal
		return g, row.Scan(&g.id, &g.goal)
	})
	if err != nil {
		return err
	}
	inventoried := map[string]bool{}
	for _, sp := range sprints {
		text, err := importStageOutput(ctx, q, sp.id, "inventory")
		if err != nil {
			return err
		}
		for _, id := range inventoryScreens(text) {
			inventoried[id] = true
		}
	}
	var raw []byte
	err = q.QueryRow(ctx, "SELECT record FROM mockup_revisions WHERE scope=$1 ORDER BY revision DESC LIMIT 1", "project:"+project).Scan(&raw)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	var record linkv1.RecordMocksRequest
	if err == nil && proto.Unmarshal(raw, &record) != nil {
		record.Reset()
	}
	recorded := map[string]bool{}
	for _, page := range record.Screens {
		recorded[page.Id] = true
	}
	counted := 0
	for id := range inventoried {
		if recorded[id] {
			counted++
		}
	}
	if len(inventoried) == 0 {
		counted = len(recorded)
	}
	out.ScreensRecorded = &webv1.ImportMeasure{Count: uint32(counted), Total: uint32(len(inventoried)), TotalKnown: len(inventoried) > 0}

	verified := map[string]bool{}
	exclusions, err := importExclusions(ctx, q, project)
	if err != nil {
		return err
	}
	reviews, err := q.Query(ctx, `SELECT r.sprint_id,r.submission,r.scope_sha256 FROM import_reviews r JOIN sprints s ON s.id=r.sprint_id WHERE s.project_id=$1`, project)
	if err != nil {
		return err
	}
	type bound struct {
		sprint     string
		submission int
		scope      []byte
	}
	bounds, err := pgx.CollectRows(reviews, func(row pgx.CollectableRow) (bound, error) {
		var b bound
		return b, row.Scan(&b.sprint, &b.submission, &b.scope)
	})
	if err != nil {
		return err
	}
	for _, b := range bounds {
		i := slices.IndexFunc(sprints, func(g sprintGoal) bool { return g.id == b.sprint })
		if i < 0 {
			continue
		}
		checks := acceptance.Checks("sprint/"+b.sprint, sprints[i].goal, "")
		// A review of an older scope proves nothing about the scope of today.
		current, err := importSnapshot(ctx, q, project, b.sprint, checks, exclusions)
		if err != nil {
			return err
		}
		if !bytes.Equal(current[:], b.scope) {
			continue
		}
		result, err := browserCheck(ctx, q, project, b.sprint, b.submission, b.scope, checks)
		if err != nil {
			return err
		}
		if result.repair {
			continue
		}
		for id, ok := range result.screens {
			if ok && recorded[id] {
				verified[id] = true
			}
		}
	}
	out.ScreensVerified = &webv1.ImportMeasure{Count: uint32(len(verified)), Total: uint32(len(recorded)), TotalKnown: len(recorded) > 0}
	return nil
}

// importLeftOut reads what the owner's answers left out of the import: the products that the owner
// unchecked, test settings kept to discovery, and an interface that the owner skipped. It reads the
// durable request records, so it still answers after the request feed has dropped the closed requests.
func importLeftOut(ctx context.Context, q querier, project string) ([]*webv1.ImportLeftOut, error) {
	var left []*webv1.ImportLeftOut
	rows, err := q.Query(ctx, `SELECT c.kind,r.body,r.answer FROM import_choices c JOIN requests r ON r.id=c.request_id AND r.project_id=c.project_id
 WHERE c.project_id=$1 AND c.kind IN ('products','coverage') AND NOT r.open AND r.outcome=$2 AND r.answer IS NOT NULL ORDER BY c.kind`,
		project, int16(webv1.RequestOutcome_REQUEST_OUTCOME_ANSWERED))
	if err != nil {
		return nil, err
	}
	type choice struct {
		kind         string
		body, answer []byte
	}
	choices, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (choice, error) {
		var c choice
		return c, row.Scan(&c.kind, &c.body, &c.answer)
	})
	if err != nil {
		return nil, err
	}
	for _, c := range choices {
		var question linkv1.QuestionAsked
		var answer webv1.RequestAnswer
		if proto.Unmarshal(c.body, &question) != nil || proto.Unmarshal(c.answer, &answer) != nil || len(question.Questions) == 0 {
			continue
		}
		options := question.Questions[0].Options
		var picked []uint32
		if given := answer.GetAnswers().GetAnswers(); len(given) > 0 {
			picked = given[0].Options
		}
		switch c.kind {
		case "products":
			for i, option := range options {
				if !slices.Contains(picked, uint32(i)) {
					left = append(left, &webv1.ImportLeftOut{Kind: "product", Label: option.Label})
				}
			}
		case "coverage":
			if slices.Contains(picked, skipInterfaceOption) && len(options) > skipInterfaceOption {
				left = append(left, &webv1.ImportLeftOut{Kind: "interface", Label: "interface", Answer: options[skipInterfaceOption].Label})
			}
		}
	}
	var testing string
	err = q.QueryRow(ctx, "SELECT coalesce((SELECT testing FROM import_options WHERE project_id=$1),'')", project).Scan(&testing)
	if err != nil {
		return nil, err
	}
	if testing == "discover" {
		left = append(left, &webv1.ImportLeftOut{Kind: "tests", Label: "tests", Answer: "Discover only"})
	}
	return left, nil
}

// importTests counts the tests of an import project. Mapped is the number of distinct tests that the test
// definition of the import lists in its index, taken from the staged definition when the import has one and
// from the repository's approved definition otherwise. Run is how many of those tests a run of the project has
// reported a result for. The repository's own test total is not recorded.
func importTests(ctx context.Context, q querier, project string) (mapped, run int, err error) {
	var text, repository string
	err = q.QueryRow(ctx, `SELECT coalesce((SELECT o.test_definition FROM import_options o WHERE o.project_id=p.id),''),p.repository_id
 FROM projects p WHERE p.id=$1`, project).Scan(&text, &repository)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, 0, nil
	}
	if err != nil {
		return 0, 0, err
	}
	if text == "" {
		err = q.QueryRow(ctx, "SELECT coalesce((SELECT definition FROM test_definitions WHERE repository_id=$1),'')", repository).Scan(&text)
		if err != nil {
			return 0, 0, err
		}
	}
	definition, err := testdefinition.Parse(text)
	if err != nil {
		// A definition that does not parse maps nothing.
		return 0, 0, nil
	}
	items := map[string]bool{}
	for _, suite := range definition.Suites {
		for _, entry := range suite.Index {
			for _, item := range entry.Items {
				items[item] = true
			}
		}
	}
	rows, err := q.Query(ctx, `SELECT DISTINCT r.item FROM test_results r JOIN test_runs t ON t.id=r.run_id WHERE t.project_id=$1`, project)
	if err != nil {
		return 0, 0, err
	}
	reported, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return 0, 0, err
	}
	for _, item := range reported {
		if items[item] {
			run++
		}
	}
	return len(items), run, nil
}
