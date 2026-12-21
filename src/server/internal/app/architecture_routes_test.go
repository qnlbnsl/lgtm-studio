package app

import (
	"bytes"
	"io"
	"net/http"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

// TestTheConsentForTheMapToolsIsRoutedOnAndOff calls the assembled application over its router, as
// the website does (issue 2407). The owner turns the consent of a repository on and off, and each
// change is stored and comes back in the routed watch of the repository's Architecture state.
func TestTheConsentForTheMapToolsIsRoutedOnAndOff(t *testing.T) {
	t.Parallel()
	f := startProjectApp(t)
	storetest.Exec(t, f.obs, `INSERT INTO repositories (id, name, main_branch, remote_omitted) VALUES ('routed', 'routed', 'main', false)`)
	client := lgtmv1connect.NewArchitectureServiceClient(f.http, f.cfg.PublicURL)

	set := func(key string, on bool) {
		t.Helper()
		request := connect.NewRequest(&lgtmv1.SetArchitectureMapForAgentsRequest{RepositoryId: "routed", On: on})
		request.Header().Set(store.RequestKeyHeader, key)
		if _, err := client.SetArchitectureMapForAgents(t.Context(), request); err != nil {
			t.Fatalf("The routed consent %v was refused: %v", on, err)
		}
	}
	watched := func() bool {
		t.Helper()
		stream, err := client.WatchArchitecture(t.Context(), connect.NewRequest(&lgtmv1.WatchArchitectureRequest{RepositoryId: "routed"}))
		if err != nil {
			t.Fatal(err)
		}
		defer stream.Close()
		if !stream.Receive() {
			t.Fatalf("The routed watch sent no state: %v", stream.Err())
		}
		states := stream.Msg().GetAll().GetStates()
		if len(states) != 1 {
			t.Fatalf("The routed watch sent %d states, want 1.", len(states))
		}
		return states[0].GetMapForAgents()
	}
	stored := func() bool {
		t.Helper()
		return storetest.Scalar[bool](t, f.obs, `SELECT map_for_agents FROM architecture_repositories WHERE repository_id = 'routed'`)
	}

	if watched() {
		t.Fatal("The consent is on before the owner turned it on.")
	}
	set("consent-on", true)
	if !stored() || !watched() {
		t.Fatalf("After turning it on, the consent is stored %v and watched %v.", stored(), watched())
	}
	set("consent-off", false)
	if stored() || watched() {
		t.Fatalf("After turning it off, the consent is stored %v and watched %v.", stored(), watched())
	}
}

// TestNewLeadsListTheMapToolsByTheProjectAndTheConsent creates projects over the assembled
// application's router, as the website does, and reads the start of each new lead (issue 2447). The
// start of a work project's lead lists map_find, map_show and map_path only while the consent of
// its repository is on. The repository agent never lists them, also with the consent on, because
// every call of them from the repository's own project would be refused.
func TestNewLeadsListTheMapToolsByTheProjectAndTheConsent(t *testing.T) {
	t.Parallel()
	f := startProjectApp(t)
	_, peer, message := prepareAppLead(t, f, lgtmv1.ProjectKind_PROJECT_KIND_WORK)
	client := lgtmv1connect.NewArchitectureServiceClient(f.http, f.cfg.PublicURL)
	share := func(key string, on bool) {
		t.Helper()
		request := connect.NewRequest(&lgtmv1.SetArchitectureMapForAgentsRequest{RepositoryId: message.GetRepositoryId(), On: on})
		request.Header().Set(store.RequestKeyHeader, key)
		if _, err := client.SetArchitectureMapForAgents(t.Context(), request); err != nil {
			t.Fatalf("The routed consent %v was refused: %v", on, err)
		}
	}
	// create makes a project of the kind and returns whether its lead's start lists the map tools.
	create := func(kind lgtmv1.ProjectKind, key, goal string) bool {
		t.Helper()
		msg := proto.CloneOf(message)
		msg.Kind, msg.Goal = kind, goal
		reply, err := f.web.CreateProject(t.Context(), projectRequest(msg, key))
		if err != nil {
			t.Fatalf("The project %s was not created: %v", key, err)
		}
		start := peer.receive(t).GetCommand().GetStartAgent()
		if start.GetAgentId() != reply.Msg.GetLeadAgentId() {
			t.Fatalf("The next command started %q, want the lead %q.", start.GetAgentId(), reply.Msg.GetLeadAgentId())
		}
		return start.GetMapTools()
	}

	if create(lgtmv1.ProjectKind_PROJECT_KIND_WORK, "map-tools-consent-off", "Build it without the map.") {
		t.Error("A work project's lead lists the map tools while the consent is off.")
	}
	share("map-tools-consent-on", true)
	if !create(lgtmv1.ProjectKind_PROJECT_KIND_WORK, "map-tools-consent-on-work", "Build it with the map.") {
		t.Error("A work project's lead does not list the map tools while the consent is on.")
	}
	if create(lgtmv1.ProjectKind_PROJECT_KIND_REPOSITORY, "map-tools-consent-on-repository", "Look after the repository.") {
		t.Error("The repository agent lists the map tools, and every call of them would be refused.")
	}
}

// TestEverySignedInArchitectureCallReachesTheService calls every method of ArchitectureService from
// the contract over the assembled router with the owner's session and an empty request. Each call
// reaches the service, which may refuse the empty request, and none is answered as a procedure that
// the router does not know. A method that the router does not register fails here.
func TestEverySignedInArchitectureCallReachesTheService(t *testing.T) {
	t.Parallel()
	f := startProjectApp(t)
	methods := lgtmv1.File_lgtm_v1_architecture_proto.Services().ByName("ArchitectureService").Methods()
	for i := range methods.Len() {
		method := methods.Get(i)
		procedure := "/" + lgtmv1connect.ArchitectureServiceName + "/" + string(method.Name())
		t.Run(string(method.Name()), func(t *testing.T) {
			// Serial. The cases share the running server and its state.
			request, err := http.NewRequestWithContext(t.Context(), http.MethodPost, strings.TrimSuffix(f.cfg.PublicURL, "/")+procedure, strings.NewReader("{}"))
			if err != nil {
				t.Fatal(err)
			}
			if method.IsStreamingServer() {
				request.Header.Set("Content-Type", "application/connect+json")
			} else {
				request.Header.Set("Content-Type", "application/json")
			}
			request.Header.Set("Connect-Protocol-Version", "1")
			request.Header.Set(store.RequestKeyHeader, "route-"+string(method.Name()))
			response, err := f.http.Do(request)
			if err != nil {
				t.Fatal(err)
			}
			defer response.Body.Close()
			body, err := io.ReadAll(response.Body)
			if err != nil {
				t.Fatal(err)
			}
			// A refusal of the protocol would hide a missing route, so it fails too.
			if response.StatusCode == http.StatusNotFound || bytes.Contains(body, []byte(`"unimplemented"`)) ||
				bytes.Contains(body, []byte("Connect-Protocol-Version")) {
				t.Errorf("The router does not dispatch %s: HTTP %d %s", procedure, response.StatusCode, body)
			}
		})
	}
}
