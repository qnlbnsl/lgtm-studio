package checkouts

import (
	"context"
	"errors"
	"strings"
	"sync"
	"unicode/utf8"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/publicerr"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/settings"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// The limits of Git.
const (
	// patchLimit is the largest patch that a diff carries.
	patchLimit = 2 << 20
	// maxContext is the most lines of context that a diff may ask for.
	maxContext = 20
	// historyPage is the most commits of one page of the history.
	historyPage = 30
	// maxPaths is the most paths of a stage or a discard.
	maxPaths = 500
	// maxCommitPaths is the most paths of a commit from Files.
	maxCommitPaths = 100
	// maxMessageBytes is the longest commit message.
	maxMessageBytes = 4096
	// maxChoices is the most conflict blocks that one resolution chooses for.
	maxChoices = 10000
)

// sameShape copies a message of the link into the public message of the same field numbers, which
// the contract keeps alike. Fields that only the link has are dropped.
func sameShape(from, to proto.Message) error {
	wire, err := proto.Marshal(from)
	if err == nil {
		err = proto.UnmarshalOptions{DiscardUnknown: true}.Unmarshal(wire, to)
	}
	if err != nil {
		return wrongReply()
	}
	return nil
}

// GetGitStatus reads the branch, head, distance from the parent, changes and open merge of a
// checkout.
func (s *gitService) GetGitStatus(ctx context.Context, req *connect.Request[lgtmv1.GetGitStatusRequest]) (*connect.Response[lgtmv1.GetGitStatusResponse], error) {
	c, err := s.resolve(ctx, req.Msg.GetCheckout())
	if err != nil {
		return nil, err
	}
	reply, err := s.status(ctx, c)
	if err != nil {
		return nil, err
	}
	status := &lgtmv1.GitStatus{}
	if err := sameShape(reply, status); err != nil {
		return nil, err
	}
	if upstream := status.GetUpstream(); upstream != nil && !link.ValidGitUpstream(upstream.GetRemote(), upstream.GetRef()) {
		status.Upstream = nil
	}
	return connect.NewResponse(&lgtmv1.GetGitStatusResponse{Status: status}), nil
}

// status reads a checkout's status against its parent.
func (s *Service) status(ctx context.Context, c checkout) (*linkv1.GitStatusReply, error) {
	result, err := s.run(ctx, call{checkout: c}, func(m *linkv1.MachineCall) {
		status := &linkv1.GitStatus{}
		if c.parentRef != "" {
			status.ParentRef = &c.parentRef
		}
		m.Kind = &linkv1.MachineCall_GitStatus{GitStatus: status}
	})
	if err != nil {
		return nil, err
	}
	reply := result.Reply.GetGitStatus()
	if reply == nil {
		return nil, wrongReply()
	}
	return reply, nil
}

// GetGitDiff reads one file's patch: staged, unstaged, or of a commit against its first parent.
func (s *gitService) GetGitDiff(ctx context.Context, req *connect.Request[lgtmv1.GetGitDiffRequest]) (*connect.Response[lgtmv1.GetGitDiffResponse], error) {
	msg := req.Msg
	if !validPath(msg.GetPath(), false) {
		return nil, invalidPath()
	}
	side := msg.GetSide()
	validSide := side == lgtmv1.DiffSide_DIFF_SIDE_STAGED || side == lgtmv1.DiffSide_DIFF_SIDE_UNSTAGED ||
		side == lgtmv1.DiffSide_DIFF_SIDE_COMMIT && objectName.MatchString(msg.GetCommit())
	if !validSide || (side != lgtmv1.DiffSide_DIFF_SIDE_COMMIT && msg.Commit != nil) || msg.GetContext() > maxContext {
		return nil, refuse(connect.CodeInvalidArgument, sentenceInvalid)
	}
	c, err := s.resolve(ctx, msg.GetCheckout())
	if err != nil {
		return nil, err
	}
	result, err := s.run(ctx, call{checkout: c, download: patchLimit}, func(m *linkv1.MachineCall) {
		m.Kind = &linkv1.MachineCall_GitDiff{GitDiff: &linkv1.GitDiff{
			Path: msg.GetPath(), Side: linkv1.DiffSide(side), Commit: msg.Commit, Context: msg.GetContext()}}
	})
	if err != nil {
		return nil, err
	}
	reply := result.Reply.GetGitDiff()
	if reply == nil {
		return nil, wrongReply()
	}
	res := &lgtmv1.GetGitDiffResponse{Binary: reply.GetBinary(), Large: reply.GetLarge()}
	if !res.Binary && !res.Large {
		// A patch of a file in another encoding still reaches the page, with its bytes replaced.
		res.Patch = strings.ToValidUTF8(string(result.Data), "�")
	}
	return connect.NewResponse(res), nil
}

// ListCommits reads a page of the history of the checkout's head, newest first.
func (s *gitService) ListCommits(ctx context.Context, req *connect.Request[lgtmv1.ListCommitsRequest]) (*connect.Response[lgtmv1.ListCommitsResponse], error) {
	limit := req.Msg.GetLimit()
	if limit == 0 {
		limit = historyPage
	}
	if limit > historyPage || (req.Msg.After != nil && !objectName.MatchString(req.Msg.GetAfter())) {
		return nil, refuse(connect.CodeInvalidArgument, sentenceInvalid)
	}
	c, err := s.resolve(ctx, req.Msg.GetCheckout())
	if err != nil {
		return nil, err
	}
	result, err := s.run(ctx, call{checkout: c}, func(m *linkv1.MachineCall) {
		m.Kind = &linkv1.MachineCall_GitLog{GitLog: &linkv1.GitLog{After: req.Msg.After, Limit: limit}}
	})
	if err != nil {
		return nil, err
	}
	reply := result.Reply.GetGitLog()
	if reply == nil {
		return nil, wrongReply()
	}
	res := &lgtmv1.ListCommitsResponse{}
	if err := sameShape(reply, res); err != nil {
		return nil, err
	}
	return connect.NewResponse(res), nil
}

// GetCommit reads one commit with its message and changed files.
func (s *gitService) GetCommit(ctx context.Context, req *connect.Request[lgtmv1.GetCommitRequest]) (*connect.Response[lgtmv1.GetCommitResponse], error) {
	if !objectName.MatchString(req.Msg.GetCommit()) {
		return nil, refuse(connect.CodeInvalidArgument, sentenceInvalid)
	}
	c, err := s.resolve(ctx, req.Msg.GetCheckout())
	if err != nil {
		return nil, err
	}
	result, err := s.run(ctx, call{checkout: c}, func(m *linkv1.MachineCall) {
		m.Kind = &linkv1.MachineCall_GitShowCommit{GitShowCommit: &linkv1.GitShowCommit{Commit: req.Msg.GetCommit()}}
	})
	if err != nil {
		return nil, err
	}
	reply := result.Reply.GetGitShowCommit()
	if reply == nil {
		return nil, wrongReply()
	}
	res := &lgtmv1.GetCommitResponse{}
	if err := sameShape(reply, res); err != nil {
		return nil, err
	}
	return connect.NewResponse(res), nil
}

// validPaths checks the paths of a stage, a discard or a commit: either all, or 1 to limit paths.
func validPaths(paths []string, all bool, limit int) bool {
	if all {
		return len(paths) == 0
	}
	if len(paths) == 0 || len(paths) > limit {
		return false
	}
	for _, path := range paths {
		if !validPath(path, false) {
			return false
		}
	}
	return true
}

// StageFiles stages or unstages named paths or all of them.
func (s *gitService) StageFiles(ctx context.Context, req *connect.Request[lgtmv1.StageFilesRequest]) (*connect.Response[lgtmv1.StageFilesResponse], error) {
	msg := req.Msg
	if !validPaths(msg.GetPaths(), msg.GetAll(), maxPaths) {
		return nil, invalidPath()
	}
	c, err := s.resolveForChange(ctx, msg.GetCheckout())
	if err != nil {
		return nil, err
	}
	result, err := s.run(ctx, call{checkout: c, header: req.Header(), procedure: lgtmv1connect.GitServiceStageFilesProcedure, request: msg},
		func(m *linkv1.MachineCall) {
			m.Kind = &linkv1.MachineCall_GitStage{GitStage: &linkv1.GitStage{Paths: msg.GetPaths(), All: msg.GetAll(), Unstage: msg.GetUnstage()}}
		})
	if err != nil {
		return nil, err
	}
	if result.Reply.GetGitStage() == nil {
		return nil, wrongReply()
	}
	return connect.NewResponse(&lgtmv1.StageFilesResponse{}), nil
}

// DiscardChanges restores the worktree's version of named tracked paths, or of all of them, from
// the index. The machine never deletes an untracked file.
func (s *gitService) DiscardChanges(ctx context.Context, req *connect.Request[lgtmv1.DiscardChangesRequest]) (*connect.Response[lgtmv1.DiscardChangesResponse], error) {
	msg := req.Msg
	if !validPaths(msg.GetPaths(), msg.GetAll(), maxPaths) {
		return nil, invalidPath()
	}
	c, err := s.resolveForChange(ctx, msg.GetCheckout())
	if err != nil {
		return nil, err
	}
	result, err := s.run(ctx, call{checkout: c, header: req.Header(), procedure: lgtmv1connect.GitServiceDiscardChangesProcedure, request: msg},
		func(m *linkv1.MachineCall) {
			m.Kind = &linkv1.MachineCall_GitDiscard{GitDiscard: &linkv1.GitDiscard{Paths: msg.GetPaths(), All: msg.GetAll()}}
		})
	if err != nil {
		return nil, err
	}
	if result.Reply.GetGitDiscard() == nil {
		return nil, wrongReply()
	}
	return connect.NewResponse(&lgtmv1.DiscardChangesResponse{}), nil
}

// CommitChanges commits the staged changes, or only the named paths from Files, without hooks.
func (s *gitService) CommitChanges(ctx context.Context, req *connect.Request[lgtmv1.CommitChangesRequest]) (*connect.Response[lgtmv1.CommitChangesResponse], error) {
	msg := req.Msg
	if len(msg.GetMessage()) < 1 || len(msg.GetMessage()) > maxMessageBytes {
		return nil, refuse(connect.CodeInvalidArgument, sentenceInvalid)
	}
	if len(msg.GetOnlyPaths()) > 0 && !validPaths(msg.GetOnlyPaths(), false, maxCommitPaths) {
		return nil, invalidPath()
	}
	c, err := s.resolveForChange(ctx, msg.GetCheckout())
	if err != nil {
		return nil, err
	}
	// The owner's commit carries the account that pushes for the project. Stage 2, part 9, sprint B.
	git, err := s.gitChoice(ctx, c.projectID)
	if err != nil {
		return nil, err
	}
	result, err := s.run(ctx, call{checkout: c, header: req.Header(), procedure: lgtmv1connect.GitServiceCommitChangesProcedure, request: msg},
		func(m *linkv1.MachineCall) {
			m.Kind = &linkv1.MachineCall_GitCommit{GitCommit: &linkv1.GitCommit{Message: msg.GetMessage(), OnlyPaths: msg.GetOnlyPaths(),
				Identity: git.Identity}}
		})
	if err != nil {
		return nil, err
	}
	reply := result.Reply.GetGitCommit()
	if reply == nil || reply.GetCommit() == "" {
		return nil, wrongReply()
	}
	s.notify(ctx, c, "The owner made commit "+shortName(reply.GetCommit())+" in your worktree.")
	return connect.NewResponse(&lgtmv1.CommitChangesResponse{Commit: reply.GetCommit()}), nil
}

// UpdateFromBase merges the checkout's parent into it. A checkout with a change, or whose agent is
// working, is refused.
func (s *gitService) UpdateFromBase(ctx context.Context, req *connect.Request[lgtmv1.UpdateFromBaseRequest]) (*connect.Response[lgtmv1.UpdateFromBaseResponse], error) {
	c, err := s.resolveForChange(ctx, req.Msg.GetCheckout())
	if err != nil {
		return nil, err
	}
	if c.agentState == "working" {
		return nil, refuse(connect.CodeFailedPrecondition, sentenceAgentWorking)
	}
	if c.parentRef == "" {
		return nil, refuse(connect.CodeFailedPrecondition, sentenceNoParent)
	}
	result, err := s.merge(ctx, c, call{checkout: c, header: req.Header(), procedure: lgtmv1connect.GitServiceUpdateFromBaseProcedure, request: req.Msg},
		&linkv1.GitMergeRef{Ref: c.parentRef, Message: mergeMessage(c.parentRef)})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&lgtmv1.UpdateFromBaseResponse{Result: result}), nil
}

