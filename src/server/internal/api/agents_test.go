package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	webrpc "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/api"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/transport"
)

const (
	agentRouterTextLimit = 32 << 10
	agentRouterBodyLimit = 256 << 10
	agentTextTooLong     = "The route probe received text one byte over the limit."
)

var agentRouterRoutes = []projectRoute{
	{"CreateModelProjectIntent", webrpc.AgentServiceCreateModelProjectIntentProcedure, false},
	{"GrantModelOverride", webrpc.AgentServiceGrantModelOverrideProcedure, false},
	{"RevokeModelOverride", webrpc.AgentServiceRevokeModelOverrideProcedure, false},
	{"WatchAgents", webrpc.AgentServiceWatchAgentsProcedure, true},
	{"WatchThread", webrpc.AgentServiceWatchThreadProcedure, true},
	{"WatchHarnessChoices", webrpc.AgentServiceWatchHarnessChoicesProcedure, true},
	{"SendMessage", webrpc.AgentServiceSendMessageProcedure, false},
	{"RequestHandoff", webrpc.AgentServiceRequestHandoffProcedure, false},
	{"CancelReply", webrpc.AgentServiceCancelReplyProcedure, false},
	{"StopAgent", webrpc.AgentServiceStopAgentProcedure, false},
	{"WatchProjects", webrpc.ProjectServiceWatchProjectsProcedure, true},
	{"CreateRepository", webrpc.ProjectServiceCreateRepositoryProcedure, false},
	{"CreateProject", webrpc.ProjectServiceCreateProjectProcedure, false},
}

type agentRouteCall struct {
	procedure string
	text      string
	unknown   []byte
}

type agentRouteCalls struct {
	count atomic.Int32
	last  atomic.Pointer[agentRouteCall]
}

func (c *agentRouteCalls) enter(ctx context.Context, procedure string, msg proto.Message, text string) error {
	c.last.Store(&agentRouteCall{procedure, text, bytes.Clone(msg.ProtoReflect().GetUnknown())})
	c.count.Add(1)
	if _, ok := api.SessionVerifier(ctx); !ok {
		return connect.NewError(connect.CodeInternal, errors.New("The route probe received no verified session."))
	}
	if len(text) > agentRouterTextLimit {
		return connect.NewError(connect.CodeInvalidArgument, errors.New(agentTextTooLong))
	}
	return nil
}

// agentRouterProbe and agentProjectRouterProbe are test doubles for the generated services.
type agentRouterProbe struct {
	webrpc.UnimplementedAgentServiceHandler
	calls *agentRouteCalls
}

func (p agentRouterProbe) CreateModelProjectIntent(ctx context.Context, req *connect.Request[webv1.CreateModelProjectIntentRequest]) (*connect.Response[webv1.CreateModelProjectIntentResponse], error) {
	return connect.NewResponse(&webv1.CreateModelProjectIntentResponse{}), p.calls.enter(ctx, webrpc.AgentServiceCreateModelProjectIntentProcedure, req.Msg, req.Msg.GetGoal())
}
func (p agentRouterProbe) GrantModelOverride(ctx context.Context, req *connect.Request[webv1.GrantModelOverrideRequest]) (*connect.Response[webv1.GrantModelOverrideResponse], error) {
	return connect.NewResponse(&webv1.GrantModelOverrideResponse{}), p.calls.enter(ctx, webrpc.AgentServiceGrantModelOverrideProcedure, req.Msg, "")
}
func (p agentRouterProbe) RevokeModelOverride(ctx context.Context, req *connect.Request[webv1.RevokeModelOverrideRequest]) (*connect.Response[webv1.RevokeModelOverrideResponse], error) {
	return connect.NewResponse(&webv1.RevokeModelOverrideResponse{}), p.calls.enter(ctx, webrpc.AgentServiceRevokeModelOverrideProcedure, req.Msg, "")
}

func (p agentRouterProbe) WatchAgents(ctx context.Context, req *connect.Request[webv1.WatchAgentsRequest], stream *connect.ServerStream[webv1.WatchAgentsResponse]) error {
	if err := p.calls.enter(ctx, webrpc.AgentServiceWatchAgentsProcedure, req.Msg, ""); err != nil {
		return err
	}
	return transport.Send(ctx, func() error {
		return stream.Send(&webv1.WatchAgentsResponse{Change: &webv1.WatchAgentsResponse_All{All: &webv1.AgentList{}}})
	})
}

