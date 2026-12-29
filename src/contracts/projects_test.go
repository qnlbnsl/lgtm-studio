package contracts_test

import (
	"fmt"
	"os"
	"regexp"
	"strings"
	"testing"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
)

const projectsSource = "proto/lgtm/v1/projects.proto"

func TestProjectsMatchItsDescription(t *testing.T) {
	t.Parallel()
	matchDescription(t, "testdata/golden/projects.txt")
	file, err := protoregistry.GlobalFiles.FindFileByPath("lgtm/v1/projects.proto")
	if err != nil {
		t.Fatal("the repository service has no generated projects.proto descriptor")
	}
	// ImportScopeChoice, ImportExtras and ImportExtraChoice describe the wizard decisions.
	// ProjectRun says where a project of a workflow with steps is.
	if file.Package() != "lgtm.v1" || file.Messages().Len() != 74 || file.Services().Len() != 1 {
		t.Errorf("projects.proto has package %s, %d messages and %d services, want lgtm.v1, seventy-four messages and one service",
			file.Package(), file.Messages().Len(), file.Services().Len())
	}
	// Issue 1885 added UpdateRepository, the owner's correction of a repository's main branch.
	// Stage 2 added RestoreProject, DeleteProject and SetProjectSettings, and nine messages, of
	// which sprint I of part 9 added LeadGrant. The guided first run of 2026-12-07 added ScanFolders
	// and ListFolders, and seven messages. The pause of a project added PauseProject and ResumeProject, and
	// the stall notice added ActOnStalledWork.
	if service := file.Services().ByName("ProjectService"); service == nil || service.Methods().Len() != 24 {
		t.Error("ProjectService must declare exactly twenty-four methods, of which stage 1 added nine, stage 2 three, the guided first run two the pause two and the stall notice one")
	}
}

func projectSourceLines(t *testing.T) []string {
	t.Helper()
	raw, err := os.ReadFile(projectsSource)
	if os.IsNotExist(err) {
		t.Fatal("the ProjectService declarations and contract clauses are missing")
	}
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(string(raw), "\n")
}

func TestProjectFolderCallsRequireRequestKeys(t *testing.T) {
	t.Parallel()
	lines := projectSourceLines(t)
	service := normalize(commentBefore(t, lines, "service ProjectService {"))
	requireWrittenRules(t, "ProjectService", service, [][2]string{
		{"all calls require a session at entry", `(every|all) call[^.]*session[^.]*entry|session[^.]*(required|require)[^.]*(every|all) call[^.]*entry`},
	})
	for _, method := range []string{"InspectFolder", "AddRepository"} {
		t.Run(method, func(t *testing.T) {
			t.Parallel()
			comment := normalize(commentBefore(t, lines, "rpc "+method+"("))
			requireWrittenRules(t, method, comment, [][2]string{
				{"the call requires Lgtm-Request-Key", `requir[^.]*lgtm-request-key|lgtm-request-key[^.]*requir`},
			})
			if regexp.MustCompile(`(does not require|never requires|optional)[^.]*lgtm-request-key|lgtm-request-key[^.]*(is optional|is not required)`).MatchString(strings.ToLower(comment)) {
				t.Error("the method comment makes the required request key optional")
			}
		})
	}
	requireWrittenRules(t, "the folder operation rules", normalize(lines), [][2]string{
		{"the header is exactly one nonempty request key under the store text rules and 256-byte limit",
			`(one|exactly one) non[- ]?empty[^.]*(lgtm-request-key|request key)[^.]*store[^.]*text[^.]*256[- ]byte`},
		{"the request identity includes caller, procedure, machine, exact typed path and optional repository choice",
			`request identity[^.]*caller[^.]*procedure[^.]*machine[^.]*exact typed path[^.]*optional repository`},
		{"a present empty target is invalid", `present empty (target|repository_id)[^.]*invalid`},
		{"a fresh request stores operation and command together", `fresh request[^.]*stor[^.]*operation[^.]*command[^.]*(together|same write)`},
		{"a fresh disconnected operation is unavailable", `fresh[^.]*disconnected[^.]*unavailable`},
		{"the command expires after 20 seconds and the caller waits at most 25 seconds outside the write",
			`command[^.]*expir[^.]*20 seconds[^.]*(at most|up to) 25 seconds[^.]*outside[^.]*write`},
		{"an accepted retry finds the original operation before the availability check",
			`(retry|replay)[^.]*(original|same) operation[^.]*before[^.]*availability`},
		{"a different request using the same caller key stays a conflict throughout replay",
			`different request[^.]*(same|caller)[^.]*key[^.]*already_exists[^.]*throughout replay|conflict[^.]*caller[^.]*key[^.]*refus[^.]*throughout replay`},
		{"once admitted, a replay keeps the original result if retirement races the read",
			`admitted replay[^.]*(keep|gets|returns|read)[^.]*(original|saved) result[^.]*retirement`},
		{"retirement winning the race applies fresh-request rules", `retirement wins[^.]*fresh[- ]request rules`},
	})
}

