package architecture

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/architecture/graph"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// A design review of a blueprint, from the parity work of 2026-12-18 (see the specification,
// "A design review answers on a blueprint"). A person asks for a review of the version of the
// blueprint that the page shows. The dedicated agent reads that version and its specification in
// its first message, and nothing else: in a review, the server answers only
// architecture_submit_review, so the agent can neither look up a scan nor read the checkout, which
// may not exist. Its findings are checked with graph.CheckReview against the areas of the version.
//
// A review job is a blueprint job with review set, so it shares the path of a blueprint: it scans
// nothing, runs as the one job of the repository, and keeps Undo waiting. A saved review is kept
// apart from the scanned graphs and from the versions of the blueprint. It is stale when the
// blueprint has another newest version than the one it read.

// keptReviews is how many design reviews of its blueprint a repository keeps.
const keptReviews = 10

// The sentences of a review job.
const (
	activityReview       = "The agent reviews the blueprint against its specification."
	activityReviewNudged = "The agent was reminded to submit its review."
	activityReviewSaving = "Checking the review and saving it."

	sentenceReviewNoStart = "The agent could not start, so no review was made."
	sentenceReviewTurn    = "The agent's turn did not finish, so no review was made."
	sentenceReviewNoPlan  = "The agent ended two turns without submitting a review, also after a reminder."
	sentenceReviewLate    = "The agent did not submit a review in time."
	sentenceReviewRefused = "The server refused the agent's review on every attempt."
	sentenceReviewGone    = "The reviewed version of the blueprint is no longer kept."

	toolReviewOnly = "This conversation reviews the blueprint and the specification in its messages. Only architecture_submit_review is available."
	toolNoReview   = "No review of a blueprint is running, so a review cannot be submitted."
	toolReviewDone = "The review was already accepted. It is being saved."
)

var (
	errReviewRunning = store.NewDomainError("Another analysis, blueprint or review is running. A review starts after it ends.")
	errReviewVersion = store.NewDomainError("The blueprint has a newer version than the one shown. Review the newest version.")
)

// reviewText says who the agent of a review is and what it may use.
const reviewText = `You are the Architecture agent of this repository in LGTM Studio. Your task now is a design review of a blueprint.

A blueprint is a map of a product that is planned before its code exists. Below are the blueprint, as the plan that was accepted, and the specification that it was planned from. Review the blueprint against the specification, as an experienced architect would before anyone builds it.

Read the blueprint and the specification only. Do not list, search or read the checkout, do not run shell commands, do not edit files, and do not use any tool other than architecture_submit_review. Do not ask the person questions.

Look for five kinds of finding:
- missing_part: a responsibility that the specification needs and that no planned part holds. Name the planned part that would hold it or call it.
- unclear_responsibility: a planned part whose summary is vague, or that overlaps another part.
- risky_dependency: a planned link, or a missing one, that couples two parts too tightly, makes one part a single point of failure, or reverses the direction of a call. Name the parts on both ends, with item_id and to_item_id.
- specification_gap: a requirement of the specification that the blueprint does not meet.
- open_question: a choice about a planned part that the specification leaves open and that must be settled before the part is built.

Call architecture_submit_review once with a summary of one to three sentences and at most 40 findings, the most important first. Each finding has a kind, the area identifier of the planned part in item_id, a title of a few words, and a detail of one or two sentences on why it matters. A sound blueprint may have no findings. The server checks that every finding names a planned part, and names each problem by its field. Repair those fields and submit the whole review again. You have 4 attempts. When the review is accepted, answer in one short sentence and stop.`

// reviewNudge reminds an agent that ended its turn without a review.
const reviewNudge = `Your turn ended and the server has no accepted review from you.
Call architecture_submit_review now with a summary and the findings, each naming a planned part by its area identifier.
When the server refuses the review, repair the fields that it names and submit again.`

// reviewOpening is the first message of the agent of a review: the instructions, the reviewed
// version and its specification. The specification comes last, because a message that is too long
// loses its end.
func reviewOpening(job jobRow, plan *lgtmv1.ArchitecturePlan) string {
	var out strings.Builder
	out.WriteString(reviewText)
	if encoded, err := (protojson.MarshalOptions{UseProtoNames: true}).Marshal(plan); err == nil {
		out.WriteString("\n\nThe blueprint:\n")
		out.Write(encoded)
	}
	if job.specificationPath != "" {
		out.WriteString("\n\nThe specification, from " + job.specificationPath + ":\n")
	} else {
		out.WriteString("\n\nThe specification:\n")
	}
	out.WriteString(job.specification)
	return fit(out.String())
}