func (p agentRouterProbe) WatchThread(ctx context.Context, req *connect.Request[webv1.WatchThreadRequest], stream *connect.ServerStream[webv1.WatchThreadResponse]) error {
	if err := p.calls.enter(ctx, webrpc.AgentServiceWatchThreadProcedure, req.Msg, ""); err != nil {
		return err
	}
	return transport.Send(ctx, func() error {
		return stream.Send(&webv1.WatchThreadResponse{Change: &webv1.WatchThreadResponse_All{All: &webv1.ThreadItemList{}}})
	})
}

func (p agentRouterProbe) WatchHarnessChoices(ctx context.Context, req *connect.Request[webv1.WatchHarnessChoicesRequest], stream *connect.ServerStream[webv1.WatchHarnessChoicesResponse]) error {
	if err := p.calls.enter(ctx, webrpc.AgentServiceWatchHarnessChoicesProcedure, req.Msg, ""); err != nil {
		return err
	}
	return transport.Send(ctx, func() error {
		return stream.Send(&webv1.WatchHarnessChoicesResponse{Change: &webv1.WatchHarnessChoicesResponse_All{All: &webv1.HarnessChoiceList{}}})
	})
}

func (p agentRouterProbe) SendMessage(ctx context.Context, req *connect.Request[webv1.SendMessageRequest]) (*connect.Response[webv1.SendMessageResponse], error) {
	return connect.NewResponse(&webv1.SendMessageResponse{}), p.calls.enter(ctx, webrpc.AgentServiceSendMessageProcedure, req.Msg, req.Msg.GetText())
}

func (p agentRouterProbe) RequestHandoff(ctx context.Context, req *connect.Request[webv1.RequestHandoffRequest]) (*connect.Response[webv1.RequestHandoffResponse], error) {
	return connect.NewResponse(&webv1.RequestHandoffResponse{}), p.calls.enter(ctx, webrpc.AgentServiceRequestHandoffProcedure, req.Msg, "")
}

func (p agentRouterProbe) CancelReply(ctx context.Context, req *connect.Request[webv1.CancelReplyRequest]) (*connect.Response[webv1.CancelReplyResponse], error) {
	return connect.NewResponse(&webv1.CancelReplyResponse{}), p.calls.enter(ctx, webrpc.AgentServiceCancelReplyProcedure, req.Msg, "")
}

func (p agentRouterProbe) StopAgent(ctx context.Context, req *connect.Request[webv1.StopAgentRequest]) (*connect.Response[webv1.StopAgentResponse], error) {
	return connect.NewResponse(&webv1.StopAgentResponse{}), p.calls.enter(ctx, webrpc.AgentServiceStopAgentProcedure, req.Msg, "")
}

type agentProjectRouterProbe struct {
	*projectRouterProbe
	calls *agentRouteCalls
}

func (p agentProjectRouterProbe) WatchProjects(ctx context.Context, req *connect.Request[webv1.WatchProjectsRequest], stream *connect.ServerStream[webv1.WatchProjectsResponse]) error {
	if err := p.calls.enter(ctx, webrpc.ProjectServiceWatchProjectsProcedure, req.Msg, ""); err != nil {
		return err
	}
	return transport.Send(ctx, func() error {
		return stream.Send(&webv1.WatchProjectsResponse{Change: &webv1.WatchProjectsResponse_All{All: &webv1.ProjectList{}}})
	})
}

func (p agentProjectRouterProbe) CreateRepository(ctx context.Context, req *connect.Request[webv1.CreateRepositoryRequest]) (*connect.Response[webv1.CreateRepositoryResponse], error) {
	return connect.NewResponse(&webv1.CreateRepositoryResponse{}), p.calls.enter(ctx, webrpc.ProjectServiceCreateRepositoryProcedure, req.Msg, "")
}

func (p agentProjectRouterProbe) CreateProject(ctx context.Context, req *connect.Request[webv1.CreateProjectRequest]) (*connect.Response[webv1.CreateProjectResponse], error) {
	return connect.NewResponse(&webv1.CreateProjectResponse{}), p.calls.enter(ctx, webrpc.ProjectServiceCreateProjectProcedure, req.Msg, req.Msg.GetGoal())
}

