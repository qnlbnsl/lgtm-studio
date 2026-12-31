package link

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"math"
	"path"
	"strings"
	"unicode/utf8"

	"github.com/qnlbnsl/lgtm-studio/src/contracts/agentcapacity"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/linkrevision"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/registryhome"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/agents"
	bolt "go.etcd.io/bbolt"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
)

const (
	reportVersion    byte = 1
	eventWireLimit        = 48 << 10
	linkMessageLimit      = linkrevision.MessageBytes
	// A start can carry a 32 KiB repository file, an 8 KiB worktree path and 16 folder names.
	startWithSkippedFoldersLimit = 60 << 10
)

var errInvalidReport = errors.New("link: invalid report")

// errReplayHeld pauses the handoff of an intact retained event at its number. The row keeps
// its bytes and number until screening allows it or an authoritative mark covers it.
var errReplayHeld = errors.New("link: a retained event is held until credential screening allows it")

// replay belongs to the owner of one stream. Its ceiling is the last number
// handed to the sender, which a server can acknowledge before send returns.
type replay struct {
	store   *Store
	filter  *OutgoingFilter
	ceiling uint64
}

func newReplay(store *Store, through uint64) (*replay, error) {
	return newReplayWithFilter(store, through, nil)
}

func newReplayWithFilter(store *Store, through uint64, filter *OutgoingFilter) (*replay, error) {
	if err := store.screenReplay(through, filter); err != nil {
		return nil, err
	}
	if err := store.Ack(through); err != nil {
		return nil, err
	}
	return &replay{store: store, filter: filter, ceiling: through}, nil
}

func (s *Store) screenReplay(through uint64, filter *OutgoingFilter) error {
	if filter != nil && filter.refresh != nil {
		// Decide under the store lock whether a required suffix exists.
		s.mu.Lock()
		required, err := s.replayRange(through)
		s.mu.Unlock()
		if err != nil || !required {
			return err
		}
	}
	unlock := filter.lockSecrets()
	defer unlock()
	return s.validateReplay(through, filter, true)
}

func (s *Store) validateReplay(through uint64, filter *OutgoingFilter, screened bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	required, err := s.replayRange(through)
	if err != nil {
		return err
	}
	if required && !screened {
		return ErrStoreDamaged
	}
	for first := through + 1; first < s.events.next; first += maxUnackedEvents {
		if err := s.validateReplayBatch(first, maxUnackedEvents, filter); err != nil {
			return err
		}
	}
	return nil
}

// replayRange checks the watermark and reports whether history is required.
// The caller holds the store lock.
func (s *Store) replayRange(through uint64) (bool, error) {
	if err := s.ready(); err != nil {
		return false, err
	}
	floor := s.events.next - uint64(s.events.count)
	// The below-floor half overlaps the row checks of validateReplayBatch, and a mark equal to
	// next is refused again by Ack with ErrAckAhead. The overlap is intended (issue 1696).
	if through >= s.events.next || through < floor-1 {
		return false, ErrAckAhead
	}
	return through < s.events.next-1, nil
}

// validateReplayBatch checks consecutive rows with the store and filter locked.
func (s *Store) validateReplayBatch(first, limit uint64, filter *OutgoingFilter) error {
	return s.db.View(func(tx *bolt.Tx) error {
		cursor := tx.Bucket(eventsBucket).Cursor()
		start := numberKey(first)
		key, payload := cursor.Seek(start[:])
		end := min(first+limit, s.events.next)
		for number := first; number < end; number++ {
			expected := numberKey(number)
			// A missing number is also refused by the decode below, because the cursor then holds a
			// later row or none. Both checks stay on purpose (issue 1696).
			if !bytes.Equal(key, expected[:]) {
				return ErrStoreDamaged
			}
			event, err := decodeNumberedReport(number, payload)
			if err != nil || legacyReport(event) && !filter.reportTextSafe(event.ProtoReflect()) {
				return ErrStoreDamaged
			}
			key, payload = cursor.Next()
		}
		return nil
	})
}

// replayReadForTest, when a test sets it, runs before the replay reads the event after its
// ceiling. It lets a test know where the owner waits without reading goroutine stacks (issue 1674).
var replayReadForTest func(number uint64)

// next checks the next event and keeps registration locked through handoff.
func (r *replay) next(handoff ...func(*linkv1.Event)) (*linkv1.Event, error) {
	number := r.ceiling + 1
	if replayReadForTest != nil {
		replayReadForTest(number)
	}
	rows, err := r.store.Read(number, 1)
	if err == nil && len(rows) == 0 && number < r.store.Next() {
		// The next number may have advanced since the read.
		rows, err = r.store.Read(number, 1)
		if err == nil && len(rows) == 0 {
			return nil, ErrStoreDamaged
		}
	}
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	if rows[0].Seq != number {
		return nil, ErrStoreDamaged
	}
	event, err := decodeNumberedReport(number, rows[0].Payload)
	if err != nil {
		return nil, ErrStoreDamaged
	}
	unlock := r.filter.lockSecrets()
	defer unlock()
	if r.filter.screeningError() != nil {
		return nil, errReplayHeld
	}
	if !r.filter.reportTextSafe(event.ProtoReflect()) {
		if legacyReport(event) {
			// An unsafe required legacy event stops replay and keeps its bytes and number.
			return nil, ErrStoreDamaged
		}
		return nil, errReplayHeld
	}
	// Fit older install output after screening the whole piece. Keep its durable event number.
	if output := event.GetHarnessInstallOutput(); len(output.GetOutput()) > installOutputLimit {
		output.Output = output.Output[:installOutputLimit]
	}
	if len(handoff) != 0 && handoff[0] != nil {
		handoff[0](event)
	}
	r.ceiling = number
	return event, nil
}

