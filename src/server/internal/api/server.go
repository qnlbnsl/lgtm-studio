// Package api routes the generated services of the contract and guards the website's calls.
package api

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"math"
	"net/http"
	"path"
	"strconv"
	"strings"
	"time"

	"connectrpc.com/connect"

	"github.com/qnlbnsl/lgtm-studio/src/contracts/agentcapacity"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1/linkv1connect"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/linkrevision"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/transport"
)

// ReviewHandler answers the review calls of WorkService. The Reviews part implements it.
type ReviewHandler interface {
	WatchReviews(context.Context, *connect.Request[lgtmv1.WatchReviewsRequest], *connect.ServerStream[lgtmv1.WatchReviewsResponse]) error
	DecideStatement(context.Context, *connect.Request[lgtmv1.DecideStatementRequest]) (*connect.Response[lgtmv1.DecideStatementResponse], error)
	ApproveReviewRound(context.Context, *connect.Request[lgtmv1.ApproveReviewRoundRequest]) (*connect.Response[lgtmv1.ApproveReviewRoundResponse], error)
}

// reviewingWork is WorkService with its review calls answered by the Reviews part.
type reviewingWork struct {
	lgtmv1connect.WorkServiceHandler
	reviews ReviewHandler
}

func (w reviewingWork) WatchReviews(ctx context.Context, req *connect.Request[lgtmv1.WatchReviewsRequest], stream *connect.ServerStream[lgtmv1.WatchReviewsResponse]) error {
	return w.reviews.WatchReviews(ctx, req, stream)
}

func (w reviewingWork) DecideStatement(ctx context.Context, req *connect.Request[lgtmv1.DecideStatementRequest]) (*connect.Response[lgtmv1.DecideStatementResponse], error) {
	return w.reviews.DecideStatement(ctx, req)
}

func (w reviewingWork) ApproveReviewRound(ctx context.Context, req *connect.Request[lgtmv1.ApproveReviewRoundRequest]) (*connect.Response[lgtmv1.ApproveReviewRoundResponse], error) {
	return w.reviews.ApproveReviewRound(ctx, req)
}

// Options names the parts that the request handler serves.
// A nil service handler leaves its procedures unimplemented behind the guard.
type Options struct {
	Diagnostics lgtmv1connect.DiagnosticsServiceHandler
	Sessions    *auth.Sessions
	Origins     *auth.OriginPolicy
	// CheckOrigin admits the current website origin after a host applies a new port.
	CheckOrigin func(*http.Request) (auth.CookieMode, error)
	Session     lgtmv1connect.SessionServiceHandler
	Clients     lgtmv1connect.RunnerServiceHandler
	Projects    lgtmv1connect.ProjectServiceHandler
	// PrivateRepositories keeps the private folders of projects without a repository off the website.
	PrivateRepositories PrivateRepositoriesFunc
	Agents              lgtmv1connect.AgentServiceHandler
	MCP                 http.Handler
	Voice               http.Handler
	Addons              lgtmv1connect.AddonServiceHandler
	Home                lgtmv1connect.HomeServiceHandler
	Chats               lgtmv1connect.ChatServiceHandler
	Browser             lgtmv1connect.BrowserServiceHandler
	Link                linkv1connect.LinkServiceHandler

	BrowserPages lgtmv1connect.BrowserForwardServiceHandler

	// Work is the board of each project: sprints, tasks, posts and the workflow. GetServer lists it
	// when it is mounted.
	Work lgtmv1connect.WorkServiceHandler
	// Reviews answers the three review calls of WorkService beside Work: WatchReviews,
	// DecideStatement and ApproveReviewRound. It is mounted only with Work.
	Reviews ReviewHandler
	// Connections is the owner's GitHub accounts. GetServer lists it when it is mounted.
	Connections lgtmv1connect.ConnectionServiceHandler
	// GitHubAppCallback serves browser returns from GitHub after the owner session is checked.
	GitHubAppCallback http.Handler
	// Usage is the limits and token usage of each account. GetServer lists it when it is mounted.
	Usage lgtmv1connect.UsageServiceHandler
	// Requests is the requests that agents wait on, their answers and the permission settings.
	// GetServer lists it when it is mounted.
	Requests lgtmv1connect.RequestServiceHandler
	// SignIns is the harness sign-ins that the server holds. GetServer lists it when it is mounted.
	// Stage 2, part 6.
	SignIns lgtmv1connect.SignInServiceHandler
	// Settings is the service's settings, the server's status, the update check and the restart.
	// GetServer lists it when it is mounted. Stage 2, part 9, sprint B.
	Settings lgtmv1connect.SettingsServiceHandler
	// Notifications is the settings of ntfy, the events, quiet hours, the test and the history of
	// notifications. GetServer lists it when it is mounted. Stage 2, part 9, sprint E.
	Notifications lgtmv1connect.NotificationServiceHandler
	// Files and Git are the files and the Git state of the checkouts, through the machines' service
	// streams. GetServer lists each when it is mounted. Stage 2, part 9.
	Files lgtmv1connect.FileServiceHandler
	Git   lgtmv1connect.GitServiceHandler
	// Workflows is the shipped workflow and the overrides of the service and of each repository,
	// with their versions. GetServer lists it when it is mounted. Stage 2, part 9.
	Workflows lgtmv1connect.WorkflowServiceHandler
	// Tests is the test runs, their definitions and budgets. GetServer lists it when it is
	// mounted. Stage 2, part 11.
	Tests lgtmv1connect.TestServiceHandler
	// Attachments is the files that the owner attaches to a message. GetServer lists it when it is
	// mounted. Stage 2, part 8.
	Attachments lgtmv1connect.AttachmentServiceHandler
	// AgentFiles is the guardrail texts, harness documents, skills, secrets of tool servers, role
	// texts and repository files that agents start with. GetServer lists it when it is mounted.
	// Stage 2, part 10.
	AgentFiles lgtmv1connect.AgentFilesServiceHandler
	// HarnessSettings handles harness setup. Settings owns model assignments.
	HarnessSettings lgtmv1connect.HarnessSettingsServiceHandler
	// Terminals is the terminals that the owner opens on machines. GetServer lists it when it is
	// mounted. Stage 2, part 9, sprint C.
	Terminals lgtmv1connect.TerminalServiceHandler
	// Previews are the running products of projects and repositories, each shown in a frame on a
	// display port. GetServer lists the service when it is mounted. Stage 2, part 9, sprint G.
	Previews lgtmv1connect.PreviewServiceHandler
	// Actions runs the action files of projects and repositories. GetServer lists it when it is
	// mounted. Stage 2, part 9, sprint F.
	Actions lgtmv1connect.ActionServiceHandler
	// Mockups presents recorded designs and carries the owner's approvals and feedback.
	Mockups     lgtmv1connect.MockupServiceHandler
	DesignRooms lgtmv1connect.DesignRoomServiceHandler
	// Architecture reads the Architecture graph of a repository and runs its analysis. GetServer
	// lists it when it is mounted. Decided on 2026-12-15.
	Architecture lgtmv1connect.ArchitectureServiceHandler
	// Streams mounts StreamService, which carries the website's watches over one shared stream.
	// GetServer lists it when it is mounted.
	Streams bool
	// StreamShutdown ends every shared stream with `unavailable` when it ends, as the server's
	// lifetime ends each direct watch. The server passes its lifetime. Nil never ends.
	StreamShutdown context.Context
	// StreamSessionCheck is how often an idle shared stream checks its session. Zero means 30
	// seconds; a test sets less.
	StreamSessionCheck time.Duration
	// Logger records a panic of a watch on a shared stream, as the server's error log records the
	// panic of a direct call. Nil discards it.
	Logger *slog.Logger
}

// sessionReadMaxBytes bounds every message that the Session service reads, after decompression.
const sessionReadMaxBytes = 32 << 10

// protectedReadMaxBytes bounds each decompressed Project and Agent request by default.
const protectedReadMaxBytes = 32 << 10

// A board can carry 256 paths of 1,024 bytes and 48 focused item identifiers.
// Allow six bytes per input byte for JSON escapes, plus the other board fields.
const architectureBoardReadMaxBytes = 2 << 20

// addonCatalogReadMaxBytes allows for the public list of 8 MiB in base64 and the packages beside it.
const addonCatalogReadMaxBytes = 16 << 20

// addonPackagesReadMaxBytes allows for the manifests of an add-on and of the add-ons it needs.
const addonPackagesReadMaxBytes = 4 << 20

// textReadMaxBytes allows for escaped text and the other fields in a large text request.
const textReadMaxBytes = 256 << 10

// signInSecretReadMaxBytes fits a credentials file encoded in base64 and escaped platform variables.
const signInSecretReadMaxBytes = 512 << 10

// bodyFraming is what a request body may carry beyond its message bound: the five bytes of an
// envelope and the framing of a compressed message whose content fits the bound.
const bodyFraming = 1 << 10

// linkReadLimit bounds ordinary Link messages. Only Open may carry a larger inventory.
const linkReadLimit = linkrevision.MessageBytes

// fileWriteReadMaxBytes allows a save of 1 MiB of text and the other fields of its request.
const fileWriteReadMaxBytes = 1<<20 + 4<<10

// workflowReadMaxBytes is the read limit of a request that carries a whole workflow.
const workflowReadMaxBytes = 200 << 10

// attachmentPartReadMaxBytes allows one part of 1 MiB of an upload and the other fields of its
// request, so that no request can carry more. Stage 2, part 8.
const attachmentPartReadMaxBytes = 1<<20 + 4<<10

// attachmentLinkReadLimit is the read limit of the machine's ReadAttachment, whose request holds
// three identifiers and an offset. Stage 2, part 8.
const attachmentLinkReadLimit = 1 << 10

// terminalWriteReadMaxBytes is the read limit of WriteTerminal, whose input is at most 4,096
// bytes. Stage 2, part 9, sprint C.
const terminalWriteReadMaxBytes = 8 << 10

const healthPath = "/healthz"

// protocolPrefix starts every path of the contract's packages, web and link alike.
const protocolPrefix = "/lgtm."

// The two web procedures that need no session.
var publicProcedures = map[string]bool{
	lgtmv1connect.SessionServiceGetServerProcedure: true,
	lgtmv1connect.SessionServiceSignInProcedure:    true,
}

// The three Session procedures, whose responses must never be cached.
var sessionProcedures = map[string]bool{
	lgtmv1connect.SessionServiceGetServerProcedure: true,
	lgtmv1connect.SessionServiceSignInProcedure:    true,
	lgtmv1connect.SessionServiceSignOutProcedure:   true,
}

// The machine link's procedures, which have their own policy and never pass the web guard.
var linkProcedures = map[string]bool{
	linkv1connect.LinkServiceJoinProcedure:                     true,
	linkv1connect.LinkServiceOpenProcedure:                     true,
	linkv1connect.LinkServiceGetStartInstructionsProcedure:     true,
	linkv1connect.LinkServiceCallToolProcedure:                 true,
	linkv1connect.LinkServiceServeProcedure:                    true,
	linkv1connect.LinkServiceGetSignInProcedure:                true,
	linkv1connect.LinkServiceGetPushTokenProcedure:             true,
	linkv1connect.LinkServicePutSignInProcedure:                true,
	linkv1connect.LinkServiceListSessionBackupTargetsProcedure: true,
	linkv1connect.LinkServicePutSessionBackupProcedure:         true,
	linkv1connect.LinkServiceGetSessionBackupProcedure:         true,
	linkv1connect.LinkServiceHasTestSourceProcedure:            true,
	linkv1connect.LinkServicePutTestSourceProcedure:            true,
	linkv1connect.LinkServiceGetTestSourceProcedure:            true,
	linkv1connect.LinkServiceReadAttachmentProcedure:           true,
	// The agent files and the secrets of a start, stage 2, part 10.
	linkv1connect.LinkServiceGetStartFilesProcedure:   true,
	linkv1connect.LinkServiceGetStartSecretsProcedure: true,
}

