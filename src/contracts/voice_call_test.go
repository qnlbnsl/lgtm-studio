package contracts_test

import (
	"testing"

	"google.golang.org/protobuf/reflect/protoreflect"
)

// The page sends a start request and the text events of the provider. Provider proposals can only
// flow toward the page, never back into a privileged server operation, and no field carries audio.
func TestVoiceBrowserDirections(t *testing.T) {
	t.Parallel()
	voices := newMessage(t, "lgtm.v1.ComposerContribution").Descriptor().Fields().ByName("voices")
	if voices == nil || voices.Kind() != protoreflect.StringKind || !voices.IsList() {
		t.Fatal("the add-on must advertise selectable voice identifiers")
	}
	for name, fields := range map[string][]string{
		"VoiceInput":  {"start", "provider_event", "end", "receipt"},
		"VoiceOutput": {"ready", "answer", "provider_command", "caption", "proposal", "error"},
	} {
		m := newMessage(t, "lgtm.v1."+name).Descriptor()
		union := m.Oneofs().ByName("payload")
		if union == nil || union.Fields().Len() != len(fields) || m.Fields().Len() != len(fields) {
			t.Fatalf("unexpected fields on %s", name)
		}
		for i, f := range fields {
			d := union.Fields().ByName(protoreflect.Name(f))
			if d == nil || int(d.Number()) != i+1 {
				t.Errorf("missing or renumbered %s.%s", name, f)
			}
		}
	}
}
