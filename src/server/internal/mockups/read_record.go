package mockups

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
)

// The authenticated agent determines both scopes. Never accept a checkout,
// machine, repository or project from the model.
func (s *Service) readDesignRecord(ctx context.Context, q querier, work designWork, req *linkv1.ReadDesignRecordRequest) (*linkv1.CallToolResponse, error) {
	c := work.c
	t := c.target
	var revision uint64
	var record proto.Message
	var err error
	switch req.GetKind() {
	case "verify_design":
		var saved designRevision
		saved, err = selectStoredDesign(ctx, q, t.repositoryID)
		if err == nil {
			if req.GetCursor() != "" {
				return toolRefusal(errInvalid)
			}
			proof, err := outsideDesign(ctx, s, work, "verify", saved.number, func(ctx context.Context) (designEvidence, error) {
				return s.verifyDesign(ctx, saved), nil
			}, "")
			if err != nil {
				return toolRefusal(err)
			}
			if proof == nil {
				return &linkv1.CallToolResponse{}, nil
			}
			evidence, err := json.Marshal(proof)
			if err != nil {
				return nil, err
			}
			return &linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_ReadDesignRecord{ReadDesignRecord: &linkv1.ReadDesignRecordResult{Revision: saved.number, Fragment: string(evidence)}}}, nil
		}
	case "design":
		var saved designRevision
		saved, err = selectDesign(ctx, q, t.repositoryID)
		if err == nil {
			file := designFile(saved.record)
			file.Outdated = saved.outdated
			if needsDesignValues(file) {
				values, err := outsideDesign(ctx, s, work, "values", saved.number, func(ctx context.Context) ([]*webv1.DesignValue, error) {
					return s.designValues(ctx, saved.place, file)
				}, "")
				if err != nil {
					return toolRefusal(err)
				}
				if values == nil {
					return &linkv1.CallToolResponse{}, nil
				}
				file.Values = *values
			}
			revision, record = saved.number, file
		}
	case "original":
		return readOriginal(ctx, q, t, req)
	case "mockups":
		var saved mockRevision
		saved, err = selectMock(ctx, q, t.key(), "", 0)
		if err == nil {
			revision, record = uint64(saved.number), saved.record
		}
	case "review_evidence":
		return recordReply(assignmentEvidencePage(ctx, q, t.projectID, c.agent, req))
	case "interface":
		text, results, err := board.ReviewedInterface(ctx, q, t.projectID, c.agent)
		if err != nil {
			return nil, err
		}
		return recordReply(textPage(req, 0, []byte(text), results...))
	default:
		return toolRefusal(errInvalid)
	}
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}
	return recordReply(recordPage(req, revision, record))
}

// The agent can page only its own currently unanswered assignment. The
// cursor covers the exact frozen bytes including assignment and manifest.
func assignmentEvidencePage(ctx context.Context, q querier, project, worker string, req *linkv1.ReadDesignRecordRequest) (*linkv1.ReadDesignRecordResult, error) {
	var data []byte
	var assignment, manifest string
	var repair bool
	err := q.QueryRow(ctx, `SELECT c.pending,w.assignment_id,c.manifest,false FROM import_review_workers w
 JOIN import_candidate_reviews c ON c.project_id=w.project_id AND c.manifest=w.manifest
 WHERE w.project_id=$1 AND w.worker_id=$2 AND w.answer IS NULL AND c.verdict='' AND c.problem=''
 UNION ALL SELECT c.pending,w.assignment_id,c.manifest,true FROM import_repair_workers w
 JOIN import_candidate_reviews c ON c.project_id=w.project_id AND c.manifest=w.manifest
 WHERE w.project_id=$1 AND w.worker_id=$2 AND w.worker_id<>'' AND w.answer IS NULL AND NOT w.handed_off
 AND c.problem<>'' AND c.verdict='' AND c.review IS NOT NULL`, project, worker).Scan(&data, &assignment, &manifest, &repair)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errInvalid
	}
	if err != nil {
		return nil, err
	}
	var progress linkv1.ImportReviewProgress
	if proto.Unmarshal(data, &progress) != nil || progress.Manifest != manifest {
		return nil, errInvalid
	}
	if repair {
		for _, a := range progress.Repairs {
			if a.Id == assignment && len(a.Evidence) > 0 {
				return textPage(req, 0, a.Evidence)
			}
		}
		return nil, errInvalid
	}
	for _, a := range progress.Assignments {
		if a.Id == assignment && len(a.Evidence) > 0 {
			return textPage(req, 0, a.Evidence)
		}
	}
	return nil, errInvalid
}