func TestRepositoryReplyCanJoinItsWatchRecord(t *testing.T) {
	t.Parallel()
	const repoID = "0193a2b4-0000-7000-8000-000000000001"
	const folderID = "0193a2b4-0000-7000-8000-000000000002"
	const runnerID = "0193a2b4-0000-7000-8000-000000000003"
	const otherRunnerID = "0193a2b4-0000-7000-8000-000000000004"
	const otherFolderID = "0193a2b4-0000-7000-8000-000000000005"
	const path = "/work/checkout"
	const remoteURL = "https://127.0.0.1/origin"
	folderText := fmt.Sprintf("id: %q runner_id: %q resolved_path: %q", folderID, runnerID, path)
	otherFolderText := fmt.Sprintf("id: %q runner_id: %q resolved_path: %q", otherFolderID, otherRunnerID, path)

	for _, tc := range []struct {
		name, origin      string
		present, withheld bool
	}{
		{"present", fmt.Sprintf("remote: %q", remoteURL), true, false},
		{"absent", "", false, false},
		{"withheld", "remote_omitted: true", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			repoText := fmt.Sprintf("id: %q name: \"checkout\" main_branch: \"main\" first_commit: \"abc123\" folders: {%s} folders: {%s} %s",
				repoID, otherFolderText, folderText, tc.origin)
			repo := fixtureMessage(t, "lgtm.v1.Repository", repoText)
			folder := fixtureMessage(t, "lgtm.v1.RepositoryFolder", folderText)
			// Encode the two reply tags independently so a symmetric change of the descriptor cannot hide a tag change.
			repoWire, err := proto.Marshal(repo.Interface())
			if err != nil {
				t.Fatal(err)
			}
			folderWire, err := proto.Marshal(folder.Interface())
			if err != nil {
				t.Fatal(err)
			}
			reply := newMessage(t, "lgtm.v1.AddRepositoryResponse")
			if err := proto.Unmarshal(wireBytes(wireBytes(nil, 1, repoWire), 2, folderWire), reply.Interface()); err != nil {
				t.Fatal(err)
			}
			reply = wireRoundTrip(t, reply)
			replyRepo := requiredMessage(t, reply, "repository")
			replyFolder := requiredMessage(t, reply, "folder")

			snapshot := wireRoundTrip(t, fixtureMessage(t, "lgtm.v1.WatchRepositoriesResponse",
				fmt.Sprintf("all: {repositories: {%s}} position: {value: 3}", repoText)))
			saved := wireRoundTrip(t, fixtureMessage(t, "lgtm.v1.WatchRepositoriesResponse",
				fmt.Sprintf("saved: {%s} position: {value: 9}", repoText)))
			repos := requiredMessage(t, snapshot, "all")
			list := repos.Get(messageField(t, repos, "repositories")).List()
			if list.Len() != 1 {
				t.Fatalf("the snapshot must contain one repository, got %d", list.Len())
			}
			for _, frame := range []struct {
				message  protoreflect.Message
				position uint64
			}{{snapshot, 3}, {saved, 9}} {
				position := requiredMessage(t, frame.message, "position")
				if got := position.Get(messageField(t, position, "value")).Uint(); got != frame.position {
					t.Errorf("watch position = %d, want %d", got, frame.position)
				}
			}
			inspect := wireRoundTrip(t, fixtureMessage(t, "lgtm.v1.InspectFolderResponse",
				fmt.Sprintf("facts: {resolved_path: %q name: \"checkout\" main_branch: \"main\" clean: false %s}", path, tc.origin)))
			facts := requiredMessage(t, inspect, "facts")
			if facts.Has(messageField(t, facts, "checked_out_branch")) || facts.Get(messageField(t, facts, "clean")).Bool() {
				t.Error("folder inspection must preserve a dirty detached checkout")
			}

			for _, record := range []protoreflect.Message{replyRepo, list.Get(0).Message(), requiredMessage(t, saved, "saved"), facts} {
				remote := messageField(t, record, "remote")
				if record.Has(remote) != tc.present || record.Get(messageField(t, record, "remote_omitted")).Bool() != tc.withheld ||
					(tc.present && record.Get(remote).String() != remoteURL) {
					t.Errorf("%s lost the %s origin", record.Descriptor().Name(), tc.name)
				}
			}
			for _, record := range []protoreflect.Message{replyRepo, list.Get(0).Message(), requiredMessage(t, saved, "saved")} {
				id := messageField(t, record, "id")
				if got := record.Get(id).String(); got != repoID || got != replyRepo.Get(id).String() {
					t.Errorf("repository identity = %q, want %q in reply and watch", got, repoID)
				}
				folders := record.Get(messageField(t, record, "folders")).List()
				if folders.Len() != 2 {
					t.Fatalf("the repository must carry the full two-folder list, got %d", folders.Len())
				}
				matches := 0
				for i := 0; i < folders.Len(); i++ {
					stored := folders.Get(i).Message()
					if proto.Equal(stored.Interface(), replyFolder.Interface()) {
						matches++
					}
				}
				if matches != 1 {
					t.Errorf("the add reply's folder matched %d watch folders, want one", matches)
				}
			}
			for _, pair := range [][2]string{{"id", folderID}, {"runner_id", runnerID}, {"resolved_path", path}} {
				if got := replyFolder.Get(messageField(t, replyFolder, pair[0])).String(); got != pair[1] {
					t.Errorf("add reply folder %s = %q, want %q", pair[0], got, pair[1])
				}
			}
		})
	}
}

func requiredMessage(t *testing.T, parent protoreflect.Message, name string) protoreflect.Message {
	t.Helper()
	field := messageField(t, parent, name)
	if field.Message() == nil || field.IsList() || !parent.Has(field) {
		t.Fatalf("%s.%s must carry a singular message", parent.Descriptor().Name(), name)
	}
	return parent.Get(field).Message()
}

