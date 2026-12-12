//go:build !linux && !darwin

package sandbox

func wrapJob(string, string, []string, []string, string, bool, []string) (Command, error) {
	return Command{}, ErrMissing
}
func Choose(string) (string, bool) { return "", false }