// merge runs a merge of a ref into a checkout, and tells the checkout's agent of a merge or a
// conflict. A checkout with a change is refused.
func (s *Service) merge(ctx context.Context, c checkout, base call, merge *linkv1.GitMergeRef) (*lgtmv1.GitMergeResult, error) {
	base.own = overrides{linkv1.CallErrorKind_CALL_ERROR_KIND_DIRTY: sentenceDirty}
	// An update and an integration carry the account that pushes for the project, and leave out
	// the credits of agents from their message when the project or the service says so. Stage 2,
	// part 9, sprint B.
	git, err := s.gitChoice(ctx, c.projectID)
	if err != nil {
		return nil, err
	}
	merge.Identity, merge.RemoveCredits = git.Identity, git.RemoveCredits
	reply, err := s.run(ctx, base, func(m *linkv1.MachineCall) {
		m.Kind = &linkv1.MachineCall_GitMergeRef{GitMergeRef: merge}
	})
	if err != nil {
		return nil, err
	}
	outcome := reply.Reply.GetGitMergeRef()
	if outcome == nil {
		return nil, wrongReply()
	}
	result := &lgtmv1.GitMergeResult{}
	if err := sameShape(outcome, result); err != nil {
		return nil, err
	}
	switch outcome.GetOutcome() {
	case linkv1.GitMergeOutcome_GIT_MERGE_OUTCOME_MERGED:
		s.notify(ctx, c, "The owner merged "+merge.GetRef()+" into your branch.")
	case linkv1.GitMergeOutcome_GIT_MERGE_OUTCOME_CONFLICTS:
		s.notify(ctx, c, "The owner began a merge of "+merge.GetRef()+" into your branch, and it has conflicts.")
	}
	return result, nil
}

