package runner

import (
	"context"
	"crypto/sha256"
	"os"
	"path/filepath"
	"testing"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

func TestStartAccountGuardRefusal(t *testing.T) {
	t.Parallel()
	root := claimTestRoot(t)
	program := filepath.Join(root, "adapter")
	companion := filepath.Join(root, adapterCompanionName)
	content := []byte("fixture")
	for _, path := range []string{program, companion} {
		if err := os.WriteFile(path, content, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chmod(program, 0o770); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(content)
	launch := adapterLaunch{Program: program, Members: map[string][32]byte{program: sum, companion: sum}}
	r := &Runner{opts: Options{
		StateDir: root, Filter: fixtureFilter(),
		Launch: func(context.Context, string, *linkv1.StartAgent) (adapterLaunch, error) { return launch, nil },
		StartGuard: func(_ context.Context, spec guardSpec) (*guardProcess, error) {
			members, err := openGuardLaunchMembers(spec.Launch)
			closeGuardLaunchMembers(members)
			return nil, err
		},
	}}
	current := &lead{id: "fixture-start"}
	request := &linkv1.StartAgent{Harness: "claude", AccountId: proto.String("bound-account")}
	if reason := r.checkStartAccount(t.Context(), current, request); reason != reasonOther {
		t.Fatalf("The guard refusal was reported as %v, want OTHER.", reason)
	}
	const cause = "An adapter file is group-writable or world-writable."
	if current.accountRefusal != cause {
		t.Fatalf("The start diagnostic was %q.", current.accountRefusal)
	}

	d := describer{harness: "claude", stateDir: root, filter: r.opts.Filter, start: r.opts.StartGuard,
		resolve: func(context.Context, bool) (adapterLaunch, error) { return launch, nil }}
	report, err := d.Describe(t.Context(), "describe", &linkv1.DescribeHarness{Harness: "claude"})
	if err != nil || report.GetFailure() != linkv1.HarnessDescriptionFailure_HARNESS_DESCRIPTION_FAILURE_ADAPTER_MISSING ||
		report.GetAdapterRefusal() != cause {
		t.Fatalf("The failed description was %v, %v.", report, err)
	}
}
