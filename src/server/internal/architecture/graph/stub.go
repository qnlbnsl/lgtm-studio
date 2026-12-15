package graph

import (
	"errors"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// This file holds the signatures of the package until the build is written. The worker that
// writes the graph replaces every body and deletes this file's name from the tree.

var errNotBuilt = errors.New("The graph package is not written yet.")

// Graph is one built graph. It is safe for concurrent readers and is never changed after Build.
type Graph struct{}

// Build makes the graph of one scan.
func Build(in Input) (*Graph, error) { return nil, errNotBuilt }

// DefaultPlan derives boundaries from the scan alone: one area for each process and each large
// top-level folder, with children by folder. It is the plan of a scan without an agent, and the
// starting point that the agent improves.
func DefaultPlan(scan *linkv1.ArchitectureScan) *lgtmv1.ArchitecturePlan { return nil }

// CheckPlan checks a plan against a scan. Problems make the plan unusable. Warnings are advice
// for the agent, such as a large share of files that no area claims.
func CheckPlan(scan *linkv1.ArchitectureScan, plan *lgtmv1.ArchitecturePlan) (problems []Problem, warnings []string) {
	return []Problem{{Field: "plan", Message: errNotBuilt.Error()}}, nil
}

func (g *Graph) Info() *lgtmv1.ArchitectureGraphInfo { return nil }
func (g *Graph) Summary() *lgtmv1.ArchitectureGraph  { return nil }
func (g *Graph) Board(string, uint32, []lgtmv1.ArchitectureLinkKind, []lgtmv1.ArchitectureStatus) (*lgtmv1.ArchitectureBoard, error) {
	return nil, errNotBuilt
}
func (g *Graph) Item(string) (*lgtmv1.ArchitectureItem, error) { return nil, errNotBuilt }
func (g *Graph) Connection(string, string, uint32) (*lgtmv1.GetArchitectureConnectionResponse, error) {
	return nil, errNotBuilt
}
func (g *Graph) Search(string, []lgtmv1.ArchitectureItemKind) *lgtmv1.SearchArchitectureResponse {
	return nil
}
func (g *Graph) Path(string, string) *lgtmv1.ArchitectureFlow { return nil }
func (g *Graph) Resolve(string) (string, bool)                { return "", false }
func (g *Graph) Lookup(*linkv1.ArchitectureLookup) string     { return "" }
func (g *Graph) SourceAllowed(string) bool                    { return false }
func (g *Graph) Answer(*linkv1.ArchitectureAnswerDraft) ([]*lgtmv1.ArchitectureAnswerItem, []string) {
	return nil, nil
}
func (g *Graph) Export(lgtmv1.ArchitectureExportFormat) (string, string, []byte, error) {
	return "", "", nil, errNotBuilt
}
