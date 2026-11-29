package runner

import (
	"errors"
	"os"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// checkoutClaims is accessed under lifecycle ownership. The owner keeps each claimed directory open.
type checkoutClaims struct {
	byStart map[string]checkoutClaim
}

type checkoutClaim struct {
	path string
	info os.FileInfo
}

func (c *checkoutClaims) claim(startID, path string, dir *os.File) linkv1.AgentReportReason {
	const changed = linkv1.AgentReportReason_AGENT_REPORT_REASON_FOLDER_CHANGED
	info, err := dir.Stat()
	if err != nil || !info.IsDir() {
		return changed
	}
	if _, exists := c.byStart[startID]; exists {
		return changed
	}
	for _, held := range c.byStart {
		if held.path == path || os.SameFile(held.info, info) {
			return changed
		}
	}
	if c.byStart == nil {
		c.byStart = make(map[string]checkoutClaim)
	}
	c.byStart[startID] = checkoutClaim{path: path, info: info}
	return linkv1.AgentReportReason_AGENT_REPORT_REASON_UNSPECIFIED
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
