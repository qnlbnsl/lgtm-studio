package link

import (
	"crypto/sha256"
	"maps"
	"math"
	"net/url"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"unicode"
	"unicode/utf8"

	"github.com/qnlbnsl/lgtm-studio/src/contracts/registryhome"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/screen"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/known/structpb"
)

const redactedText = "[redacted]"

// ErrCredentialScreening holds affected output until the source can be read. It is the runner's
// error, so that the runner holds a report instead of ending its agent (issue 1745).
var ErrCredentialScreening = agents.ErrScreeningUnavailable

var errStaleOutputFilter = agents.ErrStaleOutputScreening

// OutgoingFilter retains known secret spellings for the life of the process.
type OutgoingFilter struct {
	mu         sync.Mutex
	secrets    map[string]struct{}
	refresh    func() ([]string, error)
	refreshErr error
	// reads counts the readings of the source that began, and lastRead is the newest one that ended.
	reads    atomic.Uint64
	lastRead uint64
	// joinable holds the secrets that a mask's marker can complete with the text around it, and
	// joinWindow the most bytes that one of their spellings takes (issue 1697).
	joinable   map[string]struct{}
	joinWindow int
	// changed receives a value when the filter learns a spelling.
	changed chan struct{}
}

// NewOutgoingFilter starts with no known secrets.
func NewOutgoingFilter() *OutgoingFilter { return NewCheckedOutgoingFilter(nil) }

// NewRefreshingOutgoingFilter reads more secret spellings at each output gate.
// The reader must return the spellings without calling back into the filter.
func NewRefreshingOutgoingFilter(read func() []string) *OutgoingFilter {
	if read == nil {
		return NewOutgoingFilter()
	}
	return NewCheckedOutgoingFilter(func() ([]string, error) { return read(), nil })
}

// NewCheckedOutgoingFilter uses a source that distinguishes absence from failure.
func NewCheckedOutgoingFilter(read func() ([]string, error)) *OutgoingFilter {
	return &OutgoingFilter{refresh: read, changed: make(chan struct{}, 1)}
}

// Changed receives a value after the filter learned a spelling. One value can stand for several.
func (f *OutgoingFilter) Changed() <-chan struct{} { return f.changed }

// Refresh registers every readable spelling and reports whether screening is available.
func (f *OutgoingFilter) Refresh() error {
	unlock := f.lockSecrets()
	defer unlock()
	return f.screeningError()
}

func (f *OutgoingFilter) screeningError() error {
	if f == nil {
		return nil
	}
	return f.refreshErr
}

