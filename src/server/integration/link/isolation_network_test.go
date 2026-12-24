package linktest

import (
	"bufio"
	"fmt"
	"math/rand/v2"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// Check I10 of the isolation of agents (stage 2, part 12, sprint B), in
// docs/specs/2026-12-02-isolation-of-agents-design.md, "How part 12 is proven done". The real
// server and runner run every agent in a real bubblewrap with the system's pasta joined to its own
// network namespace (rules 52 to 57).
//
// The browser half, the row "Private network" on the Machines page, is the website item's spec
// src/client/ui/e2e/isolation-network.spec.ts. This check reads the same value from the server's
// watch of machines, which the Machines page shows.

// isolationSystemPasta is preferred over a pinned cache copy (rule 54).
const isolationSystemPasta = "/usr/bin/pasta"

// I10. The test opens a server on the machine's loopback, and a scripted agent's connection to it
// fails. A second agent's server is unreachable from the first. A fetch of a server on another
// address of the machine returns. The server shows the private network as "Works". A runner whose
// pasta is removed shows "Missing", and its agents still start, on the shared network of rule 24.
//
// The check restarts the runner once and starts three agents, so it takes longer than 20 seconds.
func TestIsolationPrivateNetwork(t *testing.T) {
	t.Parallel()
	const goalA, goalB = "isolation network first goal", "isolation network second goal"
	program := isolationBubblewrap(t)
	if !isolationRootProgram(isolationSystemPasta) {
		t.Skip("The private network needs pasta at " + isolationSystemPasta + ", owned by root.")
	}
	other := isolationOtherAddress(t)
	token := isolationToken(t)
	answer := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = fmt.Fprint(w, token) })
	loopback := httptest.NewServer(answer)
	t.Cleanup(loopback.Close)
	machine := isolationServerOn(t, other, answer)

	// The second agent serves a file from its own folder on a port of its own network.
	port := strconv.Itoa(20000 + rand.IntN(10000))
	served := token + ".txt"
	serve := "/usr/bin/python3 -m http.server " + port + " --bind 0.0.0.0 >/dev/null 2>&1 &\n" +
		"for attempt in $(/usr/bin/seq 100); do\n" +
		"  /usr/bin/curl -sf http://127.0.0.1:" + port + "/" + served + " && exit 0\n" +
		"  /bin/sleep 0.1\n" +
		"done\nexit 1\n"
	if !isolationRootProgram("/usr/bin/python3") || !isolationRootProgram("/usr/bin/curl") {
		t.Skip("The second agent's server needs /usr/bin/python3 and /usr/bin/curl.")
	}

	f := newIsolationFixture(t, program)
	f.plan = func(id string, start *linkv1.StartAgent, again bool) isolationConfig {
		switch goal := f.goalOf(start); {
		case goal == goalB && !again:
			return f.config(id, start, []isolationAction{
				isoChecks("served", isoWrite(served, token), isoRun("/bin/sh", "-c", serve)),
				isoText("the second agent serves"),
			})
		case goal == goalA && !again:
			return f.config(id, start, []isolationAction{
				isoChecks("reached",
					isolationCheck{Op: "fetch", Path: loopback.URL},
					isolationCheck{Op: "fetch", Path: machine.URL},
					isolationCheck{Op: "fetch", Path: "http://127.0.0.1:" + port + "/" + served},
					isolationCheck{Op: "fetch", Path: "http://" + net.JoinHostPort(other, port) + "/" + served}),
				isoText("the first agent reached out"),
			})
		case goal == goalA:
			return f.config(id, start, []isolationAction{
				isoChecks("shared", isolationCheck{Op: "fetch", Path: loopback.URL}),
				isoText("the first agent reached out again"),
			})
		}
		return f.config(id, start)
	}

	probed := f.isolation(t, "a working private network of the machine", func(i *webv1.RunnerIsolation) bool {
		return i.GetState() == webv1.RunnerIsolationState_RUNNER_ISOLATION_STATE_WORKS &&
			i.GetPrivateNetwork() != webv1.RunnerIsolationState_RUNNER_ISOLATION_STATE_UNSPECIFIED
	})
	if probed.GetPrivateNetwork() != webv1.RunnerIsolationState_RUNNER_ISOLATION_STATE_WORKS {
		t.Fatalf("The machine's private network shows %s, want Works with the system's pasta.", probed.GetPrivateNetwork())
	}

	leadB, startB, _ := f.leadOn(t, f.repositoryID, goalB)
	servedOutcomes := f.outcomes(t, startB, "served")
	requireOutcomes(t, servedOutcomes, "", "")
	if servedOutcomes[1].Text != token {
		t.Fatalf("The second agent's own server answered %q, want its file.", servedOutcomes[1].Text)
	}

	leadA, startA, _ := f.leadOn(t, f.homeID, goalA)
	reached := f.outcomes(t, startA, "reached")
	if len(reached) != 4 {
		t.Fatalf("The stand-in wrote %d outcomes, want 4.", len(reached))
	}
	for index, what := range map[int]string{
		0: "the test's server on the machine's loopback",
		2: "the second agent's server at the loopback address",
		3: "the second agent's server at another address of the machine",
	} {
		if reached[index].OK || strings.Contains(reached[index].Text, token) {
			t.Errorf("The first agent reached %s (%s), want the connection to fail.", what, reached[index].Path)
		} else {
			t.Logf("The first agent's fetch of %s failed with %q.", what, reached[index].Error)
		}
	}
	requireOutcome(t, reached[1], "")
	if reached[1].Text != token {
		t.Errorf("The first agent's fetch of the server on %s returned %q, want its answer.", other, reached[1].Text)
	}

	for _, lead := range []string{leadA, leadB} {
		f.log.wait(t, sprintSixWait, "the agent to finish its turn", lead, sprintFiveIdle)
		f.stopAndWait(t, lead)
	}

	// A runner whose pasta is removed probes "Missing" and runs its agents on the shared network.
	f.run.stop(t)
	f.opts.Runner.Pasta = filepath.Join(t.TempDir(), "pasta")
	f.run = startRunner(t, f.opts)
	f.leg = f.nextWelcomed(t, "the stream of the runner without pasta")
	waitForClient(t, f.page, f.id, webv1.RunnerState_RUNNER_STATE_ONLINE)
	missing := f.isolation(t, "the private network of the machine without pasta", func(i *webv1.RunnerIsolation) bool {
		return i.GetPrivateNetwork() == webv1.RunnerIsolationState_RUNNER_ISOLATION_STATE_MISSING
	})
	if missing.GetState() != webv1.RunnerIsolationState_RUNNER_ISOLATION_STATE_WORKS {
		t.Fatalf("The machine without pasta shows its isolation as %s, want Works.", missing.GetState())
	}
	text := "isolation network resume"
	// The restarted machine checks its running agents before the server accepts a start.
	waitFor(t, sprintSixWait, "the restarted machine to accept the resume", func() bool {
		_, err := f.resume(t, leadA, &text)
		if connect.CodeOf(err) == connect.CodeUnavailable {
			return false
		}
		if err != nil {
			t.Fatalf("The resume of the first agent on the machine without pasta was refused (%s).", connect.CodeOf(err))
		}
		return true
	})
	shared := f.outcomes(t, f.nextStart(t, leadA, 1), "shared")
	requireOutcomes(t, shared, "")
	if shared[0].Text != token {
		t.Errorf("On the shared network, the agent's fetch of the loopback server returned %q, want its answer.", shared[0].Text)
	}
	f.log.wait(t, sprintSixWait, "the resumed agent to finish its turn", leadA, sprintFiveIdle)
}

