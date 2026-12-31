package sandbox

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/workload"
)

// ProbeRole is the role of the runner program that runs the checks inside the sandbox (rule 31).
const ProbeRole = "sandbox-probe"

// probeTimeout bounds each run of the probe when the options give no other bound.
const probeTimeout = 20 * time.Second

// probeOK is the last line that the probe prints when every check inside passed.
const probeOK = "sandbox-probe ok"

// ProbeOptions say how the runner probes its sandbox.
type ProbeOptions struct {
	// StateFolder is the runner's state folder, and Home the owner's home folder.
	StateFolder, Home string
	// RunnerProgram is the runner program, which the probe starts with ProbeRole inside.
	RunnerProgram string
	// SearchPath is the search path inside the probe, as an agent's.
	SearchPath string
	// SystemBubblewrap is the system's bubblewrap. Empty means SystemBubblewrap.
	SystemBubblewrap string
	// Pinned is the pinned bubblewrap of the adapter cache, or empty when it is not installed.
	Pinned string
	// Codex lists the members of the pinned Codex: its program first, then its companions. Empty
	// means that the probe does not check Codex's own sandbox.
	Codex []string
	// Limiter puts the probe into the agents' slice, as a start. Nil means no limits.
	Limiter *Limiter
	// Agents counts the running agents for the limits. It may be nil.
	Agents func() int
	// Timeout bounds each run inside the sandbox. Zero means 20 seconds.
	Timeout time.Duration
	// Pasta is the pasta of the private network on Linux. Empty means SystemPasta (rule 54).
	Pasta string
	// PinnedPasta is the installed fallback, checked against PinnedPastaSHA256 before use.
	PinnedPasta       string
	PinnedPastaSHA256 [32]byte
	// LookupName is the name that the probe of the private network looks up inside, when the
	// machine resolves it outside. Empty means probeLookupName.
	LookupName string
}

// probeLookupName is the name that the probe of the private network looks up (rule 55): a Git host
// that every agent reaches.
const probeLookupName = "github.com"

// probeMu keeps two probes from sharing the probe's folder: one at the start of a run and one of a
// scan of harnesses may come at the same time.
var probeMu sync.Mutex

// Probe checks whether the sandbox works on this machine (rules 30 to 35): it runs the runner
// program in a sandbox with the command line of a start, and the five checks inside. Then it runs
// Codex with the isolation policy for this platform, if installed.
func Probe(ctx context.Context, opts ProbeOptions) Result {
	probeMu.Lock()
	defer probeMu.Unlock()
	result := Result{Kind: platformKind}
	program, ok := chooseProgram(opts)
	if !ok {
		result.State = StateMissing
		return result
	}
	result.Program = program
	version, err := programVersion(ctx, program)
	if err != nil {
		result.State = StateRefused
		return result
	}
	result.Version = version
	if opts.Limiter.Available(ctx) {
		agents := 0
		if opts.Agents != nil {
			agents = opts.Agents()
		}
		if limits, err := opts.Limiter.Start(ctx, agents); err == nil {
			result.Limits = &limits
		} else {
			opts.Limiter = nil
		}
	} else {
		opts.Limiter = nil
	}
	if err := probeChecks(ctx, program, opts); err != nil {
		result.State = StateRefused
		return result
	}
	result.State = StateWorks
	result.PrivateNetwork, result.Pasta = probePrivateNetwork(ctx, program, opts)
	if result.Pasta != "" && result.Pasta == opts.PinnedPasta {
		result.PastaSHA256 = opts.PinnedPastaSHA256
	}
	if len(opts.Codex) > 0 && platformKind == KindSeatbelt {
		result.CodexExternalSandbox = probeExternalCodex(ctx, program, opts)
	} else if len(opts.Codex) > 0 && probeNested(ctx, program, opts, opts.Codex, []string{"sandbox", "--", "true"}) == nil {
		result.Nested = append(result.Nested, "codex")
	}
	return result
}

// probeArgs are the arguments of the probe inside the sandbox.
type probeArgs struct {
	// Planted is a file that the probe planted in the owner's home folder.
	Planted string
	// Agent is the agent's folder of the probe.
	Agent string
	// Beside is a path beside the agent's folder. The probe writes it, and the runner checks
	// outside that the write did not reach the machine.
	Beside string
	// TempPlanted is the name of a file that the probe planted in the machine's /tmp.
	TempPlanted string
	// TempAllowed are the names in /tmp that the rows of the plan made as their mount points.
	TempAllowed []string
	// Loopback is a port on the machine's loopback that the runner opened outside. A connection
	// to it must fail inside a private network (rule 55). Empty skips the check.
	Loopback string
	// Lookup is a name that must resolve inside a private network (rule 55). Empty skips it.
	Lookup string
}

