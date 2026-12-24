package settings

import (
	"testing"

	"google.golang.org/protobuf/proto"

	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

func TestPortableSetupValidation(t *testing.T) {
	t.Parallel()
	good := &v1.PortableSetup{Version: 1, SiteCheckIntervalSeconds: 5, Checklist: &v1.SetupChecklist{
		Harnesses:    []string{"claude", "codex", "cursor", "antigravity", "opencode"},
		Repositories: []*v1.PortableRepository{{Letters: "L2", Tracked: true}, {Letters: "L2A"}},
	}}
	if !validPortableSetup(good) || validPortableSetup(nil) {
		t.Fatal("Expected only the complete setup to be valid.")
	}
	for name, change := range map[string]func(*v1.PortableSetup){
		"future version":         func(s *v1.PortableSetup) { s.Version++ },
		"missing checklist":      func(s *v1.PortableSetup) { s.Checklist = nil },
		"short interval":         func(s *v1.PortableSetup) { s.SiteCheckIntervalSeconds = 4 },
		"long interval":          func(s *v1.PortableSetup) { s.SiteCheckIntervalSeconds = 121 },
		"arbitrary harness":      func(s *v1.PortableSetup) { s.Checklist.Harnesses[0] = "custom" },
		"duplicate harness":      func(s *v1.PortableSetup) { s.Checklist.Harnesses[0] = "codex" },
		"duplicate repository":   func(s *v1.PortableSetup) { s.Checklist.Repositories[1].Letters = "L2" },
		"path":                   func(s *v1.PortableSetup) { s.Checklist.Repositories[0].Letters = "../A" },
		"text":                   func(s *v1.PortableSetup) { s.Checklist.Repositories[0].Letters = "SECRETKEY" },
		"missing repository":     func(s *v1.PortableSetup) { s.Checklist.Repositories[0] = nil },
		"too many repositories":  func(s *v1.PortableSetup) { s.Checklist.Repositories = make([]*v1.PortableRepository, 1025) },
		"extra setup field":      func(s *v1.PortableSetup) { s.ProtoReflect().SetUnknown([]byte{0x78, 1}) },
		"extra checklist field":  func(s *v1.PortableSetup) { s.Checklist.ProtoReflect().SetUnknown([]byte{0x78, 1}) },
		"extra repository field": func(s *v1.PortableSetup) { s.Checklist.Repositories[0].ProtoReflect().SetUnknown([]byte{0x78, 1}) },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			bad := proto.CloneOf(good)
			change(bad)
			if validPortableSetup(bad) {
				t.Fatal("Invalid setup accepted.")
			}
		})
	}
}
