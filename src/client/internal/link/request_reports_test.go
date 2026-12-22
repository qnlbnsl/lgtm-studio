package link

import (
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

const (
	testRunID  = "0190a4b2-7c1d-7e2f-ba3b-4c5d6e7f8094"
	testItemID = "0190a4b2-7c1d-7e2f-8a3b-4c5d6e7f8095"
)

func requestAskedEvent(permission *linkv1.PermissionAsked) *linkv1.Event {
	return &linkv1.Event{HappenedAt: timestamppb.New(tNow), Report: &linkv1.Event_RequestAsked{RequestAsked: &linkv1.RequestAsked{
		AgentId: testAgentID, StartId: testStartID, RunId: testRunID, Turn: 2, Request: 1, ItemId: proto.String(testItemID),
		Body: &linkv1.RequestAsked_Permission{Permission: permission},
	}}}
}

// TestRequestReportsPassTheLink checks that the link's filter and its report check accept the
// reports RequestAsked and RequestClosed within the contract's bounds (s1-int-client, item 1). The
// filter masks a display text and leaves out a key that holds a secret.
func TestRequestReportsPassTheLink(t *testing.T) {
	t.Parallel()
	const secret = "sk-test-0123456789abcdef"
	filter := NewOutgoingFilter()
	filter.AddSecrets(secret)
	screened := func(t *testing.T, event *linkv1.Event) *linkv1.Event {
		t.Helper()
		data, err := filter.encodeFilteredReport(event)
		if err != nil {
			t.Fatalf("the link refused a request report: %v", err)
		}
		report, err := decodeReport(data)
		if err != nil {
			t.Fatal("the stored request report does not pass the replay check")
		}
		return report
	}

	t.Run("a command with its folder", func(t *testing.T) {
		t.Parallel()
		report := screened(t, requestAskedEvent(&linkv1.PermissionAsked{
			Action: linkv1.RequestAction_REQUEST_ACTION_EXECUTE, Title: "Run the tests", Preview: "go test",
			Subject: &linkv1.PermissionAsked_Command{Command: "TOKEN=" + secret + " go test ./..."},
			Folder:  proto.String("/work/repo"),
		})).GetRequestAsked()
		permission := report.GetPermission()
		if permission.GetCommand() != "TOKEN="+redactedText+" go test ./..." || permission.GetFolder() != "/work/repo" ||
			report.GetItemId() != testItemID || report.GetRequest() != 1 {
			t.Fatalf("the request passed as %v", report)
		}
	})
	t.Run("a command that screening changed is not whole", func(t *testing.T) {
		t.Parallel()
		// Review round 2 of issue 1904: the runner marked both commands whole, and only the one
		// that screening left unchanged stays whole.
		changed := screened(t, requestAskedEvent(&linkv1.PermissionAsked{
			Action: linkv1.RequestAction_REQUEST_ACTION_EXECUTE, Title: "Run", SubjectWhole: true,
			Subject: &linkv1.PermissionAsked_Command{Command: "TOKEN=" + secret + " make"},
		})).GetRequestAsked().GetPermission()
		if changed.GetCommand() != "TOKEN="+redactedText+" make" || changed.GetSubjectWhole() {
			t.Fatalf("the screened command passed as %q, whole %t, want it not whole", changed.GetCommand(), changed.GetSubjectWhole())
		}
		kept := screened(t, requestAskedEvent(&linkv1.PermissionAsked{
			Action: linkv1.RequestAction_REQUEST_ACTION_EXECUTE, Title: "Run", SubjectWhole: true,
			Subject: &linkv1.PermissionAsked_Command{Command: "make"},
		})).GetRequestAsked().GetPermission()
		if !kept.GetSubjectWhole() {
			t.Fatal("a command that screening left unchanged passed as not whole")
		}
	})
	t.Run("keys that hold a secret are left out", func(t *testing.T) {
		t.Parallel()
		report := screened(t, requestAskedEvent(&linkv1.PermissionAsked{
			Action: linkv1.RequestAction_REQUEST_ACTION_EXECUTE, Title: "Run",
			Subject: &linkv1.PermissionAsked_Command{Command: "make"}, Folder: proto.String("/work/" + secret),
		})).GetRequestAsked()
		if report.GetPermission().Folder != nil {
			t.Fatal("a folder that holds a secret was kept")
		}
		files := screened(t, requestAskedEvent(&linkv1.PermissionAsked{
			Action: linkv1.RequestAction_REQUEST_ACTION_EDIT, Title: "Edit",
			Subject: &linkv1.PermissionAsked_Files{Files: &linkv1.RequestFiles{Paths: []string{"/work/a.go", "/work/" + secret + ".env"}}},
		})).GetRequestAsked().GetPermission().GetFiles()
		if len(files.GetPaths()) != 1 || files.GetPaths()[0] != "/work/a.go" || !files.GetUnresolved() {
			t.Fatalf("the files passed as %v, want the path without the secret left out", files)
		}
		host := screened(t, requestAskedEvent(&linkv1.PermissionAsked{
			Action: linkv1.RequestAction_REQUEST_ACTION_FETCH, Title: "Fetch",
			Subject: &linkv1.PermissionAsked_Host{Host: secret + ".example.com"},
		})).GetRequestAsked().GetPermission()
		if host.GetSubject() != nil {
			t.Fatal("a host that holds a secret was kept")
		}
	})
	t.Run("a long title is cut", func(t *testing.T) {
		t.Parallel()
		permission := screened(t, requestAskedEvent(&linkv1.PermissionAsked{
			Action: linkv1.RequestAction_REQUEST_ACTION_TOOL, Title: strings.Repeat("t", 600),
			Subject: &linkv1.PermissionAsked_Tool{Tool: &linkv1.RequestTool{Server: "github", Name: "create_issue"}},
		})).GetRequestAsked().GetPermission()
		if len(permission.GetTitle()) != requestTitleLimit || !permission.GetCut() || permission.GetTool().GetName() != "create_issue" {
			t.Fatalf("the long title passed with %d bytes, cut %t", len(permission.GetTitle()), permission.GetCut())
		}
	})
	t.Run("a mode request and a question", func(t *testing.T) {
		t.Parallel()
		screened(t, requestAskedEvent(&linkv1.PermissionAsked{
			Action: linkv1.RequestAction_REQUEST_ACTION_MODE, Title: "Leave plan mode", Preview: "1. Build it.",
			Choices: []*linkv1.RequestChoice{
				{Id: 0, Label: "Yes", Allows: true, Level: linkv1.PermissionLevel_PERMISSION_LEVEL_ASK_BEFORE_EVERY_CHANGE},
				{Id: 2, Label: "No"},
			},
		}))
		question := requestAskedEvent(nil)
		question.GetRequestAsked().Body = &linkv1.RequestAsked_Question{Question: &linkv1.QuestionAsked{
			Message: "Pick one", Questions: []*linkv1.Question{{Header: "Color", Text: "Which color?",
				Options: []*linkv1.QuestionOption{{Label: "Red"}, {Label: "Blue", Description: "The sky"}}}},
		}}
		screened(t, question)
	})
	t.Run("a withdrawal", func(t *testing.T) {
		t.Parallel()
		closed := screened(t, &linkv1.Event{HappenedAt: timestamppb.New(tNow), Report: &linkv1.Event_RequestClosed{
			RequestClosed: &linkv1.RequestClosed{AgentId: testAgentID, StartId: testStartID, RunId: testRunID, Request: 4},
		}}).GetRequestClosed()
		if closed.GetRequest() != 4 {
			t.Fatalf("the withdrawal passed as %v", closed)
		}
	})

	// The report check refuses what the contract does not allow.
	for _, tc := range []struct {
		name  string
		event *linkv1.Event
	}{
		{"request zero", func() *linkv1.Event {
			event := requestAskedEvent(&linkv1.PermissionAsked{Action: linkv1.RequestAction_REQUEST_ACTION_SANDBOX, Title: "Widen"})
			event.GetRequestAsked().Request = 0
			return event
		}()},
		{"an item that is not an identifier", func() *linkv1.Event {
			event := requestAskedEvent(&linkv1.PermissionAsked{Action: linkv1.RequestAction_REQUEST_ACTION_SANDBOX, Title: "Widen"})
			event.GetRequestAsked().ItemId = proto.String("toolu_1")
			return event
		}()},
		{"a title above its limit", requestAskedEvent(&linkv1.PermissionAsked{Action: linkv1.RequestAction_REQUEST_ACTION_SANDBOX, Title: strings.Repeat("t", 513)})},
		{"a relative path", requestAskedEvent(&linkv1.PermissionAsked{Action: linkv1.RequestAction_REQUEST_ACTION_READ,
			Subject: &linkv1.PermissionAsked_Files{Files: &linkv1.RequestFiles{Paths: []string{"a.go"}}}})},
		{"a command of a read", requestAskedEvent(&linkv1.PermissionAsked{Action: linkv1.RequestAction_REQUEST_ACTION_READ,
			Subject: &linkv1.PermissionAsked_Command{Command: "cat a.go"}})},
		{"choices of a command", requestAskedEvent(&linkv1.PermissionAsked{Action: linkv1.RequestAction_REQUEST_ACTION_EXECUTE,
			Choices: []*linkv1.RequestChoice{{Id: 0, Label: "Yes"}}})},
		{"a mode request without choices", requestAskedEvent(&linkv1.PermissionAsked{Action: linkv1.RequestAction_REQUEST_ACTION_MODE})},
		{"no body", requestAskedEvent(nil)},
		{"a withdrawal of request zero", &linkv1.Event{HappenedAt: timestamppb.New(tNow), Report: &linkv1.Event_RequestClosed{
			RequestClosed: &linkv1.RequestClosed{AgentId: testAgentID, StartId: testStartID, RunId: testRunID},
		}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if tc.event.GetRequestAsked() != nil && tc.event.GetRequestAsked().GetPermission() == nil &&
				tc.event.GetRequestAsked().GetQuestion() == nil {
				tc.event.GetRequestAsked().Body = nil
			}
			if isUnnumberedReport(tc.event) {
				t.Fatal("the report check accepted a request report that the contract does not allow")
			}
		})
	}
}

// TestResumeWithoutTurnIsAdmitted checks that the link admits a start with an empty goal only as a
// resume that writes no message (s1-int-client, item 7).
func TestResumeWithoutTurnIsAdmitted(t *testing.T) {
	t.Parallel()
	start := func(goal string, resume *string, opening uint64) *linkv1.Command {
		return &linkv1.Command{Id: testCommandID, Action: &linkv1.Command_StartAgent{StartAgent: &linkv1.StartAgent{
			AgentId: testAgentID, Harness: "claude", ResolvedPath: "/work/repo", Goal: goal, ResumeSessionId: resume,
			OpeningTurn: opening, PermissionLevel: linkv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW,
		}}}
	}
	session := proto.String("session-1")
	for _, tc := range []struct {
		name  string
		cmd   *linkv1.Command
		valid bool
	}{
		{"a resume without a turn", start("", session, 0), true},
		{"a resume with a goal", start("Go on.", session, 5), true},
		{"an empty goal without a session", start("", nil, 0), false},
		{"an empty goal with an opening turn", start("", session, 5), false},
		{"a blank goal on a resume", start("  ", session, 0), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			kind, err := runnerCommandKind(tc.cmd)
			if tc.valid && (err != nil || kind != runnerStart) {
				t.Fatalf("a valid start was refused: kind %d, %v", kind, err)
			}
			if !tc.valid && err == nil {
				t.Fatal("an invalid start was admitted")
			}
		})
	}
}