func TestProjectRefusalRulesAreWritten(t *testing.T) {
	t.Parallel()
	lines := projectSourceLines(t)
	// Ignore source wrapping and table separators while keeping the condition, code and sentence together.
	text := normalize(lines)
	text = strings.TrimSpace(spaces.ReplaceAllString(strings.NewReplacer("`", "", "|", " ").Replace(text), " "))
	for _, row := range []struct{ condition, code, sentence string }{
		{"Session missing or expired at entry", "unauthenticated", "Sign in to continue."},
		{"Session ends during a watch", "unauthenticated", "Sign in again to reopen this watch."},
		{"Watch falls behind", "aborted", "The watch fell behind and must be reopened."},
		{"Malformed JSON body on a protected call", "invalid_argument", "The request body is invalid."},
		{"Machine is disconnected when starting a new operation", "unavailable", "The machine is not connected."},
		{"Invalid machine or repository identifier, or invalid typed path", "invalid_argument", "The machine, repository, or folder path is invalid."},
		{"Invalid or missing request key", "invalid_argument", "The request key is invalid."},
		{"Same key for a different request", "already_exists", "That request key was already used for a different request."},
		{"Unknown machine", "not_found", "The machine was not found."},
		{"Unknown explicit repository at attachment, even if the folder is already saved elsewhere", "not_found", "The repository was not found."},
		{"FOLDER_REFUSAL_NOT_FOUND", "failed_precondition", "Nothing exists at this path."},
		{"FOLDER_REFUSAL_NOT_A_FOLDER", "failed_precondition", "The path is not a folder."},
		{"FOLDER_REFUSAL_NOT_A_GIT_REPOSITORY", "failed_precondition", "The folder is not a Git repository."},
		{"FOLDER_REFUSAL_NOT_READABLE", "failed_precondition", "The folder cannot be read."},
		{"FOLDER_REFUSAL_PATH_NOT_USABLE", "failed_precondition", "The folder path cannot be used."},
		{"Folder does not match the selected repository", "failed_precondition", "The folder does not belong to the selected repository."},
		{"Folder is already attached to another repository and the explicit target exists", "already_exists", "The folder is already saved for another repository."},
		{"Call wait ends or done or failed arrives without a report", "deadline_exceeded", "The machine did not answer the folder request."},
		{"Expired or unsupported without a report", "deadline_exceeded", "The machine did not take the folder command."},
		{"Interrupted or timed out without a report", "deadline_exceeded", "The outcome of the folder request is unknown."},
		{"The machine is removed before the operation finishes", "not_found", "The machine was removed."},
	} {
		pattern := "(?i:" + regexp.QuoteMeta(row.condition) + ")[ :–—-]+" + row.code + "[ :–—-]+[\x22]?" + regexp.QuoteMeta(row.sentence)
		if !regexp.MustCompile(pattern).MatchString(text) {
			t.Errorf("projects.proto must pair %q with %s and %q", row.condition, row.code, row.sentence)
		}
	}
	requireWrittenRules(t, "the attachment rules", text, [][2]string{
		{"an unknown explicit target takes precedence for both saved and unsaved folders",
			`unknown explicit target[^.]*not_found[^.]*both[^.]*saved and (unsaved|new) (resolved )?folder|unknown explicit target[^.]*(before|takes precedence)[^.]*existing-folder conflict`},
		{"a saved folder is returned for an omitted or matching target even if the origin changed",
			`return[^.]*existing folder[^.]*omitted or matching target[^.]*origin changed`},
		{"a new attachment needs equal present origins or equal present first commits when an origin is known absent",
			`present origins[^.]*equal present first commits[^.]*origin[^.]*known absent|matching present origins[^.]*equal present first commits[^.]*known absent`},
		{"withholding an origin is no evidence of absence", `withhold[^.]*no evidence of absence|withheld[^.]*does not[^.]*absence`},
		{"account-relative Secure Shell paths are withheld and not compared",
			`account-relative[^.]*(secure shell|ssh)[^.]*(withh|remote_omitted)[^.]*(never|not) compar`},
	})
	requireWrittenRules(t, "WatchRepositories", normalize(commentBefore(t, lines, "rpc WatchRepositories(")), [][2]string{
		{"the session is required for the duration of the watch", `session[^.]*(life|duration|throughout)[^.]*watch|session[^.]*throughout`},
		{"a replacement snapshot comes first", `replacement snapshot[^.]*first|first[^.]*replacement snapshot`},
		{"full saved records or removed identifiers follow", `full saved repositor[^.]*folder[^.]*removed identif`},
		{"the shared FeedPosition rules apply", `(shared|common)[^.]*feedposition|feedposition[^.]*(shared|common)`},
		{"an aborted watch is reopened", `aborted[^.]*reopen|reopen[^.]*aborted`},
	})
	requireWrittenRules(t, "folder operation settlement", text, [][2]string{
		{"the first valid report or terminal outcome ends an open operation",
			`first valid report[^.]*terminal outcome[^.]*ends?[^.]*open operation`},
		{"a valid report applied before settlement in the same write wins",
			`valid report[^.]*before settlement[^.]*same write[^.]*wins`},
		{"an eligible late report advances the mark and is acknowledged",
			`eligible late report[^.]*advanc[^.]*mark[^.]*acknowledg`},
		{"the add reply holds the saved identities and its folder belongs to its repository",
			`(add reply|addrepositoryresponse)[^.]*saved identit[^.]*folder[^.]*belong[^.]*repositor`},
		{"the repository and folder persist together or neither persists even after the call ends",
			`(both or neither|repository and folder[^.]*same write)[^.]*after the call ends`},
	})
}

func TestSprintFiveProjectService(t *testing.T) {
	t.Parallel()
	t.Run("method declarations", func(t *testing.T) {
		t.Parallel()
		file, err := protoregistry.GlobalFiles.FindFileByPath("lgtm/v1/projects.proto")
		if err != nil {
			t.Fatal("the generated projects.proto descriptor is missing")
		}
		service := file.Services().ByName("ProjectService")
		if service == nil {
			t.Fatal("ProjectService is missing from projects.proto")
		}
		previous := -1
		for _, name := range []protoreflect.Name{"WatchRepositories", "InspectFolder", "AddRepository"} {
			method := service.Methods().ByName(name)
			if method == nil || method.Index() <= previous {
				t.Fatalf("ProjectService must preserve the Sprint 4 declaration order at %s", name)
			}
			previous = method.Index()
		}
		for _, name := range []protoreflect.Name{"WatchProjects", "CreateRepository", "CreateProject"} {
			if service.Methods().ByName(name) == nil {
				t.Errorf("ProjectService does not declare %s", name)
			}
		}
	})
	t.Run("watch removal", func(t *testing.T) {
		t.Parallel()
		const id = "0193a2b4-0000-7000-8000-000000000001"
		frame := wireRoundTrip(t, fixtureMessage(t, "lgtm.v1.WatchProjectsResponse",
			fmt.Sprintf("removed_id: %q position: {value: 9}", id)))
		change := frame.Descriptor().Oneofs().ByName("change")
		if change == nil || frame.WhichOneof(change) != messageField(t, frame, "removed_id") || projectString(t, frame, "removed_id") != id {
			t.Error("the project watch must carry the removed identifier as the selected change")
		}
		position := requiredMessage(t, frame, "position")
		if position.Get(messageField(t, position, "value")).Uint() != 9 {
			t.Error("the project removal must carry its feed position")
		}
	})
	t.Run("optional request choices", func(t *testing.T) {
		t.Parallel()
		for _, choice := range []struct {
			name, text string
		}{
			{"model_id", `model_id: "sample-model"`},
			{"effort_id", `effort_id: "high"`},
			{"permission_level", "permission_level: PERMISSION_LEVEL_UNSPECIFIED"},
		} {
			request := wireRoundTrip(t, fixtureMessage(t, "lgtm.v1.CreateProjectRequest", choice.text))
			for _, name := range []string{"model_id", "effort_id", "permission_level"} {
				if request.Has(messageField(t, request, name)) != (name == choice.name) {
					t.Errorf("setting %s must preserve the presence of %s", choice.name, name)
				}
			}
		}
	})
	t.Run("repository request", func(t *testing.T) {
		t.Parallel()
		const clientID = "0193a2b4-0000-7000-8000-000000000003"
		request := wireRoundTrip(t, fixtureMessage(t, "lgtm.v1.CreateRepositoryRequest",
			fmt.Sprintf("runner_id: %q name: \"new-repository\"", clientID)))
		if projectString(t, request, "runner_id") != clientID || projectString(t, request, "name") != "new-repository" {
			t.Error("the repository request must identify the machine and name")
		}
	})
	t.Run("request byte boundaries", testCreateProjectWireBoundaries)
}