// planWords are the sentences of the agent's step of a blueprint job, which differ for a review.
type planWords struct {
	nudge, nudged, saving       string
	noStart, turn, noPlan, late string
}

func wordsOf(job jobRow) planWords {
	if job.review {
		return planWords{reviewNudge, activityReviewNudged, activityReviewSaving,
			sentenceReviewNoStart, sentenceReviewTurn, sentenceReviewNoPlan, sentenceReviewLate}
	}
	return planWords{blueprintNudge, activityBlueprintNudged, activityBlueprintSaving,
		sentenceBlueprintNoStart, sentenceBlueprintTurn, sentenceBlueprintNoPlan, sentenceBlueprintLate}
}

// reviewRow is one saved review as the database holds it.
type reviewRow struct {
	id, repositoryID, jobID string
	seq                     int64
	createdAt               time.Time
	blueprintID             string
	blueprintVersion        int64
	review                  []byte
}

const reviewColumns = `id, repository_id, seq, job_id, created_at, blueprint_id, blueprint_version, review`

// reviewFor reads the review to show with the newest version of a blueprint: the newest review of
// that version, and the newest review of the repository otherwise. It returns false without one.
func reviewFor(ctx context.Context, q querier, repositoryID, blueprintID string) (reviewRow, bool, error) {
	var r reviewRow
	err := q.QueryRow(ctx, `
SELECT `+reviewColumns+` FROM architecture_blueprint_reviews WHERE repository_id = $1
ORDER BY CASE WHEN blueprint_id = $2 THEN 0 ELSE 1 END, seq DESC LIMIT 1`, repositoryID, blueprintID).Scan(
		&r.id, &r.repositoryID, &r.seq, &r.jobID, &r.createdAt, &r.blueprintID, &r.blueprintVersion, &r.review)
	if errors.Is(err, pgx.ErrNoRows) {
		return reviewRow{}, false, nil
	}
	return r, err == nil, err
}