// isolationRootProgram reports whether a program exists and belongs to root.
func isolationRootProgram(path string) bool {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	owner, ok := info.Sys().(*syscall.Stat_t)
	return ok && owner.Uid == 0
}

// isolationOtherAddress returns an IPv4 address of the machine that an agent's private network
// reaches: not a loopback address, and not on an interface of a default route, because pasta
// gives the sandbox a copy of that interface's address, which then names the sandbox itself.
func isolationOtherAddress(t *testing.T) string {
	t.Helper()
	routed := map[string]bool{}
	if file, err := os.Open("/proc/net/route"); err == nil {
		scanner := bufio.NewScanner(file)
		for scanner.Scan() {
			fields := strings.Fields(scanner.Text())
			if len(fields) > 1 && fields[1] == "00000000" {
				routed[fields[0]] = true
			}
		}
		_ = file.Close()
	}
	interfaces, _ := net.Interfaces()
	for _, face := range interfaces {
		if routed[face.Name] || face.Flags&net.FlagUp == 0 || face.Flags&net.FlagLoopback != 0 {
			continue
		}
		addresses, _ := face.Addrs()
		for _, address := range addresses {
			if network, ok := address.(*net.IPNet); ok && network.IP.To4() != nil && !network.IP.IsLoopback() {
				return network.IP.String()
			}
		}
	}
	t.Skip("The machine has no IPv4 address outside the loopback and the default route's interface.")
	return ""
}

// isolationServerOn starts a test server on a port of the given address.
func isolationServerOn(t *testing.T, address string, handler http.Handler) *httptest.Server {
	t.Helper()
	listener, err := net.Listen("tcp", net.JoinHostPort(address, "0"))
	if err != nil {
		t.Fatalf("Could not open a server on %s: %v", address, err)
	}
	server := httptest.NewUnstartedServer(handler)
	_ = server.Listener.Close()
	server.Listener = listener
	server.Start()
	t.Cleanup(server.Close)
	return server
}
