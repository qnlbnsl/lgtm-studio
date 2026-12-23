package realserver

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"

	"connectrpc.com/connect"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// The shared fixture of the browser checks of agent files (stage 2, part 10, checks H1 to H8, H13 to
// H15, H17 and H18; items P5 and P8 of docs/specs/2026-12-04-final-gaps-design.md). Every start of
// the stack reports its harness folder through the stand-in (src/server/integration/link/testdata/stand-in/
// agentfiles.go), and these controls hand that report and the start's opening request to the spec:
//
//   - GET /agent-start?agent=A, or ?project=P for the lead of a project, answers the newest start of
//     the agent: its identifier, the number of the agent's starts, the stand-in's report of the
//     folder, and the opening request's method and system prompt. It answers 404 until the report
//     of the newest start exists.
//   - GET /adapter answers the path of the stand-in, which a spec names as a tool server of the owner
//     with the argument --mcp-echo.
//   - POST /repository-file?name=N writes the request's body as the file N at the root of the
//     repository's checkout and commits it, so that the next agent's checkout holds it.

// agentStart is the answer of GET /agent-start.
type agentStart struct {
	Start        string          `json:"start"`
	Starts       int             `json:"starts"`
	Report       json.RawMessage `json:"report"`
	Method       string          `json:"method"`
	SystemPrompt string          `json:"systemPrompt"`
}

func (s *stack) agentFileControls(mux *http.ServeMux) {
	mux.HandleFunc("GET /agent-start", s.serveAgentStart)
	mux.HandleFunc("POST /repository-file", s.commitRepositoryFile)
	mux.HandleFunc("GET /adapter", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"path": s.adapter})
	})
}

func (s *stack) serveAgentStart(w http.ResponseWriter, r *http.Request) {
	agent := r.URL.Query().Get("agent")
	if project := r.URL.Query().Get("project"); agent == "" && project != "" {
		agent = s.leadOf(r, project)
	}
	if agent == "" {
		http.Error(w, "Name an agent or a project with a lead.", http.StatusNotFound)
		return
	}
	s.mu.Lock()
	var starts []string
	for _, start := range s.starts {
		if s.agentOf[start] == agent {
			starts = append(starts, start)
		}
	}
	s.mu.Unlock()
	if len(starts) == 0 {
		http.NotFound(w, r)
		return
	}
	answer := agentStart{Start: starts[len(starts)-1], Starts: len(starts)}
	report, err := os.ReadFile(filepath.Join(s.markers, answer.Start+"-files.json"))
	if err != nil || !json.Valid(report) {
		http.NotFound(w, r)
		return
	}
	answer.Report = report
	answer.Method, answer.SystemPrompt = s.opening(answer.Start)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(answer)
}

// leadOf returns the lead of a project as the server's first snapshot of projects names it.
func (s *stack) leadOf(r *http.Request, project string) string {
	watch, err := s.projects.WatchProjects(r.Context(), connect.NewRequest(&webv1.WatchProjectsRequest{}))
	if err != nil {
		return ""
	}
	defer watch.Close()
	if !watch.Receive() {
		return ""
	}
	projects := watch.Msg().GetAll().GetProjects()
	if index := slices.IndexFunc(projects, func(p *webv1.Project) bool { return p.GetId() == project }); index >= 0 {
		return projects[index].GetLeadAgentId()
	}
	return ""
}

// opening reads the method and the system prompt of the opening request from a start's journal, as
// the paired checks read them (src/server/integration/link/agent_files_fixture_test.go).
func (s *stack) opening(start string) (string, string) {
	body, err := os.ReadFile(filepath.Join(s.markers, start+"-journal"))
	if err != nil {
		return "", ""
	}
	lines := bufio.NewScanner(bytes.NewReader(body))
	lines.Buffer(nil, 16<<20)
	for lines.Scan() {
		var frame struct {
			Method string `json:"method"`
			Params struct {
				Meta struct {
					SystemPrompt struct {
						Append string `json:"append"`
					} `json:"systemPrompt"`
				} `json:"_meta"`
				SystemPrompt struct {
					Content []struct {
						Text string `json:"text"`
					} `json:"content"`
				} `json:"systemPrompt"`
			} `json:"params"`
		}
		if json.Unmarshal(lines.Bytes(), &frame) != nil {
			continue
		}
		if frame.Method != "session/new" && frame.Method != "session/resume" && frame.Method != "session/load" {
			continue
		}
		prompt := frame.Params.Meta.SystemPrompt.Append
		for _, block := range frame.Params.SystemPrompt.Content {
			prompt += block.Text
		}
		return frame.Method, prompt
	}
	return "", ""
}

func (s *stack) commitRepositoryFile(w http.ResponseWriter, r *http.Request) {
	name := r.URL.Query().Get("name")
	if !markerName(name) {
		http.Error(w, "The file has no valid name.", http.StatusBadRequest)
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil || os.WriteFile(filepath.Join(s.checkout, name), body, 0o600) != nil {
		http.Error(w, "Could not write the repository file.", http.StatusInternalServerError)
		return
	}
	env := []string{"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull, "HOME=" + s.checkout, "PATH=" + os.Getenv("PATH")}
	for _, args := range [][]string{
		{"add", "--", name},
		{"-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "-c", "commit.gpgsign=false", "commit", "-m", "Change " + name},
	} {
		cmd := exec.CommandContext(r.Context(), "git", args...)
		cmd.Dir, cmd.Env = s.checkout, env
		if output, err := cmd.CombinedOutput(); err != nil {
			http.Error(w, "Could not commit the repository file: "+string(output), http.StatusInternalServerError)
			return
		}
	}
	w.WriteHeader(http.StatusNoContent)
}