// mergeMessage is Git's own message of a merge of a branch.
func mergeMessage(ref string) string {
	return "Merge branch '" + ref + "'"
}

// GetConflict reads a conflicted file in parts: lines both sides agree on, and blocks of the
// owner's lines, the base lines and the other lines.
func (s *gitService) GetConflict(ctx context.Context, req *connect.Request[lgtmv1.GetConflictRequest]) (*connect.Response[lgtmv1.GetConflictResponse], error) {
	if !validPath(req.Msg.GetPath(), false) {
		return nil, invalidPath()
	}
	c, err := s.resolve(ctx, req.Msg.GetCheckout())
	if err != nil {
		return nil, err
	}
	result, err := s.run(ctx, call{checkout: c}, func(m *linkv1.MachineCall) {
		m.Kind = &linkv1.MachineCall_GitConflict{GitConflict: &linkv1.GitConflict{Path: req.Msg.GetPath()}}
	})
	if err != nil {
		return nil, err
	}
	reply := result.Reply.GetGitConflict()
	if reply == nil {
		return nil, wrongReply()
	}
	res := &lgtmv1.GetConflictResponse{}
	if err := sameShape(reply, res); err != nil {
		return nil, err
	}
	return connect.NewResponse(res), nil
}

// ResolveConflict writes the chosen side of each block and stages the file, or stages the file as
// it is. A choice on another fingerprint gets "The conflict changed."
func (s *gitService) ResolveConflict(ctx context.Context, req *connect.Request[lgtmv1.ResolveConflictRequest]) (*connect.Response[lgtmv1.ResolveConflictResponse], error) {
	msg := req.Msg
	if !validPath(msg.GetPath(), false) {
		return nil, invalidPath()
	}
	valid := len(msg.GetFingerprint()) == 32 && len(msg.GetChoices()) <= maxChoices &&
		(msg.GetMarkOnly() == (len(msg.GetChoices()) == 0))
	choices := make([]linkv1.ConflictChoice, 0, len(msg.GetChoices()))
	for _, choice := range msg.GetChoices() {
		if choice < lgtmv1.ConflictChoice_CONFLICT_CHOICE_OURS || choice > lgtmv1.ConflictChoice_CONFLICT_CHOICE_BOTH {
			valid = false
		}
		choices = append(choices, linkv1.ConflictChoice(choice))
	}
	if !valid {
		return nil, refuse(connect.CodeInvalidArgument, sentenceInvalid)
	}
	c, err := s.resolveForChange(ctx, msg.GetCheckout())
	if err != nil {
		return nil, err
	}
	result, err := s.run(ctx, call{checkout: c, header: req.Header(), procedure: lgtmv1connect.GitServiceResolveConflictProcedure, request: msg,
		own: overrides{linkv1.CallErrorKind_CALL_ERROR_KIND_CHANGED: sentenceConflict}},
		func(m *linkv1.MachineCall) {
			m.Kind = &linkv1.MachineCall_GitResolve{GitResolve: &linkv1.GitResolve{
				Path: msg.GetPath(), Fingerprint: msg.GetFingerprint(), Choices: choices, MarkOnly: msg.GetMarkOnly()}}
		})
	if err != nil {
		return nil, err
	}
	if result.Reply.GetGitResolve() == nil {
		return nil, wrongReply()
	}
	return connect.NewResponse(&lgtmv1.ResolveConflictResponse{}), nil
}

