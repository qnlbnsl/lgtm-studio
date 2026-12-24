package harnesssettings

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agentfiles"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machinecalls"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest/migrated"
)

func TestRemoveOwnValues(t *testing.T) {
	t.Parallel()
	table := map[string]any{
		"model": "private-model",
		"env":   map[string]any{"TOKEN": "private-root-value"},
		"hooks": []any{"keep"},
		"mcpServers": map[string]any{"tool.with.dot": map[string]any{
			"command": "keep",
			"headers": map[string]any{"Authorization": "private-header"},
			"env":     map[string]any{"TOKEN": "private-tool-value"},
		}},
	}
	got := removeOwnValues("claude", table, agentfiles.ImportDocuments{}.ReservedKey)
	want := []string{"env.TOKEN", "mcpServers.tool.with.dot.env.TOKEN", "mcpServers.tool.with.dot.headers.Authorization", "model"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("The import left out %v, want %v.", got, want)
	}
	server := table["mcpServers"].(map[string]any)["tool.with.dot"].(map[string]any)
	if _, exists := table["model"]; exists || len(table["env"].(map[string]any)) != 0 ||
		len(server["env"].(map[string]any)) != 0 || len(server["headers"].(map[string]any)) != 0 ||
		server["command"] != "keep" || table["hooks"] == nil {
		t.Fatalf("The import did not keep the safe keys and remove the sensitive ones: %v.", table)
	}
}

type ownSettingsMachine func(context.Context, string, machinecalls.Request) (machinecalls.Result, error)

func TestAntigravityImportListsIgnoredSettings(t *testing.T) {
	t.Parallel()
	table := map[string]any{"theme": "dark", "colorScheme": "dark", "agentMode": "plan", "vimMode": true}
	got := removeOwnValues("antigravity", table, agentfiles.ImportDocuments{}.ReservedKey)
	if !reflect.DeepEqual(got, []string{"agentMode", "theme"}) || !reflect.DeepEqual(table, map[string]any{"colorScheme": "dark", "vimMode": true}) {
		t.Fatalf("the import left out %v and kept %v", got, table)
	}
}

func (call ownSettingsMachine) Call(ctx context.Context, machineID string, req machinecalls.Request) (machinecalls.Result, error) {
	return call(ctx, machineID, req)
}

func TestReadOwnSettingsUsesGlobalAgentFiles(t *testing.T) {
	t.Parallel()
	db := migrated.NewStore(t, "harness_import_agent_files")
	const revision = 12
	saved, err := proto.Marshal(&webv1.Level{Documents: []*webv1.HarnessDocument{
		{Harness: "codex", Text: "[mcp_servers.docs]\ncommand = 'docs'\nargs = ['global']\n"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, "CREATE TABLE agent_file_levels (level_key text PRIMARY KEY, content bytea, revision bigint, changed_at timestamptz)"); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, "INSERT INTO agent_file_levels VALUES ('global', $1, $2, now())", saved, revision)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	machine := ownSettingsMachine(func(_ context.Context, machineID string, req machinecalls.Request) (machinecalls.Result, error) {
		if machineID != "machine" || req.Call.GetReadOwnSettings().GetHarness() != "codex" {
			t.Fatalf("The settings request went to %q with %v.", machineID, req.Call)
		}
		// The incoming file exceeds the saved document limit until its environment value is stripped.
		document := "model = 'local'\n[mcp_servers.docs]\nargs = ['local']\n[mcp_servers.docs.env]\nTOKEN = '" +
			strings.Repeat("x", 17<<10) + "'\n"
		return machinecalls.Result{Reply: &linkv1.CallReply{Result: &linkv1.CallReply_ReadOwnSettings{
			ReadOwnSettings: &linkv1.OwnSettings{Found: true, Source: ".codex/config.toml", Document: []byte(document)},
		}}}, nil
	})
	adapter := agentfiles.ImportDocuments{}
	service := New(Options{Store: db, Machines: machine, ImportDocuments: adapter})
	reply, err := service.ReadOwnSettings(t.Context(), connect.NewRequest(&webv1.ReadOwnSettingsRequest{
		Harness: "codex", RunnerId: "machine",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if !reply.Msg.GetFound() || reply.Msg.GetSource() != "config.toml" ||
		reply.Msg.GetBaseRevision() != revision ||
		!reflect.DeepEqual(reply.Msg.GetLeftOut(), []string{"mcp_servers.docs.env.TOKEN", "model"}) {
		t.Fatalf("The settings preview has unexpected metadata: %v.", reply.Msg)
	}
	merged, err := adapter.ParseDocument("codex", reply.Msg.GetMerged(), 16<<10)
	want := map[string]any{"mcp_servers": map[string]any{"docs": map[string]any{
		"command": "docs", "args": []any{"local"}, "env": map[string]any{},
	}}}
	if err != nil || !reflect.DeepEqual(merged, want) {
		t.Fatalf("The settings preview became %v with error %v.", merged, err)
	}
}
