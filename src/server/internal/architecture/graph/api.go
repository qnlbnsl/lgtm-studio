// Package graph turns one scan of a checkout into the graph that the Architecture page reads.
//
// The owner decided on 2026-12-15 that the server owns the Architecture graph. A graph is built
// from three things: the scan that a runner made, the plan of boundaries that the dedicated agent
// submitted or that the server derived from the folders, and the corrections of the person. The
// build is deterministic and reads nothing else, so the server stores the scan, the plan and the
// corrections and builds the graph again whenever it needs it.
//
// The package has no database and no network. It keeps connections that the scan observed apart
// from connections that the agent or the person stated, and it reports what it could not map.
package graph

import (
	"errors"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// SchemaVersion is the version of the exported JSON document. Version 2 names items by their
// position and writes definitions as arrays, so that the export of a large repository stays small.
const SchemaVersion = 2

// The limits of a board, so that a large repository stays readable and a reply stays small.
const (
	// MaxBoardCards is the most cards inside the focus on one page of a board.
	MaxBoardCards = 48
	// MaxOutsideCards is the most cards on each side of the focus.
	MaxOutsideCards = 12
	// FolderThreshold is the number of own files above which an area groups them into folders.
	FolderThreshold = 24
	// MaxHits is the most results of a search.
	MaxHits = 40
	// MaxLookupBytes is the most text that one lookup of the agent returns.
	MaxLookupBytes = 44 << 10
)

// ErrNoItem says that a graph holds no item of the identifier.
var ErrNoItem = errors.New("The graph holds no such item.")

// Input is everything a graph is built from.
type Input struct {
	// ID is the identifier of the graph, and RepositoryID and JobID say where it belongs.
	ID, RepositoryID, JobID string
	CreatedAt               time.Time
	// Scan is the scan to draw. It is required.
	Scan *linkv1.ArchitectureScan
	// Plan holds the boundaries. Nil derives them from the scan with DefaultPlan.
	Plan *lgtmv1.ArchitecturePlan
	// AgentReviewed is true when the dedicated agent submitted the plan.
	AgentReviewed bool
	// Previous is the scan of the graph before this one, for the recent changes. It may be nil.
	Previous *linkv1.ArchitectureScan
	// Work are the tasks of the repository's teams with the commits that their finishes recorded.
	// A recent change belongs to a task only when the scan lists, between the two scans, a commit
	// of the task that touched the file.
	Work []Work
	// Notes are the accepted notes of the changed cards of this graph (notes.go). A note applies
	// only while its card changed through the task that it names.
	Notes []ChangeNote
	// Descriptions are the saved descriptions of single files and routes (descriptions.go). They
	// apply over the plan and under the corrections.
	Descriptions []Description
	// Corrections are the corrections of the person. One whose item is gone is kept and not applied.
	Corrections []*lgtmv1.ArchitectureCorrection
	// Checkout, RunnerID and RunnerName say what was scanned.
	Checkout             *lgtmv1.CheckoutRef
	RunnerID, RunnerName string
	// Blueprint marks a map planned from a specification before its code exists. Its scan is
	// empty, every card is planned, and the plan is checked with CheckBlueprint.
	Blueprint bool
}

// Work is one task of a team, as its record on the Board holds it. The caller cleans its words.
type Work struct {
	TaskID, Label, Title string
	// Asked is what the person asked for in the person's own words, and empty when nobody asked.
	// Done is what was done. Each is one sentence.
	Asked, Done string
	// Goal is the goal of the task's sprint and Summary the task's whole last summary. Neither is
	// shown; a note that copies one of them is refused.
	Goal, Summary string
	// Commits are the commits that the task's finishes recorded.
	Commits []string
}

// MaxRecentWork is the most tasks that the summary names.
const MaxRecentWork = 50

// Problem is one fault of a plan, named by its field so that the agent can repair it.
type Problem struct {
	// Field is the place in the plan, such as `areas[3].paths[0]`.
	Field string
	// Message says what is wrong and, where one exists, the nearest valid value.
	Message string
}

// Reader is what the Architecture service reads from a built graph. *Graph implements it.
type Reader interface {
	// Info describes the graph without its content.
	Info() *lgtmv1.ArchitectureGraphInfo
	// Summary holds the tour, flows, entry points, screens, findings, recent changes and corrections.
	Summary() *lgtmv1.ArchitectureGraph
	// Board returns one board. An empty item is the system view.
	Board(itemID string, page uint32, hiddenKinds []lgtmv1.ArchitectureLinkKind, hiddenStatuses []lgtmv1.ArchitectureStatus) (*lgtmv1.ArchitectureBoard, error)
	// FocusedBoard returns one board of exactly some items and the connections among them, or nil
	// when the graph holds none of them.
	FocusedBoard(itemIDs []string, hiddenKinds []lgtmv1.ArchitectureLinkKind, hiddenStatuses []lgtmv1.ArchitectureStatus) *lgtmv1.ArchitectureBoard
	// Components resolves tracked paths to areas and the cards of this board.
	Components(board *lgtmv1.ArchitectureBoard, paths []string) []*lgtmv1.ArchitectureComponentPlacement
	// Item returns the details of one item.
	Item(itemID string) (*lgtmv1.ArchitectureItem, error)
	// Connection returns the single connections behind one link of a board.
	Connection(from, to string, page uint32) (*lgtmv1.GetArchitectureConnectionResponse, error)
	// Search finds items by name, path, address or description.
	Search(query string, kinds []lgtmv1.ArchitectureItemKind) *lgtmv1.SearchArchitectureResponse
	// Path returns a path of connections between two items as a flow, or nil.
	Path(from, to string) *lgtmv1.ArchitectureFlow
	// Resolve turns what an agent or a person wrote, which is an item identifier, an area
	// identifier or a path, into the identifier of an item of the graph.
	Resolve(reference string) (string, bool)
	// Lookup answers one lookup of the agent as text of at most MaxLookupBytes.
	Lookup(lookup *linkv1.ArchitectureLookup) string
	// SourceAllowed reports whether the agent may read the file: the scan lists it, and it is
	// neither private nor an asset.
	SourceAllowed(path string) bool
	// Answer checks the items of an agent's answer against the graph. It returns the items that
	// the graph holds, with their identifiers resolved, and the references that it does not hold.
	Answer(draft *linkv1.ArchitectureAnswerDraft) ([]*lgtmv1.ArchitectureAnswerItem, []string)
	// Export writes the graph as one file. Only a page reads the contents, which name its optional parts.
	Export(format lgtmv1.ArchitectureExportFormat, contents *lgtmv1.ArchitectureExportContents) (fileName, mediaType string, data []byte, err error)
	// DescriptionTarget resolves a reference to a file or route that the agent may describe.
	DescriptionTarget(reference string) (DescriptionTarget, bool)
	// DescriptionProgress counts the items that need a description, those that have an accepted
	// one, and those whose description no longer fits their changed interface.
	DescriptionProgress() (done, required, review int)
	// PendingDescriptions lists up to limit items that still need a description, with their facts,
	// and how many there are in all. A list of items that is not nil narrows both to those items.
	PendingDescriptions(limit int, only []string) ([]PendingItem, int)
	// Wording returns the shapes of the descriptions that the map holds, to check new ones against.
	Wording() *Wording
	// Refused returns the descriptions whose text this build found to be filler for the first time,
	// with the reason. The caller saves them, so that the refusal stays until the text is replaced.
	Refused() []Description
	// PlanDescriptions returns the plan's descriptions that passed the check and that count for
	// items without a saved description.
	PlanDescriptions() []Description
	// ChangeNoteTarget resolves a reference to a card that changed through a task and may carry a
	// note, or says why the reference names none, such as for a test.
	ChangeNoteTarget(reference string) (NoteTarget, string)
	// ChangeNoteProgress counts the notes that the cards carry and how many the job asks for.
	ChangeNoteProgress() (done, wanted int)
	// PendingChangeNotes lists up to limit changed cards that the agent may note and that have no
	// note yet, with the evidence of their task, and how many there are in all.
	PendingChangeNotes(limit int) ([]PendingNote, int)
	// ChangeNotes are the notes that the graph applied, by the identifier of their card.
	ChangeNotes() map[string]string
	// Completion says how far the analysis got, by the rule that decides whether it is complete.
	Completion() Completion
	// SystemFacts lists, for a view of several repositories, the web requests and the remote
	// procedure calls that the checkout leaves unanswered, and the web endpoints and the procedure
	// handlers that it offers, each with its card of the system view.
	SystemFacts() SystemFacts
}

var _ Reader = (*Graph)(nil)
