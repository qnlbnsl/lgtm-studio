package runner

// The native Windows client does not host harness accounts. Reject both
// capture and restoration, including an explicit host login directory.
func openSignInHome(string, string, string) (credentialDirectory, error) { return nil, errHarnessHome }
func openAntigravityPath(string) (credentialDirectory, error)            { return nil, errHarnessHome }