// AddSecrets registers additional spellings without forgetting earlier values.
func (f *OutgoingFilter) AddSecrets(values ...string) {
	if f == nil {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.addSecrets(values)
}

func (f *OutgoingFilter) addSecrets(values []string) {
	for _, value := range values {
		if value == "" {
			continue
		}
		if f.secrets == nil {
			f.secrets = make(map[string]struct{})
		}
		for _, form := range []string{value, strings.Map(displayCharacter, value)} {
			if _, known := f.secrets[form]; !known {
				f.secrets[form] = struct{}{}
				select {
				case f.changed <- struct{}{}:
				default:
				}
			}
			if markerJoins(form) {
				if f.joinable == nil {
					f.joinable = make(map[string]struct{})
				}
				f.joinable[form] = struct{}{}
				// An escape spells one byte of a secret in at most three.
				f.joinWindow = max(f.joinWindow, 3*len(form))
			}
		}
	}
}

// markerJoins reports whether a secret can appear in masked text although the input did not hold
// it: it overlaps the marker only with a bracket, or it lies inside the marker. The replacement
// character stands for an unreadable byte, so a secret that holds it can join that too.
func markerJoins(secret string) bool {
	return strings.ContainsAny(secret, "[]\uFFFD") || strings.Contains(redactedText, secret)
}

// MaskText replaces known secrets in a complete display string.
func (f *OutgoingFilter) MaskText(text string) string {
	unlock := f.lockSecrets()
	defer unlock()
	if f.screeningError() != nil {
		return ""
	}
	masked, _ := f.maskPrefix(text, true)
	return f.safeDisplay(masked)
}

// ContainsSecret reports whether an exact value contains any known spellings.
func (f *OutgoingFilter) ContainsSecret(text string) bool {
	unlock := f.lockSecrets()
	defer unlock()
	return text != "" && (f.screeningError() != nil || f.containsSecret(text))
}

// Secrets lists every spelling that the filter masks, after a read of its source. The list holds
// the values that the filter learned earlier too, such as a connection token that rotated. The
// keeper of an agent masks the same list, because an agent's output is filtered inside its keeper.
func (f *OutgoingFilter) Secrets() []string {
	unlock := f.lockSecrets()
	defer unlock()
	if f == nil {
		return nil
	}
	values := make([]string, 0, len(f.secrets))
	for secret := range f.secrets {
		values = append(values, secret)
	}
	return values
}

// WithTextMask refreshes and classifies all strings in one record together.
// The callback emits under the registration lock after a successful refresh.
func (f *OutgoingFilter) WithTextMask(screen func(mask func(string) string)) {
	unlock := f.lockSecrets()
	defer unlock()
	if f.screeningError() != nil {
		return
	}
	screen(func(text string) string {
		masked, _ := f.maskPrefix(text, true)
		return f.safeDisplay(masked)
	})
}

// lockSecrets keeps the read, registration and classification in one critical section.
func (f *OutgoingFilter) lockSecrets() func() {
	if f == nil {
		return func() {}
	}
	// Callers that wait together share one reading, as long as it began after each of them asked.
	asked := f.reads.Load()
	f.mu.Lock()
	if f.refresh != nil && f.lastRead <= asked {
		f.lastRead = f.reads.Add(1)
		values, err := f.refresh()
		f.addSecrets(values)
		f.refreshErr = nil
		if err != nil {
			f.refreshErr = ErrCredentialScreening
		}
	}
	return f.mu.Unlock
}

func (f *OutgoingFilter) containsSecret(text string) bool {
	return f != nil && agents.ContainsSpelling(text, maps.Keys(f.secrets))
}

// TextStream masks pieces of one text in order. The caller owns the stream.
type TextStream struct {
	filter  *OutgoingFilter
	pending string
	// context is the end of the text that the stream returned, so that a marker that joins the
	// text of an earlier piece into a registered value is found (issue 1697).
	context string
}

// NewTextStream starts a text stream with access to current and future registrations.
func (f *OutgoingFilter) NewTextStream() *TextStream { return &TextStream{filter: f} }

// Push returns the safe prefix and keeps any incomplete character or possible match.
func (s *TextStream) Push(piece []byte) string {
	unlock := s.filter.lockSecrets()
	defer unlock()
	if s.filter.screeningError() != nil {
		s.pending += string(piece)
		return ""
	}
	input := s.pending + string(piece)
	text, consumed, _ := s.filter.screenAfter(s.context, []byte(input), false, "", len(input)*len(redactedText))
	s.pending = strings.Clone(input[consumed:])
	return s.returned(s.filter.safeDisplay(text))
}

// returned keeps the end of text that the stream gives out as the context of its next piece.
func (s *TextStream) returned(text string) string {
	if window := s.filter.joinWindow; window > 0 {
		s.context += text
		s.context = strings.Clone(s.context[max(0, len(s.context)-window):])
	}
	return text
}

// Flush returns the remainder of the text and clears the pending suffix.
func (s *TextStream) Flush() string {
	unlock := s.filter.lockSecrets()
	defer unlock()
	if s.filter.screeningError() != nil {
		return ""
	}
	text, _, _ := s.filter.screenAfter(s.context, []byte(s.pending), true, "", len(s.pending)*len(redactedText))
	s.pending = ""
	return s.returned(s.filter.safeDisplay(text))
}

// ScreenOutput derives one pending piece and its raw consumption under the current
// registration. A replacement marker can continue in the next piece.
func (s *TextStream) ScreenOutput(raw []byte, final bool, prefix string, limit int) (string, int, string, error) {
	unlock := s.filter.lockSecrets()
	defer unlock()
	if err := s.filter.screeningError(); err != nil {
		return "", 0, "", err
	}
	text, consumed, rest := s.filter.screenAfter(s.context, raw, final, prefix, limit)
	if s.filter.containsSecret(text) || rest != "" && s.filter.containsSecret(redactedText) {
		return "", 0, "", errInvalidReport
	}
	// The sender may derive the piece again after a stale screening. The context then holds the
	// piece twice, which can only withhold more text.
	s.returned(text)
	return text, consumed, rest, nil
}

func (f *OutgoingFilter) maskPrefix(text string, final bool) (string, string) {
	masked, consumed, _ := f.screenPrefix([]byte(text), final, "", len(text)*len(redactedText))
	return masked, text[consumed:]
}

// screenPrefix holds a possible longer match and incomplete characters. It
// stops at the first character that does not fit, leaving its input untouched.
func (f *OutgoingFilter) screenPrefix(text []byte, final bool, prefix string, limit int) (string, int, string) {
	return f.screenAfter("", text, final, prefix, limit)
}

// screenAfter screens text that follows the context, which is the end of text given out before. A
// marker or character that would complete a registered value with the text before it becomes a
// replacement character (issue 1697).
func (f *OutgoingFilter) screenAfter(context string, text []byte, final bool, prefix string, limit int) (string, int, string) {
	input := string(text)
	var out strings.Builder
	if limit <= 16384 {
		out.Grow(limit)
	}
	if len(prefix) > limit {
		return prefix[:limit], 0, prefix[limit:]
	}
	out.WriteString(prefix)
	pos := 0
	for pos < len(text) && out.Len() < limit {
		tail := text[pos:]
		if !final && !utf8.FullRune(tail) {
			break
		}
		size, hold := f.span(input[pos:], final)
		if hold {
			break
		}
		room := limit - out.Len()
		if size > 0 && !f.joins(context, out.String(), redactedText) {
			if room < len(redactedText) {
				out.WriteString(redactedText[:room])
				return out.String(), pos + size, redactedText[room:]
			}
			out.WriteString(redactedText)
			pos += size
			continue
		}
		width := size
		if size == 0 {
			character, n := utf8.DecodeRune(tail)
			width = n
			unit := input[pos : pos+width]
			if character == 0 || character == utf8.RuneError && width == 1 {
				unit = "\uFFFD"
			}
			if !f.joins(context, out.String(), unit) {
				if len(unit) > room {
					break
				}
				out.WriteString(unit)
				pos += width
				continue
			}
		}
		// The marker or the character would complete a registered value with the text before it. A
		// replacement character stands in its place, so that the piece is not left empty, unless it
		// joins a value too.
		if !f.joins(context, out.String(), "\uFFFD") {
			if len("\uFFFD") > room {
				break
			}
			out.WriteRune(utf8.RuneError)
		}
		pos += width
	}
	return out.String(), pos, ""
}

// span reports how many bytes at the front of text one mask covers, or holds a text that more input
// can still turn into a match.
func (f *OutgoingFilter) span(text string, final bool) (size int, hold bool) {
	if f == nil {
		return 0, false
	}
	return agents.SecretSpan(text, maps.Keys(f.secrets), final)
}

// joins reports whether writing unit after the context and the text rendered so far completes a
// secret that can join a marker. Only such a secret is looked for, so that the check costs nothing
// while none is registered.
func (f *OutgoingFilter) joins(context, rendered, unit string) bool {
	if f == nil || len(f.joinable) == 0 {
		return false
	}
	before := context + rendered
	before = before[max(0, len(before)-f.joinWindow):]
	secrets := maps.Keys(f.joinable)
	// A unit that holds a value by itself joins nothing: the final check refuses it.
	return agents.ContainsSpelling(before+unit, secrets) && !agents.ContainsSpelling(before, secrets) &&
		!agents.ContainsSpelling(unit, secrets)
}

func (f *OutgoingFilter) folderPathUnsafe(path, home string) bool {
	unlock := f.lockSecrets()
	defer unlock()
	if f.screeningError() != nil || f.containsSecret(path) {
		return true
	}
	// Use the same expansion as folder discovery and keep parent components intact.
	return (path == "~" || strings.HasPrefix(path, "~/")) && f.containsSecret(home+path[1:])
}

const terminalDialogLimit = 2048

// encodeFilteredReport prepares a fresh candidate without changing the pending
// snapshot. The caller holds the registration lock through durable append.
func (f *OutgoingFilter) encodeFilteredReport(event *linkv1.Event) ([]byte, error) {
	screened, err := f.filterReport(event)
	if err != nil {
		return nil, err
	}
	return encodeReport(screened)
}

func (f *OutgoingFilter) screenRunnerReport(event *linkv1.Event) (*linkv1.Event, error) {
	unlock := f.lockSecrets()
	defer unlock()
	return f.filterReport(event)
}

func (f *OutgoingFilter) filterReport(event *linkv1.Event) (*linkv1.Event, error) {
	if err := f.screeningError(); err != nil {
		return nil, err
	}
	if event == nil {
		return nil, errInvalidReport
	}
	event = proto.CloneOf(event)
	switch report := event.GetReport().(type) {
	case *linkv1.Event_Facts:
		facts := report.Facts
		if facts == nil {
			return nil, errInvalidReport
		}
		facts.Os = f.displayText(normalizeReportString(facts.GetOs()), 64)
		facts.RunnerVersion = f.displayText(normalizeReportString(facts.GetRunnerVersion()), 64)
		if f.containsSecret(facts.GetWorkspace()) {
			facts.Workspace = ""
		}
		f.omitKey(&facts.RepositoryRoot, 8192)
		f.omitKey(&facts.Arch, testArchLimit)
	case *linkv1.Event_HarnessesFound:
		inventory := report.HarnessesFound
		if inventory == nil {
			return nil, errInvalidReport
		}
		inventory.Harnesses = slices.DeleteFunc(inventory.GetHarnesses(), func(row *linkv1.Harness) bool {
			return f.containsSecret(row.GetName())
		})
		for _, row := range inventory.GetHarnesses() {
			if row != nil {
				row.Version = optionalDisplay(f.displayText(normalizeReportString(row.GetVersion()), 64))
			}
		}
	case *linkv1.Event_FolderSeen:
		seen := report.FolderSeen
		if seen == nil {
			return nil, errInvalidReport
		}
		if f.containsSecret(seen.GetCommandId()) || f.containsSecret(seen.GetOperationId()) {
			return nil, ErrInvalidCommand
		}
		if !f.screenFolderFacts(seen.GetFacts()) {
			seen.Result = &linkv1.FolderSeen_Refusal{Refusal: linkv1.FolderRefusal_FOLDER_REFUSAL_PATH_NOT_USABLE}
		}
	case *linkv1.Event_RepositoryCloned, *linkv1.Event_BranchMerged, *linkv1.Event_BranchLogSeen:
		if _, err := f.screenFolderOperation(event); err != nil {
			return nil, err
		}
	case *linkv1.Event_FolderScanned, *linkv1.Event_ChildrenListed, *linkv1.Event_SigningKeyMade:
		// The reports of the guided first run, screened in onboarding_commands.go.
		if _, err := f.screenOnboardingReport(event); err != nil {
			return nil, err
		}
	case *linkv1.Event_TestToolsFound, *linkv1.Event_TestsListed, *linkv1.Event_TestResults, *linkv1.Event_TestPartEnded:
		// The reports of a test job (stage 2, part 11, rule 13).
		if !f.screenTestReport(event) {
			return nil, errInvalidReport
		}
	case *linkv1.Event_TestSourcePacked:
		// The report of PackTestSource (stage 2, part 11), screened in folder_command.go.
		if err := f.screenTestSourcePacked(report.TestSourcePacked); err != nil {
			return nil, err
		}
	case *linkv1.Event_RepositoryMade:
		made := report.RepositoryMade
		if made == nil {
			return nil, errInvalidReport
		}
		if !f.screenFolderFacts(made.GetFacts()) {
			made.Result = &linkv1.RepositoryMade_Refusal{Refusal: linkv1.RepositoryRefusal_REPOSITORY_REFUSAL_PATH_NOT_USABLE}
		}
	case *linkv1.Event_AgentStarted:
		started := report.AgentStarted
		if started == nil || !f.safeKey(started.GetSessionId(), 256) {
			return nil, errInvalidReport
		}
		f.omitKey(&started.CheckedOutBranch, 1024)
		f.omitKey(&started.ModelId, 128)
		f.omitKey(&started.EffortId, 128)
		f.omitKey(&started.ModeId, 128)
		f.omitKey(&started.WorktreePath, 8192)
		started.SkippedReadOnlyFolders = slices.DeleteFunc(started.SkippedReadOnlyFolders, func(folder string) bool {
			return f.containsSecret(folder)
		})
		if file := started.RepositoryFile; file != nil && !f.screenRepositoryFile(file) {
			return nil, errInvalidReport
		}
	case *linkv1.Event_AgentStartFailed:
		if report.AgentStartFailed == nil {
			return nil, errInvalidReport
		}
		f.omitKey(&report.AgentStartFailed.FirstCommit, 128)
		report.AgentStartFailed.ErrorMessage = f.diagnostic(report.AgentStartFailed.GetErrorMessage())
		report.AgentStartFailed.AdapterRefusal = f.diagnostic(report.AgentStartFailed.GetAdapterRefusal())
	case *linkv1.Event_AgentEnded:
		if report.AgentEnded == nil {
			return nil, errInvalidReport
		}
		f.omitKey(&report.AgentEnded.FirstCommit, 128)
	case *linkv1.Event_ThreadOutput:
		output := report.ThreadOutput
		if output == nil {
			return nil, errInvalidReport
		}
		if owner, ok := output.Part.(*linkv1.ThreadOutput_OwnerPrompt); ok && owner != nil {
			owner.OwnerPrompt = f.displayText(owner.OwnerPrompt, textItemLimit)
		}
		f.omitKey(&output.ObservedModelId, 128)
		f.omitKey(&output.ObservedEffortId, 128)
		f.omitKey(&output.ObservedModeId, 128)
		if tool := output.GetTool(); tool != nil {
			tool.Title = f.toolTitle(tool.Title)
			tool.Preview = f.displayText(tool.GetPreview(), 2048)
		}
		if note := output.GetNote(); note != nil {
			note.Subject = optionalDisplay(f.displayText(note.GetSubject(), 1024))
		}
		// The sender retries this candidate from its uncommitted input. The
		// final append must not change its byte count or its position.
		if f.containsSecret(output.GetText().GetText()) || f.containsSecret(output.GetToolOutput().GetText()) {
			return nil, errStaleOutputFilter
		}
	case *linkv1.Event_HarnessDescribed:
		if described := report.HarnessDescribed; described != nil {
			described.AdapterRefusal = f.diagnostic(described.GetAdapterRefusal())
			f.screenDescription(described)
		}
	case *linkv1.Event_RequestAsked:
		if report.RequestAsked == nil || !f.screenRequestAsked(report.RequestAsked) {
			return nil, errInvalidReport
		}
	case *linkv1.Event_TurnEnded:
		if report.TurnEnded != nil {
			ended := report.TurnEnded
			ended.ProjectChatChangedPaths = slices.DeleteFunc(ended.ProjectChatChangedPaths, func(name string) bool {
				if !f.safeKey(name, 4096) {
					ended.ProjectChatChangesIncomplete = true
					return true
				}
				return false
			})
			report.TurnEnded.Usage = f.screenTurnUsage(report.TurnEnded.Usage)
			report.TurnEnded.ErrorMessage = f.diagnostic(report.TurnEnded.GetErrorMessage())
		}
	case *linkv1.Event_AccountUsageObserved:
		if report.AccountUsageObserved == nil {
			return nil, errInvalidReport
		}
		f.screenAccountUsage(report.AccountUsageObserved)
	case *linkv1.Event_ContextObserved:
		if !validContextObserved(report.ContextObserved) {
			return nil, errInvalidReport
		}
	case *linkv1.Event_SignInOutput:
		// The runner masked the output with this filter's stream. A piece that still holds a secret
		// is screened again (stage 2, part 6, rule 74).
		if !validSignInOutput(report.SignInOutput) {
			return nil, errInvalidReport
		}
		if f.containsSecret(string(report.SignInOutput.GetData())) || f.containsSecret(report.SignInOutput.GetAuthorizationUrl()) {
			return nil, errStaleOutputFilter
		}
	case *linkv1.Event_HarnessInstallOutput:
		// The output of an installation is its recipe and its course, which the runner writes itself
		// (stage 2, part 10, rule 52). A piece that holds a secret is refused.
		output := report.HarnessInstallOutput
		if !validHarnessInstallOutput(output) || len(output.GetOutput()) > installOutputLimit {
			return nil, errInvalidReport
		}
	case *linkv1.Event_SignInFinished:
		if report.SignInFinished != nil {
			report.SignInFinished.ErrorMessage = f.diagnostic(report.SignInFinished.GetErrorMessage())
		}
		if !validSignInFinished(report.SignInFinished) {
			return nil, errInvalidReport
		}
	case *linkv1.Event_SignInCode:
		// The address and the code of a device sign-in. The final check refuses a secret in them.
		if !validSignInCode(report.SignInCode) {
			return nil, errInvalidReport
		}
	case *linkv1.Event_PreviewObserved:
		// The error of a failed preview is the end of its output, masked as an agent's output is
		// (stage 2, part 9, sprint G).
		observed := report.PreviewObserved
		if !validPreviewObserved(observed) {
			return nil, errInvalidReport
		}
		observed.Error = f.displayText(observed.GetError(), previewErrorLimit)
	case *linkv1.Event_ActionRunStarted, *linkv1.Event_ActionStepChanged, *linkv1.Event_ActionRunEnded:
		// The plan, the steps and the end of an action run (stage 2, part 9, sprint F). Names from
		// the action file and the texts of failed tests are masked as an agent's output is.
		if !f.screenActionReport(event) {
			return nil, errInvalidReport
		}
	case *linkv1.Event_AgentTerminal:
		if report.AgentTerminal == nil {
			return nil, errInvalidReport
		}
		terminal := report.AgentTerminal
		if raw := terminal.GetDialogText(); raw != "" {
			// The server's rules first, so that a formatting mark cannot hide a secret from the
			// screening and the server's normalizing cannot rebuild it (issue 1931).
			terminal.DialogText = f.displayText(screen.NormalizeDialogText(normalizeReportString(raw)), terminalDialogLimit)
			if terminal.DialogText == "" {
				terminal.DialogText = "[redacted]"
			}
		}
	case *linkv1.Event_AgentStarts, *linkv1.Event_MessageDelivered, *linkv1.Event_RequestClosed:
		// Their strings are exact correlations. The final check refuses a match.
	case *linkv1.Event_AgentStartInstalling:
		if !validAgentStartInstalling(report.AgentStartInstalling) {
			return nil, errInvalidReport
		}
	case *linkv1.Event_AgentIdleClose:
		if !validAgentIdleClose(report.AgentIdleClose) {
			return nil, errInvalidReport
		}
	default:
		return nil, errInvalidReport
	}
	if !f.reportTextSafe(event.ProtoReflect()) {
		return nil, errInvalidReport
	}
	return event, nil
}

// screenRequestAsked masks the display texts of a request within the contract's limits, and
// leaves out a key that holds a secret: the folder, the host, the tool and each path. A request
// whose required text is empty after masking is refused, and the runner then refuses the request
// itself.
func (f *OutgoingFilter) screenRequestAsked(asked *linkv1.RequestAsked) bool {
	switch body := asked.GetBody().(type) {
	case *linkv1.RequestAsked_Permission:
		return body.Permission != nil && f.screenPermissionAsked(body.Permission)
	case *linkv1.RequestAsked_Question:
		return body.Question != nil && f.screenQuestionAsked(body.Question)
	}
	return false
}

func (f *OutgoingFilter) screenPermissionAsked(asked *linkv1.PermissionAsked) bool {
	var cut bool
	asked.Title, cut = f.requestDisplay(asked.GetTitle(), requestTitleLimit)
	asked.Cut = asked.Cut || cut
	asked.Preview, cut = f.requestDisplay(asked.GetPreview(), requestPreviewLimit)
	asked.Cut = asked.Cut || cut
	switch subject := asked.GetSubject().(type) {
	case nil:
	case *linkv1.PermissionAsked_Command:
		command := subject.Command
		subject.Command, cut = f.requestDisplay(command, requestCommandLimit)
		asked.Cut = asked.Cut || cut
		// A command that screening changed is not the command that runs. Issue 1904.
		if subject.Command != command {
			asked.SubjectWhole = false
		}
		if subject.Command == "" {
			asked.Subject = nil
		}
	case *linkv1.PermissionAsked_Files:
		files := subject.Files
		if files == nil {
			return false
		}
		if len(files.Paths) > requestPathCount {
			files.Paths, files.Unresolved = files.Paths[:requestPathCount], true
		}
		kept := files.Paths[:0]
		for _, resolved := range files.Paths {
			if validRequestPath(resolved) && !f.containsSecret(resolved) {
				kept = append(kept, resolved)
			} else {
				files.Unresolved = true
			}
		}
		files.Paths = kept
		if files.Unresolved {
			asked.SubjectWhole = false
		}
	case *linkv1.PermissionAsked_Host:
		if !f.safeKey(subject.Host, requestHostLimit) {
			asked.Subject = nil
		}
	case *linkv1.PermissionAsked_Tool:
		tool := subject.Tool
		if tool == nil || !f.safeKey(tool.GetName(), requestToolLimit) ||
			tool.GetServer() != "" && !f.safeKey(tool.GetServer(), requestToolLimit) {
			asked.Subject = nil
		}
	default:
		return false
	}
	if asked.Subject == nil {
		asked.SubjectWhole = false
	}
	f.omitKey(&asked.Folder, requestFolderLimit)
	for _, choice := range asked.GetChoices() {
		if choice == nil {
			return false
		}
		choice.Label, cut = f.requestDisplay(choice.GetLabel(), requestChoiceLabelLimit)
		if choice.Label == "" {
			return false
		}
		asked.Cut = asked.Cut || cut
	}
	return true
}

func (f *OutgoingFilter) screenQuestionAsked(asked *linkv1.QuestionAsked) bool {
	asked.Message, _ = f.requestDisplay(asked.GetMessage(), requestMessageLimit)
	for _, question := range asked.GetQuestions() {
		if question == nil {
			return false
		}
		question.Header, _ = f.requestDisplay(question.GetHeader(), requestQuestionHeaderLimit)
		question.Text, _ = f.requestDisplay(question.GetText(), requestQuestionTextLimit)
		if question.Text == "" {
			return false
		}
		for _, option := range question.GetOptions() {
			if option == nil {
				return false
			}
			option.Label, _ = f.requestDisplay(option.GetLabel(), requestOptionLabelLimit)
			option.Description, _ = f.requestDisplay(option.GetDescription(), requestOptionDescriptionLimit)
			if option.Label == "" {
				return false
			}
		}
	}
	return true
}

// requestDisplay masks a display text of a request and cuts it to the limit. It reports whether
// the text was cut. A text that still holds a registered value after masking is empty.
func (f *OutgoingFilter) requestDisplay(text string, limit int) (string, bool) {
	masked, consumed, spill := f.screenPrefix([]byte(text), true, "", limit)
	return f.safeDisplay(masked), consumed < len(text) || spill != ""
}

func (f *OutgoingFilter) screenFolderFacts(facts *linkv1.FolderFacts) bool {
	if facts == nil {
		return true
	}
	if f.containsSecret(facts.GetResolvedPath()) || f.containsSecret(facts.GetName()) ||
		f.containsSecret(facts.GetMainBranch()) || f.containsSecret(facts.GetCheckedOutBranch()) ||
		f.containsSecret(facts.GetFirstCommit()) || f.containsSecret(facts.GetCurrentCommit()) {
		return false
	}
	if facts.Remote != nil {
		remote := stripRemoteUser(facts.GetRemote())
		if !f.safeKey(remote, 2048) {
			facts.Remote, facts.RemoteOmitted = nil, true
		} else {
			facts.Remote = proto.String(remote)
		}
	}
	return true
}

func stripRemoteUser(remote string) string {
	scheme, rest, hasScheme := strings.Cut(remote, "://")
	if hasScheme {
		switch strings.ToLower(scheme) {
		case "http", "https", "git", "ssh":
		default:
			return ""
		}
		parsed, err := url.Parse(remote)
		if err != nil || parsed.Host == "" || parsed.RawQuery != "" || parsed.ForceQuery || parsed.Fragment != "" ||
			strings.EqualFold(scheme, "ssh") && strings.HasPrefix(parsed.Path, "/~") {
			return ""
		}
		authority, path, hasPath := strings.Cut(rest, "/")
		if at := strings.LastIndexByte(authority, '@'); at >= 0 {
			authority = authority[at+1:]
		}
		if hasPath {
			return scheme + "://" + authority + "/" + path
		}
		return scheme + "://" + authority
	}
	host, path, hasPath := strings.Cut(remote, ":/")
	if hasPath {
		if at := strings.LastIndexByte(host, '@'); at >= 0 {
			host = host[at+1:]
		}
		if host != "" && !strings.ContainsAny(host, "/?#") {
			return host + ":/" + path
		}
	}
	return ""
}

func (f *OutgoingFilter) safeKey(key string, limit int) bool {
	return key != "" && len(key) <= limit && validReportText(key) && !f.containsSecret(key)
}

func (f *OutgoingFilter) omitKey(key **string, limit int) {
	if *key != nil && !f.safeKey(**key, limit) {
		*key = nil
	}
}

func optionalDisplay(text string) *string {
	if text == "" {
		return nil
	}
	return proto.String(text)
}

func (f *OutgoingFilter) screenDescription(report *linkv1.HarnessDescribed) {
	description := report.GetDescription()
	if description == nil {
		return
	}
	description.AdapterVersion = f.displayText(description.AdapterVersion, 128)
	description.Modes = f.screenOptions(description.Modes)
	description.DefaultModelEfforts = f.screenOptions(description.DefaultModelEfforts)
	description.Models = slices.DeleteFunc(description.Models, func(model *linkv1.HarnessModel) bool {
		if !f.safeKey(model.GetId(), 128) || !agents.HarnessModelAllowed(report.GetHarness(), model.GetId()) {
			return true
		}
		model.Label = f.displayText(model.Label, 128)
		model.Efforts = f.screenOptions(model.Efforts)
		return false
	})
	if usage := description.GetAccountUsage(); usage != nil {
		f.screenAccountUsage(usage)
	}
	required := describedDefaultMode(report.GetHarness())
	if description.SignedIn && !slices.ContainsFunc(description.Modes, func(mode *linkv1.HarnessOption) bool {
		return mode.GetId() == required
	}) {
		report.Result = &linkv1.HarnessDescribed_Failure{Failure: linkv1.HarnessDescriptionFailure_HARNESS_DESCRIPTION_FAILURE_OTHER}
	}
}

// describedDefaultMode is the mode of the level "Automatic review" on a described harness, as the
// harness's profile names it. A new lead without a saved level gets it, so a signed-in description
// must offer it (stage 2, part 7, rule 5).
func describedDefaultMode(harness string) string {
	return agents.HarnessDefaultMode(harness)
}

func (f *OutgoingFilter) screenOptions(options []*linkv1.HarnessOption) []*linkv1.HarnessOption {
	return slices.DeleteFunc(options, func(option *linkv1.HarnessOption) bool {
		if !f.safeKey(option.GetId(), 128) {
			return true
		}
		option.Label = f.displayText(option.Label, 128)
		return false
	})
}

func displayCharacter(r rune) rune {
	if r == 0 {
		return utf8.RuneError
	}
	return r
}

func (f *OutgoingFilter) diagnostic(message string) string {
	return f.displayText(normalizeReportString(message), agents.DiagnosticMessageLimit)
}

func (f *OutgoingFilter) displayText(text string, limit int) string {
	masked, _, _ := f.screenPrefix([]byte(text), true, "", limit)
	return f.safeDisplay(masked)
}

func (f *OutgoingFilter) toolTitle(title string) string {
	const limit = 512
	masked, consumed, spill := f.screenPrefix([]byte(title), true, "", limit)
	if consumed < len(title) || spill != "" {
		masked = strings.TrimRight(truncateReportString(masked, limit-len("…")), "…") + "…"
	}
	return f.safeDisplay(masked)
}

func (f *OutgoingFilter) safeDisplay(text string) string {
	if f.containsSecret(text) {
		// The marker and adjacent text can themselves form a registered value.
		return ""
	}
	return text
}

// reportTextSafe screens decoded values and rejects fields whose contents the
// current contract cannot classify. Replay uses it without modifying a report.
func (f *OutgoingFilter) reportTextSafe(message protoreflect.Message) bool {
	if len(message.GetUnknown()) != 0 {
		return false
	}
	safe := true
	message.Range(func(field protoreflect.FieldDescriptor, value protoreflect.Value) bool {
		switch {
		case field.IsMap():
			switch m := message.Interface().(type) {
			case *linkv1.RunActionRequest:
				safe = field.FullName() == actionInputField && f.actionInputsSafe(m.GetInputs())
			case *linkv1.ReadDesignRecordRequest:
				safe = field.Name() == "style_attributes"
				for name, attribute := range m.StyleAttributes {
					if f.containsSecret(name) || f.containsSecret(attribute) {
						safe = false
						break
					}
				}
			default:
				safe = false
			}
		case field.IsList():
			list := value.List()
			switch field.Kind() {
			case protoreflect.MessageKind:
				for i := 0; safe && i < list.Len(); i++ {
					safe = f.reportTextSafe(list.Get(i).Message())
				}
			case protoreflect.StringKind:
				// The paths of a request are the only list of strings in a report.
				for i := 0; safe && i < list.Len(); i++ {
					safe = !f.containsSecret(list.Get(i).String())
				}
			case protoreflect.EnumKind, protoreflect.Uint32Kind, protoreflect.Int32Kind, protoreflect.Uint64Kind,
				protoreflect.Int64Kind, protoreflect.BoolKind:
				// Numbers and enumerations carry no text, such as the statements and flags of a tool call.
			default:
				safe = false
			}
		case field.Kind() == protoreflect.MessageKind:
			safe = f.reportTextSafe(value.Message())
		case field.Kind() == protoreflect.StringKind:
			safe = !f.containsSecret(value.String())
		case field.FullName() == appliedFilesSHA256:
			safe = len(value.Bytes()) == sha256.Size
		case field.FullName() == testSourcePackedSHA256, field.FullName() == testSourceHeaderSHA256,
			field.FullName() == repositoryFileSHA256:
			// The digest of a packed source is the hash of the repository's files, and the digest of a
			// repository file the hash of its text (stage 2, part 10, rule 34); neither is a text.
			safe = true
		case field.FullName() == signInOutputData, field.FullName() == harnessInstallOutputData:
			// The masked output of a sign-in program and the output of an installation are the only
			// bytes of a report that are text.
			safe = !f.containsSecret(string(value.Bytes()))
		case field.Kind() == protoreflect.BytesKind || field.Kind() == protoreflect.GroupKind:
			safe = false
		}
		return safe
	})
	return safe
}

var actionInputField = (&linkv1.RunActionRequest{}).ProtoReflect().Descriptor().Fields().ByName("inputs").FullName()

// Workflow inputs are the only supported map. Screen names and values, and
// reject unknown or compound values even if the tool parser missed them.
func (f *OutgoingFilter) actionInputsSafe(inputs map[string]*structpb.Value) bool {
	for name, input := range inputs {
		if input == nil || f.containsSecret(name) || len(input.ProtoReflect().GetUnknown()) != 0 {
			return false
		}
		switch input.GetKind().(type) {
		case *structpb.Value_StringValue:
			if f.containsSecret(input.GetStringValue()) {
				return false
			}
		case *structpb.Value_NumberValue, *structpb.Value_BoolValue:
		default:
			return false
		}
	}
	return true
}

// testSourcePackedSHA256 names the digest of TestSourcePacked, which reportTextSafe lets pass.
var testSourcePackedSHA256 = (&linkv1.TestSourcePacked{}).ProtoReflect().Descriptor().Fields().ByName("sha256").FullName()

// testSourceHeaderSHA256 names the digest of the header of PutTestSource and HasTestSource, the
// same digest as TestSourcePacked's, which reportTextSafe lets pass.
var testSourceHeaderSHA256 = (&linkv1.TestSourceHeader{}).ProtoReflect().Descriptor().Fields().ByName("sha256").FullName()

// repositoryFileSHA256 names the digest of a repository file, which reportTextSafe lets pass.
var repositoryFileSHA256 = (&linkv1.RepositoryFile{}).ProtoReflect().Descriptor().Fields().ByName("sha256").FullName()

// The receipt identifies the managed files before any secret values are fetched.
var appliedFilesSHA256 = (&linkv1.AgentStarted{}).ProtoReflect().Descriptor().Fields().ByName("applied_files_sha256").FullName()

// repositoryFileTextLimit is the largest text of a repository file that AgentStarted carries (stage
// 2, part 10, rule 34b).
const repositoryFileTextLimit = 32768

// screenRepositoryFile checks the repository file of AgentStarted: CLAUDE.md or AGENTS.md, a
// SHA-256, and a text only for a file that is not given, of at most 32,768 bytes. A text that holds a
// known secret is left out, so that the owner's request never carries it; the file then reaches no
// agent until the owner approves a content without it.
func (f *OutgoingFilter) screenRepositoryFile(file *linkv1.RepositoryFile) bool {
	if name := file.GetName(); name != "CLAUDE.md" && name != "AGENTS.md" || len(file.GetSha256()) != sha256.Size {
		return false
	}
	if file.Text == nil {
		return true
	}
	if file.GetGiven() || len(file.GetText()) > repositoryFileTextLimit || !utf8.ValidString(file.GetText()) {
		return false
	}
	if f.containsSecret(file.GetText()) {
		file.Text = nil
	}
	return true
}

// signInOutputData names the bytes of SignInOutput, which reportTextSafe screens as text.
var signInOutputData = (&linkv1.SignInOutput{}).ProtoReflect().Descriptor().Fields().ByName("data").FullName()

// harnessInstallOutputData names the bytes of HarnessInstallOutput, which reportTextSafe screens as
// text (stage 2, part 10, rule 52).
var harnessInstallOutputData = (&linkv1.HarnessInstallOutput{}).ProtoReflect().Descriptor().Fields().ByName("output").FullName()

// validHarnessInstallOutput checks the shape of an install piece. The wire budget also bounds
// pieces saved before the current output limit, so replay can read them without losing their number.
func validHarnessInstallOutput(output *linkv1.HarnessInstallOutput) bool {
	size := len(output.GetOutput())
	if output == nil || len(output.Harness) > harnessSlugLimit || !agents.KnownHarness(output.Harness) {
		return false
	}
	if output.CommandId == "" {
		return size > 0 && size <= eventWireLimit && output.Version == "" && output.DownloadPercent == nil && output.Downloaded == nil
	}
	return validCommandID(output.CommandId) && size == 0 && len(output.Version) <= 64 && output.GetDownloadPercent() <= 100 &&
		(output.Version != "" || output.DownloadPercent != nil || output.Downloaded.IsValid())
}

// Limits of the reports of a sign-in attempt, from link revision 4 as amended on 2026-12-02.
const (
	signInOutputLimit = 16384
	signInOffsetLimit = 64 << 10
)

// validSignInOutput checks a piece of an attempt's output: its attempt, one to 16,384 bytes, and an
// offset within the 64 kibibytes that an attempt relays.
func validSignInOutput(output *linkv1.SignInOutput) bool {
	data := output.GetData()
	return output != nil && validCommandID(output.GetAttemptId()) && len(data) > 0 && len(data) <= signInOutputLimit &&
		output.GetOffset() <= signInOffsetLimit-uint64(len(data)) &&
		registryhome.ValidMethodLabels(output.GetAuthMethods()) && validReportString(output.GetAuthorizationUrl(), 8192)
}

// validSignInFinished checks the end of an attempt: its attempt and an outcome of the fixed list.
func validSignInFinished(finished *linkv1.SignInFinished) bool {
	return finished != nil && validCommandID(finished.GetAttemptId()) &&
		finished.GetOutcome() >= linkv1.SignInOutcome_SIGN_IN_OUTCOME_SIGNED_IN &&
		finished.GetOutcome() <= linkv1.SignInOutcome_SIGN_IN_OUTCOME_OTHER &&
		validReportString(finished.GetErrorMessage(), agents.DiagnosticMessageLimit) &&
		validSignInRefusalRule(finished.GetRefusalRule())
}

func validSignInRefusalRule(rule string) bool {
	if len(rule) > 32 {
		return false
	}
	for _, char := range rule {
		if char != '-' && (char < 'a' || char > 'z') {
			return false
		}
	}
	return true
}

// Limits of SignInCode, from link revision 4 as amended on 2026-12-02.
const (
	signInAddressLimit = 512
	signInCodeLimit    = 32
)

// validSignInCode checks the address and the code of a device sign-in: its attempt, an https
// address of at most 512 bytes, one to 32 letters, digits and dashes, and the time of its expiry.
// The runner accepts only the host of the pinned Codex's device sign-in.
func validSignInCode(code *linkv1.SignInCode) bool {
	if code == nil || !validCommandID(code.GetAttemptId()) || code.GetExpiresAt() == nil || !code.GetExpiresAt().IsValid() {
		return false
	}
	address := code.GetVerificationUrl()
	parsed, err := url.Parse(address)
	if len(address) > signInAddressLimit || err != nil || parsed.Scheme != "https" || parsed.Host == "" ||
		parsed.User != nil || strings.ContainsAny(address, " \t\r\n") {
		return false
	}
	user := code.GetUserCode()
	if user == "" || len(user) > signInCodeLimit {
		return false
	}
	for i := range len(user) {
		c := user[i]
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '-') {
			return false
		}
	}
	return true
}

