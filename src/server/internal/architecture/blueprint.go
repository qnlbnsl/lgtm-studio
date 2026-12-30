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

// Blueprints follow Floorplan, from the parity work of 2026-12-18. A person gives a specification
// on the Architecture page, and the dedicated agent plans a map of the product before its code
// exists. Nothing starts a blueprint but that request.
//
// A blueprint is kept apart from the scanned graphs of its repository: its versions live in their
// own table, so newestGraph, listGraphs, the map tools of team agents, the corrections, the
// descriptions, the questions and the import never see one. A scan never reads it either. When the
// repository has a scanned graph, the page opens that graph, and the blueprint stays readable as
// planned beside it.
//
// The agent of a blueprint reads the specification only. It keeps the read-only tool set of the
// dedicated agent, and the server answers only architecture_submit_plan while the blueprint is
// planned. Its plan is checked for structure with graph.CheckBlueprint, and never against a scan.

// The bounds of a blueprint request.
const (
	maxSpecificationBytes = 16_000
	maxChangeBytes        = 2_000
	// keptBlueprints is how many versions of a blueprint the server keeps for Undo.
	keptBlueprints = 10
)

// The sentences of a blueprint job.
const (
	activityBlueprint       = "The agent plans the blueprint from the specification."
	activityBlueprintChange = "The agent redraws the blueprint with the change."
	activityBlueprintNudged = "The agent was reminded to submit its blueprint."
	activityBlueprintSaving = "Checking the blueprint and saving it."

	sentenceBlueprintNoAgents = "This server runs no agents, so a blueprint cannot be planned."
	sentenceBlueprintNoStart  = "The agent could not start, so no blueprint was planned."
	sentenceBlueprintTurn     = "The agent's turn did not finish, so no blueprint was planned."
	sentenceBlueprintNoPlan   = "The agent ended two turns without submitting a blueprint, also after a reminder."
	sentenceBlueprintLate     = "The agent did not submit a blueprint in time."
	sentenceBlueprintRefused  = "The server refused the agent's blueprint on every attempt."
	sentenceBlueprintBuild    = "The blueprint could not be drawn from the agent's plan."

	toolBlueprintOnly = "This conversation plans a blueprint from the specification in its messages. Only architecture_submit_plan is available."
)

var (
	errNoBlueprint      = store.NewDomainError("The repository has no blueprint yet.")
	errFirstBlueprint   = store.NewDomainError("The blueprint has one version, so there is nothing to undo.")
	errSpecification    = store.NewDomainError("The specification is empty or longer than 16,000 bytes.")
	errBlueprintChange  = store.NewDomainError("The change is longer than 2,000 bytes, or it comes with a new specification.")
	errBlueprintPath    = store.NewDomainError("The path of the specification is not a path in the checkout.")
	errBlueprintNoAsk   = store.NewDomainError("Questions read the scanned map. A blueprint takes a change instead.")
	errBlueprintRunning = store.NewDomainError("Wait for the running blueprint or review to end before undoing a change.")
)

// blueprintError gives the refusals of a blueprint their codes, and passes every other error on.
func blueprintError(err error) error {
	switch {
	case errors.Is(err, errSpecification), errors.Is(err, errBlueprintChange), errors.Is(err, errBlueprintPath):
		return connect.NewError(connect.CodeInvalidArgument, err)
	case errors.Is(err, errNoBlueprint):
		return connect.NewError(connect.CodeNotFound, err)
	case errors.Is(err, errFirstBlueprint), errors.Is(err, errBlueprintNoAsk), errors.Is(err, errBlueprintRunning):
		return connect.NewError(connect.CodeFailedPrecondition, err)
	}
	return publicError(err)
}