// webProcedures holds every generated procedure of the web services.
var webProcedures = map[string]bool{
	lgtmv1connect.DesignRoomServiceOpenDesignRoomProcedure: true,
	lgtmv1connect.DesignRoomServiceSendDesignRoomProcedure: true,
	lgtmv1connect.HomeServiceWatchCommandCentersProcedure:  true,
	lgtmv1connect.HomeServiceSaveCommandCenterProcedure:    true,
	lgtmv1connect.HomeServiceCreateCommandCenterProcedure:  true,
	lgtmv1connect.HomeServiceDeleteCommandCenterProcedure:  true,

	lgtmv1connect.AddonServiceWatchAddonsProcedure:        true,
	lgtmv1connect.AddonServiceAddAddonProcedure:           true,
	lgtmv1connect.AddonServiceAddAddonFromSourceProcedure: true,
	lgtmv1connect.AddonServiceCreateFromTemplateProcedure: true,
	lgtmv1connect.AddonServiceSetAddonOnProcedure:         true,
	lgtmv1connect.AddonServiceSaveAddonKeyProcedure:       true,
	lgtmv1connect.AddonServiceRemoveAddonKeyProcedure:     true,
	lgtmv1connect.AddonServiceReportAddonCatalogProcedure: true,
	lgtmv1connect.AddonServiceUpdateAddonProcedure:        true,
	lgtmv1connect.AddonServiceRefreshFolderAddonProcedure: true,
	lgtmv1connect.AddonServiceRemoveAddonProcedure:        true,
	lgtmv1connect.AddonServiceListMcpCallersProcedure:     true,
	lgtmv1connect.AddonServiceCreateMcpCallerProcedure:    true,
	lgtmv1connect.AddonServiceRevokeMcpCallerProcedure:    true,

	lgtmv1connect.SessionServiceGetServerProcedure: true,
	lgtmv1connect.SessionServiceSignInProcedure:    true,
	lgtmv1connect.SessionServiceSignOutProcedure:   true,

	lgtmv1connect.RunnerServiceWatchRunnersProcedure:            true,
	lgtmv1connect.RunnerServiceGetRunnerEnrollmentProcedure:     true,
	lgtmv1connect.RunnerServiceSetRunnerAccessProcedure:         true,
	lgtmv1connect.RunnerServiceCreateRunnerTokenProcedure:       true,
	lgtmv1connect.RunnerServiceRevokeRunnerTokenProcedure:       true,
	lgtmv1connect.RunnerServiceRequestRunnerInvitationProcedure: true,
	lgtmv1connect.RunnerServiceListRunnerInvitationsProcedure:   true,
	lgtmv1connect.RunnerServiceApproveRunnerInvitationProcedure: true,
	lgtmv1connect.RunnerServiceCancelRunnerInvitationProcedure:  true,
	lgtmv1connect.RunnerServiceApproveRunnerProcedure:           true,
	lgtmv1connect.RunnerServiceRenameRunnerProcedure:            true,
	lgtmv1connect.RunnerServiceScanRunnerHarnessesProcedure:     true,
	lgtmv1connect.RunnerServiceRecheckLocalAccountsProcedure:    true,
	lgtmv1connect.RunnerServiceReconnectRunnerProcedure:         true,
	lgtmv1connect.RunnerServiceRemoveRunnerProcedure:            true,
	lgtmv1connect.RunnerServiceSetResourceUsageProcedure:        true,
	lgtmv1connect.RunnerServiceSetRunnerRolesProcedure:          true,

	lgtmv1connect.ProjectServiceWatchRepositoriesProcedure:  true,
	lgtmv1connect.ProjectServiceInspectFolderProcedure:      true,
	lgtmv1connect.ProjectServiceAddRepositoryProcedure:      true,
	lgtmv1connect.ProjectServiceWatchProjectsProcedure:      true,
	lgtmv1connect.ProjectServiceCreateRepositoryProcedure:   true,
	lgtmv1connect.ProjectServiceListSessionBackupsProcedure: true,
	lgtmv1connect.ProjectServiceCreateProjectProcedure:      true,
	lgtmv1connect.ProjectServiceTrackRepositoryProcedure:    true,
	lgtmv1connect.ProjectServiceUntrackRepositoryProcedure:  true,
	lgtmv1connect.ProjectServiceSetUpRepositoryProcedure:    true,
	lgtmv1connect.ProjectServiceUpdateProjectProcedure:      true,
	lgtmv1connect.ProjectServiceArchiveProjectProcedure:     true,
	lgtmv1connect.ProjectServiceApproveMergeProcedure:       true,
	lgtmv1connect.ProjectServiceDeclineMergeProcedure:       true,
	lgtmv1connect.ProjectServiceReadBaseBranchProcedure:     true,
	lgtmv1connect.ProjectServiceUpdateRepositoryProcedure:   true,
	// The machine for new agents and the grants of a project, stage 2, part 9, sprint I.
	lgtmv1connect.ProjectServiceSetProjectSettingsProcedure: true,
	// The restore and the deletion of a project, stage 2, part 9, sprint B.
	lgtmv1connect.ProjectServiceRestoreProjectProcedure: true,
	lgtmv1connect.ProjectServiceDeleteProjectProcedure:  true,
	// The pause of a project or of one team, 2026-12-29.
	lgtmv1connect.ProjectServicePauseProjectProcedure:  true,
	lgtmv1connect.ProjectServiceResumeProjectProcedure: true,
	// The action on a piece of work of a stall notice, 2026-12-29.
	lgtmv1connect.ProjectServiceActOnStalledWorkProcedure: true,
	// The folder scan and the folder tree of the guided first run of 2026-12-07.
	lgtmv1connect.ProjectServiceScanFoldersProcedure: true,
	lgtmv1connect.ProjectServiceListFoldersProcedure: true,

	// The service's settings, stage 2, part 9, sprint B.
	lgtmv1connect.DiagnosticsServiceSetDiagnosticsProcedure:   true,
	lgtmv1connect.DiagnosticsServiceQueryDiagnosticsProcedure: true,

	lgtmv1connect.SettingsServiceWatchModelDefaultsProcedure:       true,
	lgtmv1connect.SettingsServiceSetModelDefaultsProcedure:         true,
	lgtmv1connect.SettingsServiceWatchServiceSettingsProcedure:     true,
	lgtmv1connect.SettingsServiceSetServiceSettingsProcedure:       true,
	lgtmv1connect.SettingsServiceGetPortableSetupProcedure:         true,
	lgtmv1connect.SettingsServiceRestorePortableSetupProcedure:     true,
	lgtmv1connect.SettingsServiceListSessionReportsProcedure:       true,
	lgtmv1connect.SettingsServiceConfigureSessionReportsProcedure:  true,
	lgtmv1connect.SettingsServiceAddSessionReportProcedure:         true,
	lgtmv1connect.SettingsServiceDeleteSessionReportProcedure:      true,
	lgtmv1connect.SettingsServiceReviewSessionReportsProcedure:     true,
	lgtmv1connect.SettingsServiceApproveSessionSuggestionProcedure: true,
	lgtmv1connect.SettingsServiceDismissSessionSuggestionProcedure: true,
	lgtmv1connect.SettingsServiceGetServerStatusProcedure:          true,
	lgtmv1connect.SettingsServiceCheckForUpdateProcedure:           true,
	lgtmv1connect.SettingsServiceRestartServerProcedure:            true,

	// The notifications, stage 2, part 9, sprint E.
	lgtmv1connect.NotificationServiceWatchNotificationSettingsProcedure: true,
	lgtmv1connect.NotificationServiceSetNotificationSettingsProcedure:   true,
	lgtmv1connect.NotificationServiceSendTestNotificationProcedure:      true,
	lgtmv1connect.NotificationServiceWatchNotificationsProcedure:        true,
	lgtmv1connect.NotificationServiceRetryNotificationProcedure:         true,
	lgtmv1connect.NotificationServiceMarkNotificationsReadProcedure:     true,

	lgtmv1connect.BrowserForwardServiceReadBrowserPageProcedure: true,

	lgtmv1connect.BrowserServiceOpenBrowserProcedure:   true,
	lgtmv1connect.BrowserServiceListenBrowserProcedure: true,
	lgtmv1connect.BrowserServicePollBrowserProcedure:   true,
	lgtmv1connect.BrowserServiceAnswerBrowserProcedure: true,
	lgtmv1connect.BrowserServiceCloseBrowserProcedure:  true,

	lgtmv1connect.ChatServiceListChatsProcedure:        true,
	lgtmv1connect.ChatServiceCreateChatProcedure:       true,
	lgtmv1connect.ChatServiceRenameChatProcedure:       true,
	lgtmv1connect.ChatServiceGetReadUpProcedure:        true,
	lgtmv1connect.ChatServiceSetReadUpProcedure:        true,
	lgtmv1connect.ChatServiceProposePromotionProcedure: true,
	lgtmv1connect.ChatServiceAnswerPromotionProcedure:  true,

	lgtmv1connect.AgentServiceWatchAgentsProcedure:         true,
	lgtmv1connect.AgentServiceWatchThreadProcedure:         true,
	lgtmv1connect.AgentServiceWatchHarnessChoicesProcedure: true,
	lgtmv1connect.AgentServiceSendMessageProcedure:         true,
	lgtmv1connect.AgentServiceRequestHandoffProcedure:      true,
	lgtmv1connect.AgentServiceCancelReplyProcedure:         true,
	lgtmv1connect.AgentServiceStopAgentProcedure:           true,
	lgtmv1connect.AgentServiceResumeAgentProcedure:         true,
	lgtmv1connect.AgentServiceListThreadItemsProcedure:     true,
	lgtmv1connect.AgentServiceGetToolOutputProcedure:       true,
	lgtmv1connect.AgentServiceSetAgentLevelProcedure:       true,
	// The extras of a conversation, stage 2, part 8.
	lgtmv1connect.AgentServiceSetAgentChoicesProcedure: true,
	lgtmv1connect.AgentServiceCompactAgentProcedure:    true,
	// The change of run mode, the interactive parity design.
	lgtmv1connect.AgentServiceChangeAgentRunModeProcedure: true,

	lgtmv1connect.MockupServiceWatchMockupsProcedure:        true,
	lgtmv1connect.MockupServiceOpenMockFrameProcedure:       true,
	lgtmv1connect.MockupServiceReleaseMockFrameProcedure:    true,
	lgtmv1connect.MockupServiceApproveScreenProcedure:       true,
	lgtmv1connect.MockupServiceApproveDesignProcedure:       true,
	lgtmv1connect.MockupServiceSendMockFeedbackProcedure:    true,
	lgtmv1connect.MockupServiceMarkMockChangesSeenProcedure: true,
	lgtmv1connect.MockupServiceWatchDesignFileProcedure:     true,
	lgtmv1connect.MockupServiceCreateDesignFileProcedure:    true,
	lgtmv1connect.MockupServiceOpenDesignEditorProcedure:    true,
	lgtmv1connect.MockupServiceOpenDesignFlowFrameProcedure: true,

	lgtmv1connect.ArchitectureServiceWatchArchitectureProcedure:            true,
	lgtmv1connect.ArchitectureServiceEstimateArchitectureAnalysisProcedure: true,
	lgtmv1connect.ArchitectureServiceStartArchitectureAnalysisProcedure:    true,
	lgtmv1connect.ArchitectureServiceCancelArchitectureAnalysisProcedure:   true,
	lgtmv1connect.ArchitectureServiceDecideImportDiscoveryProcedure:        true,
	lgtmv1connect.ArchitectureServiceGetArchitectureGraphProcedure:         true,
	lgtmv1connect.ArchitectureServiceGetArchitectureBoardProcedure:         true,
	lgtmv1connect.ArchitectureServiceGetArchitectureItemProcedure:          true,
	lgtmv1connect.ArchitectureServiceGetArchitectureConnectionProcedure:    true,
	lgtmv1connect.ArchitectureServiceSearchArchitectureProcedure:           true,
	lgtmv1connect.ArchitectureServiceTraceArchitecturePathProcedure:        true,
	lgtmv1connect.ArchitectureServiceSaveArchitectureCorrectionProcedure:   true,
	lgtmv1connect.ArchitectureServiceRemoveArchitectureCorrectionProcedure: true,
	lgtmv1connect.ArchitectureServiceAskArchitectureProcedure:              true,
	lgtmv1connect.ArchitectureServiceExportArchitectureProcedure:           true,
	lgtmv1connect.ArchitectureServiceGetArchitectureSystemProcedure:        true,
	lgtmv1connect.ArchitectureServiceStartArchitectureBlueprintProcedure:   true,
	lgtmv1connect.ArchitectureServiceUndoArchitectureBlueprintProcedure:    true,
	lgtmv1connect.ArchitectureServiceStartArchitectureReviewProcedure:      true,
	lgtmv1connect.ArchitectureServiceSetArchitectureMapForAgentsProcedure:  true,

	lgtmv1connect.PreviewServiceWatchPreviewsProcedure:      true,
	lgtmv1connect.PreviewServiceFindPreviewsProcedure:       true,
	lgtmv1connect.PreviewServiceStartFoundPreviewsProcedure: true,
	lgtmv1connect.PreviewServiceStartPreviewProcedure:       true,
	lgtmv1connect.PreviewServiceStopPreviewProcedure:        true,
	lgtmv1connect.PreviewServiceOpenPreviewProcedure:        true,
	lgtmv1connect.PreviewServiceReleasePreviewProcedure:     true,
	lgtmv1connect.PreviewServiceSavePreviewProcedure:        true,
	lgtmv1connect.PreviewServiceRemovePreviewProcedure:      true,

	lgtmv1connect.ActionServiceListActionsProcedure:               true,
	lgtmv1connect.ActionServiceSetActionApprovalProcedure:         true,
	lgtmv1connect.ActionServiceRunActionProcedure:                 true,
	lgtmv1connect.ActionServiceCancelActionRunProcedure:           true,
	lgtmv1connect.ActionServiceWatchActionRunsProcedure:           true,
	lgtmv1connect.ActionServiceReadActionLogProcedure:             true,
	lgtmv1connect.ActionServiceGetMergeEvidenceProcedure:          true,
	lgtmv1connect.ActionServiceGetRepositoryFullRunTrendProcedure: true,

	lgtmv1connect.WorkServiceWatchSprintsProcedure:          true,
	lgtmv1connect.WorkServiceWatchTasksProcedure:            true,
	lgtmv1connect.WorkServiceWatchChannelsProcedure:         true,
	lgtmv1connect.WorkServiceWatchPostsProcedure:            true,
	lgtmv1connect.WorkServiceListPostsProcedure:             true,
	lgtmv1connect.WorkServiceCreatePostProcedure:            true,
	lgtmv1connect.WorkServiceSetPostAnsweredProcedure:       true,
	lgtmv1connect.WorkServicePurgePostProcedure:             true,
	lgtmv1connect.WorkServiceMarkChannelReadProcedure:       true,
	lgtmv1connect.WorkServiceMoveSprintProcedure:            true,
	lgtmv1connect.WorkServiceRankSprintProcedure:            true,
	lgtmv1connect.WorkServiceAddTaskProcedure:               true,
	lgtmv1connect.WorkServiceGetWorkflowProcedure:           true,
	lgtmv1connect.WorkServiceOverrideImportFindingProcedure: true,
	lgtmv1connect.WorkServiceGetImportProgressProcedure:     true,
	lgtmv1connect.WorkServiceEndImportProcedure:             true,
	lgtmv1connect.WorkServiceWatchTeamsProcedure:            true,
	lgtmv1connect.WorkServiceDeleteTeamProcedure:            true,
	lgtmv1connect.WorkServiceWatchProjectStagesProcedure:    true,
	lgtmv1connect.WorkServiceAgreeEndResultProcedure:        true,
	lgtmv1connect.WorkServiceReopenEndResultProcedure:       true,
	lgtmv1connect.WorkServiceMoveProjectProcedure:           true,
	lgtmv1connect.WorkServiceWatchReviewsProcedure:          true,
	lgtmv1connect.WorkServiceDecideStatementProcedure:       true,
	lgtmv1connect.WorkServiceApproveReviewRoundProcedure:    true,
	// A team's need-to-know, stage 2, part 9, sprint I.
	lgtmv1connect.WorkServiceSetTeamNeedToKnowProcedure: true,

	lgtmv1connect.ConnectionServiceListGitHubAccountsProcedure:       true,
	lgtmv1connect.ConnectionServiceConnectGitHubProcedure:            true,
	lgtmv1connect.ConnectionServiceDisconnectGitHubProcedure:         true,
	lgtmv1connect.ConnectionServiceListGitHubPullsProcedure:          true,
	lgtmv1connect.ConnectionServicePrepareGitHubReviewProcedure:      true,
	lgtmv1connect.ConnectionServiceSubmitGitHubReviewProcedure:       true,
	lgtmv1connect.ConnectionServiceSearchGitHubRepositoriesProcedure: true,
	lgtmv1connect.ConnectionServiceStartGitHubAppProcedure:           true,
	lgtmv1connect.ConnectionServiceAuthorizeGitHubAppProcedure:       true,
	// The device sign-in of the guided first run of 2026-12-07.
	lgtmv1connect.ConnectionServiceStartGitHubSignInProcedure:  true,
	lgtmv1connect.ConnectionServiceGetGitHubSignInProcedure:    true,
	lgtmv1connect.ConnectionServiceCancelGitHubSignInProcedure: true,

	lgtmv1connect.UsageServiceWatchAccountUsageProcedure:            true,
	lgtmv1connect.UsageServiceClearAccountUsageRestrictionProcedure: true,
	lgtmv1connect.UsageServiceGetUsageProcedure:                     true,
	lgtmv1connect.UsageServiceListUsageFindingsProcedure:            true,
	lgtmv1connect.UsageServiceActOnUsageFindingProcedure:            true,

	lgtmv1connect.SignInServiceListRegistryAgentsProcedure:  true,
	lgtmv1connect.SignInServiceWatchSignInsProcedure:        true,
	lgtmv1connect.SignInServiceAddSignInProcedure:           true,
	lgtmv1connect.SignInServiceReplaceSignInSecretProcedure: true,
	lgtmv1connect.SignInServiceUpdateSignInProcedure:        true,
	lgtmv1connect.SignInServiceRemoveSignInProcedure:        true,
	lgtmv1connect.SignInServiceCheckSignInProcedure:         true,
	lgtmv1connect.SignInServiceStartMachineSignInProcedure:  true,
	lgtmv1connect.SignInServiceCancelMachineSignInProcedure: true,
	lgtmv1connect.SignInServiceFollowSignInOutputProcedure:  true,
	lgtmv1connect.SignInServiceSendSignInInputProcedure:     true,
	lgtmv1connect.SignInServiceSignOutProcedure:             true,
	lgtmv1connect.SignInServiceSetMachinePreferredProcedure: true,
	lgtmv1connect.SignInServiceWatchSignInMethodsProcedure:  true,

	lgtmv1connect.RequestServiceWatchRequestsProcedure:            true,
	lgtmv1connect.RequestServiceAnswerRequestProcedure:            true,
	lgtmv1connect.RequestServiceGetImportExtrasInventoryProcedure: true,
	lgtmv1connect.RequestServiceFinishImportExtrasProcedure:       true,
	lgtmv1connect.RequestServiceReopenImportChoiceProcedure:       true,
	lgtmv1connect.RequestServiceWatchPermissionSettingsProcedure:  true,
	lgtmv1connect.RequestServiceSetPermissionSettingsProcedure:    true,
	lgtmv1connect.RequestServiceWatchRulesProcedure:               true,
	lgtmv1connect.RequestServiceRemoveRuleProcedure:               true,

	lgtmv1connect.StreamServiceOpenStreamsProcedure: true,
	lgtmv1connect.StreamServiceStartStreamProcedure: true,
	lgtmv1connect.StreamServiceStopStreamProcedure:  true,

	// The checkouts, stage 2, part 9.
	lgtmv1connect.FileServiceListCheckoutsProcedure:   true,
	lgtmv1connect.FileServiceRepositorySetupProcedure: true,
	lgtmv1connect.FileServiceListFolderProcedure:      true,
	lgtmv1connect.FileServiceSearchFilesProcedure:     true,
	lgtmv1connect.FileServiceReadFileProcedure:        true,
	lgtmv1connect.FileServiceWriteFileProcedure:       true,
	lgtmv1connect.FileServiceCreateEntryProcedure:     true,
	lgtmv1connect.FileServiceRenameEntryProcedure:     true,
	lgtmv1connect.FileServiceDeleteEntryProcedure:     true,
	// The labels on files and the archive of scratch files, stage 2, part 9, sprint J.
	lgtmv1connect.FileServiceSetFileLabelProcedure:    true,
	lgtmv1connect.FileServiceWatchFileLabelsProcedure: true,
	lgtmv1connect.FileServiceListArchiveProcedure:     true,
	lgtmv1connect.FileServiceRestoreArchivedProcedure: true,

	lgtmv1connect.GitServiceGetGitStatusProcedure:     true,
	lgtmv1connect.GitServiceOperateGitRemoteProcedure: true,
	lgtmv1connect.GitServiceGetGitDiffProcedure:       true,
	lgtmv1connect.GitServiceListCommitsProcedure:      true,
	lgtmv1connect.GitServiceGetCommitProcedure:        true,
	lgtmv1connect.GitServiceStageFilesProcedure:       true,
	lgtmv1connect.GitServiceDiscardChangesProcedure:   true,
	lgtmv1connect.GitServiceCommitChangesProcedure:    true,
	lgtmv1connect.GitServiceUpdateFromBaseProcedure:   true,
	lgtmv1connect.GitServiceCheckIntegrationProcedure: true,
	lgtmv1connect.GitServiceIntegrateTeamProcedure:    true,
	lgtmv1connect.GitServiceGetConflictProcedure:      true,
	lgtmv1connect.GitServiceResolveConflictProcedure:  true,
	lgtmv1connect.GitServiceFinishMergeProcedure:      true,
	// The generated commit message, stage 2, part 9, sprint B.
	lgtmv1connect.GitServiceGenerateCommitMessageProcedure: true,

	lgtmv1connect.WorkflowServiceListDefinitionsProcedure:           true,
	lgtmv1connect.WorkflowServiceGetDefinitionProcedure:             true,
	lgtmv1connect.WorkflowServiceCheckDefinitionProcedure:           true,
	lgtmv1connect.WorkflowServiceSaveDefinitionProcedure:            true,
	lgtmv1connect.WorkflowServiceDecideDefinitionProcedure:          true,
	lgtmv1connect.WorkflowServiceReadRepositoryDefinitionsProcedure: true,
	lgtmv1connect.WorkflowServiceWriteDefinitionFilesProcedure:      true,
	lgtmv1connect.WorkflowServiceListSuggestedChangesProcedure:      true,
	lgtmv1connect.WorkflowServiceListAgentActionsProcedure:          true,
	lgtmv1connect.WorkflowServiceChooseWorkflowProcedure:            true,
	lgtmv1connect.WorkflowServiceGetRunProfileProcedure:             true,
	lgtmv1connect.WorkflowServiceWatchWorkflowRunProcedure:          true,
	lgtmv1connect.WorkflowServiceDecideStepProcedure:                true,
	lgtmv1connect.WorkflowServiceRetryStepProcedure:                 true,
	lgtmv1connect.WorkflowServiceCancelQueuedStartProcedure:         true,

	// The terminals, stage 2, part 9, sprint C.
	lgtmv1connect.TerminalServiceWatchTerminalsProcedure:      true,
	lgtmv1connect.TerminalServiceOpenTerminalProcedure:        true,
	lgtmv1connect.TerminalServiceAttachTerminalProcedure:      true,
	lgtmv1connect.TerminalServiceWriteTerminalProcedure:       true,
	lgtmv1connect.TerminalServiceUploadTerminalImageProcedure: true,
	lgtmv1connect.TerminalServiceReportTerminalViewProcedure:  true,
	lgtmv1connect.TerminalServiceResizeTerminalProcedure:      true,
	lgtmv1connect.TerminalServiceTakeOverTerminalProcedure:    true,
	lgtmv1connect.TerminalServiceRenameTerminalProcedure:      true,
	lgtmv1connect.TerminalServiceCloseTerminalProcedure:       true,

	// The test runs, stage 2, part 11.
	lgtmv1connect.TestServiceWatchTestRunsProcedure:      true,
	lgtmv1connect.TestServiceGetTestRunProcedure:         true,
	lgtmv1connect.TestServiceListTestResultsProcedure:    true,
	lgtmv1connect.TestServiceWatchTestBellProcedure:      true,
	lgtmv1connect.TestServiceStartTestRunProcedure:       true,
	lgtmv1connect.TestServiceStopTestRunProcedure:        true,
	lgtmv1connect.TestServiceGetTestSettingsProcedure:    true,
	lgtmv1connect.TestServiceDecideTestProposalProcedure: true,
	lgtmv1connect.TestServiceSetTestBudgetsProcedure:     true,
	lgtmv1connect.TestServiceGetTestTrendProcedure:       true,

	// The attachments of a message, stage 2, part 8.
	lgtmv1connect.AttachmentServiceCreateAttachmentProcedure:   true,
	lgtmv1connect.AttachmentServicePutAttachmentPartProcedure:  true,
	lgtmv1connect.AttachmentServiceReadAttachmentPartProcedure: true,

	// The agent files, stage 2, part 10.
	lgtmv1connect.AgentFilesServiceWatchLevelProcedure:                  true,
	lgtmv1connect.AgentFilesServiceSaveTextProcedure:                    true,
	lgtmv1connect.AgentFilesServiceSaveDocumentProcedure:                true,
	lgtmv1connect.AgentFilesServiceSaveSkillProcedure:                   true,
	lgtmv1connect.AgentFilesServiceRemoveSkillProcedure:                 true,
	lgtmv1connect.AgentFilesServiceWatchToolSecretsProcedure:            true,
	lgtmv1connect.AgentFilesServiceSetToolSecretProcedure:               true,
	lgtmv1connect.AgentFilesServiceRemoveToolSecretProcedure:            true,
	lgtmv1connect.AgentFilesServiceWatchRoleTextsProcedure:              true,
	lgtmv1connect.AgentFilesServiceSaveRoleTextProcedure:                true,
	lgtmv1connect.AgentFilesServiceGetAgentSetupProcedure:               true,
	lgtmv1connect.AgentFilesServiceListLevelHistoryProcedure:            true,
	lgtmv1connect.AgentFilesServiceGetLevelRevisionProcedure:            true,
	lgtmv1connect.AgentFilesServiceRestoreLevelRevisionProcedure:        true,
	lgtmv1connect.AgentFilesServiceRestartChangedAgentsProcedure:        true,
	lgtmv1connect.AgentFilesServiceListRepositoryFileApprovalsProcedure: true,
	lgtmv1connect.AgentFilesServiceApproveRepositoryFileProcedure:       true,
	lgtmv1connect.AgentFilesServiceRefuseRepositoryFileProcedure:        true,

	// The harness settings and model rows, stage 2, part 10.
	lgtmv1connect.HarnessSettingsServiceWatchHarnessSettingsProcedure: true,
	lgtmv1connect.HarnessSettingsServiceSetHarnessSettingsProcedure:   true,
	lgtmv1connect.HarnessSettingsServiceInstallHarnessProcedure:       true,
	lgtmv1connect.HarnessSettingsServiceFollowHarnessInstallProcedure: true,
	lgtmv1connect.HarnessSettingsServiceUpdateHarnessProcedure:        true,
	lgtmv1connect.HarnessSettingsServiceFollowHarnessUpdateProcedure:  true,
	lgtmv1connect.HarnessSettingsServiceRetryHarnessUpdateProcedure:   true,
	lgtmv1connect.HarnessSettingsServiceReadOwnSettingsProcedure:      true,
}

