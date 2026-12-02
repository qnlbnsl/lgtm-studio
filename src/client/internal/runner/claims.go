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
	// removing holds, by start, the folder that the release of that start is removing or removed.
	// No start claims or shares that folder until the mark goes: at the end of a removal that left
	// the folder, or when commitRelease retires the start's claim.
	removing map[string]removalClaim
}

// removalClaim names the folder of a removal by its path and, when it could be read, its identity.
type removalClaim struct {
	path string
	info os.FileInfo
}

func (r removalClaim) holds(path string, info os.FileInfo) bool {
	return r.path == path || r.info != nil && info != nil && os.SameFile(r.info, info)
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
	for _, removal := range c.removing {
		if removal.holds(path, info) {
			return changed
		}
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
// after a restart, is never shared, and neither is a claim whose folder its release is removing.
func (c *checkoutClaims) shares(heldStartID, agentID, sharedAgentID string) bool {
	held, ok := c.byStart[heldStartID]
	if _, removing := c.removing[heldStartID]; removing {
		return false
	}
	return ok && sharesClaim(held, agentID, claimGroup(agentID, sharedAgentID))
}

// beginRemoval reports whether the release of startID may remove the folder at path. From stage
// 1 the runner never removes a worktree that another start still claims, such as a lead's
// worktree in which a worker of the lead works. The answer is no when a start other than startID
// claims the same physical folder, by its path or an alias. Otherwise the folder is marked as
// being removed: no start claims or shares it until endRemoval or commitRelease, so no start can
// join the folder while Git removes it, or after Git removed it.
func (c *checkoutClaims) beginRemoval(startID, path string) bool {
	removal := removalClaim{path: path}
	if info, err := os.Lstat(path); err == nil {
		removal.info = info
	}
	for held, claim := range c.byStart {
		if held != startID && removal.holds(claim.path, claim.info) {
			return false
		}
	}
	for held, other := range c.removing {
		if held != startID && other.holds(path, removal.info) {
			return false
		}
	}
	if c.removing == nil {
		c.removing = make(map[string]removalClaim)
	}
	c.removing[startID] = removal
	return true
}

// endRemoval ends the removal that beginRemoval marked for startID, for a folder that stayed.
func (c *checkoutClaims) endRemoval(startID string) {
	delete(c.removing, startID)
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
	delete(c.removing, startID)
	return number, nil
}