// blueprintText says who the agent of a blueprint is and what it may use.
const blueprintText = `You are the Architecture agent of this repository in LGTM Studio. Your task now is a blueprint.

A blueprint is a map of a product that is planned before its code exists. The person gave you a specification below. Read it and plan the parts that the product will need, how they will work together, and what happens when a person uses it. The map is drawn for a reader who is not a developer.

Read the specification only. Do not list, search or read the checkout, do not run shell commands, do not edit files, and do not use any tool other than architecture_submit_plan. Do not ask the person questions; where the specification is silent, choose the simplest design and say so in the summary of the part.

Call architecture_submit_plan once with all of this:
1. The name of the product and one or two sentences on what it will do for its user.
2. Areas: the planned parts. Give the system view 3 to 9 parts, give a large part 3 to 12 children, and use at most three levels. Name each part in two to five plain words, and say in one sentence what it will be responsible for. Add a technical sentence in developer terms when the specification names a technology, and leave it empty otherwise. Leave paths, exclude and ignore empty, because no file exists yet. Leave descriptions empty.
3. Links between the planned parts, each with its kind and one sentence on why the two parts will talk to each other.
4. A tour of up to 10 stops through the parts, in the order in which a newcomer should meet them.
5. One to four flows of 2 to 16 steps that follow one thing a person does through the parts.

Links, flows and the tour name parts by their area identifier. The server checks the structure of the blueprint and names each problem by its field. Repair those fields and submit the whole blueprint again. You have 4 attempts. When the blueprint is accepted, answer in one short sentence and stop.`

// blueprintNudge reminds an agent that ended its turn without a blueprint.
const blueprintNudge = `Your turn ended and the server has no accepted blueprint from you.
Call architecture_submit_plan now with the planned parts, their names and summaries, the links between them and at least one flow. Leave every path empty.
When the server refuses the blueprint, repair the fields that it names and submit again.`

// blueprintOpening is the first message of the agent of a blueprint job. A change carries the
// current blueprint, so that the agent can redraw it. The specification comes last, because a
// message that is too long loses its end.
func blueprintOpening(job jobRow, current *lgtmv1.ArchitecturePlan) string {
	var out strings.Builder
	out.WriteString(blueprintText)
	if current != nil && job.change != "" {
		encoded, err := protojson.MarshalOptions{UseProtoNames: true}.Marshal(current)
		if err == nil {
			out.WriteString("\n\nThe person asked for a change to the current blueprint. Submit the whole blueprint again with the change, and keep every part that the change does not touch. The current blueprint is:\n")
			out.Write(encoded)
		}
		out.WriteString("\n\nThe change:\n" + job.change)
	}
	if job.specificationPath != "" {
		out.WriteString("\n\nThe specification, from " + job.specificationPath + ":\n")
	} else {
		out.WriteString("\n\nThe specification:\n")
	}
	out.WriteString(job.specification)
	return fit(out.String())
}

// blueprintRow is one version of a blueprint as the database holds it.
type blueprintRow struct {
	id, repositoryID, jobID          string
	seq                              int64
	createdAt                        time.Time
	specification, specificationPath string
	change                           string
	plan                             []byte
}

const blueprintColumns = `id, repository_id, seq, job_id, created_at, specification, specification_path, change_request, plan`

func scanBlueprint(row pgx.Row) (blueprintRow, error) {
	var b blueprintRow
	err := row.Scan(&b.id, &b.repositoryID, &b.seq, &b.jobID, &b.createdAt, &b.specification, &b.specificationPath, &b.change, &b.plan)
	return b, err
}

// readBlueprint reads one version of a blueprint.
func readBlueprint(ctx context.Context, q querier, id string) (blueprintRow, error) {
	b, err := scanBlueprint(q.QueryRow(ctx, `SELECT `+blueprintColumns+` FROM architecture_blueprints WHERE id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return blueprintRow{}, errNoGraph
	}
	return b, err
}

// newestBlueprint reads the newest version of a repository's blueprint and how many versions are
// kept. It returns false without one.
func newestBlueprint(ctx context.Context, q querier, repositoryID string) (blueprintRow, int64, bool, error) {
	b, err := scanBlueprint(q.QueryRow(ctx, `
SELECT `+blueprintColumns+` FROM architecture_blueprints WHERE repository_id = $1 ORDER BY seq DESC LIMIT 1`, repositoryID))
	if errors.Is(err, pgx.ErrNoRows) {
		return blueprintRow{}, 0, false, nil
	}
	if err != nil {
		return blueprintRow{}, 0, false, err
	}
	var count int64
	err = q.QueryRow(ctx, `SELECT count(*) FROM architecture_blueprints WHERE repository_id = $1`, repositoryID).Scan(&count)
	return b, count, err == nil, err
}

// insertBlueprint stores a new version and keeps the newest keptBlueprints. The caller holds the
// repository's lock.
func insertBlueprint(ctx context.Context, tx *store.Tx, b *blueprintRow) error {
	if err := tx.QueryRow(ctx, `SELECT coalesce(max(seq), 0) + 1 FROM architecture_blueprints WHERE repository_id = $1`, b.repositoryID).Scan(&b.seq); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
INSERT INTO architecture_blueprints (id, repository_id, seq, job_id, created_at, specification, specification_path, change_request, plan)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`,
		b.id, b.repositoryID, b.seq, b.jobID, b.createdAt, b.specification, b.specificationPath, b.change, blobArg(b.plan)); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `
DELETE FROM architecture_blueprints WHERE repository_id = $1 AND seq <= $2`, b.repositoryID, b.seq-keptBlueprints)
	return err
}

