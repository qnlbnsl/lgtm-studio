package terminal

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

const viewFile = "current-view.json"
const ViewRole = "studio-view-mcp"

var viewLabel = regexp.MustCompile("^[a-z][a-z0-9-]{0,47}$")
var viewID = regexp.MustCompile("^[a-zA-Z0-9_-]{0,80}$")

// A shell has its own short-lived page description. No viewer ever gets the
// keeper's secret, a service credential or a path supplied by the browser.
func viewEnv(env []string, dir string) []string {
	exe, err := os.Executable()
	if err != nil {
		return env
	}
	path := filepath.Join(dir, viewFile)
	if os.WriteFile(path, nil, 0600) != nil {
		return env
	}
	args := []string{ViewRole, path}
	claude, _ := json.Marshal(map[string]any{"mcpServers": map[string]any{"studio_view": map[string]any{"command": exe, "args": args}}})
	quoted, _ := json.Marshal(exe)
	argv, _ := json.Marshal(args)
	codex := "mcp_servers.studio_view={command=" + string(quoted) + ",args=" + string(argv) + "}"
	quote := func(value string) string {
		if runtime.GOOS == "windows" {
			// The cmd.exe launcher quotes the whole option. Escape its inner quotes.
			return strings.ReplaceAll(value, `"`, `\"`)
		}
		return value
	}
	return append(env, "STUDIO_VIEW_CODEX="+quote(codex), "STUDIO_VIEW_CLAUDE="+quote(string(claude)))
}

type pageSnapshot struct {
	Page       string    `json:"page"`
	Subpage    string    `json:"subpage,omitempty"`
	Repository string    `json:"repository_id,omitempty"`
	Project    string    `json:"project_id,omitempty"`
	Width      uint32    `json:"viewport_width"`
	Height     uint32    `json:"viewport_height"`
	Updated    time.Time `json:"updated_at"`
}

func (v pageSnapshot) valid() bool {
	return viewLabel.MatchString(v.Page) && (v.Subpage == "" || viewLabel.MatchString(v.Subpage)) &&
		viewID.MatchString(v.Repository) && viewID.MatchString(v.Project) && v.Width <= 65535 && v.Height <= 65535
}

// An older keeper does not have the file or the launcher configuration.
func (m *Manager) SaveView(id string, v *web.StudioView) (*web.ReportTerminalViewResponse, error) {
	rec, err := m.find(id)
	if err != nil || rec.Agent != "" || !validSocket(rec.Socket) {
		return nil, ErrNotFound
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	path := filepath.Join(filepath.Dir(rec.Socket), viewFile)
	response := &web.ReportTerminalViewResponse{Windows: runtime.GOOS == "windows"}
	if info, err := os.Lstat(path); err != nil || !info.Mode().IsRegular() {
		return response, nil
	}
	var data []byte
	if v != nil {
		page := pageSnapshot{v.Page, v.Subpage, v.RepositoryId, v.ProjectId, v.Width, v.Height, time.Now().UTC()}
		if !page.valid() {
			return nil, errors.New("invalid Studio view")
		}
		data, err = json.Marshal(page)
		if err != nil {
			return nil, err
		}
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".view-")
	if err != nil {
		return nil, err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(data)
	if e := tmp.Close(); err == nil {
		err = e
	}
	if err != nil {
		return nil, err
	}
	if err = os.Rename(tmp.Name(), path); err != nil {
		return nil, err
	}
	response.ToolReady = true
	return response, nil
}

// ReadView only returns the known fields. A disconnected page must not
// continue to look current, even if its final clear did not arrive.
func ReadView(path string) (string, bool) {
	if filepath.Base(path) != viewFile || !validSocket(filepath.Join(filepath.Dir(path), socketName)) {
		return "", false
	}
	file, err := os.Open(path)
	if err != nil {
		return "", false
	}
	defer file.Close()
	var page pageSnapshot
	if json.NewDecoder(io.LimitReader(file, 1024)).Decode(&page) != nil || !page.valid() {
		return "", false
	}
	if age := time.Since(page.Updated); age < 0 || age > 45*time.Second {
		return "", false
	}
	data, err := json.Marshal(page)
	return string(data), err == nil
}
