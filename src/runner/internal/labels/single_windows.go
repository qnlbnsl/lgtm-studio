package labels

import "os"

// Native agent launches are unavailable on Windows. Refuse an unverifiable copy.
func SingleFile(os.FileInfo) bool { return false }