func agentRouterOptions(t *testing.T, fixture sessionDatabase) api.Options {
	t.Helper()
	return api.Options{
		Origins:  testOriginPolicy(t, loopbackOrigin, projectAllowedOrigin),
		Sessions: fixture.sessions,
		Session:  api.NewSessionService(fixture.password, fixture.sessions),
	}
}

func TestAgentRouterRoutesAndDiscovery(t *testing.T) {
	t.Parallel()
	t.Run("Discovery", func(t *testing.T) {
		t.Parallel()
		const projectService = "lgtm.v1.ProjectService"
		const agentService = "lgtm.v1.AgentService"
		for _, tc := range []struct {
			name             string
			projects, agents bool
			want             []string
		}{
			{"Neither", false, false, nil},
			{"ProjectsOnly", true, false, []string{projectService}},
			{"AgentsOnly", false, true, []string{agentService}},
			{"Both", true, true, []string{agentService, projectService}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				options := agentRouterOptions(t, sessionDatabase{})
				if tc.projects {
					options.Projects = &projectRouterProbe{}
				}
				if tc.agents {
					options.Agents = agentRouterProbe{}
				}
				handler := api.NewHandler(options)
				res := serveRequest(handler, jsonProcedure(t, webrpc.SessionServiceGetServerProcedure, "{}"))
				var reply struct {
					Contract uint32
					Services []string
				}
				if res.Code != http.StatusOK || json.Unmarshal(res.Body.Bytes(), &reply) != nil {
					t.Fatalf("GetServer returned HTTP %d or an invalid reply.", res.Code)
				}
				slices.Sort(reply.Services)
				if reply.Contract != 3 || !slices.Equal(reply.Services, tc.want) {
					t.Errorf("GetServer must return revision 3 and exactly the mounted service names. Got revision %d and %d names, want %d names.", reply.Contract, len(reply.Services), len(tc.want))
				}
			})
		}
	})

	t.Run("Preflight", func(t *testing.T) {
		t.Parallel()
		options := agentRouterOptions(t, sessionDatabase{})
		options.Agents = agentRouterProbe{}
		options.Projects = &projectRouterProbe{}
		handler := api.NewHandler(options)
		for _, route := range agentRouterRoutes {
			t.Run(route.name, func(t *testing.T) {
				t.Parallel()
				req := httptest.NewRequestWithContext(t.Context(), http.MethodOptions, route.procedure, nil)
				req.Header.Set("Origin", projectAllowedOrigin)
				req.Header.Set("Access-Control-Request-Method", http.MethodPost)
				req.Header.Set("Access-Control-Request-Headers", "content-type, lgtm-request-key")
				res := serveRequest(handler, req)
				if res.Code != http.StatusNoContent || res.Body.Len() != 0 ||
					res.Header().Get("Access-Control-Allow-Origin") != projectAllowedOrigin ||
					res.Header().Get("Access-Control-Allow-Credentials") != "true" ||
					res.Header().Get("Access-Control-Allow-Methods") != http.MethodPost ||
					!headerListContains(res.Header(), "Access-Control-Allow-Headers", store.RequestKeyHeader) {
					t.Errorf("The allowed browser preflight returned HTTP %d or lacked permission for the credentialed call.", res.Code)
				}
			})
		}
	})

	t.Run("AuthenticatedDispatch", func(t *testing.T) {
		t.Parallel()
		at := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
		fixture, setClock := clockSessionDatabase(t, at)
		expired := issueTestSession(t, fixture.sessions)
		setClock(at.Add(time.Hour))
		live := issueTestSession(t, fixture.sessions)
		setClock(at.Add(time.Duration(auth.SessionMaxAgeSeconds+1) * time.Second))
		calls := &agentRouteCalls{}
		options := agentRouterOptions(t, fixture)
		options.Agents = agentRouterProbe{calls: calls}
		options.Projects = agentProjectRouterProbe{projectRouterProbe: &projectRouterProbe{}, calls: calls}
		handler := api.NewHandler(options)
		var installed, cleared atomic.Int32
		server := startHTTP2(t, http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			handler.ServeHTTP(projectDeadlineWriter{w, &installed, &cleared}, req)
		}))
		const malformedMessage = "The request body is invalid."
		const marker = "SubmittedRouteFixture"
		malformed := []struct {
			codec string
			body  []byte
		}{
			{"json", []byte(`{"unrecognized":` + marker + `}`)},
			{"proto", append(protowire.AppendBytes(protowire.AppendTag(nil, 100, protowire.BytesType), []byte(marker)), 0x80)},
		}
		sentinel := protowire.AppendBytes(protowire.AppendTag(nil, protowire.MaxValidNumber, protowire.BytesType), nil)
		for _, route := range agentRouterRoutes {
			t.Run(route.name, func(t *testing.T) {
				// Serial. The cases share the router and its call counters.
				before := calls.count.Load()
				for _, credential := range []string{"", expired} {
					reply := sendProjectRequest(t, server, route, []byte("{}"), "json", false, projectAllowedOrigin, credential)
					reply.requireError(t, route, connect.CodeUnauthenticated, sessionRequired)
				}
				denied := sendProjectRequest(t, server, route, []byte("{}"), "json", false, projectDeniedOrigin, live)
				denied.requireError(t, route, connect.CodePermissionDenied, "This website origin is not allowed.")
				for _, bad := range malformed {
					t.Run(bad.codec, func(t *testing.T) {
						// Serial. The cases share the router and its call counters.
						for _, credential := range []string{"", expired} {
							reply := sendProjectRequest(t, server, route, bad.body, bad.codec, false, projectAllowedOrigin, credential)
							reply.requireError(t, route, connect.CodeUnauthenticated, sessionRequired)
						}
						denied := sendProjectRequest(t, server, route, bad.body, bad.codec, false, projectDeniedOrigin, live)
						denied.requireError(t, route, connect.CodePermissionDenied, "This website origin is not allowed.")
						reply := sendProjectRequest(t, server, route, bad.body, bad.codec, false, projectAllowedOrigin, live)
						reply.requireError(t, route, connect.CodeInvalidArgument, malformedMessage)
						if reply.contains(marker) {
							t.Error("The malformed response exposed a submitted marker.")
						}
					})
				}
				if calls.count.Load() != before {
					t.Error("A refused call reached a generated service double.")
				}
				deadlines, clears := installed.Load(), cleared.Load()
				// Issue 1725: the decoder removes the marker and keeps every other unknown field, including
				// a field whose payload holds bytes shaped like the marker.
				number := protowire.AppendVarint(protowire.AppendTag(nil, 100, protowire.VarintType), 1)
				lookalike := protowire.AppendBytes(protowire.AppendTag(nil, 101, protowire.BytesType), sentinel)
				unrelated := append(bytes.Clone(number), lookalike...)
				for i, valid := range []struct{ body, unknown []byte }{
					{sentinel, nil},
					{append(append(append(bytes.Clone(number), sentinel...), lookalike...), sentinel...), unrelated},
				} {
					reply := sendProjectRequest(t, server, route, valid.body, "proto", false, projectAllowedOrigin, live)
					reply.requireSuccess(t, route)
					got := calls.last.Load()
					if calls.count.Load() != before+int32(i)+1 || got == nil || got.procedure != route.procedure {
						t.Fatal("The valid signed-in call must reach the matching generated handler once.")
					}
					if !bytes.Equal(got.unknown, valid.unknown) {
						t.Errorf("The valid binary call delivered unknown fields %x to the generated handler, want %x.", got.unknown, valid.unknown)
					}
				}
				if route.watch && (installed.Load() <= deadlines || cleared.Load() <= clears) {
					t.Error("The admitted watch must install and clear a response write deadline.")
				}
			})
		}
	})
}