// blueprintGraphRow is the row by which a version of a blueprint is read like a graph. It names no
// checkout, because a blueprint has none.
func blueprintGraphRow(b blueprintRow) graphRow {
	return graphRow{
		id: b.id, repositoryID: b.repositoryID, seq: b.seq, jobID: b.jobID, createdAt: b.createdAt,
		agentReviewed: true, hasPlan: true, hasScan: true, blueprint: true,
	}
}

// buildBlueprint draws one version of a blueprint.
func (s *Service) buildBlueprint(b blueprintRow, plan *lgtmv1.ArchitecturePlan) (*built, error) {
	row := blueprintGraphRow(b)
	scan := graph.BlueprintScan()
	reader, err := s.engine.Build(graph.Input{
		ID: row.id, RepositoryID: row.repositoryID, JobID: row.jobID, CreatedAt: row.createdAt,
		Scan: scan, Plan: plan, AgentReviewed: true, Blueprint: true,
	})
	if err != nil || reader == nil {
		return nil, errBuild
	}
	return &built{key: row.id, reader: reader, scan: scan, row: row}, nil
}

// openBlueprint returns the drawn version of a blueprint from the cache, or draws it.
func (s *Service) openBlueprint(b blueprintRow) (*built, error) {
	if entry := s.cache.get(b.id, 0); entry != nil {
		return entry, nil
	}
	unlock := s.cache.lock(b.id)
	defer unlock()
	if entry := s.cache.get(b.id, 0); entry != nil {
		return entry, nil
	}
	plan := &lgtmv1.ArchitecturePlan{}
	if err := proto.Unmarshal(b.plan, plan); err != nil {
		return nil, errRead
	}
	entry, err := s.buildBlueprint(b, plan)
	if err != nil {
		return nil, err
	}
	s.cache.put(entry)
	return entry, nil
}

// blueprintView is the newest version of a blueprint as the page receives it, with the design
// review to show beside it.
func (s *Service) blueprintView(ctx context.Context, q querier, b blueprintRow, versions int64) (*lgtmv1.ArchitectureBlueprint, error) {
	view := &lgtmv1.ArchitectureBlueprint{
		Version: clamp32(b.seq), SpecificationPath: b.specificationPath, Change: b.change, UndoAvailable: versions > 1,
	}
	if entry, err := s.openBlueprint(b); err == nil {
		view.Graph = infoOf(entry.reader, entry.row, nil)
	} else {
		view.Graph = &lgtmv1.ArchitectureGraphInfo{Id: b.id, RepositoryId: b.repositoryID, Blueprint: true, CreatedAt: timestamppb.New(b.createdAt)}
	}
	review, has, err := reviewFor(ctx, q, b.repositoryID, b.id)
	if err != nil {
		return nil, err
	}
	if has {
		view.Review = reviewView(review, b.id)
	}
	return view, nil
}