// screenAccountUsage drops a window whose key or model the filter refuses. The account identifier
// is an opaque hash, and the final check refuses a match.
func (f *OutgoingFilter) screenAccountUsage(observed *linkv1.AccountUsageObserved) {
	observed.Limits = slices.DeleteFunc(observed.Limits, func(limit *linkv1.AccountLimitReading) bool {
		return limit == nil || !f.safeKey(limit.GetKey(), usageWindowKeyLimit) ||
			limit.ModelId != nil && !f.safeKey(limit.GetModelId(), usageModelLimit)
	})
}

// screenTurnUsage drops a model identifier that the filter refuses. Its counts join the row
// without a model, which is not priced.
func (f *OutgoingFilter) screenTurnUsage(rows []*linkv1.TurnModelUsage) []*linkv1.TurnModelUsage {
	var unnamed *linkv1.TurnModelUsage
	kept := rows[:0]
	for _, row := range rows {
		if row == nil {
			continue
		}
		if row.ModelId != nil && f.safeKey(row.GetModelId(), usageModelLimit) {
			kept = append(kept, row)
			continue
		}
		row.ModelId = nil
		if unnamed == nil {
			unnamed = row
			kept = append(kept, row)
			continue
		}
		unnamed.InputTokens = sumUsageCount(unnamed.InputTokens, row.InputTokens)
		unnamed.CacheReadTokens = sumUsageCount(unnamed.CacheReadTokens, row.CacheReadTokens)
		unnamed.CacheWriteTokens = sumUsageCount(unnamed.CacheWriteTokens, row.CacheWriteTokens)
		unnamed.OutputTokens = sumUsageCount(unnamed.OutputTokens, row.OutputTokens)
	}
	return kept
}