func testCreateProjectWireBoundaries(t *testing.T) {
	t.Parallel()
	const (
		clientID = "0193a2b4-0000-7000-8000-000000000003"
		repoID   = "0193a2b4-0000-7000-8000-000000000004"
		goalMax  = 32_768
		bodyMax  = 262_144
	)
	for _, size := range []int{goalMax, goalMax + 1} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			t.Parallel()
			goal := strings.Repeat("x", size)
			harness := strings.Repeat("h", 32)
			model := strings.Repeat("m", 128)
			effort := strings.Repeat("e", 128)
			request := fixtureMessage(t, "lgtm.v1.CreateProjectRequest", fmt.Sprintf(
				"runner_id: %q repository_id: %q goal: %q harness: %q model_id: %q effort_id: %q permission_level: PERMISSION_LEVEL_FULL_ACCESS",
				clientID, repoID, goal, harness, model, effort))

			if got, want := proto.Size(request.Interface()), 33_146+size-goalMax; got != want {
				t.Errorf("binary request is %d bytes, want %d", got, want)
			}
			wireRoundTrip(t, request)

			for _, tc := range []struct{ name, goal, harness, model, effort string }{
				{"plain", goal, harness, model, effort},
				{"escaped", strings.Repeat(`\u0078`, size), strings.Repeat(`\u0068`, 32), strings.Repeat(`\u006d`, 128), strings.Repeat(`\u0065`, 128)},
			} {
				t.Run(tc.name, func(t *testing.T) {
					t.Parallel()
					body := fmt.Sprintf(`{"runnerId":%q,"repositoryId":%q,"goal":"%s","harness":"%s","modelId":"%s","effortId":"%s","permissionLevel":"PERMISSION_LEVEL_FULL_ACCESS"}`,
						clientID, repoID, tc.goal, tc.harness, tc.model, tc.effort)
					if len(body) > bodyMax || len(body) > 6*(size+32+128+128)+72+256 {
						t.Errorf("JSON request is %d bytes and exceeds its read budget", len(body))
					}
					decoded := request.New()
					if err := protojson.Unmarshal([]byte(body), decoded.Interface()); err != nil {
						t.Fatal("the boundary request must decode")
					}
					if !proto.Equal(decoded.Interface(), request.Interface()) {
						t.Error("the decoded request must preserve the entire goal and selected choices")
					}
				})
			}
		})
	}
}

func TestSprintFiveProjectIdentities(t *testing.T) {
	t.Parallel()
	t.Run("project reply joins the watches", testProjectReplyJoinsWatches)
	t.Run("repository reply identifies its attached folder", testCreateRepositoryReplyFolder)
}

func projectString(t *testing.T, msg protoreflect.Message, name string) string {
	t.Helper()
	return msg.Get(messageField(t, msg, name)).String()
}