// StartArchitectureBlueprint starts the one job of a repository that plans a blueprint, or redraws
// the newest blueprint with a change. While a job runs, it returns that job and starts nothing.
func (s *Service) StartArchitectureBlueprint(ctx context.Context, req *connect.Request[lgtmv1.StartArchitectureBlueprintRequest]) (*connect.Response[lgtmv1.StartArchitectureBlueprintResponse], error) {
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
	specification := strings.TrimSpace(msg.GetSpecification())
	change := strings.TrimSpace(msg.GetChange())
	path := strings.TrimPrefix(strings.TrimSpace(msg.GetSpecificationPath()), "./")
	switch {
	case len(msg.GetChange()) > maxChangeBytes || !validText(change) || change != "" && (specification != "" || path != ""):
		return nil, blueprintError(errBlueprintChange)
	case change == "" && (specification == "" || len(msg.GetSpecification()) > maxSpecificationBytes || !validText(specification)):
		return nil, blueprintError(errSpecification)
	case path != "" && !validSourcePath(path):
		return nil, blueprintError(errBlueprintPath)
	}
	reply, err := s.writeOnce(ctx, req.Header(), lgtmv1connect.ArchitectureServiceStartArchitectureBlueprintProcedure, msg,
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
			if running, ok, err := runningJob(ctx, tx, repositoryID); err != nil {
				return nil, err
			} else if ok {
				return proto.Marshal(&lgtmv1.StartArchitectureBlueprintResponse{Job: &lgtmv1.ArchitectureJob{Id: running.id}, AlreadyRunning: true})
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
			job := jobRow{blueprint: true, specification: specification, specificationPath: path, change: change}
			if change != "" {
				// A change keeps the specification of the newest version.
				newest, _, has, err := newestBlueprint(ctx, tx, repositoryID)
				if err != nil {
					return nil, err
				}
				if !has {
					return nil, errNoBlueprint
				}
				job.specification, job.specificationPath = newest.specification, newest.specificationPath
			}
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
			job.activity = activityBlueprint
			if change != "" {
				job.activity = activityBlueprintChange
			}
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
			return proto.Marshal(&lgtmv1.StartArchitectureBlueprintResponse{Job: &lgtmv1.ArchitectureJob{Id: id}})
		})
	if err != nil {
		return nil, blueprintError(err)
	}
	var response lgtmv1.StartArchitectureBlueprintResponse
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

// UndoArchitectureBlueprint removes the newest version of the blueprint, so that the version before
// it is the blueprint again.
func (s *Service) UndoArchitectureBlueprint(ctx context.Context, req *connect.Request[lgtmv1.UndoArchitectureBlueprintRequest]) (*connect.Response[lgtmv1.UndoArchitectureBlueprintResponse], error) {
	repositoryID := req.Msg.GetRepositoryId()
	if !validIdentifier(repositoryID) {
		return nil, publicError(errInvalid)
	}
	var removed string
	_, err := s.writeOnce(ctx, req.Header(), lgtmv1connect.ArchitectureServiceUndoArchitectureBlueprintProcedure, req.Msg,
		func(ctx context.Context, tx *store.Tx) ([]byte, error) {
			exists, err := repositoryExists(ctx, tx, repositoryID)
			if err != nil {
				return nil, err
			}
			if !exists {
				return nil, errNoRepository
			}
			if _, err := lockRepo(ctx, tx, repositoryID); err != nil {
				return nil, err
			}
			// A running change would save its version on top of the one that Undo removes.
			if job, running, err := runningJob(ctx, tx, repositoryID); err != nil {
				return nil, err
			} else if running && job.blueprint {
				return nil, errBlueprintRunning
			}
			newest, versions, has, err := newestBlueprint(ctx, tx, repositoryID)
			if err != nil {
				return nil, err
			}
			if !has {
				return nil, errNoBlueprint
			}
			if versions < 2 {
				return nil, errFirstBlueprint
			}
			if _, err := tx.Exec(ctx, `DELETE FROM architecture_blueprints WHERE id = $1`, newest.id); err != nil {
				return nil, err
			}
			removed = newest.id
			return []byte{}, changed(tx, repositoryID)
		})
	if err != nil {
		return nil, blueprintError(err)
	}
	s.cache.drop(removed)
	var view *lgtmv1.ArchitectureBlueprint
	err = s.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		b, versions, has, err := newestBlueprint(ctx, tx, repositoryID)
		if err == nil && has {
			view, err = s.blueprintView(ctx, tx, b, versions)
		}
		return err
	})
	if err != nil {
		return nil, publicError(err)
	}
	return connect.NewResponse(&lgtmv1.UndoArchitectureBlueprintResponse{Blueprint: view}), nil
}

