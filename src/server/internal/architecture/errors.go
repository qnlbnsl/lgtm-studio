package architecture

import (
	"errors"
	"regexp"
	"strings"
	"unicode/utf8"

	"connectrpc.com/connect"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/architecture/graph"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/publicerr"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// The refusals of the part. Each is a domain error, so that it leaves a write unchanged.
var (
	errInvalid       = store.NewDomainError("The request is not valid.")
	errNoRepository  = store.NewDomainError("The repository was not found.")
	errNoGraph       = store.NewDomainError("The Architecture graph was not found.")
	errNotAnalysed   = store.NewDomainError("The repository has no Architecture graph yet. Start an analysis first.")
	errSummaryOnly   = store.NewDomainError("This earlier graph is kept as a summary only. Open the newest graph.")
	errNoJob         = store.NewDomainError("The analysis was not found.")
	errNoCheckout    = store.NewDomainError("The checkout is not a saved folder of this repository.")
	errRunnerOffline = store.NewDomainError("The runner that holds the checkout is offline.")
	errChoice        = store.NewDomainError("Choose a harness and an account for the Architecture agent.")
	errNoAgents      = store.NewDomainError("This server runs no agents, so Architecture cannot answer questions.")
	errNoCorrection  = store.NewDomainError("The correction was not found.")
	errCorrections   = store.NewDomainError("The repository holds as many corrections as it may. Remove one first.")
	errCorrection    = store.NewDomainError("The correction is not valid.")
	errUnknownItem   = store.NewDomainError("The graph holds no item of that identifier.")
	errAnswering     = store.NewDomainError("Wait for the Architecture agent to finish its current turn before switching graphs or starting another analysis.")
	errPlanning      = store.NewDomainError("Wait for the Architecture agent to finish the analysis before asking a question.")
	errQuestion      = store.NewDomainError("The question is empty or longer than 8,000 bytes.")
	errBuild         = store.NewDomainError("The graph could not be built from its scan.")
	errRead          = store.NewDomainError("The graph could not be read.")
	errWatchStopping = store.NewDomainError("The server is stopping.")
	// errRefused rolls a write back whose refusal travels beside it as a public error.
	errRefused = store.NewDomainError("The request was refused.")
	// errStopped says that a job no longer runs, or that another server process drives it.
	errStopped = store.NewDomainError("The analysis no longer runs here.")
)

// publicError gives each refusal its code.
func publicError(err error) error {
	var ce *connect.Error
	switch {
	case err == nil:
		return nil
	case errors.As(err, &ce):
		return ce
	case errors.Is(err, errInvalid), errors.Is(err, errChoice), errors.Is(err, errCorrection),
		errors.Is(err, errQuestion), errors.Is(err, store.ErrInvalidRequestKey), errors.Is(err, store.ErrInvalidRequest):
		return connect.NewError(connect.CodeInvalidArgument, err)
	case errors.Is(err, errNoRepository), errors.Is(err, errNoGraph), errors.Is(err, errNoJob),
		errors.Is(err, errNoCheckout), errors.Is(err, errNoImportPart), errors.Is(err, errNoCorrection), errors.Is(err, errUnknownItem),
		errors.Is(err, graph.ErrNoItem):
		return connect.NewError(connect.CodeNotFound, err)
	case errors.Is(err, errRunnerOffline):
		return connect.NewError(connect.CodeUnavailable, err)
	case errors.Is(err, errCorrections):
		return connect.NewError(connect.CodeResourceExhausted, err)
	case errors.Is(err, errAnswering), errors.Is(err, errImportPartMoved), errors.Is(err, errImportMapWaits), errors.Is(err, errImportPartBehind),
		errors.Is(err, errPlanning), errors.Is(err, errNotAnalysed), errors.Is(err, errSummaryOnly), errors.Is(err, errNoAgents),
		errors.Is(err, ErrNoConversation):
		return connect.NewError(connect.CodeFailedPrecondition, err)
	case errors.Is(err, store.ErrRequestKeyConflict):
		return connect.NewError(connect.CodeAlreadyExists, err)
	case errors.Is(err, errBuild), errors.Is(err, errRead):
		return connect.NewError(connect.CodeInternal, err)
	}
	return publicerr.OrUnreachable(err)
}

// refuse makes a public refusal with its own sentence.
func refuse(code connect.Code, sentence string) *connect.Error {
	return connect.NewError(code, errors.New(sentence))
}

// The bounds of what a request may carry.
const (
	maxIdentifier  = 128
	maxItemBytes   = 1024
	maxQueryBytes  = 200
	maxNoteBytes   = 2000
	maxAskBytes    = 8000
	maxAskItems    = 12
	maxChoiceBytes = 128
	maxFilters     = 32
	maxPage        = 1 << 20
)

// uuidShape is the shape of the identifiers that this part makes: jobs, graphs, corrections and
// answers.
var uuidShape = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// validIdentifier checks an identifier that another part made, such as a repository's.
func validIdentifier(id string) bool {
	return id != "" && len(id) <= maxIdentifier && validText(id)
}

// validOwnID checks an identifier that this part made.
func validOwnID(id string) bool { return uuidShape.MatchString(id) }

// validText reports whether the database can store the value as text.
func validText(value string) bool {
	return utf8.ValidString(value) && !strings.ContainsRune(value, 0)
}

// validItem checks a reference to an item of a graph.
func validItem(id string) bool {
	return id != "" && len(id) <= maxItemBytes && validText(id)
}

// validSourcePath checks a path inside a checkout: relative, with forward slashes, and without an
// empty, `.`, `..` or `.git` element.
func validSourcePath(path string) bool {
	if path == "" || len(path) > 4096 || !validText(path) || strings.ContainsRune(path, '\\') {
		return false
	}
	for element := range strings.SplitSeq(path, "/") {
		if element == "" || element == "." || element == ".." || strings.EqualFold(element, ".git") {
			return false
		}
	}
	return true
}

// cleanSentence makes a text that a runner or an agent wrote safe to show as one sentence: valid
// text on one line, at most limit bytes.
func cleanSentence(text string, limit int) string {
	text = strings.ToValidUTF8(text, "")
	text = strings.Map(func(r rune) rune {
		if r == '\n' || r == '\r' || r == '\t' {
			return ' '
		}
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, text)
	text = strings.TrimSpace(text)
	return clip(text, limit)
}

// clip cuts a text to at most limit bytes without splitting a character.
func clip(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(text[cut]) {
		cut--
	}
	return text[:cut]
}
