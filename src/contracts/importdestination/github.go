// Package importdestination binds Studio import delivery to one GitHub repository.
package importdestination

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

const Branch = "lgtm-studio-import"

var projectID = regexp.MustCompile("^[a-f0-9]{8}-[a-f0-9]{4}-7[a-f0-9]{3}-[89ab][a-f0-9]{3}-[a-f0-9]{12}$")

// LocalBranch keeps an archived project's checkout and commits on their original branch.
func LocalBranch(replacementID string) string {
	if replacementID == "" {
		return Branch
	}
	return Branch + "-" + replacementID
}

func IsLocalBranch(name string) bool {
	id, ok := strings.CutPrefix(name, Branch+"-")
	return name == Branch || ok && projectID.MatchString(id)
}

// ValidCommit accepts a push without an import commit, and binds one to the import that it publishes.
func ValidCommit(p *link.PushBranch) bool {
	c := p.GetImportCommit()
	if c == nil {
		return true
	}
	v := p.VerifiedImport
	if v != nil && (v.BaseCommit != c.BaseCommit || v.VerifiedCommit != c.VerifiedCommit || v.BaseBranch != c.BaseBranch) ||
		v == nil && (!IsLocalBranch(p.Branch) || p.RemoteBranch != p.Branch) {
		return false
	}
	return line(c.Title) && line(c.BaseBranch) && !IsLocalBranch(c.BaseBranch) && line(c.GetAuthor().GetName()) && line(c.GetAuthor().GetEmail()) &&
		!strings.ContainsAny(c.Author.Name+c.Author.Email, "<>") &&
		commit.MatchString(c.BaseCommit) && commit.MatchString(c.VerifiedCommit) && c.BaseCommit != c.VerifiedCommit &&
		(c.PublishedCommit == "" || commit.MatchString(c.PublishedCommit))
}

func line(text string) bool {
	return strings.TrimSpace(text) != "" && len(text) <= 256 && utf8.ValidString(text) && !strings.ContainsFunc(text, unicode.IsControl)
}

var slug = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9-]{0,38}/[a-zA-Z0-9._-]{1,100}$`)
var commit = regexp.MustCompile(`^[a-f0-9]{40}([a-f0-9]{24})?$`)

// Repository rejects credentials, multiple addresses, aliases and custom ports.
// Only the slug can leave the machine.
func Repository(address string) string {
	for _, prefix := range []string{"https://github.com/", "git@github.com:", "ssh://git@github.com/"} {
		if name, ok := strings.CutPrefix(address, prefix); ok {
			name = strings.TrimSuffix(name, ".git")
			if valid(name) {
				return strings.ToLower(name)
			}
		}
	}
	return ""
}

func valid(name string) bool {
	return slug.MatchString(name) && !strings.HasSuffix(name, "/.") && !strings.HasSuffix(name, "/..")
}

// ValidPush requires the ordinary source branch to be absent. Old runners
// therefore refuse this command even when they ignore the new message.
func ValidPush(p *link.PushBranch) bool {
	v := p.GetVerifiedImport()
	return v != nil && (v.ReplacementProjectId == "" || projectID.MatchString(v.ReplacementProjectId)) &&
		(v.PreviousBasic == "" || commit.MatchString(v.PreviousBasic)) && p.Branch == "" && p.RemoteBranch == Branch && valid(v.Repository) &&
		v.BaseBranch != "" && !IsLocalBranch(v.BaseBranch) && commit.MatchString(v.BaseCommit) &&
		commit.MatchString(v.VerifiedCommit) && v.VerifiedCommit != v.BaseCommit && len(v.BaseCommit) == len(v.VerifiedCommit)
}
