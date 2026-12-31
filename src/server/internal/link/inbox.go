package link

import (
	"context"
	"crypto/sha256"
	"math"
	"net/url"
	"path"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/qnlbnsl/lgtm-studio/src/contracts/agentcapacity"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/commandrole"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/registryhome"

	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/foldertarget"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/runnerpath"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

const commandEventLimit = 48 << 10
const diagnosticMessageLimit = 1024
const harnessInstallPieceLimit = 32 << 10

// startWithSkippedFoldersLimit fits 16 names alongside the worktree path and repository file.
const startWithSkippedFoldersLimit = 60 << 10

var (
	ErrEventNumberZero = store.NewDomainError("The event number is outside the allowed range.")
	ErrEventGap        = store.NewDomainError("The event leaves a gap after the server's mark.")
)

type EventResult struct {
	Mark uint64
	// Applied reports a committed advance, including an event consumed without a report effect.
	Applied bool
}

func (s *State) ApplyEvent(ctx context.Context, machineID, streamID string, event *linkv1.Event) (EventResult, error) {
	return s.applyEvent(ctx, machineID, streamID, event, nil)
}

func (s *State) applyEvent(ctx context.Context, machineID, streamID string, event *linkv1.Event, beforeCommit func(context.Context, string, uint64) error) (EventResult, error) {
	result, err := s.applyEventClassified(ctx, machineID, streamID, event, beforeCommit)
	return result.EventResult, err
}

type classifiedEvent struct {
	EventResult
	qualifies bool
}

func (s *State) applyEventClassified(ctx context.Context, machineID, streamID string, event *linkv1.Event, beforeCommit func(context.Context, string, uint64) error) (classifiedEvent, error) {
	var result classifiedEvent
	err := s.writeStream(ctx, machineID, streamID, 0, func(ctx context.Context, tx *store.Tx, machine machines.Machine) error {
		var mark, cutoff uint64
		var inventoryReceived bool
		err := tx.QueryRow(ctx, `
SELECT m.event_mark, c.fresh_report_after, c.agent_starts_received
FROM link_machines m JOIN link_connections c USING (machine_id)
WHERE m.machine_id = $1 AND c.stream_id = $2`, machineID, streamID).Scan(&mark, &cutoff, &inventoryReceived)
		if err == pgx.ErrNoRows {
			return ErrNotCurrent
		}
		if err != nil {
			return err
		}
		number := event.GetNumber()
		switch {
		case number == 0 || number > math.MaxInt64:
			return ErrEventNumberZero
		case number > mark+1:
			return ErrEventGap
		}
		kind := permittedReportKind(machine.Approval, event)
		result.qualifies = kind != ""
		if number <= mark {
			result.Mark = mark
			return nil
		}

		commands, err := readCoveredResults(ctx, tx, machineID, number)
		if err != nil {
			return err
		}
		promotion, err := readRunPromotion(ctx, tx, machineID, number)
		if err != nil {
			return err
		}
		fresh := freshInventory(machine, event, number, cutoff, inventoryReceived)
		if fresh || len(commands) >= 2 || promotion.RunID != "" {
			ctx = withFeedRefresh(ctx)
		}

		if fresh {
			// Replay and promotion precede the evidence of the current connection.
			if err := s.promoteRun(ctx, tx, promotion); err != nil {
				return err
			}
			promotion = RunChange{}
			if err := s.applyInventory(ctx, tx, machineID, event.GetAgentStarts()); err != nil {
				return err
			}
		} else if err := s.applyReport(ctx, tx, machine, streamID, event, kind, number, cutoff); err != nil {
			return err
		}
		if beforeCommit != nil {
			if err := beforeCommit(ctx, machineID, number); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, `UPDATE link_machines SET event_mark = $2 WHERE machine_id = $1`, machineID, int64(number)); err != nil {
			return err
		}
		if err := s.settleCoveredResults(ctx, tx, machineID, commands, ordinarySettlement); err != nil {
			return err
		}
		if err := s.promoteRun(ctx, tx, promotion); err != nil {
			return err
		}
		result.EventResult = EventResult{Mark: number, Applied: true}
		// Output already has its own feed. Heartbeats publish the new last-heard
		// time, so an output fragment need not publish the entire machine too.
		if !fresh && len(commands) == 0 && promotion == (RunChange{}) && (kind == ReportThreadOutput || kind == ReportAgentTerminal || kind == ReportHarnessInstallOutput) {
			return nil
		}
		return s.registry.Touch(ctx, tx, machineID)
	})
	if err != nil {
		return classifiedEvent{}, err
	}
	return result, nil
}

func readCoveredResults(ctx context.Context, tx *store.Tx, machineID string, mark uint64) ([]commandToSettle, error) {
	return readCommandsToSettle(ctx, tx, `
WHERE machine_id = $1 AND staged_event_number <= $2
ORDER BY staged_event_number, seq`, machineID, int64(mark))
}

func (s *State) settleCoveredResults(ctx context.Context, tx *store.Tx, machineID string, commands []commandToSettle, cause settlementCause) error {
	for _, command := range commands {
		if err := s.finishCommandWithCause(ctx, tx, machineID, command, command.stagedOutcome, command.stagedWatermark, "", cause); err != nil {
			return err
		}
	}
	return nil
}

const (
	reportFacts       ReportKind = "facts"
	reportAgentStarts ReportKind = "agent_starts"
)

// applyReport applies one new report. The number and the connection's cutoff decide root freshness.
func (s *State) applyReport(ctx context.Context, tx *store.Tx, machine machines.Machine, streamID string, event *linkv1.Event, kind ReportKind, number, cutoff uint64) error {
	var factsReceived, harnessesReceived bool
	// A nil value keeps the root flag, and any Facts report sets it to its own freshness.
	var rootReceived *bool
	switch kind {
	case reportFacts:
		facts := prepareRepositoryRootFacts(event.GetFacts(), machine.Approval, number, cutoff)
		if err := s.registry.ApplyFacts(ctx, tx, machine.ID, facts); err != nil {
			return err
		}
		// The probe of the machine's sandbox carries the time of its event. Stage 2, part 12.
		if err := s.registry.ApplyIsolation(ctx, tx, machine.ID, facts.GetIsolation(), eventTime(event)); err != nil {
			return err
		}
		factsReceived = machine.Approval == machines.ApprovalApproved
		received := facts.RepositoryRoot != nil
		rootReceived = &received
	case ReportHarnessesFound:
		if !machine.RunsAgents {
			// A delayed inventory from before a role change must not restart
			// harness descriptions or account checks on a test machine.
			event = &linkv1.Event{Number: event.Number, HappenedAt: event.HappenedAt,
				Report: &linkv1.Event_HarnessesFound{HarnessesFound: &linkv1.HarnessesFound{}}}
		}
		if err := s.registry.ApplyHarnesses(ctx, tx, machine.ID, event.GetHarnessesFound()); err != nil {
			return err
		}
		if err := s.dispatchReport(ctx, tx, kind, machine.ID, event); err != nil {
			return err
		}
		harnessesReceived = true
	case ReportTestToolsFound:
		// The Machines part keeps the test tools of a runner, stage 2, part 11.
		if err := s.registry.ApplyTestTools(ctx, tx, machine.ID, event.GetTestToolsFound()); err != nil {
			return err
		}
		if err := s.dispatchReport(ctx, tx, kind, machine.ID, event); err != nil {
			return err
		}
	case "", reportAgentStarts:
		return nil
	default:
		// A report routed to a part refreshes the time the machine was last heard, as Facts do.
		if err := s.dispatchReport(ctx, tx, kind, machine.ID, event); err != nil {
			return err
		}
	}
	var complete bool
	err := tx.QueryRow(ctx, `
UPDATE link_connections SET last_heard_at = clock_timestamp(),
    facts_received = facts_received OR $2, harnesses_received = harnesses_received OR $3,
    repository_root_received = COALESCE($4, repository_root_received)
WHERE machine_id = $1
RETURNING facts_received AND harnesses_received`, machine.ID, factsReceived, harnessesReceived, rootReceived).Scan(&complete)
	if err != nil {
		return err
	}
	if complete && machine.Starting() && !s.hub.needsUpdate(machine.ID, streamID) {
		return s.registry.NoteReady(ctx, tx, machine.ID)
	}
	return nil
}

// prepareRepositoryRootFacts returns the Machines input for a Facts report.
// It keeps every ordinary field and carries the root only from a fresh approved report with a usable path.
func prepareRepositoryRootFacts(facts *linkv1.Facts, approval machines.Approval, number, cutoff uint64) *linkv1.Facts {
	prepared, _ := proto.Clone(facts).(*linkv1.Facts)
	if prepared == nil {
		prepared = &linkv1.Facts{}
	}
	if approval != machines.ApprovalApproved || number <= cutoff || !validRepositoryRoot(prepared.RepositoryRoot) {
		prepared.RepositoryRoot = nil
	}
	return prepared
}

// validRepositoryRoot accepts a nonempty clean absolute path of valid text within 8,192 bytes.
func validRepositoryRoot(root *string) bool {
	return root != nil && validResolvedPath(*root)
}

// permittedReportKind classifies the shape even when replay skips the report's effect.
func permittedReportKind(approval machines.Approval, event *linkv1.Event) ReportKind {
	limit := commandEventLimit
	if event.GetAgentStarts() != nil {
		limit = agentcapacity.InventoryEventBytes
	} else if len(event.GetAgentStarted().GetSkippedReadOnlyFolders()) > 0 {
		limit = startWithSkippedFoldersLimit
	}
	if proto.Size(event) > limit {
		return ""
	}
	if report, ok := event.GetReport().(*linkv1.Event_Facts); ok && report != nil && validFacts(report.Facts) {
		return reportFacts
	}
	if approval != machines.ApprovalApproved {
		return ""
	}
	switch report := event.GetReport().(type) {
	case *linkv1.Event_HarnessesFound:
		if report != nil && validHarnesses(report.HarnessesFound) {
			return ReportHarnessesFound
		}
	case *linkv1.Event_FolderSeen:
		if report != nil && validFolderSeen(report.FolderSeen) {
			return ReportFolderSeen
		}
	case *linkv1.Event_AgentStarts:
		if report != nil && validAgentStarts(report.AgentStarts) {
			return reportAgentStarts
		}
	default:
		return ordinaryReportKind(event)
	}
	return ""
}

// ordinaryReportKind selects a route only when the report has a valid shape.
func ordinaryReportKind(event *linkv1.Event) ReportKind {
	switch report := event.GetReport().(type) {
	case *linkv1.Event_AgentTerminal:
		if report != nil {
			r := report.AgentTerminal
			if r != nil && validAgentTarget(r.GetAgentId(), r.GetStartId()) && runUUID.MatchString(r.GetRunId()) &&
				runUUID.MatchString(r.GetTerminalId()) && r.GetWriterFence() > 0 && r.GetWriterFence() <= math.MaxInt64 &&
				r.GetState() >= linkv1.AgentTerminalState_AGENT_TERMINAL_STATE_READY &&
				r.GetState() <= linkv1.AgentTerminalState_AGENT_TERMINAL_STATE_WAITING &&
				(r.GetState() == linkv1.AgentTerminalState_AGENT_TERMINAL_STATE_WAITING) == (r.GetDialogText() != "") &&
				len(r.GetDialogText()) <= 2048 && utf8.ValidString(r.GetDialogText()) && !strings.ContainsRune(r.GetDialogText(), 0) {
				return ReportAgentTerminal
			}
		}
	case *linkv1.Event_AgentStartInstalling:
		if r := report.AgentStartInstalling; r != nil && validReportAgent(r.GetAgentId(), r.GetStartId(), r.GetRunId()) &&
			validReportText(r.GetTool(), 64) {
			return ReportAgentStartInstalling
		}
	case *linkv1.Event_AgentIdleClose:
		if r := report.AgentIdleClose; r != nil && validAgentTarget(r.GetAgentId(), r.GetStartId()) &&
			runUUID.MatchString(r.GetRunId()) && r.GetWriterFence() > 0 && r.GetWriterFence() <= math.MaxInt64 &&
			(r.GetOutcome() == linkv1.IdleCloseOutcome_IDLE_CLOSE_OUTCOME_CLOSING && r.GetCause() == "" ||
				r.GetOutcome() == linkv1.IdleCloseOutcome_IDLE_CLOSE_OUTCOME_NOT_IDLE &&
					len(r.GetCause()) <= 1024 && utf8.ValidString(r.GetCause()) && !strings.ContainsRune(r.GetCause(), 0)) {
			return ReportAgentIdleClose
		}
	case *linkv1.Event_AgentStarted:
		if report != nil && validAgentStarted(report.AgentStarted) {
			return ReportAgentStarted
		}
	case *linkv1.Event_AgentStartFailed:
		if report != nil && validAgentStartFailed(report.AgentStartFailed) {
			return ReportAgentStartFailed
		}
	case *linkv1.Event_ThreadOutput:
		if report != nil && validThreadOutput(report.ThreadOutput) {
			return ReportThreadOutput
		}
	case *linkv1.Event_MessageDelivered:
		if report != nil && validMessageDelivered(report.MessageDelivered) {
			return ReportMessageDelivered
		}
	case *linkv1.Event_TurnEnded:
		if report != nil && validTurnEnded(report.TurnEnded) {
			return ReportTurnEnded
		}
	case *linkv1.Event_AgentEnded:
		if report != nil && validAgentEnded(report.AgentEnded) {
			return ReportAgentEnded
		}
	case *linkv1.Event_HarnessDescribed:
		if report != nil && validHarnessDescribed(report.HarnessDescribed) {
			return ReportHarnessDescribed
		}
	case *linkv1.Event_HarnessInstallOutput:
		if report != nil && validHarnessInstallOutput(report.HarnessInstallOutput) {
			return ReportHarnessInstallOutput
		}
	case *linkv1.Event_RepositoryMade:
		if report != nil && validRepositoryMade(report.RepositoryMade) {
			return ReportRepositoryMade
		}
	case *linkv1.Event_AccountUsageObserved:
		if report != nil && ValidAccountUsage(report.AccountUsageObserved) {
			return ReportAccountUsageObserved
		}
	case *linkv1.Event_RequestAsked:
		if report != nil && validRequestAsked(report.RequestAsked) {
			return ReportRequestAsked
		}
	case *linkv1.Event_RequestClosed:
		if report != nil && validRequestClosed(report.RequestClosed) {
			return ReportRequestClosed
		}
	case *linkv1.Event_RepositoryCloned:
		if report != nil && validRepositoryCloned(report.RepositoryCloned) {
			return ReportRepositoryCloned
		}
	case *linkv1.Event_BranchMerged:
		if report != nil && validBranchMerged(report.BranchMerged) {
			return ReportBranchMerged
		}
	case *linkv1.Event_BranchLogSeen:
		if report != nil && validBranchLogSeen(report.BranchLogSeen) {
			return ReportBranchLogSeen
		}
	case *linkv1.Event_ContextObserved:
		if report != nil && ValidContextObserved(report.ContextObserved) {
			return ReportContextObserved
		}
	case *linkv1.Event_SignInCode:
		// The code of a device sign-in, stage 2, part 6, sprint B.
		if report != nil && ValidSignInCode(report.SignInCode) {
			return ReportSignInCode
		}
	default:
		// The reports of the guided first run of 2026-12-07.
		if kind := firstRunReportKind(event); kind != "" {
			return kind
		}
		// The reports of test runs, stage 2, part 11.
		if kind := testReportKind(event); kind != "" {
			return kind
		}
		// The report of a preview, stage 2, part 9, sprint G.
		if kind := previewReportKind(event); kind != "" {
			return kind
		}
		// The reports of an action run, stage 2, part 9, sprint F.
		if kind := actionReportKind(event); kind != "" {
			return kind
		}
		// The reports of a sign-in attempt, stage 2, part 6.
		return signInReportKind(event)
	}
	return ""
}

// The bounds of previews. Stage 2, part 9, sprint G.
const (
	// PreviewErrorLimit is the most bytes of a failed preview's error.
	PreviewErrorLimit = 2 << 10
	// PreviewCommandLimit is the most bytes of a preview's command.
	PreviewCommandLimit = 1024
)

// previewReportKind selects the route of a preview's report with a valid shape, or "".
func previewReportKind(event *linkv1.Event) ReportKind {
	if report, ok := event.GetReport().(*linkv1.Event_PreviewObserved); ok && report != nil &&
		ValidPreviewObserved(report.PreviewObserved) {
		return ReportPreviewObserved
	}
	return ""
}

// ValidPreviewObserved accepts the state of a preview that the server named, with an error of at
// most 2 KiB only for a failed one.
func ValidPreviewObserved(report *linkv1.PreviewObserved) bool {
	if report == nil || !runUUID.MatchString(report.GetPreviewId()) || !validReportText(report.GetError(), PreviewErrorLimit) {
		return false
	}
	switch report.GetState() {
	case linkv1.PreviewRunState_PREVIEW_RUN_STATE_FAILED:
		return report.FailureReason >= v1.PreviewFailureReason_PREVIEW_FAILURE_REASON_CHECKOUT && report.FailureReason <= v1.PreviewFailureReason_PREVIEW_FAILURE_REASON_TIMEOUT
	case linkv1.PreviewRunState_PREVIEW_RUN_STATE_STARTING, linkv1.PreviewRunState_PREVIEW_RUN_STATE_RUNNING,
		linkv1.PreviewRunState_PREVIEW_RUN_STATE_STOPPED:
		return report.GetError() == "" && report.FailureReason == 0
	}
	return false
}

// previewCommandAction rebuilds a command of previews from its declared fields. It reports false
// for every other command. Stage 2, part 9, sprint G.
func previewCommandAction(command *linkv1.Command) (string, *linkv1.Command, bool) {
	switch action := command.GetAction().(type) {
	case *linkv1.Command_RunPreview:
		run := action.RunPreview
		if run == nil || !commandrole.ValidPreviewScope(run) || !runUUID.MatchString(run.GetPreviewId()) ||
			!commandrole.RegisteredSite(run) && (run.UseRunningSite || !validResolvedPath(run.GetCheckoutPath()) || !validRequiredReportText(run.GetCommand(), PreviewCommandLimit)) ||
			run.GetPort() < 1 || run.GetPort() > 65535 ||
			run.GetSourceCommit() != "" && !actionCommit.MatchString(run.GetSourceCommit()) {
			return "", nil, false
		}
		return string(CommandRunPreview), &linkv1.Command{Action: &linkv1.Command_RunPreview{RunPreview: &linkv1.RunPreview{
			FoundScript: run.FoundScript, UseRunningSite: run.UseRunningSite, PreparePackages: run.PreparePackages, PreviewId: run.PreviewId, CheckoutPath: run.CheckoutPath, Command: run.Command, Port: run.Port,
			FolderTarget: foldertarget.Copy(run.GetFolderTarget()), SourceCommit: run.SourceCommit,
			ComponentPath: run.ComponentPath, WorkspaceLockfiles: run.WorkspaceLockfiles, PackageManifests: run.PackageManifests,
		}}}, true
	case *linkv1.Command_StopPreview:
		if action.StopPreview == nil || !runUUID.MatchString(action.StopPreview.GetPreviewId()) {
			return "", nil, false
		}
		return string(CommandStopPreview), &linkv1.Command{Action: &linkv1.Command_StopPreview{
			StopPreview: &linkv1.StopPreviewCommand{PreviewId: action.StopPreview.PreviewId},
		}}, true
	}
	return "", nil, false
}

// The bounds of action runs. Stage 2, part 9, sprint F.
const (
	// ActionPlanLimit is the most jobs of a run, and the most steps of a job.
	ActionPlanLimit = 64
	// ActionReasonLimit is the most bytes of the reason of a run's end.
	ActionReasonLimit = 512
	// ActionFailureLimit is the most failed tests of a run's end.
	ActionFailureLimit = 50
	// actionNameLimit is the most bytes of a job's identifier or name, a step's name, a failed
	// test's name or file, and a branch.
	actionNameLimit = 512
	// actionMessageLimit is the most bytes of a failed test's message.
	actionMessageLimit = 1 << 10
	// actionFileLimit is the most bytes of the path of an action file.
	actionFileLimit = 512
)

// actionReportKind selects the route of an action run's report with a valid shape, or "".
func actionReportKind(event *linkv1.Event) ReportKind {
	switch report := event.GetReport().(type) {
	case *linkv1.Event_ActionRunStarted:
		if report != nil && validActionRunStarted(report.ActionRunStarted) {
			return ReportActionRunStarted
		}
	case *linkv1.Event_ActionStepChanged:
		if report != nil && validActionStepChanged(report.ActionStepChanged) {
			return ReportActionStepChanged
		}
	case *linkv1.Event_ActionRunEnded:
		if report != nil && validActionRunEnded(report.ActionRunEnded) {
			return ReportActionRunEnded
		}
	}
	return ""
}

// validActionRunStarted accepts the plan of a run that the server named: at most 64 jobs of at
// most 64 steps each, with bounded texts.
func validActionRunStarted(report *linkv1.ActionRunStarted) bool {
	if report == nil || !runUUID.MatchString(report.GetRunId()) || report.GetJobOffset() >= ActionPlanLimit ||
		len(report.GetJobs()) > ActionPlanLimit-int(report.GetJobOffset()) {
		return false
	}
	for _, job := range report.GetJobs() {
		if job == nil || !validReportText(job.GetId(), actionNameLimit) || !validReportText(job.GetName(), actionNameLimit) ||
			len(job.GetSteps()) > ActionPlanLimit {
			return false
		}
		for _, step := range job.GetSteps() {
			if !validReportText(step, actionNameLimit) {
				return false
			}
		}
	}
	return true
}

// validActionStepChanged accepts a step of the plan in a known state. Only an ended step carries
// an exit code.
func validActionStepChanged(report *linkv1.ActionStepChanged) bool {
	if report == nil || !runUUID.MatchString(report.GetRunId()) || report.GetJob() >= ActionPlanLimit ||
		report.GetStep() >= ActionPlanLimit {
		return false
	}
	state := report.GetState()
	if state < linkv1.RunState_RUN_STATE_QUEUED || state > linkv1.RunState_RUN_STATE_SKIPPED {
		return false
	}
	return report.ExitCode == nil || state >= linkv1.RunState_RUN_STATE_PASSED
}

// validActionRunEnded accepts the end of a run with an outcome that ends it: passed, failed,
// cancelled or errored, a reason of at most 512 bytes, and at most 50 failed tests.
func validActionRunEnded(report *linkv1.ActionRunEnded) bool {
	if report == nil || !runUUID.MatchString(report.GetRunId()) || !validReportText(report.GetReason(), ActionReasonLimit) {
		return false
	}
	switch report.GetOutcome() {
	case linkv1.RunState_RUN_STATE_PASSED, linkv1.RunState_RUN_STATE_FAILED, linkv1.RunState_RUN_STATE_CANCELLED,
		linkv1.RunState_RUN_STATE_ERRORED:
	default:
		return false
	}
	if tests := report.GetTests(); tests != nil {
		if len(tests.GetFailures()) > ActionFailureLimit {
			return false
		}
		for _, failure := range tests.GetFailures() {
			if failure == nil || !validReportText(failure.GetName(), actionNameLimit) ||
				!validReportText(failure.GetFile(), actionNameLimit) || !validReportText(failure.GetMessage(), actionMessageLimit) {
				return false
			}
		}
	}
	return true
}

// actionCommandAction rebuilds a command of action runs from its declared fields. It reports false
// for every other command. Stage 2, part 9, sprint F.
func actionCommandAction(command *linkv1.Command) (string, *linkv1.Command, bool) {
	switch action := command.GetAction().(type) {
	case *linkv1.Command_RunAction:
		run := action.RunAction
		if run == nil || !runUUID.MatchString(run.GetRunId()) || !validResolvedPath(run.GetCheckoutPath()) ||
			!actionCommit.MatchString(run.GetCommit()) || !validRequiredReportText(run.GetFile(), actionFileLimit) ||
			len(run.GetWorkflowSha256()) != 64 || !actionCommit.MatchString(run.GetWorkflowSha256()) ||
			(run.GetEventName() == "repository_dispatch" && !actionCommit.MatchString(run.GetStudioSetupObject())) ||
			(run.GetEventName() != "repository_dispatch" && (run.GetStudioSetupObject() != "" || run.GetStudioSetupElsewhere())) ||
			path.IsAbs(run.GetFile()) || runnerpath.Windows(run.GetCheckoutPath()) && !validWindowsRepositoryFile(run.GetFile()) ||
			!validReportText(run.GetBranch(), actionNameLimit) ||
			!validReportText(run.GetEventName(), 32) || len(run.GetEventPayload()) > 16<<10 || run.GetAttempt() > 2 ||
			(run.GetFolderId() != "" && !runUUID.MatchString(run.GetFolderId())) || !validRunRepository(run.GetRepository()) {
			return "", nil, false
		}
		return string(CommandRunAction), &linkv1.Command{Action: &linkv1.Command_RunAction{RunAction: &linkv1.RunAction{
			RunId: run.RunId, CheckoutPath: run.CheckoutPath, Commit: run.Commit, File: run.File, Branch: run.Branch,
			EventName: run.EventName, EventPayload: run.EventPayload, FolderId: run.FolderId, Attempt: run.Attempt,
			Repository: run.Repository, FolderTarget: foldertarget.Copy(run.GetFolderTarget()), WorkflowSha256: run.GetWorkflowSha256(),
			StudioSetupObject: run.GetStudioSetupObject(), StudioSetupElsewhere: run.GetStudioSetupElsewhere(),
		}}}, true
	case *linkv1.Command_CancelActionRun:
		if action.CancelActionRun == nil || !runUUID.MatchString(action.CancelActionRun.GetRunId()) {
			return "", nil, false
		}
		return string(CommandCancelActionRun), &linkv1.Command{Action: &linkv1.Command_CancelActionRun{
			CancelActionRun: &linkv1.CancelActionRun{RunId: action.CancelActionRun.RunId},
		}}, true
	}
	return "", nil, false
}

// validRunRepository accepts an empty name or owner/name, each part of 1 through 100 characters
// that GitHub allows in a repository's owner and name, and neither part "." or "..".
func validRunRepository(repository string) bool {
	if repository == "" {
		return true
	}
	owner, name, ok := strings.Cut(repository, "/")
	return ok && runRepositoryPart(owner) && runRepositoryPart(name)
}

func runRepositoryPart(part string) bool {
	if part == "" || part == "." || part == ".." || len(part) > 100 {
		return false
	}
	for _, c := range part {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_' || c == '.') {
			return false
		}
	}
	return true
}

