package runner

import (
	"cmp"
	"errors"
	"os"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// checkoutClaims is accessed under lifecycle ownership. The owner keeps each claimed directory open.
type checkoutClaims struct {
	byStart map[string]checkoutClaim
}

// checkoutClaim is the claim of one start. From revision 4 a claim belongs to a group: the agent
// whose claim on the checkout it holds or shares. A lead's own start forms the group of the lead,
// and a worker without a branch joins that group through StartAgent.shared_claim_agent_id.
type checkoutClaim struct {
	path  string
	info  os.FileInfo
	agent string
	group string
}

// claim keeps the rule of sprint 5 for a start that names no agent: it shares no claim.
func (c *checkoutClaims) claim(startID, path string, dir *os.File) linkv1.AgentReportReason {
	return c.claimFor(startID, "", "", path, dir)
}

// claimFor claims the checkout for one start of agentID. sharedAgentID is the agent named by
// StartAgent.shared_claim_agent_id, or empty. The start is accepted when no other start holds the
// same physical checkout, or when every start that holds it may be shared by this start; see
// sharesClaim. Aliases of the checkout share the claim in the same way as its path.
func (c *checkoutClaims) claimFor(startID, agentID, sharedAgentID, path string, dir *os.File) linkv1.AgentReportReason {
	const changed = linkv1.AgentReportReason_AGENT_REPORT_REASON_FOLDER_CHANGED
	info, err := dir.Stat()
	if err != nil || !info.IsDir() {
		return changed
	}
	if _, exists := c.byStart[startID]; exists {
		return changed
	}
	group := claimGroup(agentID, sharedAgentID)
	for _, held := range c.byStart {
		if (held.path == path || os.SameFile(held.info, info)) && !sharesClaim(held, agentID, group) {
			return changed
		}
	}
	if c.byStart == nil {
		c.byStart = make(map[string]checkoutClaim)
	}
	c.byStart[startID] = checkoutClaim{path: path, info: info, agent: agentID, group: group}
	return linkv1.AgentReportReason_AGENT_REPORT_REASON_UNSPECIFIED
}

// shares reports whether the claim held by heldStartID may be shared by a start of agentID that
// names sharedAgentID. A start that holds no claim here, such as one recovered from the journal
// after a restart, is never shared.
func (c *checkoutClaims) shares(heldStartID, agentID, sharedAgentID string) bool {
	held, ok := c.byStart[heldStartID]
	return ok && sharesClaim(held, agentID, claimGroup(agentID, sharedAgentID))
}

// claimGroup is the agent whose claim a start holds: the named agent when it shares one, and
// otherwise the start's own agent.
func claimGroup(agentID, sharedAgentID string) string {
	return cmp.Or(sharedAgentID, agentID)
}

// sharesClaim accepts a held claim of the same group that another agent holds. A worker therefore
// joins its lead's claim and the claims of the lead's other workers, and a resumed lead joins the
// claims of its own living workers. A start never shares a claim that its own agent still holds,
// because an earlier start of the same agent keeps its claim until its release is numbered, and a
// start without an agent never shares.
func sharesClaim(held checkoutClaim, agentID, group string) bool {
	return agentID != "" && group != "" && held.group == group && held.agent != agentID
}

// commitRelease runs after verified group exit and durable refusal of the exact start.
// The numbering and claim retirement share the caller's lifecycle boundary.
func (c *checkoutClaims) commitRelease(startID string, appendRelease func() (uint64, error)) (uint64, error) {
	number, err := appendRelease()
	if err != nil {
		return 0, err
	}
	if number == 0 {
		return 0, errors.New("The checkout release was not numbered.")
	}
	delete(c.byStart, startID)
	return number, nil
}
