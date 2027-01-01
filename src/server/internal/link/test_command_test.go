package link

import (
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// The server rebuilds a test command before it saves it. A field that the copy forgets never
// reaches the runner, and nothing else reports the loss.
func TestTestCommandsKeepEveryField(t *testing.T) {
	t.Parallel()
	const id = "01890abc-0000-7000-8000-000000000001"
	tree, digest := strings.Repeat("a", 40), []byte(strings.Repeat("d", 32))
	selection := &web.ImportExtras{Suites: []string{"unit"}, TestDefinitionSha256: strings.Repeat("a", 64)}
	for _, command := range []*linkv1.Command{
		{Action: &linkv1.Command_ListTests{ListTests: &linkv1.ListTests{
			RunId: id, JobId: id, SuiteKey: "unit", Os: "linux", TreeId: tree, SourceBytes: 1, SourceSha256: digest,
			Definition: "{}", ImportSelection: selection, Scope: linkv1.TestScope_TEST_SCOPE_CHANGED, ChangedPathsKnown: true, ChangedPaths: []string{"a"}, MaxParallel: 19,
		}}},
		{Action: &linkv1.Command_RunTestPart{RunTestPart: &linkv1.RunTestPart{
			RunId: id, JobId: id, ListJobId: proto.String(id), SuiteKey: "unit", Os: "linux", TreeId: tree, SourceBytes: 1,
			SourceSha256: digest, Definition: "{}", ImportSelection: selection, Page: 1, Pages: 2, Items: []string{"a"}, TestBudgetMilliseconds: 5,
			Exceptions: []*linkv1.TestBudgetException{{Item: "a", BudgetMilliseconds: 6}}, SoloRerun: true, MaxParallel: 19,
		}}},
		{Action: &linkv1.Command_StopTestJob{StopTestJob: &linkv1.StopTestJob{JobId: id}}},
	} {
		message := command.ProtoReflect()
		action := message.WhichOneof(message.Descriptor().Oneofs().ByName("action"))
		body := message.Get(action).Message()
		for i := range body.Descriptor().Fields().Len() {
			if field := body.Descriptor().Fields().Get(i); !body.Has(field) {
				t.Errorf("Give %s.%s a value here, so that this test can see it lost.", action.Name(), field.Name())
			}
		}
		_, rebuilt, ok := testCommandAction(command)
		if !ok {
			t.Fatalf("The server refused %s.", action.Name())
		}
		if !proto.Equal(command, rebuilt) {
			got := rebuilt.ProtoReflect().Get(action).Message()
			body.Range(func(field protoreflect.FieldDescriptor, _ protoreflect.Value) bool {
				if !got.Has(field) {
					t.Errorf("%s lost %s.", action.Name(), field.Name())
				}
				return true
			})
			t.Errorf("%s changed on its way to the runner.", action.Name())
		}
	}
}

func TestBasePackCommand(t *testing.T) {
	t.Parallel()
	base := strings.Repeat("c", 40)
	pack := &linkv1.PackTestSource{RunId: "01890abc-0000-7000-8000-000000000001", ResolvedPath: "/checkout", Branch: "work", Commit: base}
	command := &linkv1.Command{Action: &linkv1.Command_PackTestSource{PackTestSource: pack}}
	for _, tc := range []struct {
		commit, target string
		valid          bool
	}{{base, "", true}, {"", "main", true}, {base, "main", false}, {"branch", "", false}} {
		pack.Commit, pack.MergeTarget = tc.commit, tc.target
		_, clean, ok := testCommandAction(command)
		if ok != tc.valid || (ok && !proto.Equal(clean, command)) {
			t.Fatalf("pack %v gave %v, %t", pack, clean, ok)
		}
	}
	if ValidTestSource(&linkv1.TestSource{TreeId: base, BaseCommit: "main"}) {
		t.Fatal("accepted an unpinned base")
	}
}