func testProjectReplyJoinsWatches(t *testing.T) {
	t.Parallel()
	const (
		projectID = "0193a2b4-0000-7000-8000-000000000001"
		leadID    = "0193a2b4-0000-7000-8000-000000000002"
		clientID  = "0193a2b4-0000-7000-8000-000000000003"
		repoID    = "0193a2b4-0000-7000-8000-000000000004"
		folderID  = "0193a2b4-0000-7000-8000-000000000005"
		goal      = "  Check the selected folder and keep\nthis goal exact.  "
	)
	reply := newMessage(t, "lgtm.v1.CreateProjectResponse")
	if err := proto.Unmarshal(wireBytes(wireBytes(nil, 1, []byte(projectID)), 2, []byte(leadID)), reply.Interface()); err != nil {
		t.Fatal("the project reply must decode")
	}
	reply = wireRoundTrip(t, reply)
	if projectString(t, reply, "project_id") != projectID || projectString(t, reply, "lead_agent_id") != leadID {
		t.Fatal("the create reply must carry both the project and lead identities")
	}

	projectText := fmt.Sprintf("id: %q repository_id: %q folder_id: %q runner_id: %q lead_agent_id: %q name: %q goal: %q",
		projectID, repoID, folderID, clientID, leadID, "Check the selected folder and keep", goal)
	selectedFolder := fmt.Sprintf("folders: {id: %q runner_id: %q resolved_path: \"/work/chosen\"}", folderID, clientID)
	otherFolder := `folders: {id: "0193a2b4-0000-7000-8000-000000000006" runner_id: "0193a2b4-0000-7000-8000-000000000007" resolved_path: "/work/other"}`
	for _, stage := range []struct {
		name, projectFrame, folders, state, branch string
		machinePresent                             bool
	}{
		{"starting", fmt.Sprintf("all: {projects: {%s}} position: {value: 3}", projectText),
			otherFolder + " " + selectedFolder, "STARTING", "", true},
		{"branch reported", fmt.Sprintf("saved: {%s branch: \"work\"} position: {value: 9}", projectText),
			otherFolder + " " + selectedFolder, "IDLE", "work", true},
		{"machine removed", fmt.Sprintf("all: {projects: {%s branch: \"work\"}} position: {value: 12}", projectText),
			otherFolder, "FAILED", "work", false},
	} {
		t.Run(stage.name, func(t *testing.T) {
			t.Parallel()
			frame := wireRoundTrip(t, fixtureMessage(t, "lgtm.v1.WatchProjectsResponse", stage.projectFrame))
			var project protoreflect.Message
			if frame.Has(messageField(t, frame, "saved")) {
				project = requiredMessage(t, frame, "saved")
			} else {
				all := requiredMessage(t, frame, "all")
				projects := all.Get(messageField(t, all, "projects")).List()
				if projects.Len() != 1 {
					t.Fatal("the project snapshot must keep the created project")
				}
				project = projects.Get(0).Message()
			}
			for _, pair := range [][2]string{
				{"id", projectString(t, reply, "project_id")},
				{"lead_agent_id", projectString(t, reply, "lead_agent_id")},
				{"runner_id", clientID}, {"folder_id", folderID}, {"repository_id", repoID},
				{"name", "Check the selected folder and keep"}, {"goal", goal},
			} {
				if projectString(t, project, pair[0]) != pair[1] {
					t.Errorf("the project watch lost the expected %s", pair[0])
				}
			}
			branch := messageField(t, project, "branch")
			if project.Has(branch) != (stage.branch != "") || project.Get(branch).String() != stage.branch {
				t.Error("the project must preserve presence and value of the reported branch")
			}

			repos := wireRoundTrip(t, fixtureMessage(t, "lgtm.v1.WatchRepositoriesResponse", fmt.Sprintf(
				"all: {repositories: {id: %q name: \"checkout\" main_branch: \"main\" %s}} position: {value: 12}", repoID, stage.folders)))
			repoList := requiredMessage(t, repos, "all")
			repo := repoList.Get(messageField(t, repoList, "repositories")).List().Get(0).Message()
			if projectString(t, repo, "id") != projectString(t, project, "repository_id") {
				t.Error("the project must still resolve to its repository")
			}
			folders := repo.Get(messageField(t, repo, "folders")).List()
			found := false
			for i := 0; i < folders.Len(); i++ {
				folder := folders.Get(i).Message()
				if projectString(t, folder, "id") == projectString(t, project, "folder_id") {
					found = true
					if projectString(t, folder, "runner_id") != projectString(t, project, "runner_id") || projectString(t, folder, "resolved_path") != "/work/chosen" {
						t.Error("the selected folder must resolve to the original machine and checkout")
					}
				}
			}
			if found != stage.machinePresent {
				t.Error("the selected folder must resolve only while the machine and its folders remain")
			}

			failure := ""
			if !stage.machinePresent {
				failure = "failure: {reason: AGENT_FAILURE_REASON_MACHINE_REMOVED}"
			}
			agents := wireRoundTrip(t, fixtureMessage(t, "lgtm.v1.WatchAgentsResponse", fmt.Sprintf(
				"all: {agents: {id: %q project_id: %q runner_id: %q role: AGENT_ROLE_PROJECT_LEAD state: AGENT_STATE_%s holds_folder: %t %s}} position: {value: 12}",
				leadID, projectID, clientID, stage.state, stage.machinePresent, failure)))
			agentList := requiredMessage(t, agents, "all")
			lead := agentList.Get(messageField(t, agentList, "agents")).List().Get(0).Message()
			if projectString(t, lead, "id") != projectString(t, project, "lead_agent_id") ||
				projectString(t, lead, "project_id") != projectString(t, project, "id") ||
				projectString(t, lead, "runner_id") != projectString(t, project, "runner_id") {
				t.Error("the project and lead watches must agree on the retained identities")
			}
			if !stage.machinePresent {
				removed := requiredMessage(t, lead, "failure")
				reason := messageField(t, removed, "reason")
				want := reason.Enum().Values().ByName("AGENT_FAILURE_REASON_MACHINE_REMOVED")
				if want == nil || removed.Get(reason).Enum() != want.Number() || lead.Get(messageField(t, lead, "holds_folder")).Bool() {
					t.Error("the retained lead must carry the reason for removal with its hold cleared")
				}
			}
		})
	}
}

func testCreateRepositoryReplyFolder(t *testing.T) {
	t.Parallel()
	const (
		repoID   = "0193a2b4-0000-7000-8000-000000000004"
		folderID = "0193a2b4-0000-7000-8000-000000000005"
		clientID = "0193a2b4-0000-7000-8000-000000000003"
	)
	folderText := fmt.Sprintf("id: %q runner_id: %q resolved_path: \"/work/new-repository\"", folderID, clientID)
	repoText := fmt.Sprintf("id: %q name: \"new-repository\" main_branch: \"main\" folders: {%s}", repoID, folderText)
	reply := wireRoundTrip(t, fixtureMessage(t, "lgtm.v1.CreateRepositoryResponse",
		fmt.Sprintf("repository: {%s} folder: {%s}", repoText, folderText)))
	repo := requiredMessage(t, reply, "repository")
	folder := requiredMessage(t, reply, "folder")
	folders := repo.Get(messageField(t, repo, "folders")).List()
	if folders.Len() != 1 || !proto.Equal(folder.Interface(), folders.Get(0).Message().Interface()) {
		t.Error("the create reply must carry the same specific folder inside its repository")
	}
	watch := wireRoundTrip(t, fixtureMessage(t, "lgtm.v1.WatchRepositoriesResponse",
		fmt.Sprintf("saved: {%s} position: {value: 7}", repoText)))
	if saved := requiredMessage(t, watch, "saved"); !proto.Equal(repo.Interface(), saved.Interface()) {
		t.Error("the created repository and folder must match the saved watch record")
	}
}

