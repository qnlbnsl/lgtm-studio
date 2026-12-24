package agents

import (
	"testing"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

func TestWorkerDiagnosticsCoverEveryRejection(t *testing.T) {
	t.Parallel()
	seen := map[string]bool{}
	for value, name := range webv1.ModelRejectionCode_name {
		if value == 0 {
			continue
		}
		code := webv1.ModelRejectionCode(value)
		message := workerChoiceReasons[code]
		if message == "" || seen[message] {
			t.Errorf("Missing distinct worker diagnostic for %s", name)
		}
		seen[message] = true
	}
}
