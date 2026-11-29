package runner

// adapterPlatform is a stub of the test writer for the host target and loader probe.
type adapterPlatform struct {
	OS, Arch  string
	GNU, Musl bool
}

// adapterPin is a stub of the test writer for the pinned release and its two members.
type adapterPin struct {
	Asset, Version                 string
	ArchiveSHA256                  [32]byte
	AdapterSHA256, CompanionSHA256 [32]byte
	AdapterSize, CompanionSize     int64
}

// adapterPinForPlatform is a stub of the test writer.
func adapterPinForPlatform(adapterPlatform) (adapterPin, bool) {
	return adapterPin{}, false
}
