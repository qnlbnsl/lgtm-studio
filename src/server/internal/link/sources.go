package link

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"regexp"
	"strings"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/foldertarget"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// The bounds of test runs on the link. Stage 2, part 11.
const (
	// TestSourceLimit is the largest source of a run, 256 MiB.
	TestSourceLimit = 256 << 20
	// TestSourceChunkLimit is the largest data part of PutTestSource and GetTestSource.
	TestSourceChunkLimit = 32 << 10
	// TestItemLimit is the longest name of an item.
	TestItemLimit = 1 << 10
	// TestPageLimit is the most bytes of items in one page of TestsListed or RunTestPart.
	TestPageLimit = 40 << 10
	// TestOutputLimit is the longest output of an item or a part.
	TestOutputLimit = 16 << 10
	// TestDefinitionLimit is the largest test definition.
	TestDefinitionLimit = 16 << 10
	// TestLegItemLimit is the most items of a leg in one run.
	TestLegItemLimit = 20_000
	// testExceptionLimit is the most budget exceptions of a part.
	testExceptionLimit = 200
	// testChangedPathLimit is the most changed paths of a source.
	testChangedPathLimit = 500
	// testChangedPathBytes is the most bytes of changed paths of a source.
	testChangedPathBytes = 24 << 10
)

var (
	// TestTreeID is the identifier of a Git tree: 40 or 64 lowercase hexadecimal characters.
	TestTreeID = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64})$`)
	// TestSuiteKey is the key of a suite: a lowercase letter, then lowercase letters, digits and
	// dashes, 1 to 32 in all.
	TestSuiteKey = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)
	// TestToolName is the name of a test tool.
	TestToolName = regexp.MustCompile(`^[a-z0-9-]{1,32}$`)
	testCommit   = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64})$`)
)

var errNoTestSources = errors.New("No part answers requests for test sources.")

// HasTestSource answers whether the server holds a packed source, for the owner of the header.
func (s *Service) HasTestSource(ctx context.Context, req *connect.Request[linkv1.HasTestSourceRequest]) (*connect.Response[linkv1.HasTestSourceResponse], error) {
	msg := req.Msg
	return serveUnaryLink(ctx, s, req.Header().Values(linkTokenHeader),
		ValidTestSourceHeader(msg.GetHeader()) && proto.Size(msg) <= unaryLinkLimit,
		func(ctx context.Context, tx *store.Tx, state *State, machineID, _ string) (*linkv1.HasTestSourceResponse, error) {
			sources := state.testSources()
			if sources == nil {
				return nil, connect.NewError(connect.CodeUnimplemented, errNoTestSources)
			}
			held, err := sources.HasTestSource(ctx, tx, machineID, msg.GetHeader())
			if err != nil {
				return nil, err
			}
			return &linkv1.HasTestSourceResponse{Held: held}, nil
		})
}

// PutTestSource receives a packed source: one header, then data parts of at most 32 KiB in order.
// The part stores it when the byte count and the digest match the header.
func (s *Service) PutTestSource(ctx context.Context, stream *connect.ClientStream[linkv1.PutTestSourceRequest]) (*connect.Response[linkv1.PutTestSourceResponse], error) {
	machineID, state, err := s.linkCaller(ctx, stream.RequestHeader().Values(linkTokenHeader))
	if err != nil {
		return nil, err
	}
	sources := state.testSources()
	if sources == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, errNoTestSources)
	}
	if !stream.Receive() {
		return nil, connect.NewError(connect.CodeInvalidArgument, ErrInvalidMessage)
	}
	header := stream.Msg().GetHeader()
	if !ValidTestSourceHeader(header) {
		return nil, connect.NewError(connect.CodeInvalidArgument, ErrInvalidMessage)
	}
	next := func() ([]byte, bool, error) {
		if !stream.Receive() {
			if err := stream.Err(); err != nil {
				return nil, false, err
			}
			return nil, false, nil
		}
		data := stream.Msg().GetData()
		if len(data) == 0 || len(data) > TestSourceChunkLimit {
			return nil, false, connect.NewError(connect.CodeInvalidArgument, ErrInvalidMessage)
		}
		return data, true, nil
	}
	stored, err := sources.StoreTestSource(ctx, machineID, header, next)
	if err != nil {
		return nil, linkCallError(err)
	}
	return connect.NewResponse(&linkv1.PutTestSourceResponse{Stored: stored}), nil
}

