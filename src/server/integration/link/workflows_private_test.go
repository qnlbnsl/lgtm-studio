package linktest

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
	"google.golang.org/protobuf/types/dynamicpb"
	"google.golang.org/protobuf/types/known/emptypb"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
)

// websiteMethods returns every method of every service of the website, from the contract itself.
func websiteMethods() []protoreflect.MethodDescriptor {
	var methods []protoreflect.MethodDescriptor
	protoregistry.GlobalFiles.RangeFilesByPackage("lgtm.v1", func(file protoreflect.FileDescriptor) bool {
		for i := range file.Services().Len() {
			for j := range file.Services().Get(i).Methods().Len() {
				methods = append(methods, file.Services().Get(i).Methods().Get(j))
			}
		}
		return true
	})
	return methods
}

// eachWithField returns one message of a kind for each way to the fields that match, with only that
// field set.
func eachWithField(d protoreflect.MessageDescriptor, match func(name string) bool, value string, seen []protoreflect.FullName) map[string]proto.Message {
	found := map[string]proto.Message{}
	if slices.Contains(seen, d.FullName()) {
		return found
	}
	seen = append(slices.Clone(seen), d.FullName())
	for i := range d.Fields().Len() {
		field := d.Fields().Get(i)
		if field.Kind() == protoreflect.StringKind && !field.IsMap() && match(string(field.Name())) {
			m := dynamicpb.NewMessage(d)
			if field.IsList() {
				m.Mutable(field).List().Append(protoreflect.ValueOfString(value))
			} else {
				m.Set(field, protoreflect.ValueOfString(value))
			}
			found[string(field.Name())] = m
		}
		if field.Message() == nil || field.IsMap() {
			continue
		}
		for path, inner := range eachWithField(field.Message(), match, value, seen) {
			m := dynamicpb.NewMessage(d)
			if field.IsList() {
				m.Mutable(field).List().Append(protoreflect.ValueOfMessage(inner.ProtoReflect()))
			} else {
				m.Set(field, protoreflect.ValueOfMessage(inner.ProtoReflect()))
			}
			found[string(field.Name())+"."+path] = m
		}
	}
	return found
}

// callWebsite calls a method with the bytes of a request, and returns the bytes of the response, or
// of the first responses of a watch.
func (f *workflowsFixture) callWebsite(t *testing.T, client *http.Client, method protoreflect.MethodDescriptor, request proto.Message) ([]byte, error) {
	t.Helper()
	body, err := proto.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	message := &emptypb.Empty{}
	message.ProtoReflect().SetUnknown(body)
	call := partThreeBKeyed(message)
	url := f.server.URL + "/" + string(method.Parent().FullName()) + "/" + string(method.Name())
	c := connect.NewClient[emptypb.Empty, emptypb.Empty](client, url)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	if !method.IsStreamingServer() {
		reply, err := c.CallUnary(ctx, call)
		if err != nil {
			return nil, err
		}
		return reply.Msg.ProtoReflect().GetUnknown(), nil
	}
	stream, err := c.CallServerStream(ctx, call)
	if err != nil {
		return nil, err
	}
	defer stream.Close()
	time.AfterFunc(time.Second, cancel)
	var received []byte
	for stream.Receive() {
		received = append(received, stream.Msg().ProtoReflect().GetUnknown()...)
	}
	if err := stream.Err(); err != nil && !errors.Is(err, context.Canceled) && connect.CodeOf(err) != connect.CodeCanceled {
		return received, err
	}
	return received, nil
}

func namesARepository(name string) bool {
	return name == "repository_id" || name == "repository_ids" || strings.HasSuffix(name, "_repository_id")
}

