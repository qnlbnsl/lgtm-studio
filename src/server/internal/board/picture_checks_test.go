package board

import (
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/acceptance"
	"testing"
)

func TestPictureChecksOnly(t *testing.T) {
	for _, test := range []struct {
		goal   string
		simple bool
	}{
		{"- [screen:home] The home page opens.", true},
		{"- [screens:home,detail] Both pages open.", true},
		{"- [screen:home] The home page opens.\n- [suite:unit] The tests pass.", false},
		{"- [screen:home] The home page opens.\n- The service contract matches.", false},
		{"- [components:linked] Verify the source.", false},
	} {
		if pictureChecksOnly(acceptance.Checks("test", test.goal, "")) != test.simple {
			t.Error(test.goal)
		}
	}
}