// insertReview saves a review and keeps the newest keptReviews. The caller holds the repository's lock.
func insertReview(ctx context.Context, tx *store.Tx, r *reviewRow) error {
	if err := tx.QueryRow(ctx, `SELECT coalesce(max(seq), 0) + 1 FROM architecture_blueprint_reviews WHERE repository_id = $1`, r.repositoryID).Scan(&r.seq); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
INSERT INTO architecture_blueprint_reviews (id, repository_id, seq, job_id, created_at, blueprint_id, blueprint_version, review)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`,
		r.id, r.repositoryID, r.seq, r.jobID, r.createdAt, r.blueprintID, r.blueprintVersion, blobArg(r.review)); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `DELETE FROM architecture_blueprint_reviews WHERE repository_id = $1 AND seq <= $2`, r.repositoryID, r.seq-keptReviews)
	return err
}

// reviewView is a saved review as the page receives it beside the newest version of the blueprint.
func reviewView(r reviewRow, newestID string) *lgtmv1.ArchitectureReview {
	draft := &lgtmv1.ArchitectureReviewDraft{}
	if proto.Unmarshal(r.review, draft) != nil {
		return nil
	}
	return &lgtmv1.ArchitectureReview{
		BlueprintId: r.blueprintID, Version: clamp32(r.blueprintVersion), Stale: r.blueprintID != newestID,
		Summary: draft.GetSummary(), Findings: draft.GetFindings(), CreatedAt: timestamppb.New(r.createdAt), JobId: r.jobID,
	}
}

// StartArchitectureReview starts the one job of a repository that reviews the newest version of its
// blueprint. While another job runs, it refuses, because a review reads one version and nothing may
// change it meanwhile.
func (s *Service) StartArchitectureReview(ctx context.Context, req *connect.Request[lgtmv1.StartArchitectureReviewRequest]) (*connect.Response[lgtmv1.StartArchitectureReviewResponse], error) {
	msg := req.Msg
	repositoryID := msg.GetRepositoryId()
	if !validIdentifier(repositoryID) || !validChoice(msg.GetHarness(), msg.GetSignInId(), msg.GetModelId(), msg.GetEffortId()) {
		return nil, publicError(errInvalid)
	}
	folderID, err := folderOf(msg.GetCheckout())
	if err != nil {
		return nil, publicError(err)
	}
	if !supportedHarness(msg.GetHarness()) || msg.GetSignInId() == "" {
		return nil, publicError(errChoice)
	}
	reply, err := s.writeOnce(ctx, req.Header(), lgtmv1connect.ArchitectureServiceStartArchitectureReviewProcedure, msg,
		func(ctx context.Context, tx *store.Tx) ([]byte, error) {
			exists, err := repositoryExists(ctx, tx, repositoryID)
			if err != nil {
				return nil, err
			}
			if !exists {
				return nil, errNoRepository
			}
			repo, err := lockRepo(ctx, tx, repositoryID)
			if err != nil {
				return nil, err
			}
			if _, running, err := runningJob(ctx, tx, repositoryID); err != nil {
				return nil, err
			} else if running {
				return nil, errReviewRunning
			}
			newest, _, has, err := newestBlueprint(ctx, tx, repositoryID)
			if err != nil {
				return nil, err
			}
			if !has {
				return nil, errNoBlueprint
			}
			if msg.GetVersion() != 0 && int64(msg.GetVersion()) != newest.seq {
				return nil, errReviewVersion
			}
			if err := s.checkAvailable(ctx, tx, repo); err != nil {
				return nil, err
			}
			place, err := readFolder(ctx, tx, repositoryID, folderID)
			if err != nil {
				return nil, err
			}
			if !s.online(place.machineID) {
				return nil, errRunnerOffline
			}
			job := jobRow{blueprint: true, review: true, reviewBlueprintID: newest.id,
				specification: newest.specification, specificationPath: newest.specificationPath}
			if job.id, err = store.NewID(); err != nil {
				return nil, err
			}
			now := s.now()
			lease := now.Add(s.limits.Lease)
			job.repositoryID = repositoryID
			job.state = lgtmv1.ArchitectureJobState_ARCHITECTURE_JOB_STATE_RUNNING
			job.stage = lgtmv1.ArchitectureJobStage_ARCHITECTURE_JOB_STAGE_PLANNING
			job.folderID, job.machineID, job.machineName, job.checkoutPath = place.id, place.machineID, place.machineName, place.path
			job.useAgent, job.startedAt, job.updatedAt, job.owner, job.leaseUntil = true, now, now, s.instance, &lease
			job.harness, job.signInID, job.modelID, job.effortID = msg.GetHarness(), msg.GetSignInId(), msg.GetModelId(), msg.GetEffortId()
			job.activity = activityReview
			if _, err := tx.Exec(ctx, `UPDATE architecture_jobs SET cost_open = false WHERE repository_id = $1 AND cost_open`, repositoryID); err != nil {
				return nil, err
			}
			if err := insertJob(ctx, tx, job); err != nil {
				return nil, err
			}
			if err := pruneJobs(ctx, tx, repositoryID); err != nil {
				return nil, err
			}
			if err := changed(tx, repositoryID); err != nil {
				return nil, err
			}
			id := job.id
			tx.AfterCommit(func() { s.drive(id) })
			return proto.Marshal(&lgtmv1.StartArchitectureReviewResponse{Job: &lgtmv1.ArchitectureJob{Id: id}})
		})
	if err != nil {
		return nil, reviewError(err)
	}
	var response lgtmv1.StartArchitectureReviewResponse
	if err := proto.Unmarshal(reply, &response); err != nil {
		return nil, publicError(errInvalid)
	}
	job, err := s.loadJob(ctx, response.GetJob().GetId())
	if err != nil {
		return nil, publicError(err)
	}
	response.Job = jobView(job)
	return connect.NewResponse(&response), nil
}

// reviewError gives the refusals of a review their codes, and passes every other error on.
func reviewError(err error) error {
	if errors.Is(err, errReviewRunning) || errors.Is(err, errReviewVersion) {
		return connect.NewError(connect.CodeFailedPrecondition, err)
	}
	return blueprintError(err)
}

// reviewedPlan reads the plan of the version of the blueprint that a review job reads. It returns
// false when that version is no longer kept.
func reviewedPlan(ctx context.Context, q querier, job jobRow) (blueprintRow, *lgtmv1.ArchitecturePlan, bool, error) {
	b, err := readBlueprint(ctx, q, job.reviewBlueprintID)
	if errors.Is(err, errNoGraph) {
		return blueprintRow{}, nil, false, nil
	}
	if err != nil {
		return blueprintRow{}, nil, false, err
	}
	plan := &lgtmv1.ArchitecturePlan{}
	if proto.Unmarshal(b.plan, plan) != nil || b.repositoryID != job.repositoryID {
		return blueprintRow{}, nil, false, nil
	}
	return b, plan, true, nil
}

// toolSubmitReview checks a review of a running review job against the areas of the reviewed
// version. An accepted review is kept with the job, and the driver saves it.
func (s *Service) toolSubmitReview(ctx context.Context, tx *store.Tx, repo repoRow, job jobRow, draft *lgtmv1.ArchitectureReviewDraft) (*linkv1.CallToolResponse, error) {
	switch {
	case job.planAccepted:
		return toolText(toolReviewDone, false)
	case !job.planning():
		return toolText(toolJobBusy, false)
	case !s.now().Before(job.planningStartedAt.Add(s.limits.PlanningLimit)):
		return toolText(toolCancelled, false)
	}
	_, plan, has, err := reviewedPlan(ctx, tx, job)
	if err != nil {
		return nil, err
	}
	if !has {
		return toolText(sentenceReviewGone, false)
	}
	problems, saved := graph.CheckReview(plan, draft)
	if len(problems) > 0 {
		job.planRefusals++
		job.lastRefusal = refusalLine(problems)
		text := strings.Replace(planProblems(problems), "The plan was not accepted.", "The review was not accepted.", 1)
		if job.planRefusals >= maxPlanAttempts {
			if err := s.interruptPlanning(ctx, tx, repo); err != nil {
				return nil, err
			}
			job.stage, job.activity = lgtmv1.ArchitectureJobStage_ARCHITECTURE_JOB_STAGE_BUILDING, activityReviewSaving
			text = fmt.Sprintf("%s\nThis was attempt %d of %d, so no review is saved. Stop here; the person sees why.", text, job.planRefusals, maxPlanAttempts)
			jobID := job.id
			tx.AfterCommit(func() { s.wake(jobID) })
		} else {
			text = fmt.Sprintf("%s\nThis was attempt %d of %d.", text, job.planRefusals, maxPlanAttempts)
		}
		if err := saveJob(ctx, tx, job); err != nil {
			return nil, err
		}
		return toolText(text, false)
	}
	encoded, err := proto.Marshal(saved)
	if err != nil {
		return toolText(toolBadPlan, false)
	}
	if _, err := tx.Exec(ctx, `UPDATE architecture_jobs SET plan = $2 WHERE id = $1`, job.id, encoded); err != nil {
		return nil, err
	}
	job.planAccepted, job.activity, job.updatedAt = true, "The agent submitted the review.", s.now()
	if err := saveJob(ctx, tx, job); err != nil {
		return nil, err
	}
	if err := changed(tx, repo.repositoryID); err != nil {
		return nil, err
	}
	jobID := job.id
	tx.AfterCommit(func() { s.wake(jobID) })
	return toolText(fmt.Sprintf("The review was accepted with %d findings. The server is saving it. Answer in one short sentence and stop.", len(saved.GetFindings())), true)
}

// stepSaveReview saves the accepted review with the version that it read, and ends the job. The
// blueprint and the scanned graphs are not touched.
func (s *Service) stepSaveReview(ctx context.Context, job jobRow) error {
	var encoded []byte
	err := s.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		return tx.QueryRow(ctx, `SELECT plan FROM architecture_jobs WHERE id = $1`, job.id).Scan(&encoded)
	})
	if err != nil {
		return err
	}
	if !job.planAccepted || len(encoded) == 0 {
		sentence := sentenceReviewNoPlan
		if job.planRefusals >= maxPlanAttempts {
			sentence = sentenceReviewRefused
			if job.lastRefusal != "" {
				sentence += " " + job.lastRefusal
			}
		}
		return s.failBlueprint(ctx, job, sentence)
	}
	id, err := store.NewID()
	if err != nil {
		return err
	}
	_, err = s.mutate(ctx, job.id, holdAgent, func(ctx context.Context, tx *store.Tx, j *jobRow, repo repoRow) error {
		b, _, has, err := reviewedPlan(ctx, tx, *j)
		if err != nil {
			return err
		}
		if !has {
			return s.endBlueprint(ctx, tx, j, repo, sentenceReviewGone)
		}
		review := reviewRow{id: id, repositoryID: j.repositoryID, jobID: j.id, createdAt: s.now(),
			blueprintID: b.id, blueprintVersion: b.seq, review: encoded}
		if err := insertReview(ctx, tx, &review); err != nil {
			return err
		}
		return s.endBlueprint(ctx, tx, j, repo, "")
	})
	return err
}
