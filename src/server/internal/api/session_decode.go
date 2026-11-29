package api

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"mime"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"

	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
)

const messageMalformed = "The request body is invalid."
const messageMalformedJoin = "The link message broke a rule of the contract."

// malformedMark is the unknown field that a redacting codec leaves after a decode failure.
var malformedMark = protowire.AppendBytes(protowire.AppendTag(nil, protowire.MaxValidNumber, protowire.BytesType), nil)

// redactMalformedJSON hides the cause of a malformed JSON body, because the cause can repeat what was submitted.
// The codec marks the message so unary interceptors and stream handlers can return a fixed sentence.
// Connect checks the read bound before decoding, so the size error keeps its own message.
func redactMalformedJSON(message string) connect.HandlerOption {
	return redactMalformed(message, isMalformedJSON)
}

func redactMalformedWebBody() connect.HandlerOption {
	return connect.WithHandlerOptions(
		redactMalformed(messageMalformed, hasMalformedMark),
		connect.WithCodec(redactingProto{}),
	)
}

func redactMalformed(message string, malformed func(connect.AnyRequest) bool) connect.HandlerOption {
	publicError := errors.New(message)
	return connect.WithHandlerOptions(
		connect.WithCodec(redactingJSON{"json"}),
		connect.WithCodec(redactingJSON{"json; charset=utf-8"}),
		connect.WithInterceptors(connect.UnaryInterceptorFunc(func(next connect.UnaryFunc) connect.UnaryFunc {
			return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
				if malformed(req) {
					return nil, connect.NewError(connect.CodeInvalidArgument, publicError)
				}
				return next(ctx, req)
			}
		})),
	)
}

type redactingClientService struct {
	lgtmv1connect.ClientServiceHandler
}

func (s redactingClientService) WatchClients(ctx context.Context, req *connect.Request[lgtmv1.WatchClientsRequest], stream *connect.ServerStream[lgtmv1.WatchClientsResponse]) error {
	if isMalformedJSON(req) {
		return connect.NewError(connect.CodeInvalidArgument, errors.New(messageMalformed))
	}
	return s.ClientServiceHandler.WatchClients(ctx, req, stream)
}

type redactingProjectService struct {
	lgtmv1connect.ProjectServiceHandler
}

func (s redactingProjectService) WatchRepositories(ctx context.Context, req *connect.Request[lgtmv1.WatchRepositoriesRequest], stream *connect.ServerStream[lgtmv1.WatchRepositoriesResponse]) error {
	if isMalformedJSON(req) {
		return connect.NewError(connect.CodeInvalidArgument, errors.New(messageMalformed))
	}
	return s.ProjectServiceHandler.WatchRepositories(ctx, req, stream)
}

func (s redactingProjectService) WatchProjects(ctx context.Context, req *connect.Request[lgtmv1.WatchProjectsRequest], stream *connect.ServerStream[lgtmv1.WatchProjectsResponse]) error {
	if hasMalformedMark(req) {
		return connect.NewError(connect.CodeInvalidArgument, errors.New(messageMalformed))
	}
	return s.ProjectServiceHandler.WatchProjects(ctx, req, stream)
}

type redactingAgentService struct {
	lgtmv1connect.AgentServiceHandler
}

func (s redactingAgentService) WatchAgents(ctx context.Context, req *connect.Request[lgtmv1.WatchAgentsRequest], stream *connect.ServerStream[lgtmv1.WatchAgentsResponse]) error {
	if hasMalformedMark(req) {
		return connect.NewError(connect.CodeInvalidArgument, errors.New(messageMalformed))
	}
	return s.AgentServiceHandler.WatchAgents(ctx, req, stream)
}

func (s redactingAgentService) WatchThread(ctx context.Context, req *connect.Request[lgtmv1.WatchThreadRequest], stream *connect.ServerStream[lgtmv1.WatchThreadResponse]) error {
	if hasMalformedMark(req) {
		return connect.NewError(connect.CodeInvalidArgument, errors.New(messageMalformed))
	}
	return s.AgentServiceHandler.WatchThread(ctx, req, stream)
}

func (s redactingAgentService) WatchHarnessChoices(ctx context.Context, req *connect.Request[lgtmv1.WatchHarnessChoicesRequest], stream *connect.ServerStream[lgtmv1.WatchHarnessChoicesResponse]) error {
	if hasMalformedMark(req) {
		return connect.NewError(connect.CodeInvalidArgument, errors.New(messageMalformed))
	}
	return s.AgentServiceHandler.WatchHarnessChoices(ctx, req, stream)
}

func hasMalformedMark(req connect.AnyRequest) bool {
	msg, ok := req.Any().(proto.Message)
	return ok && bytes.Equal(msg.ProtoReflect().GetUnknown(), malformedMark)
}

func isMalformedJSON(req connect.AnyRequest) bool {
	if !hasMalformedMark(req) {
		return false
	}
	// A valid binary Protocol Buffers request may carry the same unknown field.
	mediaType, _, _ := mime.ParseMediaType(req.Header().Get("Content-Type"))
	switch mediaType {
	case "application/json", "application/connect+json", "application/grpc+json", "application/grpc-web+json":
		return true
	default:
		return false
	}
}

// redactingJSON is Connect's JSON codec, except that a body it cannot decode leaves only the mark.
type redactingJSON struct{ name string }

func (c redactingJSON) Name() string { return c.name }

func (c redactingJSON) Marshal(message any) ([]byte, error) {
	msg, ok := message.(proto.Message)
	if !ok {
		return nil, fmt.Errorf("%T is not a Protocol Buffers message", message)
	}
	return protojson.Marshal(msg)
}

func (c redactingJSON) Unmarshal(data []byte, message any) error {
	msg, ok := message.(proto.Message)
	if !ok {
		return fmt.Errorf("%T is not a Protocol Buffers message", message)
	}
	if err := (protojson.UnmarshalOptions{DiscardUnknown: true}).Unmarshal(data, msg); err != nil {
		proto.Reset(msg)
		msg.ProtoReflect().SetUnknown(malformedMark)
	}
	return nil
}

// redactingProto marks a failed binary decode and reserves that mark for failures.
type redactingProto struct{}

func (redactingProto) Name() string { return "proto" }

func (redactingProto) Marshal(message any) ([]byte, error) {
	msg, ok := message.(proto.Message)
	if !ok {
		return nil, errors.New(messageMalformed)
	}
	return proto.Marshal(msg)
}

func (redactingProto) Unmarshal(data []byte, message any) error {
	msg, ok := message.(proto.Message)
	if !ok {
		return errors.New(messageMalformed)
	}
	if err := proto.Unmarshal(data, msg); err != nil {
		proto.Reset(msg)
		msg.ProtoReflect().SetUnknown(malformedMark)
		return nil
	}

	reflected := msg.ProtoReflect()
	unknown := reflected.GetUnknown()
	if !bytes.Contains(unknown, malformedMark) {
		return nil
	}
	// Remove only complete top-level occurrences so other unknown fields survive.
	kept := make([]byte, 0, len(unknown))
	for len(unknown) > 0 {
		_, _, size := protowire.ConsumeField(unknown)
		if size < 0 {
			return errors.New(messageMalformed)
		}
		if !bytes.Equal(unknown[:size], malformedMark) {
			kept = append(kept, unknown[:size]...)
		}
		unknown = unknown[size:]
	}
	reflected.SetUnknown(kept)
	return nil
}