func (a probeArgs) list() []string {
	list := []string{"-planted", a.Planted, "-agent", a.Agent, "-beside", a.Beside,
		"-temp-planted", a.TempPlanted, "-temp-allowed", strings.Join(a.TempAllowed, "/")}
	if a.Loopback != "" {
		list = append(list, "-loopback", a.Loopback)
	}
	if a.Lookup != "" {
		list = append(list, "-lookup", a.Lookup)
	}
	return list
}

// ProbeMain runs the checks inside the sandbox. The runner program calls it for ProbeRole.
func ProbeMain(args []string) int {
	flags := flag.NewFlagSet(ProbeRole, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	var a probeArgs
	var allowed string
	flags.StringVar(&a.Planted, "planted", "", "")
	flags.StringVar(&a.Agent, "agent", "", "")
	flags.StringVar(&a.Beside, "beside", "", "")
	flags.StringVar(&a.TempPlanted, "temp-planted", "", "")
	flags.StringVar(&allowed, "temp-allowed", "", "")
	flags.StringVar(&a.Loopback, "loopback", "", "")
	flags.StringVar(&a.Lookup, "lookup", "", "")
	if flags.Parse(args) != nil || a.Planted == "" || a.Agent == "" || a.Beside == "" || a.TempPlanted == "" {
		fmt.Println("sandbox-probe: wrong arguments")
		return 2
	}
	if allowed != "" {
		a.TempAllowed = strings.Split(allowed, "/")
	}
	if err := probeInside(a); err != nil {
		fmt.Println("sandbox-probe:", err)
		return 1
	}
	fmt.Println(probeOK)
	return 0
}

// probeInside runs the five checks of rule 32 from inside the sandbox.
func probeInside(a probeArgs) error {
	// Seatbelt hides a path by refusing it, so on macOS a refusal hides the file too.
	if _, err := os.Lstat(a.Planted); !errors.Is(err, os.ErrNotExist) &&
		!(platformKind == KindSeatbelt && errors.Is(err, os.ErrPermission)) {
		return errors.New("the planted file in the home folder is visible")
	}
	written := filepath.Join(a.Agent, fmt.Sprintf(".sandbox-probe-%d", os.Getpid()))
	if err := os.WriteFile(written, []byte("probe"), 0o600); err != nil {
		return fmt.Errorf("a write to the agent's folder failed: %w", err)
	}
	data, err := os.ReadFile(written)
	_ = os.Remove(written)
	if err != nil || string(data) != "probe" {
		return errors.New("a write to the agent's folder did not read back")
	}
	// A write beside the agent's folder either fails here, or lands in the agent home. The runner
	// checks outside that it did not reach the machine.
	_ = os.WriteFile(a.Beside, []byte("probe"), 0o600)
	// macOS has no private /tmp, so there the start's own temporary folder is the one that is empty
	// (rule 43).
	temp := "/tmp"
	if platformKind == KindSeatbelt {
		temp = os.Getenv("TMPDIR")
	}
	entries, err := os.ReadDir(temp)
	if err != nil {
		return fmt.Errorf("%s is unreadable: %w", temp, err)
	}
	allowed := map[string]bool{}
	for _, name := range a.TempAllowed {
		allowed[name] = true
	}
	for _, entry := range entries {
		if !allowed[entry.Name()] || entry.Name() == a.TempPlanted {
			return errors.New(temp + " is not empty: " + entry.Name())
		}
	}
	if err := checkProcesses(); err != nil {
		return err
	}
	return checkNetworkInside(a.Loopback, a.Lookup)
}

// checkNetworkInside runs the two checks of the private network from inside the sandbox (rules 55
// and 58): no connection reaches the machine's loopback port, neither at the loopback address nor
// through the gateway address, and the name resolves.
func checkNetworkInside(loopback, lookup string) error {
	if loopback != "" {
		_, port, err := net.SplitHostPort(loopback)
		if err != nil {
			return errors.New("a wrong loopback port")
		}
		for _, host := range append([]string{"127.0.0.1"}, gatewayAddresses()...) {
			conn, err := net.DialTimeout("tcp", net.JoinHostPort(host, port), 2*time.Second)
			if err == nil {
				conn.Close()
				return errors.New("a loopback service of the machine is reachable through " + host)
			}
		}
	}
	if lookup != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, err := net.DefaultResolver.LookupHost(ctx, lookup); err != nil {
			return fmt.Errorf("a name lookup failed: %w", err)
		}
	}
	return nil
}

