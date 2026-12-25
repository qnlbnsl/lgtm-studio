//go:build linux

package realserver

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"connectrpc.com/connect"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/servertest"
)

// The launcher links the build identity into both fixture processes.
var candidateBuild string
var candidateFollow = flag.Bool("candidate-follow", false, "let each agent follow the actions of its marker files")
var candidateServer = flag.Bool("candidate-server", false, "run the candidate server child")

func TestCandidateServer(t *testing.T) {
	if candidateBuild == "" || !*candidateServer {
		t.Skip("candidate child only")
	}
	var env map[string]string
	if err := json.NewDecoder(os.Stdin).Decode(&env); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := signal.NotifyContext(t.Context(), syscall.SIGTERM)
	defer cancel()
	if err := servertest.ServeCandidate(ctx, env); err != nil {
		t.Fatal(err)
	}
}

type candidate struct {
	*stack
	serverProcess *exec.Cmd
	serverDone    <-chan struct{}
	record        map[string]any
	agent         string
	// follow is the plan of agents that the caller plays, or nil.
	follow map[string]any
}

func (c *candidate) launch(t *testing.T, server *servertest.Server) {
	env, err := json.Marshal(server.Environment())
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestCandidateServer$", "-test.timeout=0", "-candidate-server")
	cmd.Stdin = bytes.NewReader(env)
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGTERM}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	c.serverProcess = cmd
	c.record["serverPid"] = cmd.Process.Pid
	done := make(chan struct{})
	c.serverDone = done
	go func() { _ = cmd.Wait(); close(done) }()
	t.Cleanup(func() {
		_ = cmd.Process.Signal(syscall.SIGTERM)
		select {
		case <-done:
		case <-time.After(8 * time.Second):
			_ = cmd.Process.Kill()
			<-done
		}
	})
	deadline := time.Now().Add(settle)
	for time.Now().Before(deadline) {
		select {
		case <-done:
			t.Fatalf("Server exited before readiness: %v", cmd.ProcessState)
		case <-time.After(100 * time.Millisecond):
		}
		res, err := server.HTTPClient.Get(server.URL + "/healthz")
		if err == nil {
			res.Body.Close()
			if res.StatusCode == 204 {
				return
			}
		}
	}
	t.Fatal("Server health did not answer.")
}

// Cookie names otherwise collide across ports on the same loopback host.
func candidatePage(mux *http.ServeMux, address, id string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != address {
			http.Error(w, "Wrong host", 400)
			return
		}
		cookie, err := r.Cookie(id)
		r.Header.Del("Cookie")
		if err == nil {
			cookie.Name = "lgtm_session"
			r.AddCookie(cookie)
		}
		mux.ServeHTTP(w, r)
	})
}

func fileDigest(t *testing.T, path string) []byte {
	t.Helper()
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	sum := sha256.New()
	if _, err := io.Copy(sum, file); err != nil {
		t.Fatal(err)
	}
	return sum.Sum(nil)
}

