package architecture

import (
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/architecture/graph"
)

// Engine is the three functions of the graph package that the service calls. A test replaces
// them, so that the service can be tested without the build of a real graph.
type Engine struct {
	// Build makes the graph of one scan.
	Build func(graph.Input) (graph.Reader, error)
	// DefaultPlan derives boundaries from the scan alone.
	DefaultPlan func(*linkv1.ArchitectureScan) *lgtmv1.ArchitecturePlan
	// CheckPlan checks a plan against a scan.
	CheckPlan func(*linkv1.ArchitectureScan, *lgtmv1.ArchitecturePlan) ([]graph.Problem, []string)
}

// withDefaults fills each missing function with the one of the graph package.
func (e Engine) withDefaults() Engine {
	if e.Build == nil {
		e.Build = func(in graph.Input) (graph.Reader, error) {
			built, err := graph.Build(in)
			if err != nil {
				return nil, err
			}
			return built, nil
		}
	}
	if e.DefaultPlan == nil {
		e.DefaultPlan = graph.DefaultPlan
	}
	if e.CheckPlan == nil {
		e.CheckPlan = graph.CheckPlan
	}
	return e
}