// runNetworkProbe runs the probe in a sandbox whose plan private changes, with a port that the
// runner opened on the machine's loopback, and the lookup of a name that resolves outside. It
// passes when every check inside passed.
func runNetworkProbe(ctx context.Context, program string, opts ProbeOptions, private func(*Plan) error) error {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	defer listener.Close()
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			conn.Close()
		}
	}()
	lookup := opts.LookupName
	if lookup == "" {
		lookup = probeLookupName
	}
	// A machine that cannot resolve the name outside cannot resolve it inside either, so the probe
	// checks the lookup only where it means something.
	lookupCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	if _, err := net.DefaultResolver.LookupHost(lookupCtx, lookup); err != nil {
		lookup = ""
	}
	cancel()

	nonce, err := probeNonce()
	if err != nil {
		return err
	}
	agent := ProbeFolder(opts.StateFolder)
	if err := emptyFolder(agent); err != nil {
		return err
	}
	defer emptyFolder(agent)
	planted := filepath.Join(opts.Home, ".lgtm-sandbox-probe-"+nonce)
	if err := os.WriteFile(planted, []byte("planted"), 0o600); err != nil {
		return err
	}
	defer os.Remove(planted)
	beside := agent + "-beside-" + nonce
	defer removeBeside(beside)
	startID := "sandbox-probe-network-" + nonce
	defer RemoveTempFolder(opts.StateFolder, startID)
	plan, err := NewPlan(Spec{
		StateFolder: opts.StateFolder, Home: opts.Home, StartID: startID, AgentFolder: agent,
		SearchPath: opts.SearchPath, RunnerProgram: opts.RunnerProgram,
	})
	if err != nil {
		return err
	}
	defer plan.Close()
	if private != nil {
		if err := private(plan); err != nil {
			return err
		}
	}
	args := probeArgs{Planted: planted, Agent: agent, Beside: beside, TempPlanted: ".lgtm-sandbox-probe-" + nonce,
		TempAllowed: tempMountPoints(plan), Loopback: listener.Addr().String(), Lookup: lookup}
	out, err := runInSandbox(ctx, program, plan, opts, append([]string{opts.RunnerProgram, ProbeRole}, args.list()...))
	if err != nil {
		return err
	}
	if lines := strings.Split(strings.TrimSpace(string(out)), "\n"); lines[len(lines)-1] != probeOK {
		return errors.New("the probe of the network did not pass: " + strings.TrimSpace(string(out)))
	}
	return nil
}

// probeChecks runs the probe in a sandbox and checks outside that the write beside the agent's
// folder did not reach the machine. It leaves nothing behind.
func probeChecks(ctx context.Context, program string, opts ProbeOptions) error {
	nonce, err := probeNonce()
	if err != nil {
		return err
	}
	agent := ProbeFolder(opts.StateFolder)
	if err := emptyFolder(agent); err != nil {
		return err
	}
	defer emptyFolder(agent)
	planted := filepath.Join(opts.Home, ".lgtm-sandbox-probe-"+nonce)
	if err := os.WriteFile(planted, []byte("planted"), 0o600); err != nil {
		return err
	}
	defer os.Remove(planted)
	tempName := ".lgtm-sandbox-probe-" + nonce
	if os.WriteFile(filepath.Join("/tmp", tempName), []byte("planted"), 0o600) == nil {
		defer os.Remove(filepath.Join("/tmp", tempName))
	}
	beside := agent + "-beside-" + nonce
	defer removeBeside(beside)

	startID := "sandbox-probe-" + nonce
	defer RemoveTempFolder(opts.StateFolder, startID)
	plan, err := NewPlan(Spec{
		StateFolder: opts.StateFolder, Home: opts.Home, StartID: startID, AgentFolder: agent,
		SearchPath: opts.SearchPath, RunnerProgram: opts.RunnerProgram,
	})
	if err != nil {
		return err
	}
	defer plan.Close()
	args := probeArgs{Planted: planted, Agent: agent, Beside: beside, TempPlanted: tempName, TempAllowed: tempMountPoints(plan)}
	out, err := runInSandbox(ctx, program, plan, opts, append([]string{opts.RunnerProgram, ProbeRole}, args.list()...))
	if err != nil {
		return err
	}
	if lines := strings.Split(strings.TrimSpace(string(out)), "\n"); lines[len(lines)-1] != probeOK {
		return errors.New("the probe did not pass: " + strings.TrimSpace(string(out)))
	}
	if _, err := os.Lstat(beside); !errors.Is(err, os.ErrNotExist) {
		return errors.New("a write beside the agent's folder reached the machine")
	}
	return nil
}