// Include both the relative names and contents, with unambiguous boundaries.
func candidateDigests(t *testing.T, root string) map[string]string {
	site := filepath.Join(root, "site")
	var names []string
	err := fs.WalkDir(os.DirFS(site), ".", func(name string, entry fs.DirEntry, err error) error {
		if err == nil && !entry.IsDir() {
			names = append(names, name)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(names)
	sum := sha256.New()
	for _, name := range names {
		sum.Write([]byte(name + "\x00"))
		sum.Write(fileDigest(t, filepath.Join(site, name)))
	}
	return map[string]string{
		"server":  fmt.Sprintf("%x", fileDigest(t, "/proc/self/exe")),
		"runner":  fmt.Sprintf("%x", fileDigest(t, filepath.Join(root, "lgtm-runner"))),
		"website": fmt.Sprintf("%x", sum.Sum(nil)),
	}
}

func TestCandidate(t *testing.T) {
	if candidateBuild == "" || *candidateServer {
		t.Skip("run scripts/candidate")
	}
	ctx, cancel := signal.NotifyContext(t.Context(), syscall.SIGTERM, os.Interrupt)
	defer cancel()
	// The supervisor is the sole writer. A broken pipe ends this fixture
	// even if the supervisor itself was killed.
	go func() { _, _ = io.Copy(io.Discard, os.Stdin); cancel() }()
	root := os.Getenv("HOME")
	if root == "" || root != os.TempDir() {
		t.Fatal("Missing candidate home.")
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	address := "http://" + listener.Addr().String()
	secret := rand.Text()
	if err := os.WriteFile("password", []byte(secret), 0600); err != nil {
		t.Fatal(err)
	}
	server := servertest.PrepareCandidate(t, secret, address, os.Stderr)
	os.Unsetenv("LGTM_TEST_POSTGRES")
	digests := candidateDigests(t, root)
	c := &candidate{record: map[string]any{
		"digests": digests,
		"address": address, "serverAddress": server.URL, "build": candidateBuild, "folder": root, "agent": "scripted",
	}}
	c.launch(t, server)
	if *candidateFollow {
		// The caller plays every agent: it writes each next action beside the answers.
		turns := make([][]map[string]string, 200)
		for i := range turns {
			turns[i] = []map[string]string{{"follow": "do"}}
		}
		c.follow = map[string]any{"turns": turns}
	}
	built := tools{helper: filepath.Join(root, "lgtm-runner"), standIn: filepath.Join(root, "stand-in")}
	data, err := os.ReadFile(built.standIn)
	if err != nil {
		t.Fatal(err)
	}
	built.digest = sha256.Sum256(data)
	c.stack = startWithServer(t, built, "", "candidate", server)
	c.record["runner"] = c.machineID
	c.record["repository"] = c.checkout
	c.record["repositoryId"] = c.repositoryID
	if c.follow != nil {
		c.record["markers"] = c.markers
		c.mu.Lock()
		c.plan = c.follow
		c.mu.Unlock()
	}
	c.record["runnerPid"] = os.Getpid()
	site := c.website(t, filepath.Join(root, "site"), candidateCookie())
	site.HandleFunc("GET /.candidate/build", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(map[string]any{"build": candidateBuild, "digests": digests})
	})
	handler := candidatePage(site, listener.Addr().String(), candidateCookie())
	httpServer := &http.Server{Handler: handler, ReadHeaderTimeout: 10 * time.Second}
	go httpServer.Serve(listener)
	defer httpServer.Close()
	client := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{Proxy: nil}}
	res, err := client.Get(address + "/")
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(res.Body)
	res.Body.Close()
	if err != nil || res.StatusCode != 200 || !bytes.Contains(body, []byte("<script")) {
		t.Fatal("Website is missing.")
	}
	c.waitOnline(t)
	control, err := net.Listen("unix", "control")
	if err != nil {
		t.Fatal(err)
	}
	defer control.Close()
	if err := writeJSON("ready.json", c.record); err != nil {
		t.Fatal(err)
	}
	go func() { <-ctx.Done(); control.Close() }()
	for {
		conn, err := control.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			t.Fatal(err)
		}
		conn.SetReadDeadline(time.Now().Add(2 * time.Second))
		var op string
		_ = json.NewDecoder(conn).Decode(&op)
		if op == "remove" {
			conn.Close()
			return
		}
		c.command(t, conn, op)
		conn.Close()
	}
}

func candidateCookie() string {
	return fmt.Sprintf("candidate_%x", sha256.Sum256([]byte(candidateBuild)))
}

func (c *candidate) command(t *testing.T, out io.Writer, op string) {
	reply := json.NewEncoder(out)
	if op != "restart" {
		select {
		case <-c.serverDone:
			_ = reply.Encode(map[string]string{"error": "The candidate server stopped."})
			return
		default:
		}
	}
	switch op {
	case "restart":
		_ = c.serverProcess.Process.Kill()
		// Wait for the old port and database handles before starting a replacement.
		<-c.serverDone
		c.launch(t, c.server)
		c.waitOnline(t)
	case "step":
		if c.agent != "" {
			_ = reply.Encode(map[string]string{"error": "A step already started."})
			return
		}
		c.mu.Lock()
		c.plan = map[string]any{"turns": [][]map[string]string{{{"text": "Candidate started."}, {"wait": "continue"}, {"text": " Candidate finished."}}}}
		c.mu.Unlock()
		defer func() { c.mu.Lock(); c.plan = c.follow; c.mu.Unlock() }()
		req := connect.NewRequest(&web.CreateProjectRequest{RunnerId: c.machineID, RepositoryId: c.repositoryID, Harness: "claude", Goal: "Check this candidate build."})
		req.Header().Set("Lgtm-Request-Key", requestKey())
		project, err := c.projects.CreateProject(t.Context(), req)
		if err != nil {
			_ = reply.Encode(map[string]string{"error": err.Error()})
			return
		}
		c.agent = project.Msg.LeadAgentId
		c.record["step"] = c.agent
		c.record["project"] = project.Msg.ProjectId
		c.waitText(t, "Candidate started.")
	case "finish":
		if c.agent == "" {
			_ = reply.Encode(map[string]string{"error": "No step is running."})
			return
		}
		c.mu.Lock()
		var ids []string
		for id, agent := range c.agentOf {
			if agent == c.agent {
				ids = append(ids, id)
			}
		}
		c.mu.Unlock()
		for _, id := range ids {
			if err := writeJSON(filepath.Join(c.markers, id+"-continue"), nil); err != nil {
				t.Fatal(err)
			}
		}
		c.waitText(t, "Candidate finished.")
	case "status":
		c.waitOnline(t)
	default:
		_ = reply.Encode(map[string]string{"error": "Unknown command."})
		return
	}
	_ = reply.Encode(c.record)
}

func (c *candidate) waitText(t *testing.T, want string) {
	c.waitFor(t, "scripted step output", func(ctx context.Context) bool {
		stream, err := c.agents.WatchThread(ctx, connect.NewRequest(&web.WatchThreadRequest{AgentId: c.agent}))
		if err != nil {
			return false
		}
		defer stream.Close()
		// The first response can precede the agent's output. Keep the watch
		// open for saved items instead of polling only its initial window.
		for stream.Receive() {
			items := stream.Msg().GetAll().GetItems()
			if saved := stream.Msg().GetSaved(); saved != nil {
				items = []*web.ThreadItem{saved}
			}
			for _, item := range items {
				if strings.Contains(item.GetText(), want) {
					c.record["output"] = item.GetText()
					c.record["turn"] = item.GetTurn()
					return true
				}
			}
		}
		return false
	})
}