// FinishMerge commits a merge without conflicts left, with Git's message, or aborts it.
func (s *gitService) FinishMerge(ctx context.Context, req *connect.Request[lgtmv1.FinishMergeRequest]) (*connect.Response[lgtmv1.FinishMergeResponse], error) {
	c, err := s.resolveForChange(ctx, req.Msg.GetCheckout())
	if err != nil {
		return nil, err
	}
	result, err := s.run(ctx, call{checkout: c, header: req.Header(), procedure: lgtmv1connect.GitServiceFinishMergeProcedure, request: req.Msg},
		func(m *linkv1.MachineCall) {
			m.Kind = &linkv1.MachineCall_GitFinishMerge{GitFinishMerge: &linkv1.GitFinishMerge{Abort: req.Msg.GetAbort()}}
		})
	if err != nil {
		return nil, err
	}
	reply := result.Reply.GetGitFinishMerge()
	if reply == nil {
		return nil, wrongReply()
	}
	res := &lgtmv1.FinishMergeResponse{}
	if commit := reply.GetCommit(); commit != "" && !req.Msg.GetAbort() {
		res.Commit = &commit
		s.notify(ctx, c, "The owner finished the merge in your worktree with commit "+shortName(commit)+".")
	}
	return connect.NewResponse(res), nil
}

