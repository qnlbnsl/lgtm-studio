// Package agentreports names fixed diagnostics shared by the runner and server.
package agentreports

// IdentityUnreadable accompanies OTHER on Link revision 9. Only this exact
// diagnostic identifies a missing reading, never an arbitrary adapter error.
const IdentityUnreadable = "The account identity was unreadable after two checks."
