// Package importdestination binds Studio import delivery to one GitHub repository.
package importdestination

import (
	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"regexp"
	"strings"
)

const Branch = "lgtm-studio-import"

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

// ValidPush requires the ordinary source branch to be absent. Old clients
// therefore refuse this command even when they ignore the new message.
func ValidPush(p *link.PushBranch) bool {
	v := p.GetVerifiedImport()
	return v != nil && (v.PreviousBasic == "" || !v.BasicOnly && commit.MatchString(v.PreviousBasic)) && p.Branch == "" && p.RemoteBranch == Branch && valid(v.Repository) &&
		v.BaseBranch != "" && v.BaseBranch != Branch && commit.MatchString(v.BaseCommit) &&
		commit.MatchString(v.VerifiedCommit) && v.VerifiedCommit != v.BaseCommit && len(v.BaseCommit) == len(v.VerifiedCommit)
}
