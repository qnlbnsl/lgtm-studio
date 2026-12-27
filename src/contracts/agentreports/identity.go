// Package agentreports names fixed diagnostics and limits shared by the runner and server.
package agentreports

import "time"

// StartLimit bounds the setup of an agent's start on its machine. A start that reached it may have
// given its goal to the harness without a report of the start.
const StartLimit = 120 * time.Second

// IdentityUnreadable accompanies OTHER on Link revision 9. Only this exact
// diagnostic identifies a missing reading, never an arbitrary adapter error.
const IdentityUnreadable = "The account identity was unreadable after two checks."
