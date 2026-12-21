package agentfiles

import (
	"context"
	"strings"
	"testing"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// secretValue is long enough to be found in any row or reply that leaks it.
const secretValue = "ghp_SECRETvalueThatMustNeverReachTheDatabase01"

// A secret's value goes to OpenBao and never into the database; a document names it by
// reference, the start's files carry the harness's form, and only GetStartSecrets hands the value
// to the start's machine (rules 15 to 15e).
func TestSecretsAreNamedByReference(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "agentfiles_secrets_reference")
	p := f.addProject(t, "", HarnessClaude)
	projectID := p.id
	document := &lgtmv1.SaveDocumentRequest{ProjectId: &projectID, Harness: HarnessClaude, Mode: lgtmv1.LevelMode_LEVEL_MODE_ADD,
		Text: `{"mcpServers":{"github":{"command":"gh-mcp","env":{"GITHUB_TOKEN":"${secret:GITHUB_TOKEN}"}}}}`}

	// A document may not name a secret that the server does not keep.
	_, err := f.service.SaveDocument(t.Context(), request(f, document))
	requireCode(t, err, connect.CodeInvalidArgument)

	if _, err := f.service.SetToolSecret(t.Context(), request(f, &lgtmv1.SetToolSecretRequest{Name: "GITHUB_TOKEN", Value: secretValue})); err != nil {
		t.Fatalf("SetToolSecret failed: %v", err)
	}
	if got, ok := f.secrets.values["agent-secrets/github-token"]; !ok || string(got) != secretValue {
		t.Fatalf("OpenBao holds %q under the secret's path.", got)
	}
	if _, err := f.service.SaveDocument(t.Context(), request(f, document)); err != nil {
		t.Fatalf("SaveDocument failed: %v", err)
	}

	// The start's file names the variable in Claude's form; the value is not in it.
	plan := f.plan(t, p.id, HarnessClaude)
	var mcp string
	for _, file := range plan.files {
		if file.GetPath() == "mcp.json" {
			mcp = string(file.GetContent())
		}
	}
	if !strings.Contains(mcp, `"${LGTM_SECRET_GITHUB_TOKEN}"`) || strings.Contains(mcp, secretValue) {
		t.Fatalf("mcp.json is %q.", mcp)
	}
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		return plan.Save(ctx, tx, nil, f.machine, p.agent, p.start)
	})

	// Only the start's own machine receives the value.
	var reply *linkv1.GetStartSecretsResponse
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		var err error
		reply, err = f.service.GetStartSecrets(ctx, tx, f.machine, &linkv1.GetStartSecretsRequest{AgentId: p.agent, StartId: p.start})
		return err
	})
	if len(reply.GetSecrets()) != 1 || reply.GetSecrets()[0].GetVariable() != "LGTM_SECRET_GITHUB_TOKEN" ||
		reply.GetSecrets()[0].GetValue() != secretValue {
		t.Fatalf("GetStartSecrets returned %v.", reply)
	}
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		_, err = f.service.GetStartSecrets(ctx, tx, newID(t), &linkv1.GetStartSecretsRequest{AgentId: p.agent, StartId: p.start})
		return nil
	})
	if connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatal("Another machine received the start's secrets.")
	}

	// A secret that a document names cannot be removed.
	_, err = f.service.RemoveToolSecret(t.Context(), request(f, &lgtmv1.RemoveToolSecretRequest{Name: "GITHUB_TOKEN"}))
	requireCode(t, err, connect.CodeFailedPrecondition)

	if text := f.dump(t); strings.Contains(text, secretValue) {
		t.Fatal("The database holds the secret's value.")
	}
}

// A secret that no document names is removed from the database and from OpenBao.
func TestUnusedSecretIsRemoved(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "agentfiles_secrets_remove")
	if _, err := f.service.SetToolSecret(t.Context(), request(f, &lgtmv1.SetToolSecretRequest{Name: "API_KEY", Value: "value"})); err != nil {
		t.Fatalf("SetToolSecret failed: %v", err)
	}
	if _, err := f.service.RemoveToolSecret(t.Context(), request(f, &lgtmv1.RemoveToolSecretRequest{Name: "API_KEY"})); err != nil {
		t.Fatalf("RemoveToolSecret failed: %v", err)
	}
	if _, ok := f.secrets.values["agent-secrets/api-key"]; ok {
		t.Fatal("OpenBao still holds the removed secret.")
	}
	_, err := f.service.RemoveToolSecret(t.Context(), request(f, &lgtmv1.RemoveToolSecretRequest{Name: "API_KEY"}))
	requireCode(t, err, connect.CodeNotFound)
	_, err = f.service.SetToolSecret(t.Context(), request(f, &lgtmv1.SetToolSecretRequest{Name: "lower", Value: "v"}))
	requireCode(t, err, connect.CodeInvalidArgument)
}

// dump returns every row of the database as text, for a search of a secret.
func (f *fixture) dump(t *testing.T) string {
	t.Helper()
	var text strings.Builder
	err := f.db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		rows, err := tx.Query(ctx, `
SELECT format('%I.%I', table_schema, table_name) FROM information_schema.tables
WHERE table_schema = current_schema() AND table_type = 'BASE TABLE'`)
		if err != nil {
			return err
		}
		var tables []string
		for rows.Next() {
			var name string
			if err := rows.Scan(&name); err != nil {
				rows.Close()
				return err
			}
			tables = append(tables, name)
		}
		rows.Close()
		for _, table := range tables {
			var all string
			if err := tx.QueryRow(ctx, `SELECT coalesce(string_agg(t::text, E'\n'), '') FROM `+table+` t`).Scan(&all); err != nil {
				return err
			}
			text.WriteString(all)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("Reading the database failed: %v", err)
	}
	return text.String()
}
