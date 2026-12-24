//go:build !linux

package previews

// Refuse to expose an external site without proof of listener identity.
func listenerID(uint32) string { return "" }