func (r *replay) ack(through uint64) error {
	if through > r.ceiling {
		return ErrAckAhead
	}
	return r.store.Ack(through)
}

func encodeReport(event *linkv1.Event) ([]byte, error) {
	if !isUnnumberedReport(event) {
		return nil, errInvalidReport
	}
	data, err := (proto.MarshalOptions{}).MarshalAppend([]byte{reportVersion}, event)
	if err != nil {
		return nil, errInvalidReport
	}
	return data, nil
}

func decodeNumberedReport(number uint64, data []byte) (*linkv1.Event, error) {
	report, err := decodeReport(data)
	if err != nil {
		return nil, err
	}
	report.Number = number
	if proto.Size(report) > reportWireLimit(report) {
		return nil, ErrStoreDamaged
	}
	return report, nil
}

func reportWireLimit(event *linkv1.Event) int {
	if event.GetAgentStarts() != nil {
		return agentcapacity.InventoryEventBytes
	}
	if len(event.GetAgentStarted().GetSkippedReadOnlyFolders()) > 0 {
		return startWithSkippedFoldersLimit
	}
	return eventWireLimit
}

func decodeReport(data []byte) (*linkv1.Event, error) {
	event, err := decodeReportCandidate(data)
	if err != nil || !isUnnumberedReport(event) {
		return nil, ErrStoreDamaged
	}
	return event, nil
}

func decodeReportCandidate(data []byte) (*linkv1.Event, error) {
	if len(data) == 0 || data[0] != reportVersion {
		return nil, ErrStoreDamaged
	}
	event := new(linkv1.Event)
	if err := proto.Unmarshal(data[1:], event); err != nil {
		return nil, ErrStoreDamaged
	}
	return event, nil
}

// legacyReport names the reports of earlier sprints, whose unsafe retained rows stop replay.
// A structurally valid Sprint 5 row that newly matches a credential waits instead.
func legacyReport(event *linkv1.Event) bool {
	switch event.GetReport().(type) {
	case *linkv1.Event_Facts, *linkv1.Event_HarnessesFound, *linkv1.Event_FolderSeen:
		return true
	default:
		return false
	}
}

func isUnnumberedReport(event *linkv1.Event) bool {
	if event.GetNumber() != 0 || !event.GetHappenedAt().IsValid() {
		return false
	}
	switch report := event.GetReport().(type) {
	case *linkv1.Event_Facts:
		if report == nil {
			return false
		}
		facts := report.Facts
		return facts.GetCores() > 0 && validReportString(facts.GetOs(), 64) &&
			validReportString(facts.GetRunnerVersion(), 64) && validReportString(facts.GetWorkspace(), 256) &&
			validOptionalReportString(facts.Arch, testArchLimit) && validIsolation(facts.Isolation)
	case *linkv1.Event_HarnessesFound:
		if report == nil || report.HarnessesFound == nil {
			return false
		}
		rows := report.HarnessesFound.GetHarnesses()
		if len(rows) > 16 {
			return false
		}
		for _, row := range rows {
			switch row.GetName() {
			case "claude", "codex", "antigravity", "cursor", "opencode":
			default:
				return false
			}
			if !validReportString(row.GetVersion(), 64) {
				return false
			}
		}
		return true
	case *linkv1.Event_FolderSeen:
		return report != nil && validFolderReport(report.FolderSeen)
	default:
		// Sprint 5 arms carry no unknown field at any depth and respect the outer cap.
		return !hasUnknownFields(event.ProtoReflect()) && proto.Size(event) <= max(linkMessageLimit, reportWireLimit(event)) &&
			validAgentReport(event)
	}
}