// actionCommit matches a full object name of Git.
var actionCommit = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64})$`)

// The bounds of a reading of the context window. Stage 2, part 8.
const contextTokenLimit = 10_000_000

// ValidContextObserved accepts a reading of an exact agent, start and run whose window holds 1
// through 10,000,000 tokens and whose use holds 0 through 10,000,000 tokens.
func ValidContextObserved(report *linkv1.ContextObserved) bool {
	return report != nil && validReportAgent(report.AgentId, report.StartId, report.RunId) &&
		report.WindowTokens >= 1 && report.WindowTokens <= contextTokenLimit && report.UsedTokens <= contextTokenLimit
}

func validReportAgent(agentID, startID, runID string) bool {
	return validAgentTarget(agentID, startID) && runUUID.MatchString(runID)
}

// toolGuideLimit bounds the guide to the tools of a start in its report.
const toolGuideLimit = 32 << 10

func validAgentStarted(report *linkv1.AgentStarted) bool {
	return report != nil && validReportAgent(report.AgentId, report.StartId, report.RunId) &&
		(len(report.AppliedFilesSha256) == 0 || len(report.AppliedFilesSha256) == sha256.Size) &&
		validRequiredReportText(report.SessionId, 256) &&
		validOptionalReportText(report.CheckedOutBranch, 1024) &&
		validOptionalReportText(report.ModelId, 128) &&
		validOptionalReportText(report.EffortId, 128) &&
		validOptionalReportText(report.ModeId, 128) &&
		len(report.ToolGuide) <= toolGuideLimit && utf8.ValidString(report.ToolGuide) &&
		validReadOnlyFolders(report.SkippedReadOnlyFolders) && foldertarget.ValidRoots(report.RootCommits) &&
		(report.WorktreePath == nil || validResolvedPath(*report.WorktreePath))
}

func validAgentStartFailed(report *linkv1.AgentStartFailed) bool {
	if report == nil || !validReportAgent(report.AgentId, report.StartId, report.RunId) ||
		!validOptionalReportText(report.FirstCommit, 128) || !validReportText(report.GetErrorMessage(), diagnosticMessageLimit) {
		return false
	}
	if report.GetAdapterRefusal() != "" &&
		(report.GetReason() != linkv1.AgentReportReason_AGENT_REPORT_REASON_OTHER ||
			!validReportText(report.GetAdapterRefusal(), diagnosticMessageLimit)) {
		return false
	}
	switch report.Reason {
	case linkv1.AgentReportReason_AGENT_REPORT_REASON_ADAPTER_MISSING,
		linkv1.AgentReportReason_AGENT_REPORT_REASON_START_REPORT_REFUSED,
		linkv1.AgentReportReason_AGENT_REPORT_REASON_SIGNED_OUT,
		linkv1.AgentReportReason_AGENT_REPORT_REASON_QUOTA_EXHAUSTED,
		linkv1.AgentReportReason_AGENT_REPORT_REASON_ACCOUNT_BLOCKED,
		linkv1.AgentReportReason_AGENT_REPORT_REASON_CHOICE_REFUSED,
		linkv1.AgentReportReason_AGENT_REPORT_REASON_START_TIMED_OUT,
		linkv1.AgentReportReason_AGENT_REPORT_REASON_FOLDER_MISSING,
		linkv1.AgentReportReason_AGENT_REPORT_REASON_FOLDER_CHANGED,
		linkv1.AgentReportReason_AGENT_REPORT_REASON_PROCESS_ENDED,
		linkv1.AgentReportReason_AGENT_REPORT_REASON_SESSION_MISSING,
		linkv1.AgentReportReason_AGENT_REPORT_REASON_INSTRUCTIONS_MISSING,
		linkv1.AgentReportReason_AGENT_REPORT_REASON_WORKTREE_REFUSED,
		linkv1.AgentReportReason_AGENT_REPORT_REASON_ACCOUNT_CHANGED,
		linkv1.AgentReportReason_AGENT_REPORT_REASON_ACCOUNT_CHECK_DIED,
		linkv1.AgentReportReason_AGENT_REPORT_REASON_MACHINE_RESTARTED,
		linkv1.AgentReportReason_AGENT_REPORT_REASON_ISOLATION_UNAVAILABLE,
		linkv1.AgentReportReason_AGENT_REPORT_REASON_MEMORY_LIMIT,
		linkv1.AgentReportReason_AGENT_REPORT_REASON_OTHER:
		return true
	default:
		return false
	}
}

func validAgentEnded(report *linkv1.AgentEnded) bool {
	if report == nil || !validReportAgent(report.AgentId, report.StartId, report.RunId) ||
		!validOptionalReportText(report.FirstCommit, 128) {
		return false
	}
	switch report.Reason {
	case linkv1.AgentReportReason_AGENT_REPORT_REASON_ADAPTER_MISSING,
		linkv1.AgentReportReason_AGENT_REPORT_REASON_START_REPORT_REFUSED,
		linkv1.AgentReportReason_AGENT_REPORT_REASON_SIGNED_OUT,
		linkv1.AgentReportReason_AGENT_REPORT_REASON_FOLDER_CHANGED,
		linkv1.AgentReportReason_AGENT_REPORT_REASON_PROCESS_ENDED,
		linkv1.AgentReportReason_AGENT_REPORT_REASON_CANCEL_IGNORED,
		linkv1.AgentReportReason_AGENT_REPORT_REASON_RUNNER_RESTARTED,
		linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED,
		linkv1.AgentReportReason_AGENT_REPORT_REASON_MACHINE_RESTARTED,
		linkv1.AgentReportReason_AGENT_REPORT_REASON_RUNNER_UPDATED,
		linkv1.AgentReportReason_AGENT_REPORT_REASON_MEMORY_LIMIT,
		linkv1.AgentReportReason_AGENT_REPORT_REASON_OTHER:
		return true
	default:
		return false
	}
}

func validMessageDelivered(report *linkv1.MessageDelivered) bool {
	return report != nil && validReportAgent(report.AgentId, report.StartId, report.RunId) &&
		validCommandTurn(report.Item) &&
		report.Outcome >= linkv1.MessageDeliveryOutcome_MESSAGE_DELIVERY_OUTCOME_STEERED &&
		report.Outcome <= linkv1.MessageDeliveryOutcome_MESSAGE_DELIVERY_OUTCOME_WITHHELD
}

const toolOutputLimit = 1 << 20

// validOutputNoteKind accepts the notes of the runner: a refused permission, a mode set back, and
// a compaction that ended or failed (stage 2, part 8).
func validOutputNoteKind(kind linkv1.OutputNoteKind) bool {
	switch kind {
	case linkv1.OutputNoteKind_OUTPUT_NOTE_KIND_PERMISSION_REFUSED, linkv1.OutputNoteKind_OUTPUT_NOTE_KIND_MODE_SET_BACK,
		linkv1.OutputNoteKind_OUTPUT_NOTE_KIND_COMPACTED, linkv1.OutputNoteKind_OUTPUT_NOTE_KIND_COMPACTION_FAILED:
		return true
	default:
		return false
	}
}

func validThreadOutput(report *linkv1.ThreadOutput) bool {
	if report == nil || !validReportAgent(report.AgentId, report.StartId, report.RunId) ||
		!runUUID.MatchString(report.ItemId) ||
		report.TerminalTurnId != nil && !validReportedTerminalTurn(report.Turn, report.TerminalTurnId) {
		return false
	}
	if part, ok := report.Part.(*linkv1.ThreadOutput_InteractiveProgress); ok {
		return part != nil && part.InteractiveProgress && report.Kind == linkv1.ThreadOutputKind_THREAD_OUTPUT_KIND_UNSPECIFIED &&
			(report.Turn == 0 || validCommandTurn(report.Turn)) &&
			validOptionalReportText(report.ObservedModelId, 128) && validOptionalReportText(report.ObservedEffortId, 128) &&
			validOptionalReportText(report.ObservedModeId, 128)
	}
	if report.ObservedModelId != nil || report.ObservedEffortId != nil || report.ObservedModeId != nil {
		return false
	}
	if part, ok := report.Part.(*linkv1.ThreadOutput_OwnerPrompt); ok {
		return part != nil && report.TerminalTurnId != nil && report.Kind == linkv1.ThreadOutputKind_THREAD_OUTPUT_KIND_UNSPECIFIED &&
			strings.TrimSpace(part.OwnerPrompt) != "" && validRequiredReportText(part.OwnerPrompt, 32_768)
	}
	if !validReportedTerminalTurn(report.Turn, report.TerminalTurnId) {
		note, ok := report.Part.(*linkv1.ThreadOutput_Note)
		if report.Turn != 0 || !ok || note == nil || note.Note.GetKind() != linkv1.OutputNoteKind_OUTPUT_NOTE_KIND_COMPACTED {
			return false
		}
	}
	switch part := report.Part.(type) {
	case *linkv1.ThreadOutput_Text:
		return report.Kind == linkv1.ThreadOutputKind_THREAD_OUTPUT_KIND_AGENT &&
			part != nil && part.Text != nil && part.Text.Position <= 32_768 &&
			validRequiredReportText(part.Text.Text, 16_384)
	case *linkv1.ThreadOutput_Tool:
		return report.Kind == linkv1.ThreadOutputKind_THREAD_OUTPUT_KIND_TOOLS &&
			part != nil && part.Tool != nil && validReportText(part.Tool.Title, 512) &&
			part.Tool.Revision > 0 && part.Tool.Revision <= math.MaxInt64 &&
			part.Tool.Status >= linkv1.ToolStatus_TOOL_STATUS_PENDING && part.Tool.Status <= linkv1.ToolStatus_TOOL_STATUS_FAILED &&
			part.Tool.Kind >= linkv1.ToolKind_TOOL_KIND_UNSPECIFIED && part.Tool.Kind <= linkv1.ToolKind_TOOL_KIND_OTHER &&
			validReportText(part.Tool.Preview, 2<<10) && part.Tool.OutputBytes <= toolOutputLimit
	case *linkv1.ThreadOutput_Note:
		return report.Kind == linkv1.ThreadOutputKind_THREAD_OUTPUT_KIND_NOTE &&
			part != nil && part.Note != nil && validOutputNoteKind(part.Note.Kind) &&
			validOptionalReportText(part.Note.Subject, 1024)
	case *linkv1.ThreadOutput_ToolOutput:
		return report.Kind == linkv1.ThreadOutputKind_THREAD_OUTPUT_KIND_TOOL_OUTPUT &&
			part != nil && part.ToolOutput != nil && validRequiredReportText(part.ToolOutput.Text, 16<<10) &&
			uint64(part.ToolOutput.Position)+uint64(len(part.ToolOutput.Text)) <= toolOutputLimit
	default:
		return false
	}
}

// validReportedTerminalTurn requires exactly one source of a turn's identity.
func validReportedTerminalTurn(turn uint64, terminal *string) bool {
	if terminal != nil {
		return turn == 0 && runUUID.MatchString(*terminal)
	}
	return validCommandTurn(turn)
}

func validTurnEnded(report *linkv1.TurnEnded) bool {
	return report != nil && validReportAgent(report.AgentId, report.StartId, report.RunId) &&
		validReportedTerminalTurn(report.Turn, report.TerminalTurnId) && report.Outcome >= linkv1.TurnOutcome_TURN_OUTCOME_FINISHED &&
		report.Outcome <= linkv1.TurnOutcome_TURN_OUTCOME_FAILED && validReportText(report.GetErrorMessage(), diagnosticMessageLimit) &&
		validProjectChatChanges(report.ProjectChatChangedPaths)
}

func validProjectChatChanges(paths []string) bool {
	if len(paths) > 256 {
		return false
	}
	total := 0
	for _, name := range paths {
		total += len(name)
		if total > 8192 || !validLabelledPath(name) {
			return false
		}
	}
	return true
}

func validHarnessInstallOutput(report *linkv1.HarnessInstallOutput) bool {
	if report == nil || !agentHarness(report.Harness) {
		return false
	}
	if report.CommandId == "" {
		return len(report.Output) > 0 && len(report.Output) <= harnessInstallPieceLimit && report.Version == "" && report.DownloadPercent == nil && report.Downloaded == nil
	}
	return runUUID.MatchString(report.CommandId) && len(report.Output) == 0 && validReportText(report.Version, 64) && report.GetDownloadPercent() <= 100 &&
		(report.Version != "" || report.DownloadPercent != nil || report.Downloaded.IsValid())
}

func validHarnessDescribed(report *linkv1.HarnessDescribed) bool {
	if report == nil || !runUUID.MatchString(report.CommandId) || (report.GetRegistryAccount() == nil && !agentHarness(report.GetHarness()) || report.GetRegistryAccount() != nil && !registryhome.ValidID(report.GetHarness())) {
		return false
	}
	if report.GetAdapterRefusal() != "" &&
		(report.GetFailure() != linkv1.HarnessDescriptionFailure_HARNESS_DESCRIPTION_FAILURE_ADAPTER_MISSING ||
			!validReportText(report.GetAdapterRefusal(), diagnosticMessageLimit)) {
		return false
	}
	switch result := report.Result.(type) {
	case *linkv1.HarnessDescribed_RegistryAccount:
		if result == nil || result.RegistryAccount == nil {
			return false
		}
		check := result.RegistryAccount
		_, known := v1.RegistryCheckFailure_name[int32(check.Failure)]
		return known && (!check.Works || check.Revision > 0 && check.Failure == 0)
	case *linkv1.HarnessDescribed_Description:
		return result != nil && validHarnessDescription(result.Description) &&
			validDescribedAccount(report.Harness, result.Description)
	case *linkv1.HarnessDescribed_Failure:
		return result != nil && result.Failure >= linkv1.HarnessDescriptionFailure_HARNESS_DESCRIPTION_FAILURE_ADAPTER_MISSING &&
			result.Failure <= linkv1.HarnessDescriptionFailure_HARNESS_DESCRIPTION_FAILURE_OTHER
	default:
		return false
	}
}

func validHarnessDescription(description *linkv1.HarnessDescription) bool {
	if description == nil || proto.Size(description) > 32_768 ||
		!validRequiredReportText(description.AdapterVersion, 128) ||
		!validHarnessOptions(description.Modes) || !validHarnessOptions(description.DefaultModelEfforts) {
		return false
	}
	// The offered levels are known levels in ascending order, each once.
	previous := linkv1.PermissionLevel_PERMISSION_LEVEL_UNSPECIFIED
	for _, level := range description.Levels {
		if level <= previous || level > linkv1.PermissionLevel_PERMISSION_LEVEL_FULL_ACCESS {
			return false
		}
		previous = level
	}
	for _, model := range description.Models {
		if !validRequiredReportText(model.GetId(), 128) || !validReportText(model.GetLabel(), 128) ||
			!validHarnessOptions(model.GetEfforts()) {
			return false
		}
	}
	return true
}

func validHarnessOptions(options []*linkv1.HarnessOption) bool {
	for _, option := range options {
		if !validRequiredReportText(option.GetId(), 128) || !validReportText(option.GetLabel(), 128) {
			return false
		}
	}
	return true
}

func validRepositoryMade(report *linkv1.RepositoryMade) bool {
	if report == nil || !runUUID.MatchString(report.OperationId) || !runUUID.MatchString(report.CommandId) {
		return false
	}
	switch result := report.Result.(type) {
	case *linkv1.RepositoryMade_Facts:
		return result != nil && validRepositoryMadeFacts(result.Facts)
	case *linkv1.RepositoryMade_Refusal:
		return result != nil && result.Refusal >= linkv1.RepositoryRefusal_REPOSITORY_REFUSAL_NAME_EXISTS &&
			result.Refusal <= linkv1.RepositoryRefusal_REPOSITORY_REFUSAL_INITIALIZATION_FAILED
	default:
		return false
	}
}

// Projects decides whether structurally valid facts prove the requested creation.
func validRepositoryMadeFacts(facts *linkv1.FolderFacts) bool {
	return facts != nil && validResolvedPath(facts.ResolvedPath) && validRepositoryName(facts.Name) &&
		validRequiredReportText(facts.MainBranch, 1024) && validOptionalReportText(facts.CheckedOutBranch, 1024) &&
		validOptionalReportText(facts.FirstCommit, 128) && validOptionalReportText(facts.Remote, 2048)
}

func validFolderSeen(seen *linkv1.FolderSeen) bool {
	if !runUUID.MatchString(seen.GetOperationId()) || !runUUID.MatchString(seen.GetCommandId()) {
		return false
	}
	switch result := seen.GetResult().(type) {
	case *linkv1.FolderSeen_Facts:
		return result != nil && validFolderFacts(result.Facts)
	case *linkv1.FolderSeen_Refusal:
		return result != nil && (result.Refusal == linkv1.FolderRefusal_FOLDER_REFUSAL_BUSY || result.Refusal == linkv1.FolderRefusal_FOLDER_REFUSAL_NOT_FOUND ||
			result.Refusal >= linkv1.FolderRefusal_FOLDER_REFUSAL_NOT_A_FOLDER &&
				result.Refusal <= linkv1.FolderRefusal_FOLDER_REFUSAL_PATH_NOT_USABLE)
	default:
		return false
	}
}

func validFolderFacts(facts *linkv1.FolderFacts) bool {
	if facts == nil {
		return false
	}
	resolved := facts.GetResolvedPath()
	return runnerpath.Absolute(resolved) && validReportText(resolved, 8192) && facts.GetName() == runnerpath.Base(resolved) &&
		facts.GetMainBranch() != "" && validReportText(facts.GetMainBranch(), commandEventLimit) &&
		validOptionalReportText(facts.CheckedOutBranch, commandEventLimit) &&
		validOptionalReportText(facts.FirstCommit, commandEventLimit) &&
		validOptionalReportText(facts.Remote, 2048) && (facts.Remote == nil || !facts.GetRemoteOmitted()) &&
		foldertarget.ValidRoots(facts.RootCommits) && (!facts.GetRootsUnknown() || len(facts.RootCommits) == 0)
}

func validOptionalReportText(text *string, limit int) bool {
	return text == nil || validRequiredReportText(*text, limit)
}

func validRequiredReportText(text string, limit int) bool {
	return text != "" && validReportText(text, limit)
}

func validFacts(facts *linkv1.Facts) bool {
	return facts.GetCores() >= 1 && validReportText(facts.GetOs(), 64) && validOptionalReportText(facts.Arch, 32) &&
		validReportText(facts.GetRunnerVersion(), 64) && validReportText(facts.GetWorkspace(), 256) &&
		(facts.Isolation == nil || validIsolation(facts.Isolation))
}

// validIsolation accepts a probe with a known kind and state, a version of at most 64 bytes, and at
// most 16 harness names of 1 to 32 bytes. The private network may be unspecified before sprint B.
// Stage 2, part 12.
func validIsolation(isolation *linkv1.Isolation) bool {
	if isolation.Kind != linkv1.IsolationKind_ISOLATION_KIND_BUBBLEWRAP && isolation.Kind != linkv1.IsolationKind_ISOLATION_KIND_SEATBELT {
		return false
	}
	if isolation.GetCodexExternalSandbox() && (isolation.GetKind() != linkv1.IsolationKind_ISOLATION_KIND_SEATBELT ||
		isolation.GetState() != linkv1.IsolationState_ISOLATION_STATE_WORKS) {
		return false
	}
	knownState := func(state linkv1.IsolationState) bool {
		return state >= linkv1.IsolationState_ISOLATION_STATE_WORKS && state <= linkv1.IsolationState_ISOLATION_STATE_REFUSED
	}
	if !knownState(isolation.State) ||
		(isolation.PrivateNetwork != linkv1.IsolationState_ISOLATION_STATE_UNSPECIFIED && !knownState(isolation.PrivateNetwork)) ||
		!validOptionalReportText(isolation.Version, 64) || len(isolation.NestedHarnesses) > 16 {
		return false
	}
	for _, harness := range isolation.NestedHarnesses {
		if !validRequiredReportText(harness, 32) {
			return false
		}
	}
	return true
}

// eventTime is when the machine made the report, or the server's time when the event names none.
func eventTime(event *linkv1.Event) time.Time {
	if at := event.GetHappenedAt(); at != nil && at.IsValid() {
		return at.AsTime()
	}
	return time.Now()
}

func validHarnesses(report *linkv1.HarnessesFound) bool {
	if report == nil || len(report.Harnesses) > 16 {
		return false
	}
	for _, harness := range report.Harnesses {
		switch harness.GetName() {
		case "claude", "codex", "antigravity", "cursor", "opencode":
		default:
			return false
		}
		if !validReportText(harness.GetVersion(), 64) {
			return false
		}
	}
	return true
}

func validReportText(text string, limit int) bool {
	return len(text) <= limit && utf8.ValidString(text) && !strings.ContainsRune(text, 0)
}

// The bounds of usage reports. Stage 1, part 4.
const (
	usageLimitsPerReport = 16
	usageRowsPerTurn     = 16
	// usageTokenLimit bounds one count, so that the sums of a turn stay exact.
	usageTokenLimit = 1 << 50
	// usageWindowLimit bounds a window's length in minutes, a little more than a year.
	usageWindowLimit = 600_000
)

var (
	usageAccountID = regexp.MustCompile(`^[0-9a-f]{64}$`)
	usageWindowKey = regexp.MustCompile(`^[a-z0-9][a-z0-9_.:-]{0,63}$`)
)

// validDescribedAccount checks the account of a description. An empty identifier says that the
// harness is signed in without a readable identity. Its first reading must be complete and name the
// same harness and account as the description.
func validDescribedAccount(harness string, description *linkv1.HarnessDescription) bool {
	if description.AccountId != nil && *description.AccountId != "" && !usageAccountID.MatchString(*description.AccountId) {
		return false
	}
	reading := description.GetAccountUsage()
	return reading == nil || (description.AccountId != nil && reading.CredentialRevision == 0 && reading.GetHarness() == harness &&
		reading.GetAccountId() == *description.AccountId && reading.GetComplete() && ValidAccountUsage(reading))
}

// ValidAccountUsage checks the bounds of a reading of an account's limits: a harness that a runner
// starts, an opaque account identifier, at most 16 distinct windows with allowlist-shaped keys,
// basis points from 0 through 10,000, and valid times.
func ValidAccountUsage(reading *linkv1.AccountUsageObserved) bool {
	if reading == nil || !agentHarness(reading.Harness) || !usageAccountID.MatchString(reading.AccountId) ||
		reading.CredentialRevision > math.MaxInt64 || reading.CredentialRevision != 0 && reading.GetSignInId() == "" ||
		reading.ObservedAt == nil || reading.ObservedAt.CheckValid() != nil ||
		len(reading.Limits) > usageLimitsPerReport {
		return false
	}
	type window struct{ key, model string }
	seen := make(map[window]bool, len(reading.Limits))
	for _, limit := range reading.Limits {
		if limit == nil || !usageWindowKey.MatchString(limit.Key) || !validOptionalReportText(limit.ModelId, 128) ||
			(limit.WindowMinutes != nil && *limit.WindowMinutes > usageWindowLimit) ||
			(limit.UsedBasisPoints != nil && *limit.UsedBasisPoints > 10_000) ||
			(limit.ResetsAt != nil && limit.ResetsAt.CheckValid() != nil) ||
			limit.Signal < linkv1.LimitSignal_LIMIT_SIGNAL_UNSPECIFIED || limit.Signal > linkv1.LimitSignal_LIMIT_SIGNAL_REJECTED {
			return false
		}
		key := window{limit.Key, limit.GetModelId()}
		if seen[key] {
			return false
		}
		seen[key] = true
	}
	return true
}

// ValidTurnUsage checks the token counts of a turn: at most 16 rows of distinct models, each model
// identifier at most 128 bytes, and each count within the exact range. A turn end with invalid
// counts still ends its turn, and the counts are not recorded.
func ValidTurnUsage(rows []*linkv1.TurnModelUsage) bool {
	if len(rows) > usageRowsPerTurn {
		return false
	}
	seen := make(map[string]bool, len(rows))
	for _, row := range rows {
		if row == nil || !validOptionalReportText(row.ModelId, 128) {
			return false
		}
		model := "\x00"
		if row.ModelId != nil {
			model = *row.ModelId
		}
		if seen[model] {
			return false
		}
		seen[model] = true
		for _, count := range []*uint64{row.InputTokens, row.CacheReadTokens, row.CacheWriteTokens, row.OutputTokens} {
			if count != nil && *count > usageTokenLimit {
				return false
			}
		}
	}
	return true
}

// The bounds of a reported request. Stage 1, part 2. The bounds of a form's options and questions
// are shared with the answer in agent_actions.go.
const (
	requestTitleLimit       = 512
	requestCommandLimit     = 8_192
	requestFolderLimit      = 8_192
	requestPreviewLimit     = 4_096
	requestPathLimit        = 1_024
	requestPathCount        = 32
	requestHostLimit        = 255
	requestToolLimit        = 128
	requestChoiceLimit      = 8
	requestChoiceLabel      = 128
	requestMessageLimit     = 4_096
	requestQuestionHeader   = 128
	requestQuestionText     = 2_048
	requestOptionLabel      = 256
	requestOptionDescribing = 1_024
)

// validRequestAsked checks the shape and bounds of a reported request. It names the agent, start,
// run and turn, a request number from 1, an optional item, and exactly one body. The Requests part
// decides everything that depends on stored state, such as the agent's level.
func validRequestAsked(report *linkv1.RequestAsked) bool {
	if report == nil || !validReportAgent(report.AgentId, report.StartId, report.RunId) ||
		!validReportedTerminalTurn(report.Turn, report.TerminalTurnId) || !validCommandTurn(report.Request) ||
		(report.ItemId != nil && !runUUID.MatchString(*report.ItemId)) {
		return false
	}
	switch body := report.Body.(type) {
	case *linkv1.RequestAsked_Permission:
		return body != nil && validPermissionAsked(body.Permission)
	case *linkv1.RequestAsked_Question:
		return body != nil && validQuestionAsked(body.Question)
	default:
		return false
	}
}

// validPermissionAsked checks a permission request. A subject, when present, fits its action:
// a command for Execute, files for Read and Edit, a host for Fetch, and a tool for Tool. A Mode or
// Sandbox request names no subject. A subject may be absent, because the runner leaves out a key
// that holds a secret. Only Execute names a folder, and only Mode has choices.
func validPermissionAsked(asked *linkv1.PermissionAsked) bool {
	if asked == nil || asked.Action < linkv1.RequestAction_REQUEST_ACTION_READ ||
		asked.Action > linkv1.RequestAction_REQUEST_ACTION_SANDBOX ||
		!validReportText(asked.Title, requestTitleLimit) || !validReportText(asked.Preview, requestPreviewLimit) {
		return false
	}
	action := asked.Action
	switch subject := asked.Subject.(type) {
	case nil:
	case *linkv1.PermissionAsked_Command:
		if subject == nil || action != linkv1.RequestAction_REQUEST_ACTION_EXECUTE ||
			!validRequiredReportText(subject.Command, requestCommandLimit) {
			return false
		}
	case *linkv1.PermissionAsked_Files:
		if subject == nil || (action != linkv1.RequestAction_REQUEST_ACTION_READ &&
			action != linkv1.RequestAction_REQUEST_ACTION_EDIT) || !validRequestFiles(subject.Files) {
			return false
		}
	case *linkv1.PermissionAsked_Host:
		if subject == nil || action != linkv1.RequestAction_REQUEST_ACTION_FETCH ||
			!validRequestHost(subject.Host) {
			return false
		}
	case *linkv1.PermissionAsked_Tool:
		if subject == nil || action != linkv1.RequestAction_REQUEST_ACTION_TOOL || subject.Tool == nil ||
			!validReportText(subject.Tool.Server, requestToolLimit) ||
			!validRequiredReportText(subject.Tool.Name, requestToolLimit) {
			return false
		}
	default:
		return false
	}
	if asked.Folder != nil && (action != linkv1.RequestAction_REQUEST_ACTION_EXECUTE ||
		!validRequiredReportText(*asked.Folder, requestFolderLimit)) {
		return false
	}
	if action != linkv1.RequestAction_REQUEST_ACTION_MODE {
		return len(asked.Choices) == 0
	}
	return validRequestChoices(asked.Choices)
}

// validRequestFiles accepts at most 32 resolved paths, each a clean absolute path of at most
// 1,024 bytes.
func validRequestFiles(files *linkv1.RequestFiles) bool {
	if files == nil || len(files.Paths) > requestPathCount {
		return false
	}
	for _, resolved := range files.Paths {
		if !validReportText(resolved, requestPathLimit) || !runnerpath.CleanAbsolute(resolved) {
			return false
		}
	}
	return true
}

// validRequestHost accepts a host name or address of at most 255 bytes without spaces, slashes or
// control characters, so that a rule compares the host alone.
func validRequestHost(host string) bool {
	if !validRequiredReportText(host, requestHostLimit) {
		return false
	}
	for _, char := range host {
		if char <= ' ' || char == 0x7f || char == '/' || char == '\\' {
			return false
		}
	}
	return true
}

// validRequestChoices accepts one to eight choices with distinct numbers. An allowing choice names
// one of the five levels, and a refusing choice names none.
func validRequestChoices(choices []*linkv1.RequestChoice) bool {
	if len(choices) == 0 || len(choices) > requestChoiceLimit {
		return false
	}
	seen := make(map[uint32]bool, len(choices))
	for _, choice := range choices {
		if choice == nil || seen[choice.Id] || !validRequiredReportText(choice.Label, requestChoiceLabel) {
			return false
		}
		seen[choice.Id] = true
		if choice.Allows != validPermissionLevel(choice.Level) ||
			(!choice.Allows && choice.Level != linkv1.PermissionLevel_PERMISSION_LEVEL_UNSPECIFIED) {
			return false
		}
	}
	return true
}

// validQuestionAsked accepts a form of one to four questions. Each question has a text and at most
// eight options, and each option has a label.
func validQuestionAsked(asked *linkv1.QuestionAsked) bool {
	if asked == nil || !validReportText(asked.Message, requestMessageLimit) ||
		len(asked.Questions) == 0 || len(asked.Questions) > requestQuestionLimit {
		return false
	}
	for _, question := range asked.Questions {
		if question == nil || !validReportText(question.Header, requestQuestionHeader) ||
			!validRequiredReportText(question.Text, requestQuestionText) || len(question.Options) > requestOptionLimit {
			return false
		}
		for _, option := range question.Options {
			if option == nil || !validRequiredReportText(option.Label, requestOptionLabel) ||
				!validReportText(option.Description, requestOptionDescribing) {
				return false
			}
		}
	}
	return true
}

// validRequestClosed checks a withdrawal: the agent, start and run, and a request number from 1.
func validRequestClosed(report *linkv1.RequestClosed) bool {
	return report != nil && validReportAgent(report.AgentId, report.StartId, report.RunId) &&
		validCommandTurn(report.Request)
}

// The bounds of the code of a device sign-in. Stage 2, part 6, rules 53 and 54.
const signInAddressLimit = 512

var signInUserCode = regexp.MustCompile(`^[A-Za-z0-9-]{1,32}$`)

// ValidSignInCode accepts the code of an attempt: an https address of at most 512 bytes with a host
// and no user, a code of 1 to 32 letters, digits and dashes, and an expiry. The machine checks the
// host against the pinned Codex's device sign-in (rule 53); the server checks only the shape.
func ValidSignInCode(report *linkv1.SignInCode) bool {
	if report == nil || !runUUID.MatchString(report.GetAttemptId()) || !signInUserCode.MatchString(report.GetUserCode()) ||
		report.GetExpiresAt() == nil || report.GetExpiresAt().CheckValid() != nil {
		return false
	}
	address := report.GetVerificationUrl()
	if len(address) > signInAddressLimit || !validReportText(address, signInAddressLimit) {
		return false
	}
	parsed, err := url.Parse(address)
	return err == nil && parsed.Scheme == "https" && parsed.Host != "" && parsed.Hostname() != "" && parsed.User == nil &&
		parsed.Opaque == ""
}
