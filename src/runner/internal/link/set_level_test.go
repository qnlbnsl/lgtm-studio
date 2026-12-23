package link

import (
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// TestSetLevelShape checks the link's admission of SetLevel (s1-perm-C3): a target and one of the
// five levels.
func TestSetLevelShape(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		level *linkv1.SetLevel
		valid bool
	}{
		{"read_only", &linkv1.SetLevel{AgentId: testAgentID, StartId: testStartID, Level: linkv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY}, true},
		{"full_access", &linkv1.SetLevel{AgentId: testAgentID, StartId: testStartID, Level: linkv1.PermissionLevel_PERMISSION_LEVEL_FULL_ACCESS}, true},
		{"no_level", &linkv1.SetLevel{AgentId: testAgentID, StartId: testStartID}, false},
		{"a_level_out_of_range", &linkv1.SetLevel{AgentId: testAgentID, StartId: testStartID, Level: 6}, false},
		{"no_start", &linkv1.SetLevel{AgentId: testAgentID, Level: linkv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY}, false},
		{"no_agent", &linkv1.SetLevel{StartId: testStartID, Level: linkv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			kind, err := runnerCommandKind(&linkv1.Command{Id: testCommandID, Action: &linkv1.Command_SetLevel{SetLevel: tc.level}})
			if tc.valid && (err != nil || kind != runnerSetLevel) {
				t.Fatalf("a valid SetLevel was refused: kind %d, %v", kind, err)
			}
			if !tc.valid && err == nil {
				t.Fatal("an invalid SetLevel was admitted")
			}
		})
	}
}
