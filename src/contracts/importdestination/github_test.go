package importdestination_test

import (
	"strings"
	"testing"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/importdestination"
)

func TestValidCommit(t *testing.T) {
	t.Parallel()
	base, tip := strings.Repeat("a", 40), strings.Repeat("b", 40)
	push := func(change func(*link.PushBranch)) *link.PushBranch {
		p := &link.PushBranch{Branch: importdestination.Branch, RemoteBranch: importdestination.Branch, ImportCommit: &link.ImportCommit{
			Title: "Import", Author: &link.GitIdentity{Name: "octo", Email: "42+octo@users.noreply.github.com"}, BaseBranch: "main", BaseCommit: base, VerifiedCommit: tip}}
		change(p)
		return p
	}
	if !importdestination.ValidCommit(push(func(*link.PushBranch) {})) || !importdestination.ValidCommit(&link.PushBranch{Branch: "work"}) {
		t.Fatal("A valid push is refused.")
	}
	for name, change := range map[string]func(*link.PushBranch){
		"another branch":      func(p *link.PushBranch) { p.Branch, p.RemoteBranch = "main", "main" },
		"another destination": func(p *link.PushBranch) { p.RemoteBranch = "main" },
		"two title lines":     func(p *link.PushBranch) { p.ImportCommit.Title = "Import\n\nCo-Authored-By: x" },
		"no author":           func(p *link.PushBranch) { p.ImportCommit.Author = nil },
		"address with a tag":  func(p *link.PushBranch) { p.ImportCommit.Author.Email = "a> <b" },
		"no base branch":      func(p *link.PushBranch) { p.ImportCommit.BaseBranch = "" },
		"the import as base":  func(p *link.PushBranch) { p.ImportCommit.BaseBranch = importdestination.Branch },
		"no base":             func(p *link.PushBranch) { p.ImportCommit.BaseCommit = "" },
		"nothing to publish":  func(p *link.PushBranch) { p.ImportCommit.VerifiedCommit = base },
		"another verification": func(p *link.PushBranch) {
			p.VerifiedImport = &link.VerifiedImportPush{BaseBranch: "main", BaseCommit: base, VerifiedCommit: base}
		},
		"another base branch": func(p *link.PushBranch) {
			p.VerifiedImport = &link.VerifiedImportPush{BaseBranch: "dev", BaseCommit: base, VerifiedCommit: tip}
		},
	} {
		if importdestination.ValidCommit(push(change)) {
			t.Errorf("A push with %s is accepted.", name)
		}
	}
}
