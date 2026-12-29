package sandbox

import (
	"context"
	"crypto/sha256"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// The tests of sprint B of stage 2, part 12: a private network for each agent (rules 52 to 57).

// TestPastaForwardsNothing: pasta joins the namespace of the sandbox's first process with no port
// forwarded in either direction and no address mapped to the machine's loopback (rule 53).
func TestPastaForwardsNothing(t *testing.T) {
	t.Parallel()
	args := PastaArgs(SystemPasta, 4242)
	if args[0] != SystemPasta || args[len(args)-1] != "4242" {
		t.Fatalf("PastaArgs = %v, want pasta first and the process last", args)
	}
	line := strings.Join(args, " ")
	for _, part := range []string{
		"--config-net", "--tcp-ports none", "--udp-ports none", "--tcp-ns none", "--udp-ns none",
		"--no-map-gw", "--dns-forward " + DNSForward,
	} {
		if !strings.Contains(line, part) {
			t.Errorf("pasta's command line lacks %q: %s", part, line)
		}
	}
	for _, part := range []string{"auto", "all", "--map-host-loopback", "--map-guest-addr", "--netns-only", "--no-netns-quit"} {
		if strings.Contains(line, part) {
			t.Errorf("pasta's command line has %q: %s", part, line)
		}
	}
}

// TestBubblewrapCommandWithPrivateNetwork: a plan with a private network unshares the network and
// hands bubblewrap the two descriptors of the join after the plan's own (rule 52). The sandbox
// shows the resolver file of the private network over the machine's.
func TestBubblewrapCommandWithPrivateNetwork(t *testing.T) {
	t.Parallel()
	l := newLayout(t)
	plan, err := NewPlan(l.spec)
	if err != nil {
		t.Fatalf("NewPlan: %v", err)
	}
	defer plan.Close()
	// A root-owned program in a folder of the system stands in for pasta: the command line never
	// runs it.
	if err := plan.UsePrivateNetwork("/usr/bin/true"); err != nil {
		t.Skipf("no root-owned stand-in for pasta: %v", err)
	}
	if !plan.PrivateNetwork() {
		t.Fatal("PrivateNetwork = false after UsePrivateNetwork")
	}
	descriptors := 0
	for _, row := range plan.Rows {
		if row.Kind == RowBindFD || row.Kind == RowData {
			descriptors++
		}
	}
	cmd, err := BubblewrapCommand("/usr/bin/bwrap", plan, []string{"/adapter"})
	if err != nil {
		t.Fatalf("BubblewrapCommand: %v", err)
	}
	args := cmd.Args[:slices.Index(cmd.Args, "--")]
	checkRootLast(t, cmd)
	if !slices.Contains(args, "--unshare-net") {
		t.Errorf("command line lacks --unshare-net: %v", args)
	}
	info, block := slices.Index(args, "--info-fd"), slices.Index(args, "--block-fd")
	if info < 0 || block < 0 || args[info+1] != strconv.Itoa(3+descriptors) || args[block+1] != strconv.Itoa(4+descriptors) {
		t.Errorf("the descriptors of the join are not %d and %d: %v", 3+descriptors, 4+descriptors, args)
	}
	if len(cmd.ExtraFiles) != descriptors+2 {
		t.Errorf("ExtraFiles = %d, want %d", len(cmd.ExtraFiles), descriptors+2)
	}
	row, ok := rowAt(plan, resolvedTarget("/etc/resolv.conf"))
	if !ok || row.Writable || row.Source != filepath.Join(Folder(l.state), resolvConfName) {
		t.Errorf("the resolver row is %+v, %v; want the sandbox's file, read-only", row, ok)
	}
	if data, err := os.ReadFile(row.Source); err != nil || !strings.Contains(string(data), "nameserver") {
		t.Errorf("the resolver file holds %q, %v", data, err)
	}

	// A plan without a private network shares the machine's network (rules 24 and 57).
	shared, err := NewPlan(l.spec)
	if err != nil {
		t.Fatal(err)
	}
	defer shared.Close()
	cmd, err = BubblewrapCommand("/usr/bin/bwrap", shared, []string{"/adapter"})
	if err != nil {
		t.Fatal(err)
	}
	for _, flag := range []string{"--unshare-net", "--info-fd", "--block-fd"} {
		if slices.Contains(cmd.Args, flag) {
			t.Errorf("a shared network has %s", flag)
		}
	}
}

// TestUsePrivateNetworkRefusesAnUntrustedPasta: a pasta that the owner's user can change is not
// used (rule 54), and the plan stays on the machine's network.
func TestUsePrivateNetworkRefusesAnUntrustedPasta(t *testing.T) {
	t.Parallel()
	l := newLayout(t)
	plan, err := NewPlan(l.spec)
	if err != nil {
		t.Fatal(err)
	}
	defer plan.Close()
	untrusted := fakeProgram(t, "exit 0")
	if err := plan.UsePrivateNetwork(untrusted); err == nil {
		t.Error("UsePrivateNetwork took a pasta that the user owns")
	}
	if err := plan.UsePrivateNetwork(filepath.Join(t.TempDir(), "pasta")); err == nil {
		t.Error("UsePrivateNetwork took a pasta that does not exist")
	}
	if plan.PrivateNetwork() {
		t.Error("the plan has a private network after a refusal")
	}
}

// TestResolvConf: a loopback resolver of the machine is unreachable from the private network, so
// the sandbox's file names DNSForward instead, which pasta maps to it. Other lines stay.
func TestResolvConf(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct{ host, want string }{
		"a loopback resolver": {
			"# stub\nnameserver 127.0.0.53\noptions edns0 trust-ad\nsearch lan\n",
			"# stub\nnameserver " + DNSForward + "\noptions edns0 trust-ad\nsearch lan\n",
		},
		"two loopback resolvers": {
			"nameserver 127.0.0.1\nnameserver ::1\n",
			"nameserver " + DNSForward + "\n",
		},
		"a resolver of the network": {
			"search local\nnameserver 1.1.1.1\nnameserver 127.0.0.1\n",
			"search local\nnameserver 1.1.1.1\nnameserver " + DNSForward + "\n",
		},
		"no file": {"", "nameserver " + DNSForward + "\n"},
	} {
		if got := string(ResolvConf([]byte(tc.host))); got != tc.want {
			t.Errorf("%s: ResolvConf = %q, want %q", name, got, tc.want)
		}
	}
}

// TestPrivateNetworkInFacts: the probe's state of the private network reaches Facts.isolation.
func TestPrivateNetworkInFacts(t *testing.T) {
	t.Parallel()
	for state, want := range map[State]linkv1.IsolationState{
		StateWorks:   linkv1.IsolationState_ISOLATION_STATE_WORKS,
		StateMissing: linkv1.IsolationState_ISOLATION_STATE_MISSING,
		StateRefused: linkv1.IsolationState_ISOLATION_STATE_REFUSED,
		StateUnknown: linkv1.IsolationState_ISOLATION_STATE_UNSPECIFIED,
	} {
		result := Result{Kind: KindBubblewrap, State: StateWorks, PrivateNetwork: state}
		if got := result.Proto().GetPrivateNetwork(); got != want {
			t.Errorf("PrivateNetwork %v reports %v, want %v", state, got, want)
		}
	}
}

// testPasta returns the system's pasta, or skips the test.
func testPasta(t *testing.T) string {
	t.Helper()
	pasta, ok := ChoosePasta("")
	if !ok {
		t.Skip("no trusted pasta at " + SystemPasta)
	}
	return pasta
}

// pastaProcesses lists the processes of pasta that run now.
func pastaProcesses() map[string]bool {
	found := map[string]bool{}
	entries, _ := os.ReadDir("/proc")
	for _, entry := range entries {
		if _, err := strconv.Atoi(entry.Name()); err != nil {
			continue
		}
		if comm, err := os.ReadFile("/proc/" + entry.Name() + "/comm"); err == nil && strings.TrimSpace(string(comm)) == "pasta" {
			found[entry.Name()] = true
		}
	}
	return found
}

// TestProbeOfThePrivateNetwork runs the probe in a real bubblewrap with the system's pasta: the
// loopback port that the probe opened outside is unreachable, a name lookup works where the machine
// resolves names, and pasta ends with the sandbox (rules 53, 55 and 56).
func TestProbeOfThePrivateNetwork(t *testing.T) {
	// Serial. Bubblewrap discovery reads the account's shared adapter cache.
	program := testBubblewrap(t)
	pasta := testPasta(t)
	before := pastaProcesses()
	opts := probeLayout(t, program)
	result := Probe(context.Background(), opts)
	if result.State != StateWorks || result.PrivateNetwork != StateWorks || result.Pasta != pasta {
		t.Fatalf("Probe = %+v, want Works with a private network through %s", result, pasta)
	}
	if left := leftovers(t, opts); len(left) != 0 {
		t.Errorf("the probe left %v", left)
	}
	// Pasta ends when the sandbox's first process is gone.
	deadline := time.Now().Add(5 * time.Second)
	for {
		var left []string
		for pid := range pastaProcesses() {
			if !before[pid] {
				left = append(left, pid)
			}
		}
		if len(left) == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("pasta outlived the probe: %v", left)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// TestProbeOfThePrivateNetworkWithoutPasta: a machine without pasta reports the private network
// Missing and keeps a working sandbox, whose starts share the machine's network (rule 57).
func TestProbeOfThePrivateNetworkWithoutPasta(t *testing.T) {
	// Serial. Bubblewrap discovery reads the account's shared adapter cache.
	opts := probeLayout(t, testBubblewrap(t))
	opts.Pasta = filepath.Join(t.TempDir(), "pasta")
	result := Probe(context.Background(), opts)
	if result.State != StateWorks || result.PrivateNetwork != StateMissing || result.Pasta != "" {
		t.Errorf("Probe = %+v, want Works with the private network Missing", result)
	}
}

// TestProbeOfThePrivateNetworkRefusesALeak: a pasta that maps the gateway to the machine's loopback
// lets the probe reach its port, and a pasta that fails ends the sandbox; both are Refused, and the
// sandbox itself still works (rule 56).
func TestProbeOfThePrivateNetworkRefusesALeak(t *testing.T) {
	// Serial. This case changes the shared pastaArgs setting.
	program := testBubblewrap(t)
	testPasta(t)
	for name, tc := range map[string]struct {
		args         func(string, int) []string
		needsGateway bool
	}{
		"maps the gateway to the loopback": {func(pasta string, pid int) []string {
			return []string{pasta, "--quiet", "--config-net", "-t", "none", "-u", "none", strconv.Itoa(pid)}
		}, true},
		"fails": {func(string, int) []string { return []string{"/bin/false"} }, false},
	} {
		t.Run(name, func(t *testing.T) {
			// Serial. This case changes the shared pastaArgs setting.
			if tc.needsGateway && len(gatewayAddresses()) == 0 {
				t.Skip("the machine has no default gateway to map")
			}
			saved := pastaArgs
			pastaArgs = tc.args
			defer func() { pastaArgs = saved }()
			opts := probeLayout(t, program)
			opts.Timeout = 10 * time.Second
			result := Probe(context.Background(), opts)
			if result.State != StateWorks || result.PrivateNetwork != StateRefused || result.Pasta != "" {
				t.Errorf("Probe = %+v, want Works with the private network Refused", result)
			}
		})
	}
}

// A cache copy needs its pinned digest, rather than system ownership.
func TestPinnedPastaRequiresItsDigest(t *testing.T) {
	t.Parallel()
	data := []byte("#!/bin/sh\nexit 0\n")
	path := filepath.Join(t.TempDir(), "pasta")
	if err := os.WriteFile(path, data, 0o500); err != nil {
		t.Fatal(err)
	}
	l := newLayout(t)
	plan, err := NewPlan(l.spec)
	if err != nil {
		t.Fatal(err)
	}
	defer plan.Close()
	wrong := sha256.Sum256([]byte("changed"))
	if err := plan.UsePinnedPrivateNetwork(path, wrong); err == nil {
		t.Fatal("accepted an incorrect digest")
	}
	if plan.PrivateNetwork() {
		t.Fatal("a refused pin changed the plan")
	}
	if err := plan.UsePinnedPrivateNetwork(path, sha256.Sum256(data)); err != nil {
		t.Fatal(err)
	}
}

// The production probe accepts an installed copy without trusting arbitrary user programs.
func TestProbeOfThePrivateNetworkWithPinnedPasta(t *testing.T) {
	// Serial. This case changes the shared pastaArgs setting.
	source := os.Getenv("LGTM_TEST_PASTA")
	if source == "" {
		source = testPasta(t)
	}
	data, err := os.ReadFile(source)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "pasta")
	if err := os.WriteFile(path, data, 0o500); err != nil {
		t.Fatal(err)
	}
	opts := probeLayout(t, testBubblewrap(t))
	opts.Pasta = filepath.Join(t.TempDir(), "no-system-pasta")
	opts.PinnedPasta = path
	opts.PinnedPastaSHA256 = sha256.Sum256(data)
	result := Probe(t.Context(), opts)
	if result.State != StateWorks || result.PrivateNetwork != StateWorks || result.Pasta != path || result.PastaSHA256 != opts.PinnedPastaSHA256 {
		saved := pastaArgs
		defer func() { pastaArgs = saved }()
		stderr := filepath.Join(t.TempDir(), "pasta-stderr")
		pastaArgs = func(pasta string, pid int) []string {
			return append([]string{"/bin/sh", "-c", `output=$1; shift; exec "$@" 2> "$output"`, "pasta-debug", stderr}, PastaArgs(pasta, pid)...)
		}
		err := runNetworkProbe(t.Context(), opts.Pinned, opts, func(plan *Plan) error {
			return plan.UsePinnedPrivateNetwork(opts.PinnedPasta, opts.PinnedPastaSHA256)
		})
		output, _ := os.ReadFile(stderr)
		t.Fatalf("Probe = %+v, want the working pinned pasta; network check: %v; pasta: %s", result, err, output)
	}
	opts.PinnedPastaSHA256[0] ^= 1
	if got := Probe(t.Context(), opts); got.PrivateNetwork != StateRefused {
		t.Fatalf("changed digest: %+v", got)
	}
}

func TestProbePrefersSystemPasta(t *testing.T) {
	// Serial. Bubblewrap discovery reads the account's shared adapter cache.
	opts := probeLayout(t, testBubblewrap(t))
	opts.Pasta = testPasta(t)
	// A working trusted system program wins even when a cached candidate is unusable.
	opts.PinnedPasta = filepath.Join(t.TempDir(), "missing-cache-pasta")
	opts.PinnedPastaSHA256 = sha256.Sum256([]byte("not installed"))
	result := Probe(t.Context(), opts)
	if result.State != StateWorks || result.PrivateNetwork != StateWorks || result.Pasta != opts.Pasta || result.PastaSHA256 != ([32]byte{}) {
		t.Fatalf("Probe = %+v, want the working system pasta", result)
	}
}