// GetTestSource sends the packed source of a job, header first, to the runner that holds the job.
func (s *Service) GetTestSource(ctx context.Context, req *connect.Request[linkv1.GetTestSourceRequest], stream *connect.ServerStream[linkv1.GetTestSourceResponse]) error {
	machineID, state, err := s.linkCaller(ctx, req.Header().Values(linkTokenHeader))
	if err != nil {
		return err
	}
	msg := req.Msg
	if !runUUID.MatchString(msg.GetJobId()) || !TestTreeID.MatchString(msg.GetTreeId()) {
		return connect.NewError(connect.CodeInvalidArgument, ErrInvalidMessage)
	}
	sources := state.testSources()
	if sources == nil {
		return connect.NewError(connect.CodeUnimplemented, errNoTestSources)
	}
	return linkCallError(sources.SendTestSource(ctx, machineID, msg.GetJobId(), msg.GetTreeId(), stream.Send))
}

// linkCaller authenticates a call beside the stream that is not unary: its token names the current
// connection of an approved machine.
func (s *Service) linkCaller(ctx context.Context, tokens []string) (string, *State, error) {
	if s.streaming == nil || len(tokens) != 1 || len(tokens[0]) != base64.RawURLEncoding.EncodedLen(sha256.Size) {
		return "", nil, connect.NewError(connect.CodeUnauthenticated, errUnauthenticatedLink)
	}
	hub, state := s.streaming.hub, s.streaming.state
	hash := sha256.Sum256([]byte(tokens[0]))
	handle := hub.connectionForToken(hash)
	if handle == nil {
		return "", nil, connect.NewError(connect.CodeUnauthenticated, errUnauthenticatedLink)
	}
	err := s.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		machine, err := state.registry.Get(ctx, tx, handle.machineID)
		if errors.Is(err, machines.ErrNoMachine) {
			return errUnauthenticatedLink
		}
		if err != nil {
			return err
		}
		var current bool
		if err := tx.QueryRow(ctx, `
SELECT EXISTS (SELECT FROM link_machines m JOIN link_connections c USING (machine_id)
               WHERE m.machine_id = $1 AND c.stream_id = $2)`, handle.machineID, handle.streamID).Scan(&current); err != nil {
			return err
		}
		if !current || machine.Approval != machines.ApprovalApproved || hub.connectionForToken(hash) != handle {
			return errUnauthenticatedLink
		}
		return nil
	})
	switch {
	case err == nil:
		return handle.machineID, state, nil
	case errors.Is(err, errUnauthenticatedLink):
		return "", nil, connect.NewError(connect.CodeUnauthenticated, errUnauthenticatedLink)
	default:
		return "", nil, linkCallError(err)
	}
}

// linkCallError keeps a part's explicit refusal and answers every other failure with a fixed code.
func linkCallError(err error) error {
	var refusal *connect.Error
	switch {
	case err == nil:
		return nil
	case errors.As(err, &refusal):
		return refusal
	case errors.Is(err, context.Canceled):
		return connect.NewError(connect.CodeCanceled, context.Canceled)
	case errors.Is(err, context.DeadlineExceeded):
		return connect.NewError(connect.CodeDeadlineExceeded, context.DeadlineExceeded)
	default:
		return connect.NewError(connect.CodeUnavailable, errDatabaseUnavailable)
	}
}

// ValidTestSourceHeader checks the bounds of a source's header: an owner, a tree, 1 byte to 256 MiB,
// and a digest of 32 bytes.
func ValidTestSourceHeader(header *linkv1.TestSourceHeader) bool {
	if header == nil || !TestTreeID.MatchString(header.GetTreeId()) || header.GetSizeBytes() == 0 ||
		header.GetSizeBytes() > TestSourceLimit || len(header.GetSha256()) != sha256.Size {
		return false
	}
	switch owner := header.GetOwner().(type) {
	case *linkv1.TestSourceHeader_Agent:
		return owner.Agent != nil && validAgentTarget(owner.Agent.GetAgentId(), owner.Agent.GetStartId())
	case *linkv1.TestSourceHeader_RunId:
		return runUUID.MatchString(owner.RunId)
	}
	return false
}

// ValidTestSource checks a source that the client added to run_tests.
func ValidTestSource(source *linkv1.TestSource) bool {
	if source == nil || !TestTreeID.MatchString(source.GetTreeId()) ||
		(source.Commit != nil && !testCommit.MatchString(source.GetCommit())) ||
		(source.Definition != nil && !validReportText(source.GetDefinition(), TestDefinitionLimit)) ||
		len(source.GetChangedPaths()) > testChangedPathLimit || len(source.GetMarkers()) > 32 {
		return false
	}
	total := 0
	for _, changed := range source.GetChangedPaths() {
		total += len(changed)
		if changed == "" || !validReportText(changed, 4096) || total > testChangedPathBytes {
			return false
		}
	}
	for _, marker := range source.GetMarkers() {
		if !TestToolName.MatchString(marker) && !validMarker(marker) {
			return false
		}
	}
	return true
}

