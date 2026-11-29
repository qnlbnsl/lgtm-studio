package link

// afterCommandHandoffKey is a stub of the test writer for item 6 of the Sprint 5 server link plan.
// A test stores a func(context.Context, *linkv1.Command) error under this key in the context of a
// direct sendClaimed call. The builder makes sendClaimed call that function after the durable
// handoff marker commits and before the write that reaches the transport. A returned error ends the
// send without a transport write. The stub declares only the key, so the pause never happens yet.
type afterCommandHandoffKey struct{}