// shortName is the first 12 characters of an object name.
func shortName(commit string) string {
	if len(commit) > 12 {
		return commit[:12]
	}
	return commit
}

// The settings of sprint B that Git reads: the account that pushes, the removal of credits, and
// the model for Git messages. The Service type belongs to the part's shared file, so its readers
// are kept beside it. Stage 2, part 9, sprint B.
var (
	gitChoices     sync.Map
	gitMessageRead sync.Map
)

// GitMessagesReader reads the model for Git messages, or nil when none is chosen.
type GitMessagesReader func(ctx context.Context, q settings.Querier) (*lgtmv1.GitMessagesModel, error)

// SetGitSettings installs the readers of the account that pushes with the removal of credits, and
// of the model for Git messages. Call it once, before the server serves. Without the first, the
// owner's commits, updates and integrations keep the checkout's own Git identity and the credits;
// without the second, GenerateCommitMessage has no model.
func (s *Service) SetGitSettings(choice settings.GitReader, messages GitMessagesReader) {
	gitChoices.Store(s, choice)
	gitMessageRead.Store(s, messages)
}

// gitChoice reads the account and the removal of credits for a project.
func (s *Service) gitChoice(ctx context.Context, projectID string) (settings.GitChoice, error) {
	read, ok := gitChoices.Load(s)
	if !ok || read.(settings.GitReader) == nil {
		return settings.GitChoice{}, nil
	}
	var choice settings.GitChoice
	err := s.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		var err error
		choice, err = read.(settings.GitReader)(ctx, tx, projectID)
		return err
	})
	if err != nil {
		return settings.GitChoice{}, publicerr.OrUnreachable(err)
	}
	return choice, nil
}