func TestSprintFiveProjectRules(t *testing.T) {
	t.Parallel()
	lines := projectSourceLines(t)

	t.Run("WatchProjects", func(t *testing.T) {
		t.Parallel()
		comment := normalize(commentBefore(t, lines, "rpc WatchProjects("))
		requireWrittenRules(t, "WatchProjects", comment, [][2]string{
			{"a session throughout the watch", `session[^.]*(throughout|duration|lifetime)|session[^.]*(while|until)[^.]*watch`},
			{"a replacement snapshot first", `replacement snapshot[^.]*first|first[^.]*replacement snapshot`},
			{"complete saved projects or removed identifiers after the snapshot", `(then|follow|subsequent)[^.]*(full|complete)[^.]*project[^.]*(removed|removal)[^.]*(identifier|id)`},
			{"the shared FeedPosition rules", `(shared|common)[^.]*feedposition|feedposition[^.]*(shared|common)`},
			{"reopening an aborted watch with a replacement snapshot", `aborted[^.]*reopen[^.]*replacement snapshot|reopen[^.]*aborted[^.]*replacement snapshot`},
		})
	})

	t.Run("request keys and replay", func(t *testing.T) {
		t.Parallel()
		for _, method := range []string{"CreateProject", "CreateRepository"} {
			t.Run(method, func(t *testing.T) {
				t.Parallel()
				comment := normalize(commentBefore(t, lines, "rpc "+method+"("))
				requireWrittenRules(t, method, comment, [][2]string{
					{"the call requires Lgtm-Request-Key", `requir[^.]*lgtm-request-key|lgtm-request-key[^.]*requir`},
				})
			})
		}
		requireWrittenRules(t, "Projects creation requests", normalize(lines), [][2]string{
			{"exactly one nonempty key with the store text rules and 256-byte cap", `(one|exactly one) non[- ]?empty[^.]*(lgtm-request-key|request key)[^.]*store[^.]*text[^.]*256[- ]byte`},
			{"request identity includes the caller, procedure and validated semantic request with optional choice presence",
				`request identity[^.]*caller[^.]*procedure[^.]*(validated|decoded|semantic)[^.]*presence[^.]*optional|request identity[^.]*caller[^.]*procedure[^.]*(validated|decoded|semantic)[^.]*optional[^.]*presence`},
			{"matching replay precedes mutable preconditions", `(matching|accepted)[^.]*(replay|retry)[^.]*before[^.]*mutable`},
			{"a conflicting reuse returns already_exists", `(conflicting reuse|different request[^.]*same[^.]*key|same[^.]*key[^.]*different request)[^.]*already_exists`},
		})
	})

	t.Run("CreateProject", func(t *testing.T) {
		t.Parallel()
		comment := normalize(commentBefore(t, lines, "rpc CreateProject("))
		requireWrittenRules(t, "CreateProject", comment, [][2]string{
			{"the project, lead, goal, folder reservation and stored StartAgent command commit in one machine-locked write",
				`(?:^|[.!?] )[^.!?]*project[^.!?]*lead[^.!?]*goal[^.!?]*reserv[^.!?]*startagent[^.!?]*(one|same) write[^.!?]*machine lock|(?:^|[.!?] )[^.!?]*(one|same) write[^.!?]*machine lock[^.!?]*project[^.!?]*lead[^.!?]*goal[^.!?]*reserv[^.!?]*startagent`},
			{"a matching receipt returns both original identities", `(receipt|replay|retry)[^.]*(first|same|original)[^.]*(project and lead|two identities|both identit)`},
			{"the folder selector uses the lowest saved folder identifier for the machine and repository",
				`machine and repository[^.]*lowest[^.]*folder[^.]*identif|lowest[^.]*folder[^.]*identif[^.]*machine and repository`},
			{"the folder selector orders identifiers by ascending bytes", `identif[^.]*ascending byte order|ascending byte order[^.]*identif`},
			{"a held or unusable selected folder never falls through to another checkout",
				`(unusable[^.]*held|held[^.]*unusable)[^.]*(no fallback|without fall(ing)? back|never (choos|select|fall)|does not (choos|select|fall))|(?:never|does not|no) [^.]*(fall back|fallback|second folder)[^.]*(unusable[^.]*held|held[^.]*unusable)`},
			{"the original goal is preserved exactly", `goal[^.]*(verbatim|exact|unchanged)|(preserve|keep)[^.]*exact[^.]*goal`},
			{"the name comes from the first sentence without leading filler and with normalized spaces", `name[^.]*first sentence[^.]*filler[^.]*spaces normalized`},
			{"a generated title is a short phrase", `phrase[^.]*seven words[^.]*42 unicode code points`},
			{"the name is capped at 128 bytes at a character boundary", `128[- ]byte[^.]*(character boundary|complete (character|utf-8))|(character boundary|complete (character|utf-8))[^.]*128[- ]byte`},
			{"the goal limit is 32,768 decoded bytes", `goal[^.]*(32,768|32768)[^.]*(decoded )?bytes|(32,768|32768)[^.]*decoded bytes[^.]*goal`},
			{"the decoded request limit is 262,144 bytes", `(decoded[^.]*request|request[^.]*decoded|body read)[^.]*(262,144|262144)[^.]*bytes|(262,144|262144)[^.]*decoded bytes[^.]*(request|body)`},
			{"omitted choices use defaults", `(omitt|absen)[^.]*choice[^.]*default|default[^.]*when[^.]*(omitt|absen)`},
			{"an explicitly unspecified permission is invalid", `explicit[^.]*unspecified[^.]*invalid|invalid[^.]*explicit[^.]*unspecified`},
			{"fresh checks follow connectivity, inventory readiness, folder eligibility, reservation, capacity and choices",
				`(connectivity|connected)[^.]*(inventory|held starts)[^.]*folder[^.]*reserv[^.]*capacity[^.]*choice`},
			{"the reported capacity is bounded at 64", `(capacity|limit)[^.]*64|64[^.]*(capacity|limit)`},
			{"an agent counts until it is final and the folder hold is clear", `(count|capacit)[^.]*final[^.]*(holds_folder[^.]*false|folder[^.]*(free|released))`},
		})
	})

	t.Run("release evidence and retained records", func(t *testing.T) {
		t.Parallel()
		text := normalize(lines)
		requireWrittenRules(t, "Project reservation and watch", text, [][2]string{
			{"release requires matching AgentStartFailed or AgentEnded or machine removal",
				`(release|reserv)[^.]*(only|requires)[^.]*matching[^.]*(agentstartfailed[^.]*agentended|agentended[^.]*agentstartfailed)[^.]*(machine removal|removal of the machine)`},
			{"the release report follows process-group exit and durable refusal of that start",
				`(report|confirm)[^.]*process[- ]group[^.]*(exit|gone)[^.]*durabl[^.]*refus[^.]*start`},
			{"a command outcome or clock cannot release a reservation",
				`no [^.]*command outcome[^.]*(clock|timeout)[^.]*(release|end|free)|(?:command outcome|clock)[^.]*(never|cannot|does not)[^.]*(release|end|free)[^.]*reserv`},
			{"matching release can record the first commit observed in the same held checkout opened unborn",
				`first commit[^.]*(same|exact)[^.]*held checkout[^.]*unborn|unborn[^.]*(same|exact)[^.]*held checkout[^.]*first commit`},
			{"the first commit and release are recorded in the same write",
				`first commit[^.]*release[^.]*(one|same) write|release[^.]*first commit[^.]*(one|same) write|(one|same) write[^.]*release[^.]*first commit`},
			{"the first commit is filled only when absent or accepted when equal, with no replacement on conflict",
				`(absent|missing)[^.]*first commit[^.]*(equal|same)[^.]*(conflict|different)|first commit[^.]*(absent|missing)[^.]*(equal|same)[^.]*(conflict|different)`},
			{"a valid AgentStarted supplies an optional checked-out branch", `agentstarted[^.]*checked[- ]out branch|checked[- ]out branch[^.]*agentstarted`},
			{"the branch stays absent until reported or when detached", `absent[^.]*(until|before)[^.]*report[^.]*detached|absent[^.]*detached[^.]*(until|before)[^.]*report`},
			{"machine removal preserves the project, repository and lead and the historical machine and folder identifiers",
				`(machine removal|removal of the machine)[^.]*(preserv|retain|keep)[^.]*project[^.]*repositor[^.]*lead[^.]*\. [^.]*machine[^.]*folder[^.]*identif[^.]*(remain|retain|preserv|historical)|(machine removal|removal of the machine)[^.]*(preserv|retain|keep)[^.]*project[^.]*repositor[^.]*lead[^.]*machine[^.]*folder[^.]*identif`},
			{"at most five feed references cover a machine removal", `(?:at most|maximum of) five feed references|(?:at most|maximum of) 5 feed references`},
			{"the repository watch aborts on a global refresh and reopens with a replacement snapshot",
				`repository watch[^.]*(refresh[^.]*abort|abort[^.]*refresh)[^.]*(\. [^.]*)?reopen[^.]*replacement snapshot`},
			{"history repairs publish at most one global refresh for each affected project or repository topic",
				`(one|once)[^.]*global[^.]*refresh[^.]*per[^.]*topic[^.]*projects[^.]*repositories|projects[^.]*repositories[^.]*(one|once)[^.]*global[^.]*refresh[^.]*per[^.]*topic`},
		})
	})

	t.Run("CreateRepository", func(t *testing.T) {
		t.Parallel()
		comment := normalize(commentBefore(t, lines, "rpc CreateRepository("))
		requireWrittenRules(t, "CreateRepository", comment, [][2]string{
			{"the durable operation and MakeRepository are saved together", `operation[^.]*makerepository[^.]*(together|one write|same write)|(one write|same write)[^.]*operation[^.]*makerepository`},
			{"the request receipt identifies the durable operation", `receipt[^.]*(point|identif|reference|holds?)[^.]*operation`},
			{"replay finds the original operation before live availability checks", `(replay|retry|retries)[^.]*original operation[^.]*before[^.]*availability`},
			{"at most 25 seconds of call waiting outside the transaction", `(?:at most|up to) 25 seconds[^.]*outside[^.]*(transaction|write)`},
			{"the creation command expires after 20 seconds", `(command|makerepository)[^.]*expir[^.]*20 seconds|20.second[^.]*expir`},
			{"a matching late report repairs an open or unknown operation before the 24-hour retention expires", `(matching|correlated)[^.]*late report[^.]*open or unknown[^.]*24[- ]hour`},
			{"a repair keeps the first terminal retention timestamp", `(preserve|keep|retain)[^.]*first[^.]*(terminal|retention)[^.]*timestamp`},
			{"the command's ledger outcome is preserved during late report repair", `(keep|retain|preserv)[^.]*(ledger|command)[^.]*outcome|(ledger|command)[^.]*outcome[^.]*(unchanged|preserv|retain)`},
			{"a late report cannot repair a logically expired operation before the sweep", `(logical expiry|logical expiration|logically expir)[^.]*(even if|before)[^.]*sweep|(?:even if|before)[^.]*sweep[^.]*(logical expiry|logical expiration|logically expir)`},
			{"the same key reads the same operation without a second creation", `(replay|retry|same key)[^.]*same operation[^.]*(never|without|no|does not)[^.]*(second|new) creat`},
			{"creation operates locally and refuses an existing entry", `local[^.]*refus[^.]*existing|refus[^.]*existing[^.]*\. [^.]*local`},
			{"success uses the saved root's canonical direct child at the requested name",
				`(saved|stored)[^.]*root[^.]*direct child[^.]*requested name|direct child[^.]*(saved|stored)[^.]*root[^.]*requested name`},
			{"the machine, operation and command must match the report", `(match|correlat)[^.]*machine[^.]*operation[^.]*command|machine[^.]*operation[^.]*command[^.]*(match|correlat)`},
			{"creation facts give both branches as main, a clean checkout, no first commit or origin and remote_omitted false",
				`(?:both branch[^.]*main|main[^.]*both branch)[^.]*clean[^.]*(absent|no)[^.]*first commit[^.]*origin[^.]*remote_omitted[^.]*false`},
			{"a correlated contradictory success gives the path refusal and changes no folder", `contradictory[^.]*(path.unusable|folder path cannot be used)[^.]*(no folder|without changing[^.]*folder)`},
			{"creation and manual attachment reuse the same machine-locked resolved-path lookup",
				`(?:creation|createrepository)[^.]*(?:addrepository|manual attachment|add repository)[^.]*same[^.]*machine.lock[^.]*resolved.path lookup`},
			{"reusing the saved path preserves existing repository and folder identities, later facts and reservations", `(preserv|reus)[^.]*(identifiers|identities)[^.]*later[^.]*facts[^.]*reserv`},
			{"the repository and folder are stored and published in one write even after the caller leaves",
				`(store|persist)[^.]*(facts|repository and folder)[^.]*publish[^.]*one write[^.]*after[^.]*(caller|call)`},
		})
		comment = strings.ReplaceAll(comment, "`", "")
		cutoffReplies := regexp.MustCompile(`(?i)\bcutoff\b[^.!?]*\b(?:deadline_exceeded|unknown)\b`)
		if len(cutoffReplies.FindAllString(comment, -1)) > 1 {
			t.Error("CreateRepository must give a single unknown-outcome rule at the fresh AgentStarts cutoff")
		}
		for _, reply := range []struct {
			rule, condition, code, sentence string
		}{
			{"call wait expiration leaves the operation open",
				`call wait ends without a result[^.]*operation remains open\. the call returns`,
				"deadline_exceeded", "The machine did not answer the folder request."},
			{"ordinary settlement of expired or unsupported without a report",
				`(?:in|during|for) ordinary settlement,? expired or unsupported without a report returns`,
				"deadline_exceeded", "The machine did not take the folder command."},
			{"done, failed, interrupted, timed out and history_restored without a report",
				`done, failed, interrupted, timed out or history_restored without a report returns`,
				"deadline_exceeded", "The outcome of the folder request is unknown."},
			{"the fresh AgentStarts cutoff for creations whose settlement history repair deferred and which still lack an applied report, including known expired or unsupported outcomes",
				`(?:^|[.!?]"? )at the fresh agentstarts cutoff(?: for history repair)?, (?:after eligible retained reports have applied, )?` +
					`(?:only )?(?:a|any) creation whose settlement (?:(?:was|has been) deferred by history repair|history repair deferred)` +
					` and (?:which |that )?still (?:lacks an|has no) applied report, (?:including|even for) (?:a )?known expired or unsupported outcomes?, returns`,
				"deadline_exceeded", "The outcome of the folder request is unknown."},
			{"machine removal while the operation is open or unknown",
				`machine removal ends an open or unknown operation with`,
				"not_found", "The machine was removed."},
		} {
			pattern := `(?i:` + reply.condition + `) ` + reply.code + ` (?:with|and) "` + regexp.QuoteMeta(reply.sentence) + `"`
			if !regexp.MustCompile(pattern).MatchString(comment) {
				t.Errorf("CreateRepository must pair %s with %s and %q", reply.rule, reply.code, reply.sentence)
			}
		}
	})

	t.Run("fixed refusals", func(t *testing.T) {
		t.Parallel()
		type refusal struct{ condition, code, sentence string }
		for _, scope := range []struct {
			name, declaration string
			rows              []refusal
		}{
			{"ProjectService", "service ProjectService {", []refusal{
				{"Session missing or expired at entry", "unauthenticated", "Sign in to continue."},
				{"Session ends during a watch", "unauthenticated", "Sign in again to reopen this watch."},
				{"Watch falls behind", "aborted", "The watch fell behind and must be reopened."},
				{"Malformed JSON body on a protected call", "invalid_argument", "The request body is invalid."},
				{"Machine is disconnected when starting a new operation", "unavailable", "The machine is not connected."},
				{"Invalid machine or repository identifier, or invalid typed path", "invalid_argument", "The machine, repository, or folder path is invalid."},
				{"Invalid or missing request key", "invalid_argument", "The request key is invalid."},
				{"Same key for a different request", "already_exists", "That request key was already used for a different request."},
				{"Unknown machine", "not_found", "The machine was not found."},
				{"Unknown explicit repository at attachment, even if the folder is already saved elsewhere", "not_found", "The repository was not found."},
				{"FOLDER_REFUSAL_NOT_FOUND", "failed_precondition", "Nothing exists at this path."},
				{"FOLDER_REFUSAL_NOT_A_FOLDER", "failed_precondition", "The path is not a folder."},
				{"FOLDER_REFUSAL_NOT_A_GIT_REPOSITORY", "failed_precondition", "The folder is not a Git repository."},
				{"FOLDER_REFUSAL_NOT_READABLE", "failed_precondition", "The folder cannot be read."},
				{"FOLDER_REFUSAL_PATH_NOT_USABLE", "failed_precondition", "The folder path cannot be used."},
				{"Folder does not match the selected repository", "failed_precondition", "The folder does not belong to the selected repository."},
				{"Folder is already attached to another repository and the explicit target exists", "already_exists", "The folder is already saved for another repository."},
				{"Call wait ends or done or failed arrives without a report", "deadline_exceeded", "The machine did not answer the folder request."},
				{"Expired or unsupported without a report", "deadline_exceeded", "The machine did not take the folder command."},
				{"Interrupted or timed out without a report", "deadline_exceeded", "The outcome of the folder request is unknown."},
				{"The machine is removed before the operation finishes", "not_found", "The machine was removed."},
			}},
			{"CreateRepository", "rpc CreateRepository(", []refusal{
				{"The name is invalid", "invalid_argument", "The repository name is invalid."},
				{"The name already exists", "already_exists", "That repository name already exists on the machine."},
				{"The folder cannot be read", "failed_precondition", "The folder cannot be read."},
				{"The root is absent, the path is unusable or unreportable, or creation facts contradict the request", "failed_precondition", "The folder path cannot be used."},
				{"Git initialization failed", "failed_precondition", "The machine could not initialize the repository."},
			}},
			{"CreateProject", "rpc CreateProject(", []refusal{
				{"The machine is checking held starts or awaiting unknown-start cleanup", "unavailable", "The machine is checking its running agents."},
				{"The repository is unknown", "not_found", "The repository was not found."},
				{"The repository has no usable saved folder on the chosen machine", "failed_precondition", "The repository has no usable folder on this machine."},
				{"The selected folder holds a lead", "already_exists", "A lead already holds this folder."},
				{"The machine reached capacity", "resource_exhausted", "The machine has reached its agent limit."},
				{"The harness cannot start a lead", "failed_precondition", "This harness cannot start a lead yet."},
				{"The harness, model or effort choice is unavailable", "failed_precondition", "The selected agent choice is not available on this machine."},
				{"The goal is blank, contains a zero byte or exceeds its byte limit", "invalid_argument", "The goal or message is invalid."},
				{"An identifier or supplied choice is malformed", "invalid_argument", "The identifier, turn, or agent choice is invalid."},
			}},
		} {
			t.Run(scope.name, func(t *testing.T) {
				t.Parallel()
				got := make(map[string]refusal)
				for i, line := range commentBefore(t, lines, scope.declaration) {
					line = strings.ReplaceAll(normalize([]string{line}), "`", "")
					if !strings.HasPrefix(line, "|") {
						continue
					}
					columns := strings.Split(line, "|")
					if len(columns) != 5 || columns[4] != "" {
						t.Errorf("%s comment line %d must have a condition, a Connect code and a display sentence", scope.name, i+1)
						continue
					}
					row := refusal{strings.TrimSpace(columns[1]), strings.TrimSpace(columns[2]), strings.TrimSpace(columns[3])}
					if row == (refusal{"Condition", "Connect code", "Display sentence"}) {
						continue
					}
					if row.condition == "" || row.code == "" || row.sentence == "" {
						t.Errorf("%s comment line %d has an empty refusal column", scope.name, i+1)
						continue
					}
					condition := strings.ToLower(row.condition)
					if _, exists := got[condition]; exists {
						t.Errorf("%s comment line %d repeats a refusal condition", scope.name, i+1)
						continue
					}
					got[condition] = row
				}
				if len(got) != len(scope.rows) {
					t.Errorf("%s has %d distinct refusal conditions, want %d", scope.name, len(got), len(scope.rows))
				}
				for _, row := range scope.rows {
					if got[strings.ToLower(row.condition)] != row {
						t.Errorf("%s must pair %q with %s and %q", scope.name, row.condition, row.code, row.sentence)
					}
				}
			})
		}
	})
}