// sumUsageCount adds two counts. A sum with an unknown part is unknown.
func sumUsageCount(a, b *uint64) *uint64 {
	if a == nil || b == nil {
		return nil
	}
	if *a > math.MaxUint64-*b {
		return proto.Uint64(math.MaxUint64)
	}
	return proto.Uint64(*a + *b)
}

// ServeMessageLimit is the most bytes of one message of the service stream, the link's limit
// (part 9 of stage 2, "The service stream and machine calls").
const ServeMessageLimit = linkMessageLimit

// ScreenServeText masks the known secrets in a text that a machine call sends to the server: the
// text of a file, a patch, the lines of a conflict or the words of a commit. A text without a known
// secret is returned as it is, byte for byte. The screening fails when the filter's source cannot
// be read, or when the masked text would still spell a secret. Pictures and other binary files are
// never screened, by the owner's decision of 2026-12-02 on issue 857.
func (f *OutgoingFilter) ScreenServeText(text []byte) ([]byte, error) {
	unlock := f.lockSecrets()
	defer unlock()
	if err := f.screeningError(); err != nil {
		return nil, err
	}
	if f == nil || !f.containsSecret(string(text)) {
		return text, nil
	}
	masked, _ := f.maskPrefix(string(text), true)
	if f.containsSecret(masked) {
		return nil, ErrCredentialScreening
	}
	return []byte(masked), nil
}

