package contracts_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	keeperv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/keeper/v1"
	_ "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
)

// stageOneFiles pairs each file that stage 1 added outside the link with its description file.
// The link's new names are in link-stage-1.txt, which TestEveryLinkNameIsDescribed reads.
var stageOneFiles = [][2]string{
	{"lgtm/keeper/v1/keeper.proto", "keeper"},
	{"lgtm/v1/requests.proto", "requests"},
	{"lgtm/v1/usage.proto", "usage"},
	{"lgtm/v1/work.proto", "work"},
	{"lgtm/v1/connections.proto", "connections"},
}

// TestStageOneMatchesItsDescriptions holds the contract of stage 1 to its description files.
func TestStageOneMatchesItsDescriptions(t *testing.T) {
	t.Parallel()
	matchDescription(t, "testdata/golden/link-stage-1.txt")
	for _, pair := range stageOneFiles {
		t.Run(pair[1], func(t *testing.T) {
			t.Parallel()
			golden := filepath.Join("testdata", "golden", pair[1]+".txt")
			matchDescription(t, golden)
			raw, err := os.ReadFile(golden)
			if err != nil {
				t.Fatal(err)
			}
			named := map[string]int{}
			for _, line := range strings.Split(string(raw), "\n") {
				if m := headerLine.FindStringSubmatch(line); m != nil {
					named[m[2]]++
				}
			}
			file, err := protoregistry.GlobalFiles.FindFileByPath(pair[0])
			if err != nil {
				t.Fatalf("%s has no generated descriptor", pair[0])
			}
			check := func(name protoreflect.FullName) {
				if n := named[string(name)]; n != 1 {
					t.Errorf("%s is named %d times in %s.txt, want exactly 1", name, n, pair[1])
				}
			}
			for i := 0; i < file.Messages().Len(); i++ {
				check(file.Messages().Get(i).FullName())
			}
			for i := 0; i < file.Enums().Len(); i++ {
				check(file.Enums().Get(i).FullName())
			}
			for i := 0; i < file.Services().Len(); i++ {
				methods := file.Services().Get(i).Methods()
				for j := 0; j < methods.Len(); j++ {
					check(methods.Get(j).FullName())
				}
			}
		})
	}
}

// TestStageOneRulesAreWritten applies the link's rule of comments to the files that stage 1 added
// outside the link: every declaration, field and value except a zero value has a comment of at
// least three words above it.
func TestStageOneRulesAreWritten(t *testing.T) {
	t.Parallel()
	for _, pair := range stageOneFiles {
		raw, err := os.ReadFile(filepath.Join("proto", pair[0]))
		if err != nil {
			t.Fatalf("cannot read %s: %v", pair[0], err)
		}
		lines := strings.Split(string(raw), "\n")
		for i, l := range lines {
			line := strings.TrimSpace(l)
			if !isDeclaration(line) || unspecified.MatchString(line) {
				continue
			}
			var block []string
			for j := i - 1; j >= 0; j-- {
				prev := strings.TrimSpace(lines[j])
				if !strings.HasPrefix(prev, "//") {
					break
				}
				block = append(block, strings.TrimPrefix(prev, "//"))
			}
			if words := twoLetters.FindAllString(strings.Join(block, " "), -1); len(words) < 3 {
				t.Errorf("%s:%d has no comment of three words above it: %s", pair[0], i+1, line)
			}
		}
	}
}

// TestKeeperKeepsItsFixedNumbers pins what every version of the keeper protocol keeps: the first
// frame of each side at its number with the version in field 1, and EndNow at its number.
func TestKeeperKeepsItsFixedNumbers(t *testing.T) {
	t.Parallel()
	frame := (&keeperv1.KeeperFrame{}).ProtoReflect().Descriptor().Fields()
	for number, name := range map[protoreflect.FieldNumber]protoreflect.Name{1: "attach", 2: "attached", 3: "end_now"} {
		if f := frame.ByNumber(number); f == nil || f.Name() != name {
			t.Errorf("KeeperFrame field %d must be %s", number, name)
		}
	}
	for _, m := range []protoreflect.MessageDescriptor{
		(&keeperv1.Attach{}).ProtoReflect().Descriptor(),
		(&keeperv1.Attached{}).ProtoReflect().Descriptor(),
	} {
		if f := m.Fields().ByNumber(1); f == nil || f.Name() != "protocol_version" || f.Kind() != protoreflect.Uint32Kind {
			t.Errorf("%s field 1 must be the uint32 protocol_version", m.Name())
		}
	}
}
