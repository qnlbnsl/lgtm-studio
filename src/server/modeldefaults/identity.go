package modeldefaults

// AdvertisedIdentity accepts exact approved launch identifiers at every adapter version.
// An alias establishes availability only at its explicitly verified adapter version.
func (l *List) AdvertisedIdentity(harness, version, id string) (HarnessModel, bool) {
	for _, h := range l.HarnessModels {
		if h.Harness == harness && h.ModelID == id {
			return h, true
		}
	}
	for _, h := range l.HarnessModels {
		if h.Harness != harness {
			continue
		}
		for _, alias := range h.AdapterAliases {
			if alias.AdapterVersion == version && alias.ModelID == id {
				return h, true
			}
		}
	}
	return HarnessModel{}, false
}