// testArchLimit bounds the processor type of Facts.
const testArchLimit = 32

// screenTestReport masks the outputs of a test job as an agent's output is masked, and leaves out a
// tool whose name holds a secret (stage 2, part 11, rule 13). Items and identifiers are exact
// correlations, and the final check refuses a match.
func (f *OutgoingFilter) screenTestReport(event *linkv1.Event) bool {
	switch report := event.GetReport().(type) {
	case *linkv1.Event_TestToolsFound:
		found := report.TestToolsFound
		if found == nil {
			return false
		}
		found.Tools = slices.DeleteFunc(found.GetTools(), func(tool *linkv1.TestTool) bool {
			return tool == nil || f.containsSecret(tool.GetName())
		})
		for _, tool := range found.GetTools() {
			tool.Version = optionalDisplay(f.displayText(normalizeReportString(tool.GetVersion()), testToolVersionLimit))
		}
	case *linkv1.Event_TestsListed:
		return report.TestsListed != nil
	case *linkv1.Event_TestResults:
		if report.TestResults == nil {
			return false
		}
		for _, result := range report.TestResults.GetResults() {
			if result != nil && result.Output != nil {
				result.Output = proto.String(f.displayText(normalizeReportString(result.GetOutput()), testOutputLimit))
			}
		}
	case *linkv1.Event_TestPartEnded:
		ended := report.TestPartEnded
		if ended == nil {
			return false
		}
		if ended.Output != nil {
			ended.Output = proto.String(f.displayText(normalizeReportString(ended.GetOutput()), testOutputLimit))
		}
	default:
		return false
	}
	return true
}

