package checkout

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

const importBranch = "lgtm-studio-import"
const basicSummary = "Basic Studio setup. Import is available on request."

// BasicSetupJSON is the complete portable payload for a skipped wizard.
// Use the same representation when checking the object before publication.
func BasicSetupJSON(base string) (string, error) {
	data, err := json.MarshalIndent(setupDocument{Version: 1, Basic: true, Summary: basicSummary, Source: base}, "", "  ")
	return string(data), err
}

// Build a private detached worktree, check the exact delta, then create the
// branch atomically. A crash before publication cannot leave half a setup
// on the branch. The main checkout and its index are never written.
func (c *Checkout) basicImport(ctx context.Context, req *link.CommitSetup) (*link.GitCommitReply, error) {
	if !c.ReadOnly || req.ImportBranch != importBranch || req.BasicBaseBranch == importBranch || !validObjectName(req.Head) || req.Summary != "" || req.Design != "" || len(req.Screens) != 0 {
		return nil, readOnly()
	}
	release, ok := c.BeginGitRemote()
	if !ok {
		return nil, gitFailed()
	}
	defer release()
	inv, err := c.SetupInventory(ctx)
	if err != nil {
		return nil, err
	}
	if inv.Head != req.Head || inv.Branch != req.BasicBaseBranch || inv.SetupRead != web.RepositorySetupRead_REPOSITORY_SETUP_READ_MISSING {
		return nil, refuse(link.CallErrorKind_CALL_ERROR_KIND_CHANGED, "The checkout changed. Refresh the setup check.")
	}
	if inv.ImportTip != "" {
		previous := &web.RepositoryInventory{Head: inv.ImportTip}
		c.readSetup(ctx, previous)
		if previous.BasicSetup && c.SetupCommit(ctx, inv.ImportTip, req.Head) {
			return &link.GitCommitReply{Commit: inv.ImportTip}, nil
		}
		return nil, refuse(link.CallErrorKind_CALL_ERROR_KIND_EXISTS, "The import branch already contains other work.")
	}
	dir, err := os.MkdirTemp("", "lgtm-basic-*")
	if err != nil {
		return nil, gitFailed()
	}
	defer os.RemoveAll(dir)
	target := filepath.Join(dir, "setup")
	if _, err := c.gitRead(ctx, "worktree", "add", "--quiet", "--detach", "--no-checkout", target, req.Head); err != nil {
		return nil, gitFailed()
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, _ = c.gitRead(cleanup, "worktree", "remove", "--force", target)
	}()
	root, err := os.OpenRoot(target)
	if err != nil {
		return nil, gitFailed()
	}
	defer root.Close()
	work := &Checkout{Path: target, git: c.git, root: root, stateDir: c.stateDir}
	// Materialize only the index. A large repository needs no second copy.
	if _, err := work.gitRead(ctx, "read-tree", req.Head); err != nil {
		return nil, gitFailed()
	}
	data, err := BasicSetupJSON(req.Head)
	if err != nil || root.Mkdir(".lgtm", 0755) != nil || root.WriteFile(setupPath, []byte(data+"\n"), 0644) != nil {
		return nil, gitFailed()
	}
	if _, err := work.gitRead(ctx, "add", "-f", "--", setupPath); err != nil {
		return nil, gitFailed()
	}
	saved, err := work.Commit(ctx, &link.GitCommit{Message: "Save basic LGTM Studio setup", Identity: req.Identity, OnlyPaths: []string{setupPath}})
	if err != nil {
		return nil, err
	}
	check := &web.RepositoryInventory{Head: saved.Commit}
	c.readSetup(ctx, check)
	if !check.BasicSetup || !c.SetupCommit(ctx, saved.Commit, req.Head) {
		return nil, gitFailed()
	}
	// Check both references in the same Git transaction. A parallel commit
	// on the base or a conflicting branch leaves the owner's work intact.
	commands := "verify refs/heads/" + inv.Branch + " " + inv.Head + "\ncreate refs/heads/" + importBranch + " " + saved.Commit + "\n"
	if strings.ContainsAny(inv.Branch, " \n\r\t") {
		return nil, readOnly()
	}
	if _, err := gitOutput(ctx, c.git, c.Path, []byte(commands), "update-ref", "--stdin"); err != nil {
		return nil, refuse(link.CallErrorKind_CALL_ERROR_KIND_CHANGED, "The base or import branch changed. Refresh the setup check.")
	}
	return saved, nil
}
