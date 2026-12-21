package requests

import (
	"context"
	"errors"
	"io/fs"
	"slices"
	"strings"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/api"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/importscope"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/testruns"
)

// SetExtrasNotice wakes the lead when Finish did not deliver a question answer.
func (s *Service) SetExtrasNotice(notify AgentMessageFunc) { s.notifyExtras = notify }

func validExtras(msg *web.FinishImportExtrasRequest) bool {
	e := msg.GetExtras()
	if e == nil || len(e.Suites) > 0 || len(e.Cells) > 1024 {
		return false
	}
	switch e.Path {
	case web.ImportExtras_PATH_CHOOSE_NOW, web.ImportExtras_PATH_SKIP:
		if msg.TestsAsYouGo || msg.ScreensAsYouGo {
			return false
		}
	case web.ImportExtras_PATH_AS_YOU_GO:
		if !msg.TestsAsYouGo && !msg.ScreensAsYouGo {
			return false
		}
	default:
		return false
	}
	seen := map[web.ImportPart]map[string]bool{web.ImportPart_IMPORT_PART_TESTS: {}, web.ImportPart_IMPORT_PART_INTERFACE: {}}
	for _, c := range e.Cells {
		paths := seen[c.GetPart()]
		if paths == nil || !fs.ValidPath(c.Component) || !cleanText(c.Component, 1024) || paths[c.Component] {
			return false
		}
		if c.Selected && e.Path != web.ImportExtras_PATH_CHOOSE_NOW {
			return false
		}
		paths[c.Component] = true
	}
	return true
}

// FinishImportExtras uses one receipt for the project settings, the baseline
// authorization, and the answer and delivery of the current scope question.
func (s *Service) FinishImportExtras(ctx context.Context, req *connect.Request[web.FinishImportExtrasRequest]) (*connect.Response[web.FinishImportExtrasResponse], error) {
	if _, ok := api.SessionVerifier(ctx); !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, errors.New("Sign in to continue."))
	}
	keys := req.Header().Values(store.RequestKeyHeader)
	if len(keys) != 1 || keys[0] == "" {
		return nil, writeError(store.ErrInvalidRequestKey)
	}
	msg := req.Msg
	if !requestID.MatchString(msg.GetProjectId()) || !validExtras(msg) {
		return nil, writeError(errNotOffered)
	}
	data, err := proto.MarshalOptions{Deterministic: true}.Marshal(msg)
	if err != nil {
		return nil, writeError(errInternal)
	}
	receipt := store.Request{Key: keys[0], Caller: requestOwner, Procedure: lgtmv1connect.RequestServiceFinishImportExtrasProcedure, ReceiptSafe: true, FingerprintVersion: 1, Fingerprints: map[int16][]byte{1: data}}
	reply, err := s.store.WriteOnce(ctx, receipt, func(ctx context.Context, tx *store.Tx) ([]byte, error) {
		result, err := s.finishExtras(ctx, tx, msg)
		if err != nil {
			return nil, err
		}
		return proto.Marshal(result)
	})
	if err != nil {
		return nil, writeError(err)
	}
	var result web.FinishImportExtrasResponse
	if err := proto.Unmarshal(reply, &result); err != nil {
		return nil, writeError(errInternal)
	}
	return connect.NewResponse(&result), nil
}