// Bounds of the files of a message, from link revision 4 as amended for stage 2, part 8.
const (
	messageAttachmentCount = 10
	messageAttachmentSize  = 100 << 20
	messageAttachmentTotal = 200 << 20
	attachmentNameLimit    = 255
	attachmentTypeLimit    = 128
)

// validMessageAttachments checks the files of a Prompt or a Steer: at most 10, each with a version 7
// UUID that no other file of the message has, a masked display name of 1 to 255 bytes without a
// slash, a backslash or a control character, a type of 1 to 128 printable ASCII bytes, a kind, a size
// from 1 byte to 100 MiB and a SHA-256 of 32 bytes, and at most 200 MiB together. The runner checks
// each file's bytes again when it fetches them.
func validMessageAttachments(files []*linkv1.MessageAttachment) bool {
	if len(files) > messageAttachmentCount {
		return false
	}
	var total uint64
	seen := make(map[string]bool, len(files))
	for _, file := range files {
		if file == nil || !validLinkCommandID(file.GetAttachmentId()) || seen[file.GetAttachmentId()] ||
			!validAttachmentName(file.GetName()) || !validAttachmentType(file.GetMediaType()) ||
			file.GetSize() == 0 || file.GetSize() > messageAttachmentSize || len(file.GetSha256()) != sha256.Size {
			return false
		}
		switch file.GetKind() {
		case linkv1.AttachmentKind_ATTACHMENT_KIND_IMAGE, linkv1.AttachmentKind_ATTACHMENT_KIND_FILE:
		default:
			return false
		}
		seen[file.GetAttachmentId()] = true
		total += file.GetSize()
	}
	return total <= messageAttachmentTotal
}

