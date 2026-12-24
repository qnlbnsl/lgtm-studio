package diagnostics

import (
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"google.golang.org/protobuf/reflect/protoreflect"
)

func TestOneSamplePerApprovedRequest(t *testing.T) {
	var r Request
	if r.Sample(true, 7, false) != nil {
		t.Fatal("unsolicited sample")
	}
	r = 3
	if r.Sample(false, 7, false) != nil || r.Sample(true, 7, false) != nil {
		t.Fatal("unapproved request survived")
	}
	r = 4
	sample := r.Sample(true, 7, true)
	if sample.GetGeneration() != 4 || sample.GetLastSentEvent() != 7 || !sample.GetReplayHeld() || sample.GetGoroutines() == 0 {
		t.Fatal("missing diagnostic counters")
	}
	if r.Sample(true, 7, true) != nil {
		t.Fatal("capture continued without a new request")
	}
}

func TestSampleCannotCarrySecretText(t *testing.T) {
	fields := (&linkv1.RunnerDiagnostic{}).ProtoReflect().Descriptor().Fields()
	for i := 0; i < fields.Len(); i++ {
		field := fields.Get(i)
		switch field.Kind() {
		case protoreflect.Uint64Kind, protoreflect.Uint32Kind, protoreflect.BoolKind:
		default:
			t.Errorf("unexpected diagnostic payload %s", field.Name())
		}
		if field.IsList() {
			t.Errorf("unbounded field %s", field.Name())
		}
	}
}