// endBlueprint ends a blueprint job in a write that holds the repository's lock. A job that failed
// stops its agent. Every ended job leaves the conversation, so that the next question starts a
// conversation that reads the scanned map.
func (s *Service) endBlueprint(ctx context.Context, tx *store.Tx, job *jobRow, repo repoRow, sentence string) error {
	now := s.now()
	job.activity, job.finishedAt = "", &now
	if sentence != "" {
		job.state = lgtmv1.ArchitectureJobState_ARCHITECTURE_JOB_STATE_FAILED
		job.failure = lgtmv1.ArchitectureFailureKind_ARCHITECTURE_FAILURE_KIND_AGENT
		job.failureSentence = cleanSentence(sentence, 400)
		if err := s.interruptPlanning(ctx, tx, repo); err != nil {
			return err
		}
	} else {
		job.state = lgtmv1.ArchitectureJobState_ARCHITECTURE_JOB_STATE_SUCCEEDED
		if _, err := tx.Exec(ctx, `UPDATE architecture_repositories SET chat_id = '' WHERE repository_id = $1`, job.repositoryID); err != nil {
			return err
		}
	}
	return s.closeJob(ctx, tx, job, repo)
}

// failBlueprint ends a blueprint job as failed.
func (s *Service) failBlueprint(ctx context.Context, job jobRow, sentence string) error {
	_, err := s.mutate(ctx, job.id, holdAgent, func(ctx context.Context, tx *store.Tx, j *jobRow, repo repoRow) error {
		return s.endBlueprint(ctx, tx, j, repo, sentence)
	})
	return err
}

// failPlanning ends a blueprint job that still waits for its plan. A plan that the agent submitted,
// or a last refusal that moved the job on, in the meantime wins.
func (s *Service) failPlanning(ctx context.Context, job jobRow, sentence string) error {
	_, err := s.mutate(ctx, job.id, holdAgent, func(ctx context.Context, tx *store.Tx, j *jobRow, repo repoRow) error {
		if j.stage != lgtmv1.ArchitectureJobStage_ARCHITECTURE_JOB_STAGE_PLANNING || j.planAccepted {
			return nil
		}
		return s.endBlueprint(ctx, tx, j, repo, sentence)
	})
	return err
}

// stepBlueprint drives a blueprint job: the agent plans, then the server saves the version. A
// review job takes the same steps, and saves the review.
func (s *Service) stepBlueprint(ctx context.Context, job jobRow, d *driver) error {
	switch {
	case job.stage == lgtmv1.ArchitectureJobStage_ARCHITECTURE_JOB_STAGE_PLANNING:
		return s.stepPlanBlueprint(ctx, job, d)
	case job.review:
		return s.stepSaveReview(ctx, job)
	}
	return s.stepSaveBlueprint(ctx, job)
}