// probeNested runs a harness's own sandbox inside LGTM Studio's (rule 33).
func probeNested(ctx context.Context, program string, opts ProbeOptions, members, args []string) error {
	nonce, err := probeNonce()
	if err != nil {
		return err
	}
	agent := ProbeFolder(opts.StateFolder)
	if err := emptyFolder(agent); err != nil {
		return err
	}
	defer emptyFolder(agent)
	startID := "sandbox-probe-nested-" + nonce
	home, err := os.MkdirTemp(agent, "codex-")
	if err != nil {
		return err
	}
	defer RemoveTempFolder(opts.StateFolder, startID)
	plan, err := NewPlan(Spec{
		StateFolder: opts.StateFolder, Home: opts.Home, StartID: startID, AgentFolder: agent,
		SearchPath: opts.SearchPath, Members: members,
	})
	if err != nil {
		return err
	}
	defer plan.Close()
	plan.Env = append(plan.Env, "CODEX_HOME="+home)
	_, err = runInSandbox(ctx, program, plan, opts, append([]string{members[0]}, args...))
	return err
}

// runInSandbox runs argv in a sandbox of plan and returns its output.
func runInSandbox(ctx context.Context, program string, plan *Plan, opts ProbeOptions, argv []string) ([]byte, error) {
	command, err := wrapCommand(program, plan, argv)
	if err != nil {
		return nil, err
	}
	env := []string{"HOME=" + opts.Home, "LANG=C.UTF-8"}
	searchPath := opts.SearchPath
	if searchPath == "" {
		searchPath = "/usr/bin:/bin"
	}
	env = append(env, "PATH="+searchPath)
	env = append(env, plan.Env...)
	if opts.Limiter != nil {
		command = opts.Limiter.Wrap(command)
		// systemd-run reaches the user's manager through these. The scope removes them inside.
		for _, name := range []string{"XDG_RUNTIME_DIR", "DBUS_SESSION_BUS_ADDRESS"} {
			if value, ok := os.LookupEnv(name); ok {
				env = append(env, name+"="+value)
			}
		}
	}
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = probeTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, command.Path, command.Args[1:]...)
	cmd.Args[0] = command.Args[0]
	cmd.ExtraFiles = command.ExtraFiles
	cmd.Env = env
	cmd.Dir = "/"
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	cmd.WaitDelay = time.Second
	if err := workload.Start(cmd); err != nil {
		return nil, err
	}
	joined := plan.JoinNetwork()
	// The sandbox holds its own ends of the private network's pipes now.
	plan.Close()
	err = cmd.Wait()
	if joined != nil {
		if joinErr := <-joined; joinErr != nil && err == nil {
			err = joinErr
		}
	}
	return out.Bytes(), err
}

// tempMountPoints lists generated entries in the probe's temporary folder: its private home and
// the names in /tmp that rows of the plan make as their mount points.
func tempMountPoints(plan *Plan) []string {
	seen := map[string]bool{}
	var names []string
	if plan.HomeFolder == filepath.Join(plan.TempFolder, "home") {
		seen["home"] = true
		names = append(names, "home")
	}
	for _, row := range plan.Rows {
		rest, ok := strings.CutPrefix(row.Target, "/tmp/")
		if !ok {
			continue
		}
		name, _, _ := strings.Cut(rest, "/")
		if name != "" && !seen[name] {
			seen[name] = true
			names = append(names, name)
		}
	}
	return names
}

// removeBeside removes the probe's write from the machine if the sandbox did not confine it.
// A working sandbox puts it in the probe's temporary home, removed by RemoveTempFolder.
func removeBeside(beside string) {
	_ = os.Remove(beside)
}

// emptyFolder makes the folder and removes everything inside it.
func emptyFolder(path string) error {
	if err := prepareFolder(path); err != nil {
		return err
	}
	entries, err := os.ReadDir(path)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if err := os.RemoveAll(filepath.Join(path, entry.Name())); err != nil {
			return err
		}
	}
	return nil
}

func probeNonce() (string, error) {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}
