package agents

import (
	"os"
	"path/filepath"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

func TestSprint7SharedCheckoutClaim(t *testing.T) {
	t.Parallel()
	const (
		accepted = linkv1.AgentReportReason_AGENT_REPORT_REASON_UNSPECIFIED
		changed  = linkv1.AgentReportReason_AGENT_REPORT_REASON_FOLDER_CHANGED
	)
	root := claimTestRoot(t)
	path := filepath.Join(root, "saved")
	leadDir := newClaimTestDirectory(t, path)
	open := func() *os.File { return openClaimTestDirectory(t, path) }

	var claims checkoutClaims
	if reason := claims.claimFor("lead-start", "lead", "", path, leadDir); reason != accepted {
		t.Fatalf("the lead could not claim its checkout, reason %d", reason)
	}
	if reason := claims.claimFor("worker-1-start", "worker-1", "lead", path, open()); reason != accepted {
		t.Fatalf("a worker naming its lead could not share the lead's claim, reason %d", reason)
	}
	alias := filepath.Join(root, "alias")
	if err := os.Symlink(path, alias); err != nil {
		t.Fatal("make the alias of the checkout")
	}
	aliasDir := openClaimTestDirectory(t, alias)
	if reason := claims.claimFor("worker-2-start", "worker-2", "lead", alias, aliasDir); reason != accepted {
		t.Fatalf("a second worker could not share the claim through an alias, reason %d", reason)
	}
	if reason := claims.claimFor("other-lead-start", "other-lead", "", path, open()); reason != changed {
		t.Fatalf("another lead must be refused while a lead and its workers hold the checkout, reason %d", reason)
	}
	if reason := claims.claimFor("stranger-start", "stranger", "other-lead", path, open()); reason != changed {
		t.Fatalf("a worker of another lead must be refused, reason %d", reason)
	}
	if reason := claims.claimFor("lead-second-start", "lead", "", path, open()); reason != changed {
		t.Fatalf("a second start of the lead must be refused while its earlier start holds the claim, reason %d", reason)
	}
	if reason := claims.claimFor("worker-1-again", "worker-1", "lead", path, open()); reason != changed {
		t.Fatalf("a second start of a worker must be refused while its earlier start holds the claim, reason %d", reason)
	}
	if !claims.shares("lead-start", "worker-3", "lead") || claims.shares("lead-start", "worker-3", "other-lead") ||
		claims.shares("recovered-start", "worker-3", "lead") || claims.shares("lead-start", "lead", "") {
		t.Fatal("shares must accept only a held claim of the named group that another agent holds")
	}

	// The lead's start ends. Its workers keep the checkout, and a resume of the lead joins them.
	if _, err := claims.commitRelease("lead-start", func() (uint64, error) { return 3, nil }); err != nil {
		t.Fatal("number the release of the lead's start")
	}
	if reason := claims.claimFor("other-lead-start", "other-lead", "", path, open()); reason != changed {
		t.Fatalf("another lead must be refused while the workers hold the checkout, reason %d", reason)
	}
	if reason := claims.claimFor("lead-resume", "lead", "", path, open()); reason != accepted {
		t.Fatalf("a resumed lead could not join the claims of its own living workers, reason %d", reason)
	}
}

func TestSprint7UnnamedClaimNeverShares(t *testing.T) {
	t.Parallel()
	path := filepath.Join(claimTestRoot(t), "saved")
	first := newClaimTestDirectory(t, path)
	var claims checkoutClaims
	if reason := claims.claim("first-start", path, first); reason != 0 {
		t.Fatalf("the first start could not claim the checkout, reason %d", reason)
	}
	next := openClaimTestDirectory(t, path)
	if reason := claims.claimFor("worker-start", "worker", "lead", path, next); reason == 0 {
		t.Fatal("a claim made without an agent must not be shared")
	}
}