// stepPlanBlueprint starts the agent with the specification and waits for an accepted blueprint,
// or with the reviewed version and its specification for an accepted review. It reminds the agent
// once. Unlike the planning of a scan, a blueprint has nothing to fall back to, so every other end
// fails the job.
func (s *Service) stepPlanBlueprint(ctx context.Context, job jobRow, d *driver) error {
	chats := s.chats()
	if chats == nil {
		return s.failBlueprint(ctx, job, sentenceBlueprintNoAgents)
	}
	words := wordsOf(job)
	if job.planningStartedAt == nil {
		var current *lgtmv1.ArchitecturePlan
		if job.review {
			// A review reads the version that it names, and nothing else.
			gone := false
			err := s.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
				_, plan, has, err := reviewedPlan(ctx, tx, job)
				current, gone = plan, !has
				return err
			})
			if err != nil {
				return err
			}
			if gone {
				return s.failBlueprint(ctx, job, sentenceReviewGone)
			}
		} else if job.change != "" {
			err := s.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
				newest, _, has, err := newestBlueprint(ctx, tx, job.repositoryID)
				if err != nil || !has {
					return err
				}
				current = &lgtmv1.ArchitecturePlan{}
				if proto.Unmarshal(newest.plan, current) != nil {
					current = nil
				}
				return nil
			})
			if err != nil {
				return err
			}
		}
		started := false
		var refused error
		_, err := s.mutate(ctx, job.id, holdAgent, func(ctx context.Context, tx *store.Tx, j *jobRow, repo repoRow) error {
			choice := AgentChoice{RunnerID: j.machineID, Harness: j.harness, SignInID: j.signInID, ModelID: j.modelID, EffortID: j.effortID}
			var conversation Conversation
			err := s.checkAvailable(ctx, tx, repo)
			if err == nil {
				err = tx.Savepoint(ctx, func(child *store.Tx) error {
					var err error
					opening := blueprintOpening(*j, current)
					if j.review {
						opening = reviewOpening(*j, current)
					}
					conversation, err = chats.Start(ctx, child, j.repositoryID, choice, conversationTitle, opening)
					return domainOnly(err)
				})
			}
			if err == nil && (conversation.ChatID == "" || conversation.AgentID == "") {
				err = errAgentStart
			}
			if err == nil {
				err = saveConversation(ctx, tx, j.repositoryID, conversation, choice, "")
			}
			if err != nil {
				if !isDomainRefusal(err) {
					return err
				}
				refused = err
				return s.endBlueprint(ctx, tx, j, repo, withCause(words.noStart, err))
			}
			now := s.now()
			j.planningStartedAt, j.costOpen, j.turnsEnded, j.nudged = &now, true, 0, false
			j.turnOutcome, j.toolsRefused, j.refusedTool = linkv1.TurnOutcome_TURN_OUTCOME_UNSPECIFIED, 0, ""
			started = true
			return nil
		})
		if err != nil || !started {
			if err == nil && refused != nil {
				s.logRefusal(ctx, job, refused)
			}
			return err
		}
	}
	for {
		current, err := s.loadJob(ctx, job.id)
		if err != nil {
			return err
		}
		if !current.running() || current.owner != s.instance {
			return errStopped
		}
		if current.stage != lgtmv1.ArchitectureJobStage_ARCHITECTURE_JOB_STAGE_PLANNING {
			return nil
		}
		deadline := current.planningStartedAt.Add(s.limits.PlanningLimit)
		gone, cause := false, ""
		if current.turnsEnded == 0 {
			gone, cause = s.agentEnded(ctx, chats, current)
		}
		switch {
		case current.planAccepted:
			_, err := s.mutate(ctx, current.id, holdJob, func(_ context.Context, _ *store.Tx, j *jobRow, _ repoRow) error {
				j.stage, j.activity = lgtmv1.ArchitectureJobStage_ARCHITECTURE_JOB_STAGE_BUILDING, words.saving
				return nil
			})
			return err
		case !time.Now().Before(deadline):
			return s.failPlanning(ctx, current, words.late)
		case gone:
			s.logRefusal(ctx, current, endedBefore(cause))
			return s.failPlanning(ctx, current, strings.TrimSpace(words.noStart+" "+cause))
		case current.turnsEnded > 0 && failedTurn(current.turnOutcome):
			return s.failPlanning(ctx, current, words.turn)
		case current.turnsEnded > 0 && current.nudged:
			return s.failPlanning(ctx, current, words.noPlan)
		case current.turnsEnded > 0:
			_, err := s.mutate(ctx, current.id, holdAgent, func(ctx context.Context, tx *store.Tx, j *jobRow, repo repoRow) error {
				if j.planAccepted {
					return nil
				}
				err := tx.Savepoint(ctx, func(child *store.Tx) error {
					if repo.chatID == "" || chats.Send(ctx, child, repo.chatID, words.nudge) != nil {
						return errAgentStart
					}
					return nil
				})
				if err != nil {
					return s.endBlueprint(ctx, tx, j, repo, words.noPlan)
				}
				j.nudged, j.turnsEnded, j.activity = true, 0, words.nudged
				return nil
			})
			if err != nil {
				return err
			}
			continue
		}
		wait := min(s.limits.PollMax, max(time.Until(deadline), time.Millisecond))
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-d.wake:
			timer.Stop()
		case <-timer.C:
		}
	}
}

// isDomainRefusal reports whether the start of the agent was refused, which leaves the write usable.
func isDomainRefusal(err error) bool {
	return errors.Is(err, errAnswering) || errors.Is(err, errAgentStart) || errors.Is(err, ErrNoConversation)
}

