package checkout

import (
	"context"
	"crypto/sha256"
	"fmt"
	"strings"

	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/studioevents"
)

// List only regular blobs at the selected revision. A missing file remains
// in the mappings for review. Only mapped blobs need an approval digest.
func (c *Checkout) studioWorkflows(ctx context.Context, inv *web.RepositoryInventory) error {
	if !validObjectName(inv.Head) {
		return nil
	}
	data, code, err := gitRun(ctx, c.git, c.Path, nil, 1<<20, "--no-replace-objects", "ls-tree", "-z", "-r", inv.Head, "--", ".github/workflows/")
	if err != nil || code != 0 {
		return fmt.Errorf("cannot list committed workflows")
	}
	mapped := map[string]bool{}
	for _, t := range inv.ActionTriggers {
		mapped[t.Workflow] = true
	}
	for line := range strings.SplitSeq(string(data), "\x00") {
		meta, name, ok := strings.Cut(line, "\t")
		if !ok || !studioevents.Workflow(name) || !strings.HasPrefix(meta, "100") {
			continue
		}
		if len(inv.StudioWorkflows) >= 200 && !mapped[name] {
			continue
		}
		file := &web.StudioWorkflow{Path: name}
		if mapped[name] {
			blob, code, err := gitRun(ctx, c.git, c.Path, nil, 1<<20, "--no-replace-objects", "cat-file", "blob", inv.Head+":"+name)
			if code != 0 || err != nil || len(blob) > 1<<20 {
				return fmt.Errorf("cannot read mapped workflow")
			}
			file.WorkflowSha256 = fmt.Sprintf("%x", sha256.Sum256(blob))
		}
		inv.StudioWorkflows = append(inv.StudioWorkflows, file)
	}
	return nil
}

// TriggerSnapshot checks a local ref without changing the working tree.
// A commit probe returns only the verified object name, never file contents.
func (c *Checkout) TriggerSnapshot(ctx context.Context, branch, commit string) (*web.RepositoryInventory, error) {
	inv := &web.RepositoryInventory{}
	if commit != "" {
		if !validObjectName(commit) || branch != "" {
			return nil, fmt.Errorf("invalid event commit")
		}
		inv.Head, _ = c.resolveCommit(ctx, commit)
		return inv, nil
	}
	ref := "refs/heads/" + branch
	if _, err := c.gitRead(ctx, "check-ref-format", ref); err != nil {
		return nil, err
	}
	inv.Branch = branch
	head, ok := c.resolveCommit(ctx, ref)
	if !ok {
		return nil, fmt.Errorf("cannot resolve trigger branch")
	}
	inv.Head = head
	c.readSetup(ctx, inv)
	if inv.SetupRead == web.RepositorySetupRead_REPOSITORY_SETUP_READ_UNREADABLE {
		return nil, fmt.Errorf("cannot read trigger setup")
	}
	if !inv.Invalid && len(inv.ActionTriggers) > 0 {
		if err := c.studioWorkflows(ctx, inv); err != nil {
			return nil, err
		}
	}
	// Only a mapped file's digest matters to the server.
	return &web.RepositoryInventory{Branch: branch, Head: inv.Head, SetupRead: inv.SetupRead, SetupObject: inv.SetupObject, Invalid: inv.Invalid, ActionTriggers: inv.ActionTriggers, StudioWorkflows: inv.StudioWorkflows}, nil
}