func validAttachmentName(name string) bool {
	if name == "" || len(name) > attachmentNameLimit || !utf8.ValidString(name) {
		return false
	}
	for _, r := range name {
		if r == '/' || r == '\\' || unicode.IsControl(r) {
			return false
		}
	}
	return true
}

func validAttachmentType(mediaType string) bool {
	if mediaType == "" || len(mediaType) > attachmentTypeLimit {
		return false
	}
	for i := range len(mediaType) {
		if mediaType[i] < 0x20 || mediaType[i] > 0x7e {
			return false
		}
	}
	return true
}

// previewErrorLimit is the most bytes of the error of a preview.
const previewErrorLimit = 2048

// validPreviewObserved checks the report of a preview's state: its identifier, a known state, and an
// error of at most 2 KiB that only a failed preview has.
func validPreviewObserved(observed *linkv1.PreviewObserved) bool {
	if observed == nil || !validCommandID(observed.GetPreviewId()) || !utf8.ValidString(observed.GetError()) ||
		len(observed.GetError()) > previewErrorLimit {
		return false
	}
	switch observed.GetState() {
	case linkv1.PreviewRunState_PREVIEW_RUN_STATE_STARTING, linkv1.PreviewRunState_PREVIEW_RUN_STATE_RUNNING,
		linkv1.PreviewRunState_PREVIEW_RUN_STATE_STOPPED:
		return observed.GetError() == "" && observed.FailureReason == 0
	case linkv1.PreviewRunState_PREVIEW_RUN_STATE_FAILED:
		return observed.FailureReason >= web.PreviewFailureReason_PREVIEW_FAILURE_REASON_CHECKOUT && observed.FailureReason <= web.PreviewFailureReason_PREVIEW_FAILURE_REASON_TIMEOUT
	}
	return false
}