// stepSaveBlueprint draws the accepted blueprint, saves it as a new version and ends the job. The
// scanned graphs of the repository are not touched.
func (s *Service) stepSaveBlueprint(ctx context.Context, job jobRow) error {
	var encoded []byte
	err := s.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		return tx.QueryRow(ctx, `SELECT plan FROM architecture_jobs WHERE id = $1`, job.id).Scan(&encoded)
	})
	if err != nil {
		return err
	}
	if !job.planAccepted || len(encoded) == 0 {
		sentence := sentenceBlueprintNoPlan
		if job.planRefusals >= maxPlanAttempts {
			sentence = sentenceBlueprintRefused
			if job.lastRefusal != "" {
				sentence += " " + job.lastRefusal
			}
		}
		return s.failBlueprint(ctx, job, sentence)
	}
	plan := &lgtmv1.ArchitecturePlan{}
	if err := proto.Unmarshal(encoded, plan); err != nil {
		return s.failBlueprint(ctx, job, sentenceBlueprintBuild)
	}
	id, err := store.NewID()
	if err != nil {
		return err
	}
	version := blueprintRow{
		id: id, repositoryID: job.repositoryID, jobID: job.id, createdAt: s.now(),
		specification: job.specification, specificationPath: job.specificationPath, change: job.change, plan: encoded,
	}
	entry, err := s.buildBlueprint(version, plan)
	if err != nil {
		return s.failBlueprint(ctx, job, sentenceBlueprintBuild)
	}
	_, err = s.mutate(ctx, job.id, holdRepository, func(ctx context.Context, tx *store.Tx, j *jobRow, repo repoRow) error {
		if err := insertBlueprint(ctx, tx, &version); err != nil {
			return err
		}
		return s.endBlueprint(ctx, tx, j, repo, "")
	})
	if err != nil {
		return err
	}
	entry.row.seq = version.seq
	s.cache.put(entry)
	return nil
}

// toolSubmitBlueprint checks the plan of a running blueprint job for structure only. An accepted
// plan is kept with the job, and the driver saves it.
func (s *Service) toolSubmitBlueprint(ctx context.Context, tx *store.Tx, repo repoRow, job jobRow, plan *lgtmv1.ArchitecturePlan) (*linkv1.CallToolResponse, error) {
	switch {
	case job.planAccepted:
		return toolText(toolPlanTaken, false)
	case !job.planning():
		return toolText(toolJobBusy, false)
	case !s.now().Before(job.planningStartedAt.Add(s.limits.PlanningLimit)):
		return toolText(toolCancelled, false)
	}
	problems, advice := graph.CheckBlueprint(plan)
	if len(problems) > 0 {
		job.planRefusals++
		job.lastRefusal = refusalLine(problems)
		text := strings.Replace(planProblems(problems), "The plan was not accepted.", "The blueprint was not accepted.", 1)
		if job.planRefusals >= maxPlanAttempts {
			if err := s.interruptPlanning(ctx, tx, repo); err != nil {
				return nil, err
			}
			job.stage, job.activity = lgtmv1.ArchitectureJobStage_ARCHITECTURE_JOB_STAGE_BUILDING, activityBlueprintSaving
			text = fmt.Sprintf("%s\nThis was attempt %d of %d, so no blueprint is saved. Stop here; the person sees why.", text, job.planRefusals, maxPlanAttempts)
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
	encoded, err := proto.Marshal(plan)
	if err != nil {
		return toolText(toolBadPlan, false)
	}
	if _, err := tx.Exec(ctx, `UPDATE architecture_jobs SET plan = $2 WHERE id = $1`, job.id, encoded); err != nil {
		return nil, err
	}
	job.planAccepted, job.activity, job.updatedAt = true, "The agent submitted the blueprint.", s.now()
	if err := saveJob(ctx, tx, job); err != nil {
		return nil, err
	}
	if err := changed(tx, repo.repositoryID); err != nil {
		return nil, err
	}
	jobID := job.id
	tx.AfterCommit(func() { s.wake(jobID) })
	return toolText(planAccepted("The blueprint was accepted. The server is saving it. Answer in one short sentence and stop.", advice), true)
}