// workProcedures holds every procedure of WorkService. The parts of the board answer them, and a
// call of a later part answers "unimplemented" until its part lands.
var workProcedures = []string{
	lgtmv1connect.WorkServiceWatchSprintsProcedure,
	lgtmv1connect.WorkServiceWatchTasksProcedure,
	lgtmv1connect.WorkServiceWatchChannelsProcedure,
	lgtmv1connect.WorkServiceWatchPostsProcedure,
	lgtmv1connect.WorkServiceListPostsProcedure,
	lgtmv1connect.WorkServiceCreatePostProcedure,
	lgtmv1connect.WorkServiceSetPostAnsweredProcedure,
	lgtmv1connect.WorkServicePurgePostProcedure,
	lgtmv1connect.WorkServiceMarkChannelReadProcedure,
	lgtmv1connect.WorkServiceMoveSprintProcedure,
	lgtmv1connect.WorkServiceRankSprintProcedure,
	lgtmv1connect.WorkServiceAddTaskProcedure,
	lgtmv1connect.WorkServiceGetWorkflowProcedure,
	lgtmv1connect.WorkServiceOverrideImportFindingProcedure,
	lgtmv1connect.WorkServiceGetImportProgressProcedure,
	lgtmv1connect.WorkServiceEndImportProcedure,
	lgtmv1connect.WorkServiceWatchTeamsProcedure,
	lgtmv1connect.WorkServiceDeleteTeamProcedure,
	lgtmv1connect.WorkServiceWatchProjectStagesProcedure,
	lgtmv1connect.WorkServiceAgreeEndResultProcedure,
	lgtmv1connect.WorkServiceReopenEndResultProcedure,
	lgtmv1connect.WorkServiceMoveProjectProcedure,
	lgtmv1connect.WorkServiceWatchReviewsProcedure,
	lgtmv1connect.WorkServiceDecideStatementProcedure,
	lgtmv1connect.WorkServiceApproveReviewRoundProcedure,
	// A team's need-to-know, stage 2, part 9, sprint I.
	lgtmv1connect.WorkServiceSetTeamNeedToKnowProcedure,
}