// Limits of the reports of an action run, from the rules of "Actions".
const (
	actionPlanLimit     = 64
	actionNameLimit     = 512
	actionReasonLimit   = 512
	actionFailuresLimit = 50
	actionFailureName   = 512
	actionFailureText   = 1024
)

// screenActionReport checks the shape of a report of an action run and masks its texts: the names
// of the plan, the reason of the end, and the name, file and message of each failed test.
func (f *OutgoingFilter) screenActionReport(event *linkv1.Event) bool {
	if !validActionReport(event) {
		return false
	}
	switch report := event.GetReport().(type) {
	case *linkv1.Event_ActionRunStarted:
		for _, job := range report.ActionRunStarted.GetJobs() {
			job.Id = f.displayText(normalizeReportString(job.GetId()), actionNameLimit)
			job.Name = f.displayText(normalizeReportString(job.GetName()), actionNameLimit)
			for i, step := range job.GetSteps() {
				job.Steps[i] = f.displayText(normalizeReportString(step), actionNameLimit)
			}
		}
	case *linkv1.Event_ActionRunEnded:
		ended := report.ActionRunEnded
		ended.Reason = f.displayText(normalizeReportString(ended.GetReason()), actionReasonLimit)
		for _, failure := range ended.GetTests().GetFailures() {
			failure.Name = f.displayText(normalizeReportString(failure.GetName()), actionFailureName)
			failure.File = f.displayText(normalizeReportString(failure.GetFile()), actionFailureName)
			failure.Message = f.displayText(normalizeReportString(failure.GetMessage()), actionFailureText)
		}
	}
	return true
}

// validActionReport checks the shape of a report of an action run: its run, at most 64 jobs of at
// most 64 steps, a known state, an end that ends, and at most 50 failed tests.
func validActionReport(event *linkv1.Event) bool {
	switch report := event.GetReport().(type) {
	case *linkv1.Event_ActionRunStarted:
		started := report.ActionRunStarted
		if started == nil || !validCommandID(started.GetRunId()) || started.GetJobOffset() >= actionPlanLimit ||
			len(started.GetJobs()) > actionPlanLimit-int(started.GetJobOffset()) {
			return false
		}
		for _, job := range started.GetJobs() {
			if job == nil || len(job.GetSteps()) > actionPlanLimit {
				return false
			}
		}
		return true
	case *linkv1.Event_ActionStepChanged:
		changed := report.ActionStepChanged
		return changed != nil && validCommandID(changed.GetRunId()) && changed.GetJob() < actionPlanLimit &&
			changed.GetStep() < actionPlanLimit && validRunState(changed.GetState())
	case *linkv1.Event_ActionRunEnded:
		ended := report.ActionRunEnded
		if ended == nil || !validCommandID(ended.GetRunId()) || !terminalRunState(ended.GetOutcome()) ||
			len(ended.GetReason()) > actionReasonLimit || len(ended.GetTests().GetFailures()) > actionFailuresLimit {
			return false
		}
		for _, failure := range ended.GetTests().GetFailures() {
			if failure == nil {
				return false
			}
		}
		return true
	}
	return false
}

func validRunState(state linkv1.RunState) bool {
	return state >= linkv1.RunState_RUN_STATE_QUEUED && state <= linkv1.RunState_RUN_STATE_SKIPPED
}

// terminalRunState says whether a state ends a run.
func terminalRunState(state linkv1.RunState) bool {
	switch state {
	case linkv1.RunState_RUN_STATE_PASSED, linkv1.RunState_RUN_STATE_FAILED, linkv1.RunState_RUN_STATE_CANCELLED,
		linkv1.RunState_RUN_STATE_ERRORED:
		return true
	}
	return false
}