// validMarker accepts a marker word of the root of a source, such as go.mod or package.json.
func validMarker(marker string) bool {
	if marker == "" || len(marker) > 64 {
		return false
	}
	for _, r := range marker {
		if !(r >= 'a' && r <= 'z') && !(r >= '0' && r <= '9') && !strings.ContainsRune(".-_", r) {
			return false
		}
	}
	return true
}

// validTestOS accepts the two operating systems of a leg.
func validTestOS(os string) bool { return os == "linux" || os == "macos" }

// ValidTestItem accepts the name of an item: valid text without a zero byte or a line break, 1 byte
// to 1 KiB.
func ValidTestItem(item string) bool {
	return item != "" && validReportText(item, TestItemLimit) && !strings.ContainsAny(item, "\r\n")
}

// validTestItems checks a page of items against the page limit.
func validTestItems(items []string) bool {
	total := 0
	for _, item := range items {
		total += len(item)
		if !ValidTestItem(item) || total > TestPageLimit {
			return false
		}
	}
	return true
}

// testCommandAction rebuilds a command of test runs from its declared fields. It reports false for
// every other command.
func testCommandAction(command *linkv1.Command) (string, *linkv1.Command, bool) {
	switch action := command.GetAction().(type) {
	case *linkv1.Command_ListTests:
		list := action.ListTests
		if list == nil || !runUUID.MatchString(list.GetRunId()) || !runUUID.MatchString(list.GetJobId()) ||
			!TestSuiteKey.MatchString(list.GetSuiteKey()) || !validTestOS(list.GetOs()) ||
			!TestTreeID.MatchString(list.GetTreeId()) || list.GetSourceBytes() == 0 ||
			list.GetSourceBytes() > TestSourceLimit || len(list.GetSourceSha256()) != sha256.Size ||
			!validRequiredReportText(list.GetDefinition(), TestDefinitionLimit) ||
			len(list.GetChangedPaths()) > testChangedPathLimit {
			return "", nil, false
		}
		return string(CommandListTests), &linkv1.Command{Action: &linkv1.Command_ListTests{ListTests: &linkv1.ListTests{
			RunId: list.RunId, JobId: list.JobId, SuiteKey: list.SuiteKey, Os: list.Os, TreeId: list.TreeId,
			SourceBytes: list.SourceBytes, SourceSha256: bytes.Clone(list.SourceSha256), Definition: list.Definition,
			Scope: list.Scope, ChangedPathsKnown: list.ChangedPathsKnown,
			ChangedPaths: append([]string(nil), list.ChangedPaths...),
		}}}, true
	case *linkv1.Command_RunTestPart:
		part := action.RunTestPart
		if part == nil || !runUUID.MatchString(part.GetRunId()) || !runUUID.MatchString(part.GetJobId()) ||
			(part.ListJobId != nil && !runUUID.MatchString(part.GetListJobId())) ||
			!TestSuiteKey.MatchString(part.GetSuiteKey()) || !validTestOS(part.GetOs()) ||
			!TestTreeID.MatchString(part.GetTreeId()) || part.GetSourceBytes() == 0 ||
			part.GetSourceBytes() > TestSourceLimit || len(part.GetSourceSha256()) != sha256.Size ||
			!validRequiredReportText(part.GetDefinition(), TestDefinitionLimit) ||
			part.GetPages() == 0 || part.GetPage() >= part.GetPages() || !validTestItems(part.GetItems()) ||
			len(part.GetExceptions()) > testExceptionLimit {
			return "", nil, false
		}
		exceptions := make([]*linkv1.TestBudgetException, 0, len(part.GetExceptions()))
		for _, exception := range part.GetExceptions() {
			if exception == nil || !ValidTestItem(exception.GetItem()) {
				return "", nil, false
			}
			exceptions = append(exceptions, &linkv1.TestBudgetException{Item: exception.Item, BudgetMilliseconds: exception.BudgetMilliseconds})
		}
		return string(CommandRunTestPart), &linkv1.Command{Action: &linkv1.Command_RunTestPart{RunTestPart: &linkv1.RunTestPart{
			RunId: part.RunId, JobId: part.JobId, ListJobId: copyOptionalString(part.ListJobId), SuiteKey: part.SuiteKey,
			Os: part.Os, TreeId: part.TreeId, SourceBytes: part.SourceBytes, SourceSha256: bytes.Clone(part.SourceSha256),
			Definition: part.Definition, Page: part.Page, Pages: part.Pages, Items: append([]string(nil), part.Items...),
			TestBudgetMilliseconds: part.TestBudgetMilliseconds, Exceptions: exceptions, SoloRerun: part.SoloRerun,
		}}}, true
	case *linkv1.Command_StopTestJob:
		if action.StopTestJob == nil || !runUUID.MatchString(action.StopTestJob.GetJobId()) {
			return "", nil, false
		}
		return string(CommandStopTestJob), &linkv1.Command{Action: &linkv1.Command_StopTestJob{
			StopTestJob: &linkv1.StopTestJob{JobId: action.StopTestJob.JobId},
		}}, true
	case *linkv1.Command_PackTestSource:
		pack := action.PackTestSource
		if pack == nil || !runUUID.MatchString(pack.GetRunId()) || !validResolvedPath(pack.GetResolvedPath()) ||
			!validOptionalReportText(pack.FirstCommit, 64) || !validRequiredReportText(pack.GetBranch(), 255) {
			return "", nil, false
		}
		return string(CommandPackTestSource), &linkv1.Command{Action: &linkv1.Command_PackTestSource{PackTestSource: &linkv1.PackTestSource{
			RunId: pack.RunId, ResolvedPath: pack.ResolvedPath, FirstCommit: copyOptionalString(pack.FirstCommit), Branch: pack.Branch,
			FolderTarget: foldertarget.Copy(pack.GetFolderTarget()),
		}}}, true
	}
	return "", nil, false
}