func (s *Service) finishExtras(ctx context.Context, tx *store.Tx, msg *web.FinishImportExtrasRequest) (*web.FinishImportExtrasResponse, error) {
	id := msg.ProjectId
	var machine, lead, raw, definition, testing, parts string
	var tests, screens bool
	if err := tx.QueryRow(ctx, `SELECT machine_id FROM projects WHERE id=$1 AND kind='import' AND NOT archived AND NOT deleted`, id).Scan(&machine); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, errNoRequest
		}
		return nil, err
	}
	if _, err := s.registry.Lock(ctx, tx, machine); err != nil {
		return nil, err
	}
	// importForm takes the same project lock before creating a serial question.
	err := tx.QueryRow(ctx, `SELECT p.lead_agent_id,p.import_extras,p.import_tests_as_you_go,p.import_screens_as_you_go,o.test_definition,o.testing,o.parts
 FROM projects p JOIN import_options o ON o.project_id=p.id
 WHERE p.id=$1 AND p.machine_id=$2 AND p.kind='import' AND p.import_start_commit IS NOT NULL AND NOT p.archived AND NOT p.deleted FOR UPDATE`, id, machine).Scan(&lead, &raw, &tests, &screens, &definition, &testing, &parts)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errNotWaiting
	}
	if err != nil {
		return nil, err
	}
	e := proto.CloneOf(msg.Extras)
	result := &web.FinishImportExtrasResponse{Extras: e, TestsAsYouGo: msg.TestsAsYouGo, ScreensAsYouGo: msg.ScreensAsYouGo}
	if raw != "" {
		saved, err := importscope.DecodeExtras(raw)
		if err != nil {
			return nil, err
		}
		e.Suites = saved.Suites
		if !proto.Equal(e, saved) || tests != msg.TestsAsYouGo || screens != msg.ScreensAsYouGo {
			return nil, errNotWaiting
		}
		return result, nil
	}
	var defining bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM project_stages WHERE project_id=$1 AND phase_id='define')`, id).Scan(&defining); err != nil {
		return nil, err
	}
	if !defining || testing != "" {
		return nil, errNotWaiting
	}
	var kind, request string
	err = tx.QueryRow(ctx, `SELECT c.kind,r.id FROM import_choices c JOIN requests r ON r.id=c.request_id AND r.project_id=c.project_id WHERE c.project_id=$1 AND r.open`, id).Scan(&kind, &request)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}
	if kind == "products" {
		return nil, errNotWaiting
	}

	if err := checkProductCells(ctx, tx, id, e); err != nil {
		return nil, err
	}
	allowed := strings.Split(parts, ",")
	hasTests := len(selectedPaths(e, web.ImportPart_IMPORT_PART_TESTS)) > 0
	hasUI := len(selectedPaths(e, web.ImportPart_IMPORT_PART_INTERFACE)) > 0
	if parts != "" {
		if (msg.TestsAsYouGo || hasTests) && !slices.Contains(allowed, "tests") {
			return nil, errNotOffered
		}
		if (msg.ScreensAsYouGo || hasUI) && !slices.Contains(allowed, "interface") {
			return nil, errNotOffered
		}
	}
	if definition != "" && hasTests {
		d, err := testruns.ParseDefinition(definition)
		if err != nil {
			return nil, err
		}
		e.Suites = testruns.SelectedSuites(d.Suites, e.Cells)
	}
	// A testing question already froze the previous definition when presented.
	// Otherwise stage it here before authorizing any execution.
	if kind != "testing" {
		policy := "discover"
		if len(e.Suites) > 0 {
			if _, _, err := testruns.StageQuestion(ctx, tx, id); err != nil {
				return nil, err
			}
			policy = "baseline"
		}
		if _, err := tx.Exec(ctx, "UPDATE import_options SET testing=$2 WHERE project_id=$1", id, policy); err != nil {
			return nil, err
		}
	}
	encoded, err := protojson.Marshal(e)
	if err != nil {
		return nil, err
	}
	if _, err = tx.Exec(ctx, `UPDATE projects SET import_extras=$2,import_tests_as_you_go=$3,import_screens_as_you_go=$4 WHERE id=$1`, id, string(encoded), msg.TestsAsYouGo, msg.ScreensAsYouGo); err != nil {
		return nil, err
	}
	if err = tx.RecordOnce(store.ChangeRef{Topic: "projects", Key: id, Change: store.Saved}); err != nil {
		return nil, err
	}

	if a := extrasAnswer(kind, e); a != nil {
		answer := &web.AnswerRequestRequest{RequestId: request, Answer: &web.AnswerRequestRequest_Answers{Answers: &web.QuestionAnswers{Answers: []*web.QuestionAnswer{a}}}}
		if _, err := s.answerInWrite(ctx, tx, answer); err != nil {
			return nil, err
		}
	} else if kind == "" && s.notifyExtras != nil {
		if err := s.notifyExtras(ctx, tx, machine, lead, lead, "The owner confirmed Extras. Use read_import_extras before continuing the import."); err != nil {
			return nil, err
		}
	}
	return result, nil
}

func selectedPaths(e *web.ImportExtras, part web.ImportPart) []string {
	var paths []string
	for _, c := range e.Cells {
		if c.Selected && c.Part == part {
			paths = append(paths, c.Component)
		}
	}
	return paths
}

// The canonical preview is a free-text decision. No arbitrary option index
// can stand for a different strategy, even if the lead suggested it.
func extrasAnswer(kind string, e *web.ImportExtras) *web.QuestionAnswer {
	ui := selectedPaths(e, web.ImportPart_IMPORT_PART_INTERFACE)
	option := func(i uint32) *web.QuestionAnswer { return &web.QuestionAnswer{Options: []uint32{i}} }
	switch kind {
	case "testing":
		if len(e.Suites) > 0 {
			return option(2)
		}
		return option(0)
	case "coverage":
		if len(ui) == 0 {
			return option(3)
		}
		a := option(2)
		text := strings.Join(ui, ", ")
		if len(text) > maxAnswerText {
			text = "The selected interface paths are in read_import_extras."
		}
		a.Text = &text
		return a
	case "design_source":
		if len(ui) > 0 {
			return option(1)
		}
		return option(2)
	case "previews":
		text := "No previews up front."
		if len(ui) > 0 {
			text = "The product runs with sample data for the selected components only. Any different strategy requires a separate owner decision."
		}
		return &web.QuestionAnswer{Text: &text}
	}
	return nil
}

// A stale watch must not reintroduce an excluded product. The import choice
// remains authoritative even if the website's closed-request window has moved on.
func checkProductCells(ctx context.Context, tx *store.Tx, project string, e *web.ImportExtras) error {
	var id string
	err := tx.QueryRow(ctx, `SELECT request_id FROM import_choices WHERE project_id=$1 AND kind='products'`, project).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	record, found, err := readOne(ctx, tx, id)
	if err != nil {
		return err
	}
	questions := record.GetQuestion().GetQuestions()
	answers := record.GetAnswer().GetAnswers().GetAnswers()
	if !found || record.GetProjectId() != project || len(questions) != 1 || len(answers) != 1 {
		return errNotWaiting
	}
	allowed := map[string]bool{}
	for _, i := range answers[0].Options {
		if int(i) >= len(questions[0].Options) {
			return errNotOffered
		}
		for _, path := range questions[0].Options[i].ComponentPaths {
			allowed[path] = true
		}
	}
	for _, cell := range e.Cells {
		if !allowed[cell.Component] {
			return errNotOffered
		}
	}
	return nil
}
