package workflow

import (
	"encoding/json"

	"google.golang.org/protobuf/proto"
)

// removedSettings are the names, in a file and in JSON, of the settings that left the workflow. The
// owner decided on 2026-12-06 (issue 1635) that a lead has no cap of points. Workflow migration 4
// removed the setting from every stored body, but a file that was written before then, an override
// or one of its versions, can still hold it. The loader stays strict; only the comparison of a save
// and the reading of an older version pass over these names.
var removedSettings = []string{"lead_cap_points", "leadCapPoints"}

// withoutRemovedSettings returns body without the removed settings, and true when it held one. A
// body that is not a JSON object with an object of settings is returned as it is.
func withoutRemovedSettings(body []byte) ([]byte, bool) {
	var file map[string]json.RawMessage
	if json.Unmarshal(body, &file) != nil {
		return body, false
	}
	var settings map[string]json.RawMessage
	if json.Unmarshal(file["settings"], &settings) != nil || settings == nil {
		return body, false
	}
	removed := false
	for _, name := range removedSettings {
		if _, ok := settings[name]; ok {
			delete(settings, name)
			removed = true
		}
	}
	if !removed {
		return body, false
	}
	encoded, err := json.Marshal(settings)
	if err != nil {
		return body, false
	}
	file["settings"] = encoded
	if body, err = json.Marshal(file); err != nil {
		return nil, false
	}
	return body, true
}

// sameApartFromRemoved reports whether a file that holds a removed setting is, without it, the
// workflow that the record holds. Migration 4 stored the record without the setting and in another
// layout, so the two bodies differ in their bytes.
func sameApartFromRemoved(file, record []byte) bool {
	stripped, ok := withoutRemovedSettings(file)
	if !ok {
		return false
	}
	a, err := Parse(stripped)
	if err != nil {
		return false
	}
	b, err := Parse(record)
	return err == nil && proto.Equal(a, b)
}