// The limits and sentences of a generated commit message.
const (
	// stagedPatchLimit is the most bytes of the staged patch that the model reads.
	stagedPatchLimit = 48 << 10
	// maxGeneratedBytes is the longest generated message, cut at a whole character.
	maxGeneratedBytes = 100

	sentenceModelUnavailable = "The model for Git messages is not available on this machine."
	sentenceNoModel          = "No model for Git messages is chosen."
	sentenceNothingStaged    = "Nothing is staged."
	sentenceNoMessage        = "The model wrote no message."

	// generateInstruction is the fixed instruction before the staged patch.
	generateInstruction = "Write the commit message for the staged changes below. " +
		"Answer with one line of at most 72 characters in the imperative mood, without a full stop, and nothing else.\n\n"
)

// GenerateCommitMessage writes a one-line commit message from the checkout's staged changes with
// the model for Git messages, on the checkout's machine. It takes no request key.
func (s *gitService) GenerateCommitMessage(ctx context.Context, req *connect.Request[lgtmv1.GenerateCommitMessageRequest]) (*connect.Response[lgtmv1.GenerateCommitMessageResponse], error) {
	c, err := s.resolve(ctx, req.Msg.GetCheckout())
	if err != nil {
		return nil, err
	}
	if s.modelPolicy != nil {
		return s.governedCommitMessage(ctx, c)
	}
	model, err := s.messageModel(ctx, c.machineID)
	if err != nil {
		return nil, err
	}
	patch, err := s.stagedPatch(ctx, c)
	if err != nil {
		return nil, err
	}
	result, err := s.run(ctx, call{checkout: c}, func(m *linkv1.MachineCall) {
		m.Kind = &linkv1.MachineCall_GenerateText{GenerateText: &linkv1.GenerateText{
			Harness: model.GetHarness(), ModelId: model.GetModelId(), EffortId: model.EffortId,
			Prompt: generateInstruction + patch,
		}}
	})
	if err != nil {
		return nil, err
	}
	reply := result.Reply.GetGenerateText()
	if reply == nil {
		return nil, wrongReply()
	}
	message := oneLine(reply.GetText())
	if message == "" {
		return nil, refuse(connect.CodeInternal, sentenceNoMessage)
	}
	return connect.NewResponse(&lgtmv1.GenerateCommitMessageResponse{Message: message}), nil
}

