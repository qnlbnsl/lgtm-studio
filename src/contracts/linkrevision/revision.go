// Package linkrevision identifies the link revision shared by the server and the runner.
package linkrevision

// Current is the revision exchanged in Hello and Welcome.
const Current = 9

// MessageBytes bounds a complete ordinary service stream message in either direction.
const MessageBytes = 64 << 10