func validFolderReport(seen *linkv1.FolderSeen) bool {
	if !validLinkCommandID(seen.GetOperationId()) || !validLinkCommandID(seen.GetCommandId()) {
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
	return facts != nil && facts.GetResolvedPath() != "" && validReportString(facts.GetResolvedPath(), 8192) &&
		facts.GetName() != "" && validReportText(facts.GetName()) &&
		facts.GetMainBranch() != "" && validReportText(facts.GetMainBranch()) &&
		optionalReportText(facts.CheckedOutBranch) && optionalReportText(facts.FirstCommit) &&
		optionalReportText(facts.CurrentCommit) &&
		validOptionalReportString(facts.Remote, 2048) && (facts.Remote == nil || !facts.GetRemoteOmitted()) &&
		validRootCommits(facts.RootCommits) && (!facts.GetRootsUnknown() || len(facts.RootCommits) == 0)
}

// validRootCommits checks a set of root commits as the server does (issue 2033): at most 32 Git
// object identifiers of 40 or 64 lowercase hexadecimal characters, sorted and without repeats.
func validRootCommits(roots []string) bool {
	if len(roots) > 32 {
		return false
	}
	for i, root := range roots {
		if len(root) != 40 && len(root) != 64 || strings.Trim(root, "0123456789abcdef") != "" ||
			i > 0 && roots[i-1] >= root {
			return false
		}
	}
	return true
}

// validIsolation checks the probe of the machine's sandbox in Facts, as the server does (stage 2,
// part 12): a known kind and state, a version of 1 to 64 bytes, and at most 16 harness names of 1 to
// 32 bytes. Facts without a probe have none.
func validIsolation(isolation *linkv1.Isolation) bool {
	if isolation == nil {
		return true
	}
	if _, ok := linkv1.IsolationKind_name[int32(isolation.GetKind())]; !ok ||
		isolation.GetKind() == linkv1.IsolationKind_ISOLATION_KIND_UNSPECIFIED {
		return false
	}
	if isolation.GetCodexExternalSandbox() && (isolation.GetKind() != linkv1.IsolationKind_ISOLATION_KIND_SEATBELT ||
		isolation.GetState() != linkv1.IsolationState_ISOLATION_STATE_WORKS) {
		return false
	}
	for _, state := range []linkv1.IsolationState{isolation.GetState(), isolation.GetPrivateNetwork()} {
		if _, ok := linkv1.IsolationState_name[int32(state)]; !ok {
			return false
		}
	}
	if isolation.GetState() == linkv1.IsolationState_ISOLATION_STATE_UNSPECIFIED ||
		!validOptionalReportString(isolation.Version, 64) || len(isolation.GetNestedHarnesses()) > 16 {
		return false
	}
	for _, name := range isolation.GetNestedHarnesses() {
		if name == "" || !validReportString(name, 32) {
			return false
		}
	}
	return true
}

func validOptionalReportString(value *string, limit int) bool {
	return value == nil || *value != "" && validReportString(*value, limit)
}

func optionalReportText(value *string) bool {
	return value == nil || *value != "" && validReportText(*value)
}

func validReportString(value string, limit int) bool {
	return len(value) <= limit && validReportText(value)
}

func validReportText(value string) bool {
	return utf8.ValidString(value) && !strings.ContainsRune(value, 0)
}

// Limits of the Sprint 5 reports, from the frozen contract.
const (
	sessionIDLimit      = 256
	choiceIDLimit       = 128
	branchLimit         = 1024
	commitLimit         = 128
	textPieceLimit      = 16384
	textItemLimit       = 32768
	toolTitleLimit      = 512
	noteSubjectLimit    = 1024
	descriptionLimit    = 32768
	adapterVersionLimit = 128
	worktreePathLimit   = 8192
	toolPreviewLimit    = 2048
	toolOutputLimit     = 1 << 20
)

// describedHarness names the harnesses whose adapter the runner can describe and start: those with
// a profile in the runner (stage 2, part 7, rule 2).
func describedHarness(name string) bool {
	return agents.KnownHarness(name)
}

// validAgentReport checks the shape of the reports that Sprint 5 and revision 4 add.
func validAgentReport(event *linkv1.Event) bool {
	switch report := event.GetReport().(type) {
	case *linkv1.Event_AgentStarted:
		if report == nil {
			return false
		}
		started := report.AgentStarted
		return started != nil && validAgentIdentity(started.GetAgentId(), started.GetStartId(), started.GetRunId()) &&
			(len(started.AppliedFilesSha256) == 0 || len(started.AppliedFilesSha256) == sha256.Size) &&
			started.GetSessionId() != "" && validReportString(started.GetSessionId(), sessionIDLimit) &&
			validOptionalReportString(started.CheckedOutBranch, branchLimit) &&
			validOptionalReportString(started.ModelId, choiceIDLimit) &&
			validOptionalReportString(started.EffortId, choiceIDLimit) &&
			validOptionalReportString(started.ModeId, choiceIDLimit) &&
			validSkippedReadOnlyFolders(started.SkippedReadOnlyFolders) &&
			len(started.ToolGuide) <= toolGuideLimit && utf8.ValidString(started.ToolGuide) &&
			validRootCommits(started.RootCommits) &&
			validOptionalReportString(started.WorktreePath, worktreePathLimit)
	case *linkv1.Event_AgentStartFailed:
		if report == nil {
			return false
		}
		failed := report.AgentStartFailed
		return failed != nil && validAgentIdentity(failed.GetAgentId(), failed.GetStartId(), failed.GetRunId()) &&
			validStartFailureReason(failed.GetReason()) && validOptionalReportString(failed.FirstCommit, commitLimit) &&
			validReportString(failed.GetErrorMessage(), agents.DiagnosticMessageLimit) &&
			(failed.GetAdapterRefusal() == "" || (failed.GetReason() == linkv1.AgentReportReason_AGENT_REPORT_REASON_OTHER &&
				validReportString(failed.GetAdapterRefusal(), agents.DiagnosticMessageLimit)))
	case *linkv1.Event_AgentEnded:
		if report == nil {
			return false
		}
		ended := report.AgentEnded
		return ended != nil && validAgentIdentity(ended.GetAgentId(), ended.GetStartId(), ended.GetRunId()) &&
			validEndReason(ended.GetReason()) && validOptionalReportString(ended.FirstCommit, commitLimit)
	case *linkv1.Event_ThreadOutput:
		return report != nil && report.ThreadOutput != nil && validThreadOutput(report.ThreadOutput)
	case *linkv1.Event_TurnEnded:
		if report == nil {
			return false
		}
		ended := report.TurnEnded
		return ended != nil && validAgentIdentity(ended.GetAgentId(), ended.GetStartId(), ended.GetRunId()) &&
			validReportedTerminalTurn(ended.GetTurn(), ended.TerminalTurnId) && ended.GetOutcome() >= linkv1.TurnOutcome_TURN_OUTCOME_FINISHED &&
			ended.GetOutcome() <= linkv1.TurnOutcome_TURN_OUTCOME_FAILED && validTurnUsage(ended.GetUsage()) &&
			validReportString(ended.GetErrorMessage(), agents.DiagnosticMessageLimit)
	case *linkv1.Event_AccountUsageObserved:
		return report != nil && validAccountUsage(report.AccountUsageObserved)
	case *linkv1.Event_HarnessDescribed:
		return report != nil && report.HarnessDescribed != nil && validHarnessDescribed(report.HarnessDescribed)
	case *linkv1.Event_RepositoryCloned, *linkv1.Event_BranchMerged, *linkv1.Event_BranchLogSeen:
		_, valid := validFolderOperationReport(event)
		return valid
	case *linkv1.Event_FolderScanned, *linkv1.Event_ChildrenListed, *linkv1.Event_SigningKeyMade:
		_, valid := validOnboardingReport(event)
		return valid
	case *linkv1.Event_TestToolsFound, *linkv1.Event_TestsListed, *linkv1.Event_TestResults, *linkv1.Event_TestPartEnded:
		return validTestReport(event)
	case *linkv1.Event_TestSourcePacked:
		return report != nil && validTestSourcePacked(report.TestSourcePacked)
	case *linkv1.Event_RepositoryMade:
		return report != nil && report.RepositoryMade != nil && validRepositoryMade(report.RepositoryMade)
	case *linkv1.Event_AgentStarts:
		return report != nil && report.AgentStarts != nil && validHeldStarts(report.AgentStarts.GetStarts())
	case *linkv1.Event_RequestAsked:
		// A request is the largest report of an agent. Its numbered event must stay within the
		// limit of every event, so the number's tag and value are left room.
		return report != nil && validRequestAsked(report.RequestAsked) && proto.Size(event)+11 <= eventWireLimit
	case *linkv1.Event_RequestClosed:
		if report == nil {
			return false
		}
		closed := report.RequestClosed
		return closed != nil && validAgentIdentity(closed.GetAgentId(), closed.GetStartId(), closed.GetRunId()) &&
			validReportNumber(closed.GetRequest())
	case *linkv1.Event_ContextObserved:
		return report != nil && validContextObserved(report.ContextObserved)
	case *linkv1.Event_SignInOutput:
		return report != nil && validSignInOutput(report.SignInOutput)
	case *linkv1.Event_HarnessInstallOutput:
		return report != nil && validHarnessInstallOutput(report.HarnessInstallOutput)
	case *linkv1.Event_SignInFinished:
		return report != nil && validSignInFinished(report.SignInFinished)
	case *linkv1.Event_SignInCode:
		return report != nil && validSignInCode(report.SignInCode)
	case *linkv1.Event_PreviewObserved:
		return report != nil && validPreviewObserved(report.PreviewObserved)
	case *linkv1.Event_ActionRunStarted, *linkv1.Event_ActionStepChanged, *linkv1.Event_ActionRunEnded:
		return validActionReport(event)
	case *linkv1.Event_AgentTerminal:
		// The state of an interactive agent's own program (the interactive run mode), in the shape
		// that the server's inbox accepts.
		if report == nil {
			return false
		}
		terminal := report.AgentTerminal
		return terminal != nil && validAgentIdentity(terminal.GetAgentId(), terminal.GetStartId(), terminal.GetRunId()) &&
			validCommandID(terminal.GetTerminalId()) && terminal.GetWriterFence() != 0 && terminal.GetWriterFence() <= 1<<63-1 &&
			terminal.GetState() >= linkv1.AgentTerminalState_AGENT_TERMINAL_STATE_READY &&
			terminal.GetState() <= linkv1.AgentTerminalState_AGENT_TERMINAL_STATE_WAITING &&
			(terminal.GetState() == linkv1.AgentTerminalState_AGENT_TERMINAL_STATE_WAITING) == (terminal.GetDialogText() != "") &&
			validReportString(terminal.GetDialogText(), terminalDialogLimit)
	case *linkv1.Event_AgentStartInstalling:
		return report != nil && validAgentStartInstalling(report.AgentStartInstalling)
	case *linkv1.Event_AgentIdleClose:
		return report != nil && validAgentIdleClose(report.AgentIdleClose)
	case *linkv1.Event_MessageDelivered:
		if report == nil {
			return false
		}
		delivered := report.MessageDelivered
		return delivered != nil && validAgentIdentity(delivered.GetAgentId(), delivered.GetStartId(), delivered.GetRunId()) &&
			delivered.GetItem() != 0 && delivered.GetItem() <= 1<<63-1 &&
			delivered.GetOutcome() >= linkv1.MessageDeliveryOutcome_MESSAGE_DELIVERY_OUTCOME_STEERED &&
			delivered.GetOutcome() <= linkv1.MessageDeliveryOutcome_MESSAGE_DELIVERY_OUTCOME_WITHHELD
	default:
		return false
	}
}

// toolGuideLimit bounds the guide to the tools of a start in its report.
const toolGuideLimit = 32 << 10

func validSkippedReadOnlyFolders(folders []string) bool {
	if len(folders) > 16 {
		return false
	}
	for _, folder := range folders {
		if !validReportString(folder, 1024) || (!strings.HasPrefix(folder, "/") && !strings.HasPrefix(folder, "~/")) {
			return false
		}
	}
	return true
}

// contextTokenLimit bounds both numbers of ContextObserved, as the runner bounds a reading.
const contextTokenLimit = 10_000_000

// validContextObserved checks a reading of the context: its agent, start and producing run, a
// context window from 1 through 10,000,000 tokens, and tokens in use from 0 through 10,000,000.
func validContextObserved(observed *linkv1.ContextObserved) bool {
	return observed != nil && validAgentIdentity(observed.GetAgentId(), observed.GetStartId(), observed.GetRunId()) &&
		observed.GetWindowTokens() >= 1 && observed.GetWindowTokens() <= contextTokenLimit &&
		observed.GetUsedTokens() <= contextTokenLimit
}

// validAgentStartInstalling checks the wait of a start for a development tool. An empty tool ends the wait.
func validAgentStartInstalling(report *linkv1.AgentStartInstalling) bool {
	return report != nil && validAgentIdentity(report.GetAgentId(), report.GetStartId(), report.GetRunId()) &&
		validReportString(report.GetTool(), 64)
}

func validAgentIdentity(agent, start, run string) bool {
	return validLinkCommandID(agent) && validLinkCommandID(start) && validLinkCommandID(run)
}

func validStartFailureReason(reason linkv1.AgentReportReason) bool {
	switch reason {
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
		linkv1.AgentReportReason_AGENT_REPORT_REASON_MACHINE_RESTARTED,
		linkv1.AgentReportReason_AGENT_REPORT_REASON_ACCOUNT_CHANGED,
		linkv1.AgentReportReason_AGENT_REPORT_REASON_ACCOUNT_CHECK_DIED,
		linkv1.AgentReportReason_AGENT_REPORT_REASON_ISOLATION_UNAVAILABLE,
		linkv1.AgentReportReason_AGENT_REPORT_REASON_MEMORY_LIMIT,
		linkv1.AgentReportReason_AGENT_REPORT_REASON_OTHER:
		return true
	}
	return false
}

func validEndReason(reason linkv1.AgentReportReason) bool {
	switch reason {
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
	}
	return false
}

// The bounds of a reported request, from the contract of stage 1, part 2.
const (
	requestTitleLimit             = 512
	requestCommandLimit           = 8192
	requestFolderLimit            = 8192
	requestPreviewLimit           = 4096
	requestPathLimit              = 1024
	requestPathCount              = 32
	requestHostLimit              = 255
	requestToolLimit              = 128
	requestChoiceCount            = 8
	requestChoiceLabelLimit       = 128
	requestMessageLimit           = 4096
	requestQuestionCount          = 4
	requestQuestionHeaderLimit    = 128
	requestQuestionTextLimit      = 2048
	requestOptionCount            = 8
	requestOptionLabelLimit       = 256
	requestOptionDescriptionLimit = 1024
)

// validReportNumber accepts a turn or a request number from 1 that the server stores.
func validReportNumber(number uint64) bool {
	return number != 0 && number <= 1<<63-1
}

// validRequestAsked checks a reported request as the server checks it: the agent, start, run and
// turn, a request number from 1, an optional item, and exactly one body within the contract.
func validRequestAsked(asked *linkv1.RequestAsked) bool {
	if asked == nil || !validAgentIdentity(asked.GetAgentId(), asked.GetStartId(), asked.GetRunId()) ||
		!validReportedTerminalTurn(asked.GetTurn(), asked.TerminalTurnId) || !validReportNumber(asked.GetRequest()) ||
		asked.ItemId != nil && !validLinkCommandID(asked.GetItemId()) {
		return false
	}
	switch body := asked.GetBody().(type) {
	case *linkv1.RequestAsked_Permission:
		return body != nil && validPermissionAsked(body.Permission)
	case *linkv1.RequestAsked_Question:
		return body != nil && validQuestionAsked(body.Question)
	}
	return false
}

// validPermissionAsked accepts a subject that fits the action, or none, because the filter leaves
// out a key that holds a secret. Only Execute names a folder, and only Mode has choices.
func validPermissionAsked(asked *linkv1.PermissionAsked) bool {
	action := asked.GetAction()
	if asked == nil || action < linkv1.RequestAction_REQUEST_ACTION_READ || action > linkv1.RequestAction_REQUEST_ACTION_SANDBOX ||
		!validReportString(asked.GetTitle(), requestTitleLimit) || !validReportString(asked.GetPreview(), requestPreviewLimit) {
		return false
	}
	switch subject := asked.GetSubject().(type) {
	case nil:
	case *linkv1.PermissionAsked_Command:
		if action != linkv1.RequestAction_REQUEST_ACTION_EXECUTE || subject.Command == "" ||
			!validReportString(subject.Command, requestCommandLimit) {
			return false
		}
	case *linkv1.PermissionAsked_Files:
		if action != linkv1.RequestAction_REQUEST_ACTION_READ && action != linkv1.RequestAction_REQUEST_ACTION_EDIT ||
			subject.Files == nil || len(subject.Files.GetPaths()) > requestPathCount {
			return false
		}
		for _, resolved := range subject.Files.GetPaths() {
			if !validRequestPath(resolved) {
				return false
			}
		}
	case *linkv1.PermissionAsked_Host:
		if action != linkv1.RequestAction_REQUEST_ACTION_FETCH || !validRequestHost(subject.Host) {
			return false
		}
	case *linkv1.PermissionAsked_Tool:
		tool := subject.Tool
		if action != linkv1.RequestAction_REQUEST_ACTION_TOOL || tool == nil ||
			!validReportString(tool.GetServer(), requestToolLimit) ||
			tool.GetName() == "" || !validReportString(tool.GetName(), requestToolLimit) {
			return false
		}
	default:
		return false
	}
	if asked.Folder != nil && (action != linkv1.RequestAction_REQUEST_ACTION_EXECUTE ||
		!validOptionalReportString(asked.Folder, requestFolderLimit)) {
		return false
	}
	if action != linkv1.RequestAction_REQUEST_ACTION_MODE {
		return len(asked.GetChoices()) == 0
	}
	return validRequestChoices(asked.GetChoices())
}

// validRequestPath accepts a clean absolute path of at most 1,024 bytes.
func validRequestPath(resolved string) bool {
	return resolved != "" && validReportString(resolved, requestPathLimit) && path.IsAbs(resolved) &&
		path.Clean(resolved) == resolved
}

// validRequestHost accepts a host of at most 255 bytes without spaces, slashes or control
// characters.
func validRequestHost(host string) bool {
	if host == "" || !validReportString(host, requestHostLimit) {
		return false
	}
	return !strings.ContainsFunc(host, func(char rune) bool {
		return char <= ' ' || char == 0x7f || char == '/' || char == '\\'
	})
}

// validRequestChoices accepts one to eight choices with distinct numbers. An allowing choice names
// one of the five levels, and a refusing choice names none.
func validRequestChoices(choices []*linkv1.RequestChoice) bool {
	if len(choices) == 0 || len(choices) > requestChoiceCount {
		return false
	}
	seen := make(map[uint32]bool, len(choices))
	for _, choice := range choices {
		if choice == nil || seen[choice.GetId()] || choice.GetLabel() == "" ||
			!validReportString(choice.GetLabel(), requestChoiceLabelLimit) {
			return false
		}
		seen[choice.GetId()] = true
		level := choice.GetLevel()
		levelNamed := level >= linkv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY &&
			level <= linkv1.PermissionLevel_PERMISSION_LEVEL_FULL_ACCESS
		if choice.GetAllows() != levelNamed || !choice.GetAllows() && level != linkv1.PermissionLevel_PERMISSION_LEVEL_UNSPECIFIED {
			return false
		}
	}
	return true
}

// validQuestionAsked accepts a form of one to four questions. Each question has a text and at most
// eight options, and each option has a label.
func validQuestionAsked(asked *linkv1.QuestionAsked) bool {
	if asked == nil || !validReportString(asked.GetMessage(), requestMessageLimit) ||
		len(asked.GetQuestions()) == 0 || len(asked.GetQuestions()) > requestQuestionCount {
		return false
	}
	for _, question := range asked.GetQuestions() {
		if question == nil || !validReportString(question.GetHeader(), requestQuestionHeaderLimit) ||
			question.GetText() == "" || !validReportString(question.GetText(), requestQuestionTextLimit) ||
			len(question.GetOptions()) > requestOptionCount {
			return false
		}
		for _, option := range question.GetOptions() {
			if option == nil || option.GetLabel() == "" || !validReportString(option.GetLabel(), requestOptionLabelLimit) ||
				!validReportString(option.GetDescription(), requestOptionDescriptionLimit) {
				return false
			}
		}
	}
	return true
}

// validReportedTerminalTurn requires exactly one source of a turn's identity.
func validReportedTerminalTurn(turn uint64, terminal *string) bool {
	if terminal != nil {
		return turn == 0 && validLinkCommandID(*terminal)
	}
	return turn != 0 && turn <= 1<<63-1
}

func validThreadOutput(output *linkv1.ThreadOutput) bool {
	if !validAgentIdentity(output.GetAgentId(), output.GetStartId(), output.GetRunId()) ||
		!validLinkCommandID(output.GetItemId()) ||
		output.TerminalTurnId != nil && !validReportedTerminalTurn(output.GetTurn(), output.TerminalTurnId) {
		return false
	}
	if part, ok := output.GetPart().(*linkv1.ThreadOutput_InteractiveProgress); ok {
		return part != nil && part.InteractiveProgress && output.GetTurn() <= 1<<63-1 && output.GetKind() == linkv1.ThreadOutputKind_THREAD_OUTPUT_KIND_UNSPECIFIED &&
			validOptionalReportString(output.ObservedModelId, 128) && validOptionalReportString(output.ObservedEffortId, 128) &&
			validOptionalReportString(output.ObservedModeId, 128)
	}
	if output.ObservedModelId != nil || output.ObservedEffortId != nil || output.ObservedModeId != nil {
		return false
	}
	if part, ok := output.GetPart().(*linkv1.ThreadOutput_OwnerPrompt); ok {
		return part != nil && output.TerminalTurnId != nil && output.GetKind() == linkv1.ThreadOutputKind_THREAD_OUTPUT_KIND_UNSPECIFIED &&
			strings.TrimSpace(part.OwnerPrompt) != "" && validReportString(part.OwnerPrompt, textItemLimit)
	}
	if !validReportedTerminalTurn(output.GetTurn(), output.TerminalTurnId) {
		note, ok := output.GetPart().(*linkv1.ThreadOutput_Note)
		if output.GetTurn() != 0 || !ok || note == nil || note.Note.GetKind() != linkv1.OutputNoteKind_OUTPUT_NOTE_KIND_COMPACTED {
			return false
		}
	}
	switch part := output.GetPart().(type) {
	case *linkv1.ThreadOutput_Text:
		if part == nil {
			return false
		}
		text := part.Text
		piece := text.GetText()
		return text != nil && output.GetKind() == linkv1.ThreadOutputKind_THREAD_OUTPUT_KIND_AGENT &&
			piece != "" && validReportString(piece, textPieceLimit) &&
			uint64(text.GetPosition())+uint64(len(piece)) <= textItemLimit
	case *linkv1.ThreadOutput_Tool:
		if part == nil {
			return false
		}
		tool := part.Tool
		return tool != nil && output.GetKind() == linkv1.ThreadOutputKind_THREAD_OUTPUT_KIND_TOOLS &&
			validReportString(tool.GetTitle(), toolTitleLimit) &&
			tool.GetRevision() >= 1 && tool.GetRevision() <= 1<<63-1 &&
			tool.GetStatus() >= linkv1.ToolStatus_TOOL_STATUS_PENDING && tool.GetStatus() <= linkv1.ToolStatus_TOOL_STATUS_FAILED &&
			tool.GetKind() >= linkv1.ToolKind_TOOL_KIND_READ && tool.GetKind() <= linkv1.ToolKind_TOOL_KIND_OTHER &&
			validReportString(tool.GetPreview(), toolPreviewLimit) && tool.GetOutputBytes() <= toolOutputLimit
	case *linkv1.ThreadOutput_ToolOutput:
		if part == nil {
			return false
		}
		piece := part.ToolOutput
		text := piece.GetText()
		return piece != nil && output.GetKind() == linkv1.ThreadOutputKind_THREAD_OUTPUT_KIND_TOOL_OUTPUT &&
			text != "" && validReportString(text, textPieceLimit) &&
			uint64(piece.GetPosition())+uint64(len(text)) <= toolOutputLimit
	case *linkv1.ThreadOutput_Note:
		if part == nil {
			return false
		}
		note := part.Note
		return note != nil && output.GetKind() == linkv1.ThreadOutputKind_THREAD_OUTPUT_KIND_NOTE &&
			note.GetKind() >= linkv1.OutputNoteKind_OUTPUT_NOTE_KIND_PERMISSION_REFUSED &&
			note.GetKind() <= linkv1.OutputNoteKind_OUTPUT_NOTE_KIND_COMPACTION_FAILED &&
			validOptionalReportString(note.Subject, noteSubjectLimit)
	default:
		return false
	}
}

func validHarnessDescribed(described *linkv1.HarnessDescribed) bool {
	if !validLinkCommandID(described.GetCommandId()) || (described.GetRegistryAccount() == nil && !describedHarness(described.GetHarness()) || described.GetRegistryAccount() != nil && !registryhome.ValidID(described.GetHarness())) {
		return false
	}
	if described.GetAdapterRefusal() != "" &&
		(described.GetFailure() != linkv1.HarnessDescriptionFailure_HARNESS_DESCRIPTION_FAILURE_ADAPTER_MISSING ||
			!validReportString(described.GetAdapterRefusal(), agents.DiagnosticMessageLimit)) {
		return false
	}
	switch result := described.GetResult().(type) {
	case *linkv1.HarnessDescribed_RegistryAccount:
		if result == nil || result.RegistryAccount == nil {
			return false
		}
		check := result.RegistryAccount
		_, known := v1.RegistryCheckFailure_name[int32(check.Failure)]
		return known && (!check.Works || check.Revision > 0 && check.Failure == 0)
	case *linkv1.HarnessDescribed_Description:
		if result == nil {
			return false
		}
		description := result.Description
		if description == nil || proto.Size(description) > descriptionLimit ||
			!validReportString(description.GetAdapterVersion(), adapterVersionLimit) ||
			!validHarnessOptions(description.GetModes()) || !validHarnessOptions(description.GetDefaultModelEfforts()) {
			return false
		}
		for _, model := range description.GetModels() {
			if model == nil || !validHarnessChoice(model.GetId(), model.GetLabel()) || !validHarnessOptions(model.GetEfforts()) {
				return false
			}
		}
		return validDescribedAccount(described.GetHarness(), description)
	case *linkv1.HarnessDescribed_Failure:
		return result != nil && result.Failure >= linkv1.HarnessDescriptionFailure_HARNESS_DESCRIPTION_FAILURE_ADAPTER_MISSING &&
			result.Failure <= linkv1.HarnessDescriptionFailure_HARNESS_DESCRIPTION_FAILURE_OTHER
	default:
		return false
	}
}

func validHarnessOptions(options []*linkv1.HarnessOption) bool {
	for _, option := range options {
		if option == nil || !validHarnessChoice(option.GetId(), option.GetLabel()) {
			return false
		}
	}
	return true
}

func validHarnessChoice(id, label string) bool {
	return id != "" && validReportString(id, choiceIDLimit) && validReportString(label, choiceIDLimit)
}

func validRepositoryMade(made *linkv1.RepositoryMade) bool {
	if !validLinkCommandID(made.GetOperationId()) || !validLinkCommandID(made.GetCommandId()) {
		return false
	}
	switch result := made.GetResult().(type) {
	case *linkv1.RepositoryMade_Facts:
		return result != nil && validFolderFacts(result.Facts)
	case *linkv1.RepositoryMade_Refusal:
		return result != nil && result.Refusal >= linkv1.RepositoryRefusal_REPOSITORY_REFUSAL_NAME_EXISTS &&
			result.Refusal <= linkv1.RepositoryRefusal_REPOSITORY_REFUSAL_INITIALIZATION_FAILED
	default:
		return false
	}
}

// validHeldStarts requires a sorted inventory without a repeated agent or start.
func validHeldStarts(starts []*linkv1.HeldAgentStart) bool {
	if len(starts) > agentcapacity.Max {
		return false
	}
	agents := make(map[string]struct{}, len(starts))
	for i, start := range starts {
		if start == nil || !validAgentIdentity(start.GetAgentId(), start.GetStartId(), start.GetRunId()) ||
			i > 0 && starts[i-1].GetStartId() >= start.GetStartId() {
			return false
		}
		if _, repeated := agents[start.GetAgentId()]; repeated {
			return false
		}
		agents[start.GetAgentId()] = struct{}{}
	}
	return true
}

func hasUnknownFields(message protoreflect.Message) bool {
	if len(message.GetUnknown()) != 0 {
		return true
	}
	unknown := false
	message.Range(func(field protoreflect.FieldDescriptor, value protoreflect.Value) bool {
		switch {
		case field.IsList() && field.Kind() == protoreflect.MessageKind:
			list := value.List()
			for i := 0; !unknown && i < list.Len(); i++ {
				unknown = hasUnknownFields(list.Get(i).Message())
			}
		case !field.IsList() && !field.IsMap() && field.Kind() == protoreflect.MessageKind:
			unknown = hasUnknownFields(value.Message())
		}
		return !unknown
	})
	return unknown
}

// The bounds of account usage, from the contract of stage 1, part 4.
const (
	usageLimitCount     = 16
	usageModelRowCount  = 16
	usageWindowKeyLimit = 64
	usageModelLimit     = 128
	usageBasisPointsMax = 10000
)

// validUsageAccountID accepts 64 lowercase hexadecimal characters.
func validUsageAccountID(id string) bool {
	if len(id) != 64 {
		return false
	}
	for i := range len(id) {
		if c := id[i]; !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

// validUsageWindowKey accepts a machine-readable bucket and slot: lowercase letters, digits,
// underscore, hyphen and dot, at most 64 bytes.
func validUsageWindowKey(key string) bool {
	if key == "" || len(key) > usageWindowKeyLimit {
		return false
	}
	for i := range len(key) {
		if c := key[i]; !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_' || c == '-' || c == '.') {
			return false
		}
	}
	return true
}

// validAccountUsage checks a reading of an account as the server checks it: a described harness,
// an account identifier, a sample time, at most 16 windows with distinct keys, and each window's
// bounds.
func validAccountUsage(observed *linkv1.AccountUsageObserved) bool {
	if observed == nil || !describedHarness(observed.GetHarness()) || !validUsageAccountID(observed.GetAccountId()) ||
		observed.CredentialRevision > math.MaxInt64 || observed.CredentialRevision != 0 && observed.GetSignInId() == "" ||
		!observed.GetObservedAt().IsValid() || len(observed.GetLimits()) > usageLimitCount {
		return false
	}
	keys := make(map[string]bool, len(observed.GetLimits()))
	for _, limit := range observed.GetLimits() {
		if limit == nil || !validUsageWindowKey(limit.GetKey()) || keys[limit.GetKey()] ||
			!validOptionalReportString(limit.ModelId, usageModelLimit) ||
			limit.WindowMinutes != nil && limit.GetWindowMinutes() == 0 ||
			limit.UsedBasisPoints != nil && limit.GetUsedBasisPoints() > usageBasisPointsMax ||
			limit.ResetsAt != nil && !limit.GetResetsAt().IsValid() ||
			limit.GetSignal() < linkv1.LimitSignal_LIMIT_SIGNAL_UNSPECIFIED || limit.GetSignal() > linkv1.LimitSignal_LIMIT_SIGNAL_REJECTED {
			return false
		}
		keys[limit.GetKey()] = true
	}
	return true
}

// validDescribedAccount checks the account of a description. An empty identifier says that the
// harness is signed in without a readable identity. A reading needs the description's account, and
// is complete.
func validDescribedAccount(harness string, description *linkv1.HarnessDescription) bool {
	if description.AccountId != nil && description.GetAccountId() != "" && !validUsageAccountID(description.GetAccountId()) {
		return false
	}
	usage := description.GetAccountUsage()
	if usage == nil {
		return true
	}
	return description.AccountId != nil && usage.CredentialRevision == 0 && usage.GetComplete() && usage.GetHarness() == harness &&
		usage.GetAccountId() == description.GetAccountId() && validAccountUsage(usage)
}

// validTurnUsage checks the tokens of a turn: at most 16 rows with distinct models.
func validTurnUsage(rows []*linkv1.TurnModelUsage) bool {
	if len(rows) > usageModelRowCount {
		return false
	}
	models := make(map[string]bool, len(rows))
	for _, row := range rows {
		if row == nil || !validOptionalReportString(row.ModelId, usageModelLimit) {
			return false
		}
		key := "\x00"
		if row.ModelId != nil {
			key = row.GetModelId()
		}
		if models[key] {
			return false
		}
		models[key] = true
	}
	return true
}

// Limits of the reports of a test job, from link revision 4 as amended on 2026-12-02.
const (
	testToolLimit        = 32
	testToolNameLimit    = 32
	testToolVersionLimit = 64
	testOutputLimit      = 16384
)

// validTestReport checks the shape of the reports of a test job (stage 2, part 11): a canonical
// job, items of at most 1 KiB without a line break in pages of at most 40 KiB, outcomes and faults
// of the fixed lists, and outputs of at most 16 KiB.
func validTestReport(event *linkv1.Event) bool {
	switch report := event.GetReport().(type) {
	case *linkv1.Event_TestToolsFound:
		found := report.TestToolsFound
		if found == nil || len(found.GetTools()) > testToolLimit {
			return false
		}
		for _, tool := range found.GetTools() {
			if !validTestToolName(tool.GetName()) || !validOptionalReportString(tool.Version, testToolVersionLimit) {
				return false
			}
		}
		return true
	case *linkv1.Event_TestsListed:
		listed := report.TestsListed
		return listed != nil && validLinkCommandID(listed.GetJobId()) && listed.GetPages() > 0 &&
			listed.GetPage() < listed.GetPages() && (len(listed.GetItems()) == 0 || validTestItems(listed.GetItems())) &&
			(listed.Fault == nil || validTestFault(listed.GetFault()))
	case *linkv1.Event_TestResults:
		results := report.TestResults
		if results == nil || !validLinkCommandID(results.GetJobId()) || len(results.GetResults()) == 0 {
			return false
		}
		size := 0
		for _, result := range results.GetResults() {
			size += len(result.GetItem())
			if !validTestItems([]string{result.GetItem()}) ||
				result.GetOutcome() < linkv1.TestItemOutcome_TEST_ITEM_OUTCOME_PASSED ||
				result.GetOutcome() > linkv1.TestItemOutcome_TEST_ITEM_OUTCOME_MEMORY_CAP ||
				!validTestOutput(result.Output) {
				return false
			}
		}
		return size <= testPageLimit
	case *linkv1.Event_TestPartEnded:
		ended := report.TestPartEnded
		return ended != nil && validLinkCommandID(ended.GetJobId()) && validTestFault(ended.GetFault()) &&
			validTestOutput(ended.Output)
	default:
		return false
	}
}

func validTestToolName(name string) bool {
	if name == "" || len(name) > testToolNameLimit {
		return false
	}
	for _, r := range name {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-') {
			return false
		}
	}
	return true
}

// validTestFault allows the faults of the contract. The value 8 is reserved (issue 2033).
func validTestFault(fault linkv1.TestJobFault) bool {
	return fault >= linkv1.TestJobFault_TEST_JOB_FAULT_UNSPECIFIED && fault <= linkv1.TestJobFault_TEST_JOB_FAULT_OTHER_REPOSITORY &&
		fault != linkv1.TestJobFault(8)
}

func validTestOutput(output *string) bool {
	return output == nil || validReportString(*output, testOutputLimit)
}
