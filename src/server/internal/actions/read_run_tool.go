package actions

import (
	"context"
	"errors"
	"math"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

const toolLogPiece = 8 << 10

// ReadActionRunTool reads a run in the caller's own place. Unknown and out-of-scope runs give
// the same refusal. The log is fetched from the run's machine and stays out of the store.
func (p *Part) ReadActionRunTool(ctx context.Context, tx *store.Tx, agentID string, req *linkv1.ReadActionRunRequest) (*linkv1.CallToolResponse, error) {
	if !validIdentifier(req.GetRunId()) || req.GetJob() > 63 || req.GetStep() > 63 ||
		req.GetOffset() > math.MaxInt64 || req.Step != nil && req.Job == nil || req.Offset != nil && req.Step == nil {
		return readRunRefusal(errInvalid), nil
	}
	var projectID, repositoryID string
	err := tx.QueryRow(ctx, `
SELECT p.id, CASE WHEN p.kind = 'repository' THEN p.repository_id ELSE '' END
FROM agents a JOIN projects p ON p.id = a.project_id AND NOT p.deleted
WHERE a.id = $1`, agentID).Scan(&projectID, &repositoryID)
	if errors.Is(err, pgx.ErrNoRows) {
		return readRunRefusal(errNoRun), nil
	}
	if err != nil {
		return nil, err
	}
	record, err := readRunRecord(ctx, tx, req.GetRunId(), false)
	if errors.Is(err, errNoRun) {
		return readRunRefusal(errNoRun), nil
	}
	if err != nil {
		return nil, err
	}
	if record.place != (place{projectID: projectID}) && record.place != (place{repositoryID: repositoryID}) {
		return readRunRefusal(errNoRun), nil
	}
	runs, err := readRuns(ctx, tx, runFilter{runID: record.id})
	if err != nil {
		return nil, err
	}
	if len(runs) == 0 {
		return readRunRefusal(errNoRun), nil
	}
	run := runs[0]
	result := actionRunProgress(run)
	if req.Job != nil && int(req.GetJob()) >= len(run.GetJobs()) {
		return readRunRefusal(errInvalid), nil
	}
	if jobs := run.GetJobs(); len(jobs) != 0 {
		job := req.GetJob()
		result.Job = proto.Uint32(job)
		for _, step := range jobs[job].GetSteps() {
			result.Steps = append(result.Steps, &linkv1.ActionRunStepStatus{
				Name: clip(step.GetName(), 128), State: linkv1.RunState(step.GetState()), ExitCode: step.ExitCode,
			})
		}
	}
	if req.Step != nil {
		if int(req.GetStep()) >= len(result.GetSteps()) {
			return readRunRefusal(errInvalid), nil
		}
		result.Log = p.actionRunToolLog(ctx, record, req)
	}
	return &linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_ReadActionRun{ReadActionRun: result}}, nil
}

func readRunRefusal(err error) *linkv1.CallToolResponse {
	return &linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_Refusal{
		Refusal: &linkv1.ToolRefusal{Kind: linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST, Sentence: err.Error()},
	}}
}

func actionRunProgress(run *lgtmv1.ActionRun) *linkv1.ReadActionRunResult {
	out := &linkv1.ReadActionRunResult{
		RunId: run.GetId(), Path: run.GetPath(), Commit: run.GetCommit(),
		State: linkv1.RunState(run.GetState()), Reason: run.GetReason(),
	}
	for _, job := range run.GetJobs() {
		name := job.GetName()
		if name == "" {
			name = job.GetId()
		}
		out.Jobs = append(out.Jobs, &linkv1.ActionRunJobStatus{Name: clip(name, 128), State: linkv1.RunState(job.GetState())})
	}
	return out
}

func (p *Part) actionRunToolLog(ctx context.Context, r runRecord, req *linkv1.ReadActionRunRequest) *linkv1.ActionRunLogPart {
	// The tool call holds its caller's machine lock. The service stream needs no lock to
	// return bytes. Keep the wait short so that reports can resume if the stream stalls.
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	offset := req.GetOffset()
	log, err := p.readActionLog(ctx, r, req.GetJob(), req.GetStep(), offset, toolLogPiece)
	part := &linkv1.ActionRunLogPart{NextOffset: offset}
	if err != nil {
		part.Error = publicError(err).Error()
		return part
	}
	part.Text = strings.ToValidUTF8(string(log.GetData()), "?")
	part.NextOffset += uint64(len(log.GetData()))
	part.Size = log.GetSize()
	part.Gone = log.GetGone()
	return part
}
