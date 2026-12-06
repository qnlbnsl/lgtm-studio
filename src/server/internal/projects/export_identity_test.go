package projects

// NormalizeOriginForTest gives the external tests the comparison form of a remote, so that they can
// expect the remote that an Add refreshes (issue 2033, rule 5).
func NormalizeOriginForTest(origin string) string {
	normalized, _ := normalizeOrigin(origin)
	return normalized
}
