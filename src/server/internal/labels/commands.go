package labels

import (
	"context"
	"errors"
	"strings"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/foldertarget"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// commandLife is the lifetime of FileLabels. A machine that does not take it in time receives the
// labels after its next Welcome.
const commandLife = 2 * time.Minute

// maxFolderID, maxCheckoutPath and maxRoots stand for the longest folder identifier, the longest
// path of a folder and the largest set of root commits when the size of FileLabels is checked.
var (
	maxFolderID     = strings.Repeat("f", maxIdentifier)
	maxCheckoutPath = "/" + strings.Repeat("f", 8191)
	maxRoots        = func() []string {
		roots := make([]string, foldertarget.MaxRoots)
		for i := range roots {
			roots[i] = strings.Repeat("f", 64)
		}
		return roots
	}()
)

// Parts registers the routes of a part with Link.
type Parts interface {
	RegisterPart(link.PartHooks) error
}

// Register installs the hook that sends the labels of each repository folder of a machine after
// each Welcome.
func (s *Service) Register(parts Parts) error {
	return parts.RegisterPart(link.PartHooks{StreamAdmitted: s.streamAdmitted})
}

// labelsCommand is the command FileLabels of one folder. It names the folder's path, because the
// machine knows no folder identifiers.
func labelsCommand(f folder, revision uint64, list []*lgtmv1.LabeledPath) *linkv1.Command {
	labels := &linkv1.FileLabels{FolderId: f.id, Revision: revision, CheckoutPath: f.path,
		Paths: make([]*linkv1.LabeledPath, 0, len(list)), FolderTarget: foldertarget.Attached(f.id, f.roots)}
	for _, labelled := range list {
		labels.Paths = append(labels.Paths, &linkv1.LabeledPath{Path: labelled.GetPath(), Label: linkv1.FileLabel(labelled.GetLabel())})
	}
	return &linkv1.Command{Action: &linkv1.Command_FileLabels{FileLabels: labels}}
}

// sendLabels stores FileLabels for each folder of a repository, in the caller's write. It locks
// each machine in the order of their identifiers. A machine that is removed or not approved gets
// none.
func (s *Service) sendLabels(ctx context.Context, tx *store.Tx, repositoryID string, revision uint64, list []*lgtmv1.LabeledPath) error {
	folders, err := repositoryFolders(ctx, tx, repositoryID)
	if err != nil {
		return err
	}
	for _, f := range folders {
		if err := s.sendFolder(ctx, tx, f, revision, list); err != nil {
			return err
		}
	}
	return nil
}

// sendFolder locks the folder's machine and stores FileLabels for it.
func (s *Service) sendFolder(ctx context.Context, tx *store.Tx, f folder, revision uint64, list []*lgtmv1.LabeledPath) error {
	approved, err := s.options.Lock(ctx, tx, f.machineID)
	if err != nil || !approved {
		return err
	}
	_, err = s.options.Commands.EnqueueCommand(ctx, tx, f.machineID, labelsCommand(f, revision, list), commandLife)
	if errors.Is(err, link.ErrUnknownMachine) {
		return nil
	}
	return err
}

// streamAdmitted runs in Link's write of a Welcome, which holds the machine's lock. Each folder on
// the machine whose repository has labels, or had them, receives the current revision.
func (s *Service) streamAdmitted(ctx context.Context, tx *store.Tx, admission link.Admission) error {
	folders, err := machineFolders(ctx, tx, admission.MachineID)
	if err != nil {
		return err
	}
	for _, f := range folders {
		revision, err := readRevision(ctx, tx, f.repositoryID)
		if err != nil {
			return err
		}
		if revision == 0 {
			continue
		}
		list, err := readLabels(ctx, tx, f.repositoryID)
		if err != nil {
			return err
		}
		if err := s.sendFolder(ctx, tx, f, revision, list); err != nil {
			return err
		}
	}
	return nil
}
