package link

// DebugSecrets is a temporary nonblocking snapshot. Debug observation must never
// refresh credential files or wait for the product filter's registration lock.
func (f *OutgoingFilter) DebugSecrets() ([]string, bool) {
	if f == nil || !f.mu.TryLock() {
		return nil, false
	}
	defer f.mu.Unlock()
	if f.refreshErr != nil || len(f.secrets) > 4096 {
		return nil, false
	}
	values := make([]string, 0, len(f.secrets))
	for value := range f.secrets {
		values = append(values, value)
	}
	return values, true
}
