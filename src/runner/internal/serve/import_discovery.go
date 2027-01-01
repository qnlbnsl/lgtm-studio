package serve

import (
	"context"
	"errors"
	"os"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/checkout"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/repositoryimport"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/testrun"
	"google.golang.org/protobuf/proto"
)

// Discovery may inspect committed source and probe trusted tools. The test
// queue is the only execution path for approved suites.
func (s *Server) discoverImport(ctx context.Context, repo *checkout.Checkout, inv *web.RepositoryInventory, selection *web.ImportExtras, parts []string) error {
	if inv.Head == "" {
		repositoryimport.AssignDiscovery(inv, parts)
		return nil
	}
	// A committed-history probe checks the captured revision without reading
	// uncommitted source files or a user-supplied executable.
	probe, err := s.architectureManager().Probe(ctx, repo.Path, &link.ArchitectureProbe{Revision: inv.Head, ImportSince: inv.Head})
	if err != nil {
		return err
	}
	if probe.Revision != inv.Head {
		return checkout.MissingBase()
	}
	var tools []testrun.Tool
	if selection.GetTestDefinitionSha256() != "" && len(selection.GetSuites()) > 0 {
		approved, err := testrun.ImportTests(inv.GetTestDefinition(), selection)
		if err == nil && approved.Approved {
			tools = testrun.ScanTools(ctx, os.Environ())
		}
	}
	inv.Discovery = repositoryimport.Discover(inv, selection, tools)
	repositoryimport.AssignDiscovery(inv, parts)
	data := inv.Discovery
	inv.Discovery = nil
	const budget = 63 << 10
	repositoryimport.FitDiscovery(data, budget-proto.Size(inv)-8)
	inv.Discovery = data
	if proto.Size(inv) > budget {
		return errors.New("The committed discovery evidence exceeds the reply limit.")
	}
	return ctx.Err()
}