func TestAgentRouterBodies(t *testing.T) {
	t.Parallel()
	fixture := newSessionDatabase(t)
	live := issueTestSession(t, fixture.sessions)
	options := agentRouterOptions(t, fixture)
	calls := &agentRouteCalls{}
	folders := &projectRouterProbe{}
	options.Agents = agentRouterProbe{calls: calls}
	options.Projects = agentProjectRouterProbe{projectRouterProbe: folders, calls: calls}
	server := startHTTP2(t, api.NewHandler(options))

	for _, route := range agentRouterRoutes {
		t.Run(route.name, func(t *testing.T) {
			// Serial. The cases share the router and its call counters.
			limit := projectReadLimit
			request := agentRouterTextRequest(route.procedure, "A goal or follow-up")
			if request != nil {
				limit = agentRouterBodyLimit
				for _, encoding := range []struct {
					name, codec, unit string
				}{
					{"Binary", "proto", "界"},
					{"BrowserJSON", "json", "界"},
					{"EscapedBrowserJSON", "json", "\x01"},
				} {
					t.Run(encoding.name, func(t *testing.T) {
						// Serial. The cases share the router and its call counters.
						for _, size := range []int{agentRouterTextLimit, agentRouterTextLimit + 1} {
							want := strings.Repeat(encoding.unit, size/len(encoding.unit)) + strings.Repeat("x", size%len(encoding.unit))
							body := marshalAgentRouterRequest(t, encoding.codec, agentRouterTextRequest(route.procedure, want))
							if len(body) <= projectReadLimit || len(body) > agentRouterBodyLimit ||
								(encoding.name == "EscapedBrowserJSON" && bytes.Count(body, []byte(`\u0001`)) != size) {
								t.Fatal("The encoded text fixture did not exercise the planned transport limits.")
							}
							before := calls.count.Load()
							reply := sendProjectRequest(t, server, route, body, encoding.codec, false, projectAllowedOrigin, live)
							if size == agentRouterTextLimit {
								reply.requireSuccess(t, route)
							} else {
								reply.requireError(t, route, connect.CodeInvalidArgument, agentTextTooLong)
							}
							got := calls.last.Load()
							if calls.count.Load() != before+1 || got == nil || got.procedure != route.procedure || got.text != want {
								t.Error("The matching typed handler must receive the exact text bytes once, including for a semantic refusal.")
							}
						}
					})
				}
			}
			requireAgentRouterTransportLimit(t, server, route, request, limit, live, &calls.count)
		})
	}

	t.Run("ExistingFolderCaps", func(t *testing.T) {
		// Serial. The cases share the router and its call counters.
		for _, route := range projectRoutes {
			t.Run(route.name, func(t *testing.T) {
				// Serial. The cases share the router and its call counters.
				requireAgentRouterTransportLimit(t, server, route, nil, projectReadLimit, live, &folders.calls)
			})
		}
	})
}

