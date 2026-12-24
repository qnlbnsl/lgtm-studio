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
func (c *Checkout) studioWorkflows(ctx context.Context, inv *web.RepositoryInventory) {
	if !validObjectName(inv.Head) {
		return
	}
	data, code, err := gitRun(ctx, c.git, c.Path, nil, 1<<20, "--no-replace-objects", "ls-tree", "-z", "-r", inv.Head, "--", ".github/workflows/")
	if err != nil || code != 0 {
		return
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
			if code == 0 && err == nil && len(blob) <= 1<<20 {
				file.WorkflowSha256 = fmt.Sprintf("%x", sha256.Sum256(blob))
			}
		}
		inv.StudioWorkflows = append(inv.StudioWorkflows, file)
	}
}