// The private folder of a project without a repository has a row among the repositories. The website
// never learns its identifier, and no call accepts it. The methods come from the contract, so a
// later method is covered too. The project itself works through its own identifier: its board, its
// checkout, its tests, a preview and its result.
func TestWorkflowPrivateFolderStaysPrivate(t *testing.T) {
	t.Parallel()
	f := newWorkflowsFixture(t)
	f.plan7 = func(_ int, id string, _ *linkv1.StartAgent) sprintSevenConfig {
		config := f.config(id)
		config.Turns = [][]sprintSevenAction{{{Where: "where"}, sevenWait("go"), returnResult("result", "Done."), sevenWait("end")}}
		return config
	}
	project := f.create(t, "one-writer", "Write a note", false)
	lead := project.GetLeadAgentId()
	writer, _ := f.startAgentOf(t, lead)
	where := f.where(t, writer, "where")
	hidden := scalar[string](t, f.db, "SELECT id FROM repositories WHERE scratch")
	folder := scalar[string](t, f.db, "SELECT id FROM repository_folders WHERE repository_id = (SELECT id FROM repositories WHERE scratch)")
	client := copyProjectHTTPClient(f.server.HTTPClient)

	restAChange(t, "enable previews", f.page.SetRunnerRoles, &webv1.SetRunnerRolesRequest{Id: f.id, RunsAgents: true, RunsPreviews: true})
	previews := lgtmv1connect.NewPreviewServiceClient(client, f.server.URL)
	command, _ := buildRestGProduct(t).command(t)
	saved, err := previews.SavePreview(t.Context(), partThreeBKeyed(&webv1.SavePreviewRequest{ProjectId: project.GetProjectId(), Name: "Note", Command: command, Port: restGFreePort(t)}))
	if err != nil || saved.Msg.GetPreview().GetProjectId() != project.GetProjectId() || saved.Msg.GetPreview().GetRunnerId() != f.id {
		t.Fatalf("The preview of the project was answered with %v, %v.", saved, err)
	}
	if _, err := previews.StartPreview(t.Context(), partThreeBKeyed(&webv1.StartPreviewRequest{Id: saved.Msg.GetPreview().GetId()})); err != nil {
		t.Fatalf("The preview of the project did not start: %v", err)
	}
	waitFor(t, sprintSixWait, "the preview of the project to run", func() bool {
		list := partThreeASnapshot(t, "previews", func(ctx context.Context) (*connect.ServerStreamForClient[webv1.WatchPreviewsResponse], error) {
			return previews.WatchPreviews(ctx, connect.NewRequest(&webv1.WatchPreviewsRequest{ProjectId: project.GetProjectId()}))
		}).GetAll().GetPreviews()
		return len(list) == 1 && list[0].GetState() == webv1.PreviewState_PREVIEW_STATE_RUNNING
	})

	refused := 0
	for _, method := range websiteMethods() {
		// This fixture serves no Mermaid maps, and no server answers for a live drawing yet.
		if method.Parent().Name() == "MapService" || method.Parent().Name() == "DesignRoomService" {
			continue
		}
		for path, request := range eachWithField(method.Input(), namesARepository, hidden, nil) {
			_, err := f.callWebsite(t, client, method, request)
			if connect.CodeOf(err) != connect.CodeNotFound || !strings.Contains(err.Error(), "Studio does not know this repository.") {
				t.Errorf("%s with the private row in %s was answered with %v.", method.FullName(), path, err)
			}
			refused++
		}
		// A folder is named by its own identifier. Only the calls of a checkout take one.
		for path, request := range eachWithField(method.Input(), func(name string) bool { return name == "folder_id" }, folder, nil) {
			if _, err := f.callWebsite(t, client, method, request); err == nil {
				t.Errorf("%s accepted the private folder in %s.", method.FullName(), path)
			}
		}
	}
	if refused < 60 {
		t.Fatalf("Only %d fields of the contract name a repository, so the check misses some.", refused)
	}

	var read atomic.Int32
	var reads sync.WaitGroup
	slots := make(chan struct{}, 8)
	for _, method := range websiteMethods() {
		name := string(method.Name())
		if !slices.ContainsFunc([]string{"Watch", "List", "Get", "Read"}, func(prefix string) bool { return strings.HasPrefix(name, prefix) }) {
			continue
		}
		requests := []proto.Message{&emptypb.Empty{}}
		for id, field := range map[string]string{project.GetProjectId(): "project_id", lead: "agent_id"} {
			for _, request := range eachWithField(method.Input(), func(name string) bool { return name == field }, id, nil) {
				requests = append(requests, request)
			}
		}
		for _, request := range requests {
			reads.Go(func() {
				slots <- struct{}{}
				defer func() { <-slots }()
				body, err := f.callWebsite(t, client, method, request)
				if err == nil {
					read.Add(1)
				}
				for what, secret := range map[string]string{"the private row": hidden, "the private folder": folder, "the name of the private folder": "studio-project:"} {
					if bytes.Contains(body, []byte(secret)) || err != nil && strings.Contains(err.Error(), secret) {
						t.Errorf("%s sent %s to the website for %v.", method.FullName(), what, request)
					}
				}
			})
		}
	}
	reads.Wait()
	if n := read.Load(); n < 60 {
		t.Fatalf("Only %d reads were answered, so the check misses some.", n)
	}

	checkouts, err := lgtmv1connect.NewFileServiceClient(client, f.server.URL).ListCheckouts(t.Context(), connect.NewRequest(&webv1.ListCheckoutsRequest{ProjectId: project.GetProjectId()}))
	if err != nil || len(checkouts.Msg.GetCheckouts()) != 1 || checkouts.Msg.GetCheckouts()[0].GetRef().GetAgentId() != lead || checkouts.Msg.GetCheckouts()[0].GetBranch() != where.Branch {
		t.Fatalf("The checkouts of the project are %v, %v, want the writer's alone.", checkouts, err)
	}
	if _, err := lgtmv1connect.NewTestServiceClient(client, f.server.URL).GetTestSettings(t.Context(), connect.NewRequest(&webv1.GetTestSettingsRequest{ProjectId: project.GetProjectId()})); err != nil {
		t.Fatalf("The test settings of the project were not read: %v", err)
	}
	f.release(t, writer, "go")
	if run := f.waitRun(t, project.GetProjectId(), "the run to finish", func(run *webv1.WorkflowRun) bool {
		return run.GetState() == webv1.WorkflowRunState_WORKFLOW_RUN_STATE_FINISHED
	}); runStep(run, "write").GetResult() != "Done." {
		t.Fatalf("The finished run shows %v.", run)
	}
}