func agentRouterTextRequest(procedure, text string) proto.Message {
	switch procedure {
	case webrpc.AgentServiceCreateModelProjectIntentProcedure:
		return &webv1.CreateModelProjectIntentRequest{RepositoryId: projectRepositoryID, Goal: text}
	case webrpc.AgentServiceSendMessageProcedure:
		return &webv1.SendMessageRequest{AgentId: projectRunnerID, Text: text}
	case webrpc.ProjectServiceCreateProjectProcedure:
		return &webv1.CreateProjectRequest{RunnerId: projectRunnerID, RepositoryId: projectRepositoryID, Harness: "claude", Goal: text}
	default:
		return nil
	}
}

func marshalAgentRouterRequest(t *testing.T, codec string, msg proto.Message) []byte {
	t.Helper()
	var body []byte
	var err error
	if codec == "json" {
		body, err = protojson.Marshal(msg)
	} else {
		body, err = proto.Marshal(msg)
	}
	if err != nil {
		t.Fatal("Encoding the route fixture failed.")
	}
	return body
}

func requireAgentRouterTransportLimit(t *testing.T, server *httptest.Server, route projectRoute, request proto.Message, limit int, credential string, count *atomic.Int32) {
	t.Helper()
	var known []byte
	if request != nil {
		known = marshalAgentRouterRequest(t, "proto", request)
	}
	for _, size := range []int{limit, limit + 1} {
		const field = 100
		const lengthBytes = 3
		body := protowire.AppendTag(bytes.Clone(known), field, protowire.BytesType)
		body = protowire.AppendBytes(body, make([]byte, size-len(body)-lengthBytes))
		if len(body) != size {
			t.Fatal("The transport fixture has the wrong decompressed size.")
		}
		before := count.Load()
		reply := sendProjectRequest(t, server, route, body, "proto", true, projectAllowedOrigin, credential)
		if size == limit {
			reply.requireSuccess(t, route)
			if count.Load() != before+1 {
				t.Error("A gzip request at the decompressed limit must reach the handler once.")
			}
		} else {
			reply.requireError(t, route, connect.CodeResourceExhausted, "")
			if count.Load() != before {
				t.Error("A gzip request over the decompressed limit reached the handler.")
			}
		}
	}
}