// The request headers that a browser may send on a web procedure, in canonical form.
var allowedRequestHeaders = map[string]bool{
	"Content-Type":             true,
	"Connect-Protocol-Version": true,
	"Connect-Timeout-Ms":       true,
	"Connect-Accept-Encoding":  true,
	"Connect-Content-Encoding": true,
	"Grpc-Timeout":             true,
	"X-Grpc-Web":               true,
	"X-User-Agent":             true,
	"Lgtm-Request-Key":         true,
}

const exposedResponseHeaders = "Grpc-Status, Grpc-Message, Grpc-Status-Details-Bin"

const notImplemented = "This call is not implemented."

const originRefused = "This website origin is not allowed."

type router struct {
	sessions    *auth.Sessions
	checkOrigin func(*http.Request) (auth.CookieMode, error)
	errors      *connect.ErrorWriter
	web         map[string]http.Handler
	link        http.Handler
	unsupported http.Handler

	mcp               http.Handler
	voice             http.Handler
	githubAppCallback http.Handler
}

// NewHandler serves readiness, the web services behind the origin gate and the session guard,
// and the machine link.
func NewHandler(options Options) http.Handler {
	protocol := connect.WithRequireConnectProtocolHeader()
	checkOrigin := options.CheckOrigin
	if checkOrigin == nil {
		checkOrigin = options.Origins.Check
	}
	r := &router{
		sessions:    options.Sessions,
		checkOrigin: checkOrigin,
		errors:      connect.NewErrorWriter(protocol),
		web:         make(map[string]http.Handler),

		mcp:               options.MCP,
		voice:             options.Voice,
		githubAppCallback: options.GitHubAppCallback,
	}
	r.unsupported = http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		r.writeError(w, req, connect.NewError(connect.CodeUnimplemented, errors.New(notImplemented)))
	})

	// The session gate runs after Connect starts the protocol deadline and before it reads a message.
	guard := connect.WithRequestGate(r.sessionGate)
	// Each web procedure reads at most its bound, which the router's body cap reads too.
	readLimit := connect.WithConditionalHandlerOptions(func(spec connect.Spec) []connect.HandlerOption {
		return []connect.HandlerOption{connect.WithReadMaxBytes(webReadMaxBytes(spec.Procedure))}
	})
	if options.PrivateRepositories != nil {
		guard = connect.WithHandlerOptions(guard, connect.WithInterceptors(privateRepositories{options.PrivateRepositories}))
	}
	if options.Session != nil {
		_, handler := lgtmv1connect.NewSessionServiceHandler(options.Session,
			protocol, guard, readLimit, redactMalformedJSON(messageMalformed))
		r.register(handler, lgtmv1connect.SessionServiceGetServerProcedure,
			lgtmv1connect.SessionServiceSignInProcedure, lgtmv1connect.SessionServiceSignOutProcedure)
	}
	if options.Clients != nil {
		_, handler := lgtmv1connect.NewRunnerServiceHandler(redactingRunnerService{options.Clients},
			protocol, guard, readLimit, redactMalformedJSON(messageMalformed))
		r.register(transport.WithWriteDeadline(handler),
			lgtmv1connect.RunnerServiceWatchRunnersProcedure,
			lgtmv1connect.RunnerServiceGetRunnerEnrollmentProcedure,
			lgtmv1connect.RunnerServiceSetRunnerAccessProcedure,
			lgtmv1connect.RunnerServiceCreateRunnerTokenProcedure,
			lgtmv1connect.RunnerServiceRevokeRunnerTokenProcedure,
			lgtmv1connect.RunnerServiceRequestRunnerInvitationProcedure,
			lgtmv1connect.RunnerServiceListRunnerInvitationsProcedure,
			lgtmv1connect.RunnerServiceApproveRunnerInvitationProcedure,
			lgtmv1connect.RunnerServiceCancelRunnerInvitationProcedure,
			lgtmv1connect.RunnerServiceApproveRunnerProcedure,
			lgtmv1connect.RunnerServiceRenameRunnerProcedure,
			lgtmv1connect.RunnerServiceScanRunnerHarnessesProcedure,
			lgtmv1connect.RunnerServiceRecheckLocalAccountsProcedure,
			lgtmv1connect.RunnerServiceReconnectRunnerProcedure,
			lgtmv1connect.RunnerServiceRemoveRunnerProcedure,
			lgtmv1connect.RunnerServiceSetResourceUsageProcedure,
			lgtmv1connect.RunnerServiceSetRunnerRolesProcedure)
	}
	webDecoding := connect.WithConditionalHandlerOptions(func(spec connect.Spec) []connect.HandlerOption {
		switch spec.Procedure {
		case lgtmv1connect.ProjectServiceWatchRepositoriesProcedure,
			lgtmv1connect.ProjectServiceInspectFolderProcedure,
			lgtmv1connect.ProjectServiceAddRepositoryProcedure,
			lgtmv1connect.ProjectServiceScanFoldersProcedure,
			lgtmv1connect.ProjectServiceListFoldersProcedure:
			return []connect.HandlerOption{redactMalformedJSON(messageMalformed)}
		default:
			return []connect.HandlerOption{redactMalformedWebBody()}
		}
	})
	if options.Projects != nil {
		_, handler := lgtmv1connect.NewProjectServiceHandler(redactingProjectService{options.Projects},
			protocol, guard, readLimit, webDecoding)
		r.register(transport.WithWriteDeadline(handler),
			lgtmv1connect.ProjectServiceWatchRepositoriesProcedure,
			lgtmv1connect.ProjectServiceInspectFolderProcedure,
			lgtmv1connect.ProjectServiceAddRepositoryProcedure,
			lgtmv1connect.ProjectServiceWatchProjectsProcedure,
			lgtmv1connect.ProjectServiceCreateRepositoryProcedure,
			lgtmv1connect.ProjectServiceListSessionBackupsProcedure,
			lgtmv1connect.ProjectServiceCreateProjectProcedure,
			// Stage 1, part 5: the repositories in full.
			lgtmv1connect.ProjectServiceTrackRepositoryProcedure,
			lgtmv1connect.ProjectServiceUntrackRepositoryProcedure,
			lgtmv1connect.ProjectServiceSetUpRepositoryProcedure,
			lgtmv1connect.ProjectServiceUpdateProjectProcedure,
			lgtmv1connect.ProjectServiceArchiveProjectProcedure,
			lgtmv1connect.ProjectServiceApproveMergeProcedure,
			lgtmv1connect.ProjectServiceDeclineMergeProcedure,
			lgtmv1connect.ProjectServiceReadBaseBranchProcedure,
			// Issue 1885: the owner's correction of a repository's main branch.
			lgtmv1connect.ProjectServiceUpdateRepositoryProcedure,
			// Stage 2, part 9, sprint I: the machine for new agents and the grants of a project.
			lgtmv1connect.ProjectServiceSetProjectSettingsProcedure,
			// Stage 2, part 9, sprint B: the restore and the deletion of a project.
			lgtmv1connect.ProjectServiceRestoreProjectProcedure,
			lgtmv1connect.ProjectServiceDeleteProjectProcedure,
			// The pause of a project or of one team, 2026-12-29.
			lgtmv1connect.ProjectServicePauseProjectProcedure,
			lgtmv1connect.ProjectServiceResumeProjectProcedure,
			// The action on a piece of work of a stall notice, 2026-12-29.
			lgtmv1connect.ProjectServiceActOnStalledWorkProcedure,
			// The guided first run of 2026-12-07: the folder scan and the folder tree.
			lgtmv1connect.ProjectServiceScanFoldersProcedure,
			lgtmv1connect.ProjectServiceListFoldersProcedure)
	}
	if options.BrowserPages != nil {
		_, handler := lgtmv1connect.NewBrowserForwardServiceHandler(options.BrowserPages, protocol, guard, readLimit, webDecoding)
		r.register(transport.WithWriteDeadline(handler), lgtmv1connect.BrowserForwardServiceReadBrowserPageProcedure)
	}
	if options.Browser != nil {
		_, handler := lgtmv1connect.NewBrowserServiceHandler(options.Browser, protocol, guard, readLimit, webDecoding)
		r.register(transport.WithWriteDeadline(handler),
			lgtmv1connect.BrowserServiceOpenBrowserProcedure,
			lgtmv1connect.BrowserServiceListenBrowserProcedure,
			lgtmv1connect.BrowserServicePollBrowserProcedure,
			lgtmv1connect.BrowserServiceAnswerBrowserProcedure,
			lgtmv1connect.BrowserServiceCloseBrowserProcedure)
	}
	if options.Addons != nil {
		_, handler := lgtmv1connect.NewAddonServiceHandler(options.Addons, protocol, guard, readLimit, redactMalformedWebBody())
		r.register(transport.WithWriteDeadline(handler),
			lgtmv1connect.AddonServiceWatchAddonsProcedure,
			lgtmv1connect.AddonServiceAddAddonProcedure,
			lgtmv1connect.AddonServiceAddAddonFromSourceProcedure,
			lgtmv1connect.AddonServiceCreateFromTemplateProcedure,
			lgtmv1connect.AddonServiceSetAddonOnProcedure,
			lgtmv1connect.AddonServiceSaveAddonKeyProcedure,
			lgtmv1connect.AddonServiceRemoveAddonKeyProcedure,
			lgtmv1connect.AddonServiceReportAddonCatalogProcedure,
			lgtmv1connect.AddonServiceUpdateAddonProcedure,
			lgtmv1connect.AddonServiceRefreshFolderAddonProcedure,
			lgtmv1connect.AddonServiceRemoveAddonProcedure,
			lgtmv1connect.AddonServiceListMcpCallersProcedure,
			lgtmv1connect.AddonServiceCreateMcpCallerProcedure,
			lgtmv1connect.AddonServiceRevokeMcpCallerProcedure)
	}
	if options.Home != nil {
		_, handler := lgtmv1connect.NewHomeServiceHandler(options.Home, protocol, guard, readLimit, redactMalformedWebBody())
		r.register(transport.WithWriteDeadline(handler),
			lgtmv1connect.HomeServiceWatchCommandCentersProcedure,
			lgtmv1connect.HomeServiceSaveCommandCenterProcedure,
			lgtmv1connect.HomeServiceCreateCommandCenterProcedure,
			lgtmv1connect.HomeServiceDeleteCommandCenterProcedure)
	}
	if options.Chats != nil {
		_, handler := lgtmv1connect.NewChatServiceHandler(options.Chats, protocol, guard, readLimit, webDecoding)
		r.register(transport.WithWriteDeadline(handler),
			lgtmv1connect.ChatServiceListChatsProcedure,
			lgtmv1connect.ChatServiceCreateChatProcedure,
			lgtmv1connect.ChatServiceRenameChatProcedure,
			lgtmv1connect.ChatServiceGetReadUpProcedure,
			lgtmv1connect.ChatServiceSetReadUpProcedure,
			lgtmv1connect.ChatServiceProposePromotionProcedure,
			lgtmv1connect.ChatServiceAnswerPromotionProcedure)
	}
	if options.Agents != nil {
		_, handler := lgtmv1connect.NewAgentServiceHandler(redactingAgentService{options.Agents},
			protocol, guard, readLimit, webDecoding)
		r.register(transport.WithWriteDeadline(handler),
			lgtmv1connect.AgentServiceWatchAgentsProcedure,
			lgtmv1connect.AgentServiceWatchThreadProcedure,
			lgtmv1connect.AgentServiceWatchHarnessChoicesProcedure,
			lgtmv1connect.AgentServiceSendMessageProcedure,
			lgtmv1connect.AgentServiceRequestHandoffProcedure,
			lgtmv1connect.AgentServiceCancelReplyProcedure,
			lgtmv1connect.AgentServiceStopAgentProcedure,
			lgtmv1connect.AgentServiceResumeAgentProcedure,
			lgtmv1connect.AgentServiceListThreadItemsProcedure,
			lgtmv1connect.AgentServiceGetToolOutputProcedure,
			lgtmv1connect.AgentServiceSetAgentLevelProcedure,
			lgtmv1connect.AgentServiceSetAgentChoicesProcedure,
			lgtmv1connect.AgentServiceCompactAgentProcedure,
			lgtmv1connect.AgentServiceChangeAgentRunModeProcedure)
	}
	if options.Connections != nil {
		// The redacting decoder keeps a token in a malformed body out of the error's sentence.
		_, handler := lgtmv1connect.NewConnectionServiceHandler(options.Connections,
			protocol, guard, readLimit, redactMalformedWebBody())
		r.register(transport.WithWriteDeadline(handler),
			lgtmv1connect.ConnectionServiceListGitHubAccountsProcedure,
			lgtmv1connect.ConnectionServiceConnectGitHubProcedure,
			lgtmv1connect.ConnectionServiceDisconnectGitHubProcedure,
			lgtmv1connect.ConnectionServiceListGitHubPullsProcedure,
			lgtmv1connect.ConnectionServicePrepareGitHubReviewProcedure,
			lgtmv1connect.ConnectionServiceSubmitGitHubReviewProcedure,
			lgtmv1connect.ConnectionServiceSearchGitHubRepositoriesProcedure,
			lgtmv1connect.ConnectionServiceStartGitHubAppProcedure,
			lgtmv1connect.ConnectionServiceAuthorizeGitHubAppProcedure,
			// The device sign-in of the guided first run of 2026-12-07.
			lgtmv1connect.ConnectionServiceStartGitHubSignInProcedure,
			lgtmv1connect.ConnectionServiceGetGitHubSignInProcedure,
			lgtmv1connect.ConnectionServiceCancelGitHubSignInProcedure)
	}
	if options.Diagnostics != nil {
		_, handler := lgtmv1connect.NewDiagnosticsServiceHandler(options.Diagnostics, protocol, guard, readLimit, redactMalformedWebBody())
		r.register(transport.WithWriteDeadline(handler), lgtmv1connect.DiagnosticsServiceSetDiagnosticsProcedure, lgtmv1connect.DiagnosticsServiceQueryDiagnosticsProcedure)
	}
	if options.Usage != nil {
		_, handler := lgtmv1connect.NewUsageServiceHandler(redactingUsageService{options.Usage},
			protocol, guard, readLimit, redactMalformedWebBody())
		r.register(transport.WithWriteDeadline(handler),
			lgtmv1connect.UsageServiceWatchAccountUsageProcedure,
			lgtmv1connect.UsageServiceClearAccountUsageRestrictionProcedure,
			lgtmv1connect.UsageServiceGetUsageProcedure,
			lgtmv1connect.UsageServiceListUsageFindingsProcedure,
			lgtmv1connect.UsageServiceActOnUsageFindingProcedure)
	}
	if options.SignIns != nil {
		// The redacting decoder keeps a token in a malformed body out of the error's sentence.
		_, handler := lgtmv1connect.NewSignInServiceHandler(redactingSignInService{options.SignIns},
			protocol, guard, readLimit, redactMalformedWebBody())
		r.register(transport.WithWriteDeadline(handler), signInProcedures...)
	}
	if options.Settings != nil {
		_, handler := lgtmv1connect.NewSettingsServiceHandler(options.Settings,
			protocol, guard, readLimit, redactMalformedWebBody())
		r.register(transport.WithWriteDeadline(handler),
			lgtmv1connect.SettingsServiceWatchModelDefaultsProcedure,
			lgtmv1connect.SettingsServiceSetModelDefaultsProcedure,
			lgtmv1connect.SettingsServiceWatchServiceSettingsProcedure,
			lgtmv1connect.SettingsServiceSetServiceSettingsProcedure,
			lgtmv1connect.SettingsServiceGetPortableSetupProcedure,
			lgtmv1connect.SettingsServiceRestorePortableSetupProcedure,
			lgtmv1connect.SettingsServiceListSessionReportsProcedure,
			lgtmv1connect.SettingsServiceConfigureSessionReportsProcedure,
			lgtmv1connect.SettingsServiceAddSessionReportProcedure,
			lgtmv1connect.SettingsServiceDeleteSessionReportProcedure,
			lgtmv1connect.SettingsServiceReviewSessionReportsProcedure,
			lgtmv1connect.SettingsServiceApproveSessionSuggestionProcedure,
			lgtmv1connect.SettingsServiceDismissSessionSuggestionProcedure,
			lgtmv1connect.SettingsServiceGetServerStatusProcedure,
			lgtmv1connect.SettingsServiceCheckForUpdateProcedure,
			lgtmv1connect.SettingsServiceRestartServerProcedure)
	}
	if options.Notifications != nil {
		// The redacting decoder keeps a token of ntfy in a malformed body out of the error's sentence.
		_, handler := lgtmv1connect.NewNotificationServiceHandler(options.Notifications,
			protocol, guard, readLimit, redactMalformedWebBody())
		r.register(transport.WithWriteDeadline(handler),
			lgtmv1connect.NotificationServiceWatchNotificationSettingsProcedure,
			lgtmv1connect.NotificationServiceSetNotificationSettingsProcedure,
			lgtmv1connect.NotificationServiceSendTestNotificationProcedure,
			lgtmv1connect.NotificationServiceWatchNotificationsProcedure,
			lgtmv1connect.NotificationServiceRetryNotificationProcedure,
			lgtmv1connect.NotificationServiceMarkNotificationsReadProcedure)
	}
	if options.Requests != nil {
		_, handler := lgtmv1connect.NewRequestServiceHandler(redactingRequestService{options.Requests},
			protocol, guard, readLimit, redactMalformedWebBody())
		r.register(transport.WithWriteDeadline(handler),
			lgtmv1connect.RequestServiceWatchRequestsProcedure,
			lgtmv1connect.RequestServiceAnswerRequestProcedure,
			lgtmv1connect.RequestServiceGetImportExtrasInventoryProcedure,
			lgtmv1connect.RequestServiceFinishImportExtrasProcedure,
			lgtmv1connect.RequestServiceReopenImportChoiceProcedure,
			lgtmv1connect.RequestServiceWatchPermissionSettingsProcedure,
			lgtmv1connect.RequestServiceSetPermissionSettingsProcedure,
			lgtmv1connect.RequestServiceWatchRulesProcedure,
			lgtmv1connect.RequestServiceRemoveRuleProcedure)
	}
	if options.Work != nil {
		var work lgtmv1connect.WorkServiceHandler = options.Work
		if options.Reviews != nil {
			work = reviewingWork{WorkServiceHandler: options.Work, reviews: options.Reviews}
		}
		_, handler := lgtmv1connect.NewWorkServiceHandler(work,
			protocol, guard, readLimit, redactMalformedWebBody())
		r.register(transport.WithWriteDeadline(handler), workProcedures...)
	}
	if options.Files != nil {
		_, handler := lgtmv1connect.NewFileServiceHandler(options.Files,
			protocol, guard, readLimit, redactMalformedWebBody())
		r.register(transport.WithWriteDeadline(handler),
			lgtmv1connect.FileServiceListCheckoutsProcedure,
			lgtmv1connect.FileServiceRepositorySetupProcedure,
			lgtmv1connect.FileServiceListFolderProcedure,
			lgtmv1connect.FileServiceSearchFilesProcedure,
			lgtmv1connect.FileServiceReadFileProcedure,
			lgtmv1connect.FileServiceWriteFileProcedure,
			lgtmv1connect.FileServiceCreateEntryProcedure,
			lgtmv1connect.FileServiceRenameEntryProcedure,
			lgtmv1connect.FileServiceDeleteEntryProcedure,
			// Stage 2, part 9, sprint J.
			lgtmv1connect.FileServiceSetFileLabelProcedure,
			lgtmv1connect.FileServiceWatchFileLabelsProcedure,
			lgtmv1connect.FileServiceListArchiveProcedure,
			lgtmv1connect.FileServiceRestoreArchivedProcedure)
	}
	if options.Git != nil {
		_, handler := lgtmv1connect.NewGitServiceHandler(options.Git,
			protocol, guard, readLimit, redactMalformedWebBody())
		r.register(transport.WithWriteDeadline(handler),
			lgtmv1connect.GitServiceGetGitStatusProcedure,
			lgtmv1connect.GitServiceOperateGitRemoteProcedure,
			lgtmv1connect.GitServiceGetGitDiffProcedure,
			lgtmv1connect.GitServiceListCommitsProcedure,
			lgtmv1connect.GitServiceGetCommitProcedure,
			lgtmv1connect.GitServiceStageFilesProcedure,
			lgtmv1connect.GitServiceDiscardChangesProcedure,
			lgtmv1connect.GitServiceCommitChangesProcedure,
			lgtmv1connect.GitServiceUpdateFromBaseProcedure,
			lgtmv1connect.GitServiceCheckIntegrationProcedure,
			lgtmv1connect.GitServiceIntegrateTeamProcedure,
			lgtmv1connect.GitServiceGetConflictProcedure,
			lgtmv1connect.GitServiceResolveConflictProcedure,
			lgtmv1connect.GitServiceFinishMergeProcedure,
			// Stage 2, part 9, sprint B: the generated commit message.
			lgtmv1connect.GitServiceGenerateCommitMessageProcedure)
	}
	if options.Terminals != nil {
		_, handler := lgtmv1connect.NewTerminalServiceHandler(options.Terminals,
			protocol, guard, readLimit, redactMalformedWebBody())
		r.register(transport.WithWriteDeadline(handler),
			lgtmv1connect.TerminalServiceWatchTerminalsProcedure,
			lgtmv1connect.TerminalServiceOpenTerminalProcedure,
			lgtmv1connect.TerminalServiceAttachTerminalProcedure,
			lgtmv1connect.TerminalServiceWriteTerminalProcedure,
			lgtmv1connect.TerminalServiceUploadTerminalImageProcedure,
			lgtmv1connect.TerminalServiceReportTerminalViewProcedure,
			lgtmv1connect.TerminalServiceResizeTerminalProcedure,
			lgtmv1connect.TerminalServiceTakeOverTerminalProcedure,
			lgtmv1connect.TerminalServiceRenameTerminalProcedure,
			lgtmv1connect.TerminalServiceCloseTerminalProcedure)
	}
	// Stage 2, part 9, sprint G: previews.
	if options.Previews != nil {
		_, handler := lgtmv1connect.NewPreviewServiceHandler(options.Previews,
			protocol, guard, readLimit, redactMalformedWebBody())
		r.register(transport.WithWriteDeadline(handler),
			lgtmv1connect.PreviewServiceWatchPreviewsProcedure,
			lgtmv1connect.PreviewServiceFindPreviewsProcedure,
			lgtmv1connect.PreviewServiceStartFoundPreviewsProcedure,
			lgtmv1connect.PreviewServiceStartPreviewProcedure,
			lgtmv1connect.PreviewServiceStopPreviewProcedure,
			lgtmv1connect.PreviewServiceOpenPreviewProcedure,
			lgtmv1connect.PreviewServiceReleasePreviewProcedure,
			lgtmv1connect.PreviewServiceSavePreviewProcedure,
			lgtmv1connect.PreviewServiceRemovePreviewProcedure)
	}
	// Stage 2, part 9, sprint F: action runs.
	if options.Actions != nil {
		_, handler := lgtmv1connect.NewActionServiceHandler(options.Actions,
			protocol, guard, readLimit, redactMalformedWebBody())
		r.register(transport.WithWriteDeadline(handler),
			lgtmv1connect.ActionServiceListActionsProcedure,
			lgtmv1connect.ActionServiceSetActionApprovalProcedure,
			lgtmv1connect.ActionServiceRunActionProcedure,
			lgtmv1connect.ActionServiceCancelActionRunProcedure,
			lgtmv1connect.ActionServiceWatchActionRunsProcedure,
			lgtmv1connect.ActionServiceReadActionLogProcedure,
			lgtmv1connect.ActionServiceGetMergeEvidenceProcedure,
			lgtmv1connect.ActionServiceGetRepositoryFullRunTrendProcedure)
	}
	if options.DesignRooms != nil {
		_, handler := lgtmv1connect.NewDesignRoomServiceHandler(options.DesignRooms,
			protocol, guard, readLimit, redactMalformedWebBody())
		r.register(transport.WithWriteDeadline(handler),
			lgtmv1connect.DesignRoomServiceOpenDesignRoomProcedure,
			lgtmv1connect.DesignRoomServiceSendDesignRoomProcedure)
	}
	if options.Mockups != nil {
		_, handler := lgtmv1connect.NewMockupServiceHandler(options.Mockups,
			protocol, guard, readLimit, redactMalformedWebBody())
		r.register(transport.WithWriteDeadline(handler),
			lgtmv1connect.MockupServiceWatchMockupsProcedure,
			lgtmv1connect.MockupServiceOpenMockFrameProcedure,
			lgtmv1connect.MockupServiceReleaseMockFrameProcedure,
			lgtmv1connect.MockupServiceApproveScreenProcedure,
			lgtmv1connect.MockupServiceApproveDesignProcedure,
			lgtmv1connect.MockupServiceSendMockFeedbackProcedure,
			lgtmv1connect.MockupServiceMarkMockChangesSeenProcedure,
			lgtmv1connect.MockupServiceWatchDesignFileProcedure,
			lgtmv1connect.MockupServiceCreateDesignFileProcedure,
			lgtmv1connect.MockupServiceOpenDesignEditorProcedure,
			lgtmv1connect.MockupServiceOpenDesignFlowFrameProcedure)
	}
	// The Architecture graph of a repository and its analysis, decided on 2026-12-15.
	if options.Architecture != nil {
		_, handler := lgtmv1connect.NewArchitectureServiceHandler(options.Architecture,
			protocol, guard, readLimit, redactMalformedWebBody())
		r.register(transport.WithWriteDeadline(handler),
			lgtmv1connect.ArchitectureServiceWatchArchitectureProcedure,
			lgtmv1connect.ArchitectureServiceEstimateArchitectureAnalysisProcedure,
			lgtmv1connect.ArchitectureServiceStartArchitectureAnalysisProcedure,
			lgtmv1connect.ArchitectureServiceCancelArchitectureAnalysisProcedure,
			lgtmv1connect.ArchitectureServiceDecideImportDiscoveryProcedure,
			lgtmv1connect.ArchitectureServiceGetArchitectureGraphProcedure,
			lgtmv1connect.ArchitectureServiceGetArchitectureBoardProcedure,
			lgtmv1connect.ArchitectureServiceGetArchitectureItemProcedure,
			lgtmv1connect.ArchitectureServiceGetArchitectureConnectionProcedure,
			lgtmv1connect.ArchitectureServiceSearchArchitectureProcedure,
			lgtmv1connect.ArchitectureServiceTraceArchitecturePathProcedure,
			lgtmv1connect.ArchitectureServiceSaveArchitectureCorrectionProcedure,
			lgtmv1connect.ArchitectureServiceRemoveArchitectureCorrectionProcedure,
			lgtmv1connect.ArchitectureServiceAskArchitectureProcedure,
			lgtmv1connect.ArchitectureServiceExportArchitectureProcedure,
			lgtmv1connect.ArchitectureServiceGetArchitectureSystemProcedure,
			lgtmv1connect.ArchitectureServiceSetArchitectureMapForAgentsProcedure,
			lgtmv1connect.ArchitectureServiceStartArchitectureBlueprintProcedure,
			lgtmv1connect.ArchitectureServiceUndoArchitectureBlueprintProcedure,
			lgtmv1connect.ArchitectureServiceStartArchitectureReviewProcedure)
	}
	if options.Workflows != nil {
		_, handler := lgtmv1connect.NewWorkflowServiceHandler(options.Workflows,
			protocol, guard, readLimit, redactMalformedWebBody())
		r.register(transport.WithWriteDeadline(handler),
			lgtmv1connect.WorkflowServiceListDefinitionsProcedure,
			lgtmv1connect.WorkflowServiceGetDefinitionProcedure,
			lgtmv1connect.WorkflowServiceCheckDefinitionProcedure,
			lgtmv1connect.WorkflowServiceSaveDefinitionProcedure,
			lgtmv1connect.WorkflowServiceDecideDefinitionProcedure,
			lgtmv1connect.WorkflowServiceReadRepositoryDefinitionsProcedure,
			lgtmv1connect.WorkflowServiceWriteDefinitionFilesProcedure,
			lgtmv1connect.WorkflowServiceListSuggestedChangesProcedure,
			lgtmv1connect.WorkflowServiceListAgentActionsProcedure,
			lgtmv1connect.WorkflowServiceChooseWorkflowProcedure,
			lgtmv1connect.WorkflowServiceGetRunProfileProcedure,
			lgtmv1connect.WorkflowServiceWatchWorkflowRunProcedure,
			lgtmv1connect.WorkflowServiceDecideStepProcedure,
			lgtmv1connect.WorkflowServiceRetryStepProcedure,
			lgtmv1connect.WorkflowServiceCancelQueuedStartProcedure)
	}
	if options.Tests != nil {
		_, handler := lgtmv1connect.NewTestServiceHandler(options.Tests,
			protocol, guard, readLimit, redactMalformedWebBody())
		r.register(transport.WithWriteDeadline(handler),
			lgtmv1connect.TestServiceWatchTestRunsProcedure,
			lgtmv1connect.TestServiceGetTestRunProcedure,
			lgtmv1connect.TestServiceListTestResultsProcedure,
			lgtmv1connect.TestServiceWatchTestBellProcedure,
			lgtmv1connect.TestServiceStartTestRunProcedure,
			lgtmv1connect.TestServiceStopTestRunProcedure,
			lgtmv1connect.TestServiceGetTestSettingsProcedure,
			lgtmv1connect.TestServiceDecideTestProposalProcedure,
			lgtmv1connect.TestServiceSetTestBudgetsProcedure,
			lgtmv1connect.TestServiceGetTestTrendProcedure)
	}
	if options.Attachments != nil {
		_, handler := lgtmv1connect.NewAttachmentServiceHandler(options.Attachments,
			protocol, guard, readLimit, redactMalformedWebBody())
		r.register(transport.WithWriteDeadline(handler),
			lgtmv1connect.AttachmentServiceCreateAttachmentProcedure,
			lgtmv1connect.AttachmentServicePutAttachmentPartProcedure,
			lgtmv1connect.AttachmentServiceReadAttachmentPartProcedure)
	}
	if options.HarnessSettings != nil {
		_, handler := lgtmv1connect.NewHarnessSettingsServiceHandler(options.HarnessSettings,
			protocol, guard, readLimit, redactMalformedWebBody())
		r.register(transport.WithWriteDeadline(handler),
			lgtmv1connect.HarnessSettingsServiceWatchHarnessSettingsProcedure,
			lgtmv1connect.HarnessSettingsServiceSetHarnessSettingsProcedure,
			lgtmv1connect.HarnessSettingsServiceInstallHarnessProcedure,
			lgtmv1connect.HarnessSettingsServiceFollowHarnessInstallProcedure,
			lgtmv1connect.HarnessSettingsServiceUpdateHarnessProcedure,
			lgtmv1connect.HarnessSettingsServiceFollowHarnessUpdateProcedure,
			lgtmv1connect.HarnessSettingsServiceRetryHarnessUpdateProcedure,
			lgtmv1connect.HarnessSettingsServiceReadOwnSettingsProcedure)
	}
	if options.AgentFiles != nil {
		_, handler := lgtmv1connect.NewAgentFilesServiceHandler(options.AgentFiles,
			protocol, guard, readLimit, redactMalformedWebBody())
		r.register(transport.WithWriteDeadline(handler), agentFilesProcedures...)
	}
	if options.Streams {
		// A watch on the shared stream runs through this router, with the checks of a direct call.
		_, handler := lgtmv1connect.NewStreamServiceHandler(newStreamHub(r, options.Sessions, options.StreamShutdown, options.StreamSessionCheck, options.Logger),
			protocol, guard, readLimit, redactMalformedWebBody())
		r.register(transport.WithWriteDeadline(handler),
			lgtmv1connect.StreamServiceOpenStreamsProcedure,
			lgtmv1connect.StreamServiceStartStreamProcedure,
			lgtmv1connect.StreamServiceStopStreamProcedure)
	}
	r.link = r.unsupported
	if options.Link != nil {
		linkDecoding := connect.WithConditionalHandlerOptions(func(spec connect.Spec) []connect.HandlerOption {
			switch spec.Procedure {
			case linkv1connect.LinkServiceJoinProcedure:
				return []connect.HandlerOption{redactMalformedJSON(messageMalformedJoin)}
			case linkv1connect.LinkServiceOpenProcedure:
				return []connect.HandlerOption{connect.WithCodec(linkOpenProto{}), connect.WithReadMaxBytes(agentcapacity.InventoryFrameBytes)}
			case linkv1connect.LinkServiceReadAttachmentProcedure:
				return []connect.HandlerOption{connect.WithReadMaxBytes(attachmentLinkReadLimit)}
			default:
				return nil
			}
		})
		_, handler := linkv1connect.NewLinkServiceHandler(options.Link,
			protocol, connect.WithReadMaxBytes(linkReadLimit), linkDecoding)
		timed := transport.WithWriteDeadline(handler)
		open := transport.WithLinkStream(timed, agentcapacity.InventoryFrameBytes)
		r.link = http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			if req.URL.Path == linkv1connect.LinkServiceOpenProcedure {
				open.ServeHTTP(w, req)
				return
			}
			timed.ServeHTTP(w, req)
		})
	}
	return r
}

