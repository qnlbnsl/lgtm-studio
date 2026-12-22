package linktest

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/qnlbnsl/lgtm-studio/src/client/clienttest"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// The paired check E6 of sprint 10 (item X10-3): an agent's environment holds what the owner
// listed. The real server and the real client run against a real PostgreSQL, with the stand-in as
// the lead's adapter. The stand-in writes down its environment, which its agent's commands
// inherit.

// sprintTenAction is one step of a turn of the stand-in, with the action of sprint 10.
type sprintTenAction struct {
	sprintNineAction
	Environment string `json:"environment,omitempty"`
}

// sprintTenConfig is the stand-in's configuration of sprint 9 with the turns of sprint 10.
type sprintTenConfig struct {
	sprintSixConfig
	Turns [][]sprintTenAction `json:"turns,omitempty"`
}

func TestSprintTenAgentEnvironment(t *testing.T) {
	t.Parallel()
	const goal, marker = "sprint ten environment goal", "environment.json"
	f := newSprintNineFixture(t, lifecycleOptions{})
	lifecycle := f.sprintSixFixture.lifecycleFixture
	lifecycle.mu.Lock()
	lifecycle.scenario = func(id string, start *linkv1.StartAgent) []byte {
		// The fixture of sprint 9 keeps its account of the start; the stand-in plays this turn.
		_ = f.scenario(id, start)
		config := sprintTenConfig{sprintSixConfig: f.base(id, start).sprintSixConfig}
		config.Turns = [][]sprintTenAction{{{Environment: marker}, {sprintNineAction: nineText("the lead read its environment")}}}
		body, err := json.Marshal(config)
		if err != nil {
			panic("the stand-in configuration cannot be encoded")
		}
		return body
	}
	lifecycle.mu.Unlock()

	// The client of the fixture started without the owner's pairs. It stops, so that the next
	// starts read the settings of this check and the environment of a systemd user service.
	f.run.stop(t)
	runtime := t.TempDir()
	service := map[string]string{
		"XDG_RUNTIME_DIR":          runtime,
		"DBUS_SESSION_BUS_ADDRESS": "unix:path=" + filepath.Join(runtime, "bus"),
		"SSH_AUTH_SOCK":            filepath.Join(runtime, "forwarded-agent"),
		"SPRINT_TEN_SERVICE_ONLY":  "present",
	}
	getenv := f.opts.Getenv
	f.opts.Getenv = func(name string) string {
		if value, ok := service[name]; ok {
			return value
		}
		return getenv(name)
	}

	// A refused name stops the client before it connects, and its log names the name.
	writeSprintTenSettings(t, f.opts.StateDir, f.root, map[string]string{"ANTHROPIC_API_KEY": "placeholder"})
	refused := f.opts
	var log bytes.Buffer
	refused.Stderr = &log
	if code := clienttest.Run(t.Context(), refused); code != 1 {
		t.Fatalf("A client whose settings name ANTHROPIC_API_KEY exited with status %d, want 1.", code)
	}
	if !strings.Contains(log.String(), "ANTHROPIC_API_KEY") || strings.Contains(log.String(), "placeholder") {
		t.Fatal("The refusal did not name the refused variable, or it showed the variable's value.")
	}

	owner := filepath.Join(runtime, "ssh-agent.socket")
	writeSprintTenSettings(t, f.opts.StateDir, f.root, map[string]string{"SSH_AUTH_SOCK": owner, "SPRINT_TEN_OWNER": "listed"})
	f.run = startClient(t, f.opts)
	f.leg = f.nextWelcomed(t, "the stream of the client with the owner's pairs")
	waitForClient(t, f.page, f.id, webv1.ClientState_CLIENT_STATE_ONLINE)

	lead, startID, _ := f.createLead(t, goal)
	f.waitMarker(t, startID, marker)
	var env []string
	data, err := os.ReadFile(f.marker(startID, marker))
	if err != nil || json.Unmarshal(data, &env) != nil {
		t.Fatal("Could not read the environment that the stand-in wrote down.")
	}
	for _, want := range []string{
		"XDG_RUNTIME_DIR=" + runtime, "DBUS_SESSION_BUS_ADDRESS=" + service["DBUS_SESSION_BUS_ADDRESS"],
		"SSH_AUTH_SOCK=" + owner, "SPRINT_TEN_OWNER=listed",
	} {
		if !slices.Contains(env, want) {
			t.Errorf("The agent's environment lacks %s.", strings.SplitN(want, "=", 2)[0])
		}
	}
	for _, entry := range env {
		name, _, _ := strings.Cut(entry, "=")
		if name == "SPRINT_TEN_SERVICE_ONLY" || name == "LGTM_AGENT_ENVIRONMENT" || entry == "SSH_AUTH_SOCK="+service["SSH_AUTH_SOCK"] {
			t.Errorf("The agent's environment holds %s from the service or the client.", name)
		}
	}
	f.log.wait(t, sprintSixWait, "the lead to finish its turn", lead, sprintFiveIdle)
}

// writeSprintTenSettings writes the client's settings of the fixture with the owner's pairs.
func writeSprintTenSettings(t *testing.T, stateDir, root string, pairs map[string]string) {
	t.Helper()
	body, err := json.Marshal(map[string]any{"version": 1, "repositories_folder": root, "agent_limit": 4, "agent_environment": pairs})
	if err != nil || os.WriteFile(filepath.Join(stateDir, "settings.json"), body, 0o600) != nil {
		t.Fatal("Could not write the client settings of the check.")
	}
}