// messageModel returns the model for Git messages when the machine's latest description of its
// harness offers it.
func (s *Service) messageModel(ctx context.Context, machineID string) (*lgtmv1.GitMessagesModel, error) {
	read, ok := gitMessageRead.Load(s)
	if !ok || read.(GitMessagesReader) == nil {
		return nil, refuse(connect.CodeFailedPrecondition, sentenceNoModel)
	}
	var model *lgtmv1.GitMessagesModel
	offered := false
	err := s.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		var err error
		if model, err = read.(GitMessagesReader)(ctx, tx); err != nil || model == nil {
			return err
		}
		var data []byte
		err = tx.QueryRow(ctx, `
SELECT result FROM harness_choices WHERE machine_id = $1 AND harness = $2 AND present`,
			machineID, model.GetHarness()).Scan(&data)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		var choice lgtmv1.HarnessChoice
		if proto.Unmarshal(data, &choice) != nil {
			return nil
		}
		offered = offersModel(choice.GetDescription(), model)
		return nil
	})
	if err != nil {
		return nil, publicerr.OrUnreachable(err)
	}
	if model == nil {
		return nil, refuse(connect.CodeFailedPrecondition, sentenceNoModel)
	}
	if !offered {
		return nil, refuse(connect.CodeFailedPrecondition, sentenceModelUnavailable)
	}
	return model, nil
}

// offersModel reports whether a description lists the model, and the effort when one is chosen.
func offersModel(description *lgtmv1.HarnessDescription, model *lgtmv1.GitMessagesModel) bool {
	for _, offered := range description.GetModels() {
		if offered.GetId() != model.GetModelId() {
			continue
		}
		if model.EffortId == nil {
			return true
		}
		for _, effort := range offered.GetEfforts() {
			if effort.GetId() == model.GetEffortId() {
				return true
			}
		}
		return false
	}
	return false
}

// stagedPatch reads the patch of each staged change, cut to 48 KiB. A binary or a large change
// is named by one line.
func (s *Service) stagedPatch(ctx context.Context, c checkout) (string, error) {
	status, err := s.status(ctx, c)
	if err != nil {
		return "", err
	}
	var patch strings.Builder
	staged := 0
	for _, change := range status.GetChanges() {
		if index := change.GetIndex(); index == "" || index == " " || index == "?" || index == "!" {
			continue
		}
		staged++
		if patch.Len() >= stagedPatchLimit {
			break
		}
		result, err := s.run(ctx, call{checkout: c, download: patchLimit}, func(m *linkv1.MachineCall) {
			m.Kind = &linkv1.MachineCall_GitDiff{GitDiff: &linkv1.GitDiff{
				Path: change.GetPath(), Side: linkv1.DiffSide_DIFF_SIDE_STAGED, Context: 3}}
		})
		if err != nil {
			return "", err
		}
		reply := result.Reply.GetGitDiff()
		switch {
		case reply == nil:
			return "", wrongReply()
		case reply.GetBinary():
			patch.WriteString("Binary file changed: " + change.GetPath() + "\n")
		case reply.GetLarge():
			patch.WriteString("Large change of " + change.GetPath() + "\n")
		default:
			patch.WriteString(strings.ToValidUTF8(string(result.Data), "\uFFFD"))
		}
	}
	if staged == 0 {
		return "", refuse(connect.CodeFailedPrecondition, sentenceNothingStaged)
	}
	return cutText(patch.String(), stagedPatchLimit), nil
}

// oneLine keeps the first nonblank line of a text, without a trailing full stop, cut to 100 bytes
// at a whole character.
func oneLine(text string) string {
	for line := range strings.SplitSeq(text, "\n") {
		line = strings.TrimSpace(strings.ToValidUTF8(line, ""))
		if line == "" {
			continue
		}
		line = strings.TrimSpace(strings.TrimSuffix(cutText(line, maxGeneratedBytes), "."))
		return line
	}
	return ""
}

// cutText cuts a text to at most limit bytes at a whole character.
func cutText(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	end := limit
	for end > 0 && !utf8.RuneStart(text[end]) {
		end--
	}
	return text[:end]
}
