// Package agentreports names fixed diagnostics and limits shared by the runner and server.
package agentreports

import "time"

// StartLimit bounds the setup of an agent's start on its machine. A start that reached it may have
// given its goal to the harness without a report of the start.
const StartLimit = 120 * time.Second

// ToolInstallLimit bounds the installation of one development tool before a start. The runner ends the
// installation, and the server gives a start that waits for one this much more time.
const ToolInstallLimit = 10 * time.Minute

// IdentityUnreadable accompanies OTHER on Link revision 9. Only this exact
// diagnostic identifies a missing reading, never an arbitrary adapter error.
const IdentityUnreadable = "The account identity was unreadable after two checks."