func (r *router) register(handler http.Handler, procedures ...string) {
	for _, procedure := range procedures {
		r.web[procedure] = handler
	}
}

func (r *router) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	// The path that is checked must be the path that is dispatched, so every alias is refused.
	p := req.URL.Path
	if req.URL.RawPath != "" || !strings.HasPrefix(p, "/") || path.Clean(p) != p {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	if p == "/lgtm.v1.Voice/Call" && r.voice != nil {
		// A WebSocket upgrade bypasses Connect's request gate. Require both
		// the browser origin and its matching session before upgrading.
		w.Header().Set("Cache-Control", "no-store")
		if req.Method != http.MethodGet || req.URL.RawQuery != "" || len(req.Header.Values("Origin")) != 1 || req.Header.Get("Origin") == "" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		mode, err := r.checkOrigin(req)
		if err != nil {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		verifier, refusal := r.checkSession(req.Context(), req.Header, mode)
		if refusal != nil {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		r.voice.ServeHTTP(w, req.WithContext(withVerifier(req.Context(), verifier)))
		return
	}
	if p == "/mcp" && r.mcp != nil {
		r.mcp.ServeHTTP(w, req)
		return
	}
	if p == healthPath {
		serveHealth(w, req)
		return
	}
	switch p {
	case "/github/app/created", "/github/app/installed", "/github/app/authorized":
		if r.githubAppCallback != nil {
			r.serveGitHubAppCallback(w, req)
			return
		}
	}
	if !strings.HasPrefix(p, protocolPrefix) {
		http.NotFound(w, req)
		return
	}
	if sessionProcedures[p] || p == lgtmv1connect.DiagnosticsServiceQueryDiagnosticsProcedure ||
		p == lgtmv1connect.BrowserForwardServiceReadBrowserPageProcedure || strings.HasPrefix(p, "/"+lgtmv1connect.BrowserServiceName+"/") {
		w.Header().Set("Cache-Control", "no-store")
	}

	if linkProcedures[p] {
		if req.Method == http.MethodOptions && isPreflight(req) {
			// The machine link is not a browser procedure.
			w.WriteHeader(http.StatusForbidden)
			return
		}
		if req.Method != http.MethodPost {
			methodNotAllowed(w)
			return
		}
		r.link.ServeHTTP(w, req)
		return
	}

	w.Header().Add("Vary", "Origin")
	if req.Method == http.MethodOptions && isPreflight(req) {
		r.servePreflight(w, req, p)
		return
	}
	if req.Method != http.MethodPost {
		methodNotAllowed(w)
		return
	}
	r.serveWeb(w, req, p)
}

// serveGitHubAppCallback admits only an authenticated owner's navigation. A cross-site
// top-level return from GitHub first loads a document on this origin so the Strict session
// cookie is sent on its same-origin continuation. A browser sends no Fetch Metadata to a page
// over plain HTTP outside loopback, so a return there without those headers gets the same
// document; the continuation still needs the session and the callback's state.
func (r *router) serveGitHubAppCallback(w http.ResponseWriter, req *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	if req.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if len(req.URL.RawQuery) > 8192 {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	originRequest := req.Clone(req.Context())
	originRequest.Header.Del("Sec-Fetch-Site")
	if req.Header.Get("Sec-Fetch-Mode") == "navigate" {
		originRequest.Header.Del("Origin")
	}
	mode, err := r.checkOrigin(originRequest)
	if err != nil {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	verifier, refusal := r.checkSession(req.Context(), req.Header, mode)
	if refusal != nil {
		crossSite := req.Header.Get("Sec-Fetch-Mode") == "navigate" && req.Header.Get("Sec-Fetch-Site") == "cross-site"
		if refusal.Code() == connect.CodeUnauthenticated && (crossSite || plainWithoutFetchMetadata(req)) &&
			req.URL.Query().Get("continue") == "" {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'nonce-github-return'; frame-ancestors 'none'; base-uri 'none'")
			_, _ = io.WriteString(w, `<!doctype html><title>Returning from GitHub</title><script nonce="github-return">
const url = new URL(location.href)
url.searchParams.set("continue", "1")
location.replace(url)
</script>`)
			return
		}
		status := http.StatusUnauthorized
		if refusal.Code() != connect.CodeUnauthenticated {
			status = http.StatusServiceUnavailable
		}
		http.Error(w, refusal.Message(), status)
		return
	}
	r.githubAppCallback.ServeHTTP(w, req.WithContext(withVerifier(req.Context(), verifier)))
}

// plainWithoutFetchMetadata reports a request that came over plain HTTP, directly or through the
// web server's plain listener, and carries no Fetch Metadata.
func plainWithoutFetchMetadata(req *http.Request) bool {
	_, site := req.Header["Sec-Fetch-Site"]
	_, mode := req.Header["Sec-Fetch-Mode"]
	return !site && !mode && req.TLS == nil && !strings.EqualFold(req.Header.Get("X-Forwarded-Proto"), "https")
}

func serveHealth(w http.ResponseWriter, req *http.Request) {
	if req.Method != http.MethodGet && req.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func methodNotAllowed(w http.ResponseWriter) {
	w.Header().Set("Allow", http.MethodPost)
	w.WriteHeader(http.StatusMethodNotAllowed)
}

func isPreflight(req *http.Request) bool {
	_, origin := req.Header["Origin"]
	_, method := req.Header["Access-Control-Request-Method"]
	return origin && method
}

// servePreflight answers a browser's preflight without dispatching to a service.
func (r *router) servePreflight(w http.ResponseWriter, req *http.Request, procedure string) {
	header := w.Header()
	header.Add("Vary", "Access-Control-Request-Method")
	header.Add("Vary", "Access-Control-Request-Headers")
	headers, ok := requestedHeaders(req)
	if !ok || !webProcedures[procedure] ||
		len(req.Header.Values("Access-Control-Request-Method")) != 1 ||
		req.Header.Get("Access-Control-Request-Method") != http.MethodPost {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	if _, err := r.checkOrigin(req); err != nil {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	allowOrigin(header, req)
	header.Set("Access-Control-Allow-Methods", http.MethodPost)
	if len(headers) > 0 {
		header.Set("Access-Control-Allow-Headers", strings.Join(headers, ", "))
	}
	w.WriteHeader(http.StatusNoContent)
}

// requestedHeaders returns the requested header names when every one of them is allowed.
func requestedHeaders(req *http.Request) ([]string, bool) {
	var names []string
	for _, field := range req.Header.Values("Access-Control-Request-Headers") {
		for name := range strings.SplitSeq(field, ",") {
			name = strings.TrimSpace(name)
			if name == "" {
				continue
			}
			if !allowedRequestHeaders[http.CanonicalHeaderKey(name)] {
				return nil, false
			}
			names = append(names, name)
		}
	}
	return names, true
}

// allowOrigin grants the admitted browser origin credentialed access to the response.
func allowOrigin(header http.Header, req *http.Request) {
	header.Set("Access-Control-Allow-Origin", req.Header.Get("Origin"))
	header.Set("Access-Control-Allow-Credentials", "true")
}

// serveWeb applies the origin gate before any service reads the request.
// A registered service checks the session in its request gate, and the fallback checks it here.
func (r *router) serveWeb(w http.ResponseWriter, req *http.Request, procedure string) {
	mode, err := r.checkOrigin(req)
	if err != nil {
		if !r.errors.IsSupported(req) {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		r.writeError(w, req, connect.NewError(connect.CodePermissionDenied, errors.New(originRefused)))
		return
	}
	if _, browser := req.Header["Origin"]; browser {
		allowOrigin(w.Header(), req)
		w.Header().Set("Access-Control-Expose-Headers", exposedResponseHeaders)
	}

	ctx := withCookieMode(req.Context(), mode)
	// The watch's origin comes from the call that started it, even if the shared stream was
	// opened with a different origin.
	var origins pageOrigins
	if origin, ok := auth.PlainSameOrigin(req); ok {
		origins.plain = origin
	} else if origin, ok := auth.LoopbackSecureSameOrigin(req); ok {
		origins.secureLoopback = origin
	}
	ctx = context.WithValue(ctx, pageOriginsKey{}, origins)
	if procedure == lgtmv1connect.StreamServiceStartStreamProcedure {
		ctx = context.WithValue(ctx, streamRequestHostKey{}, req.Host)
	}
	if procedure == lgtmv1connect.SessionServiceGetServerProcedure {
		var services []string
		if r.web[lgtmv1connect.ProjectServiceWatchRepositoriesProcedure] != nil {
			services = append(services, lgtmv1connect.ProjectServiceName)
		}
		if r.web[lgtmv1connect.BrowserForwardServiceReadBrowserPageProcedure] != nil {
			services = append(services, lgtmv1connect.BrowserForwardServiceName)
		}
		if r.web[lgtmv1connect.BrowserServiceOpenBrowserProcedure] != nil {
			services = append(services, lgtmv1connect.BrowserServiceName)
		}
		if r.web[lgtmv1connect.AddonServiceWatchAddonsProcedure] != nil {
			services = append(services, lgtmv1connect.AddonServiceName)
		}
		if r.web[lgtmv1connect.HomeServiceWatchCommandCentersProcedure] != nil {
			services = append(services, lgtmv1connect.HomeServiceName)
		}
		if r.web[lgtmv1connect.ChatServiceListChatsProcedure] != nil {
			services = append(services, lgtmv1connect.ChatServiceName)
		}
		if r.web[lgtmv1connect.AgentServiceWatchAgentsProcedure] != nil {
			services = append(services, lgtmv1connect.AgentServiceName)
		}
		if r.web[lgtmv1connect.ConnectionServiceListGitHubAccountsProcedure] != nil {
			services = append(services, lgtmv1connect.ConnectionServiceName)
		}
		if r.web[lgtmv1connect.DiagnosticsServiceQueryDiagnosticsProcedure] != nil {
			services = append(services, lgtmv1connect.DiagnosticsServiceName)
		}
		if r.web[lgtmv1connect.UsageServiceWatchAccountUsageProcedure] != nil {
			services = append(services, lgtmv1connect.UsageServiceName)
		}
		if r.web[lgtmv1connect.WorkServiceWatchSprintsProcedure] != nil {
			services = append(services, lgtmv1connect.WorkServiceName)
		}
		if r.web[lgtmv1connect.RequestServiceWatchRequestsProcedure] != nil {
			services = append(services, lgtmv1connect.RequestServiceName)
		}
		if r.web[lgtmv1connect.SignInServiceWatchSignInsProcedure] != nil {
			services = append(services, lgtmv1connect.SignInServiceName)
		}
		if r.web[lgtmv1connect.SettingsServiceWatchServiceSettingsProcedure] != nil {
			services = append(services, lgtmv1connect.SettingsServiceName)
		}
		if r.web[lgtmv1connect.NotificationServiceWatchNotificationsProcedure] != nil {
			services = append(services, lgtmv1connect.NotificationServiceName)
		}
		if r.web[lgtmv1connect.StreamServiceOpenStreamsProcedure] != nil {
			services = append(services, lgtmv1connect.StreamServiceName)
		}
		if r.web[lgtmv1connect.FileServiceListCheckoutsProcedure] != nil {
			services = append(services, lgtmv1connect.FileServiceName)
		}
		if r.web[lgtmv1connect.GitServiceGetGitStatusProcedure] != nil {
			services = append(services, lgtmv1connect.GitServiceName)
		}
		if r.web[lgtmv1connect.WorkflowServiceListDefinitionsProcedure] != nil {
			services = append(services, lgtmv1connect.WorkflowServiceName)
		}
		if r.web[lgtmv1connect.TestServiceWatchTestRunsProcedure] != nil {
			services = append(services, lgtmv1connect.TestServiceName)
		}
		if r.web[lgtmv1connect.TerminalServiceWatchTerminalsProcedure] != nil {
			services = append(services, lgtmv1connect.TerminalServiceName)
		}
		if r.web[lgtmv1connect.AttachmentServiceCreateAttachmentProcedure] != nil {
			services = append(services, lgtmv1connect.AttachmentServiceName)
		}
		if r.web[lgtmv1connect.HarnessSettingsServiceWatchHarnessSettingsProcedure] != nil {
			services = append(services, lgtmv1connect.HarnessSettingsServiceName)
		}
		if r.web[lgtmv1connect.AgentFilesServiceWatchLevelProcedure] != nil {
			services = append(services, lgtmv1connect.AgentFilesServiceName)
		}
		if r.web[lgtmv1connect.PreviewServiceWatchPreviewsProcedure] != nil {
			services = append(services, lgtmv1connect.PreviewServiceName)
		}
		if r.web[lgtmv1connect.ActionServiceWatchActionRunsProcedure] != nil {
			services = append(services, lgtmv1connect.ActionServiceName)
		}
		if r.web[lgtmv1connect.DesignRoomServiceOpenDesignRoomProcedure] != nil {
			services = append(services, lgtmv1connect.DesignRoomServiceName)
		}
		if r.web[lgtmv1connect.MockupServiceWatchMockupsProcedure] != nil {
			services = append(services, lgtmv1connect.MockupServiceName)
		}
		if r.web[lgtmv1connect.ArchitectureServiceWatchArchitectureProcedure] != nil {
			services = append(services, lgtmv1connect.ArchitectureServiceName)
		}
		ctx = context.WithValue(ctx, serviceDiscoveryKey{}, services)
	}
	if handler, ok := r.web[procedure]; ok {
		// Connect reads the rest of an oversized message before it refuses it. The cap ends that
		// read just past the bound, so a sender that pauses after the bound gets the refusal at once.
		req.Body = http.MaxBytesReader(w, req.Body, int64(webReadMaxBytes(procedure))+bodyFraming)
		handler.ServeHTTP(w, req.WithContext(ctx))
		return
	}
	if !publicProcedures[procedure] {
		// The call's time limit bounds the session lookup, as Connect's deadline does on a registered route.
		lookup, cancel := ctx, context.CancelFunc(func() {})
		if limit, ok := protocolTimeout(req.Header); ok {
			lookup, cancel = context.WithTimeout(ctx, limit)
		}
		verifier, err := r.checkSession(lookup, req.Header, mode)
		cancel()
		if err != nil {
			r.writeError(w, req, err)
			return
		}
		ctx = withVerifier(ctx, verifier)
	}
	r.unsupported.ServeHTTP(w, req.WithContext(ctx))
}

// webReadMaxBytes is the largest decompressed request message of each web procedure.
// A task, a post, a project and a message carry long text, so the calls that write them read more.
func webReadMaxBytes(procedure string) int {
	switch procedure {
	case lgtmv1connect.ArchitectureServiceGetArchitectureBoardProcedure:
		return architectureBoardReadMaxBytes
	case lgtmv1connect.BrowserServiceAnswerBrowserProcedure,
		lgtmv1connect.ChatServiceCreateChatProcedure,
		lgtmv1connect.ChatServiceSetReadUpProcedure,
		lgtmv1connect.ChatServiceProposePromotionProcedure,
		lgtmv1connect.ChatServiceAnswerPromotionProcedure,
		lgtmv1connect.ProjectServiceCreateProjectProcedure,
		lgtmv1connect.ProjectServiceCreateRepositoryProcedure,
		lgtmv1connect.AgentServiceSendMessageProcedure,
		lgtmv1connect.AgentServiceResumeAgentProcedure,
		lgtmv1connect.WorkServiceAddTaskProcedure,
		lgtmv1connect.WorkServiceCreatePostProcedure:
		return textReadMaxBytes
	case lgtmv1connect.AddonServiceReportAddonCatalogProcedure:
		return addonCatalogReadMaxBytes
	case lgtmv1connect.AddonServiceAddAddonProcedure, lgtmv1connect.AddonServiceAddAddonFromSourceProcedure,
		lgtmv1connect.AddonServiceSetAddonOnProcedure, lgtmv1connect.AddonServiceUpdateAddonProcedure:
		return addonPackagesReadMaxBytes
	case lgtmv1connect.FileServiceRepositorySetupProcedure, lgtmv1connect.FileServiceWriteFileProcedure:
		return fileWriteReadMaxBytes
	case lgtmv1connect.SignInServiceAddSignInProcedure, lgtmv1connect.SignInServiceReplaceSignInSecretProcedure:
		return signInSecretReadMaxBytes
	case lgtmv1connect.WorkflowServiceSaveDefinitionProcedure, lgtmv1connect.WorkflowServiceCheckDefinitionProcedure:
		return workflowReadMaxBytes
	case lgtmv1connect.TerminalServiceUploadTerminalImageProcedure:
		return 11 << 20 // 8 MiB plus base64 and request framing.
	case lgtmv1connect.DesignRoomServiceSendDesignRoomProcedure:
		return 352 << 10 // One 256 KiB piece in base64 and the join fields.
	case lgtmv1connect.TerminalServiceWriteTerminalProcedure:
		return terminalWriteReadMaxBytes
	case lgtmv1connect.AttachmentServicePutAttachmentPartProcedure:
		return attachmentPartReadMaxBytes
	case lgtmv1connect.AgentFilesServiceSaveSkillProcedure:
		return agentFilesSkillReadMaxBytes
	case lgtmv1connect.AgentFilesServiceSaveTextProcedure, lgtmv1connect.AgentFilesServiceSaveDocumentProcedure,
		lgtmv1connect.AgentFilesServiceSaveRoleTextProcedure:
		return textReadMaxBytes
	}
	if sessionProcedures[procedure] {
		return sessionReadMaxBytes
	}
	return protectedReadMaxBytes
}

// grpcTimeoutUnits are the units of the gRPC timeout header.
var grpcTimeoutUnits = map[byte]time.Duration{
	'H': time.Hour, 'M': time.Minute, 'S': time.Second,
	'm': time.Millisecond, 'u': time.Microsecond, 'n': time.Nanosecond,
}

// protocolTimeout reads the call's time limit from the Connect header or the gRPC header, and takes
// the shorter one when both are present. A missing, malformed or overflowing value sets no limit,
// and the call then answers without a deadline as before.
func protocolTimeout(header http.Header) (time.Duration, bool) {
	limit, found := time.Duration(math.MaxInt64), false
	if raw := header.Get("Connect-Timeout-Ms"); raw != "" && len(raw) <= 10 {
		if millis, err := strconv.ParseInt(raw, 10, 64); err == nil && millis >= 0 {
			limit, found = min(limit, time.Duration(millis)*time.Millisecond), true
		}
	}
	if raw := header.Get("Grpc-Timeout"); len(raw) >= 2 && len(raw) <= 9 {
		unit, known := grpcTimeoutUnits[raw[len(raw)-1]]
		value, err := strconv.ParseInt(raw[:len(raw)-1], 10, 64)
		if known && err == nil && value >= 0 && value <= math.MaxInt64/int64(unit) {
			limit, found = min(limit, time.Duration(value)*unit), true
		}
	}
	return limit, found
}

// writeError writes a protocol error, or only its status when the request uses no known protocol.
func (r *router) writeError(w http.ResponseWriter, req *http.Request, err *connect.Error) {
	if !r.errors.IsSupported(req) {
		w.WriteHeader(httpStatus(err.Code()))
		return
	}
	_ = r.errors.Write(w, req, err)
}

// httpStatus gives the status that the Connect protocol pairs with the codes the guard writes.
func httpStatus(code connect.Code) int {
	switch code {
	case connect.CodeCanceled:
		return 499
	case connect.CodeInvalidArgument:
		return http.StatusBadRequest
	case connect.CodeDeadlineExceeded:
		return http.StatusGatewayTimeout
	case connect.CodePermissionDenied:
		return http.StatusForbidden
	case connect.CodeResourceExhausted:
		return http.StatusTooManyRequests
	case connect.CodeAborted:
		return http.StatusConflict
	case connect.CodeUnimplemented:
		return http.StatusNotImplemented
	case connect.CodeUnavailable:
		return http.StatusServiceUnavailable
	case connect.CodeUnauthenticated:
		return http.StatusUnauthorized
	default:
		return http.StatusInternalServerError
	}
}

// redactingUsageService refuses a malformed watch request with the fixed sentence, as the unary
// calls do through their interceptor.
type redactingUsageService struct {
	lgtmv1connect.UsageServiceHandler
}

func (s redactingUsageService) WatchAccountUsage(ctx context.Context, req *connect.Request[lgtmv1.WatchAccountUsageRequest], stream *connect.ServerStream[lgtmv1.WatchAccountUsageResponse]) error {
	if hasMalformedMark(req) {
		return connect.NewError(connect.CodeInvalidArgument, errors.New(messageMalformed))
	}
	return s.UsageServiceHandler.WatchAccountUsage(ctx, req, stream)
}

// agentFilesSkillReadMaxBytes is the read limit of SaveSkill, whose skill holds up to 256 KiB.
// Stage 2, part 10.
const agentFilesSkillReadMaxBytes = 512 << 10

// agentFilesProcedures holds every procedure of AgentFilesService. Stage 2, part 10.
var agentFilesProcedures = []string{
	lgtmv1connect.AgentFilesServiceWatchLevelProcedure,
	lgtmv1connect.AgentFilesServiceSaveTextProcedure,
	lgtmv1connect.AgentFilesServiceSaveDocumentProcedure,
	lgtmv1connect.AgentFilesServiceSaveSkillProcedure,
	lgtmv1connect.AgentFilesServiceRemoveSkillProcedure,
	lgtmv1connect.AgentFilesServiceWatchToolSecretsProcedure,
	lgtmv1connect.AgentFilesServiceSetToolSecretProcedure,
	lgtmv1connect.AgentFilesServiceRemoveToolSecretProcedure,
	lgtmv1connect.AgentFilesServiceWatchRoleTextsProcedure,
	lgtmv1connect.AgentFilesServiceSaveRoleTextProcedure,
	lgtmv1connect.AgentFilesServiceGetAgentSetupProcedure,
	lgtmv1connect.AgentFilesServiceListLevelHistoryProcedure,
	lgtmv1connect.AgentFilesServiceGetLevelRevisionProcedure,
	lgtmv1connect.AgentFilesServiceRestoreLevelRevisionProcedure,
	lgtmv1connect.AgentFilesServiceRestartChangedAgentsProcedure,
	lgtmv1connect.AgentFilesServiceListRepositoryFileApprovalsProcedure,
	lgtmv1connect.AgentFilesServiceApproveRepositoryFileProcedure,
	lgtmv1connect.AgentFilesServiceRefuseRepositoryFileProcedure,
}

// signInProcedures holds every procedure of SignInService. The calls of the sign-in methods answer
// "unimplemented" until their item lands. Stage 2, part 6.
var signInProcedures = []string{
	lgtmv1connect.SignInServiceListRegistryAgentsProcedure,
	lgtmv1connect.SignInServiceWatchSignInsProcedure,
	lgtmv1connect.SignInServiceAddSignInProcedure,
	lgtmv1connect.SignInServiceReplaceSignInSecretProcedure,
	lgtmv1connect.SignInServiceUpdateSignInProcedure,
	lgtmv1connect.SignInServiceRemoveSignInProcedure,
	lgtmv1connect.SignInServiceCheckSignInProcedure,
	lgtmv1connect.SignInServiceStartMachineSignInProcedure,
	lgtmv1connect.SignInServiceCancelMachineSignInProcedure,
	lgtmv1connect.SignInServiceFollowSignInOutputProcedure,
	lgtmv1connect.SignInServiceSendSignInInputProcedure,
	lgtmv1connect.SignInServiceSignOutProcedure,
	lgtmv1connect.SignInServiceSetMachinePreferredProcedure,
	lgtmv1connect.SignInServiceWatchSignInMethodsProcedure,
}

// redactingSignInService refuses a malformed watch request with the fixed sentence, as the unary
// calls do through their interceptor.
type redactingSignInService struct {
	lgtmv1connect.SignInServiceHandler
}

func (s redactingSignInService) WatchSignIns(ctx context.Context, req *connect.Request[lgtmv1.WatchSignInsRequest], stream *connect.ServerStream[lgtmv1.WatchSignInsResponse]) error {
	if hasMalformedMark(req) {
		return connect.NewError(connect.CodeInvalidArgument, errors.New(messageMalformed))
	}
	return s.SignInServiceHandler.WatchSignIns(ctx, req, stream)
}

// FollowSignInOutput refuses a malformed request with the fixed sentence, as WatchSignIns does.
func (s redactingSignInService) FollowSignInOutput(ctx context.Context, req *connect.Request[lgtmv1.FollowSignInOutputRequest], stream *connect.ServerStream[lgtmv1.FollowSignInOutputResponse]) error {
	if hasMalformedMark(req) {
		return connect.NewError(connect.CodeInvalidArgument, errors.New(messageMalformed))
	}
	return s.SignInServiceHandler.FollowSignInOutput(ctx, req, stream)
}

// redactingRequestService refuses a malformed watch request with the fixed sentence, as the unary
// calls do through their interceptor.
type redactingRequestService struct {
	lgtmv1connect.RequestServiceHandler
}

func (s redactingRequestService) WatchRequests(ctx context.Context, req *connect.Request[lgtmv1.WatchRequestsRequest], stream *connect.ServerStream[lgtmv1.WatchRequestsResponse]) error {
	if hasMalformedMark(req) {
		return connect.NewError(connect.CodeInvalidArgument, errors.New(messageMalformed))
	}
	return s.RequestServiceHandler.WatchRequests(ctx, req, stream)
}

func (s redactingRequestService) WatchPermissionSettings(ctx context.Context, req *connect.Request[lgtmv1.WatchPermissionSettingsRequest], stream *connect.ServerStream[lgtmv1.WatchPermissionSettingsResponse]) error {
	if hasMalformedMark(req) {
		return connect.NewError(connect.CodeInvalidArgument, errors.New(messageMalformed))
	}
	return s.RequestServiceHandler.WatchPermissionSettings(ctx, req, stream)
}

func (s redactingRequestService) WatchRules(ctx context.Context, req *connect.Request[lgtmv1.WatchRulesRequest], stream *connect.ServerStream[lgtmv1.WatchRulesResponse]) error {
	if hasMalformedMark(req) {
		return connect.NewError(connect.CodeInvalidArgument, errors.New(messageMalformed))
	}
	return s.RequestServiceHandler.WatchRules(ctx, req, stream)
}

// LinkOnly limits the local installation's second listener to registered runner
// procedures. The website, sign-in, settings, callbacks and health check stay local.
func LinkOnly(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.RawPath != "" || !linkProcedures[req.URL.Path] {
			http.NotFound(w, req)
			return
		}
		next.ServeHTTP(w, req)
	})
}