// testReportKind selects the route of a report of test runs with a valid shape, or "".
func testReportKind(event *linkv1.Event) ReportKind {
	switch report := event.GetReport().(type) {
	case *linkv1.Event_TestToolsFound:
		if report != nil && validTestToolsFound(report.TestToolsFound) {
			return ReportTestToolsFound
		}
	case *linkv1.Event_TestsListed:
		if report != nil && validTestsListed(report.TestsListed) {
			return ReportTestsListed
		}
	case *linkv1.Event_TestResults:
		if report != nil && validTestResults(report.TestResults) {
			return ReportTestResults
		}
	case *linkv1.Event_TestPartEnded:
		if report != nil && validTestPartEnded(report.TestPartEnded) {
			return ReportTestPartEnded
		}
	case *linkv1.Event_TestSourcePacked:
		if report != nil && validTestSourcePacked(report.TestSourcePacked) {
			return ReportTestSourcePacked
		}
	}
	return ""
}

func validTestToolsFound(report *linkv1.TestToolsFound) bool {
	if report == nil || len(report.GetTools()) > 32 {
		return false
	}
	for _, tool := range report.GetTools() {
		if tool == nil || !TestToolName.MatchString(tool.GetName()) || !validOptionalReportText(tool.Version, 64) {
			return false
		}
	}
	return true
}

// validTestJobFault allows the faults of the contract. The value 8 is reserved (issue 2033).
func validTestJobFault(fault linkv1.TestJobFault) bool {
	return fault >= linkv1.TestJobFault_TEST_JOB_FAULT_UNSPECIFIED && fault <= linkv1.TestJobFault_TEST_JOB_FAULT_OTHER_REPOSITORY &&
		fault != linkv1.TestJobFault(8)
}

func validTestsListed(report *linkv1.TestsListed) bool {
	return report != nil && runUUID.MatchString(report.GetJobId()) && report.GetPages() >= 1 &&
		report.GetPage() < report.GetPages() && report.GetItemCount() <= TestLegItemLimit &&
		validTestItems(report.GetItems()) && (report.Fault == nil || validTestJobFault(report.GetFault()))
}

func validTestResults(report *linkv1.TestResults) bool {
	if report == nil || !runUUID.MatchString(report.GetJobId()) || len(report.GetResults()) == 0 {
		return false
	}
	for _, result := range report.GetResults() {
		if result == nil || !ValidTestItem(result.GetItem()) ||
			result.GetOutcome() <= linkv1.TestItemOutcome_TEST_ITEM_OUTCOME_UNSPECIFIED ||
			result.GetOutcome() > linkv1.TestItemOutcome_TEST_ITEM_OUTCOME_MEMORY_CAP ||
			!validOptionalReportText(result.Output, TestOutputLimit) {
			return false
		}
	}
	return true
}

func validTestPartEnded(report *linkv1.TestPartEnded) bool {
	return report != nil && runUUID.MatchString(report.GetJobId()) && validTestJobFault(report.GetFault()) &&
		validOptionalReportText(report.Output, TestOutputLimit)
}

func validTestSourcePacked(report *linkv1.TestSourcePacked) bool {
	if report == nil || !runUUID.MatchString(report.GetRunId()) {
		return false
	}
	switch result := report.GetResult().(type) {
	case *linkv1.TestSourcePacked_Source:
		return ValidTestSource(result.Source) && report.GetSizeBytes() > 0 && report.GetSizeBytes() <= TestSourceLimit &&
			len(report.GetSha256()) == sha256.Size
	case *linkv1.TestSourcePacked_Fault:
		return validTestJobFault(result.Fault) && result.Fault != linkv1.TestJobFault_TEST_JOB_FAULT_UNSPECIFIED
	}
	return false
}
