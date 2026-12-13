package sandbox

import "os"

// Windows cannot grant Unix bind mounts. Refuse the plan before opening
// any checkout, even when called outside the normal probe sequence.
func openFolder(string) (*os.File, error) { return nil, ErrMissing }
