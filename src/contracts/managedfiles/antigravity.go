// Package managedfiles describes the managed settings a runner can install.
package managedfiles

// AntigravitySetting limits owner settings to the presentation options that
// survive the runner's launch policy. Both import and delivery use this list.
func AntigravitySetting(key string) bool {
	switch key {
	case "colorScheme", "altScreenMode", "notifications", "vimMode", "screenReaderMode":
		return true
	}
	return false
}
