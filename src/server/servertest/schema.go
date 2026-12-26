package servertest

import (
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/actions"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/addons"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agentfiles"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/architecture"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/attachments"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/chats"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/checkouts"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/connections"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/harnesssettings"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/labels"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/mockups"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/modelpolicy"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/notify"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/previews"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/requests"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/settings"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/signins"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest/migrated"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams/roles"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/terminals"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/testruns"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/usage"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/vault"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

// Prepare only the schema, before the server writes any installation or user data.
// Startup still checks the migration ledger and applies any new parts missing here.
var serverSchema = []store.Migrations{
	auth.Migrations(), vault.Migrations(), machines.Migrations(), link.Migrations(),
	projects.Migrations(), agents.Migrations(), roles.Migrations(), teams.Migrations(),
	connections.Migrations(), usage.Migrations(), board.Migrations(), workflow.Migrations(),
	requests.Migrations(), signins.Migrations(), testruns.Migrations(), attachments.Migrations(),
	settings.Migrations(), terminals.Migrations(), notify.Migrations(), previews.Migrations(),
	actions.Migrations(), agentfiles.Migrations(), harnesssettings.Migrations(), mockups.Migrations(),
	labels.Migrations(), checkouts.Migrations(), modelpolicy.Migrations(), chats.Migrations(),
	addons.Migrations(), architecture.Migrations(),
}

var postgresTemplate = migrated.Template(serverSchema...)
var sqliteTemplate = migrated.SQLiteTemplate(serverSchema...)