func recordReply(page *linkv1.ReadDesignRecordResult, err error) (*linkv1.CallToolResponse, error) {
	if errors.Is(err, errInvalid) {
		return &linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_Refusal{Refusal: &linkv1.ToolRefusal{
			Kind: linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST, Sentence: "The record changed or the cursor is invalid. Read again without a cursor.",
		}}}, nil
	}
	if err != nil {
		return nil, err
	}
	return &linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_ReadDesignRecord{ReadDesignRecord: page}}, nil
}

const recordPageBytes = 8192

func recordPage(req *linkv1.ReadDesignRecordRequest, revision uint64, record proto.Message) (*linkv1.ReadDesignRecordResult, error) {
	result := &linkv1.ReadDesignRecordResult{Revision: revision}
	if record == nil {
		if req.GetCursor() != "" {
			return nil, errInvalid
		}
		return result, nil
	}
	raw, err := (protojson.MarshalOptions{UseProtoNames: true}).Marshal(record)
	if err != nil {
		return nil, err
	}
	// Proto JSON can vary in whitespace across processes. Bind every page to
	// the exact compact bytes so a concurrent edit cannot splice two records.
	var compact bytes.Buffer
	if err := json.Compact(&compact, raw); err != nil {
		return nil, err
	}
	return textPage(req, revision, compact.Bytes())
}

// textPage cuts one page out of a text and the live lines after it. The cursor holds the digest of the
// text alone, because a line can change between two pages. Behind the text it counts whole lines.
func textPage(req *linkv1.ReadDesignRecordRequest, revision uint64, data []byte, live ...string) (*linkv1.ReadDesignRecordResult, error) {
	result := &linkv1.ReadDesignRecordResult{Revision: revision}
	key := fmt.Sprintf("%s:%d:%x", req.Kind, revision, sha256.Sum256(data))
	start, last := 0, len(data)+len(live)
	if cursor := req.GetCursor(); cursor != "" {
		n, token, _ := strings.Cut(cursor, ":")
		var err error
		start, err = strconv.Atoi(n)
		if err != nil || token != key || start <= 0 || start >= last || start < len(data) && !utf8.RuneStart(data[start]) {
			return nil, errInvalid
		}
	}
	next := start
	if start < len(data) {
		next = min(start+recordPageBytes, len(data))
		for next < len(data) && !utf8.RuneStart(data[next]) {
			next--
		}
		result.Fragment = string(data[start:next])
	}
	for ; next >= len(data) && next < last; next++ {
		line := live[next-len(data)]
		if result.Fragment != "" && len(result.Fragment)+len(line) > recordPageBytes {
			break
		}
		result.Fragment += line
	}
	if next < last {
		result.NextCursor = proto.String(strconv.Itoa(next) + ":" + key)
	}
	return result, nil
}

// Run the same pre-write validation and committed editor read as Studio.
// The only editor command is a fixed, non-mutating parser operation.
type designEvidence struct {
	Commit          string `json:"commit"`
	PathsVerified   bool   `json:"paths_verified"`
	MissingRejected bool   `json:"missing_source_rejected"`
	SHA256          string `json:"drawing_sha256,omitempty"`
	Editor          string `json:"openpencil"`
	Pages           int    `json:"pages"`
}

func (s *Service) verifyDesign(ctx context.Context, saved designRevision) designEvidence {
	d := saved.record
	report := designEvidence{Commit: d.Commit, Editor: "not checked"}
	if s.validateDesign(ctx, saved.place, d) != nil {
		return report
	}
	report.PathsVerified = true
	// A Git blob cannot have a child. Replace the supporting list so this
	// check still exercises resolution when all 128 slots are already used.
	probe := &linkv1.RecordDesignRequest{Commit: d.Commit, File: d.File, SourcePaths: []string{d.File + "/missing-source"}}
	report.MissingRejected = errors.Is(s.validateDesign(ctx, saved.place, probe), errMissingPath)
	ext := strings.ToLower(path.Ext(d.File))
	if ext != ".fig" && ext != ".pen" {
		report.Editor = "unsupported format"
		return report
	}
	data, err := s.readEditorFile(ctx, editorFile{read: saved.place, name: d.File, commit: d.Commit})
	if err != nil || len(data) == 0 {
		report.Editor = "committed file unreadable"
		return report
	}
	report.SHA256 = fmt.Sprintf("%x", sha256.Sum256(data))
	result, edited, err := s.runOpenPencil(ctx, openPencilInput{Operation: "call", Tool: "list_pages", Arguments: json.RawMessage("{}")}, ext, data)
	var parsed struct {
		Pages []json.RawMessage `json:"pages"`
	}
	switch {
	case errors.Is(err, errPencilUnavailable):
		report.Editor = "unavailable"
	case err != nil || edited != nil || json.Unmarshal(result, &parsed) != nil || parsed.Pages == nil:
		report.Editor = "could not list pages"
	default:
		report.Editor = "listed pages"
		report.Pages = len(parsed.Pages)
	}
	return report
}
