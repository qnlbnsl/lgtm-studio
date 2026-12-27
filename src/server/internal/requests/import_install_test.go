package requests

import (
	"context"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// TestImportInstallationNeverWaits checks that a builder's installation in an import is refused at
// once where it would wait for the owner, at the level that asks for every command and at the level
// where the harness only asks when its own reviewer cannot decide (issue 2715). Another command, the
// lead and an ordinary project keep the owner's answer, and a rule of the owner still allows.
func TestImportInstallationNeverWaits(t *testing.T) {
	const install = `pnpm install --frozen-lockfile --ignore-scripts --filter "{./src/site}..." --fail-if-no-match`
	filingBackends(t, func(t *testing.T, db *store.Store) {
		f := fixtureOnStore(t, db, nil)
		lead := f.agent(t, "", levelAsk)
		check := func(name string, agent testAgent, text string, open bool, outcome webv1.RequestOutcome) {
			t.Helper()
			f.numbers[agent.id]++
			asked := &linkv1.RequestAsked{AgentId: agent.id, StartId: agent.start, RunId: agent.run, Turn: 1, Request: f.numbers[agent.id], Body: command(text)}
			f.write(t, func(ctx context.Context, tx *store.Tx) error {
				if err := f.service.ApplyRequestAsked(ctx, tx, f.machine, &linkv1.Event{Report: &linkv1.Event_RequestAsked{RequestAsked: asked}}); err != nil {
					return err
				}
				var waits bool
				var closed int32
				if err := tx.QueryRow(ctx, "SELECT open, coalesce(outcome, 0) FROM requests WHERE agent_id = $1 AND number = $2", agent.id, int64(asked.Request)).Scan(&waits, &closed); err != nil {
					return err
				}
				if waits != open || webv1.RequestOutcome(closed) != outcome {
					t.Errorf("%s: the request is open=%t with the outcome %v, want open=%t with %v.", name, waits, webv1.RequestOutcome(closed), open, outcome)
				}
				return nil
			})
		}
		const none, refused = webv1.RequestOutcome_REQUEST_OUTCOME_UNSPECIFIED, webv1.RequestOutcome_REQUEST_OUTCOME_REFUSED_BY_LEVEL
		edits := f.agent(t, lead.id, webv1.PermissionLevel_PERMISSION_LEVEL_EDIT_WITHOUT_ASKING)
		reviewed := f.agent(t, lead.id, webv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW)
		check("ordinary project", edits, install, true, none)
		f.write(t, func(ctx context.Context, tx *store.Tx) error {
			_, err := tx.Exec(ctx, "UPDATE projects SET import_request_id = 'import' WHERE id = $1", f.project)
			return err
		})
		check("Edit without asking", edits, install, false, refused)
		if sent := f.commands.count(); sent != 1 || f.commands.commands[0].GetAnswerRequest().GetDecision() != linkv1.RequestDecision_REQUEST_DECISION_DENY {
			t.Fatalf("The builder received %d answers, want one refusal.", sent)
		}
		check("Automatic review", reviewed, install, false, refused)
		check("a commit", reviewed, `git commit -m "npm install is described"`, true, none)
		check("the lead", lead, install, true, none)
		f.write(t, func(ctx context.Context, tx *store.Tx) error {
			_, err := tx.Exec(ctx, `INSERT INTO permission_rules(id, project_id, allow, action, match_kind, match_text, created_at, from_request_id)
 VALUES('rule', $1, true, $2, 'command_prefix', 'pnpm install', transaction_timestamp(), 'request')`, f.project, int16(actionExecute))
			return err
		})
		check("a rule of the owner", edits, install, false, webv1.RequestOutcome_REQUEST_OUTCOME_ALLOWED_BY_RULE)
	})
}

func TestInstallsPackages(t *testing.T) {
	t.Parallel()
	for command, want := range map[string]bool{
		"npm ci --ignore-scripts --workspace=./src/site --include-workspace-root=false": true,
		`pnpm --filter "{./src/site}..." install --frozen-lockfile`:                     true,
		`/bin/bash -lc 'cd src/site && pnpm i'`:                                         true,
		`sh -c "npm ci"`:                                                                true,
		`export PATH="$HOME/bin:$PATH"; npm ci`:                                         true,
		`CI=1 STORE="a b" timeout 600 corepack pnpm add x`:                              true,
		"/usr/bin/npm install":                                                          true,
		"cd src/site\nbun install":                                                      true,
		"yarn --frozen-lockfile":                                                        true,
		"yarn":                                                                          true,
		"yarn workspaces focus site":                                                    true,
		"npm run ci":                                                                    false,
		"pnpm --dir src/site exec tsc --noEmit":                                         false,
		"yarn typecheck":                                                                false,
		"npm test && git add package.json":                                              false,
		`git commit -m "npm install is described"`:                                      false,
		"git add docs/npm install":                                                      false,
		"node scripts/check-private.mjs":                                                false,
		`git commit -m "Document setup (pnpm install)"`:                                 false,
		"git commit -m \"Cost $5; pnpm install\"":                                       false,
		`git commit -m 'Run it with sh -c "npm ci"' && git status`:                      false,
		"uv sync --frozen --no-build --no-install-project":                              true,
		`UV_PROJECT_ENVIRONMENT="$VIRTUAL_ENV" uv sync --frozen`:                        true,
		"uv run pytest":                                                                 false,
		"python3 -m pip install --only-binary=:all: -r requirements.txt":                true,
		"python3 -m pytest":                                                             false,
		"cargo fetch --locked":                                                          true,
		"cargo test":                                                                    false,
		"GOTOOLCHAIN=local go mod download":                                             true,
		"go -C backend mod download":                                                    true,
		"yarn --version":                                                                false,
		"go test ./...":                                                                 false,
		"go vet ./internal/install":                                                     false,
	} {
		if got := installsPackages(command); got != want {
			t.Errorf("installsPackages(%q) = %t, want %t.", command, got, want)
		}
	}
}
